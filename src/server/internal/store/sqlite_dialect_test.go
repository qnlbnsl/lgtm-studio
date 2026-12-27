package store

import (
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"
)

// Isolate query semantics from the full schema's cross-table constraints.
func dialectFixture(t *testing.T, setup string) *sql.Tx {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback() })
	if _, err = tx.Exec(setup); err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestSQLiteDialectAgentWrites(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `
 CREATE TABLE agents(id TEXT PRIMARY KEY,last_item_number INT,thread_revision INT,last_turn INT,active_turn INT);
 CREATE TABLE thread_items(agent_id TEXT,number INT,turn INT,began_at TEXT,revision INT,kind TEXT,request_id TEXT);
 INSERT INTO agents VALUES ('agent',7,12,4,4);`)
	insert := sqliteSQL(`
 WITH next AS (
    UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
    WHERE id = $1 RETURNING id, last_item_number, thread_revision
 )
 INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, request_id)
 SELECT id, last_item_number, $2, clock_timestamp(), thread_revision, 'request', $3 FROM next
 RETURNING number, revision`)
	var n, revision, old int
	if err := tx.QueryRow(insert, "agent", 4, "request").Scan(&n, &revision); err != nil || n != 8 || revision != 13 {
		t.Fatalf("append returned %d, %d, %v", n, revision, err)
	}
	if err := tx.QueryRow(insert, "absent", 4, "request").Scan(&n, &revision); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing agent: %v", err)
	}
	update := sqliteSQL(`WITH held AS (SELECT id, active_turn FROM agents WHERE id = $1 FOR UPDATE)
 UPDATE agents AS a SET last_turn=$2,active_turn=$2,thread_revision=thread_revision+1
 FROM held WHERE a.id=held.id AND a.id=$1
 RETURNING a.last_turn, a.thread_revision, held.active_turn`)
	if err := tx.QueryRow(update, "agent", 9).Scan(&n, &revision, &old); err != nil || n != 9 || revision != 14 || old != 4 {
		t.Fatalf("update returned %d, %d, %d, %v", n, revision, old, err)
	}
}

func TestSQLiteDialectAccountOwnership(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `CREATE TABLE github_accounts(login_key TEXT,login TEXT,connected_at TEXT,refused INT,user_id INT,via TEXT DEFAULT 'token',PRIMARY KEY(login_key,via)) STRICT`)
	upsert := sqliteSQL(`
 INSERT INTO github_accounts (login_key, login, connected_at, refused, user_id)
 VALUES ($1, $2, clock_timestamp(), false, NULLIF($3::bigint, 0))
 ON CONFLICT (login_key, via) DO UPDATE SET
    login = EXCLUDED.login, connected_at = EXCLUDED.connected_at, refused = false,
    user_id = coalesce(EXCLUDED.user_id, github_accounts.user_id)
 RETURNING login_key, login, connected_at, refused, xmax = 0`)
	for i, name := range []string{"synthetic", "Synthetic"} {
		var key, login, at string
		var refused, inserted bool
		if err := tx.QueryRow(upsert, "synthetic", name, 42).Scan(&key, &login, &at, &refused, &inserted); err != nil || inserted != (i == 0) || login != name || refused {
			t.Fatalf("attempt %d: login=%q inserted=%v refused=%v err=%v", i, login, inserted, refused, err)
		}
	}
}

func TestSQLiteDialectTime(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, "SELECT 1")
	origin := time.Date(2024, 2, 29, 23, 59, 59, 999999123, time.UTC)
	for _, c := range []struct {
		expr string
		arg  any
		want time.Duration
	}{
		{"$1::timestamptz + $2::bigint * interval '1 microsecond'", int64(2), 2 * time.Microsecond},
		{"$1::timestamptz - $2::interval", "2h5s", -2*time.Hour - 5*time.Second},
		{"$1::timestamptz + $2::interval", int64(200), 200 * time.Microsecond},
		{"COALESCE($1::timestamptz, statement_timestamp()) - interval '8 minutes'", nil, -8 * time.Minute},
		{"$1::timestamptz - interval '1 year'", nil, -366 * 24 * time.Hour},
		{"$1::timestamptz - make_interval(secs => $2::double precision)", 1.25, -1250 * time.Millisecond},
		{"$1::timestamptz + CASE WHEN $2 THEN interval '15 seconds' ELSE interval '5 seconds' END", true, 15 * time.Second},
	} {
		var got string
		args := []any{origin.Format(sqliteTimeLayout)}
		if c.arg != nil {
			args = append(args, c.arg)
		}
		sql := sqliteSQL("SELECT " + c.expr)
		if err := tx.QueryRow(sql, args...).Scan(&got); err != nil || got != origin.Add(c.want).Format(sqliteTimeLayout) {
			t.Errorf("%s gave %s, %v", sql, got, err)
		}
	}
}

