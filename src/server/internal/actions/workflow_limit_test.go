package actions

import (
	"context"
	"path/filepath"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// The workflow run of two agents has room for one action run. The run of the second agent waits on its free
// machine and names the limit, while the owner's run on that machine goes. It is sent once the first one has
// ended, and it is cancelled when its workflow run was stopped before.
func TestWorkflowLimitHoldsAnActionBack(t *testing.T) {
	t.Parallel()
	open := map[string]func(t *testing.T) (*store.Store, error){
		"PostgreSQL": func(t *testing.T) (*store.Store, error) {
			return store.Open(t.Context(), storetest.NewDatabase(t, "action_limits"), store.ConnectionPolicy{})
		},
		"SQLite": func(t *testing.T) (*store.Store, error) {
			return store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "actions.sqlite"))
		},
	}
	for name, open := range open {
		for _, end := range []string{"the first run ends", "the workflow run is stopped"} {
			t.Run(name+"/"+end, func(t *testing.T) {
				t.Parallel()
				db, err := open(t)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(db.Close)
				exec := func(query string, args ...any) { t.Helper(); workflowtest.Exec(t, db, query, args...) }
				exec(`CREATE TABLE repositories (id text PRIMARY KEY, main_branch text NOT NULL, name text NOT NULL, remote text, scratch boolean NOT NULL DEFAULT false)`)
				exec(`CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, resolved_path text NOT NULL, first_commit text, root_commits text)`)
				exec(`CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, lead_agent_id text NOT NULL, archived boolean NOT NULL DEFAULT false, import_request_id text, kind text)`)
				exec(`CREATE TABLE agents (id text PRIMARY KEY, project_id text, machine_id text, worktree_path text, branch text, state text NOT NULL DEFAULT 'working', holds_folder boolean NOT NULL DEFAULT false, started_by_agent_id text, resume_mark text)`)
				exec(`CREATE TABLE test_runs (id text PRIMARY KEY, finished_at timestamptz)`)
				exec(`CREATE TABLE test_jobs (id text PRIMARY KEY, run_id text, state text NOT NULL, stop_requested boolean NOT NULL, stop_sent boolean NOT NULL, left_running boolean NOT NULL)`)
				if err := db.Migrate(t.Context(), Migrations(), workflow.Migrations()); err != nil {
					t.Fatal(err)
				}
				workflowtest.RoleTexts(t, db)
				exec(`INSERT INTO repositories (id, main_branch, name) VALUES ('r1', 'main', 'shop')`)
				exec(`INSERT INTO projects (id, repository_id, lead_agent_id) VALUES ('p1', 'r1', $1)`, lead)
				exec(`INSERT INTO action_approvals VALUES ('r1', $1, $2)`, buildYml, fixtureDigest)
				workflowtest.Run(t, db, "p1", &lgtmv1.Workflow{Version: 1, Id: "one", Name: "One", ActionLimit: 1,
					Agents: []*lgtmv1.WorkflowAgent{{Id: "main", Profile: "builder", Folder: 1, Work: 1, WorkArea: lgtmv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}},
					Steps:  []*lgtmv1.WorkflowStep{{Id: "do", Name: "Do", Agent: "main", Instructions: "Do it."}}})
				workflows := workflow.NewService(db)
				for agent, machine := range map[string]string{lead: desk, worker: laptop} {
					exec(`INSERT INTO agents (id, project_id, machine_id) VALUES ($1, 'p1', $2)`, agent, machine)
					write(t, db, func(ctx context.Context, tx *store.Tx) error {
						run, err := workflowtest.RunOf(ctx, tx, "p1")
						if err != nil {
							return err
						}
						_, err = workflows.Assign(ctx, tx, run, agent, "main", "", 0)
						return err
					})
				}
				const first, second, owners = "01930000-0000-7000-8000-0000000000a1", "01930000-0000-7000-8000-0000000000a2", "01930000-0000-7000-8000-0000000000a3"
				insert := func(id, machine, starter string, agent any) {
					exec(`INSERT INTO action_runs (id, project_id, repository_id, path, name, commit, branch, machine_id, checkout_path, starter, starter_agent_id, workflow_sha256)
VALUES ($1, 'p1', 'r1', $2, 'Build', $3, 'main', $4, '/work', $5, $6, $7)`, id, buildYml, headOne, machine, starter, agent, fixtureDigest)
					if asker, ok := agent.(string); ok {
						write(t, db, func(ctx context.Context, tx *store.Tx) error {
							return workflows.Ask(ctx, tx, workflow.ResourceAction, id, asker)
						})
					}
				}
				insert(first, desk, "agent", lead)
				insert(second, laptop, "agent", worker)
				insert(owners, laptop, "owner", nil)
				sent := &fakeLink{}
				part := New(Options{Store: db, Commands: sent, Workflows: workflows})
				pass := func() {
					t.Helper()
					for _, machine := range []string{desk, laptop} {
						write(t, db, func(ctx context.Context, tx *store.Tx) error { return part.sendNext(ctx, tx, machine, studioCheck{}) })
					}
				}
				at := func(id string) (state int, wasSent bool, reason string) {
					t.Helper()
					if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
						return tx.QueryRow(ctx, "SELECT state, sent, reason FROM action_runs WHERE id = $1", id).Scan(&state, &wasSent, &reason)
					}); err != nil {
						t.Fatal(err)
					}
					return state, wasSent, reason
				}
				finish := func(id string) {
					exec(`UPDATE action_runs SET state = 3, ended_at = transaction_timestamp() WHERE id = $1`, id)
				}
				pass()
				pass()
				if _, went, reason := at(second); went || reason != "The run has 1 action run, which is its limit." {
					t.Fatalf("The second run was sent: %t, with the reason %q.", went, reason)
				}
				for _, id := range []string{first, owners} {
					if _, went, _ := at(id); !went {
						t.Fatalf("The run %s was not sent.", id)
					}
				}
				finish(owners)
				if end == "the workflow run is stopped" {
					exec("UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp()")
					pass()
					if state, went, reason := at(second); went || state != int(lgtmv1.RunState_RUN_STATE_CANCELLED) || reason != "The run of the agent that asked for it was stopped." {
						t.Fatalf("The second run has the state %d, sent %t, and says %q.", state, went, reason)
					}
					return
				}
				finish(first)
				pass()
				if _, went, reason := at(second); !went || reason != "" {
					t.Fatalf("The second run was sent: %t, with the reason %q.", went, reason)
				}
			})
		}
	}
}

func write(t *testing.T, db *store.Store, do func(context.Context, *store.Tx) error) {
	t.Helper()
	if err := db.Write(t.Context(), do); err != nil {
		t.Fatal(err)
	}
}
