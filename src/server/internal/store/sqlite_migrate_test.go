package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

// Read the server's actual migration directories without importing the parts
// back into store. Some packages use a different name for migration ordering.
func sqliteParts(t *testing.T) []Migrations {
	t.Helper()
	names := map[string]string{
		"mockups": "projects_mockups", "modelpolicy": "selection_model_policy",
		"harnesssettings": "selection_settings", "agentfiles": "start_files",
	}
	dirs, err := filepath.Glob("../*/migrations")
	if err != nil {
		t.Fatal(err)
	}
	dirs = append(dirs, "../teams/roles/migrations")
	var parts []Migrations
	for _, dir := range dirs {
		name := filepath.Base(filepath.Dir(dir))
		if name == storePart {
			continue
		}
		if alias := names[name]; alias != "" {
			name = alias
		}
		parts = append(parts, Migrations{Part: name, Files: os.DirFS(dir)})
	}
	return parts
}

func sqliteSchemaExec(t *testing.T, db *Store, query string, args ...any) {
	t.Helper()
	if _, err := db.sqlite.writer.ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s failed: %v", query, err)
	}
}

func sqliteSchemaCheck(t *testing.T, db *Store, want, query string, args ...any) {
	t.Helper()
	var got string
	if err := db.sqlite.readers.QueryRowContext(t.Context(), query, args...).Scan(&got); err != nil {
		t.Fatalf("%s failed: %v", query, err)
	}
	if got != want {
		t.Fatalf("%s gave %q, want %q", query, got, want)
	}
}

func TestSQLiteMigrateServer(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	parts := sqliteParts(t)
	manifest, err := loadMigrations(parts)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "studio.db")
	db := openLocalDB(t, path)
	if err := db.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
	// Check the baseline against every CREATE TABLE in the real manifest.
	table := regexp.MustCompile(`(?im)^CREATE TABLE ([a-z_0-9]+)`)
	dropped := map[string]bool{}
	for _, files := range manifest {
		for _, f := range files {
			for _, match := range regexp.MustCompile(`(?im)^DROP TABLE ([a-z_0-9]+)`).FindAllStringSubmatch(f.sql, -1) {
				dropped[match[1]] = true
			}
		}
	}
	for part, files := range manifest {
		sqliteSchemaCheck(t, db, fmt.Sprint(len(files)), "SELECT version FROM schema_migrations WHERE part = ?", part)
		for _, f := range files {
			for _, match := range table.FindAllStringSubmatch(f.sql, -1) {
				if dropped[match[1]] {
					continue
				}
				sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?", match[1])
			}
		}
	}
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_foreign_key_check")
	sqliteSchemaCheck(t, db, "ok", "PRAGMA integrity_check")
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM pragma_table_info('architecture_jobs') WHERE name='preview'")
	sqliteSchemaExec(t, db, "UPDATE service_settings SET revision = 4")
	// A snapshot taken while WAL is active must stand on its own. The
	// original continues to receive changes after the backup finishes.
	backup := filepath.Join(t.TempDir(), "backup.db")
	sqliteSchemaExec(t, db, "VACUUM INTO ?", backup)
	sqliteSchemaExec(t, db, "UPDATE service_settings SET revision = 5")
	db.Close()
	db = openLocalDB(t, path)
	if err := db.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, db, "5", "SELECT revision FROM service_settings")
	restored := openLocalDB(t, backup)
	if err := restored.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, restored, "4", "SELECT revision FROM service_settings")
	sqliteSchemaCheck(t, restored, "ok", "PRAGMA integrity_check")
	sqliteSchemaCheck(t, restored, "0", "SELECT count(*) FROM pragma_foreign_key_check")
}

func TestSQLiteMigrateUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "upgrade.db"))
	old := Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}
	if err := db.Migrate(ctx, old); err != nil {
		t.Fatal(err)
	}
	// Append a change after the baseline and fail after its first statement.
	files := fstest.MapFS{}
	entries, err := fs.ReadDir(old.Files, ".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		body, err := fs.ReadFile(old.Files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = &fstest.MapFile{Data: body}
	}
	next := Migrations{Part: old.Part, Files: files}
	name := fmt.Sprintf("%04d_upgrade.sql", len(files)+1)
	const create = "CREATE TABLE test_upgrade (v integer NOT NULL);"
	files[name] = &fstest.MapFile{Data: []byte(create + " INSERT INTO missing_table VALUES (1);")}
	var failed *MigrationError
	if err := db.Migrate(ctx, next); !errors.As(err, &failed) || failed.Part != old.Part || failed.File != name {
		t.Fatalf("unexpected upgrade failure: %v", err)
	}
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM sqlite_schema WHERE name='test_upgrade'")
	sqliteSchemaCheck(t, db, fmt.Sprint(len(entries)), "SELECT version FROM schema_migrations WHERE part='signins'")
	files[name] = &fstest.MapFile{Data: []byte(create + " INSERT INTO test_upgrade VALUES (1);")}
	for range 2 {
		if err := db.Migrate(ctx, next); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Migrate(ctx, old); !errors.Is(err, errLedger) {
		t.Fatalf("downgrade returned %v", err)
	}
	if err := db.Migrate(ctx); !errors.Is(err, errLedger) {
		t.Fatalf("missing part returned %v", err)
	}
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM test_upgrade")
}

func TestSQLiteSchemaRules(t *testing.T) {
	t.Parallel()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "rules.db"))
	if err := db.Migrate(t.Context(), sqliteParts(t)...); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, `
INSERT INTO repositories (id, name, main_branch, remote_omitted)
VALUES ('1', 'First Repo', 'main', false), ('2', 'First Repo', 'main', false), ('3', 'ß', 'main', false);
DELETE FROM repositories WHERE id = '1';
INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('4', 'First Repo', 'main', false);`)
	sqliteSchemaCheck(t, db, "FA,SS,FB", "SELECT group_concat(letters, ',' ORDER BY id) FROM repositories")
	sqliteSchemaExec(t, db, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ('local', 'runner', 'describe_harness', X'', 'now', 'later');
INSERT INTO harness_installs (id, machine_id, harness) VALUES ('local', 'runner', 'opencode');`)
	const machine = "00000000-0000-7000-8000-000000000000"
	sqliteSchemaExec(t, db, `INSERT INTO machines (id, public_key, host_name, name, approval, state_revision, token_id)
VALUES (?, zeroblob(32), 'fixture', 'Test runner', 'approved', 1, 'token')`, machine)
	for i, kind := range []any{"repository", nil, nil} {
		sqliteSchemaExec(t, db, `INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, kind)
VALUES (?, '2', 'folder', ?, ?, 'fixture', 'test', ?)`, i, machine, i, kind)
	}
	sqliteSchemaCheck(t, db, "ZZZ,A01,A02", "SELECT group_concat(code, ',' ORDER BY id) FROM projects")
	if _, err := db.sqlite.writer.Exec("UPDATE projects SET code = 'B02' WHERE id='1'"); err == nil {
		t.Fatal("project code was changed")
	}
	sqliteSchemaExec(t, db, "DELETE FROM machines")
	sqliteSchemaCheck(t, db, "3", "SELECT count(*) FROM projects WHERE removed_machine_name='Test runner'")
	sqliteSchemaExec(t, db, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state,
    last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, requested_model_id)
VALUES ('a', 'p', 'm', 'fixture', 'test', 1, 'idle', 1, false, 1, 1, 1, 'model');
UPDATE agents SET state = 'stopped' WHERE id='a';`)
	sqliteSchemaCheck(t, db, "model", "SELECT model_id FROM agents WHERE requested_model_id IS NULL")
	sqliteSchemaExec(t, db, `
INSERT INTO usage_accounts (id, machine_id, harness, signed_in) VALUES ('a', 'm', 'test', true);
UPDATE usage_accounts SET denied = true;
DELETE FROM usage_accounts;
INSERT INTO usage_accounts (id, machine_id, harness, signed_in) VALUES ('a', 'm', 'test', true);`)
	sqliteSchemaCheck(t, db, "3", "SELECT observation_revision FROM usage_accounts")
}

