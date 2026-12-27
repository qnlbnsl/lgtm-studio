package migrated

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Two processes share one folder and no memory, so each call here forgets what the process already read.
func TestSQLiteSchemaIsPreparedOnceForTheRun(t *testing.T) {
	// Serial. The folder comes from the environment.
	folder := t.TempDir()
	t.Setenv(schemaFolder, folder)
	part := store.Migrations{Part: "gizmos", Files: fstest.MapFS{
		"0001_gizmos.sql": &fstest.MapFile{Data: []byte("CREATE TABLE gizmos (id text PRIMARY KEY);")},
	}}
	key, err := Key(part)
	if err != nil {
		t.Fatal(err)
	}
	// An earlier run of this test in the same process keeps the schema too.
	sqliteSchemas.Delete(key)
	t.Cleanup(func() { sqliteSchemas.Delete(key) })
	path := filepath.Join(folder, key+".sqlite")
	// A process that ended during the preparation left its lock file and a part of the schema.
	for _, rest := range []string{filepath.Join(folder, key+".lock"), path + ".new"} {
		if err := os.WriteFile(rest, []byte("rest"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(db *store.Store) {
		t.Helper()
		if err := db.Migrate(t.Context(), part); err != nil {
			t.Fatalf("The copy did not accept its own migrations: %v", err)
		}
		// The second copy would refuse the same key if it had the row of the first.
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO gizmos (id) VALUES ('one')")
			return err
		}); err != nil {
			t.Fatalf("The copy has no empty table of its own: %v", err)
		}
	}
	insert(OpenSQLite(t, part))
	first, err := os.Stat(path)
	if err != nil {
		t.Fatalf("The schema is not in the folder of the run: %v", err)
	}
	sqliteSchemas.Delete(key)
	insert(OpenSQLite(t, part))
	second, err := os.Stat(path)
	if err != nil || !os.SameFile(first, second) || !first.ModTime().Equal(second.ModTime()) {
		t.Fatalf("The second process prepared the schema again (%v).", err)
	}
}
