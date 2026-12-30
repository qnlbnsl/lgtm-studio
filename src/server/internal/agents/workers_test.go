package agents

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const workerTestTask = "Build the parser and report what changed."

// TestStartWorker stores workers of a working lead, with their names, starts, holds and first
// items, and refuses every request that breaks a rule without writing anything.
func TestStartWorker(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport

	builder, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatalf("The first builder was refused: %v", err)
	}
	if builder.Name != "Builder 1" || builder.ProjectID != lead.project {
		t.Fatalf("The first builder was named %q in project %q, want Builder 1 in the lead's project.", builder.Name, builder.ProjectID)
	}
	record := f.record(t, builder.ID)
	if record.GetRole() != webv1.AgentRole_AGENT_ROLE_BUILDER || record.GetStartedByAgentId() != lead.agent ||
		record.GetTask() != workerTestTask || record.Branch != nil || record.WorktreePath != nil ||
		record.GetState() != webv1.AgentState_AGENT_STATE_STARTING || !record.GetHoldsFolder() ||
		record.GetPermissionLevel() != webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
		t.Fatal("The agents watch did not show the builder with its role, lead, task, level and hold.")
	}
	if lead := f.record(t, lead.agent); lead.GetRole() != webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD || lead.StartedByAgentId != nil {
		t.Fatal("The lead lost its role on the agents watch.")
	}
	start := f.lastStart(t)
	if start.GetAgentId() != builder.ID || start.GetGoal() != workerTestTask || start.GetOpeningTurn() != 1 ||
		start.GetSharedClaimAgentId() != lead.agent || start.WorktreeBranch != nil || start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER ||
		start.GetResolvedPath() != "/checkout/"+lead.folder ||
		start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
		t.Fatal("The builder's StartAgent did not share its lead's claim with the task as its first turn, with the tool set of a worker.")
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM folder_holds WHERE folder_id = $1 AND agent_id = $2 AND start_id = $3)`,
		lead.folder, builder.ID, builder.StartID) {
		t.Fatal("The builder without a branch did not hold its lead's folder.")
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = 1 AND turn = 1 AND kind = 'user'
    AND text = $2 AND origin = 'agent' AND origin_agent_id = $3)`, builder.ID, workerTestTask, lead.agent) {
		t.Fatal("The builder's first item was not its task from its lead.")
	}

	branch := "feature/parser"
	second, err := f.start(t, WorkerStart{
		LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude",
		ModelID: proto.String("first"), EffortID: proto.String("first-effort"),
		PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, Branch: &branch,
	})
	if err != nil || second.Name != "Builder 2" {
		t.Fatalf("The second builder was refused or misnamed: %q, %v", second.Name, err)
	}
	start = f.lastStart(t)
	if start.GetWorktreeBranch() != branch || start.SharedClaimAgentId != nil || start.GetModelId() != "first" ||
		start.GetEffortId() != "first-effort" || start.GetPermissionLevel() != linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatal("The builder with a branch did not carry its branch, choices and level.")
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1)", second.ID) {
		t.Fatal("The builder with a branch held its lead's folder.")
	}
	if f.record(t, second.ID).GetBranch() != branch {
		t.Fatal("The agents watch did not show the builder's branch.")
	}

	before := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents")
	refusals := []struct {
		name    string
		request WorkerStart
		kind    linkv1.ToolRefusalKind
	}{
		{"BranchHeld", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Branch: &branch}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_HELD},
		{"BranchInvalid", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Branch: proto.String("a..b")}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_INVALID},
		{"LevelTooHigh", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH},
		{"ModelMissing", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, ModelID: proto.String("missing")}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE},
		{"Codex", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Harness: "codex"}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE},
		{"NoRole", WorkerStart{}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{"BlankTask", WorkerStart{Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: " \n"}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
	}
	for _, refusal := range refusals {
		t.Run(refusal.name, func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			request := refusal.request
			request.LeadID = cmp.Or(request.LeadID, lead.agent)
			request.Harness = cmp.Or(request.Harness, "claude")
			if request.Task == "" {
				request.Task = workerTestTask
			}
			_, err := f.start(t, request)
			requireWorkerRefusal(t, err, refusal.kind)
		})
	}

	reviewer, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, Harness: "claude"})
	if err != nil || reviewer.Name != "Reviewer 1" {
		t.Fatalf("The reviewer was refused or misnamed: %q, %v", reviewer.Name, err)
	}
	// The lead and three workers fill the machine's limit of four.
	_, err = f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEST_WRITER, Task: workerTestTask, Harness: "claude"})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL)
	if after := storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agents"); after != before+1 {
		t.Fatalf("The refused requests left %d agents, want %d.", after, before+1)
	}

	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	_, err = f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_TEST_WRITER, Task: workerTestTask, Harness: "claude"})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING)
}

