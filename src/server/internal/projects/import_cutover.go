package projects

import (
	"context"

	"connectrpc.com/connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var ErrImportsDraining = projectError(connect.CodeFailedPrecondition, "Finish the outstanding repository imports before switching releases.")

// Admission checks the release fence under the same lock as the import start.
func admitImport(ctx context.Context, tx *store.Tx) (int64, error) {
	var epoch int64
	var draining bool
	if err := tx.QueryRow(ctx, "SELECT epoch,draining FROM import_admission WHERE id=1 FOR UPDATE").Scan(&epoch, &draining); err != nil {
		return 0, err
	}
	if draining {
		return 0, ErrImportsDraining
	}
	return epoch, nil
}

const outstandingImports = `SELECT
 EXISTS (SELECT 1 FROM projects p WHERE p.kind='import' AND NOT p.archived AND NOT p.deleted AND p.import_status=1)
 OR EXISTS (SELECT 1 FROM agents a JOIN projects p ON p.id=a.project_id WHERE p.kind='import' AND NOT p.archived AND NOT p.deleted AND a.state IN ('starting','working'))
 OR EXISTS (SELECT 1 FROM project_merges m JOIN projects p ON p.id=m.project_id WHERE p.kind='import' AND NOT p.archived AND NOT p.deleted AND m.state IN ('waiting','merging'))
 OR EXISTS (SELECT 1 FROM ui_items u JOIN projects p ON p.id=u.inventory_project AND p.repository_id=u.repository_id
            WHERE p.kind='import' AND NOT p.archived AND NOT p.deleted AND u.pending_save IS NOT NULL)`

// CheckImportUpgrade runs under the server's exclusive installation lock.
// Refuse to migrate the old coordinator while it still owns unfinished work.
// A later restart on the new release must resume its own active assignments.
func CheckImportUpgrade(ctx context.Context, db *store.Store) error {
	var busy bool
	err := db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var ledger bool
		if err := tx.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&ledger); err != nil || !ledger {
			return err
		}
		var previous bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE part='projects' AND version>=41 AND version<52)").Scan(&previous); err != nil || !previous {
			return err
		}
		return tx.QueryRow(ctx, outstandingImports).Scan(&busy)
	})
	if err != nil {
		return err
	}
	if busy {
		return ErrImportsDraining
	}
	return nil
}
