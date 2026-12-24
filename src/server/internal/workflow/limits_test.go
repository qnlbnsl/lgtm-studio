package workflow_test

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// onBothDatabases runs a case on PostgreSQL and on SQLite, with stand-ins for the tables of other parts.
func onBothDatabases(t *testing.T, run func(t *testing.T, db *store.Store)) {
	t.Helper()
	prepare := func(t *testing.T, db *store.Store) {
		workflowtest.Exec(t, db, `CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, archived boolean NOT NULL DEFAULT false, import_request_id text, kind text)`)
		workflowtest.Exec(t, db, `CREATE TABLE agents (id text PRIMARY KEY, holds_folder boolean NOT NULL, state text NOT NULL DEFAULT 'working', started_by_agent_id text)`)
		workflowtest.Exec(t, db, `CREATE TABLE repositories (id text PRIMARY KEY, scratch boolean NOT NULL DEFAULT false)`)
		workflowtest.Exec(t, db, `CREATE TABLE action_files (scope text NOT NULL, path text NOT NULL, name text NOT NULL)`)
		workflowtest.Exec(t, db, `CREATE TABLE action_listings (scope text NOT NULL)`)
		workflowtest.Exec(t, db, `CREATE TABLE test_definitions (repository_id text NOT NULL, definition text)`)
		workflowtest.Exec(t, db, `CREATE TABLE test_repository_presets (repository_id text NOT NULL, definition text)`)
		if err := db.Migrate(t.Context(), workflow.Migrations()); err != nil {
			t.Fatal(err)
		}
		workflowtest.RoleTexts(t, db)
		workflowtest.Exec(t, db, "INSERT INTO projects VALUES ('project', 'repository', false, NULL, NULL)")
		run(t, db)
	}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, err := store.Open(t.Context(), storetest.NewDatabase(t, "workflow_limits"), store.ConnectionPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		prepare(t, db)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "workflow.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		prepare(t, db)
	})
}

// A run that a step of another run started belongs to one attempt of that step. Its agents count
// against the parent too, one request makes one run, and when the parent's step goes on without it,
// its agents have no authority. No call starts such a run yet, so the test writes its rows.
func TestRunUnderAStep(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		service := workflow.NewService(db)
		workflowtest.Save(t, db, &webv1.Workflow{Version: 1, Id: "small", Name: "Small", AgentLimit: 2,
			Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "writer", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
				WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Limit: 9}},
			Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."}}})
		write := func(run func(context.Context, *store.Tx) error) {
			t.Helper()
			if err := db.Write(t.Context(), run); err != nil {
				t.Fatal(err)
			}
		}
		workflowtest.Exec(t, db, "INSERT INTO agents (id, holds_folder) VALUES ('parent', true), ('one', true), ('two', true)")
		write(func(ctx context.Context, tx *store.Tx) error {
			if err := service.OpenRun(ctx, tx, "project", "small"); err != nil {
				return err
			}
			_, _, err := service.AssignFirst(ctx, tx, "project", "parent")
			return err
		})
		const child = `INSERT INTO workflow_runs (id, project_id, number, parent_run_id, parent_step_id, parent_attempt, parent_request, workflow_id,
workflow_scope, workflow_repository_id, workflow_version, workflow_sha256, state, started_at)
SELECT $1, project_id, $2, id, 'do', 1, 'request', workflow_id, workflow_scope, workflow_repository_id, workflow_version, workflow_sha256, 'open', started_at
FROM workflow_runs WHERE parent_run_id IS NULL`
		workflowtest.Exec(t, db, child, "child", 2)
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, child, "twin", 3)
			return err
		}); err == nil {
			t.Error("One request of a step made two runs.")
		}
		workflowtest.Exec(t, db, "INSERT INTO workflow_run_limits (run_id, resource, place, amount) VALUES ('child', 'agent', '', 9)")
		workflowtest.Exec(t, db, `INSERT INTO workflow_assignments (agent_id, run_id, place, profile_id, profile_scope, profile_repository_id,
profile_version, body, assigned_at) SELECT 'one', 'child', place, profile_id, profile_scope, profile_repository_id,
profile_version, body, assigned_at FROM workflow_assignments WHERE agent_id = 'parent'`)

		reserve := func(runID, agent string) (reason string) {
			t.Helper()
			write(func(ctx context.Context, tx *store.Tx) (err error) {
				reason, err = service.Reserve(ctx, tx, runID, "main", agent)
				return err
			})
			return reason
		}
		for range 2 {
			if reason := reserve("child", "one"); reason != "" {
				t.Fatalf("The first agent of the child run got no place: %s", reason)
			}
		}
		if reason := reserve("child", "two"); !strings.Contains(reason, "belongs to has 2 agents") {
			t.Fatalf("The child run went past the limit of its parent: %q", reason)
		}
		authorize := func(agent string) error {
			return db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				return workflow.Authorize(ctx, tx, &linkv1.CallToolRequest{AgentId: agent, Tool: &linkv1.CallToolRequest_ReturnResult{ReturnResult: &linkv1.ReturnResultRequest{}}})
			})
		}
		if err := authorize("one"); err != nil {
			t.Fatalf("The agent of the child run was refused: %v", err)
		}
		workflowtest.Exec(t, db, "UPDATE workflow_run_steps SET state = 'failed' WHERE attempt = 1")
		workflowtest.Exec(t, db, `INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, agent_id, started_at)
SELECT run_id, step_id, 2, 'working', 'parent', started_at FROM workflow_run_steps`)
		if err := authorize("one"); err == nil {
			t.Fatal("The agent of a run whose step went on kept its authority.")
		}
		// The parent's agent was on the first attempt, so its place is free.
		if reason := reserve("child", "two"); reason != "" {
			t.Fatalf("The place of the ended attempt was not given back: %s", reason)
		}
	})
}

