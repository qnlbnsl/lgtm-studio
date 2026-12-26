package agents

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// mapStartMachine is the machine of the agents that the decision test seeds.
const mapStartMachine = "map-start-machine"

// mapStartParts are the parts that the decision test migrates before the Architecture part.
func mapStartParts() []store.Migrations {
	return []store.Migrations{machines.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations()}
}

// workersParts are the parts that the workers fixture migrated.
func workersParts() []store.Migrations {
	return []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations()}
}

// actionTables stand in for the tables of the parts that hold the chats, the actions and the tests of
// a repository.
const actionTables = `
CREATE TABLE chats (id text PRIMARY KEY, repository_id text);
CREATE TABLE action_listings (scope text NOT NULL);
CREATE TABLE action_files (scope text NOT NULL, path text NOT NULL, name text NOT NULL);
CREATE TABLE test_definitions (repository_id text NOT NULL, definition text);
CREATE TABLE test_repository_presets (repository_id text NOT NULL, definition text)`

// withWorkflows installs the Workflow part, as the app does, and gives every agent its assignment.
func (f *workersFixture) withWorkflows(t *testing.T) {
	t.Helper()
	parts := append(workersParts(), architecture.Migrations(), roles.Migrations())
	if err := f.db.Migrate(t.Context(), parts...); err != nil {
		t.Fatalf("The tables of the Workflow part could not be migrated: %v", err)
	}
	workflowtest.Exec(t, f.db, `CREATE TABLE sprints (id text PRIMARY KEY, phase_id text);
CREATE TABLE project_stages (project_id text PRIMARY KEY, phase_id text);`+actionTables)
	workflowtest.OtherWork(t, f.db)
	f.service.Workflows = workflow.NewService(f.db)
	workflowtest.Adopt(t, f.db)
}

// shareMapWith installs the real consent of the Architecture part in the Agents part, as the app
// does, and returns the switch of the consent of a repository, which the owner's Export menu sends.
func shareMapWith(t *testing.T, db *store.Store, service *Service, migrated []store.Migrations) func(repositoryID string, on bool) {
	t.Helper()
	if err := db.Migrate(t.Context(), append(migrated, architecture.Migrations())...); err != nil {
		t.Fatalf("The tables of the Architecture part could not be migrated: %v", err)
	}
	arch, err := architecture.New(architecture.Options{Store: db})
	if err != nil {
		t.Fatal(err)
	}
	service.SetMapConsent(arch.MapForAgents)
	return func(repositoryID string, on bool) {
		t.Helper()
		if _, err := arch.SetArchitectureMapForAgents(t.Context(), connect.NewRequest(&webv1.SetArchitectureMapForAgentsRequest{
			RepositoryId: repositoryID, On: on})); err != nil {
			t.Fatalf("The consent could not be set to %t: %v", on, err)
		}
	}
}

// mapStartStores opens the store of the decision test on SQLite and on PostgreSQL, with the tables
// of the Projects, Agents and Architecture parts.
func mapStartStores(t *testing.T, run func(t *testing.T, db *store.Store)) {
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "map-start.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context(), mapStartParts()...); err != nil {
			t.Fatalf("The schema could not migrate on SQLite: %v", err)
		}
		run(t, db)
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db := openRecordsStore(t, storetest.NewDatabase(t, "agents_map_start"))
		if err := db.Migrate(t.Context(), mapStartParts()...); err != nil {
			t.Fatalf("The schema could not migrate on PostgreSQL: %v", err)
		}
		run(t, db)
	})
}

