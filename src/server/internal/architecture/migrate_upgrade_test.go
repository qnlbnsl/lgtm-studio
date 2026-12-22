package architecture

import (
	"context"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// architectureMigrationsBefore returns the Architecture migrations whose names sort before prefix.
func architectureMigrationsBefore(t *testing.T, prefix string) store.Migrations {
	t.Helper()
	current := Migrations()
	entries, err := fs.ReadDir(current.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, entry := range entries {
		if strings.Compare(entry.Name(), prefix) >= 0 {
			break
		}
		data, err := fs.ReadFile(current.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = &fstest.MapFile{Data: data}
	}
	return store.Migrations{Part: current.Part, Files: files}
}

// newestArchitectureVersion is the number of Architecture migrations, which is the version that a
// migrated database records.
func newestArchitectureVersion(t *testing.T) int {
	t.Helper()
	entries, err := fs.ReadDir(Migrations().Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

// withArchitecture replaces the Architecture part of the fixture's migrations.
func withArchitecture(part store.Migrations) []store.Migrations {
	parts := fixtureMigrations()
	parts[len(parts)-1] = part
	return parts
}

func architectureVersion(t *testing.T, db *store.Store) int {
	t.Helper()
	var version int
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, `SELECT version FROM schema_migrations WHERE part = 'architecture'`).Scan(&version)
	}); err != nil {
		t.Fatal(err)
	}
	return version
}

// TestArchitectureMigratesFreshAndFromVersionFive checks the migrations that the parity work of
// 2026-12-18 added after version 5, on SQLite and on PostgreSQL. A fresh database reaches the
// newest version. A database at version 5 that holds a description upgrades to the newest
// version, keeps the description, and gives it an empty technical sentence and no review mark.
func TestArchitectureMigratesFreshAndFromVersionFive(t *testing.T) {
	t.Parallel()
	newest := newestArchitectureVersion(t)
	if newest <= 5 {
		t.Fatalf("Architecture has %d migrations, so nothing follows version 5.", newest)
	}
	stores := map[string]func(t *testing.T, parts []store.Migrations) *store.Store{
		"sqlite": func(t *testing.T, parts []store.Migrations) *store.Store {
			db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			if err := db.Migrate(t.Context(), parts...); err != nil {
				t.Fatalf("The migrations could not be applied: %v", err)
			}
			return db
		},
		"postgres": func(t *testing.T, parts []store.Migrations) *store.Store {
			return migrated.NewStore(t, "architecture", parts...)
		},
	}
	for name, open := range stores {
		t.Run(name+"/fresh", func(t *testing.T) {
			t.Parallel()
			db := open(t, fixtureMigrations())
			if got := architectureVersion(t, db); got != newest {
				t.Fatalf("A fresh database records Architecture version %d, want %d.", got, newest)
			}
		})
		t.Run(name+"/from-5", func(t *testing.T) {
			t.Parallel()
			db := open(t, withArchitecture(architectureMigrationsBefore(t, "0006_")))
			if got := architectureVersion(t, db); got != 5 {
				t.Fatalf("The fixture database records Architecture version %d, want 5.", got)
			}
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if _, err := tx.Exec(ctx, `INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('shop', 'shop', 'main', false)`); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO architecture_descriptions (repository_id, item, fingerprint, signature, label, summary, technical, updated_at, seq)
VALUES ('shop', 'f:server/main.go', 'fp', 'sig', 'Backend start', 'Starts the backend.', 'A Go program that opens the store.', $1, 1)`, time.Now().UTC())
				return err
			}); err != nil {
				t.Fatal(err)
			}
			if err := db.Migrate(t.Context(), fixtureMigrations()...); err != nil {
				t.Fatalf("The upgrade from version 5 failed: %v", err)
			}
			if got := architectureVersion(t, db); got != newest {
				t.Fatalf("The upgraded database records Architecture version %d, want %d.", got, newest)
			}
			var list []descriptionRow
			if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				saved, err := listDescriptions(ctx, tx, "shop")
				for _, d := range saved {
					list = append(list, descriptionRow{d.Item, d.Summary, d.Technical, d.Review})
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
			want := descriptionRow{"f:server/main.go", "Starts the backend.", "A Go program that opens the store.", false}
			if len(list) != 1 || list[0] != want {
				t.Fatalf("After the upgrade the descriptions are %+v, want %+v.", list, want)
			}
		})
	}
}

type descriptionRow struct {
	item, summary, technical string
	review                   bool
}
