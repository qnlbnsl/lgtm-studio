package actions

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// askedAction is an action run that the agent of a run below another run asked for, or the owner.
type askedAction struct {
	t     *testing.T
	db    *store.Store
	flows *workflow.Service
	link  *fakeLink
	part  *Part
	id    string
}

func askAction(t *testing.T, db *store.Store, owner bool) *askedAction {
	t.Helper()
	exec := func(query string, args ...any) { t.Helper(); workflowtest.Exec(t, db, query, args...) }
	for _, table := range []string{
		`repositories (id text PRIMARY KEY, main_branch text NOT NULL, name text NOT NULL, remote text, scratch boolean NOT NULL DEFAULT false)`,
		`repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, resolved_path text NOT NULL, first_commit text, root_commits text)`,
		`projects (id text PRIMARY KEY, repository_id text NOT NULL, lead_agent_id text NOT NULL, machine_id text, folder_id text, merge_target text, check_action text, full_run_action text, nightly_full_run boolean NOT NULL DEFAULT false, archived boolean NOT NULL DEFAULT false, deleted boolean NOT NULL DEFAULT false, import_request_id text, kind text, goal text, name text)`,
		`agents (id text PRIMARY KEY, project_id text, machine_id text, checkout_folder_id text, worktree_path text, branch text, state text NOT NULL DEFAULT 'working', holds_folder boolean NOT NULL DEFAULT true, started_by_agent_id text, resume_mark text)`,
		`project_merges (project_id text PRIMARY KEY, state text NOT NULL, target text NOT NULL, merge_commit text, requested_at timestamptz NOT NULL, merged_at timestamptz)`,
		`test_runs (id text PRIMARY KEY, finished_at timestamptz, agent_id text, created_at timestamptz)`,
		`test_mutations (run_id text, parent_id text)`,
		`test_jobs (id text PRIMARY KEY, run_id text, state text NOT NULL, stop_requested boolean NOT NULL, stop_sent boolean NOT NULL, left_running boolean NOT NULL)`,
		`test_definitions (repository_id text NOT NULL, definition text)`,
		`test_repository_presets (repository_id text NOT NULL, definition text)`,
	} {
		exec("CREATE TABLE " + table)
	}
	if err := db.Migrate(t.Context(), Migrations(), workflow.Migrations()); err != nil {
		t.Fatal(err)
	}
	workflowtest.RoleTexts(t, db)
	exec(`INSERT INTO repositories (id, main_branch, name) VALUES ('r1', 'main', 'shop')`)
	exec(`INSERT INTO projects (id, repository_id, lead_agent_id, machine_id) VALUES ('p1', 'r1', $1, $2)`, lead, desk)
	exec(`INSERT INTO agents (id, project_id, machine_id) VALUES ($1, 'p1', $2)`, lead, desk)
	exec(`INSERT INTO action_approvals VALUES ('r1', $1, $2)`, buildYml, fixtureDigest)
	profile := []byte(`{"id":"writer","name":"Writer","purpose":"Writes","label":"Builder","prompt":"Write.","tools":["return_result","run_action"],"permissions":["repository.read","repository.write","result.return","actions.run"]}`)
	sum := sha256.Sum256(profile)
	exec(`INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'writer', 1, 'Writer', $1, $2, 'approved', now())`, profile, sum[:])
	above := strings.NewReplacer("writer", "granter", "Writer", "Granter").Replace(string(profile))
	sum = sha256.Sum256([]byte(above))
	exec(`INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'granter', 1, 'Granter', $1, $2, 'approved', now())`, []byte(above), sum[:])
	other := strings.NewReplacer("writer", "other", "Writer", "Other").Replace(string(profile))
	sum = sha256.Sum256([]byte(other))
	exec(`INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'other', 1, 'Other', $1, $2, 'approved', now())`, []byte(other), sum[:])
	for _, step := range []*lgtmv1.WorkflowStep{{Id: "build", Name: "Build", Agent: "main", Instructions: "Build."}, {Id: "make", Name: "Make", Workflow: "inner", Instructions: "Make."},
		{Id: "later", Name: "Later", Agent: "main", Instructions: "Do more."}} {
		id, profile := "inner", "writer"
		switch step.GetId() {
		case "make":
			id, profile = "outer", "granter"
		case "later":
			id, profile = "later", "other"
		}
		workflowtest.Save(t, db, &lgtmv1.Workflow{Version: 1, Id: id, Name: id, ActionLimit: 1, Steps: []*lgtmv1.WorkflowStep{step},
			Agents: []*lgtmv1.WorkflowAgent{{Id: "main", Profile: profile, Folder: lgtmv1.AgentFolder_AGENT_FOLDER_OWN, Work: lgtmv1.AgentWork_AGENT_WORK_BUILD, WorkArea: lgtmv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}}})
	}
	a := &askedAction{t: t, db: db, flows: workflow.NewService(db), link: &fakeLink{}, id: "01930000-0000-7000-8000-0000000000a1"}
	a.open("outer")
	a.restart()
	starter, agent := "agent", any(lead)
	if owner {
		starter, agent = "owner", nil
	}
	exec(`INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, starter, starter_agent_id, workflow_sha256)
VALUES ($1, 'p1', 'r1', $2, 'Build', $3, 'main', $4, '/work', $5, $6, $7)`, a.id, buildYml, headOne, desk, starter, agent, fixtureDigest)
	if !owner {
		write(t, db, func(ctx context.Context, tx *store.Tx) error {
			return a.flows.Ask(ctx, tx, workflow.ResourceAction, a.id, lead)
		})
	}
	return a
}

