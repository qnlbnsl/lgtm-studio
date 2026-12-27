package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keptStartAction answers an earlier process's StartAgent of a start whose keeper this process
// attached in its recovery. The earlier process ended before it answered the command, and the
// keeper kept the start: it may still be in its setup. The command is done once the keeper's
// AgentStarted is numbered, by this process or by the earlier one. When the keeper's agent ends
// first, the command fails after the release reported the end with the keeper's reason (finding
// M1 of the conformance review of full survival). Runner.mu is held.
func (r *Runner) keptStartAction(l *lead) action {
	link, number := l.keeper, l.startNumber
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		select {
		case <-number:
			return actionDone, nil
		case <-link.gone:
		case <-ctx.Done():
			return actionFailed, ctx.Err()
		}
		// The keeper's GroupGone follows its reports, so a numbered AgentStarted is seen here.
		select {
		case <-number:
			return actionDone, nil
		default:
		}
		job, err := r.leadRelease(ctx, l)
		if err != nil {
			return actionFailed, err
		}
		r.mu.Lock()
		outcome := l.unstartedOutcomeLocked()
		r.mu.Unlock()
		return outcome, waitRelease(ctx, job)
	})
}

// closeOnce closes a channel that may be closed already. The caller holds the lock that guards it.
func closeOnce(ch chan struct{}) {
	select {
	case <-ch:
	default:
		close(ch)
	}
}
