package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Upgrade populated installations through the real migration ledger.
func TestPreviewRoleUpgrade(t *testing.T) {
	for _, mode := range []string{"SQLite", "PostgreSQL"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			var db *Store
			if mode == "SQLite" {
				db = openLocalDB(t, filepath.Join(t.TempDir(), "db.sqlite"))
			} else {
				db, _, _ = poolOpen(t, "previewupgrade")
			}
			ctx := t.Context()
			const dir = "../machines/migrations"
			files := map[string]string{}
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range entries {
				if e.Name() >= "0009" {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				files[e.Name()] = string(data)
			}
			if err := db.Migrate(ctx, Migrations{Part: "machines", Files: migrateFiles(files)}); err != nil {
				t.Fatal(err)
			}
			ids := []string{"0190a000-0000-7000-8000-0000000000aa", "0190a000-0000-7000-8000-0000000000bb"}
			err = db.Write(ctx, func(ctx context.Context, tx *Tx) error {
				for n, id := range ids {
					key := make([]byte, 32)
					key[0] = byte(n)
					if _, err := tx.Exec(ctx, `INSERT INTO machines(id,public_key,host_name,name,approval,state_revision,token_id,runs_agents,runs_tests) VALUES($1,$2,'host',$1,'approved',7,$1,$3,true)`, id, key, n == 0); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, "INSERT INTO runner_hosts(host_key) VALUES($1)", key); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, `INSERT INTO runner_invitations(id,host_key,host_name,state,requested_at,runs_agents,runs_tests) VALUES($1,$2,'host','open',$3,$4,true)`, id, key, time.Now(), n == 0); err != nil {
						return err
					}
				}
				// An inherited owner override must also be cleared when a
				// machine upgrades without an edit to its resource level.
				_, err := tx.Exec(ctx, "UPDATE machines SET owner_agent_limit=1 WHERE id=$1", ids[0])
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(ctx, Migrations{Part: "machines", Files: os.DirFS(dir)}); err != nil {
				t.Fatal(err)
			}
			if err := db.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
				for n, id := range ids {
					var enabled, invited, cleared bool
					var rev int
					if err := tx.QueryRow(ctx, "SELECT m.runs_previews,i.runs_previews,m.state_revision,m.owner_agent_limit IS NULL FROM machines m JOIN runner_invitations i ON i.id=m.id WHERE m.id=$1", id).Scan(&enabled, &invited, &rev, &cleared); err != nil {
						return err
					}
					if enabled != (n == 0) || invited != enabled || rev != 9-2*n || !cleared {
						t.Errorf("row %d got preview=%v invitation=%v revision=%d cleared=%v", n, enabled, invited, rev, cleared)
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