// open starts a run of the project. Its lead works for the first step, or for the step of the run below.
func (a *askedAction) open(workflowID string) {
	a.t.Helper()
	write(a.t, a.db, func(ctx context.Context, tx *store.Tx) error {
		if err := a.flows.OpenRun(ctx, tx, "p1", workflowID); err != nil {
			return err
		}
		_, _, err := a.flows.AssignFirst(ctx, tx, "p1", lead)
		if err != nil {
			a.t.Errorf("The agent has no place: %v", err)
		}
		return err
	})
}

// again replaces the action, which failed, by its second attempt.
func (a *askedAction) again() {
	a.t.Helper()
	const again = "01930000-0000-7000-8000-0000000000a2"
	workflowtest.Exec(a.t, a.db, `INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, starter, starter_agent_id, workflow_sha256, attempt, retry_of)
SELECT $2, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, starter, starter_agent_id, workflow_sha256, 2, id FROM action_runs WHERE id = $1`, a.id, again)
	workflowtest.Exec(a.t, a.db, "UPDATE action_runs SET state = 4, ended_at = transaction_timestamp() WHERE id = $1", a.id)
	write(a.t, a.db, func(ctx context.Context, tx *store.Tx) error {
		return a.flows.AskAgain(ctx, tx, workflow.ResourceAction, again, a.id)
	})
	a.id = again
}

// restart gives the part to a server that started just now.
func (a *askedAction) restart() {
	a.part = New(Options{Store: a.db, Commands: a.link, Workflows: a.flows})
}

// pass returns what the machine got in one pass of the part.
func (a *askedAction) pass() []sentCommand {
	a.t.Helper()
	before := len(a.link.sent())
	if err := a.part.pass(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
	return a.link.sent()[before:]
}

func (a *askedAction) state() (state lgtmv1.RunState, reason string) {
	a.t.Helper()
	write(a.t, a.db, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT state, reason FROM action_runs WHERE id = $1", a.id).Scan(&state, &reason)
	})
	return state, reason
}

// places returns how many action runs count against the runs.
func (a *askedAction) places() (n int) {
	a.t.Helper()
	if err := a.flows.Release(a.t.Context()); err != nil {
		a.t.Fatal(err)
	}
	write(a.t, a.db, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM workflow_reservations WHERE resource = 'action' AND released_at IS NULL").Scan(&n)
	})
	return n
}

// revokeAbove revokes the profile that only the run above keeps.
const revokeAbove = "UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE id = 'granter'"

func onBothDatabases(t *testing.T, run func(t *testing.T, db *store.Store)) {
	t.Helper()
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, err := store.Open(t.Context(), storetest.NewDatabase(t, "action_useless"), store.ConnectionPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		run(t, db)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "actions.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		run(t, db)
	})
}

