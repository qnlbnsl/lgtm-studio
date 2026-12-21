package settings_test

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSessionReportsSuccessAfterTransfer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db, err := store.OpenSQLite(ctx, filepath.Join(t.TempDir(), "reports.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(ctx, agents.Migrations(), settings.Migrations()); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, query, args...)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	finish := func(agent string, want int) {
		t.Helper()
		var count int
		if err := db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if err := settings.RecordAgentOutcome(ctx, tx, agent, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, ""); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT count(*) FROM session_reports WHERE success_session IS NOT NULL").Scan(&count)
		}); err != nil {
			t.Fatal(err)
		}
		if count != want {
			t.Fatalf("after %s finished, got %d success markers, want %d", agent, count, want)
		}
	}
	transfer := func(from, to string) {
		t.Helper()
		exec(`INSERT INTO native_session_backups
    (id, agent_id, session_id, harness, sign_in_id, filename, digest, ciphertext, transferred)
    SELECT $1, id, session_id, harness, sign_in_id, 'backup', $2, $2, true FROM agents WHERE id = $1`, from, make([]byte, 32))
		exec("INSERT INTO native_session_restores (agent_id, backup_id) VALUES ($1, $2)", to, from)
	}
	exec("CREATE TABLE projects (id text PRIMARY KEY, repository_id text)")
	exec("UPDATE session_report_settings SET enabled = true")
	for _, id := range []string{"source", "middle", "destination", "unrelated"} {
		exec(`INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state,
    last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, session_id, sign_in_id, sign_in_revision)
    VALUES ($1, $1, $1, 'Lead', 'codex', 1, 'idle', 1, false, 1, 1, 1, 'native', '00000000-0000-4000-8000-000000000001', 1)`, id)
	}
	finish("source", 1)
	transfer("source", "middle")
	finish("middle", 1)
	transfer("middle", "destination")
	finish("destination", 1)

	// Before the fix, a first success after transfer used the middle agent's key.
	legacy := sha256.Sum256([]byte("middle\x00native"))
	exec("UPDATE session_reports SET agent_id = 'middle', project_id = 'middle', success_session = $1", legacy[:])
	finish("destination", 1)

	finish("unrelated", 2)
	exec("UPDATE agents SET session_id = 'fresh' WHERE id = 'destination'")
	finish("destination", 3)
}
