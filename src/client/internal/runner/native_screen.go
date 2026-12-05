package runner

import (
	"context"
	"errors"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/screen"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	nativeReady       = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY
	nativeWorking     = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING
	nativeIdle        = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE
	nativeWaiting     = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	nativeExited      = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED
	nativeCancelLimit = 3 * time.Second
)

var errNativePromptExpired = errors.New("the prompt expired before its editor was available")

type nativeScreenState struct {
	reportMu sync.Mutex
	// Runner.mu guards the hook state and the last reported dialog.
	hook   linkv1.AgentTerminalState
	dialog string
}

// watchScreen reads the program's transcript and its drawn screen until the program's group is
// gone, and the transcript once more after. The hooks reach the keeper through the hook socket
// (native_gate.go) and take the same lock (observeHook), so a hook, a record of the transcript and
// a state of the screen are applied one at a time. A dialog and the editor's return after an
// interrupt show only on the screen, and the output of a turn only in the transcript, so both are
// polled. The last reading closes hooksDone, and the report of the program's end waits for it.
func (s *nativeSession) watchScreen() {
	defer close(s.hooksDone)
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	for {
		s.transcriptMu.Lock()
		select {
		case <-s.ready:
			// Before the program named its session, no report of the start has a number to follow.
			s.pollTranscript()
		default:
		}
		s.observeScreen()
		s.transcriptMu.Unlock()
		select {
		case <-s.exited:
			s.transcriptMu.Lock()
			s.finishTranscriptOnExit()
			s.hooksEnded = true
			s.transcriptMu.Unlock()
			return
		case <-s.r.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// observeScreen combines the hook journal and the drawn state. A dialog overrides the hook state,
// and an overlay leaves the last report in place. A screen can confirm an interrupt when it
// returns from a working screen or dialog to the editor. Its caller holds transcriptMu.
func (s *nativeSession) observeScreen() {
	var drawn screen.Observation
	if s.host != nil {
		drawn = s.host.Screen()
	}
	r := s.r
	r.mu.Lock()
	var ended *nativeTurn
	if turn := s.turn; turn != nil && turn.cancelConfirmed(drawn.State) {
		ended = turn
		s.endTurnLocked()
		s.screenState.hook = nativeIdle
	}
	state := nativeState(s.screenState.hook, drawn)
	if s.reported == nativeWaiting && drawn.State == screen.Unknown {
		state = 0
	}
	s.working = state == nativeWorking || state == nativeWaiting ||
		state == 0 && s.working
	r.mu.Unlock()
	if ended != nil {
		// What the transcript holds of the turn is reported before the turn's end.
		s.drainTranscript(ended)
		s.finishTurn(ended, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	}
	s.reportScreen(state, drawn.Dialog)
	if ended != nil {
		close(ended.cancelDone)
	}
}

func (turn *nativeTurn) cancelConfirmed(drawn screen.State) bool {
	if !turn.cancelled || !turn.typing {
		return false
	}
	if drawn == screen.Working || drawn == screen.Waiting {
		turn.cancelSawWork = true
	}
	return turn.cancelSawWork && drawn == screen.Idle
}

func nativeState(hook linkv1.AgentTerminalState, drawn screen.Observation) linkv1.AgentTerminalState {
	switch {
	case drawn.Overlay:
		return 0
	case drawn.State == screen.Waiting:
		return nativeWaiting
	case hook != 0:
		return hook
	case drawn.State == screen.Working:
		return nativeWorking
	case drawn.State == screen.Idle:
		return nativeIdle
	default:
		return 0
	}
}

func (s *nativeSession) report(state linkv1.AgentTerminalState) {
	s.reportScreen(state, "")
}

func (s *nativeSession) reportScreen(state linkv1.AgentTerminalState, dialog string) {
	if state == 0 {
		return
	}
	r := s.r
	if dialog != "" && r.opts.Filter.Display != nil {
		dialog = r.opts.Filter.Display(dialog, screen.DialogLimit)
		if dialog == "" {
			dialog = keeperRedacted
		}
	}
	s.screenState.reportMu.Lock()
	defer s.screenState.reportMu.Unlock()
	r.mu.Lock()
	previous := s.reported
	skip := previous == nativeExited ||
		previous == 0 && state != nativeReady && state != nativeExited ||
		previous == state && s.screenState.dialog == dialog
	if !skip {
		s.reported, s.screenState.dialog = state, dialog
	}
	r.mu.Unlock()
	if skip {
		return
	}
	l := s.l
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentTerminal{AgentTerminal: &linkv1.AgentTerminalReport{
		AgentId: l.agent, StartId: l.id, RunId: l.run, TerminalId: s.terminal, WriterFence: s.fence, State: state, DialogText: dialog,
	}}})
}

// typePrompt waits for the editor and submits under the same input lock as the page's keys.
func (s *nativeSession) typePrompt(ctx context.Context, text string, turn *nativeTurn, canStart func() bool, before func() error) error {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	allowedToType := func() bool {
		if turn == nil {
			return true
		}
		r := s.r
		r.mu.Lock()
		defer r.mu.Unlock()
		if s.turn != turn || turn.cancelled || s.closing || s.working || s.l.endReason != 0 {
			return false
		}
		turn.typing = true
		return true
	}
	submit := func() error {
		timer := time.NewTimer(nativeSubmitPause)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.exited:
			return errInteractiveEnded
		case <-timer.C:
		}
		if before != nil {
			return before()
		}
		return nil
	}
	data := nativeInput(text)
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !allowed(canStart) {
			return errNativePromptExpired
		}
		if turn != nil {
			// A prompt that waits behind a turn of the owner is still the keeper's to type.
			s.r.mu.Lock()
			removed := s.turn != turn && s.queued != turn
			s.r.mu.Unlock()
			if removed {
				return errNativePromptExpired
			}
		}
		if attempted, err := s.host.SubmitIfEmpty(data, allowedToType, submit); attempted {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-s.exited:
			return errInteractiveEnded
		case <-ticker.C:
		}
	}
}

