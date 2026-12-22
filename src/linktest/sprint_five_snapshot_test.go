package linktest

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

func TestSprintFiveSnapshotControl(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	address, key := server.URL, bytes.Clone(server.SigningPublicKey)
	db := openObserver(t, server)
	machine, original, later := newPairedID(), newPairedID(), newPairedID()
	execute(t, db, "INSERT INTO link_machines (machine_id, event_mark) VALUES ($1, 17)", machine)
	execute(t, db, `
INSERT INTO receipts (principal_hash, request_key, fingerprint_version, request_hash, reply)
VALUES (decode(repeat('11', 32), 'hex'), 'snapshot-control', 1, decode(repeat('22', 32), 'hex'), decode('01', 'hex'))`)
	sequence := insertSnapshotControlCommand(t, db, machine, original)

	closeSprintFiveObserver(t, db)
	snapshot := captureSprintFiveSnapshot(t, server)
	server.Restart(t)

	db = openObserver(t, server)
	execute(t, db, "UPDATE receipts SET reply=decode('02', 'hex') WHERE request_key='snapshot-control'")
	execute(t, db, "UPDATE link_machines SET event_mark=21 WHERE machine_id=$1", machine)
	laterSequence := insertSnapshotControlCommand(t, db, machine, later)
	if laterSequence <= sequence || mark(t, db, machine) != 21 ||
		!scalar[bool](t, db, "SELECT reply=decode('02', 'hex') FROM receipts WHERE request_key='snapshot-control'") {
		t.Fatal("The later receipt, command and mark did not commit before the restore.")
	}

	closeSprintFiveObserver(t, db)
	restoreSprintFiveSnapshot(t, server, snapshot)
	db = openObserver(t, server)
	if server.URL != address || !bytes.Equal(server.SigningPublicKey, key) {
		t.Fatal("The restored server changed its address or signing identity.")
	}
	if mark(t, db, machine) != 17 {
		t.Error("The restore did not recover the earlier mark.")
	}
	if !scalar[bool](t, db, `
SELECT count(*)=1 AND bool_and(principal_hash=decode(repeat('11', 32), 'hex')
    AND fingerprint_version=1 AND request_hash=decode(repeat('22', 32), 'hex') AND reply=decode('01', 'hex'))
FROM receipts WHERE request_key='snapshot-control'`) {
		t.Error("The restore did not recover the original receipt.")
	}
	if !scalar[bool](t, db, `
SELECT count(*)=1 AND bool_and(id=$2 AND seq=$3 AND outcome='done')
FROM link_commands WHERE machine_id=$1`, machine, original, sequence) {
		t.Error("The restore lost the original command or kept the later command.")
	}
	if got := insertSnapshotControlCommand(t, db, machine, newPairedID()); got != laterSequence {
		t.Error("The next command did not receive the sequence number recovered from the image.")
	}
}

