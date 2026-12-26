package migrated

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// SQLiteTemplate prepares an empty schema once. Each call writes a private
// database before the fixture creates any identities, sessions or services.
func SQLiteTemplate(parts ...store.Migrations) func(testing.TB, string) {
	var once sync.Once
	var image []byte
	var err error
	return func(t testing.TB, path string) {
		t.Helper()
		once.Do(func() {
			source := filepath.Join(t.TempDir(), "schema.sqlite")
			var db *store.Store
			db, err = store.OpenSQLite(t.Context(), source)
			if err != nil {
				return
			}
			err = db.Migrate(t.Context(), parts...)
			// Closing the last connection checkpoints the write-ahead log.
			db.Close()
			if err == nil {
				image, err = os.ReadFile(source)
			}
		})
		if err != nil {
			t.Fatalf("Preparing the SQLite schema failed: %v", err)
		}
		if err := os.WriteFile(path, image, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
