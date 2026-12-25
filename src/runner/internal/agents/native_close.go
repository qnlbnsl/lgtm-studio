package agents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/screen"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
)

// A change of an interactive agent to the ACP mode closes its program at an idle moment that the
// keeper sees, and keeps its checkout. The interactive parity design of 2026-12-04, rules 4 and 5.

// nativeCloseLimit is how long the keeper waits for the program's idle moment after CloseWhenIdle.
// It stays under the command's lifetime of 2 minutes, so the answer reaches the server in time.
var nativeCloseLimit = 90 * time.Second

// admitCloseWhenIdle answers CloseWhenIdle for a start that is not interactive: it fails.
func (r *Runner) admitCloseWhenIdle(request *linkv1.CloseWhenIdle, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) {
		return nil, errRunnerCommand
	}
	return r.action(func(context.Context) (linkv1.CommandOutcome, error) {
		if !allowed(canStart) {
			return actionExpired, nil
		}
		return actionFailed, nil
	}), nil
}

// nativeInputSettle is how long after a page's last key the keeper waits before it takes the
// program for idle. A prompt that the key submitted starts the program's UserPromptSubmit hook,
// which reaches the keeper over the hook socket and is applied before the hook program gets its
// answer (native_gate.go). The screen that turns to a working turn is read every nativeHookPoll.
// That the hook starts within this time of the Enter is an assumption about the harness: the
// stand-in programs meet it, and a run of the real program has not measured it.
var nativeInputSettle = 3 * time.Second

// causeKeepUnsaved is the cause of NOT_IDLE when the decision to keep the checkout could not be
// saved, for example on a full disk. Nothing closes then.
const causeKeepUnsaved = "The machine could not save the decision to keep the checkout."

// admitNativeClose refuses the keys of every page at once and saves the decision to keep the
// checkout where the runner's release reads it. It waits until the program is idle by its hooks and
// its screen, with no turn open and no page's key newer than nativeInputSettle, and then reports
// AgentIdleClose CLOSING, closes the program and releases the start with its checkout kept. The
// owner's unsent text in the input box does not hold the change: the owner asked for it, so the text
// goes with the program (decided by the orchestrator on 2026-12-04, not yet confirmed by the owner).
// The keeper reports NOT_IDLE and takes keys again when the program is not idle within
// nativeCloseLimit, when a turn begins after all before the program ends, or with causeKeepUnsaved
// when the decision cannot be saved.
func (r *Runner) admitNativeClose(l *lead, request *linkv1.CloseWhenIdle, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	s := l.native
	live := s != nil && l.agent == request.GetAgentId() && !l.preparing && l.endReason == 0 && !l.interrupted
	r.mu.Unlock()
	if live {
		// New keys stop before the command runs. An active delivery keeps its admitted keys
		// until the hook or the hold's deadline.
		s.host.RefuseInput(true)
	}
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		if !live {
			return actionFailed, nil
		}
		if !allowed(canStart) {
			s.host.RefuseInput(false)
			return actionExpired, nil
		}
		// The decision is on disk before the close begins, so a runner that dies before it takes
		// CLOSING still releases the start with its checkout kept. Only the runner's committed
		// release removes it.
		if err := r.saveKeepCheckout(l.id); err != nil {
			s.host.RefuseInput(false)
			s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, causeKeepUnsaved)
			return actionDone, nil
		}
		r.mu.Lock()
		l.keepCheckout = true
		r.mu.Unlock()
		reserved, err := s.reserveIdleClose(ctx, nativeCloseLimit)
		switch {
		case err != nil:
			s.host.RefuseInput(false)
			return actionFailed, err
		case !reserved:
			select {
			case <-s.exited:
				// The program ended by itself. Its release reports the end of the agent.
				return actionDone, nil
			default:
			}
			s.host.RefuseInput(false)
			s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, "")
			return actionDone, nil
		}
		s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING, "")
		if !s.exitIdle(ctx, nativeExitGrace) {
			// A turn began after all. The keeper leaves it alone and takes keys again.
			r.mu.Lock()
			s.closing, s.stopping = false, false
			r.mu.Unlock()
			s.host.RefuseInput(false)
			s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, "")
			return actionDone, nil
		}
		return r.stopAgent(ctx, &linkv1.StopAgent{AgentId: l.agent, StartId: l.id, KeepCheckout: true}, nil)
	}), nil
}