func TestSQLiteDialectArraysAndLocks(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `CREATE TABLE tasks(id TEXT,depends_on TEXT,files TEXT);
 INSERT INTO tasks VALUES ('a','["b"]','["x","y"]'), ('b','["a","c"]','[]'), ('c','[]','[]');`)
	q := sqliteSQL(`WITH RECURSIVE reach(id) AS (
 SELECT unnest($2::text[]) UNION SELECT unnest(t.depends_on) FROM tasks t JOIN reach r ON t.id=r.id
 ) SELECT EXISTS (SELECT FROM reach WHERE id=$1)`)
	var found bool
	if err := tx.QueryRow(q, "c", `["a"]`).Scan(&found); err != nil || !found {
		t.Fatalf("dependencies: %v %v", found, err)
	}
	q = sqliteSQL(`SELECT ARRAY(SELECT d.id FROM tasks d WHERE d.id = ANY(t.depends_on) ORDER BY d.id DESC),
 '$2::text[] FOR UPDATE', $1=ANY(t.depends_on) FROM tasks t
 WHERE t.files && $2 AND t.files @> $3::text[] FOR NO KEY UPDATE OF t SKIP LOCKED`)
	var list, literal string
	if err := tx.QueryRow(q, "b", `["x"]`, `["x","y"]`).Scan(&list, &literal, &found); err != nil || list != `["b"]` || literal != "$2::text[] FOR UPDATE" || !found {
		t.Fatalf("%s: %q %q %v %v", q, list, literal, found, err)
	}
}

func TestSQLiteDialectUsage(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `CREATE TABLE usage_turns(tokens INT, cost_pico_usd TEXT);
 INSERT INTO usage_turns VALUES (9223372036854775807,'18446744073709551616000001'), (1,'499999');`)
	q := sqliteSQL(`SELECT coalesce(sum(tokens), 0)::text, round(sum(cost_pico_usd) / 1000000)::text,
 greatest(NULL,2,1),least(3,NULL,4) FROM usage_turns`)
	var tokens, cost string
	var greatest, least int
	if err := tx.QueryRow(q).Scan(&tokens, &cost, &greatest, &least); err != nil || tokens != "9223372036854775808" || cost != "18446744073709551617" || greatest != 2 || least != 3 {
		t.Fatalf("%s: %s %s %d %d %v", q, tokens, cost, greatest, least, err)
	}
}

func TestSQLiteDialectPreservesStatementsAfterLocks(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, "CREATE TABLE marks (id TEXT PRIMARY KEY, written_at TEXT)")
	dialect := sqliteTx{started: "2026-04-12 10:00:00.123456789"}
	q := dialect.sql(`SELECT pg_advisory_xact_lock(hashtextextended('terminals ' || $1, 0));
 LOCK TABLE web_sessions IN SHARE ROW EXCLUSIVE MODE;
 INSERT INTO marks VALUES ($1,CURRENT_TIMESTAMP);
 SELECT written_at FROM marks WHERE id=$1 FOR UPDATE`)
	var got string
	if err := tx.QueryRow(q, "synthetic").Scan(&got); err != nil || got != dialect.started {
		t.Fatalf("%s: %s, %v", q, got, err)
	}
}

func TestSQLiteDialectRetentionBatches(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `CREATE TABLE folder_operations(id TEXT PRIMARY KEY,state TEXT,retention_started_at TEXT);
 INSERT INTO folder_operations(id,state) VALUES('a','done'),('b','open'),('c','done');`)
	q := sqliteSQL(`
 WITH candidates AS (
    SELECT id FROM folder_operations
    WHERE id > $1 AND state <> 'open' AND retention_started_at IS NULL
    ORDER BY id LIMIT $2 FOR UPDATE
 ), stamped AS (
    UPDATE folder_operations o SET retention_started_at = clock_timestamp()
    FROM candidates c WHERE o.id = c.id
    RETURNING o.id
 )
 SELECT COALESCE(max(id), $1), count(*) FROM stamped`)
	after := ""
	for i, want := range []string{"a", "c", "c"} {
		var high string
		var count int
		if err := tx.QueryRow(q, after, 1).Scan(&high, &count); err != nil || high != want || count != min(1, 2-i) {
			t.Fatalf("batch %d gave %s %d, %v", i, high, count, err)
		}
		after = high
	}
	var stamped string
	if err := tx.QueryRow("SELECT group_concat(id,'' ORDER BY id) FROM folder_operations WHERE retention_started_at IS NOT NULL").Scan(&stamped); err != nil || stamped != "ac" {
		t.Fatalf("stamped %q, %v", stamped, err)
	}
}