func TestSprintFiveSnapshotWithoutPostgresTools(t *testing.T) {
	// Serial. This case changes the process environment.
	requirePostgres(t)
	server := startPairedServer(t, servertest.Options{Password: fixturePassword})
	address := server.URL

	toolDir := t.TempDir()
	marker := filepath.Join(toolDir, "invoked")
	t.Setenv("LGTM_SNAPSHOT_TOOL_MARKER", marker)
	// The stand-ins report success so an invocation reaches the test assertion.
	const tool = "#!/bin/sh\n: > \"$LGTM_SNAPSHOT_TOOL_MARKER\"\n"
	for _, name := range []string{"pg_dump", "pg_restore"} {
		if err := os.WriteFile(filepath.Join(toolDir, name), []byte(tool), 0o700); err != nil {
			t.Fatal("Could not install a disposable snapshot tool probe.")
		}
	}
	t.Setenv("PATH", toolDir)

	const databaseEndpointQuery = `SELECT current_database() || '@' || coalesce(host(inet_server_addr()), current_setting('unix_socket_directories')) || ':' || current_setting('port')`
	db := openObserver(t, server)
	databaseEndpoint := scalar[string](t, db, databaseEndpointQuery)
	execute(t, db, "CREATE TABLE public.snapshot_fixture_saved (value integer NOT NULL)")
	execute(t, db, "INSERT INTO public.snapshot_fixture_saved VALUES (17)")
	closeSprintFiveObserver(t, db)
	snapshot := captureSprintFiveSnapshot(t, server)
	requireSprintFiveSnapshotToolUnused(t, marker, "capture")

	conn, err := net.DialTimeout("tcp", strings.TrimPrefix(address, "http://"), time.Second)
	if err == nil {
		_ = conn.Close()
		t.Fatal("The fixture still accepted connections after snapshot capture.")
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatal("Could not verify that the fixture listener stopped after snapshot capture.")
	}

	server.Restart(t)
	db = openObserver(t, server)
	execute(t, db, "ALTER TABLE public.snapshot_fixture_saved RENAME TO snapshot_fixture_later")
	closeSprintFiveObserver(t, db)
	restoreSprintFiveSnapshot(t, server, snapshot)
	requireSprintFiveSnapshotToolUnused(t, marker, "restore")

	db = openObserver(t, server)
	if server.URL != address || scalar[string](t, db, databaseEndpointQuery) != databaseEndpoint {
		t.Fatal("The restore changed the application address or the fixture database endpoint.")
	}
	if !scalar[bool](t, db, "SELECT to_regclass('public.snapshot_fixture_later') IS NULL") {
		t.Error("The restore kept a table that only existed after capture.")
	}
	if !scalar[bool](t, db, "SELECT to_regclass('public.snapshot_fixture_saved') IS NOT NULL") {
		t.Fatal("The restore did not recover the saved table.")
	}
	if !scalar[bool](t, db, "SELECT count(*)=1 AND bool_and(value=17) FROM public.snapshot_fixture_saved") {
		t.Error("The restore did not recover the saved table's row.")
	}
	server.Clients(t)
}

func requireSprintFiveSnapshotToolUnused(t *testing.T, marker, phase string) {
	t.Helper()
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("Snapshot %s invoked a PostgreSQL command-line tool.", phase)
	} else if !errors.Is(err, os.ErrNotExist) {
		t.Fatal("Could not inspect the disposable snapshot tool marker.")
	}
}

func insertSnapshotControlCommand(t *testing.T, db *pgx.Conn, machine, id string) int64 {
	t.Helper()
	return scalar[int64](t, db, `
INSERT INTO link_commands (id, machine_id, action, created_at, expires_at, sent_stream_id,
    dispatched, handoff_started, finished_at, outcome)
VALUES ($1, $2, 'scan_harnesses', clock_timestamp(), clock_timestamp()+interval '2 minutes',
    'snapshot-control-stream', true, true, clock_timestamp(), 'done') RETURNING seq`, id, machine)
}

func closeSprintFiveObserver(t *testing.T, db *pgx.Conn) {
	t.Helper()
	ctx, cancel := fixtureContext(t, 5*time.Second)
	defer cancel()
	if err := db.Close(ctx); err != nil {
		t.Fatal("Could not close the disposable database observer before changing the image.")
	}
}

// captureSprintFiveSnapshot leaves the application stopped. Close its test
// observers and join any gated writer before calling it. The snapshot is a
// database that PostgreSQL copies from the stopped fixture database through
// its template mechanism, so no command-line tool of the host takes part and
// the server's own version writes the copy. Cleanup removes the copy.
func captureSprintFiveSnapshot(t *testing.T, server *servertest.Server) string {
	t.Helper()
	server.Stop(t)
	database, maintenance := sprintFiveSnapshotMaintenance(t, server)
	snapshot := sprintFiveSnapshotName(database)
	t.Cleanup(func() { dropSprintFiveSnapshotDatabase(t, maintenance, snapshot) })

	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()
	conn := connectSprintFiveSnapshotMaintenance(t, ctx, maintenance)
	defer closeSprintFiveSnapshotMaintenance(conn)
	copySprintFiveSnapshotDatabase(t, ctx, conn, snapshot, database)
	return snapshot
}