// TestWorkerChangesAndLastAnswer passes a worker's turn end and its end to the registered
// function, in the write that applies them, and never a change of a lead.
func TestWorkerChangesAndLastAnswer(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	var changes []WorkerChange
	f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		// The change sees the write that applies it.
		var state string
		if err := tx.QueryRow(ctx, "SELECT state FROM agents WHERE id = $1", change.WorkerID).Scan(&state); err != nil {
			return err
		}
		change.State = state
		changes = append(changes, change)
		return nil
	})

	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	report := worker.started(worker.run)
	report.WorktreePath = proto.String("/workspace/ignored")
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, report)
	})
	if record := f.record(t, worker.agent); record.GetState() != webv1.AgentState_AGENT_STATE_WORKING || record.WorktreePath != nil {
		t.Fatal("A worker without a branch did not start working, or kept a worktree path.")
	}
	f.agentText(t, worker.agent, 1, "first é")
	f.agentText(t, worker.agent, 1, "second")
	interim, err := f.service.ReadWorker(t.Context(), f.observer, lead.agent, worker.agent)
	if err != nil || interim.Progress != "second" || interim.ProgressAt == nil || interim.TurnStartedAt == nil || interim.ProgressCut {
		t.Fatalf("Missing first-turn progress: %+v, %v", interim, err)
	}
	if _, err := f.service.ReadWorker(t.Context(), f.observer, worker.agent, worker.agent); err == nil {
		t.Fatal("An unrelated caller could read live progress.")
	}
	if answer, cut, err := LastAnswer(t.Context(), f.observer, worker.agent, 100); err != nil || answer != "" || cut {
		t.Fatalf("A worker without a finished turn had the last answer %q.", answer)
	}

	f.turnEnd(t, worker, worker.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	want := WorkerChange{Kind: WorkerTurnEnded, MachineID: worker.machine, WorkerID: worker.agent, LeadID: lead.agent,
		Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, State: "idle"}
	if len(changes) != 1 || changes[0] != want {
		t.Fatalf("The turn ends passed %+v, want only the worker's finished turn.", changes)
	}
	if answer, cut, err := LastAnswer(t.Context(), f.observer, worker.agent, 100); err != nil || answer != "first é\n\nsecond" || cut {
		t.Fatalf("The last answer was %q, cut %t (%v).", answer, cut, err)
	}
	if answer, cut, err := LastAnswer(t.Context(), f.observer, worker.agent, 7); err != nil || answer != "first " || !cut {
		t.Fatalf("The cut last answer was %q, cut %t; want it cut before the split character.", answer, cut)
	}

	after, err := f.service.ReadWorker(t.Context(), f.observer, lead.agent, worker.agent)
	if err != nil || after.Progress != "" || after.ProgressAt != nil || after.TurnStartedAt != nil {
		t.Fatalf("A finished turn still had progress: %+v, %v", after, err)
	}
	workers, err := ListWorkers(t.Context(), f.observer, lead.agent)
	if err != nil || len(workers) != 1 || workers[0].ID != worker.agent || workers[0].Name != "Builder 1" ||
		workers[0].Folder != "/checkout/"+lead.folder || workers[0].State != webv1.AgentState_AGENT_STATE_IDLE {
		t.Fatalf("ListWorkers returned %+v (%v).", workers, err)
	}

	other := f.lead(t, f.connected, "working", true)
	stop := func(leadID string) error {
		var refused error
		err := f.write(t, worker.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
			err := f.service.StopWorker(ctx, tx, worker.machine, leadID, worker.agent)
			if refusal := (*WorkerRefusal)(nil); errors.As(err, &refusal) {
				refused = err
				return nil
			}
			return err
		})
		return cmp.Or(refused, err)
	}
	requireWorkerRefusal(t, stop(other.agent), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER)
	if err := stop(lead.agent); err != nil {
		t.Fatalf("The lead could not stop its worker: %v", err)
	}
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	want = WorkerChange{Kind: WorkerEnded, MachineID: worker.machine, WorkerID: worker.agent, LeadID: lead.agent, Turn: 1, State: "stopped"}
	if len(changes) != 2 || changes[1] != want {
		t.Fatalf("The worker's end passed %+v, want %+v.", changes, want)
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1)", worker.agent) {
		t.Fatal("The stopped worker kept its hold on the lead's folder.")
	}
	requireWorkerRefusal(t, stop(lead.agent), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED)
}