// A machine works on an action of an agent. The action is cancelled when its run or a run above was stopped,
// and when a definition that one of them keeps was revoked. It holds its place until the machine reports the
// end, also when the server restarts and when the machine is away for longer than a cancellation lives. An
// action of an accepted or refused step goes on, and so does one that the owner started.
func TestSentActionEndsWithItsRun(t *testing.T) {
	t.Parallel()
	const stopped, revoked = "The run of the agent that asked for it was stopped.", "revoked"
	for name, c := range map[string]struct {
		change, reason string
		owner          bool
	}{
		"profile above revoked":     {revokeAbove, revoked, false},
		"run stopped":               {"UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp()", stopped, false},
		"profile revoked":           {"UPDATE definitions SET state = 'revoked' WHERE kind = 'agent' AND id = 'writer'", revoked, false},
		"workflow revoked":          {"UPDATE definitions SET state = 'revoked' WHERE kind = 'workflow' AND id = 'inner'", revoked, false},
		"workflow above revoked":    {"UPDATE definitions SET state = 'revoked' WHERE kind = 'workflow' AND id = 'outer'", revoked, false},
		"step accepted":             {"UPDATE workflow_run_steps SET state = 'done'", "", false},
		"step refused":              {"UPDATE workflow_run_steps SET state = 'failed'", "", false},
		"owner's action, run ended": {"UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp()", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(t *testing.T, db *store.Store) {
				a := askAction(t, db, c.owner)
				if sent := a.pass(); len(sent) != 1 || sent[0].command.GetRunAction().GetRunId() != a.id {
					t.Fatalf("The machine got %v, want the action.", sent)
				}
				if strings.Contains(name, "above") {
					// The run below is over, and its action still runs.
					workflowtest.Exec(t, db, "UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL")
				}
				workflowtest.Exec(t, db, c.change)
				a.restart()
				sent := a.pass()
				if c.reason == "" {
					if state, reason := a.state(); len(sent) != 0 || !open(state) || reason != "" {
						t.Errorf("The machine got %v. The action is %v and says %q.", sent, state, reason)
					}
					return
				}
				cancels := func(sent []sentCommand) bool {
					return len(sent) == 1 && sent[0].machineID == desk && sent[0].command.GetCancelActionRun().GetRunId() == a.id
				}
				settle := func(outcome link.SettlementOutcome) {
					t.Helper()
					all := a.link.sent()
					write(t, db, func(ctx context.Context, tx *store.Tx) error {
						return a.part.settleCancel(ctx, tx, link.Settlement{MachineID: desk, Command: all[len(all)-1].command, Outcome: outcome})
					})
				}
				if !cancels(sent) {
					t.Fatalf("The machine got %v, want the cancellation.", sent)
				}
				state, reason := a.state()
				if !open(state) || !strings.Contains(reason, c.reason) {
					t.Fatalf("The action is %v and says %q.", state, reason)
				}
				if again := a.pass(); len(again) != 0 {
					t.Fatalf("The machine got %v after the cancellation.", again)
				}
				settle(link.OutcomeExpired)
				a.restart()
				if again := a.pass(); !cancels(again) {
					t.Fatalf("The machine got %v after the cancellation expired.", again)
				}
				settle(link.OutcomeDone)
				if again := a.pass(); len(again) != 0 {
					t.Fatalf("The machine got %v after it took the cancellation.", again)
				}
				if n := a.places(); n != 1 {
					t.Fatalf("The action that still ends holds %d places.", n)
				}
				write(t, db, func(ctx context.Context, tx *store.Tx) error {
					return a.part.runEnded(ctx, tx, desk, &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
						RunId: a.id, Outcome: linkv1.RunState_RUN_STATE_CANCELLED, Reason: "The run was cancelled."}}})
				})
				if state, last := a.state(); state != lgtmv1.RunState_RUN_STATE_CANCELLED || last != reason {
					t.Errorf("The ended action is %v and says %q, want %q.", state, last, reason)
				}
				if n := a.places(); n != 0 {
					t.Errorf("The ended action holds %d places.", n)
				}
			})
		})
	}
}