// restoreSprintFiveSnapshot replaces the whole fixture database with a copy of
// the snapshot and starts the application again. The fixture database keeps
// its name, its owner and its server address. Its earlier contents leave in one
// transaction that swaps the names, so a failed restore leaves the fixture
// database as it was. Open a new observer after it returns.
func restoreSprintFiveSnapshot(t *testing.T, server *servertest.Server, snapshot string) {
	t.Helper()
	server.Stop(t)
	database, maintenance := sprintFiveSnapshotMaintenance(t, server)
	if !strings.HasPrefix(snapshot, database+"_") || len(snapshot) != len(sprintFiveSnapshotName(database)) {
		t.Fatal("A snapshot must be a copy that this fixture database made.")
	}
	staged, retired := sprintFiveSnapshotName(database), sprintFiveSnapshotName(database)
	t.Cleanup(func() {
		dropSprintFiveSnapshotDatabase(t, maintenance, staged)
		dropSprintFiveSnapshotDatabase(t, maintenance, retired)
	})

	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()
	conn := connectSprintFiveSnapshotMaintenance(t, ctx, maintenance)
	defer closeSprintFiveSnapshotMaintenance(conn)
	// The snapshot stays untouched, so a later restore can use it again.
	copySprintFiveSnapshotDatabase(t, ctx, conn, staged, snapshot)
	retrySprintFiveSnapshotStatement(t, ctx, conn, "swap the restored database in", func() error {
		tx, err := conn.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{database}.Sanitize()+
			" RENAME TO "+pgx.Identifier{retired}.Sanitize()); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "ALTER DATABASE "+pgx.Identifier{staged}.Sanitize()+
			" RENAME TO "+pgx.Identifier{database}.Sanitize()); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
	dropSprintFiveSnapshotDatabaseWith(t, ctx, conn, retired)
	server.Restart(t)
}

// sprintFiveSnapshotMaintenance checks that the fixture owns a disposable database
// and returns its name with the maintenance connection of the same PostgreSQL
// server. The maintenance database is where the copies are made, because
// PostgreSQL copies and renames only a database that has no session.
func sprintFiveSnapshotMaintenance(t *testing.T, server *servertest.Server) (string, *pgx.ConnConfig) {
	t.Helper()
	env := server.Environment()
	database := env["LGTM_POSTGRES_DATABASE"]
	if !strings.HasPrefix(database, "lgtm_test_") || database == "lgtm_test_" {
		t.Fatal("Snapshots require an owned disposable fixture database.")
	}
	config, err := pgx.ParseConfig(os.Getenv("LGTM_TEST_POSTGRES"))
	if err != nil {
		t.Fatal("The PostgreSQL fixture setting is invalid.")
	}
	if config.Host != env["LGTM_POSTGRES_HOST"] || strconv.Itoa(int(config.Port)) != env["LGTM_POSTGRES_PORT"] ||
		config.User != env["LGTM_POSTGRES_USER"] || config.Database == database || len(config.Fallbacks) != 0 {
		t.Fatal("The snapshot maintenance connection does not reach the fixture's PostgreSQL server.")
	}
	return database, config
}

// sprintFiveSnapshotName names a disposable copy after the fixture database,
// so that only this fixture's copies pass the guard of the restore.
func sprintFiveSnapshotName(database string) string {
	return database + "_" + strings.ToLower(rand.Text()[:8])
}

func connectSprintFiveSnapshotMaintenance(t *testing.T, ctx context.Context, config *pgx.ConnConfig) *pgx.Conn {
	t.Helper()
	conn, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal("The PostgreSQL fixture maintenance database is unavailable.")
	}
	return conn
}

func closeSprintFiveSnapshotMaintenance(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}

