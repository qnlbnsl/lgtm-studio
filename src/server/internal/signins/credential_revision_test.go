package signins

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSessionCredentialMigrationRepairsOnlyStoredCredentials(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "signins_credential_migration")
	studio := f.addMachine(t, "studio", HarnessCodex, HarnessCursor, HarnessAntigravity)
	stored := f.add(t, HarnessCodex, "Stored", "")
	missing := f.add(t, HarnessCodex, "No session", "")
	cursor := f.add(t, HarnessCursor, "Cursor", "")
	antigravity := f.add(t, HarnessAntigravity, "Antigravity", "")
	f.plantSession(t, stored.GetId(), HarnessCodex, studio, codexSession("old-session"), 1)
	f.plantSession(t, cursor.GetId(), HarnessCursor, studio, []byte("fixture-session"), 1)
	f.plantSession(t, antigravity.GetId(), HarnessAntigravity, studio, []byte("fixture-session"), 1)
	script, err := embeddedMigrations.ReadFile("migrations/0006_session_credential_revision.sql")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := f.store.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, string(script))
			return err
		}); err != nil {
			t.Fatal(err)
		}
		for _, check := range []struct {
			id   string
			want int64
		}{{stored.GetId(), 1}, {missing.GetId(), 0}, {cursor.GetId(), 1}, {antigravity.GetId(), 0}} {
			var got int64
			err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				return tx.QueryRow(ctx, "SELECT revision FROM sign_ins WHERE id=$1", check.id).Scan(&got)
			})
			if err != nil || got != check.want {
				t.Fatalf("The migrated credential revision is %d, want %d: %v", got, check.want, err)
			}
		}
	}
}