// A diagnostic names what is missing: the tool, the permission of a tool, a target that the workflow
// or the repository lacks, or the profile itself.
func TestDiagnose(t *testing.T) {
	t.Parallel()
	w := &webv1.Workflow{Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "one"}, {Id: "other", Profile: "none"}}}
	for _, c := range []struct {
		name, action, target string
		profile              *webv1.AgentProfile
		want                 string
	}{
		{"tool", "run_tests", "", &webv1.AgentProfile{Permissions: []string{"tests.run"}}, "lacks the tool run_tests"},
		{"permission", "repository.write", "", &webv1.AgentProfile{}, "lacks the permission repository.write"},
		{"permission of a tool", "run_tests", "", &webv1.AgentProfile{Tools: []string{"run_tests"}}, "lacks its permission tests.run"},
		{"agent", "start_worker", "other", &webv1.AgentProfile{Tools: []string{"start_worker"}, Permissions: []string{"agents.start"}}, "does not let the agent main start the agent other"},
		{"action", "run_action", "nightly", &webv1.AgentProfile{Tools: []string{"run_action"}, Permissions: []string{"actions.run"}}, "has no action nightly"},
		{"suite", "run_tests", "nightly", &webv1.AgentProfile{Tools: []string{"run_tests"}, Permissions: []string{"tests.run"}}, "has no test suite nightly"},
		{"unread actions", "run_action", "nightly", &webv1.AgentProfile{Tools: []string{"run_action"}, Permissions: []string{"actions.run"}}, "Studio has not read the repository's actions"},
		{"map", "map_find", "", &webv1.AgentProfile{Tools: []string{"map_find"}, Permissions: []string{"map.read"}}, "does not share its architecture map"},
		{"profile", "run_tests", "", nil, "does not exist or is not approved"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			step := &webv1.WorkflowStep{Id: "do", Name: "Do", Agent: "main", Requires: []*webv1.WorkflowRequirement{{Action: c.action, Target: c.target}}}
			if p := c.profile; p != nil {
				p.Id, p.Name = "one", "One"
				p.Tools, p.Permissions = append(p.Tools, "return_result"), append(p.Permissions, "result.return")
			}
			offers := &workflow.Available{Actions: map[string]bool{}, Suites: map[string]bool{}}
			if c.name == "unread actions" {
				offers.Actions = nil
			}
			list := workflow.Diagnose(&webv1.Workflow{Agents: w.GetAgents(), Steps: []*webv1.WorkflowStep{step}}, map[string]*webv1.AgentProfile{"main": c.profile}, offers)
			if len(list) != 1 || !strings.Contains(list[0].GetSentence(), c.want) || !strings.Contains(list[0].GetSentence(), "The step Do cannot begin") || list[0].GetResolver() == "" {
				t.Fatalf("The diagnostics are %v, want %q.", list, c.want)
			}
		})
	}
}

