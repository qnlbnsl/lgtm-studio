package runner

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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

// admitNativeClose refuses the keys of every page at once, waits until the program is idle with
// no turn open, and then reports AgentIdleClose CLOSING, closes the program and releases the start
// with its checkout kept. A program that is not idle within nativeCloseLimit keeps running: the
// keeper reports AgentIdleClose NOT_IDLE and takes keys again.
func (r *Runner) admitNativeClose(l *lead, request *linkv1.CloseWhenIdle, canStart func() bool) (action, error) {
	if !validTarget(request.GetAgentId(), request.GetStartId()) {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	s := l.native
	live := s != nil && l.agent == request.GetAgentId() && !l.preparing && l.endReason == 0 && !l.interrupted
	if live {
		// The keys stop before the command runs, so no key arrives between admission and the wait.
		s.host.RefuseInput(true)
	}
	r.mu.Unlock()
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		if !live {
			return actionFailed, nil
		}
		if !allowed(canStart) {
			s.host.RefuseInput(false)
			return actionExpired, nil
		}
		idle, err := s.waitIdle(ctx, nativeCloseLimit)
		switch {
		case err != nil:
			s.host.RefuseInput(false)
			return actionFailed, err
		case !idle:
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
		r.mu.Lock()
		s.stopping, l.keepCheckout = true, true
		r.mu.Unlock()
		s.emitIdleClose(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING)
		s.close(ctx, nativeExitGrace)
		return r.stopAgent(ctx, &linkv1.StopAgent{AgentId: l.agent, StartId: l.id, KeepCheckout: true}, nil)
	}), nil
}

// waitIdle waits until the program waits for a prompt with no turn of the keeper open, by the
// state that its hooks reported. It reports false when the wait ended first or the program ended.
func (s *nativeSession) waitIdle(ctx context.Context, limit time.Duration) (bool, error) {
	ticker := time.NewTicker(nativeHookPoll)
	defer ticker.Stop()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	for {
		s.r.mu.Lock()
		idle := s.idleLocked()
		s.r.mu.Unlock()
		if idle {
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

// emitIdleClose reports what the keeper did for CloseWhenIdle, before the start's AgentEnded.
func (s *nativeSession) emitIdleClose(outcome linkv1.IdleCloseOutcome) {
	l := s.l
	s.emit(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: &linkv1.AgentIdleClose{
		AgentId: l.agent, StartId: l.id, RunId: l.run, WriterFence: s.fence, Outcome: outcome,
	}}})
}

// keepCheckoutOnClose marks a kept start whose keeper closes the program for a change, so that the
// client's release keeps its checkout.
func keepCheckoutOnClose(r *Runner, l *lead, event *linkv1.Event) {
	if event.GetAgentIdleClose().GetOutcome() != linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING {
		return
	}
	r.mu.Lock()
	l.keepCheckout = true
	r.mu.Unlock()
}