// reserveIdleClose waits until the program waits for a prompt with no turn open by its hooks, its
// screen shows the idle editor, and no page's key is newer than nativeInputSettle. A screen that
// shows a turn, a dialog, an overlay or nothing known is not idle. Unlike idleLocked, it does not
// need an empty input box. In the same critical section it reserves the close: the session is
// closing, so no prompt of the keeper starts, and a stop is its end. It reports false when the wait
// ended first or the program ended.
func (s *nativeSession) reserveIdleClose(ctx context.Context, limit time.Duration) (bool, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		s.r.mu.Lock()
		// New keys are refused. Wait for previously admitted keys to drain, then let their
		// hooks and screen updates settle before reserving the close.
		drawn := s.host.Screen()
		reserved := s.closableLocked() && s.screenState.hook != nativeWorking &&
			drawn.State == screen.Idle && !drawn.Overlay && !s.host.InputHeld() &&
			time.Since(s.host.LastInput()) >= nativeInputSettle
		if reserved {
			s.closing, s.stopping = true, true
		}
		s.r.mu.Unlock()
		if reserved {
			return true, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-s.exited:
			return false, nil
		case <-timer.C:
			return false, nil
		case <-ticker.C:
		}
	}
}

// reserveStop reserves the close of the program for a stop that the runner may refuse, or returns what the
// terminal holds that the stop would end. Pages keep their keys while the answer is a refusal. When the program
// looks idle, new keys are refused before the second look, so no key gets in between it and the close.
//
// The decision to keep the checkout is saved before the program closes, so the release always finds it.
func (s *nativeSession) reserveStop(keep bool) (holds string) {
	if holds = s.terminalHolds(false); holds != "" {
		return holds
	}
	s.host.RefuseInput(true)
	if holds = s.terminalHolds(true); holds == "" && keep && s.r.saveKeepCheckout(s.l.id) != nil {
		s.r.mu.Lock()
		s.stopping, holds = false, causeKeepUnsaved
		s.r.mu.Unlock()
	}
	if holds != "" {
		s.host.RefuseInput(false)
	}
	return holds
}

// terminalHolds says what a stop of the program would end, or nothing. With reserve, a program that holds
// nothing is stopping from then on.
func (s *nativeSession) terminalHolds(reserve bool) string {
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	drawn := s.host.Screen()
	switch {
	case drawn.State == screen.Waiting || drawn.Overlay:
		return "Its terminal shows an open dialog."
	case s.working || s.turn != nil || s.screenState.hook == nativeWorking || drawn.State == screen.Working:
		return "It has a turn in its terminal."
	case drawn.State != screen.Idle:
		return "The state of its terminal is not known."
	case !s.host.EmptyInput() || s.host.InputHeld() || time.Since(s.host.LastInput()) < nativeInputSettle:
		return "Its terminal has unsent text."
	case !s.closableLocked():
		return "Its terminal is not ready."
	}
	if reserve {
		s.stopping = true
	}
	return ""
}

// closableLocked is idleLocked without the empty input box: no turn of the keeper, none by the
// hooks or the screen, and the program waits for a prompt.
func (s *nativeSession) closableLocked() bool {
	return !s.working && !s.closing && s.turn == nil && (s.reported == nativeReady || s.reported == nativeIdle)
}

// turnBegan says whether a turn of the program began after the close was reserved: a prompt hook
// arrived, or the screen shows a turn or a question.
func (s *nativeSession) turnBegan() bool {
	drawn := s.host.Screen()
	s.r.mu.Lock()
	defer s.r.mu.Unlock()
	return s.screenState.hook == nativeWorking || s.working || drawn.State == screen.Working || drawn.State == screen.Waiting
}