// A lead that only reads keeps the level that it passes on, gives its place up for a start that needs it
// once its step is over, gives its kept folder back after the run, and is known by its private folder.
func TestReadOnlyLeadOnBothDatabases(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		const read, given, lower = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
		for _, column := range []string{"created_at timestamptz", "project_id text", "machine_id text", "checkout_folder_id text", "permission_level integer", "requested_level integer", "worktree_path text"} {
			workflowtest.Exec(t, db, "ALTER TABLE agents ADD COLUMN "+column)
		}
		workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN lead_agent_id text")
		workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN deleted boolean NOT NULL DEFAULT false")
		workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN folder_id text")
		workflowtest.Exec(t, db, "CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL)")
		workflowtest.Exec(t, db, "INSERT INTO repositories (id, scratch) VALUES ('code', false), ('empty', true)")
		workflowtest.Exec(t, db, "INSERT INTO repository_folders (id, repository_id) VALUES ('checkout', 'code'), ('own', 'empty')")
		workflowtest.Exec(t, db, `INSERT INTO agents (id, holds_folder, state, project_id, machine_id, checkout_folder_id, permission_level) VALUES ('lead', true, 'idle', 'project', 'desk', 'own', 1)`)
		workflowtest.Exec(t, db, "UPDATE projects SET lead_agent_id = 'lead', folder_id = 'checkout'")
		service := workflow.NewService(db)
		workflowtest.Save(t, db, &webv1.Workflow{Version: 1, Id: "small", Name: "Small", AgentLimit: 2,
			Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "writer", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
				WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}},
			Steps: []*webv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do the work."}}})
		write := func(run func(context.Context, *store.Tx) error) {
			t.Helper()
			if err := db.Write(t.Context(), run); err != nil {
				t.Fatal(err)
			}
		}
		write(func(ctx context.Context, tx *store.Tx) error {
			if err := service.OpenRun(ctx, tx, "project", "small"); err != nil {
				return err
			}
			_, _, err := service.AssignFirst(ctx, tx, "project", "lead")
			return err
		})
		workflowtest.Exec(t, db, "UPDATE workflow_assignments SET body = $1", []byte(`{"id":"writer","permissions":["repository.read"]}`))
		write(func(ctx context.Context, tx *store.Tx) error {
			passed := func() (level webv1.PermissionLevel) {
				if err := tx.QueryRow(ctx, "SELECT "+workflow.PassedLevel("a")+" FROM agents a WHERE a.id = 'lead'").Scan(&level); err != nil {
					t.Fatal(err)
				}
				return level
			}
			if own, err := workflow.FitLevel(ctx, tx, "lead", given); err != nil || own != read || passed() != given {
				t.Fatalf("The lead works at %s and passes on %s: %v", own, passed(), err)
			}
			if err := workflow.LimitGrant(ctx, tx, "lead", lower); err != nil || passed() != lower {
				t.Fatalf("The lowered lead passes on %s: %v", passed(), err)
			}
			if given, err := workflow.GivenLevel(ctx, tx, "lead", read); err != nil || given != lower {
				t.Fatalf("The lowered lead was given %s: %v", given, err)
			}
			var private bool
			if err := tx.QueryRow(ctx, "SELECT "+workflow.InPrivateFolder+" FROM agents a WHERE a.id = 'lead'").Scan(&private); err != nil || !private {
				t.Fatalf("The private folder is not known: %v", err)
			}
			return service.NoteStart(ctx, tx, "lead", "A reason.")
		})
		var run string
		write(func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT id FROM workflow_runs").Scan(&run)
		})
		finished := func(what, runID, machineID string, want ...string) {
			t.Helper()
			write(func(ctx context.Context, tx *store.Tx) error {
				list, err := workflow.Finished(ctx, tx, runID, machineID, "")
				if err == nil && !slices.Equal(list, want) {
					t.Fatalf("%s: the agents %q are finished, want %q.", what, list, want)
				}
				for _, id := range []string{"lead", "helper", "second"} {
					if one, err := workflow.Finished(ctx, tx, runID, machineID, id); err != nil || slices.Contains(list, id) != (len(one) == 1) {
						t.Fatalf("%s: the agent %s alone is answered with %q, %v.", what, id, one, err)
					}
				}
				return err
			})
		}
		keeps := func(want bool) {
			t.Helper()
			write(func(ctx context.Context, tx *store.Tx) error {
				keep, err := workflow.KeepFolder(ctx, tx, "lead")
				if err == nil && keep != want {
					t.Fatalf("The folder stays: %t, want %t.", keep, want)
				}
				return err
			})
		}
		// The lead started a helper, and the helper started a second one on another machine.
		started := func(id, by, state, machine string) {
			t.Helper()
			workflowtest.Exec(t, db, "INSERT INTO agents (id, state, holds_folder, machine_id, started_by_agent_id) VALUES ($1, $2, true, $3, $4)", id, state, machine, by)
			workflowtest.Exec(t, db, `INSERT INTO workflow_assignments (agent_id, run_id, place, profile_id, profile_scope, profile_repository_id, profile_version, body, assigned_at)
SELECT $1, run_id, place, profile_id, profile_scope, profile_repository_id, profile_version, body, assigned_at FROM workflow_assignments WHERE agent_id = 'lead'`, id)
		}
		started("helper", "lead", "idle", "desk")
		started("second", "helper", "working", "laptop")
		finished("The step goes on", run, "desk")
		finished("The step goes on", "", "")
		workflowtest.Exec(t, db, "UPDATE workflow_run_steps SET state = 'done' WHERE result = 'A reason.'")
		finished("The step is over", "", "", "helper")
		finished("A start of the run needs the place", run, "desk", "helper", "lead")
		finished("A start on another machine needs a place", run, "laptop")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'idle' WHERE id = 'second'")
		finished("The second helper is idle", "", "", "helper", "second")
		finished("A start on its machine needs a place", run, "laptop", "second")
		keeps(true)
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false, worktree_path = 'tree'")
		finished("The run goes on", "", "")
		workflowtest.Exec(t, db, "UPDATE projects SET deleted = true")
		finished("The project is deleted", "", "", "lead")
		keeps(false)
		finished("The folder of the deleted project was given back", "", "")
		workflowtest.Exec(t, db, "UPDATE projects SET deleted = false")
		keeps(true)
		workflowtest.Exec(t, db, "UPDATE workflow_run_steps SET state = 'blocked'")
		workflowtest.Exec(t, db, "UPDATE workflow_runs SET state = 'stopped', ended_at = started_at")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'idle', holds_folder = true, created_at = (SELECT started_at FROM workflow_runs)")
		finished("The run ended", "", "", "helper", "lead", "second")
		workflowtest.Exec(t, db, "UPDATE agents SET created_at = $1 WHERE id <> 'second'", time.Now().Add(time.Hour))
		finished("The owner started two of the agents again", "", "", "second")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped'")
		finished("The agents still hold their folders", "", "")
		workflowtest.Exec(t, db, "UPDATE agents SET holds_folder = false")
		finished("Every agent of the run ended", "", "", "lead")
		keeps(false)
		finished("The folder was given back", "", "")
	})
}