// TestResumeBesideWorkers resumes a lead while its own worker holds the folder, and a worker
// while its lead holds it. Each shares the folder only with its group, and can_resume agrees.
func TestResumeBesideWorkers(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})

	f.intent(t, lead, false, true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if !f.record(t, lead.agent).GetCanResume() {
		t.Fatal("A stopped lead could not be resumed while only its own worker held the folder.")
	}
	if _, err := f.resume(t, lead.agent, "carry on"); err != nil {
		t.Fatalf("The lead was not resumed beside its own worker: %v", err)
	}
	if start := f.lastStart(t); start.GetAgentId() != lead.agent || start.SharedClaimAgentId != nil {
		t.Fatal("The resumed lead's start shared a claim.")
	}
	if !storetest.Scalar[bool](t, f.observer, "SELECT held_by_agent_id = $2 FROM repository_folders WHERE id = $1", lead.folder, lead.agent) {
		t.Fatal("The resumed lead did not hold its folder.")
	}

	f.intent(t, worker, false, true)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if !f.record(t, worker.agent).GetCanResume() {
		t.Fatal("A stopped worker could not be resumed while only its lead held the folder.")
	}
	if _, err := f.resume(t, worker.agent, ""); err != nil {
		t.Fatalf("The worker was not resumed beside its lead: %v", err)
	}
	start := f.lastStart(t)
	if start.GetAgentId() != worker.agent || start.GetSharedClaimAgentId() != lead.agent ||
		start.GetResumeSessionId() != "scripted-session" || start.GetResolvedPath() != "/checkout/"+lead.folder {
		t.Fatal("The resumed worker did not share its lead's claim in the saved session.")
	}
	newStart := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", worker.agent)
	if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1 AND start_id = $2)", worker.agent, newStart) ||
		storetest.Scalar[string](t, f.observer, "SELECT held_by_agent_id FROM repository_folders WHERE id = $1", lead.folder) != lead.agent {
		t.Fatal("The resumed worker did not hold the folder beside its lead.")
	}
}

// A lead that ended gave its place away. Its resume needs a free one.
func TestResumeNeedsAFreePlace(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 2)
	lead := f.leadReport
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	f.intent(t, lead, false, true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	limit := func(value uint32) {
		t.Helper()
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.registry.ApplyFacts(ctx, tx, lead.machine, &linkv1.Facts{Os: "Linux", AgentLimit: value})
		})
	}
	limit(1)
	if _, err := f.resume(t, lead.agent, "carry on"); !errors.Is(err, errChatCapacity) {
		t.Fatalf("A resume on a full machine returned %v.", err)
	}
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", lead.agent); state != "stopped" {
		t.Fatalf("The refused resume left the lead %s.", state)
	}
	limit(2)
	if _, err := f.resume(t, lead.agent, "carry on"); err != nil {
		t.Fatalf("The last free place was refused: %v", err)
	}
}

func TestValidWorkerBranch(t *testing.T) {
	t.Parallel()
	for _, branch := range []string{"main", "feature/parser", "fix-1.2", "a/b/c", "ünïcode"} {
		if !validWorkerBranch(branch) {
			t.Errorf("The branch %q was refused.", branch)
		}
	}
	long := make([]byte, 256)
	for i := range long {
		long[i] = 'a'
	}
	for _, branch := range []string{"", "-x", "/x", "x/", "x.", "a..b", "a//b", "a@{b", "@", "HEAD", "a b",
		"a~b", "a^b", "a:b", "a?b", "a*b", "a[b", "a\\b", "a\x01b", ".x", "a/.x", "x.lock", "a/x.lock/b", string(long)} {
		if validWorkerBranch(branch) {
			t.Errorf("The branch %q was accepted.", branch)
		}
	}
}

type workersFixture struct {
	*actionsFixture
	leadReport reportLead
}

// newWorkersFixture makes a connected machine with an agent limit, a signed-in Claude Code, and
// a working lead that holds its folder.
func newWorkersFixture(t *testing.T, limit uint32) *workersFixture {
	t.Helper()
	f := newActionsFixture(t)
	f.service.commands = resumeCommandFixture{f.commands}
	f.saveChoice(t, f.connected)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyFacts(ctx, tx, f.connected, &linkv1.Facts{Os: "Linux", AgentLimit: limit}); err != nil {
			return err
		}
		// The machine's inventory has arrived, so its start gate is open, as can_resume requires.
		_, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", f.connected)
		return err
	})
	return &workersFixture{actionsFixture: f, leadReport: f.lead(t, f.connected, "working", true)}
}

