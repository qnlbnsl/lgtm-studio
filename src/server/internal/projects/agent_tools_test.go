package projects_test

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// agentToolsLeads stands in for the Agents part like createProjectAgentsDouble, and also stores
// each lead in a stand-in of the agents table, which the repository agent's tools read.
type agentToolsLeads struct{ *createProjectAgentsDouble }

func (l agentToolsLeads) CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string, steps *webv1.PhaseSteps) error {
	if err := l.createProjectAgentsDouble.CreateLead(ctx, tx, lead, goal, steps); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, state, branch) VALUES ($1, $2, 'starting', $3)`, lead.GetId(), lead.GetProjectId(), lead.Branch)
	return err
}

// agentToolCall runs one call in a write and returns its error. A refusal rolls the write back.
func agentToolCall(t *testing.T, f *createProjectFixture, call func(ctx context.Context, tx *store.Tx) error) error {
	t.Helper()
	var callErr error
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		callErr = call(ctx, tx)
		return callErr
	})
	if callErr != nil {
		return callErr
	}
	return err
}

func requireAgentToolRefusal(t *testing.T, err error, want linkv1.ToolRefusalKind) {
	t.Helper()
	if kind, sentence, ok := projects.AgentProjectRefusal(err); !ok || kind != want || sentence == "" {
		t.Fatalf("The call returned %v, want the refusal %v with a sentence.", err, want)
	}
}

// TestAgentProjects checks the Projects side of the repository agent's tools: a project that the
// agent starts names it, carries an open line of the plan and the narrowed level, and the agent
// lists, reads and archives only the work projects of its own repository.
func TestAgentProjects(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 8)
	s := f.projectService(t, f.db, f.commands)
	s.SetAgentLifecycle(agentToolsLeads{f.agents})
	execProjectMigrationSQL(t, f.observer, `
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, state text NOT NULL, started_by_agent_id text,
    branch text, worktree_path text, active_turn bigint, failure_reason text)`)
	repo := seedSprintFiveRepository(t, f.observer)
	main := createProjectFolder{"019ae900-0000-7aba-8000-000000000031", "/work/agent-tools", new("main-commit")}
	f.insertFolder(t, f.machine, repo, main)
	repositoryMsg := createProjectRequest(f.machine, repo)
	repositoryMsg.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	agent := requireCreatedProject(t, runCreateProject(t.Context(), s, repositoryMsg, "agent-tools-repository"))

	var line string
	if err := agentToolCall(t, f, func(ctx context.Context, tx *store.Tx) (err error) {
		line, err = s.SetPlanGoal(ctx, tx, repo, &linkv1.SetPlanGoalRequest{Title: "Import the data"})
		return err
	}); err != nil {
		t.Fatalf("The line of the plan could not be added: %v", err)
	}
	start := projects.AgentProjectStart{
		MachineID: f.machine, RepositoryID: repo, StartedBy: agent.GetLeadAgentId(),
		Goal: "Import the customer data into the new tables", Harness: "claude",
		Permission: webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING, PlanGoalID: &line,
	}

	// Codex's description offers no "Ask before every change" (issue 272, review M4).
	f.agents.levels = map[string]selection.Levels{"codex": {1, 3, 4, 5}}
	t.Run("Refusals", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		before := f.snapshot(t)
		for name, change := range map[string]func(*projects.AgentProjectStart) linkv1.ToolRefusalKind{
			"UnknownLine": func(s *projects.AgentProjectStart) linkv1.ToolRefusalKind {
				s.PlanGoalID = new(projectMigrationID(t))
				return linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PLAN_GOAL
			},
			"InvalidTarget": func(s *projects.AgentProjectStart) linkv1.ToolRefusalKind {
				s.MergeTarget = new("a..b")
				return linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_INVALID
			},
			"LevelNotOffered": func(s *projects.AgentProjectStart) linkv1.ToolRefusalKind {
				s.Harness, s.Permission = "codex", webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
				return linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE
			},
			"UnavailableModel": func(s *projects.AgentProjectStart) linkv1.ToolRefusalKind {
				s.ModelID = new("not-offered")
				return linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE
			},
		} {
			t.Run(name, func(t *testing.T) {
				// Serial. The cases share the project fixture and its database.
				refused := start
				want := change(&refused)
				err := agentToolCall(t, f, func(ctx context.Context, tx *store.Tx) error {
					_, err := s.StartAgentProject(ctx, tx, refused)
					return err
				})
				requireAgentToolRefusal(t, err, want)
				if _, sentence, _ := projects.AgentProjectRefusal(err); name == "LevelNotOffered" &&
					sentence != "This harness does not offer that permission level." {
					t.Errorf("The refusal of the level says %q.", sentence)
				}
			})
		}
		f.requireUnchanged(t, before)
	})

	var started projects.AgentProjectStarted
	if err := agentToolCall(t, f, func(ctx context.Context, tx *store.Tx) (err error) {
		started, err = s.StartAgentProject(ctx, tx, start)
		return err
	}); err != nil {
		t.Fatalf("The repository agent's project did not start: %v", err)
	}
	if started.Name != "Import the customer data" || started.Branch != wantProjectBranch(started.Name, started.ProjectID) {
		t.Errorf("The started project is named %q on %q, want its name from the goal and the server's branch.", started.Name, started.Branch)
	}
	if !observeCreateProject[bool](t, f, `