// An agent that shares its lead's checkout cannot start below a lead without the repository. The
// editor names both agents, and says nothing when the lead has a checkout or is the project's own.
func TestDiagnoseLeadInAPrivateFolder(t *testing.T) {
	t.Parallel()
	const own, none, shared, reading = webv1.AgentFolder_AGENT_FOLDER_OWN, webv1.AgentFolder_AGENT_FOLDER_NONE, webv1.AgentFolder_AGENT_FOLDER_LEAD, webv1.AgentFolder_AGENT_FOLDER_LEAD_READ_ONLY
	for name, c := range map[string]struct {
		lead, folder webv1.AgentFolder
		blind, first bool
		warns        bool
	}{
		"no folder in the workflow":    {lead: none, folder: shared, warns: true},
		"a profile that may not read":  {lead: own, folder: reading, blind: true, warns: true},
		"a lead with a checkout":       {lead: own, folder: shared},
		"an agent with its own folder": {lead: none, folder: own},
		"the project's own lead":       {lead: own, folder: shared, blind: true, first: true},
	} {
		lead := &webv1.WorkflowAgent{Id: "coordinator", Profile: "coordinator", Folder: c.lead, Starts: []string{"helper"}}
		main := &webv1.WorkflowAgent{Id: "main", Profile: "reads", Folder: own, Starts: []string{"coordinator"}}
		w := &webv1.Workflow{Agents: []*webv1.WorkflowAgent{main, lead, {Id: "helper", Profile: "reads", Folder: c.folder}}}
		if c.first {
			w.Agents = []*webv1.WorkflowAgent{lead, w.Agents[2]}
		}
		reads := &webv1.AgentProfile{Id: "reads", Name: "Reads", Permissions: []string{"repository.read"}}
		coordinator := reads
		if c.blind {
			coordinator = &webv1.AgentProfile{Id: "coordinator", Name: "Coordinator"}
		}
		list := workflow.Diagnose(w, map[string]*webv1.AgentProfile{"main": reads, "helper": reads, "coordinator": coordinator}, nil)
		if len(list) != 0 != c.warns {
			t.Errorf("With %s the diagnostics are %v.", name, list)
			continue
		}
		if c.warns && (len(list) != 1 || list[0].GetAgent() != "helper" || !strings.Contains(list[0].GetSentence(), "its lead coordinator works in a private folder")) {
			t.Errorf("With %s the diagnostics are %v.", name, list)
		}
	}
}

