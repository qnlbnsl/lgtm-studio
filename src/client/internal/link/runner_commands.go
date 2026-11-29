package link

import (
	"context"
	"os"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// runnerCommandOptions is the test writer's stub for the runner and folder boundaries.
type runnerCommandOptions struct {
	admit          func(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error)
	describe       func(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error)
	repositoryRoot string
	initRepository func(context.Context, *os.File) error
	checkpoint     func(context.Context, string, string, string, uint64) error
}

// setRunnerCommands is the test writer's stub.
func (h *commandHandler) setRunnerCommands(runnerCommandOptions) {}

// tryAppendEvent is the test writer's stub.
func (r *clientRun) tryAppendEvent(context.Context, *linkv1.Event) (uint64, error) {
	return 0, nil
}

// spaceAvailable is the test writer's stub.
func (s *Store) spaceAvailable() <-chan struct{} { return nil }
