package testruns

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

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
// ones. A version that was revoked before has no time of its revocation, and a job that was stopped before
// is not left on a machine. After the step, a revocation above a finished run stops the job that a runner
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
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM definitions WHERE id = 'old' AND state = 'revoked' AND revoked_at IS NULL), EXISTS (SELECT 1 FROM test_jobs WHERE id = 'old' AND left_running)").Scan(&kept, &left)
			if !kept || left {
				t.Errorf("The revoked version is kept: %t. The stopped job is left on a machine: %t.", kept, left)
			}
			return err
		})
		testStoppedRunBelow(t, f, false, true, []string{"UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL",
			"UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE id = 'granter'"}, "revoked version 1 of the profile Granter")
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