// A project at the read-only level refuses a workflow whose step writes, also when the step names a tool
// that writes and not the permission.
func TestReadOnlyProjectRefusesAWritingStep(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		for action, want := range map[string]string{"repository.write": "it needs repository.write, and the level", "repair_checkout": "it needs repair_checkout with the permission repository.write, and the level", "run_tests": ""} {
			step := &webv1.WorkflowStep{Id: "write", Name: "Write", Agent: "main", Instructions: "Write.", Requires: []*webv1.WorkflowRequirement{{Action: action}}}
			workflowtest.Exec(t, db, "DELETE FROM projects WHERE id = 'project'")
			workflowtest.Exec(t, db, "INSERT INTO projects (id, repository_id) VALUES ('project', 'repository')")
			workflowtest.Run(t, db, "project", &webv1.Workflow{Id: "writes", Version: 1, Name: "Writes", Steps: []*webv1.WorkflowStep{step},
				Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "builder", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}}})
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				const read, edit = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
				err := workflow.CheckLevel(ctx, tx, "project", read)
				if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
					t.Errorf("The step that needs %s was answered with %v.", action, err)
				}
				return workflow.CheckLevel(ctx, tx, "project", edit)
			}); err != nil {
				t.Errorf("The step that needs %s was refused in a project that edits: %v", action, err)
			}
		}
	})
}