func (f *workersFixture) start(t *testing.T, request WorkerStart) (StartedWorker, error) {
	t.Helper()
	// A refusal is read inside the write, as the Teams part reads it, because the store keeps
	// only its own errors.
	var worker StartedWorker
	var refused error
	err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		var err error
		worker, err = f.service.StartWorker(ctx, tx, f.connected, request)
		if refusal := (*WorkerRefusal)(nil); errors.As(err, &refusal) {
			refused = err
			return nil
		}
		return err
	})
	return worker, cmp.Or(refused, err)
}

func (f *workersFixture) resume(t *testing.T, agentID, message string) (int64, error) {
	t.Helper()
	var turn int64
	err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		var err error
		turn, err = f.service.resumeAgent(ctx, tx, agentID, message)
		return err
	})
	return turn, err
}

func (f *workersFixture) workerReport(t *testing.T, worker StartedWorker) reportLead {
	t.Helper()
	lead := f.leadReport
	return reportLead{machine: lead.machine, agent: worker.ID, start: worker.StartID, run: recordsID(t),
		project: lead.project, repository: lead.repository, folder: lead.folder}
}

func (f *workersFixture) record(t *testing.T, agentID string) *webv1.Agent {
	t.Helper()
	record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", agentID))
	if err != nil {
		t.Fatalf("The agents watch could not read agent %s: %v", agentID, err)
	}
	if err := f.service.loadCanResume(t.Context(), f.observer, record); err != nil {
		t.Fatal(err)
	}
	return record
}

func (f *workersFixture) lastStart(t *testing.T) *linkv1.StartAgent {
	t.Helper()
	starts := f.resumeStarts(t, f.connected)
	if len(starts) == 0 {
		t.Fatal("No StartAgent was queued.")
	}
	return starts[len(starts)-1].GetStartAgent()
}

