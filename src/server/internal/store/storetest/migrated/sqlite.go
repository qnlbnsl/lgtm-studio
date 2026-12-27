package migrated

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/gofrs/flock"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// schemaFolder names the folder in which the processes of one test run share their SQLite schemas.
// scripts/go-test-pool.sh makes it for a run and removes it at the end, so a file in it never
// outlives the code that made it. Without the folder, each process prepares its own schemas.
const schemaFolder = "LGTM_TEST_SQLITE_SCHEMAS"

// OpenSQLite opens a private SQLite database with the tables of the given parts, and closes it at the end of
// the test. With the race detector the migrations of a whole server take half a minute, and a copy takes
// milliseconds. A test of the migrations themselves opens an empty database instead.
func OpenSQLite(t testing.TB, parts ...store.Migrations) *store.Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "studio.sqlite")
	SQLiteFile(t, path, parts...)
	db, err := store.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatalf("Opening the SQLite fixture store failed: %v", err)
	}
	t.Cleanup(db.Close)
	return db
}

// SQLiteFile writes a private database with the tables of the given parts to path, without any data.
// A later Migrate finds an up-to-date ledger, and still adds a part that is missing here.
func SQLiteFile(t testing.TB, path string, parts ...store.Migrations) {
	t.Helper()
	image, err := sqliteImage(t.Context(), parts)
	if err != nil {
		t.Fatalf("Preparing the SQLite schema failed: %v", err)
	}
	if err := os.WriteFile(path, image, 0o600); err != nil {
		t.Fatal(err)
	}
}

// sqliteSchema is a schema that this process has read or prepared.
type sqliteSchema struct {
	mu    sync.Mutex
	image []byte
}

var sqliteSchemas sync.Map // from the key of the migrations to its *sqliteSchema

func sqliteImage(ctx context.Context, parts []store.Migrations) ([]byte, error) {
	key, err := Key(parts...)
	if err != nil {
		return nil, err
	}
	entry, _ := sqliteSchemas.LoadOrStore(key, new(sqliteSchema))
	schema := entry.(*sqliteSchema)
	schema.mu.Lock()
	defer schema.mu.Unlock()
	if schema.image == nil {
		schema.image, err = sharedSQLiteImage(ctx, key, parts)
	}
	return schema.image, err
}

// sharedSQLiteImage reads the schema that another process of the run prepared, or prepares it for all of them.
func sharedSQLiteImage(ctx context.Context, key string, parts []store.Migrations) ([]byte, error) {
	folder := os.Getenv(schemaFolder)
	if folder == "" {
		return prepareSQLite(ctx, parts)
	}
	path := filepath.Join(folder, key+".sqlite")
	// A finished schema appears under its name in one step, so a reader needs no lock.
	if image, err := os.ReadFile(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return image, err
	}
	// The system releases the lock of a process that ends during the preparation.
	lock := flock.New(filepath.Join(folder, key+".lock"))
	if err := lock.Lock(); err != nil {
		return nil, err
	}
	defer lock.Close()
	if image, err := os.ReadFile(path); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return image, err
	}
	image, err := prepareSQLite(ctx, parts)
	if err != nil {
		return nil, err
	}
	// Only the holder of the lock writes this file. A rest of an earlier holder is overwritten.
	unfinished := path + ".new"
	if err := os.WriteFile(unfinished, image, 0o600); err != nil {
		return nil, err
	}
	return image, os.Rename(unfinished, path)
}

func prepareSQLite(ctx context.Context, parts []store.Migrations) ([]byte, error) {
	dir, err := os.MkdirTemp("", "lgtm-sqlite-schema-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "schema.sqlite")
	db, err := store.OpenSQLite(ctx, path)
	if err != nil {
		return nil, err
	}
	err = db.Migrate(ctx, parts...)
	// Closing the last connection checkpoints the write-ahead log into the file.
	db.Close()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}
