package actions

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestPublicFileCopiesDispatchDescriptions(t *testing.T) {
	t.Parallel()
	file := publicFile(&linkv1.ActionFile{DispatchInputs: []*linkv1.DispatchInput{
		{Name: "label", Description: "The label of the completed run."},
		{Name: "flag"},
	}})
	fields := file.GetDispatchInputs()
	if len(fields) != 2 {
		t.Fatalf("The public listing has %d inputs, want 2.", len(fields))
	}
	if got := fields[0].GetDescription(); got != "The label of the completed run." {
		t.Errorf("The public description is %q, want the description the runner sent.", got)
	}
	if got := fields[1].GetDescription(); got != "" {
		t.Errorf("The public flag has description %q, want none.", got)
	}
}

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
