package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

// Compare the installed schemas after every part's real migrations. A new
// column can be missing from a native override even when every query parses.
func TestSQLiteSchemaParity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	pg, _, observer := poolOpen(t, "parity")
	local := openLocalDB(t, filepath.Join(t.TempDir(), "parity.db"))
	for _, db := range []*Store{pg, local} {
		if err := db.Migrate(ctx, sqliteParts(t)...); err != nil {
			t.Fatal(err)
		}
	}
	type column struct {
		kind                            string
		required, generated, hasDefault bool
	}
	columns := map[string]column{}
	rows, err := local.sqlite.readers.QueryContext(ctx, `
SELECT m.name||'.'||c.name, upper(c.type), c."notnull" OR (c.pk=1 AND upper(c.type)='INTEGER'), c.hidden = 3, c.dflt_value IS NOT NULL
FROM sqlite_schema m JOIN pragma_table_xinfo(m.name) c WHERE m.type='table'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var c column
		if err := rows.Scan(&name, &c.kind, &c.required, &c.generated, &c.hasDefault); err != nil {
			t.Fatal(err)
		}
		// SQLite INTEGER PRIMARY KEY aliases the automatically assigned rowid.
		if c.kind == "INTEGER" {
			c.kind = "INT"
		}
		columns[name] = c
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	expected, err := observer.Query(ctx, `
SELECT c.table_name||'.'||c.column_name,
       CASE c.data_type WHEN 'bytea' THEN 'BLOB' WHEN 'boolean' THEN 'INT'
         WHEN 'integer' THEN 'INT' WHEN 'bigint' THEN 'INT' WHEN 'smallint' THEN 'INT'
         WHEN 'jsonb' THEN 'JSON' ELSE 'TEXT' END,
       c.is_nullable='NO', c.is_generated='ALWAYS', c.column_default IS NOT NULL
FROM information_schema.columns c JOIN information_schema.tables t USING (table_schema,table_name)
WHERE c.table_schema=current_schema() AND t.table_type='BASE TABLE'`)
	if err != nil {
		t.Fatal(err)
	}
	defer expected.Close()
	count := 0
	for expected.Next() {
		var name string
		var want column
		if err := expected.Scan(&name, &want.kind, &want.required, &want.generated, &want.hasDefault); err != nil {
			t.Fatal(err)
		}
		got, ok := columns[name]
		if !ok {
			t.Errorf("missing SQLite column %s", name)
			continue
		}
		delete(columns, name)
		if want.kind == "JSON" && (got.kind == "ANY" || got.kind == "TEXT") {
			got.kind = "JSON"
		}
		// These values come from SQLite triggers or the rowid in place
		// of PostgreSQL's before-insert triggers and sequence.
		switch name {
		case "repositories.letters", "projects.code":
			want.hasDefault = true
		case "notification_deliveries.number":
			want.hasDefault = false
		}
		if got != want {
			t.Errorf("%s: SQLite %+v, PostgreSQL %+v", name, got, want)
		}
		count++
	}
	if err := expected.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("Compared %d columns", count)
	for name := range columns {
		table, _, _ := strings.Cut(name, ".")
		switch table {
		case "sqlite_sequence", "feed_guard", "review_modes", "test_run_classes",
			"usage_observation_revision", "sign_in_positions", "sign_in_position_limit":
			// SQLite uses these tables to implement constraints and sequences.
		default:
			t.Errorf("unexpected SQLite column %s", name)
		}
	}
}

// Run the same writes on both engines. The SQLite half also runs without
// the optional PostgreSQL fixture.
func TestSQLiteMigrationWrites(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		db := openLocalDB(t, filepath.Join(t.TempDir(), "writes.db"))
		checkMigrationWrites(t, db)
		sqliteSchemaCheck(t, db, "0", "SELECT count(*) FROM pragma_foreign_key_check")
		for _, q := range []string{"UPDATE agent_start_setups SET files_applied=2", "UPDATE native_session_backups SET transferred=-1"} {
			if _, err := db.sqlite.writer.ExecContext(t.Context(), q); err == nil {
				t.Errorf("accepted a non-boolean flag: %s", q)
			}
		}
	})
	t.Run("PostgreSQL", func(t *testing.T) {
		t.Parallel()
		db, _, _ := poolOpen(t, "writes")
		checkMigrationWrites(t, db)
	})
}

func checkMigrationWrites(t *testing.T, db *Store) {
	ctx := t.Context()
	parts := sqliteParts(t)
	// Seed a pending restore before the transferred flag is introduced.
	for i, p := range parts {
		if p.Part == "agents" {
			parts[i] = sqliteSchemaVersion(t, "agents", 43)
		}
	}
	if err := db.Migrate(ctx, parts...); err != nil {
		t.Fatal(err)
	}
	write := func(q string, args ...any) error {
		return db.Write(ctx, func(ctx context.Context, tx *Tx) error {
			_, err := tx.Exec(ctx, q, args...)
			return err
		})
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if err := write(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	hash := make([]byte, 32)
	exec(`INSERT INTO agents (id,project_id,machine_id,name,harness,permission_level,state,
    last_turn,holds_folder,last_item_number,thread_revision,state_thread_revision,start_turn,
    session_id,promotion_source_agent_id,promotion_source_last_item)
 VALUES ('lead','p','m','Lead','test',1,'idle',1,false,3,1,1,2,'restored','chat',1)`)
	exec(`INSERT INTO native_session_backups (id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext)
 VALUES ('backup','lead','original','test','signin','fixture',$1,$1)`, hash)
	exec(`INSERT INTO native_session_restores(agent_id,backup_id) VALUES ('lead','backup')`)
	if err := db.Migrate(ctx, sqliteParts(t)...); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO chats(id,scope,repository_id,agent_id,title,promotion_id,promotion_goal)
 VALUES ('c','repository','r','chat','Fixture','promotion','Goal')`)
	exec(`INSERT INTO agent_start_setups(agent_id,machine_id,start_id,harness,files,files_sha256,
 composition_sha256,secrets,composed_at,files_applied)
 VALUES ('lead','m','start','test',$1,$1,$1,$2,clock_timestamp(),true)`, hash, []string{"token"})
	exec(`INSERT INTO action_approvals(repository_id,path,workflow_sha256) VALUES ('r','build',$1)`, strings.Repeat("a", 64))
	exec(`INSERT INTO repositories(id,name,main_branch,remote_omitted) VALUES ('r','Sample','main',false)`)
	exec(`INSERT INTO projects(id,repository_id,folder_id,machine_id,lead_agent_id,name,goal,kind)
 VALUES ('p','r','f','m','lead','Sample','Goal','repository')`)
	exec(`INSERT INTO project_stages(project_id,repository_id,phase_id,workflow_sha256) VALUES ('p','r','plan',$1)`, hash)
	exec(`INSERT INTO end_result_statements(project_id,number,text,exclusion,revision,proposed,
 failure_prevented,owner_work,can_defer,pending)
 VALUES ('p',1,'Result',false,1,true,'Failure','Work',false,true)`)
	exec(`INSERT INTO test_runs(id,repository_id,class,scope,tree_id,with_changes,source_bytes,source_sha256,
 definition,definition_sha256,definition_differs,state,test_files,logic_hashes,full_branch)
 VALUES ('run','r','check',1,'tree',false,0,$1,'{}',$1,false,'queued','{"unit":{},"empty":{}}','{}','main')`, hash)
	exec(`INSERT INTO test_legs(run_id,suite_key,os,position,state,test_budget_ms)
 VALUES ('run','unit','linux',1,'passed',100), ('run','empty','linux',2,'waiting',100),
 ('run','unindexed','linux',3,'waiting',100)`)
	exec(`INSERT INTO test_results(run_id,suite_key,os,item,job_id,machine_id,outcome,duration_ms,budget_ms)
 VALUES ('run','unit','linux','TestHigher','job','m',1,10,100)`)
	exec(`INSERT INTO test_statement_properties(project_id,sprint_id,task_id,admitted_at,
 statement_number,statement_revision,statement_text,run_id,tree_id,source_path,source_sha256,
 test_hashes,definition_sha256,selection,mutation_run_id,byte_offset,line_number,original,replacement,caught_by)
 VALUES ('p','s','t',clock_timestamp(),1,1,'Result','run','tree','logic.go',$1,'{}',$2,'{}','edit',0,1,'>','<=',$3)`,
		strings.Repeat("a", 64), hash, []string{"TestHigher"})
	for _, q := range []string{
		"UPDATE test_statement_properties SET byte_offset=-1",
		"UPDATE test_statement_properties SET line_number=0",
		"UPDATE test_statement_properties SET original=NULL",
		"UPDATE test_statement_properties SET replacement=NULL",
		"UPDATE chats SET id=NULL",
		"UPDATE chats SET promotion_goal=NULL",
		"UPDATE agents SET start_turn=4",
		"UPDATE action_approvals SET workflow_sha256='bad'",
		"UPDATE end_result_statements SET exclusion=true",
	} {
		if err := write(q); err == nil {
			t.Errorf("invalid write committed: %s", q)
		}
	}
	// The board scans a nested object. A quoted object passes EXPLAIN and
	// fails only when an indexed test actually has results.
	var outcomes map[string]map[string]int32
	err := db.Write(ctx, func(ctx context.Context, tx *Tx) error {
		return tx.QueryRow(ctx, `
SELECT jsonb_object_agg(l.suite_key || '/' || l.os,
           CASE WHEN r.test_files ? l.suite_key THEN
              (SELECT jsonb_object_agg(i.item, i.outcome) FROM test_results i
               WHERE i.run_id = r.id AND i.suite_key = l.suite_key AND i.os = l.os)
           END)
FROM test_runs r JOIN test_legs l ON l.run_id=r.id`).Scan(&outcomes)
	})
	if err != nil || len(outcomes) != 3 || outcomes["unit/linux"]["TestHigher"] != 1 || outcomes["empty/linux"] != nil || outcomes["unindexed/linux"] != nil {
		t.Fatalf("test outcomes: %v, %v", outcomes, err)
	}
	exec("DELETE FROM test_runs WHERE id='run'")
	// A complete snapshot remains valid on restart after run details expire.
	if err := db.Migrate(ctx, sqliteParts(t)...); err != nil {
		t.Fatal(err)
	}
	var valid bool
	err = db.Write(ctx, func(ctx context.Context, tx *Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM test_statement_properties
 WHERE byte_offset=0 AND line_number=1 AND original='>' AND replacement='<=' AND cardinality(caught_by)=1)
 AND EXISTS (SELECT 1 FROM native_session_backups WHERE transferred)
 AND EXISTS (SELECT 1 FROM agent_start_setups WHERE files_applied)`).Scan(&valid)
	})
	if err != nil || !valid {
		t.Fatalf("lost evidence or restore state: %v, %v", valid, err)
	}
}
