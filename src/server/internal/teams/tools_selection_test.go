package teams_test

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// selectingWorkers answers a start with the model and the effort that the registry chose.
type selectingWorkers struct {
	fakeWorkers
	model, effort string
}

func (f *selectingWorkers) StartWorker(_ context.Context, _ *store.Tx, _ string, request agents.WorkerStart) (agents.StartedWorker, error) {
	f.starts = append(f.starts, request)
	return agents.StartedWorker{ID: testWorker, Name: "Builder 1", ModelID: f.model, EffortID: f.effort}, nil
}

// start_worker passes the lead's complexity to the Agents part and returns the chosen model and
// effort, which are empty for the adapter's defaults.
func TestToolStartWorkerSelection(t *testing.T) {
	t.Parallel()
	workers := &selectingWorkers{model: "opus", effort: "xhigh"}
	f := newToolsFixture(t, "teams_selection", workers)
	reply, err := f.call(t, toolCall(testStart, "0190a000-0000-7000-8000-000000000201", &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, Task: "Review the parser.", Harness: "codex",
		Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH,
	}))
	result := reply.GetStartWorker()
	if err != nil || result.GetWorkerId() != testWorker || result.GetModelId() != "opus" || result.GetEffortId() != "xhigh" {
		t.Fatalf("start_worker returned %v, %v; want the chosen model and effort.", reply, err)
	}
	if len(workers.starts) != 1 || workers.starts[0].Complexity != linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH ||
		workers.starts[0].Harness != "codex" {
		t.Fatalf("The Agents part received %+v; want the high complexity on codex.", workers.starts)
	}

	workers.model, workers.effort = "", ""
	reply, err = f.call(t, toolCall(testStart, "0190a000-0000-7000-8000-000000000202", &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Build the parser.", Harness: "claude",
	}))
	if err != nil || reply.GetStartWorker().GetModelId() != "" || reply.GetStartWorker().GetEffortId() != "" ||
		workers.starts[1].Complexity != linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED {
		t.Fatalf("start_worker with the adapter's defaults returned %v, %v.", reply, err)
	}
}