// TestMapToolsAtStartFollowTheProjectAndTheConsent checks the one decision on the map tools of a
// start (issue 2447), on SQLite and on PostgreSQL. A start offers map_find, map_show and map_path
// exactly when the call check of MapToolRepository would admit an agent of the project and the owner
// shared the repository's map: in a work project, or in a project from before kinds, that is neither
// archived nor deleted, while the consent is on. The private folder of a project without a repository
// has no map. The profile of the agent decides beside it.
func TestMapToolsAtStartFollowTheProjectAndTheConsent(t *testing.T) {
	t.Parallel()
	mapStartStores(t, func(t *testing.T, db *store.Store) {
		service := NewService(db, nil, machines.NewRegistry(), nil, nil, nil, t.Context())
		decide := func(projectID string) bool {
			t.Helper()
			var offered bool
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				var err error
				offered, err = service.MapToolsAtStart(ctx, tx, projectID)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return offered
		}
		admitted := func(agentID string) bool {
			t.Helper()
			var ok bool
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				var err error
				_, ok, err = MapToolRepository(ctx, tx, mapStartMachine, agentID)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return ok
		}

		kinds := map[string]string{"work": "'work'", "archived": "'work'", "deleted": "'work'", "home": "'repository'", "legacy": "NULL", "private": "'work'"}
		roles := []string{"lead", "team_lead", "builder", "reviewer", "test_writer", "project_chat"}
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, name, main_branch, remote_omitted, scratch) VALUES
('repo', 'Example', 'main', true, false), ('private-repo', 'Private folder', 'main', true, true)`); err != nil {
				return err
			}
			for project, kind := range kinds {
				repository := "repo"
				if project == "private" {
					repository = "private-repo"
				}
				branch, target := "'topic-"+project+"'", "'main'"
				if kind != "'work'" {
					branch, target = "NULL", "NULL"
				}
				if _, err := tx.Exec(ctx, fmt.Sprintf(`
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind, branch, merge_target, archived, deleted)
VALUES ($1, $6, 'folder', $2, $3, 'Project', 'Goal', %s, %s, %s, $4, $5)`, kind, branch, target),
					project, mapStartMachine, project+"-lead", project == "archived", project == "deleted", repository); err != nil {
					return err
				}
				for _, role := range roles {
					var chat, startedBy, task any
					switch role {
					case "lead":
					case "project_chat":
						chat, startedBy = "chat-"+project, project+"-lead"
					default:
						startedBy, task = project+"-lead", "Do it."
					}
					if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, holds_folder, start_id, run_id,
    active_turn, last_turn, last_item_number, thread_revision, state_thread_revision, role, chat_id, architecture_chat,
    started_by_agent_id, task)
VALUES ($1, $2, $3, $1, 'claude', 1, 'idle', false, $4, 'run', NULL, 1, 1, 1, 1, $5, $6, false, $7, $8)`,
						project+"-"+role, project, mapStartMachine, "start-"+project+"-"+role, role, chat, startedBy, task); err != nil {
						return fmt.Errorf("agent %s-%s: %w", project, role, err)
					}
				}
			}
			return nil
		}); err != nil {
			t.Fatalf("The projects and agents could not be seeded: %v", err)
		}

		// Without the consent of the Architecture part installed, no start offers the tools.
		for project := range kinds {
			if decide(project) {
				t.Errorf("Without a consent reader, a start of %s is offered the map tools.", project)
			}
		}
		share := shareMapWith(t, db, service, mapStartParts())
		for _, on := range []bool{false, true, false} {
			share("repo", on)
			share("private-repo", on)
			for project := range kinds {
				want := on && (project == "work" || project == "legacy")
				if got := decide(project); got != want {
					t.Errorf("With the consent %t, a start of the project %s is offered the map tools %t, want %t.", on, project, got, want)
				}
				for _, role := range roles {
					// The check of each call admits an agent of such a project, and never a chat.
					if call := on && admitted(project+"-"+role); (want && role != "project_chat") != call {
						t.Errorf("With the consent %t, the call check of a %s of %s is %t.", on, role, project, call)
					}
				}
			}
		}
		if decide("unknown") || decide("") {
			t.Error("A start in an unknown project is offered the map tools.")
		}
	})
}

