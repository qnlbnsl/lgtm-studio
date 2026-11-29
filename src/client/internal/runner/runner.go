package runner

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Runtime is a stub of the test writer for the current run and its durable emitter.
type Runtime struct {
	RunID string
	Emit  func(context.Context, *linkv1.Event) (uint64, error)
}

// Options is a stub of the test writer for the runner dependencies.
type Options struct {
	StateDir         string
	Env              []string
	Limit            int
	HelperExecutable string
	Launch           func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error)
	StartGuard       func(context.Context, guardSpec) (*guardProcess, error)
	Filter           OutputFilter
	RunID            string
	Emit             func(context.Context, *linkv1.Event) (uint64, error)
	SpaceAvailable   func() <-chan struct{}
	Checkpoint       func(context.Context, string, string, string, uint64) error
	NewCancelTimer   func(time.Duration) (<-chan time.Time, func())
}

// Runner is a stub of the test writer for per-start lifecycle ownership.
type Runner struct{}

// New is a stub of the test writer.
func New(context.Context, Options) (*Runner, error) { return &Runner{}, nil }

// Recover is a stub of the test writer.
func (*Runner) Recover(context.Context) error { return nil }

// Shutdown is a stub of the test writer.
func (*Runner) Shutdown(context.Context) error { return nil }

// Admit is a stub of the test writer.
func (*Runner) Admit(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
	return nil, nil
}

// Start is a stub of the test writer.
func (*Runner) Start(context.Context, string, *linkv1.StartAgent, func() bool) (linkv1.CommandOutcome, error) {
	return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED, nil
}

// WithInventory is a stub of the test writer.
func (*Runner) WithInventory(func(*linkv1.AgentStarts) error) error { return nil }

// CommitRelease is a stub of the test writer.
func (*Runner) CommitRelease(*linkv1.Event, func() (uint64, error)) (uint64, error) {
	return 0, nil
}