func (r *Runner) admitNativeCancel(l *lead, request *linkv1.CancelTurn, canStart func() bool) action {
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		if !allowed(canStart) {
			return actionExpired, nil
		}
		r.mu.Lock()
		s := l.native
		turn := s.turn
		waits := s.queued != nil && s.queued.t.number == request.GetTurn()
		if waits {
			turn = s.queued
		}
		// A turn that the owner typed has no number of the keeper, so no cancellation names it.
		if turn == nil || turn.owned() || turn.t.number != request.GetTurn() || l.agent != request.GetAgentId() || turn.cancelled {
			r.mu.Unlock()
			return actionDone, nil
		}
		turn.cancelled = true
		if waits || !turn.typing {
			// The program does not run this prompt, so nothing is interrupted. A prompt that waits
			// behind a turn of the owner leaves that turn running.
			if waits {
				s.queued = nil
			} else {
				s.turn = nil
			}
			r.mu.Unlock()
			s.transcriptMu.Lock()
			s.finishTurn(turn, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
			s.transcriptMu.Unlock()
			return actionDone, nil
		}
		turn.cancelDone = make(chan struct{})
		r.mu.Unlock()
		drawn := s.host.Screen()
		r.mu.Lock()
		turn.cancelSawWork = turn.cancelSawWork || drawn.State == screen.Working || drawn.State == screen.Waiting
		open := s.turn == turn
		r.mu.Unlock()
		if open {
			if err := s.host.Write([]byte("\x1b")); err != nil {
				return s.failNativeCancel(turn)
			}
		}
		return s.awaitNativeCancel(ctx, turn, nativeCancelLimit)
	})
}

func (s *nativeSession) awaitNativeCancel(ctx context.Context, turn *nativeTurn, limit time.Duration) (linkv1.CommandOutcome, error) {
	deadline, stop := s.r.opts.NewCancelTimer(limit)
	defer stop()
	select {
	case <-turn.cancelDone:
		return actionDone, nil
	case <-s.exited:
		return actionFailed, nil
	case <-ctx.Done():
		return actionFailed, ctx.Err()
	case <-deadline:
		return s.failNativeCancel(turn)
	}
}

func (s *nativeSession) failNativeCancel(turn *nativeTurn) (linkv1.CommandOutcome, error) {
	s.transcriptMu.Lock()
	defer s.transcriptMu.Unlock()
	s.r.mu.Lock()
	if s.turn != turn {
		s.r.mu.Unlock()
		return actionDone, nil
	}
	s.endTurnLocked()
	s.r.mu.Unlock()
	// What the transcript holds of the turn is reported before the turn's end.
	s.drainTranscript(turn)
	s.finishNativeTurn(turn, linkv1.TurnOutcome_TURN_OUTCOME_FAILED, "The program did not confirm the interruption.")
	return actionFailed, nil
}

func guardProcessAttrs(handoff guardHandoff) *unix.SysProcAttr {
	if handoff.Leader && handoff.Terminal && handoff.Launch.Native != nil {
		// A size change signals the terminal's foreground group, which is the guarded
		// group. No signal is sent to a saved process identifier.
		return &unix.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	}
	return &unix.SysProcAttr{Setpgid: true}
}
