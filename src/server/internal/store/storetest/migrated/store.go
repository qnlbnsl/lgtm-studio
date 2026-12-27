// Package migrated provisions a database, opens the store and applies migrations.
package migrated

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// NewStore opens a store on a private PostgreSQL database with the tables of the given parts in the named schema,
// and closes it at the end of the test.
func NewStore(t testing.TB, schema string, parts ...store.Migrations) *store.Store {
	t.Helper()
	s, err := store.Open(t.Context(), NewDatabase(t, schema, parts...), store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Opening the PostgreSQL fixture store failed. %v", err)
	}
	t.Cleanup(s.Close)
	return s
}

// NewDatabase is storetest.NewDatabase with the tables of the given parts in the named schema. All processes at
// one disposable server copy one database for equal parts, which takes a tenth of the time of the migrations.
// A test of the migrations themselves takes an empty database instead.
func NewDatabase(t testing.TB, schema string, parts ...store.Migrations) *pgxpool.Config {
	t.Helper()
	return Template(parts...).NewDatabaseIn(t, schema)
}

// Key names the schema that Migrate makes, by the parts, names and contents of the store's own migrations
// and the given ones. Migrate orders the parts itself, so the order of the given parts makes no difference.
func Key(parts ...store.Migrations) (string, error) {
	own, err := store.OwnMigrations()
	if err != nil {
		return "", err
	}
	parts = append([]store.Migrations{own}, parts...)
	slices.SortFunc(parts, func(a, b store.Migrations) int { return strings.Compare(a.Part, b.Part) })
	hash := sha256.New()
	for _, part := range parts {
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

// Template prepares the tables once. Each caller of NewDatabase gets its own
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
