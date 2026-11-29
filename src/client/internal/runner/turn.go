package runner

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Prompt is a stub of the test writer.
func (*Runner) Prompt(context.Context, *linkv1.Prompt, func() bool) (linkv1.CommandOutcome, error) {
	return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED, nil
}

// Cancel is a stub of the test writer.
func (*Runner) Cancel(context.Context, *linkv1.CancelTurn, func() bool) (linkv1.CommandOutcome, error) {
	return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED, nil
}

// Stop is a stub of the test writer.
func (*Runner) Stop(context.Context, *linkv1.StopAgent, func() bool) (linkv1.CommandOutcome, error) {
	return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED, nil
}