func TestSQLiteSchemaSignInMove(t *testing.T) {
	t.Parallel()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "signins.db"))
	if err := db.Migrate(t.Context(), Migrations{Part: "signins", Files: os.DirFS("../signins/migrations")}); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, `INSERT INTO sign_ins (id, harness, name, position, added_at, secret_changed_at) VALUES
    ('00000000-0000-0000-0000-000000000001', 'test', 'a', 0, lgtm_now(), lgtm_now()),
    ('00000000-0000-0000-0000-000000000002', 'test', 'b', 1, lgtm_now(), lgtm_now())`)
	move := func(complete bool) error {
		return db.Write(t.Context(), func(ctx context.Context, tx *Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE sign_ins SET position=1 WHERE name='a'"); err != nil {
				return err
			}
			if complete {
				_, err := tx.Exec(ctx, "UPDATE sign_ins SET position=0 WHERE name='b'")
				return err
			}
			return nil
		})
	}
	if err := move(false); err == nil {
		t.Fatal("committed duplicate sign-in positions")
	}
	if err := move(true); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, db, "b,a", "SELECT group_concat(name, ',' ORDER BY position) FROM sign_ins")
}

// Pin the supplied version of a part independently of other changes. If
// the corresponding PostgreSQL upgrade has not landed yet, the placeholder
// must be replaced by the native file before the SQL reaches the driver.
func sqliteSchemaVersion(t *testing.T, part string, version int) Migrations {
	t.Helper()
	files := fstest.MapFS{}
	entries, err := os.ReadDir("../" + part + "/migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries[:min(version, len(entries))] {
		body, err := os.ReadFile("../" + part + "/migrations/" + entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		files[entry.Name()] = &fstest.MapFile{Data: body}
	}
	overrides, err := sqliteSchema.ReadDir("sqlite_schema/" + part)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range overrides {
		name := entry.Name()
		if len(files) < version && files[name] == nil {
			files[name] = &fstest.MapFile{Data: []byte("SELECT missing_native_upgrade()")}
		}
	}
	return Migrations{Part: part, Files: files}
}

func TestSQLiteMigrateChatAndPlanning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "studio.db"))
	if err := db.Migrate(ctx, sqliteSchemaVersion(t, "agents", 40), sqliteSchemaVersion(t, "board", 14)); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state,
    last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision)
VALUES ('lead', 'p', 'm', 'fixture', 'test', 1, 'idle', 1, false, 1, 1, 1);
INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256)
VALUES ('p', 'r', 'plan', zeroblob(32));
INSERT INTO end_result_statements (project_id, number, text, exclusion, revision)
VALUES ('p', 1, 'excluded', true, 1);
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256)
VALUES ('s', 'p', 'r', 1, 'fixture', 'test', 1, 'plan', 1, 1, '[]', '', zeroblob(32));
INSERT INTO review_series (id, project_id, sprint_id, kind, state) VALUES ('v', 'p', 's', 1, 1);
INSERT INTO review_rounds (series_id, number, mode, closed_at) VALUES ('v', 1, 2, lgtm_now());
INSERT INTO review_stuck (series_id, round, statement, text, reason, decision, decided_at)
VALUES ('v', 1, 'E1', 'excluded', 'reason', 3, lgtm_now());`)
	if err := db.Migrate(ctx, sqliteSchemaVersion(t, "agents", 41), sqliteSchemaVersion(t, "board", 16)); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, db, "1", "SELECT dropped_by_owner FROM end_result_statements")
	sqliteSchemaCheck(t, db, "2", "SELECT state FROM review_series")
	sqliteSchemaExec(t, db, `
INSERT INTO review_rounds (series_id, number, mode, plan_bytes) VALUES ('v', 2, 3, 300);
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state,
    last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, role, chat_id)
