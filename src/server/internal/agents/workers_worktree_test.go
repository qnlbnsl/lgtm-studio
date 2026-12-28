package agents

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestWorkerWorktreeChoice gives a worker without a branch a worktree on a branch that the server
// chose, keeps the lead's checkout for a worker that asks for it, and refuses a request that names
// both a branch and the lead's checkout.
func TestWorkerWorktreeChoice(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 5)
	lead := f.leadReport

	builder, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatalf("A builder without a branch was refused: %v", err)
	}
	want := "lgtm/builder-1-" + builder.ID[len(builder.ID)-6:]
	if builder.Branch == nil || *builder.Branch != want {
		t.Fatalf("The builder's answer named the branch %v, want %q.", builder.Branch, want)
	}
	if got := f.record(t, builder.ID).GetBranch(); got != want {
		t.Fatalf("The agents watch showed the branch %q, want %q.", got, want)
	}
	start := f.lastStart(t)
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER {
		t.Fatalf("The builder got the tool set %s, want the worker set.", start.GetToolSet())
	}
	if start.GetAgentId() != builder.ID || start.GetWorktreeBranch() != want || start.SharedClaimAgentId != nil {
		t.Fatal("The builder's StartAgent did not carry the server's branch without a shared claim.")
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1)", builder.ID) {
		t.Fatal("A builder in a worktree of its own held its lead's folder.")
	}

	writer, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEST_WRITER, Task: workerTestTask, Harness: "claude"})
	if err != nil || writer.Branch == nil || *writer.Branch != "lgtm/test-writer-1-"+writer.ID[len(writer.ID)-6:] {
		t.Fatalf("The test writer got the branch %v (%v), want one named after Test writer 1.", writer.Branch, err)
	}

	reviewer, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask,
		Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatalf("A reviewer in the lead's checkout was refused: %v", err)
	}
	if reviewer.Branch != nil || f.record(t, reviewer.ID).Branch != nil {
		t.Fatal("A reviewer in the lead's checkout was given a branch.")
	}
	start = f.lastStart(t)
	if start.WorktreeBranch != nil || start.GetSharedClaimAgentId() != lead.agent || start.GetResolvedPath() != "/checkout/"+lead.folder {
		t.Fatal("The reviewer's StartAgent did not share its lead's claim in the lead's folder.")
	}
	if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1 AND start_id = $2)",
		reviewer.ID, reviewer.StartID) {
		t.Fatal("The reviewer in the lead's checkout did not hold the lead's folder.")
	}
	folder, err := WorkerOf(t.Context(), f.observer, lead.agent, reviewer.ID)
	if err != nil || folder.Folder != "/checkout/"+lead.folder {
		t.Fatalf("read_worker named the folder %q (%v) for a worker in the lead's checkout.", folder.Folder, err)
	}

	before := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents")
	_, err = f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask,
		Harness: "claude", InLeadCheckout: true, Branch: proto.String("feature/both")})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	if after := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents"); after != before {
		t.Fatal("A refused request with a branch and the lead's checkout stored a worker.")
	}
}

// TestWorkerWorktreeRemoved clears a worker's worktree path when a report of its current start
// says that the runner removed the worktree, keeps the path of a kept worktree, and lets
// read_worker return an empty folder once the worktree is gone. A resume makes the worktree again
// on the stored branch.
func TestWorkerWorktreeRemoved(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport

	startWorker := func() reportLead {
		t.Helper()
		started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		worker := f.workerReport(t, started)
		report := worker.started(worker.run)
		report.WorktreePath = proto.String("/workspace/worktrees/" + worker.agent)
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, worker.machine, report)
		})
		return worker
	}
	end := func(worker reportLead, removed bool) {
		t.Helper()
		f.intent(t, worker, false, true)
		report := worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		report.WorktreeRemoved = removed
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, worker.machine, report)
		})
	}

	clean := startWorker()
	if got, err := WorkerOf(t.Context(), f.observer, lead.agent, clean.agent); err != nil || got.Folder != "/workspace/worktrees/"+clean.agent {
		t.Fatalf("read_worker named the folder %q (%v), want the worker's worktree.", got.Folder, err)
	}
	branch := f.record(t, clean.agent).GetBranch()
	end(clean, true)
	record := f.record(t, clean.agent)
	if record.GetState() != webv1.AgentState_AGENT_STATE_STOPPED || record.WorktreePath != nil || record.GetBranch() != branch {
		t.Fatal("A stopped worker whose worktree was removed kept its worktree path, or lost its branch.")
	}
	if got, err := WorkerOf(t.Context(), f.observer, lead.agent, clean.agent); err != nil || got.Folder != "" {
		t.Fatalf("read_worker named the folder %q (%v) for a removed worktree, want none.", got.Folder, err)
	}

	kept := startWorker()
	end(kept, false)
	if f.record(t, kept.agent).GetWorktreePath() != "/workspace/worktrees/"+kept.agent {
		t.Fatal("A kept worktree lost its path.")
	}

	// The resume of the removed worktree makes it again on the stored branch.
	if _, err := f.resume(t, clean.agent, "carry on"); err != nil {
		t.Fatalf("The worker with a removed worktree was not resumed: %v", err)
	}
	start := f.lastStart(t)
	if start.GetAgentId() != clean.agent || start.GetWorktreeBranch() != branch || start.SharedClaimAgentId != nil {
		t.Fatal("The resumed worker did not make its worktree again on its branch.")
	}

	// The resume of the kept worktree runs in it. A start that fails after the runner removed the
	// worktree clears the path too.
	if _, err := f.resume(t, kept.agent, "carry on"); err != nil {
		t.Fatalf("The worker with a kept worktree was not resumed: %v", err)
	}
	if start := f.lastStart(t); start.GetResolvedPath() != "/workspace/worktrees/"+kept.agent || start.WorktreeBranch != nil {
		t.Fatal("The resumed worker did not run in its kept worktree.")
	}
	resumedStart := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", kept.agent)
	stale := &linkv1.AgentStartFailed{AgentId: kept.agent, StartId: kept.start, RunId: recordsID(t),
		Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, WorktreeRemoved: true}
	f.apply(t, kept.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, kept.machine, stale)
	})
	if f.record(t, kept.agent).WorktreePath == nil {
		t.Fatal("A report of an earlier start cleared the worktree path.")
	}
	failed := &linkv1.AgentStartFailed{AgentId: kept.agent, StartId: resumedStart, RunId: recordsID(t),
		Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, WorktreeRemoved: true}
	f.apply(t, kept.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, kept.machine, failed)
	})
	if record := f.record(t, kept.agent); record.GetState() != webv1.AgentState_AGENT_STATE_FAILED || record.WorktreePath != nil {
		t.Fatal("A failed start whose worktree was removed kept the worktree path.")
	}
}
