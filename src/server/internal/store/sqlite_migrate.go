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
		// Each part can also be installed independently.
		if manifest["projects"] != nil && manifest["machines"] != nil {
			_, err := tx.(*sqliteTx).tx.ExecContext(ctx, sqliteMachineRemoval)
			return err
		}
		return nil
	})
}

// The first integrated build could record version 9 without the four edit
// fields. Recover only from the exact mutation behind the accepted proof.
// If the detail has expired, SET NOT NULL fails and the migration rolls
// back, preserving the snapshot without inventing evidence.
func (tx *sqliteTx) repairPropertySnapshots(ctx context.Context) error {
	var present int
	if err := tx.tx.QueryRowContext(ctx, `
SELECT count(*) FROM pragma_table_info('test_statement_properties')
WHERE name IN ('byte_offset','line_number','original','replacement')`).Scan(&present); err != nil {
		return err
	}
	if present == 4 {
		return nil
	}
	_, err := tx.tx.ExecContext(ctx, `
ALTER TABLE test_statement_properties ADD COLUMN byte_offset INTEGER CHECK (byte_offset >= 0);
ALTER TABLE test_statement_properties ADD COLUMN line_number INTEGER CHECK (line_number > 0);
ALTER TABLE test_statement_properties ADD COLUMN original TEXT;
ALTER TABLE test_statement_properties ADD COLUMN replacement TEXT;
UPDATE test_statement_properties AS p
SET byte_offset=m.byte_offset, line_number=m.line_number, original=m.original, replacement=m.replacement
FROM test_mutations m
WHERE m.run_id=p.mutation_run_id AND m.parent_id=p.run_id
  AND m.source_path=p.source_path AND lower(hex(m.source_sha256))=p.source_sha256
  AND m.state='caught' AND m.caught_by=p.caught_by;
ALTER TABLE test_statement_properties ALTER COLUMN byte_offset SET NOT NULL;
ALTER TABLE test_statement_properties ALTER COLUMN line_number SET NOT NULL;
ALTER TABLE test_statement_properties ALTER COLUMN original SET NOT NULL;
ALTER TABLE test_statement_properties ALTER COLUMN replacement SET NOT NULL;`)
	return err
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
