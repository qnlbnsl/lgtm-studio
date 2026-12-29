package testruns

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// Studio already ran with workflow migration 0005 and test migration 0016. Its database takes the later
// ones. A version that was revoked before has the time of the upgrade, and a job that was stopped before it
// reached a machine is not left on one. After the step, a revocation above a finished run stops the job that a runner
// has.
func TestUpgradeAddsTheEndOfAuthority(t *testing.T) {
	t.Parallel()
	upgrade := func(t *testing.T, db *store.Store) {
		until := func(part store.Migrations, next string) store.Migrations {
			t.Helper()
			files, err := fs.ReadDir(part.Files, ".")
			if err != nil {
				t.Fatal(err)
			}
			earlier := fstest.MapFS{}
			for _, file := range files {
				if file.Name() < next {
					data, err := fs.ReadFile(part.Files, file.Name())
					if err != nil {
						t.Fatal(err)
					}
					earlier[file.Name()] = &fstest.MapFile{Data: data}
				}
			}
			return store.Migrations{Part: part.Part, Files: earlier}
		}
		if err := db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
			until(workflow.Migrations(), "0006_"), agents.Migrations(), until(Migrations(), "0017_")); err != nil {
			t.Fatal(err)
		}
		workflowtest.Exec(t, db, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'old', 1, 'Old', $1, $2, 'revoked', now())`, []byte("{}"), make([]byte, 32))
		workflowtest.Exec(t, db, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('old', 'lake', 'main', false)")
		workflowtest.Exec(t, db, `INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256, definition,
    definition_sha256, definition_differs, state, finished_at) VALUES ('old', 'old', 'check', 1, 'tree', false, 0, $1, '', $1, false, 'stopped', now())`, make([]byte, 32))
		workflowtest.Exec(t, db, "INSERT INTO test_legs (run_id, suite_key, os, position, state, test_budget_ms) VALUES ('old', 'suite', 'linux', 0, 'stopped', 1000)")
		workflowtest.Exec(t, db, "INSERT INTO test_jobs (id, run_id, suite_key, os, kind, state) VALUES ('old', 'old', 'suite', 'linux', 'part', 'stopped')")

		f := newFixtureFromStore(t, db)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var kept, left bool
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM definitions WHERE id = 'old' AND state = 'revoked' AND revoked_at IS NOT NULL), EXISTS (SELECT 1 FROM test_jobs WHERE id = 'old' AND left_running)").Scan(&kept, &left)
			if !kept || left {
				t.Errorf("The revoked version has a time: %t. The stopped job is left on a machine: %t.", kept, left)
			}
			return err
		})
		testStoppedRunBelow(t, f, false, true, changes(t, f, "UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL",
			"UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE id = 'granter'"), "revoked version 1 of the profile Granter")
	}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, err := store.Open(t.Context(), storetest.NewDatabase(t, "test_authority"), store.ConnectionPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		upgrade(t, db)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "authority.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		upgrade(t, db)
	})
}

// before takes the database back to the state in which Studio ran without the end of authority. The rows stay
// as they are, so the change that follows must write what the earlier server wrote.
func before(t *testing.T, f *fixture, changes ...string) {
	t.Helper()
	for _, change := range append(changes, "ALTER TABLE definitions DROP COLUMN revoked_at",
		"ALTER TABLE workflow_assignments DROP COLUMN stop_refused", "ALTER TABLE workflow_assignments DROP COLUMN stop_refused_at", "ALTER TABLE test_jobs DROP COLUMN left_running",
		"DROP TABLE workflow_work",
		"DROP TABLE test_run_comparisons", "DROP INDEX test_base_attempts",
		"ALTER TABLE test_task_runs DROP COLUMN accepted_failures", "ALTER TABLE test_task_runs DROP COLUMN base_commit",
		"ALTER TABLE test_runs DROP COLUMN base_commit", "ALTER TABLE test_runs DROP COLUMN comparison_suite",
		"ALTER TABLE test_runs DROP COLUMN comparison_limited", "ALTER TABLE test_runs DROP COLUMN comparison_problem", "ALTER TABLE test_runs DROP COLUMN accepted_failures",
		"UPDATE schema_migrations SET version = 5 WHERE part = 'workflow'", "UPDATE schema_migrations SET version = 16 WHERE part = 'testruns'") {
		workflowtest.Exec(t, f.store, change)
	}
}

// upgraded starts the new server on that database.
func upgraded(t *testing.T, f *fixture, flows *workflow.Service) {
	t.Helper()
	if err := f.store.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		workflow.Migrations(), agents.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	f.write(t, flows.AdoptWork)
}

// The owner revoked the profile above before the upgrade, and a job waits for a place since then. The run of
// the job finished before the revocation, so the job is cancelled with the reason. A run that is still open
// began after the revocation, because a revocation ends every open run below. Its job goes on.
func TestUpgradeAfterARevocation(t *testing.T) {
	t.Parallel()
	const revoke = "UPDATE definitions SET state = 'revoked' WHERE id = 'granter'"
	onBothDatabases(t, "the run finished", func(t *testing.T, f *fixture) {
		work := askBelow(t, f, false, false)
		before(t, f, "UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL", revoke)
		upgraded(t, f, work.flows)
		if commands := work.pass(); len(commands) != 0 {
			t.Errorf("The runner got %v.", commands)
		}
		if got := f.run(t, work.id); !strings.Contains(got.GetProofStatus(), "revoked version 1 of the profile Granter") {
			t.Errorf("The test run is %v and says %q.", got.GetState(), got.GetProofStatus())
		}
	})
	onBothDatabases(t, "the run goes on", func(t *testing.T, f *fixture) {
		work := askBelow(t, f, false, false)
		before(t, f, revoke)
		upgraded(t, f, work.flows)
		if commands := work.pass(); len(commands) != 1 || commands[0].GetRunTestPart() == nil {
			t.Errorf("The runner got %v, want the job of the run that goes on.", commands)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			lost, err := workflow.Revoked(ctx, tx, f.agent)
			if lost {
				t.Error("The upgrade took the agent of the open run its work.")
			}
			return err
		})
	})
}

// An agent asked for tests before the upgrade. When the owner chose another workflow after that, the agent has
// another profile now, and nothing says for certain what the tests belong to. They are cancelled at the upgrade
// with a reason. When the agent still has the assignment with which it asked, its tests go on, and they end with
// that profile and no other one. The proof that a test can fail follows the same rule.
func TestUpgradeWithTestsOfAnAgent(t *testing.T) {
	t.Parallel()
	for _, w := range []struct {
		name        string
		proof, sent bool
	}{{"tests wait", false, false}, {"tests run", false, true}, {"proof waits", true, false}, {"proof runs", true, true}} {
		onBothDatabases(t, "another workflow since, "+w.name, func(t *testing.T, f *fixture) {
			testStoppedRunBelow(t, f, w.proof, w.sent, func(work uselessWork) {
				chooseLater(t, f, work.flows)
				before(t, f)
				upgraded(t, f, work.flows)
			}, "Studio was updated")
		})
		for _, c := range []struct{ revoked, reason string }{{"writer", "revoked this version of the profile Writer"}, {"other", ""}} {
			onBothDatabases(t, "same assignment, "+w.name+", revoked "+c.revoked, func(t *testing.T, f *fixture) {
				change := func(work uselessWork) {
					before(t, f)
					upgraded(t, f, work.flows)
					workflowtest.Exec(t, f.store, "UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE id = $1", c.revoked)
				}
				if c.reason != "" {
					testStoppedRunBelow(t, f, w.proof, w.sent, change, c.reason)
					return
				}
				work := askBelow(t, f, w.proof, false)
				if w.sent {
					if commands := work.pass(); len(commands) != 1 {
						t.Fatalf("The runner got %v, want one job.", commands)
					}
				}
				change(work)
				commands := work.pass()
				if w.sent && len(commands) != 0 || !w.sent && (len(commands) != 1 || commands[0].GetStopTestJob() != nil) {
					t.Errorf("The runner got %v. The test run says %q.", commands, f.run(t, work.id).GetProofStatus())
				}
			})
		}
	}
}

// Work that an agent without a run asked for has no authority to lose. A later start of the same server does not
// take it for work from before the upgrade, also when the agent has a run by then.
func TestSecondStartKeepsTheWorkOfAnAgentWithoutARun(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, "tests wait", func(t *testing.T, f *fixture) {
		work := askBelow(t, f, false, false)
		workflowtest.Exec(t, f.store, "DELETE FROM workflow_work")
		workflowtest.Exec(t, f.store, "DELETE FROM workflow_assignments")
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return work.flows.Ask(ctx, tx, workflow.ResourceTest, work.id, f.agent)
		})
		chooseLater(t, f, work.flows)
		f.write(t, work.flows.AdoptWork)
		if commands := work.pass(); len(commands) != 1 || commands[0].GetRunTestPart() == nil {
			t.Errorf("The runner got %v, want the job. The test run says %q.", commands, f.run(t, work.id).GetProofStatus())
		}
	})
}

// The runner is away with a job that the earlier server stopped or moved. That server sent the stop once and
// gave the place back. After the upgrade the runner gets the stop again, and the job has its place until the
// runner reports the end. A job whose end the runner had reported, and one of a removed machine, have none.
func TestUpgradeWithAStoppedJobOnARunnerThatIsAway(t *testing.T) {
	t.Parallel()
	const given = "UPDATE workflow_reservations SET released_at = transaction_timestamp()"
	for _, c := range []struct {
		name, job string
		left      bool
	}{
		{"stopped", "state = 'stopped'", true},
		{"moved", "state = 'moved'", true},
		{"stop on its way", "state = 'sent'", true},
		{"end reported", "state = 'stopped', fault = 'TEST_JOB_FAULT_STOPPED'", false},
		{"machine removed", "state = 'moved', machine_id = 'gone'", false},
	} {
		onBothDatabases(t, c.name, func(t *testing.T, f *fixture) {
			work := askBelow(t, f, false, false)
			first := work.pass()
			if len(first) != 1 {
				t.Fatalf("The runner got %v, want one job.", first)
			}
			job := first[0].GetRunTestPart().GetJobId()
			changes := []string{"UPDATE test_jobs SET stop_requested = true, stop_sent = true, ended_at = transaction_timestamp(), " + c.job + " WHERE id = '" + job + "'"}
			if c.name != "stop on its way" {
				changes = append(changes, "UPDATE test_legs SET state = 'stopped'", "UPDATE test_runs SET state = 'stopped', finished_at = transaction_timestamp()", given)
			}
			before(t, f, changes...)
			upgraded(t, f, work.flows)
			held := func(want int) {
				t.Helper()
				if err := work.flows.Release(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					var n int
					err := tx.QueryRow(ctx, "SELECT count(*) FROM workflow_reservations WHERE released_at IS NULL AND resource IN ('test', 'runner_request')").Scan(&n)
					if n != want {
						t.Errorf("The job holds %d places, want %d.", n, want)
					}
					return err
				})
			}
			commands := work.pass()
			if !c.left {
				if len(commands) != 0 {
					t.Errorf("The runner got %v.", commands)
				}
				held(0)
				return
			}
			if len(commands) != 1 || commands[0].GetStopTestJob().GetJobId() != job {
				t.Fatalf("The runner got %v, want the stop of its job.", commands)
			}
			held(2)
			f.report(t, work.runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
				JobId: job, Fault: linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED,
			}}})
			held(0)
		})
	}
}
