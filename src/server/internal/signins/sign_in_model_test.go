package signins

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Models is the one place of the models for new agents. The upgrade drops the model that an account
// saved and no start used, and keeps the account.
func TestUpgradeDropsTheModelOfAnAccount(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "PostgreSQL", true: "SQLite"}[local], func(t *testing.T) {
			t.Parallel()
			var db *store.Store
			var err error
			if local {
				db, err = store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "signins.sqlite"))
			} else {
				db, err = store.Open(t.Context(), storetest.NewDatabase(t, "signins_model"), store.ConnectionPolicy{})
			}
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			before := Migrations()
			files := fstest.MapFS{}
			entries, err := fs.ReadDir(before.Files, ".")
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if entry.Name() >= "0012" {
					continue
				}
				data, err := fs.ReadFile(before.Files, entry.Name())
				if err != nil {
					t.Fatal(err)
				}
				files[entry.Name()] = &fstest.MapFile{Data: data}
			}
			before.Files = files
			if err := db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), before); err != nil {
				t.Fatal(err)
			}
			id, err := store.NewID()
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `INSERT INTO sign_ins (id, harness, name, position, default_model_id, added_at, secret_changed_at)
VALUES ($1, 'claude', 'Main', 0, 'opus', now(), now())`, id)
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(t.Context(), machines.Migrations(), link.Migrations(), Migrations()); err != nil {
				t.Fatal(err)
			}
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				r, err := readRecord(ctx, tx, id)
				if err != nil || r.name != "Main" || !r.enabled {
					t.Errorf("The account after the upgrade is %+v (%v).", r, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var model *string
				return tx.QueryRow(ctx, "SELECT default_model_id FROM sign_ins WHERE id = $1", id).Scan(&model)
			}); err == nil {
				t.Error("The account still stores a model for new agents.")
			}
		})
	}
}
