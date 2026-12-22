package teams_test

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// branchWorkers answers a start with the branch that the Agents part chose.
type branchWorkers struct {
	fakeWorkers
	branch *string
}

func (f *branchWorkers) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request agents.WorkerStart) (agents.StartedWorker, error) {
	started, err := f.fakeWorkers.StartWorker(ctx, tx, machineID, request)
	started.Branch = f.branch
	return started, err
}

// start_worker passes the choice of the lead's checkout to the Agents part, and its answer names
// the worker's branch, or no branch for a worker in the lead's checkout.
func TestStartWorkerBranchAnswer(t *testing.T) {
	t.Parallel()
	workers := &branchWorkers{branch: proto.String("lgtm/builder-1-3fa9c2")}
	f := newToolsFixture(t, "teams_worktree", workers)

	chosen, err := f.call(t, toolCall(testStart, "0190a000-0000-7000-8000-0000000000c1", &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Build the parser.", Harness: "claude",
	}))
	if err != nil || chosen.GetStartWorker().Branch == nil || chosen.GetStartWorker().GetBranch() != "lgtm/builder-1-3fa9c2" {
		t.Fatalf("start_worker returned %v, %v; want the server's branch in the answer.", chosen, err)
	}
	if len(workers.starts) != 1 || workers.starts[0].InLeadCheckout || workers.starts[0].Branch != nil {
		t.Fatalf("The Agents part received %+v, want a start without a branch outside the lead's checkout.", workers.starts)
	}

	workers.branch = nil
	beside, err := f.call(t, toolCall(testStart, "0190a000-0000-7000-8000-0000000000c2", &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, Task: "Review the parser.", Harness: "claude", InLeadCheckout: true,
	}))
	if err != nil || beside.GetStartWorker().Branch != nil {
		t.Fatalf("start_worker returned %v, %v; want no branch for a worker in the lead's checkout.", beside, err)
	}
	if len(workers.starts) != 2 || !workers.starts[1].InLeadCheckout {
		t.Fatal("The Agents part did not receive the choice of the lead's checkout.")
	}
}
