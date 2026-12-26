// Package migrated provisions a database, opens the store and applies migrations.
package migrated

import (
	"context"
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

// Template prepares a schema once. Each caller of NewDatabase gets its own
// PostgreSQL database, without any of the previous caller's data or sessions.
func Template(parts ...store.Migrations) *storetest.Template {
	return &storetest.Template{Prepare: func(ctx context.Context, config *pgxpool.Config) error {
		db, err := store.Open(ctx, config, store.ConnectionPolicy{})
		if err != nil {
			return err
		}
		defer db.Close()
		return db.Migrate(ctx, parts...)
	}}
}