func TestSQLiteDialectTestSelection(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `
 CREATE TABLE scoped(selection ANY,changed_paths TEXT) STRICT;
 CREATE TABLE merges(paths TEXT);
 INSERT INTO merges VALUES ('["b","a"]');
 INSERT INTO scoped VALUES (CAST('{"Suites":{"whole":null,"some.tests":["wanted"]},"Uncovered":["file"]}' AS BLOB),'["a","c"]');`)
	q := sqliteSQL(`
 SELECT coalesce(r.selection->'Uncovered', '[]'),
    ARRAY(SELECT unnest(paths) AS name FROM merges UNION SELECT unnest(changed_paths) FROM scoped s ORDER BY name LIMIT 513)
 FROM scoped r`)
	var uncovered, paths string
	if err := tx.QueryRow(q).Scan(&uncovered, &paths); err != nil || uncovered != `["file"]` || paths != `["a","b","c"]` {
		t.Fatalf("%s: %s %s, %v", q, uncovered, paths, err)
	}
	q = sqliteSQL(`
 SELECT EXISTS (SELECT FROM scoped s WHERE s.selection->'Suites'->f.suite_key = 'null'::jsonb
     OR s.selection->'Suites'->f.suite_key ? f.item)
 FROM (SELECT $1 AS suite_key, $2 AS item) f`)
	for _, c := range []struct {
		suite, item string
		want        bool
	}{
		{"whole", "anything", true}, {"some.tests", "wanted", true}, {"some.tests", "other", false}, {"absent", "wanted", false},
	} {
		var got bool
		if err := tx.QueryRow(q, c.suite, c.item).Scan(&got); err != nil || got != c.want {
			t.Errorf("%s, %s: %v, %v", c.suite, c.item, got, err)
		}
	}
}

func TestSQLiteDialectFullProgress(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, `
 CREATE TABLE test_runs(id TEXT PRIMARY KEY,repository_id TEXT,full_branch TEXT,created_at TEXT,project_id TEXT,selection_error TEXT,full_certified INT);
 INSERT INTO test_runs VALUES ('ok','repo','main','2026-04-01',NULL,'',0),('old','repo','main','2026-03-01',NULL,'',0),
 ('project','repo','main','2026-04-02','project','',0),('bad','repo','main','2026-04-03',NULL,'unknown selection',0);
 CREATE TABLE test_full_progress(repository_id TEXT,branch TEXT,through_at TEXT,PRIMARY KEY(repository_id,branch));`)
	q := sqliteSQL(`
 WITH certified AS (
    UPDATE test_runs SET full_certified = true WHERE id = $1 AND selection_error = ''
    RETURNING repository_id, full_branch, created_at, project_id
 )
 INSERT INTO test_full_progress (repository_id, branch, through_at)
 SELECT repository_id, full_branch, created_at FROM certified WHERE project_id IS NULL
 ON CONFLICT (repository_id, branch) DO UPDATE
 SET through_at = greatest(test_full_progress.through_at, EXCLUDED.through_at)`)
	for _, id := range []string{"ok", "old", "bad", "project"} {
		if _, err := tx.Exec(q, id); err != nil {
			t.Fatal(err)
		}
	}
	var through string
	var n int
	if err := tx.QueryRow("SELECT through_at, (SELECT sum(full_certified) FROM test_runs) FROM test_full_progress").Scan(&through, &n); err != nil || through != "2026-04-01" || n != 3 {
		t.Fatalf("%s %d, %v", through, n, err)
	}
}

func TestSQLiteDialectTransactionClock(t *testing.T) {
	t.Parallel()
	tx := dialectFixture(t, "SELECT 1")
	dialect := sqliteTx{started: "2026-04-12 10:00:00.123456789"}
	q := dialect.sql(`SELECT CURRENT_TIMESTAMP, now(), transaction_timestamp(),
  'lgtm_tx_time() CURRENT_TIMESTAMP now() $1', "now()" FROM (SELECT $1 AS "now()")`)
	var now, started, current, literal, bound string
	if err := tx.QueryRow(q, "clock_timestamp()").Scan(&current, &now, &started, &literal, &bound); err != nil {
		t.Fatal(err)
	}
	if now != dialect.started || current != dialect.started || started != dialect.started || literal != "lgtm_tx_time() CURRENT_TIMESTAMP now() $1" || bound != "clock_timestamp()" {
		t.Fatalf("incorrect transaction clock substitution in %s", q)
	}
}

// The translation of a query is kept, and the time in it belongs to one transaction.
func TestSQLiteDialectKeptTranslationTakesEachStart(t *testing.T) {
	t.Parallel()
	for _, started := range []string{"2026-04-12 10:00:00.000000001", "2026-04-13 10:00:00.000000002"} {
		dialect := sqliteTx{started: started}
		if q := dialect.sql("SELECT now() AS kept_translation"); !strings.Contains(q, "'"+started+"'") {
			t.Errorf("The query of the transaction from %s became %s", started, q)
		}
	}
}
