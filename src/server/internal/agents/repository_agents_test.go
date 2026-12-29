package agents

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Stage 1, part 5: the Agents part for leads in worktrees and for the repository agent.

// workLead makes a fixture lead the lead of a work project that works in a worktree of its own,
// as CreateProject stores it: the project and the lead carry the project's branch, the project
// has a merge target, and the folder is not reserved. worktree is the path that the lead's start
// reported, or empty when it reported none.
func (f *workersFixture) workLead(t *testing.T, lead reportLead, worktree string) string {
	t.Helper()
	branch := "lgtm/scripted-project-" + lead.project[len(lead.project)-6:]
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
UPDATE projects SET kind = 'work', branch = $2, merge_target = 'release' WHERE id = $1`, lead.project, branch); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE repository_folders SET held_by_agent_id = NULL WHERE id = $1", lead.folder); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE agents SET branch = $2, worktree_path = nullif($3, '') WHERE id = $1",
			lead.agent, branch, worktree)
		return err
	})
	return branch
}

func (f *workersFixture) endAgent(t *testing.T, agent reportLead, worktreeRemoved bool) {
	t.Helper()
	f.intent(t, agent, false, true)
	report := agent.ended(agent.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
	report.WorktreeRemoved = worktreeRemoved
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, agent.machine, report)
	})
}

func (f *workersFixture) stopProject(t *testing.T, projectID string) error {
	t.Helper()
	var refused error
	err := f.write(t, f.connected, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		err := f.service.StopProject(ctx, tx, projectID)
		if refusal := (*WorkerRefusal)(nil); errors.As(err, &refusal) {
			refused = err
			return nil
		}
		return err
	})
	return cmp.Or(refused, err)
}

// TestWorkersOfLeadInWorktree starts the workers of a lead that works in a worktree from that
// worktree: a worker with a branch of its own starts from it, and a worker in the lead's checkout
// shares it without a hold on the repository's folder, also after a resume.
func TestWorkersOfLeadInWorktree(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 6)
	lead := f.leadReport
	worktree := "/workspace/worktrees/" + lead.agent
	branch := f.workLead(t, lead, "")

	_, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING)

	f.workLead(t, lead, worktree)
	if record := f.record(t, lead.agent); record.GetBranch() != branch || record.GetWorktreePath() != worktree ||
		record.GetRole() != webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD {
		t.Fatalf("The agents watch showed the lead with branch %q and worktree %q, want its own.", record.GetBranch(), record.GetWorktreePath())
	}

	storetest.Exec(t, f.observer, `
UPDATE repository_folders f SET root_commits = ARRAY[$2], first_commit = $2
FROM agents a JOIN projects p ON p.id = a.project_id WHERE a.id = $1 AND f.id = p.folder_id`, lead.agent, strings.Repeat("a", 40))
	builder, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatalf("A builder of a lead in a worktree was refused: %v", err)
	}
	start := f.lastStart(t)
	if start.GetTestBaseBranch() != branch || start.GetResolvedPath() != worktree || builder.Branch == nil || start.GetWorktreeBranch() != *builder.Branch ||
		start.SharedClaimAgentId != nil {
		t.Fatalf("The builder started in %q, want a new worktree made from the lead's worktree.", start.GetResolvedPath())
	}
	// The worktree target carries the attached folder's whole set of roots, which both sides of the
	// worktree's creation compare (review 2 of issue 2033).
	roots := storetest.Scalar[[]string](t, f.observer, `
SELECT f.root_commits FROM agents a JOIN projects p ON p.id = a.project_id JOIN repository_folders f ON f.id = p.folder_id
WHERE a.id = $1`, lead.agent)
	if target := start.GetFolderTarget(); target.GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE ||
		len(roots) == 0 || !slices.Equal(target.GetRootCommits(), roots) {
		t.Fatalf("The builder's start named %v, want a worktree target with the roots %v.", target, roots)
	}

	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask,
		Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatalf("A reviewer in the checkout of a lead in a worktree was refused: %v", err)
	}
	start = f.lastStart(t)
	if start.GetResolvedPath() != worktree || start.WorktreeBranch != nil || start.GetSharedClaimAgentId() != lead.agent {
		t.Fatalf("The reviewer started in %q, want the lead's worktree with the lead's claim.", start.GetResolvedPath())
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1)", started.ID) {
		t.Fatal("A worker in the checkout of a lead in a worktree held the repository's folder.")
	}
	if got, err := WorkerOf(t.Context(), f.observer, lead.agent, started.ID); err != nil || got.Folder != worktree {
		t.Fatalf("read_worker named the folder %q (%v), want the lead's worktree.", got.Folder, err)
	}

	reviewer := f.workerReport(t, started)
	f.apply(t, reviewer.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, reviewer.machine, reviewer.started(reviewer.run))
	})
	f.endAgent(t, reviewer, false)
	if !f.record(t, reviewer.agent).GetCanResume() {
		t.Fatal("The agents watch did not offer to resume a worker in the checkout of a lead in a worktree.")
	}

	// The lead's worktree is gone, so the worker cannot share it.
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET worktree_path = NULL WHERE id = $1", lead.agent)
		return err
	})
	if _, err := f.resume(t, reviewer.agent, "carry on"); !errors.Is(err, errResumeLeadWorktree) {
		t.Fatalf("The resume of a worker whose lead's worktree is gone returned %v.", err)
	}
	f.workLead(t, lead, worktree)
	if _, err := f.resume(t, reviewer.agent, "carry on"); err != nil {
		t.Fatalf("The worker in the lead's worktree was not resumed: %v", err)
	}
	start = f.lastStart(t)
	if start.GetAgentId() != reviewer.agent || start.GetResolvedPath() != worktree || start.GetSharedClaimAgentId() != lead.agent ||
		start.WorktreeBranch != nil {
		t.Fatalf("The resumed reviewer started in %q, want the lead's worktree with the lead's claim.", start.GetResolvedPath())
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1)", reviewer.agent) {
		t.Fatal("The resumed reviewer held the repository's folder.")
	}
}

// TestLeadInWorktreeResume makes a lead's removed worktree again on the project's branch, from the
// project's merge target, without a hold on the folder, and runs a resumed lead in a kept worktree.
func TestLeadInWorktreeResume(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	worktree := "/workspace/worktrees/" + lead.agent
	branch := f.workLead(t, lead, worktree)

	f.endAgent(t, lead, true)
	if record := f.record(t, lead.agent); record.WorktreePath != nil || record.GetBranch() != branch || !record.GetCanResume() {
		t.Fatal("A stopped lead whose worktree was removed kept its path, lost its branch, or could not be resumed.")
	}
	if _, err := f.resume(t, lead.agent, "carry on"); err != nil {
		t.Fatalf("The lead with a removed worktree was not resumed: %v", err)
	}
	start := f.lastStart(t)
	if start.GetAgentId() != lead.agent || start.GetWorktreeBranch() != branch || start.GetWorktreeStartPoint() != "release" || start.GetTestBaseBranch() != "release" ||
		start.GetResolvedPath() != "/checkout/"+lead.folder || start.SharedClaimAgentId != nil ||
		start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD {
		t.Fatal("The resumed lead did not make its worktree again on the project's branch from the merge target.")
	}
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM folder_holds WHERE agent_id = $1)
    OR EXISTS (SELECT FROM repository_folders WHERE held_by_agent_id = $1)`, lead.agent) {
		t.Fatal("The resumed lead in a worktree held the repository's folder.")
	}

	// The resumed start keeps its worktree, and the next resume runs in it.
	resumed := lead
	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	resumed.run = recordsID(t)
	report := resumed.started(resumed.run)
	report.WorktreePath = &worktree
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, report)
	})
	f.endAgent(t, resumed, false)
	if _, err := f.resume(t, lead.agent, "carry on"); err != nil {
		t.Fatalf("The lead with a kept worktree was not resumed: %v", err)
	}
	if start := f.lastStart(t); start.GetResolvedPath() != worktree || start.WorktreeBranch != nil {
		t.Fatalf("The resumed lead started in %q, want its kept worktree.", start.GetResolvedPath())
	}
	g := f.lastStart(t).GetCheckoutRecovery()
	if g.GetAgentId() != lead.agent || g.GetBranch() != branch || g.GetWorktreePath() != worktree || g.GetRepositoryPath() != "/checkout/"+lead.folder || g.GetRepositoryTarget().GetFolderId() != lead.folder {
		t.Fatalf("The resumed lead lost the recovery assignment: %v", g)
	}
}