SELECT p.started_by_agent_id = $2 AND p.plan_goal_id = $3 AND p.kind = 'work' AND a.started_by_agent_id = $2 AND p.goal = $5
FROM projects p JOIN agents a ON a.id = p.lead_agent_id WHERE p.id = $1 AND a.id = $4`,
		started.ProjectID, agent.GetLeadAgentId(), line, started.LeadID, start.Goal) {
		t.Error("The project must keep the full goal, its plan line and the agent that started it and its lead.")
	}
	if lead := f.savedLead(t, started.LeadID); lead.GetPermissionLevel() != webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING {
		t.Errorf("The lead starts with the level %v, want the level of the call.", lead.GetPermissionLevel())
	}
	owners := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "agent-tools-owner"))
	other := seedSprintFiveRepository(t, f.observer)

	t.Run("ListAndRead", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		var list []projects.AgentProject
		var read projects.AgentProject
		var foreign, own error
		if err := agentToolCall(t, f, func(ctx context.Context, tx *store.Tx) (err error) {
			if list, err = projects.AgentProjects(ctx, tx, repo, false); err != nil {
				return err
			}
			if read, err = projects.AgentProjectOf(ctx, tx, repo, started.ProjectID); err != nil {
				return err
			}
			_, foreign = projects.AgentProjectOf(ctx, tx, other, started.ProjectID)
			_, own = projects.AgentProjectOf(ctx, tx, repo, agent.GetProjectId())
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(list) != 2 || list[0].ID != started.ProjectID || list[1].ID != owners.GetProjectId() ||
			list[0].StartedBy == nil || *list[0].StartedBy != agent.GetLeadAgentId() || list[1].StartedBy != nil {
			t.Fatalf("The agent listed %+v, want both work projects and only its own as started by it.", list)
		}
		if read.LeadID != started.LeadID || read.LeadState != "starting" || read.Branch != started.Branch ||
			read.MergeTarget != "main" || read.Folder != "" || read.Merge != nil {
			t.Errorf("The agent read %+v, want the lead's state, the branch, the main branch as target, no worktree yet and no merge.", read)
		}
		requireAgentToolRefusal(t, foreign, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
		requireAgentToolRefusal(t, own, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
	})

	t.Run("Archive", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		archive := func(repositoryID, id string) error {
			return agentToolCall(t, f, func(ctx context.Context, tx *store.Tx) error {
				return s.ArchiveAgentProject(ctx, tx, repositoryID, id)
			})
		}
		requireAgentToolRefusal(t, archive(repo, started.ProjectID), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PROJECT_LIVING)
		requireAgentToolRefusal(t, archive(repo, agent.GetProjectId()), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
		requireAgentToolRefusal(t, archive(other, owners.GetProjectId()), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT)
		execProjectMigrationSQL(t, f.observer, "UPDATE agents SET state = 'stopped' WHERE id = $1", started.LeadID)
		// archive_project refuses a project whose merge waits for the owner (m2 of the second
		// conformance review of repositories in full).
		execProjectMigrationSQL(t, f.observer, `
INSERT INTO project_merges (project_id, state, target, requested_at) VALUES ($1, 'waiting', 'main', now())`, started.ProjectID)
		requireAgentToolRefusal(t, archive(repo, started.ProjectID), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER)
		execProjectMigrationSQL(t, f.observer, "DELETE FROM project_merges WHERE project_id = $1", started.ProjectID)
		if err := archive(repo, started.ProjectID); err != nil {
			t.Fatalf("A project whose agents are all final must be archived: %v", err)
		}
		var list []projects.AgentProject
		if err := agentToolCall(t, f, func(ctx context.Context, tx *store.Tx) (err error) {
			list, err = projects.AgentProjects(ctx, tx, repo, false)
			return err
		}); err != nil || len(list) != 1 || list[0].ID != owners.GetProjectId() {
			t.Fatalf("An archived project must leave the list, got %+v and %v.", list, err)
		}
	})
}
