// Package migrated provisions a database, opens the store and applies migrations.
package migrated

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// NewStore opens a new fixture database after applying its migrations.
func NewStore(t testing.TB, schema string, parts ...store.Migrations) *store.Store {
	t.Helper()
	config := storetest.NewDatabase(t, schema)
	ctx := t.Context()
	s, err := store.Open(ctx, config, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the PostgreSQL fixture store failed. %v", err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx, parts...); err != nil {
		t.Fatalf("Applying the PostgreSQL fixture migrations failed. %v", err)
	}
	return s
}

// Key names the schema that Migrate makes, by the parts, names and contents of the store's own migrations
// and the given ones.
func Key(parts ...store.Migrations) (string, error) {
	own, err := store.OwnMigrations()
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, part := range append([]store.Migrations{own}, parts...) {
		fmt.Fprintf(hash, "part %q\n", part.Part)
		err := fs.WalkDir(part.Files, ".", func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(part.Files, path)
			if err != nil {
				return err
			}
			fmt.Fprintf(hash, "file %q %d\n", path, len(data))
			_, err = hash.Write(data)
			return err
		})
		if err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(hash.Sum(nil))[:32], nil
}

// Template prepares a schema once. Each caller of NewDatabase gets its own
// PostgreSQL database, without any of the previous caller's data or sessions.
func Template(parts ...store.Migrations) *storetest.Template {
	return &storetest.Template{Key: func() (string, error) { return Key(parts...) }, Prepare: func(ctx context.Context, config *pgxpool.Config) error {
		db, err := store.Open(ctx, config, store.ConnectionPolicy{})
		if err != nil {
			return err
		}
		defer db.Close()
		return db.Migrate(ctx, parts...)
	}}
}
