package workflow_test

import (
	"context"
	"crypto/sha256"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// A server that had no runs is upgraded while six builders of a project work, which is the limit of
// the workflow. The builders keep their places, so a seventh one waits, and it begins after one of
// them ended. An agent that ended before the upgrade holds no place.
func TestAdoptCountsTheAgentsAtWork(t *testing.T) {
	t.Parallel()
	upgrade := func(t *testing.T, db *store.Store) {
		exec := func(query string, args ...any) { t.Helper(); workflowtest.Exec(t, db, query, args...) }
		for _, table := range []string{
			"projects (id text PRIMARY KEY, repository_id text, deleted boolean, archived boolean, import_request_id text, kind text)",
			"agents (id text PRIMARY KEY, role text, architecture_chat boolean, project_id text, chat_id text, holds_folder boolean, state text, started_by_agent_id text, resume_mark text)",
			"chats (id text PRIMARY KEY, repository_id text)",
			"sprints (id text PRIMARY KEY, project_id text, phase_id text, workflow_sha256 bytea)",
			"project_stages (project_id text PRIMARY KEY, workflow_sha256 bytea)",
		} {
			exec("CREATE TABLE " + table)
		}
		workflowtest.RoleTexts(t, db)
		all := workflow.Migrations()
		earlier := fstest.MapFS{}
		files, err := fs.ReadDir(all.Files, ".")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if file.Name() < "0005_" {
				data, err := fs.ReadFile(all.Files, file.Name())
				if err != nil {
					t.Fatal(err)
				}
				earlier[file.Name()] = &fstest.MapFile{Data: data}
			}
		}
		if err := db.Migrate(t.Context(), store.Migrations{Part: all.Part, Files: earlier}); err != nil {
			t.Fatal(err)
		}
		kept := []byte("{}")
		sum := sha256.Sum256(kept)
		exec("INSERT INTO workflow_copies (sha256, body) VALUES ($1, $2)", sum[:], kept)
		exec("INSERT INTO projects VALUES ('project', 'repository', false, false, NULL, NULL)")
		exec("INSERT INTO sprints VALUES ('sprint', 'project', 'build', $1)", sum[:])
		exec("INSERT INTO project_stages VALUES ('project', $1)", sum[:])
		exec("INSERT INTO agents VALUES ('lead', 'lead', false, 'project', NULL, true, 'working', NULL, NULL), ('ended', 'builder', false, 'project', NULL, false, 'stopped', 'lead', NULL)")
		for _, id := range []string{"1", "2", "3", "4", "5", "6"} {
			exec("INSERT INTO agents VALUES ($1, 'builder', false, 'project', NULL, true, 'working', 'lead', NULL)", id)
		}
		if err := db.Migrate(t.Context(), all); err != nil {
			t.Fatal(err)
		}
		workflowtest.OtherWork(t, db)
		workflowtest.Adopt(t, db)

		room := func() (assigned, held int, reason string) {
			t.Helper()
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				var run string
				if err := tx.QueryRow(ctx, `SELECT id, (SELECT count(*) FROM workflow_assignments WHERE run_id = r.id),
(SELECT count(*) FROM workflow_reservations WHERE run_id = r.id AND released_at IS NULL) FROM workflow_runs r`).Scan(&run, &assigned, &held); err != nil {
					return err
				}
				full, err := workflow.NewService(db).Room(ctx, tx, run, "builder", "new", false)
				reason = full.Reason
				return err
			}); err != nil {
				t.Fatal(err)
			}
			return assigned, held, reason
		}
		if assigned, held, reason := room(); assigned != 8 || held != 7 || reason != "The run has 6 agents of builder, which is the limit." {
			t.Fatalf("After the upgrade %d agents are assigned, %d hold a place, and the seventh builder hears %q.", assigned, held, reason)
		}
		exec("UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = '3'")
		if _, _, reason := room(); reason != "" {
			t.Fatalf("The place of the ended builder is not free: %s", reason)
		}
	}
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, err := store.Open(t.Context(), storetest.NewDatabase(t, "workflow_adopt"), store.ConnectionPolicy{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		upgrade(t, db)
	})
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "workflow.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		upgrade(t, db)
	})
}
