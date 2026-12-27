// Package storetest holds the fixtures of the store's tests against real PostgreSQL.
package storetest

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var schemaName = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// NewDatabase copies the disposable maintenance connection into a new database.
// The caller registers application connection cleanup after NewDatabase returns.
func NewDatabase(t testing.TB, schema string) *pgxpool.Config {
	t.Helper()
	return newDatabase(t, schema, func(context.Context, *pgx.Conn, *pgxpool.Config) (string, error) { return "template0", nil })
}

// Template is a database that is prepared once. Each test gets a copy, so the tests that run side by side do
// not each repeat the preparation. The disposable server keeps the template until it ends. Without a Key, each
// test process makes its own.
type Template struct {
	// Key names the contents. All processes at one disposable server share the template of a key. The pool runs
	// each test in a process of its own, so templates of their own would fill the server's memory disk.
	Key func() (string, error)
	// Prepare makes the contents. It closes its connections before it returns.
	Prepare func(context.Context, *pgxpool.Config) error

	mu   sync.Mutex
	name string
}

// NewDatabase is the package's NewDatabase with the template's contents, in the public schema.
func (p *Template) NewDatabase(t testing.TB) *pgxpool.Config {
	t.Helper()
	return p.NewDatabaseIn(t, "public")
}

// NewDatabaseIn is NewDatabase with the template's contents in the named schema.
func (p *Template) NewDatabaseIn(t testing.TB, schema string) *pgxpool.Config {
	t.Helper()
	return newDatabase(t, schema, p.prepared)
}

// prepared returns the template's name, and makes it for the first test.
func (p *Template) prepared(ctx context.Context, conn *pgx.Conn, config *pgxpool.Config) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.name != "" {
		return p.name, nil
	}
	key := strings.ToLower(rand.Text())
	if p.Key != nil {
		var err error
		if key, err = p.Key(); err != nil {
			return "", err
		}
	}
	name := "lgtm_template_" + key
	quoted := pgx.Identifier{name}.Sanitize()
	if p.Key != nil {
		if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock($1, hashtext($2))", templateLock, name); err != nil {
			return "", err
		}
		// The end of the session frees the lock too, when the context is over.
		defer func() { _, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1, hashtext($2))", templateLock, name) }()
		// A finished template takes no connections. One that does was left by a process that ended too early.
		var unfinished bool
		err := conn.QueryRow(ctx, "SELECT datallowconn FROM pg_database WHERE datname = $1", name).Scan(&unfinished)
		if err == nil && !unfinished {
			p.name = name
			return name, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return "", err
		}
		if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+quoted+" WITH (FORCE)"); err != nil {
			return "", err
		}
	}
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+quoted+" TEMPLATE template0"); err != nil {
		return "", err
	}
	config = config.Copy()
	config.ConnConfig.Database = name
	if err := p.Prepare(ctx, config); err != nil {
		return "", err
	}
	// A copy needs a template without sessions.
	if _, err := conn.Exec(ctx, "ALTER DATABASE "+quoted+" ALLOW_CONNECTIONS false"); err != nil {
		return "", err
	}
	p.name = name
	return name, nil
}