// TestMapToolsOfAWorkerFollowTheProjectAndTheConsent checks the start of a new worker (issue 2447).
// While the consent of the repository is off, no worker lists the map tools. While it is on, a
// builder and a team lead of a work project list them, and a reviewer and a test writer do not. A
// builder that the repository agent starts in its own project never lists them.
func TestMapToolsOfAWorkerFollowTheProjectAndTheConsent(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 16)
	lead := f.leadReport
	share := shareMapWith(t, f.db, f.service, workersParts())
	f.withWorkflows(t)
	start := func(role webv1.AgentRole) bool {
		t.Helper()
		f.startedWorker(t, WorkerStart{LeadID: lead.agent, Role: role, Task: workerTestTask, Harness: "claude"})
		return f.lastStart(t).GetMapTools()
	}
	builder, teamLead := webv1.AgentRole_AGENT_ROLE_BUILDER, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD
	for _, role := range []webv1.AgentRole{builder, teamLead} {
		if start(role) {
			t.Errorf("A %s lists the map tools while the consent is off.", role)
		}
	}
	share(lead.repository, true)
	for role, want := range map[webv1.AgentRole]bool{
		builder: true, teamLead: true, webv1.AgentRole_AGENT_ROLE_REVIEWER: false, webv1.AgentRole_AGENT_ROLE_TEST_WRITER: false,
	} {
		if got := start(role); got != want {
			t.Errorf("A %s lists the map tools %t with the consent on, want %t.", role, got, want)
		}
	}
	// The same lead as the repository agent: its project is the repository's own.
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET kind = 'repository', branch = NULL WHERE id = $1", lead.project)
		return err
	})
	if start(builder) {
		t.Error("A builder of the repository agent lists the map tools, and every call of them would be refused.")
	}
}

// TestMapToolsOfAResumeFollowTheConsentAtTheResume checks a resume (issue 2447). A resumed builder
// and a resumed lead list the map tools by the consent at the moment of the resume: they appear
// when the consent was turned on since the last start, and disappear when it was turned off. The
// repository agent never lists them, also with the consent on.
func TestMapToolsOfAResumeFollowTheConsentAtTheResume(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	share := shareMapWith(t, f.db, f.service, workersParts())
	f.withWorkflows(t)
	worker := f.startedWorker(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if f.lastStart(t).GetMapTools() {
		t.Fatal("A builder lists the map tools while the consent is off.")
	}
	// resume stops a running agent and starts it again, and returns whether the new start lists
	// the map tools. The resumed start runs, so it can be stopped again.
	resume := func(agent *reportLead) bool {
		t.Helper()
		f.intent(t, *agent, false, true)
		f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, agent.machine, agent.ended(agent.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		if _, err := f.resume(t, agent.agent, "Continue."); err != nil {
			t.Fatalf("The agent could not be resumed: %v", err)
		}
		started := f.lastStart(t)
		if started.GetAgentId() != agent.agent {
			t.Fatalf("The last start is of %s, want %s.", started.GetAgentId(), agent.agent)
		}
		agent.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", agent.agent)
		agent.run = recordsID(t)
		f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, agent.machine, agent.started(agent.run))
		})
		return started.GetMapTools()
	}

	share(lead.repository, true)
	if !resume(&worker) {
		t.Error("A builder resumed after the consent was turned on does not list the map tools.")
	}
	share(lead.repository, false)
	if resume(&worker) {
		t.Error("A builder resumed after the consent was turned off still lists the map tools.")
	}
	share(lead.repository, true)
	if !resume(&lead) {
		t.Error("A lead resumed with the consent on does not list the map tools.")
	}
	share(lead.repository, false)
	if resume(&lead) {
		t.Error("A lead resumed with the consent off lists the map tools.")
	}
	share(lead.repository, true)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE projects SET kind = 'repository', branch = NULL WHERE id = $1", lead.project)
		return err
	})
	if resume(&lead) {
		t.Error("The repository agent, resumed with the consent on, lists the map tools.")
	}
}