// TestRepositoryAgentRoleAndArchivedProject shows the lead of a repository project as the
// repository agent and resumes it with the repository agent's tools, and refuses to resume an
// agent of an archived project.
func TestRepositoryAgentRoleAndArchivedProject(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 6)
	agent := f.leadReport
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET kind = 'repository' WHERE id = $1", agent.project)
		return err
	})
	if role := f.record(t, agent.agent).GetRole(); role != webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT {
		t.Fatalf("The agents watch showed the lead of a repository project with the role %s.", role)
	}
	f.endAgent(t, agent, false)
	if _, err := f.resume(t, agent.agent, "carry on"); err != nil {
		t.Fatalf("The repository agent was not resumed: %v", err)
	}
	if start := f.lastStart(t); start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY {
		t.Fatalf("The resumed repository agent got the tool set %s.", start.GetToolSet())
	}

	archived := f.lead(t, f.connected, "working", true)
	f.workLead(t, archived, "/workspace/worktrees/"+archived.agent)
	f.endAgent(t, archived, false)
	if !f.record(t, archived.agent).GetCanResume() {
		t.Fatal("The agents watch did not offer to resume a stopped lead of a work project.")
	}
	f.apply(t, archived.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET archived = true WHERE id = $1", archived.project)
		return err
	})
	if f.record(t, archived.agent).GetCanResume() {
		t.Fatal("The agents watch offered to resume an agent of an archived project.")
	}
	if _, err := f.resume(t, archived.agent, "carry on"); !errors.Is(err, errResumeArchived) {
		t.Fatalf("The resume of an agent of an archived project returned %v.", err)
	}
}