// copySprintFiveSnapshotDatabase makes target a copy of source. The copy
// belongs to the fixture's login, which may copy a database that it owns.
func copySprintFiveSnapshotDatabase(t *testing.T, ctx context.Context, conn *pgx.Conn, target, source string) {
	t.Helper()
	retrySprintFiveSnapshotStatement(t, ctx, conn, "copy a snapshot database", func() error {
		_, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{target}.Sanitize()+
			" TEMPLATE "+pgx.Identifier{source}.Sanitize())
		return err
	})
}

// retrySprintFiveSnapshotStatement repeats a statement that PostgreSQL refused
// because a session was still attached to a database it copies or renames, for
// instance a background worker that leaves soon. Any other refusal fails the test. When the
// deadline passes, the failure names the sessions of the refusal, or says that PostgreSQL never
// refused and the statement itself was slow.
func retrySprintFiveSnapshotStatement(t *testing.T, ctx context.Context, conn *pgx.Conn, action string, statement func() error) {
	t.Helper()
	attached := "no session refused the statement"
	for {
		err := statement()
		if err == nil {
			return
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "55006" || ctx.Err() != nil {
			reason := "the connection failed"
			if errors.As(err, &pgErr) {
				reason = "SQLSTATE " + pgErr.Code
			} else if ctx.Err() != nil {
				reason = "the deadline passed, and " + attached
			}
			t.Fatalf("The snapshot fixture could not %s (%s).", action, reason)
		}
		attached = attachedSprintFiveSnapshotSessions(ctx, conn)
		select {
		case <-ctx.Done():
			t.Fatalf("The snapshot fixture could not %s (the deadline passed, and %s).", action, attached)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// attachedSprintFiveSnapshotSessions describes the sessions of the disposable databases that this
// fixture's server holds, for the message of a statement that such a session refused.
func attachedSprintFiveSnapshotSessions(ctx context.Context, conn *pgx.Conn) string {
	var sessions string
	if err := conn.QueryRow(ctx, `
SELECT coalesce(string_agg(format('%s: %s %s %s %s', datname, backend_type, application_name, state, wait_event), '; '), 'none')
FROM pg_stat_activity WHERE datname LIKE 'lgtm\_test\_%'`).Scan(&sessions); err != nil {
		return "the attached sessions could not be read"
	}
	return "the last refusal saw these sessions: " + sessions
}

// dropSprintFiveSnapshotDatabase removes a disposable copy during cleanup,
// when the test's own context has ended.
func dropSprintFiveSnapshotDatabase(t *testing.T, config *pgx.ConnConfig, database string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Error("The PostgreSQL fixture maintenance database was unavailable during snapshot cleanup.")
		return
	}
	defer closeSprintFiveSnapshotMaintenance(conn)
	dropSprintFiveSnapshotDatabaseWith(t, ctx, conn, database)
}

// dropSprintFiveSnapshotDatabaseWith removes a disposable copy if it exists.
// A forced drop fails with SQLSTATE 42501 while a session of another role is
// attached for a moment, so it is repeated until the deadline.
func dropSprintFiveSnapshotDatabaseWith(t *testing.T, ctx context.Context, conn *pgx.Conn, database string) {
	t.Helper()
	if !strings.HasPrefix(database, "lgtm_test_") || database == "lgtm_test_" {
		t.Error("The snapshot fixture refused to drop a database that is not disposable.")
		return
	}
	for {
		_, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{database}.Sanitize()+" WITH (FORCE)")
		if err == nil {
			return
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" || ctx.Err() != nil {
			reason := "the connection failed"
			if errors.As(err, &pgErr) {
				reason = "SQLSTATE " + pgErr.Code
			} else if ctx.Err() != nil {
				reason = "the deadline passed"
			}
			t.Errorf("The snapshot fixture could not drop a disposable database (%s).", reason)
			return
		}
		select {
		case <-ctx.Done():
			t.Error("The snapshot fixture could not drop a disposable database (the deadline passed).")
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}