// The run below and the run above finished, and the owner chose another workflow for the same lead. The action
// that the lead asked for before belongs to the old run. It ends with the old profile, the old workflow and
// what the runs above keep, and nothing that happens to the new run reaches it. That holds for an action that
// waits, for one that a machine has, and for the second attempt of an action that failed.
func TestActionEndsWithTheRunThatAskedForIt(t *testing.T) {
	t.Parallel()
	revoke := func(kind, id string) string {
		return "UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE kind = '" + kind + "' AND id = '" + id + "'"
	}
	for name, c := range map[string]struct{ change, reason string }{
		"old profile":           {revoke("agent", "writer"), "revoked this version of the profile Writer"},
		"old profile above":     {revoke("agent", "granter"), "revoked version 1 of the profile Granter"},
		"old workflow":          {revoke("workflow", "inner"), "revoked version 1 of the workflow inner"},
		"old workflow above":    {revoke("workflow", "outer"), "revoked version 1 of the workflow outer"},
		"new profile":           {revoke("agent", "other"), ""},
		"new workflow":          {revoke("workflow", "later"), ""},
		"new run stopped":       {"UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp() WHERE state = 'open'", ""},
		"step of the new run":   {"UPDATE workflow_run_steps SET state = 'failed' WHERE step_id = 'later'", ""},
		"old run was stopped":   {"UPDATE workflow_runs SET state = 'stopped' WHERE state = 'finished'", "was stopped"},
		"nothing was withdrawn": {"UPDATE projects SET name = 'Shop'", ""},
	} {
		for _, work := range []string{"waits", "sent", "second attempt"} {
			t.Run(name+", "+work, func(t *testing.T) {
				t.Parallel()
				onBothDatabases(t, func(t *testing.T, db *store.Store) {
					a := askAction(t, db, false)
					if work == "sent" {
						if sent := a.pass(); len(sent) != 1 {
							t.Fatalf("The machine got %v, want the action.", sent)
						}
					}
					workflowtest.Exec(t, db, "UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp()")
					a.open("later")
					if work == "second attempt" {
						a.again()
					}
					workflowtest.Exec(t, db, c.change)
					sent := a.pass()
					state, reason := a.state()
					switch {
					case c.reason == "" && work == "sent":
						if len(sent) != 0 || !open(state) || reason != "" {
							t.Errorf("The machine got %v. The action is %v and says %q.", sent, state, reason)
						}
					case c.reason == "":
						if len(sent) != 1 || sent[0].command.GetRunAction().GetRunId() != a.id {
							t.Errorf("The machine got %v, want the action, which is %v and says %q.", sent, state, reason)
						}
					case work == "sent":
						if len(sent) != 1 || sent[0].command.GetCancelActionRun().GetRunId() != a.id || !strings.Contains(reason, c.reason) {
							t.Errorf("The machine got %v, want the cancellation. The action says %q.", sent, reason)
						}
					default:
						if len(sent) != 0 || state != lgtmv1.RunState_RUN_STATE_CANCELLED || !strings.Contains(reason, c.reason) {
							t.Errorf("The machine got %v. The action is %v and says %q.", sent, state, reason)
						}
					}
				})
			})
		}
	}
}