func newDatabase(t testing.TB, schema string, template func(context.Context, *pgx.Conn, *pgxpool.Config) (string, error)) *pgxpool.Config {
	t.Helper()
	SkipWithoutDatabase(t)
	setting := os.Getenv("LGTM_TEST_POSTGRES")

	config, err := pgxpool.ParseConfig(setting)
	if err != nil {
		t.Fatal("The PostgreSQL fixture setting is invalid.")
	}
	maintenance := config.ConnConfig
	if maintenance.Database != "lgtm_store_test" {
		t.Fatal("The maintenance database must be lgtm_store_test.")
	}
	network, _ := pgconn.NetworkAddress(maintenance.Host, maintenance.Port)
	addr, _ := netip.ParseAddr(maintenance.Host)
	if len(maintenance.Fallbacks) != 0 || maintenance.TLSConfig != nil ||
		(network != "unix" && !addr.Unmap().IsLoopback()) {
		t.Fatal("The PostgreSQL fixture needs one plaintext loopback or Unix socket endpoint.")
	}
	if !schemaName.MatchString(schema) {
		t.Fatal("The PostgreSQL fixture schema is invalid.")
	}

	// pgx otherwise sizes each pool from the processor count. The store needs
	// eight connections and opens its page reader separately.
	config.MaxConns = poolSize
	ctx, cancel := fixtureContext(t)
	defer cancel()
	conn, err := reserveDatabase(ctx, maintenance)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the session lock until the application pools and the database
	// are gone. Cleanup never has to compete for a new connection.
	t.Cleanup(func() { closeConnection(conn) })

	source, err := template(ctx, conn, config)
	if err != nil {
		t.Fatalf("The PostgreSQL fixture template could not be prepared: %v", err)
	}
	database := "lgtm_test_" + strings.ToLower(rand.Text())
	quotedDatabase := pgx.Identifier{database}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+quotedDatabase+" TEMPLATE "+pgx.Identifier{source}.Sanitize()); err != nil {
		t.Fatalf("The PostgreSQL fixture database could not be created (%s).", fixtureFailure(ctx, err))
	}
	t.Cleanup(func() { dropDatabase(t, conn, quotedDatabase) })

	app := config.Copy()
	app.ConnConfig.Database = database
	if app.ConnConfig.RuntimeParams == nil {
		app.ConnConfig.RuntimeParams = make(map[string]string)
	}
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	app.ConnConfig.RuntimeParams["search_path"] = quotedSchema

	setup, err := pgx.ConnectConfig(ctx, app.ConnConfig.Copy())
	if err != nil {
		t.Fatal("The PostgreSQL fixture database is unavailable.")
	}
	defer closeConnection(setup)
	// Every template database contains the public schema, and a prepared one has its contents there. The schema of
	// the fixture takes them along under its own name, and leaves an empty public schema as a new database has it.
	createSchema := "CREATE SCHEMA IF NOT EXISTS public"
	if schema != "public" {
		createSchema = "ALTER SCHEMA public RENAME TO " + quotedSchema + "; CREATE SCHEMA public"
	}
	if _, err := setup.Exec(ctx, createSchema); err != nil {
		t.Fatal("The PostgreSQL fixture schema could not be created.")
	}
	return app
}

// SkipWithoutDatabase skips a test when no PostgreSQL fixture is set. A test whose subtests all
// need the database calls it first, so that its line says SKIP and not PASS.
func SkipWithoutDatabase(t testing.TB) {
	t.Helper()
	if os.Getenv("LGTM_TEST_POSTGRES") == "" {
		t.Skip("LGTM_TEST_POSTGRES is not set. Run through deploy/test/with-postgres.sh.")
	}
}

const (
	// templateLock is the first key of the locks that let one process prepare a shared template.
	templateLock = 1646
	poolSize     = 8
	// Budget the pool, the page reader, the maintenance session and two
	// observers. Bound live copies of template0 on the 8 GiB memory disk too.
	connectionsPerDatabase = poolSize + 4
	maxDatabases           = 64
)

// Only one test per process queues at the server. Otherwise the waiting
// tests alone can exhaust max_connections before any store gets to open.
var admitting = make(chan struct{}, 1)

func fixtureContext(t testing.TB) (context.Context, context.CancelFunc) {
	if timed, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if deadline, ok := timed.Deadline(); ok {
			return context.WithDeadline(t.Context(), deadline.Add(-time.Second))
		}
	}
	return context.WithTimeout(t.Context(), 10*time.Minute)
}

