package store

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"strconv"
)

// The first file in each part is a complete SQLite schema through the
// corresponding PostgreSQL migration. Earlier versions predate the local
// store. A later file with the same name as a migration overrides its SQL
// when the change needs different statements on SQLite.
//
//go:embed sqlite_schema/*/*.sql
var sqliteSchema embed.FS

const sqliteMachineRemoval = `
CREATE TRIGGER IF NOT EXISTS projects_keep_removed_machine_name AFTER DELETE ON machines
WHEN OLD.name <> ''
BEGIN
    UPDATE projects SET removed_machine_name = OLD.name
        WHERE machine_id = OLD.id AND NOT deleted;
END;`

func (s *sqliteStore) migrate(ctx context.Context, manifest map[string][]migrationFile) error {
	return s.write(ctx, func(ctx context.Context, tx transaction) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    part TEXT PRIMARY KEY,
    version INT NOT NULL CHECK (version > 0)
) STRICT`); err != nil {
			return err
		}
		if err := applyMigrations(ctx, tx, manifest); err != nil {
			return err
		}
		if len(manifest["testruns"]) >= 9 {
			if err := tx.(*sqliteTx).checkPropertySnapshots(ctx); err != nil {
				return err
			}
		}
		// Each part can also be installed independently.
		if manifest["projects"] != nil && manifest["machines"] != nil {
			_, err := tx.(*sqliteTx).tx.ExecContext(ctx, sqliteMachineRemoval)
			return err
		}
		return nil
	})
}

// The first board writer already required all four edit fields. There is
// no earlier snapshot format to upgrade. Reconstructing an accepted edit
// from current run details would change the evidence we are meant to retain.
func (tx *sqliteTx) checkPropertySnapshots(ctx context.Context) error {
	var fields int
	if err := tx.tx.QueryRowContext(ctx, `
SELECT count(*) FROM pragma_table_info('test_statement_properties')
WHERE "notnull" AND (
    (name IN ('byte_offset','line_number') AND type IN ('INT','INTEGER'))
    OR (name IN ('original','replacement') AND type='TEXT')
)`).Scan(&fields); err != nil {
		return &migrationFailure{part: "testruns", file: "0009_properties.sql", err: err}
	}
	if fields != 4 {
		return &MigrationError{
			Part: "testruns", File: "0009_properties.sql",
			cause: databaseError("", "", OutcomeRolledBack),
			recovery: "The SQLite test evidence table lacks required edit fields. " +
				"Keep the server stopped and copy the entire data folder to a safe location. " +
				"Restore a known-good backup for this installation. If none exists, preserve the original for recovery.",
		}
	}
	return nil
}

func prepareSQLiteMigrations(part string, files []migrationFile, version int) (int, error) {
	root := "sqlite_schema/" + part
	overrides, err := sqliteSchema.ReadDir(root)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, errManifest
	}
	first := version
	native := make(map[int]bool, len(overrides))
	for i, entry := range overrides {
		name := entry.Name()
		if !migrationFileName.MatchString(name) {
			return 0, errManifest
		}
		n, err := strconv.Atoi(name[:4])
		// The part supplies the authoritative list of migrations. A native
		// upgrade may arrive before that version of the part is installed.
		if i > 0 && n > len(files) {
			continue
		}
		if err != nil || n < 1 || n > len(files) || files[n-1].name != name || native[n-1] {
			return 0, errManifest
		}
		native[n-1] = true
		if i == 0 {
			if version == 0 {
				first = n - 1
			} else if version < n {
				// Never install a fresh schema over an existing database.
				return 0, errLedger
			}
		}
		if n <= version {
			continue
		}
		sql, err := sqliteSchema.ReadFile(root + "/" + name)
		if err != nil {
			return 0, errManifest
		}
		files[n-1].sql = string(sql)
	}
	for i := first; i < len(files); i++ {
		if !native[i] {
			files[i].sql = sqliteMigrationSQL(files[i].sql)
		}
	}
	return first, nil
}