// An earlier server kept no authority with an action. An action is cancelled at the upgrade when its agent got
// another profile after it asked, because nothing says for certain what the action belongs to. The second attempt
// of an action counts from the first one. A helper works for the step of its lead, so its action also needs the
// earlier assignment of the lead. An action of an agent that still has its assignment goes on, and it ends
// with the profile of that assignment and no other one.
func TestUpgradeWithActionsOfAnAgent(t *testing.T) {
	t.Parallel()
	const update = "Studio was updated"
	for name, c := range map[string]struct {
		later           bool
		revoked, reason string
	}{
		"another workflow since":                      {true, "", update},
		"another workflow since, new profile revoked": {true, "other", update},
		"same assignment, its profile revoked":        {false, "writer", "revoked this version of the profile Writer"},
		"same assignment, other profile revoked":      {false, "other", ""},
	} {
		for _, work := range []string{"waits", "sent", "second attempt", "of a helper"} {
			t.Run(name+", "+work, func(t *testing.T) {
				t.Parallel()
				onBothDatabases(t, func(t *testing.T, db *store.Store) {
					a := askAction(t, db, false)
					if work == "sent" {
						if sent := a.pass(); len(sent) != 1 {
							t.Fatalf("The machine got %v, want the action.", sent)
						}
					}
					if work == "of a helper" {
						workflowtest.Exec(t, db, "INSERT INTO agents (id, project_id, machine_id, started_by_agent_id) VALUES ('helper', 'p1', $1, $2)", desk, lead)
						write(t, db, func(ctx context.Context, tx *store.Tx) error {
							var run string
							if err := tx.QueryRow(ctx, "SELECT run_id FROM workflow_assignments WHERE agent_id = $1", lead).Scan(&run); err != nil {
								return err
							}
							_, err := a.flows.Assign(ctx, tx, run, "helper", "main", "", 0)
							return err
						})
						time.Sleep(2 * time.Millisecond)
						workflowtest.Exec(t, db, "UPDATE action_runs SET starter_agent_id = 'helper', created_at = clock_timestamp() WHERE id = $1", a.id)
					}
					if c.later {
						workflowtest.Exec(t, db, "UPDATE workflow_runs SET state = 'finished', ended_at = clock_timestamp()")
						time.Sleep(2 * time.Millisecond)
						a.open("later")
					}
					if work == "second attempt" {
						time.Sleep(2 * time.Millisecond)
						a.again()
					}
					for _, change := range []string{"DROP TABLE workflow_work", "ALTER TABLE definitions DROP COLUMN revoked_at",
						"ALTER TABLE workflow_assignments DROP COLUMN stop_refused", "ALTER TABLE workflow_assignments DROP COLUMN stop_refused_at", "UPDATE schema_migrations SET version = 5 WHERE part = 'workflow'"} {
						workflowtest.Exec(t, db, change)
					}
					if err := db.Migrate(t.Context(), Migrations(), workflow.Migrations()); err != nil {
						t.Fatal(err)
					}
					write(t, db, a.flows.AdoptWork)
					workflowtest.Exec(t, db, "UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE id = $1", c.revoked)
					sent := a.pass()
					state, reason := a.state()
					switch {
					case !strings.Contains(reason, c.reason) || c.reason == "" && reason != "":
						t.Errorf("The action is %v and says %q, want %q.", state, reason, c.reason)
					case work == "sent" && c.reason == "":
						if len(sent) != 0 || !open(state) {
							t.Errorf("The machine got %v. The action is %v.", sent, state)
						}
					case work == "sent":
						if len(sent) != 1 || sent[0].command.GetCancelActionRun().GetRunId() != a.id {
							t.Errorf("The machine got %v, want the cancellation.", sent)
						}
					case c.reason == "":
						if len(sent) != 1 || sent[0].command.GetRunAction().GetRunId() != a.id {
							t.Errorf("The machine got %v, want the action.", sent)
						}
					case len(sent) != 0 || state != lgtmv1.RunState_RUN_STATE_CANCELLED:
						t.Errorf("The machine got %v. The action is %v.", sent, state)
					}
				})
			})
		}
	}
}

// An agent asked for an action, and no machine has it yet. It is cancelled with the reason when the agent's
// step was refused or its run was stopped. An action of an accepted step still runs.
func TestQueuedActionOfARefusedStep(t *testing.T) {
	t.Parallel()
	const finish = "UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL"
	for name, c := range map[string]struct{ change, reason string }{
		"finished, profile above revoked":  {revokeAbove, "revoked version 1 of the profile Granter"},
		"finished, workflow above revoked": {"UPDATE definitions SET state = 'revoked' WHERE id = 'outer'", "revoked version 1 of the workflow outer"},
		"finished":                         {finish, ""},
		"refused":                          {"UPDATE workflow_run_steps SET state = 'failed'", "was refused or began again"},
		"stopped":                          {"UPDATE workflow_runs SET state = 'stopped'", "was stopped"},
		"accepted":                         {"UPDATE workflow_run_steps SET state = 'done'", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(t *testing.T, db *store.Store) {
				a := askAction(t, db, false)
				if strings.HasPrefix(name, "finished") {
					workflowtest.Exec(t, db, finish)
				}
				workflowtest.Exec(t, db, c.change)
				// The write that sends the action asks itself, also after a sweep that found nothing.
				if err := a.part.dispatch(t.Context()); err != nil {
					t.Fatal(err)
				}
				state, reason := a.state()
				if cancelled := state == lgtmv1.RunState_RUN_STATE_CANCELLED; cancelled != (c.reason != "") || !strings.Contains(reason, c.reason) {
					t.Errorf("The action run is %v and says %q.", state, reason)
				}
				if sent := a.link.sent(); (len(sent) == 1) != (c.reason == "") {
					t.Errorf("The machine got %v.", sent)
				}
			})
		})
	}
}