// exitIdle discards the owner's unsent text in the input box of the idle program whose close
// reserveIdleClose reserved, with one Ctrl+C, types /exit into the empty box once the screen reads
// it again, and waits for the program's end or the grace time (typeExit). One Ctrl+C clears a draft
// of any number of rows in the pinned program; a second one within 0.8 seconds would end the program
// without its SessionEnd hook. A box that stays occupied leaves the program to the stop's grace
// time, and the start is still released with its checkout kept. It reports false when a turn began
// before the program ended; the caller then leaves the program running. A /exit that was typed
// before the turn's hook arrived may then sit in the program's input (issue 1914).
func (s *nativeSession) exitIdle(ctx context.Context, wait time.Duration) bool {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	if s.turnBegan() {
		return false
	}
	_ = s.typeExit(ctx, func() bool { return !s.turnBegan() })
	for {
		if s.turnBegan() {
			select {
			case <-s.exited:
				return true
			default:
				return false
			}
		}
		select {
		case <-s.exited:
			return true
		case <-ctx.Done():
			return !s.turnBegan()
		case <-ticker.C:
		}
	}
}

// emitIdleClose reports what the keeper did for CloseWhenIdle, before the start's AgentEnded.
func (s *nativeSession) emitIdleClose(outcome linkv1.IdleCloseOutcome, cause string) {
	l := s.l
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: &linkv1.AgentIdleClose{
		AgentId: l.agent, StartId: l.id, RunId: l.run, WriterFence: s.fence, Outcome: outcome, Cause: cause,
	}}})
}

// keepCheckoutOnClose marks a kept start whose keeper closes the program for a change, so that the
// runner's release keeps its checkout. The keeper saved the decision on disk before it began.
func keepCheckoutOnClose(r *Runner, l *lead, event *linkv1.Event) {
	if event.GetAgentIdleClose().GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING {
		return
	}
	r.mu.Lock()
	l.keepCheckout = true
	r.mu.Unlock()
}

// The decision to keep the checkout belongs to the change, not to one process of the runner. One
// file beside the runner's journal of the start holds it, because the start's guard and keeper
// rewrite the journal from their own copies while the start runs. The runner writes it before it
// admits a start or a stop that keeps the checkout. The keeper's agent supervisor writes the same file, through
// keepMarker, before it begins a close, so a runner that restarts at any point releases the start
// with its checkout kept. Only the runner's committed release of the start removes it. Item X4 of the
// interactive parity design, first and second review.

// keepPath is the file whose presence says that the start's release keeps its checkout.
func (r *Runner) keepPath(start string) string {
	return keepMarkerFor(r.journalPath(start))
}

// keepMarkerFor is the marker beside a runner's journal of a start.
func keepMarkerFor(journal string) string {
	return strings.TrimSuffix(journal, ".json") + ".keep"
}

// saveKeepCheckout writes the marker. A keeper's agent supervisor writes the runner's marker of its start.
func (r *Runner) saveKeepCheckout(start string) error {
	path := r.keepPath(start)
	if r.opts.keepMarker != "" {
		path = r.opts.keepMarker
	}
	if state.WriteAtomic(filepath.Dir(path), filepath.Base(path), []byte("keep\n")) != nil {
		return errGuardJournal
	}
	return nil
}

// keepsCheckout says whether a decision to keep the start's checkout is on disk. A file that cannot
// be read counts as a decision, so that a fault never removes a checkout.
func (r *Runner) keepsCheckout(start string) bool {
	_, err := os.Lstat(r.keepPath(start))
	return !errors.Is(err, os.ErrNotExist)
}

// keepCheckoutOfStart marks a start whose StartAgent asks to keep the checkout: the replacement and
// the restoring start of a change, and the runner's recovery of either. Its release keeps the
// checkout whatever the reason, a failed start included (rule 5).
func (r *Runner) keepCheckoutOfStart(l *lead, request *linkv1.StartAgent) error {
	if !request.GetKeepCheckout() {
		return nil
	}
	if err := r.saveKeepCheckout(l.id); err != nil {
		return err
	}
	l.keepCheckout = true
	return nil
}