func reserveDatabase(ctx context.Context, maintenance *pgx.ConnConfig) (*pgx.Conn, error) {
	select {
	case admitting <- struct{}{}:
		defer func() { <-admitting }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	for delay := 10 * time.Millisecond; ; delay = min(2*delay, 250*time.Millisecond) {
		conn, err := pgx.ConnectConfig(ctx, maintenance.Copy())
		if err == nil {
			ok, err := tryReserve(ctx, conn)
			if ok {
				return conn, nil
			}
			// On a small server even the waiters could prevent the running
			// fixtures from opening their pools. Give the connection back.
			closeConnection(conn)
			if err != nil {
				return nil, err
			}
		} else {
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "53300" {
				return nil, fmt.Errorf("The PostgreSQL fixture maintenance database is unavailable (%s).", fixtureFailure(ctx, err))
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("Waiting for PostgreSQL fixture capacity: %w", ctx.Err())
		case <-time.After(delay):
		}
	}
}

// A free-connection count alone cannot reserve space for pools that have
// not opened yet. Each database owns one numbered lock in lgtm_store_test,
// shared by all packages. A process exit also releases its reservations.
func tryReserve(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var canCreate bool
	var limit, inUse int
	err := conn.QueryRow(ctx, `
SELECT rolcreatedb, current_setting('max_connections')::int
       - current_setting('superuser_reserved_connections')::int
       - COALESCE(current_setting('reserved_connections', true)::int, 0),
       (SELECT count(*) FROM pg_stat_activity WHERE backend_type = 'client backend')
FROM pg_roles WHERE rolname = current_user`).Scan(&canCreate, &limit, &inUse)
	if err != nil {
		return false, errors.New("The PostgreSQL fixture could not read the server's connection limit.")
	}
	if !canCreate {
		return false, errors.New("The PostgreSQL fixture login needs the CREATEDB privilege.")
	}
	slots, err := databaseSlots(limit, inUse)
	if err != nil || slots == 0 {
		return false, err
	}
	return tryDatabaseSlot(ctx, conn, slots)
}

func databaseSlots(limit, inUse int) (int, error) {
	if limit < connectionsPerDatabase {
		return 0, fmt.Errorf("The PostgreSQL fixture server allows %d connections, and a test database needs %d.", limit, connectionsPerDatabase)
	}
	if limit-inUse < connectionsPerDatabase-1 { // This session is already counted.
		return 0, nil
	}
	return min(limit/connectionsPerDatabase, maxDatabases), nil
}

func tryDatabaseSlot(ctx context.Context, conn *pgx.Conn, slots int) (bool, error) {
	var acquired bool
	err := conn.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM generate_series(1, $1::int) AS slot
               WHERE pg_try_advisory_lock(1645, slot))`, slots).Scan(&acquired)
	if err != nil {
		return false, errors.New("The PostgreSQL fixture could not reserve database capacity.")
	}
	return acquired, nil
}

func fixtureFailure(ctx context.Context, err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return "SQLSTATE " + pgErr.Code
	}
	if ctx.Err() != nil {
		return "the deadline passed"
	}
	return "the connection failed"
}

func dropDatabase(t testing.TB, conn *pgx.Conn, quotedDatabase string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// A forced drop signals every backend of the database and fails with SQLSTATE 42501 when one of them
	// belongs to another role, for instance an autovacuum worker that is attached for a moment. The worker
	// leaves soon, so the drop is repeated until the deadline instead of failing a test that is not at fault.
	var dropErr error
	for {
		_, dropErr = conn.Exec(ctx, "DROP DATABASE "+quotedDatabase+" WITH (FORCE)")
		var pgErr *pgconn.PgError
		if dropErr == nil || !errors.As(dropErr, &pgErr) || pgErr.Code != "42501" || ctx.Err() != nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if dropErr != nil {
		t.Errorf("The PostgreSQL fixture database could not be dropped (%s).", fixtureFailure(ctx, dropErr))
	}
}

func closeConnection(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = conn.Close(ctx)
}
