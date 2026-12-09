package runner

import linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

// debugOutput observes captured, accepted reports only. It never changes the
// keeper protocol or starts a sender in a surviving keeper.
func (r *Runner) debugOutput(event *linkv1.Event) {
	if r.opts.DebugOutput != nil {
		r.opts.DebugOutput(event, nil)
	}
}
