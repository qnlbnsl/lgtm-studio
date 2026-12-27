package actions

import (
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestCancelledJobKeepsTheInterruptedStepState(t *testing.T) {
	t.Parallel()
	const (
		failed    = lgtmv1.RunState_RUN_STATE_FAILED
		cancelled = lgtmv1.RunState_RUN_STATE_CANCELLED
		passed    = lgtmv1.RunState_RUN_STATE_PASSED
		skipped   = lgtmv1.RunState_RUN_STATE_SKIPPED
	)
	for _, test := range []struct {
		name   string
		states []lgtmv1.RunState
		want   lgtmv1.RunState
	}{
		{"interrupted after a failure", []lgtmv1.RunState{failed, cancelled, skipped}, cancelled},
		{"failed earlier", []lgtmv1.RunState{failed, skipped}, failed},
		{"passed earlier", []lgtmv1.RunState{passed}, passed},
		{"never started", []lgtmv1.RunState{skipped, skipped}, skipped},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			steps := make([]*lgtmv1.RunStep, 0, len(test.states))
			for _, state := range test.states {
				steps = append(steps, &lgtmv1.RunStep{State: state})
			}
			if got := jobState(steps, cancelled); got != test.want {
				t.Errorf("The job state is %s, want %s.", got, test.want)
			}
		})
	}
}
