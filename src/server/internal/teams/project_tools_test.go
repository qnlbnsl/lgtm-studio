package teams_test

import (
	"context"
	"fmt"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

const (
	testWorkLead    = "0190a000-0000-7000-8000-000000000011"
	testProject     = "0190a000-0000-7000-8000-000000000012"
	testOtherCaller = "0190a000-0000-7000-8000-000000000013"
)

// fakeRepositories stands in for the Projects and Agents parts behind the repository agent's tools.
type fakeRepositories struct {
	starts          []projects.AgentProjectStart
	list            []projects.AgentProject
	includeArchived bool
	project         projects.AgentProject
	messages        []string
	planErr         error
}

// StartProject starts the lead that the model policy chose. The machine offers only the harness claude.
func (f *fakeRepositories) StartProject(_ context.Context, _ *store.Tx, start projects.AgentProjectStart) (projects.AgentProjectStarted, error) {
	if start.Harness != "claude" {
		return projects.AgentProjectStarted{}, projects.ErrLeadChoiceUnavailable
	}
	f.starts = append(f.starts, start)
	return projects.AgentProjectStarted{ProjectID: testProject, Name: "Import the data", LeadID: testWorkLead, Branch: "lgtm/import",
		Resolution: &webv1.ModelResolution{Selection: &webv1.ModelSelection{Harness: "claude", ModelId: "opus", EffortId: "high"}}}, nil
}

func (f *fakeRepositories) ListProjects(_ context.Context, _ *store.Tx, _ string, includeArchived bool) ([]projects.AgentProject, error) {
	f.includeArchived = includeArchived
	return f.list, nil
}

func (f *fakeRepositories) ReadProject(_ context.Context, _ *store.Tx, _, projectID string) (projects.AgentProject, error) {
	if projectID != f.project.ID {
		return projects.AgentProject{}, projects.ErrAgentProjectUnknown
	}
	return f.project, nil
}

func (f *fakeRepositories) MessageLead(_ context.Context, _ *store.Tx, _, _, _, text string) (agents.DeliveredMessage, error) {
	f.messages = append(f.messages, text)
	return agents.DeliveredMessage{Turn: 4, Item: 4}, nil
}

func (f *fakeRepositories) StopProject(context.Context, *store.Tx, string) error { return nil }

func (f *fakeRepositories) MergeProject(context.Context, *store.Tx, string, string, string) (linkv1.MergeProjectOutcome, error) {
	return linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER, nil
}

func (f *fakeRepositories) ArchiveProject(context.Context, *store.Tx, string, string) error {
	return projects.ErrAgentProjectUnknown
}

func (f *fakeRepositories) RestoreProject(_ context.Context, _ *store.Tx, repository, id string) error {
	if id != testProject || repository == "" {
		return projects.ErrAgentProjectUnknown
	}
	return nil
}

func (f *fakeRepositories) DeleteProject(_ context.Context, _ *store.Tx, repository, id string) error {
	if id != testProject || repository == "" {
		return projects.ErrAgentProjectUnknown
	}
	return nil
}

func (f *fakeRepositories) ListPlan(context.Context, *store.Tx, string) ([]*linkv1.PlanLine, error) {
	return nil, nil
}

func (f *fakeRepositories) SetPlanGoal(context.Context, *store.Tx, string, *linkv1.SetPlanGoalRequest) (string, error) {
	return "", f.planErr
}

func (f *fakeRepositories) RemovePlanGoal(context.Context, *store.Tx, string, string) error {
	return nil
}

// repositoryCall builds a tool call of the repository agent's tools.
func repositoryCall(agentID string, n int, tool any) *linkv1.CallToolRequest {
	req := &linkv1.CallToolRequest{AgentId: agentID, StartId: testStart, RunId: testRun,
		CallId: fmt.Sprintf("0190a000-0000-7000-8000-0000000002%02d", n)}
	switch tool := tool.(type) {
	case *linkv1.StartProjectRequest:
		req.Tool = &linkv1.CallToolRequest_StartProject{StartProject: tool}
	case *linkv1.ListProjectsRequest:
		req.Tool = &linkv1.CallToolRequest_ListProjects{ListProjects: tool}
	case *linkv1.MessageProjectRequest:
		req.Tool = &linkv1.CallToolRequest_MessageProject{MessageProject: tool}
	case *linkv1.MergeProjectRequest:
		req.Tool = &linkv1.CallToolRequest_MergeProject{MergeProject: tool}
	case *linkv1.RestoreProjectRequest:
		req.Tool = &linkv1.CallToolRequest_RestoreProject{RestoreProject: tool}
	case *linkv1.DeleteProjectRequest:
		req.Tool = &linkv1.CallToolRequest_DeleteProject{DeleteProject: tool}
	case *linkv1.ArchiveProjectRequest:
		req.Tool = &linkv1.CallToolRequest_ArchiveProject{ArchiveProject: tool}
	case *linkv1.SetPlanGoalRequest:
		req.Tool = &linkv1.CallToolRequest_SetPlanGoal{SetPlanGoal: tool}
	}
	return req
}

// Stage 1, part 5: only the working agent of a repository has the tools of projects and of the
// plan. A project's lead starts with a narrowed level and the registry's first choice for a lead
// that the machine offers, and the Projects part's refusals reach the agent as fixed refusals.
func TestRepositoryAgentTools(t *testing.T) {
	t.Parallel()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_repository_tools"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, sql, args...)
			return err
		}); err != nil {
			t.Fatalf("The stand-in tables could not change: %v", err)
		}
	}
	exec(`
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, kind text, archived boolean NOT NULL, import_status integer DEFAULT 1, import_end_requested boolean DEFAULT false, lead_agent_id text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, role text NOT NULL,
    state text NOT NULL, permission_level integer NOT NULL, requested_level integer, started_by_agent_id text, session_id text);
INSERT INTO projects VALUES ('repo-p', 'r1', 'repository', false), ('work-p', 'r1', 'work', false), ('old-p', 'r1', 'repository', true)`)
	exec(`
INSERT INTO agents VALUES ($1, 'repo-p', $3, 'lead', 'working', 5), ($2, 'work-p', $3, 'lead', 'working', 5),
    ($4, 'old-p', $3, 'lead', 'working', 5)`, testLead, testWorkLead, testMachine, testOtherCaller)
	if err := db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	workflowtest.RoleTexts(t, db)
	repositories := &fakeRepositories{}
	part := teams.NewWithWorkers(&fakeWorkers{})
	part.SetRepositories(repositories)
	f := toolsFixture{db: db, part: part}
	refusal := func(t *testing.T, reply *linkv1.CallToolResponse, err error, want linkv1.ToolRefusalKind) {
		t.Helper()
		if err != nil || reply.GetRefusal().GetKind() != want || reply.GetRefusal().GetSentence() == "" {
			t.Fatalf("The call returned %v, %v; want the refusal %v with a sentence.", reply, err, want)
		}
	}
	start := &linkv1.StartProjectRequest{Goal: "Import the data", Harness: "claude",
		Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH}

	t.Run("OnlyTheRepositoryAgent", func(t *testing.T) {
		// Serial. The cases share the team fixture and its records.
		reply, err := f.call(t, repositoryCall(testWorkLead, 1, &linkv1.ListProjectsRequest{}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED)
		reply, err = f.call(t, repositoryCall(testOtherCaller, 2, &linkv1.ListProjectsRequest{}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT)
		exec("UPDATE agents SET state = 'idle' WHERE id = $1", testLead)
		reply, err = f.call(t, repositoryCall(testLead, 3, &linkv1.ListProjectsRequest{}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING)
		exec("UPDATE agents SET state = 'working' WHERE id = $1", testLead)
	})

	t.Run("StartProject", func(t *testing.T) {
		// Serial. The cases share the team fixture and its records.
		reply, err := f.call(t, repositoryCall(testLead, 4, start))
		got := reply.GetStartProject()
		if err != nil || got.GetProjectId() != testProject || got.GetLeadId() != testWorkLead ||
			got.GetModelId() != "opus" || got.GetEffortId() != "high" || got.GetModelResolution().GetSelection().GetHarness() != "claude" {
			t.Fatalf("start_project returned %v, %v; want the project with the model that the policy chose.", reply, err)
		}
		if len(repositories.starts) != 1 {
			t.Fatalf("The project started %d times, want once.", len(repositories.starts))
		}
		started := repositories.starts[0]
		if started.StartedBy != testLead || started.RepositoryID != "r1" || started.MachineID != testMachine ||
			started.Permission != webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW {
			t.Errorf("The project started as %+v, want the caller's repository and machine and automatic review.", started)
		}
	})

	t.Run("StartProjectRefusals", func(t *testing.T) {
		// Serial. The cases share the team fixture and its records.
		exec("UPDATE agents SET permission_level = 3 WHERE id = $1", testLead)
		defer exec("UPDATE agents SET permission_level = 5 WHERE id = $1", testLead)
		wider := &linkv1.StartProjectRequest{Goal: start.Goal, Harness: "claude",
			PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW.Enum()}
		reply, err := f.call(t, repositoryCall(testLead, 5, wider))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH)
		reply, err = f.call(t, repositoryCall(testLead, 6, &linkv1.StartProjectRequest{Goal: " ", Harness: "claude"}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
		reply, err = f.call(t, repositoryCall(testLead, 7, &linkv1.StartProjectRequest{Goal: start.Goal, Harness: "antigravity"}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE)
		// A lowering of the caller that waits to be applied caps the lead's level too (m3 of the
		// conformance review of repositories in full).
		exec("UPDATE agents SET permission_level = 5, requested_level = 3 WHERE id = $1", testLead)
		defer exec("UPDATE agents SET requested_level = NULL WHERE id = $1", testLead)
		reply, err = f.call(t, repositoryCall(testLead, 50, wider))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH)
		if len(repositories.starts) != 1 {
			t.Errorf("A refused start reached the Projects part: %d starts.", len(repositories.starts))
		}
	})

	// The profile of a repository agent can permit it only to read. Its projects start at the level that
	// the owner gave the agent, as the workers of such a lead do.
	t.Run("StartProjectFromAReadOnlyProfile", func(t *testing.T) {
		// Serial. The cases share the team fixture and its records.
		exec("UPDATE agents SET permission_level = 1 WHERE id = $1", testLead)
		defer exec("UPDATE agents SET permission_level = 5 WHERE id = $1", testLead)
		exec("UPDATE workflow_assignments SET read_only = true, granted_level = 3 WHERE agent_id = $1", testLead)
		defer exec("UPDATE workflow_assignments SET read_only = false, granted_level = NULL WHERE agent_id = $1", testLead)
		before := len(repositories.starts)
		reply, err := f.call(t, repositoryCall(testLead, 51, start))
		if err != nil || reply.GetStartProject() == nil || len(repositories.starts) != before+1 {
			t.Fatalf("start_project returned %v, %v; want the project.", reply, err)
		}
		if got := repositories.starts[before].Permission; got != webv1.PermissionLevel(3) {
			t.Errorf("The project started at the level %v, want the level that the agent was given, %v.", got, webv1.PermissionLevel(3))
		}
		reply, err = f.call(t, repositoryCall(testLead, 52, &linkv1.StartProjectRequest{Goal: start.Goal, Harness: "claude",
			PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW.Enum()}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH)
	})

	t.Run("ProjectsAndPlan", func(t *testing.T) {
		// Serial. The cases share the team fixture and its records.
		repositories.list = []projects.AgentProject{
			{ID: testProject, Name: "Import the data", LeadState: "working", Branch: "lgtm/import", StartedBy: new(testLead),
				Merge: &webv1.ProjectMerge{State: webv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER}},
			{ID: "owner-project", Name: "Owner's", LeadState: "stopped", Archived: true},
		}
		reply, err := f.call(t, repositoryCall(testLead, 8, &linkv1.ListProjectsRequest{IncludeArchived: true}))
		list := reply.GetListProjects().GetProjects()
		if err != nil || !repositories.includeArchived || len(list) != 2 || !list[1].GetArchived() || list[0].GetArchived() || !list[0].GetStartedByCaller() || list[1].GetStartedByCaller() ||
			list[0].GetLeadState() != linkv1.WorkerState_WORKER_STATE_WORKING || list[1].GetLeadState() != linkv1.WorkerState_WORKER_STATE_STOPPED ||
			list[0].GetMergeState() != linkv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER {
			t.Fatalf("list_projects returned %v, %v; want both projects with their states and the caller's own marked.", reply, err)
		}

		repositories.project = projects.AgentProject{ID: testProject, MachineID: "machine-2", LeadID: testWorkLead, LeadState: "working"}
		repositories.project.MachineID, repositories.project.LeadState = testMachine, "idle"
		reply, err = f.call(t, repositoryCall(testLead, 13, &linkv1.MergeProjectRequest{ProjectId: testProject}))
		if err != nil || reply.GetMergeProject().GetOutcome() != linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER {
			t.Fatalf("merge_project returned %v, %v; want the merge to wait for the owner.", reply, err)
		}
		reply, err = f.call(t, repositoryCall(testLead, 14, &linkv1.ArchiveProjectRequest{ProjectId: testProject}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
		reply, err = f.call(t, repositoryCall(testLead, 16, &linkv1.RestoreProjectRequest{ProjectId: testProject}))
		if err != nil || reply.GetRestoreProject() == nil {
			t.Fatal(reply, err)
		}
		reply, err = f.call(t, repositoryCall(testLead, 17, &linkv1.DeleteProjectRequest{ProjectId: testProject}))
		if err != nil || reply.GetDeleteProject() == nil {
			t.Fatal(reply, err)
		}
		repositories.planErr = projects.ErrPlanFull
		reply, err = f.call(t, repositoryCall(testLead, 15, &linkv1.SetPlanGoalRequest{Title: "One more"}))
		refusal(t, reply, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PLAN_FULL)
	})
}
