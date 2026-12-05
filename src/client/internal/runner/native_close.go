package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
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

// nativeClearTries bounds how often the keeper erases the input box before it types /exit.
const nativeClearTries = 8

// admitNativeClose refuses the keys of every page at once, waits until the program is idle with
// no turn open and no page's key newer than nativeInputSettle, and then reports AgentIdleClose
// CLOSING, closes the program and releases the start with its checkout kept. The owner's unsent
// text in the input box does not hold the change: the owner asked for it, so the text goes with the
// program (decided by the orchestrator on 2026-12-04, not yet confirmed by the owner). A program that is not
// idle within nativeCloseLimit keeps running: the keeper reports AgentIdleClose NOT_IDLE and takes
// keys again.
func (r *Runner) admitNativeClose(l *lead, request *linkv1.CloseWhenIdle, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	s := l.native
	live := s != nil && l.agent == request.GetAgentId() && !l.preparing && l.endReason == 0 && !l.interrupted
	r.mu.Unlock()
	if live {
		// The keys stop before the command runs. The gate waits for a key that is being written, so
		// the last key that reached the program is known from here on.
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
			s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE)
			return actionDone, nil
		}
		if err := r.saveKeepCheckout(l.id); err != nil {
			return actionFailed, err
		}
		r.mu.Lock()
		l.keepCheckout = true
		r.mu.Unlock()
		s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING)
		s.exitIdle(ctx, nativeExitGrace)
		return r.stopAgent(ctx, &linkv1.StopAgent{AgentId: l.agent, StartId: l.id, KeepCheckout: true}, nil)
	}), nil
}

// reserveIdleClose waits until the program waits for a prompt with no turn open, by its hooks and
// its screen, and no page's key is newer than nativeInputSettle. Unlike idleLocked, it does not need
// an empty input box. In the same critical section it reserves the close: the session is closing,
// so no prompt of the keeper starts, and a stop is its end. It reports false when the wait ended
// first or the program ended.
func (s *nativeSession) reserveIdleClose(ctx context.Context, limit time.Duration) (bool, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		s.r.mu.Lock()
		// The keys are refused, so the last one is fixed; the time is read under the lock with the
		// state, so a hook that the key caused is in the state once the settle time passed.
		reserved := s.closableLocked() && time.Since(s.host.LastInput()) >= nativeInputSettle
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

// closableLocked is idleLocked without the empty input box: no turn of the keeper, none by the
// hooks or the screen, and the program waits for a prompt.
func (s *nativeSession) closableLocked() bool {
	return !s.working && !s.closing && s.turn == nil && (s.reported == nativeReady || s.reported == nativeIdle)
}

// exitIdle erases the owner's unsent text in the input box of the idle program whose close
// reserveIdleClose reserved, types /exit into the empty box, and waits for the program's end or the
// grace time. The program has no turn, so nothing is interrupted. Ctrl+U erases the line before the
// cursor, as the screen's own handling of the owner's keys expects (terminal/agent_screen.go); when
// it leaves text, Ctrl+E moves to the end of the line first. typePrompt types /exit only into an
// empty box (rule 12), so a box that stays occupied leaves the program to the stop's grace time,
// and the start is still released with its checkout kept.
func (s *nativeSession) exitIdle(ctx context.Context, wait time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for try := 0; try < nativeClearTries && !s.host.EmptyInput(); try++ {
		key := []byte("\x15")
		if try > 0 {
			key = []byte("\x05\x15")
		}
		if s.host.Write(key) != nil {
			return
		}
		timer := time.NewTimer(nativeHookPoll)
		select {
		case <-s.exited:
			timer.Stop()
			return
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
	_ = s.typePrompt(ctx, "/exit", nil, nil, nil)
	select {
	case <-s.exited:
	case <-ctx.Done():
	}
}

// emitIdleClose reports what the keeper did for CloseWhenIdle, before the start's AgentEnded.
func (s *nativeSession) emitIdleClose(outcome linkv1.IdleCloseOutcome) {
	l := s.l
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: &linkv1.AgentIdleClose{
		AgentId: l.agent, StartId: l.id, RunId: l.run, WriterFence: s.fence, Outcome: outcome,
	}}})
}

// keepCheckoutOnClose marks a kept start whose keeper closes the program for a change, so that the
// client's release keeps its checkout. The mark is durable before the client takes the report.
func keepCheckoutOnClose(r *Runner, l *lead, event *linkv1.Event) error {
	if event.GetAgentIdleClose().GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING {
		return nil
	}
	if err := r.saveKeepCheckout(l.id); err != nil {
		return err
	}
	r.mu.Lock()
	l.keepCheckout = true
	r.mu.Unlock()
	return nil
}

// The decision to keep the checkout belongs to the change, not to one process of the client. A
// file beside the start's journal holds it, because the start's guard and keeper rewrite the
// journal from their own copies while the start runs. The client writes the file before it admits a
// start or a stop that keeps the checkout, and before it takes the keeper's CLOSING report, so that
// a client that restarts in between releases the start with its checkout kept. The release of the
// start removes the file once it is numbered. Item X4 of the interactive parity design, first review.

// keepPath is the file whose presence says that the start's release keeps its checkout.
func (r *Runner) keepPath(start string) string {
	return strings.TrimSuffix(r.journalPath(start), ".json") + ".keep"
}

func (r *Runner) saveKeepCheckout(start string) error {
	path := r.keepPath(start)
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
// the restoring start of a change, and the client's recovery of either. Its release keeps the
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