VALUES ('chat', '', 'm', 'fixture', 'test', 1, 'idle', 1, false, 1, 1, 1, 'global_chat', 'c');`)
	if _, err := db.sqlite.writer.Exec("UPDATE agents SET permission_level=2 WHERE id='chat'"); err == nil {
		t.Fatal("a global chat exceeded its permission ceiling")
	}
	sqliteSchemaCheck(t, db, "2", "SELECT count(*) FROM agents")
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_foreign_key_check")
}

func TestSQLiteTestRunUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "runs.db"))
	projects := Migrations{Part: "projects", Files: os.DirFS("../projects/migrations")}
	if err := db.Migrate(ctx, projects, sqliteSchemaVersion(t, "testruns", 5)); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, "INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('r','Sample','main',false)")
	const run = `INSERT INTO test_runs(id,repository_id,class,scope,tree_id,with_changes,source_bytes,source_sha256,
 definition,definition_sha256,definition_differs,state)
 VALUES (?,'r',?,1,'tree',false,0,zeroblob(32),'{}',zeroblob(32),false,'queued')`
	sqliteSchemaExec(t, db, run, "original", "check")
	sqliteSchemaExec(t, db, "INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms) VALUES ('original','unit','linux',1,'waiting',100)")
	if _, err := db.sqlite.writer.ExecContext(ctx, run, "child", "mutation"); err == nil {
		t.Fatal("new run class appeared before migration")
	}
	if err := db.Migrate(ctx, projects, sqliteSchemaVersion(t, "testruns", 8)); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM test_legs WHERE run_id='original'")
	sqliteSchemaExec(t, db, run, "child", "mutation")
	if _, err := db.sqlite.writer.ExecContext(ctx, "UPDATE test_runs SET bell=true WHERE id='child'"); err == nil {
		t.Fatal("mutation run acquired an owner notification")
	}
	sqliteSchemaExec(t, db, `INSERT INTO test_mutations(parent_id,run_id,source_path,source_sha256,byte_offset,line_number,original,replacement)
 VALUES ('original','child','example.go',zeroblob(32),0,1,'x','y')`)
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM test_property_ledger WHERE mutation_run_id='child'")
	sqliteSchemaExec(t, db, "INSERT INTO test_task_runs(task_id,run_id,test_ms,wall_ms) VALUES ('t','original',10,15)")
	if err := db.Migrate(ctx, projects, sqliteSchemaVersion(t, "testruns", 9)); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM test_task_runs WHERE task_id='t' AND admitted_at IS NOT NULL AND wall_ms=15")
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_foreign_key_check")
}

// The application could never insert into the incomplete development
// schema. Simulate external damage, including a row with a matching edit.
func TestSQLiteRejectsDamagedPropertySnapshots(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "properties.db"))
	parts := []Migrations{sqliteSchemaVersion(t, "projects", 24), sqliteSchemaVersion(t, "testruns", 9)}
	if err := db.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, `
ALTER TABLE test_statement_properties DROP COLUMN byte_offset;
ALTER TABLE test_statement_properties DROP COLUMN line_number;
ALTER TABLE test_statement_properties DROP COLUMN original;
ALTER TABLE test_statement_properties DROP COLUMN replacement;
INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('r','Sample','main',false);
INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind)
VALUES ('p','r','f','m','lead','Sample','Goal','repository');
INSERT INTO test_statement_properties(project_id,sprint_id,task_id,admitted_at,
 statement_number,statement_revision,statement_text,run_id,tree_id,source_path,source_sha256,
 test_hashes,definition_sha256,selection,mutation_run_id,caught_by)
VALUES ('p','s','t',lgtm_now(),1,1,'Result','run','tree','logic.go',hex(zeroblob(32)),
 '{}',zeroblob(32),'{}','edit','["TestHigher"]');`)
	sqliteSchemaExec(t, db, `
INSERT INTO test_runs(id,repository_id,class,scope,tree_id,with_changes,source_bytes,source_sha256,
 definition,definition_sha256,definition_differs,state)
VALUES ('run','r','check',1,'tree',false,0,zeroblob(32),'{}',zeroblob(32),false,'queued'),
       ('edit','r','mutation',1,'other',false,0,zeroblob(32),'{}',zeroblob(32),false,'queued');
