package store

import (
	"context"
	"os"
)

// DatabaseIdentity identifies a replaced database even before a runner
// reconnects. A normal close and reopen preserves the identity.
func (s *Store) DatabaseIdentity(ctx context.Context, tx *Tx) (string, error) {
	if s.sqlite != nil {
		info, err := os.Stat(s.sqlite.path)
		if err != nil {
			return "", err
		}
		return localFileID(info), nil
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT oid::text || ':' || 'schema_migrations'::regclass::oid::text FROM pg_database WHERE datname=current_database()`).Scan(&id)
	return id, err
}