// TestProjectLeadsAreNoWorkers leaves the lead of a project that the repository agent started out
// of the repository agent's worker tools, passes the lead's changes to the repository agent's
// notices, and stops the lead with its living workers through StopProject.
func TestProjectLeadsAreNoWorkers(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	agent := f.leadReport
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET kind = 'repository' WHERE id = $1", agent.project)
		return err
	})
	lead := f.lead(t, f.connected, "working", true)
	f.workLead(t, lead, "/workspace/worktrees/"+lead.agent)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET started_by_agent_id = $2 WHERE id = $1", lead.agent, agent.agent)
		return err
	})
	var changes []WorkerChange
	f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, change WorkerChange) error {
		changes = append(changes, change)
		return nil
	})

	if workers, err := ListWorkers(t.Context(), f.observer, agent.agent); err != nil || len(workers) != 0 {
		t.Fatalf("list_workers of the repository agent returned %+v (%v), want no project lead.", workers, err)
	}
	_, err := WorkerOf(t.Context(), f.observer, agent.agent, lead.agent)
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER)

	builder, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	ended, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	endedReport := f.workerReport(t, ended)
	endedReport.project = lead.project
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, endedReport.started(endedReport.run))
	})
	f.endAgent(t, endedReport, true)
	if workers, err := ListWorkers(t.Context(), f.observer, lead.agent); err != nil || len(workers) != 1 || workers[0].ID != builder.ID {
		t.Fatalf("list_workers of the project lead returned %+v (%v), want its active builder.", workers, err)
	}

	// The project lead's turn end reaches the repository agent, marked as a project lead's.
	changes = nil
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	want := WorkerChange{Kind: WorkerTurnEnded, MachineID: lead.machine, WorkerID: lead.agent, LeadID: agent.agent,
		Turn: 1, Outcome: linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ProjectLead: true}
	if len(changes) != 1 || changes[0] != want {
		t.Fatalf("The project lead's turn end passed %+v, want %+v.", changes, want)
	}

	requireWorkerRefusal(t, f.stopProject(t, agent.project), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
	requireWorkerRefusal(t, f.stopProject(t, recordsID(t)), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
	if err := f.stopProject(t, lead.project); err != nil {
		t.Fatalf("StopProject refused the project: %v", err)
	}
	stopped := storetest.Rows[string](t, f.observer, `
SELECT i.agent_id FROM agent_stop_intents i JOIN agents a ON a.id = i.agent_id AND a.start_id = i.start_id
WHERE i.owner_requested_by IS NOT NULL AND NOT i.unknown_start AND a.project_id = $1
    AND a.state NOT IN ('stopped', 'failed') ORDER BY i.agent_id`, lead.project)
	wantStopped := []string{lead.agent, builder.ID}
	if wantStopped[0] > wantStopped[1] {
		wantStopped[0], wantStopped[1] = wantStopped[1], wantStopped[0]
	}
	if len(stopped) != 2 || stopped[0] != wantStopped[0] || stopped[1] != wantStopped[1] {
		t.Fatalf("StopProject asked the stop of %v, want the lead and its living builder %v.", stopped, wantStopped)
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM agent_stop_intents WHERE agent_id = $1)", agent.agent) {
		t.Fatal("StopProject asked the stop of the repository agent.")
	}
	if err := f.stopProject(t, lead.project); err != nil {
		t.Fatalf("A second StopProject of the same project was refused: %v", err)
	}
}
