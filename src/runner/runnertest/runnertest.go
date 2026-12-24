// Package runnertest runs the runner in process against a test server.
package runnertest

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/app"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// errNoAdapterArchive refuses every adapter download of a runner in a test.
var errNoAdapterArchive = errors.New("runnertest: a runner in a test fetches no adapter archive")

// refuseAdapterArchive stands in for the release transport of the adapter cache.
// A test never fetches, so a description without a runner fixture reports the
// adapter missing at once.
var refuseAdapterArchive = func(context.Context, string) (io.ReadCloser, error) {
	return nil, errNoAdapterArchive
}

// Options configures a runner with an explicit disposable state folder.
type Options struct {
	// DebugOutput mirrors the temporary observer of app.Options.
	DebugOutput func(*linkv1.Event, func() ([]string, bool))
	StateDir    string
	Version     string
	Getenv      func(string) string
	Stderr      io.Writer
	// OnFolderInspectionStart observes a read with its context, operation ID and command ID.
	OnFolderInspectionStart func(context.Context, string, string)
	// AfterFolderReport receives the durable event number before handoff or receipt completion.
	// Returning an error stops the runner and leaves the receipt started.
	AfterFolderReport func(context.Context, uint64) error
	// AfterHistoryAdoption runs after durable Welcome reconciliation and before any handoff or fresh report.
	AfterHistoryAdoption func(context.Context)
	// Runner replaces the adapter with the scripted agent. A nil fixture uses normal settings.
	Runner *RunnerFixture
	// GuardStartupLimit bounds the setup of an agent's guarded start, as runner.Options.GuardStartupLimit.
	// Zero means the production value of 120 seconds.
	GuardStartupLimit time.Duration
	// ReconnectDelays sets the intervals between connection attempts after failures. The last interval repeats.
	// An empty slice uses the production intervals of 1, 2, 4, 8 and 15 seconds.
	ReconnectDelays []time.Duration
}

// RunnerFixture is the scripted agent supervisor of the runner.
type RunnerFixture = app.RunnerFixture

// ToolGuide returns the guide to its tools that the runner adds to the instructions of a start of a
// harness that offers them under the usual server name.
func ToolGuide(start *linkv1.StartAgent) string { return agents.ToolGuide(start, "") }

// Join enrolls a runner using the supplied state folder.
func Join(ctx context.Context, opts Options, address, token string) error {
	if !filepath.IsAbs(opts.StateDir) {
		return errors.New("runnertest: provide an absolute path to a disposable state folder")
	}
	return app.Join(ctx, app.Options(opts), address, token)
}

// Run blocks until the runner stops and releases its state folder. A runner
// without an agent supervisor fixture uses the normal adapter cache, and every archive
// download of that cache is refused.
func Run(ctx context.Context, opts Options) int {
	if !filepath.IsAbs(opts.StateDir) {
		return 1
	}
	if opts.Runner == nil {
		ctx = agents.WithAdapterCacheHooks(ctx, func(ctx context.Context, address string) (io.ReadCloser, error) {
			return refuseAdapterArchive(ctx, address)
		}, nil)
	}
	return app.Run(ctx, app.Options(opts))
}

// EndAgents ends every agent that a runner of stateDir left in a keeper, as the command end-agents
// does at the removal of a runner, and returns its exit status. A keeper outlives its runner, so a
// test that started agents calls it after its runner stopped.
func EndAgents(stateDir string) int {
	return agents.EndAgentsMain(stateDir)
}

// ServeSandboxProbe ends the process with the sandbox check when the arguments name that role.
// The check starts the runner's own program again. In a test that program is the test binary,
// which without this call runs its whole suite inside the sandbox until the check times out.
// A TestMain calls it before anything else.
func ServeSandboxProbe() {
	if len(os.Args) >= 2 && os.Args[1] == sandbox.ProbeRole {
		os.Exit(sandbox.ProbeMain(os.Args[2:]))
	}
}