// agentText stores an agent answer in a turn, as the output of the machine would.
func (f *workersFixture) agentText(t *testing.T, agentID string, turn int64, text string) {
	t.Helper()
	machine := f.connected
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING last_item_number, thread_revision
)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
SELECT $1, last_item_number, $2, transaction_timestamp(), thread_revision, 'agent', $3 FROM next`, agentID, turn, text)
		return err
	})
}

func requireWorkerRefusal(t *testing.T, err error, kind linkv1.ToolRefusalKind) {
	t.Helper()
	var refusal *WorkerRefusal
	if !errors.As(err, &refusal) || refusal.Kind != kind || refusal.Sentence == "" {
		t.Fatalf("The request returned %v, want a refusal of kind %s.", err, kind)
	}
}

func TestWorkerHistory(t *testing.T) {
	t.Parallel()
	t.Run("shared", func(t *testing.T) {
		t.Parallel()
		testWorkerHistory(t, true)
	})
	t.Run("private", func(t *testing.T) {
		t.Parallel()
		testWorkerHistory(t, false)
	})
}
func testWorkerHistory(t *testing.T, shared bool) {
	f := newWorkersFixture(t, 6)
	r := WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: "Check the submission.", Harness: "claude", InLeadCheckout: true, PermissionLevel: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}
	if !shared {
		r.InLeadCheckout = false
		r.Review = &ReviewChoice{SubjectVendor: "openai", StartPoint: strings.Repeat("b", 40)}
	}
	first, err := f.start(t, r)
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, first)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	if err := f.db.Migrate(t.Context(), append(workersParts(), board.Migrations())...); err != nil {
		t.Fatal(err)
	}
	b := board.New(f.db, f.registry, nil)
	storetest.Exec(t, f.observer, "INSERT INTO worker_retirements(agent_id) VALUES ($1)", worker.agent)
	var stops int
	stop := func(ctx context.Context, tx *store.Tx, machine, lead, id string) error {
		stops++
		return f.service.StopWorker(ctx, tx, machine, lead, id)
	}
	if err := b.RetireCompleted(t.Context(), stop); err != nil || stops != 0 {
		t.Fatalf("working reviewer stopped: %d (%v)", stops, err)
	}
	f.turnEnd(t, worker, worker.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	for range 2 {
		if err := b.RetireCompleted(t.Context(), stop); err != nil || stops != 1 {
			t.Fatalf("idle reviewer should stop once: %d (%v)", stops, err)
		}
	}
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if list, err := ListWorkers(t.Context(), f.observer, r.LeadID); err != nil || len(list) != 0 {
		t.Fatalf("active workers: %v (%v)", list, err)
	}
	f.service.WorkerBoard = b
	storetest.Exec(t, f.observer, `INSERT INTO sprints (id,project_id,repository_id,number,name,goal,priority,phase_id,lane,rank,depends_on,plan,workflow_sha256)
	VALUES ('s',$1,'repo',1,'Review','Review',1,'build',1,1,'{}','',decode(repeat('00',32),'hex'))`, first.ProjectID)
	storetest.Exec(t, f.observer, `INSERT INTO tasks(id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,holder_agent_id,added_by_owner,files_changed)
	VALUES ('repair',$1,'s',1,'Review','Check',3,'{}','{}','',1,'blocked',$2,false,'{}')`, first.ProjectID, first.ID)
	if list, err := f.service.ListWorkers(t.Context(), f.observer, r.LeadID); err != nil || len(list) != 1 || list[0].ID != first.ID {
		t.Fatalf("lost stopped holder: %v (%v)", list, err)
	}
	storetest.Exec(t, f.observer, "UPDATE tasks SET state='queued',holder_agent_id=NULL WHERE id='repair'")
	if list, err := f.service.ListWorkers(t.Context(), f.observer, r.LeadID); err != nil || len(list) != 0 {
		t.Fatalf("retained released holder: %v (%v)", list, err)
	}
	if _, err := WorkerOf(t.Context(), f.observer, r.LeadID, first.ID); err != nil {
		t.Fatal(err)
	}
	other, err := f.start(t, r)
	if err != nil {
		t.Fatal(err)
	}
	if other.Name != first.Name || other.ID == first.ID || f.lastStart(t).GetResumeSessionId() != "" {
		t.Fatal("Unrelated work did not get a clean session in the released position.")
	}
	if !shared {
		r.Review.StartPoint = strings.Repeat("d", 40)
	}
	r.PreviousReviewer = first.ID
	r.Task = "Verify the repair using new evidence."
	again, err := f.start(t, r)
	if err != nil {
		t.Fatal(err)
	}
	start := f.lastStart(t)
	if !shared && (start.GetWorktreeStartPoint() != r.Review.StartPoint || start.GetWorktreeBranch() == "" || start.GetWorktreeBranch() == *first.Branch) {
		t.Fatal("The private reviewer did not start on a clean branch at the repaired commit.")
	}
	if again.ID != first.ID || again.StartID == first.StartID || again.Name == other.Name || start.GetResumeSessionId() != "scripted-session" || start.GetGoal() != r.Task || start.OpeningTurn <= 1 {
		t.Fatalf("Review did not resume separately: %s %s turn %d, resumed %t", again.ID, again.Name, start.OpeningTurn, start.GetResumeSessionId() != "")
	}
}

// Two starts race for the last place of a machine. One gets it, and the other hears that the
// machine is full.
func TestLastPlaceGoesToOneStart(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 2)
	errs := make([]error, 2)
	var group sync.WaitGroup
	for i := range errs {
		group.Go(func() {
			_, errs[i] = f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
				Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
		})
	}
	group.Wait()
	refused := 0
	for _, err := range errs {
		var refusal *WorkerRefusal
		switch {
		case err == nil:
		case errors.As(err, &refusal) && refusal.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL:
			refused++
		default:
			t.Fatal(err)
		}
	}
	if workers := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agents WHERE started_by_agent_id = $1", f.leadReport.agent); refused != 1 || workers != 1 {
		t.Fatalf("Two starts for one place gave %d workers and %d refusals.", workers, refused)
	}
}

func TestImportReviewerNamesSurviveStops(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 6)
	lead := f.leadReport
	r := WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true, AssignmentSprintID: "s", AssignmentLabel: "1. Capture pages"}
	one, err := f.start(t, r)
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, "UPDATE projects SET import_request_id='import' WHERE id=$1", lead.project)
	storetest.Exec(t, f.observer, "UPDATE agents SET state='stopped',active_turn=NULL WHERE id=$1", one.ID)
	if a := f.record(t, one.ID); a.ReviewTeamId == "" || a.GetAssignmentSprintId() != "s" || a.GetStartedByAgentId() != lead.agent {
		t.Fatal(a)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		for _, parent := range []string{lead.agent, "another-team"} {
			next, err := workerLabel(ctx, tx, lead.project, parent, "reviewer", "Reviewer", "")
			if err != nil || next == one.Name {
				t.Fatal(next, err)
			}
		}
		reopened, err := workerLabel(ctx, tx, lead.project, lead.agent, "reviewer", "Reviewer", one.Name)
		if err != nil || reopened != one.Name {
			t.Fatal(reopened, err)
		}
		// Discovery must be able to lock the project while a start holds settings.
		if _, err := f.observer.Exec(ctx, "SELECT id FROM projects WHERE id=$1 FOR UPDATE NOWAIT", lead.project); err != nil {
			t.Fatal("allocating a reviewer name locked the project", err)
		}
		return nil
	})
}