INSERT INTO test_mutations(parent_id,run_id,source_path,source_sha256,byte_offset,line_number,original,replacement,state,caught_by)
VALUES ('run','edit','logic.go',zeroblob(32),23,2,'>','<=','caught','["TestHigher"]');`)
	// A failed start must roll back other pending migrations and leave
	// the same evidence and ledger for a subsequent recovery attempt.
	parts = append(parts, sqliteSchemaVersion(t, "actions", 3))
	for _, expired := range []bool{false, true} {
		if expired {
			sqliteSchemaExec(t, db, "DELETE FROM test_mutations WHERE run_id='edit'")
		}
		err := db.Migrate(ctx, parts...)
		var failure *MigrationError
		var cause *Error
		if !errors.As(err, &failure) || failure.Part != "testruns" || failure.File != "0009_properties.sql" ||
			!errors.As(err, &cause) || cause.Outcome() != OutcomeRolledBack {
			t.Fatalf("unexpected migration error: %v", err)
		}
		if !strings.Contains(err.Error(), "test evidence") || !strings.Contains(err.Error(), "backup") ||
			strings.Contains(err.Error(), "TestHigher") || strings.Contains(err.Error(), "logic.go") {
			t.Fatalf("unsafe or unactionable migration error: %v", err)
		}
		sqliteSchemaCheck(t, db, "0", `SELECT count(*) FROM pragma_table_info('test_statement_properties')
 WHERE name IN ('byte_offset','line_number','original','replacement')`)
		sqliteSchemaCheck(t, db, "1", `SELECT count(*) FROM test_statement_properties
 WHERE statement_text='Result' AND mutation_run_id='edit' AND caught_by='["TestHigher"]'`)
		sqliteSchemaCheck(t, db, "9", "SELECT version FROM schema_migrations WHERE part='testruns'")
		sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM schema_migrations WHERE part='actions'")
		sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM sqlite_schema WHERE name='action_runs'")
	}
}

func TestSQLiteRejectsNullablePropertyField(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "nullable.db"))
	parts := []Migrations{sqliteSchemaVersion(t, "projects", 24), sqliteSchemaVersion(t, "testruns", 9)}
	if err := db.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, "ALTER TABLE test_statement_properties ALTER COLUMN original DROP NOT NULL")
	var failed *MigrationError
	if err := db.Migrate(ctx, parts...); !errors.As(err, &failed) || failed.File != "0009_properties.sql" {
		t.Fatalf("nullable evidence field: %v", err)
	}
	// Verify enforcement by the bundled driver, then reopen a valid schema.
	sqliteSchemaExec(t, db, "ALTER TABLE test_statement_properties ALTER COLUMN original SET NOT NULL")
	sqliteSchemaCheck(t, db, "1", `SELECT "notnull" FROM pragma_table_info('test_statement_properties') WHERE name='original'`)
	if err := db.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
}

// A database made by version 36 has an unnamed kind check. The import kind widens it in the stored
// table text, keeps every row and its references, and archives all but the newest live import of a
// repository before the unique index exists.
func TestSQLiteImportKindUpgrade(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "kind.db")
	db := openLocalDB(t, path)
	if err := db.Migrate(ctx, sqliteSchemaVersion(t, "projects", 36)); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaCheck(t, db, "36", "SELECT version FROM schema_migrations WHERE part='projects'")
	sqliteSchemaExec(t, db, "INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('r','Sample','main',false)")
	const project = `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,branch,kind,merge_target,import_request_id)
 VALUES (?,'r','f','m',?,'P','G','b','work','main',?)`
	sqliteSchemaExec(t, db, project, "p1", "a1", nil)
	sqliteSchemaExec(t, db, project, "p2", "a2", "req-old")
	sqliteSchemaExec(t, db, project, "p3", "a3", "req-new")
	if _, err := db.sqlite.writer.ExecContext(ctx, "UPDATE projects SET kind='import' WHERE id='p1'"); err == nil {
		t.Fatal("the import kind existed before its migration")
	}
	projects := Migrations{Part: "projects", Files: os.DirFS("../projects/migrations")}
	manifest, err := loadMigrations([]Migrations{projects})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, projects); err != nil {
		t.Fatal(err)
	}
	// A new connection reads the stored table text, not what this one cached.
	db.Close()
	db = openLocalDB(t, path)
	sqliteSchemaCheck(t, db, fmt.Sprint(len(manifest["projects"])), "SELECT version FROM schema_migrations WHERE part='projects'")
	sqliteSchemaCheck(t, db, "8", "SELECT count(*) FROM pragma_table_info('folder_operations') WHERE name LIKE 'creation_%'")
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_table_info('projects') WHERE name='import_source_agent_id'")
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_table_info('repository_imports') WHERE name='proposal_id'")
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM pragma_table_info('import_discovery') WHERE name='single_product'")
	sqliteSchemaCheck(t, db, "3", "SELECT count(*) FROM pragma_table_info('projects') WHERE name IN ('import_extras','import_extras_inventory','import_scope_ready')")
	sqliteSchemaCheck(t, db, "work,import,import", "SELECT group_concat(kind) FROM (SELECT kind FROM projects ORDER BY id)")
	sqliteSchemaCheck(t, db, "p2", "SELECT id FROM projects WHERE archived")
	sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_foreign_key_check")
	sqliteSchemaCheck(t, db, "ok", "PRAGMA integrity_check")
	const another = `INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,branch,kind,merge_target)
 VALUES ('p4','r','f','m','a4','P','G','b','import','main')`
	if _, err := db.sqlite.writer.ExecContext(ctx, another); err == nil {
		t.Fatal("a second live import was stored")
	} else if failure := sqliteError(err); failure == nil || failure.Constraint != "projects_one_import" {
		t.Fatalf("The duplicate import lost its constraint name: %v (%v)", failure, err)
	}
	sqliteSchemaExec(t, db, "UPDATE projects SET archived=true WHERE id='p3'")
	sqliteSchemaExec(t, db, another)
	sqliteSchemaExec(t, db, "CREATE UNIQUE INDEX test_project_pair ON projects(repository_id, name) WHERE kind='work'")
	if _, err := db.sqlite.writer.ExecContext(ctx, project, "p5", "a5", nil); err == nil {
		t.Fatal("a duplicate project pair was stored")
	} else if failure := sqliteError(err); failure == nil || failure.Constraint == "projects_one_import" {
		t.Fatalf("An unrelated unique constraint was treated as an import conflict: %v", err)
	}
	if _, err := db.sqlite.writer.ExecContext(ctx, "UPDATE projects SET kind='bogus' WHERE id='p1'"); err == nil {
		t.Fatal("an unknown kind was stored")
	}
	if _, err := db.sqlite.writer.ExecContext(ctx, "UPDATE projects SET merge_target=NULL WHERE id='p4'"); err == nil {
		t.Fatal("an import project without a merge target was stored")
	}
}

// The event of a stalled project is admitted, and the notifications of before stay with their attempts.
func TestSQLiteMigrateStalledProjects(t *testing.T) {
	t.Parallel()
	db := openLocalDB(t, filepath.Join(t.TempDir(), "stalled.db"))
	if err := db.Migrate(t.Context(), sqliteSchemaVersion(t, "notify", 2)); err != nil {
		t.Fatal(err)
	}
	insert := func(id string, event int) error {
		_, err := db.sqlite.writer.Exec("INSERT INTO notifications (id, event, source_id, source_key, title, route, created_at) VALUES (?, ?, ?, 'k', 't', 'r', lgtm_now())", id, event, id)
		return err
	}
	if err := insert("old", 1); err != nil {
		t.Fatal(err)
	}
	sqliteSchemaExec(t, db, "INSERT INTO notification_deliveries (notification_id, carrier, state, at) VALUES ('old', 1, 1, lgtm_now())")
	if err := insert("early", 9); err == nil {
		t.Fatal("The event was admitted before its migration.")
	}
	if err := db.Migrate(t.Context(), sqliteSchemaVersion(t, "notify", 3)); err != nil {
		t.Fatal(err)
	}
	if err := insert("stalled", 9); err != nil {
		t.Fatal(err)
	}
	if err := insert("late", 10); err == nil {
		t.Fatal("An unknown event was admitted.")
	}
	sqliteSchemaCheck(t, db, "1", "SELECT count(*) FROM notification_deliveries WHERE notification_id = 'old'")
}
