package agents

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
)

// prepareOutsideStartupBudget preserves the time left for the guard while
// development tools use their own per-tool installation deadlines.
func prepareOutsideStartupBudget(ctx, setup context.Context, stop context.CancelFunc, prepare func(context.Context) error) (context.Context, context.CancelFunc, error) {
	if err := setup.Err(); err != nil {
		return setup, stop, err
	}
	deadline, _ := setup.Deadline()
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return setup, stop, context.DeadlineExceeded
	}
	stop()
	if err := prepare(ctx); err != nil {
		return setup, stop, err
	}
	resumed, finish := context.WithTimeout(ctx, remaining)
	return resumed, finish, resumed.Err()
}

func (i *Isolation) needsDevelopment(request *linkv1.StartAgent) bool {
	return i != nil && !i.opts.StandIn && !request.GetGlobalChat()
}

func (i *Isolation) checkoutDevelopment(ctx context.Context, folder string, installing func(string)) (devenv.Selection, error) {
	development, err := devenv.Resolve(ctx, folder, []string{"HOME=" + i.opts.Home, "PATH=" + i.opts.SearchPath},
		devenv.Options{StateDir: i.opts.StateFolder, DisableInstall: i.opts.DisableToolInstall, Installing: installing})
	if err != nil {
		return devenv.Selection{}, acpDiagnostic{acpStartError: acpSetupFailed, message: err.Error()}
	}
	return development, nil
}

// prepareStartDevelopment keeps Stop and opening-turn cancellation effective
// while the start waits for its tools, before a guard or keeper exists.
func (r *Runner) prepareStartDevelopment(ctx context.Context, l *lead) (devenv.Selection, error) {
	r.mu.Lock()
	if l.endReason != 0 || l.interrupted || r.closing {
		r.mu.Unlock()
		return devenv.Selection{}, errRunnerStopping
	}
	installCtx, cancel := context.WithCancel(ctx)
	l.spawnCancel = cancel
	// The server measures the time limit of a start. A handover to another keeper has none.
	starting := l.preparing
	var folder string
	if l.checkout != nil {
		folder = l.checkout.Path
	}
	r.mu.Unlock()
	defer func() {
		cancel()
		r.mu.Lock()
		l.spawnCancel = nil
		r.mu.Unlock()
	}()
	installing := false
	report := func(tool string) {
		if !starting {
			return
		}
		installing = tool != ""
		if _, err := r.emit(installCtx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStartInstalling{AgentStartInstalling: &linkv1.AgentStartInstalling{
			AgentId: l.agent, StartId: l.id, RunId: l.run, Tool: tool,
		}}}); err != nil && r.opts.Logger != nil && installCtx.Err() == nil {
			r.opts.Logger.WarnContext(installCtx, "agent_start_installing_tool",
				"message", "The wait for a development tool could not be reported.", "agent", l.agent, "start", l.id, "error", err)
		}
	}
	development, err := r.opts.Isolation.checkoutDevelopment(installCtx, folder, func(name string) {
		if logger := r.opts.Logger; logger != nil {
			logger.InfoContext(installCtx, "agent_start_installing_tool",
				"message", "The agent start is waiting for a development tool to install.",
				"agent", l.agent, "start", l.id, "tool", name)
		}
		report(name)
	})
	if err == nil && installing {
		report("")
	}
	return development, err
}
