package store

import (
	"context"
	"errors"
	"maps"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// These tests pin the findings of issue 1645: the connection defaults, the isolation of Read, the
// order of the migration parts, the copy in Open, the operator's sentences, the nested outcome and
// the contract of Close.

func TestOpenSetsSessionTimeouts(t *testing.T) {
	t.Parallel()
	s, _, _ := poolOpen(t, "defaults")
	var idle, statement, compile string
	err := s.Read(t.Context(), func(ctx context.Context, tx *ReadTx) error {
		return tx.QueryRow(ctx, `SELECT current_setting('idle_in_transaction_session_timeout'),
       current_setting('statement_timeout'), current_setting('jit')`).Scan(&idle, &statement, &compile)
	})
	if err != nil {
		t.Fatalf("Reading the session settings failed: %v", err)
	}
	if idle != "30s" || statement != "15s" {
		t.Errorf("A read connection has idle_in_transaction_session_timeout %q and statement_timeout %q, want 30s and 15s.", idle, statement)
	}
	if compile != "off" {
		t.Errorf("A read connection compiles its queries: jit is %q, want off.", compile)
	}
}

func TestReadKeepsOneSnapshot(t *testing.T) {
	t.Parallel()
	s, _, obs := poolOpen(t, "snapshot")
	if _, err := obs.Exec(t.Context(), "CREATE TABLE snapshot_rows (id integer)"); err != nil {
		t.Fatal(err)
	}
	var before, after int
	err := s.Read(t.Context(), func(ctx context.Context, tx *ReadTx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM snapshot_rows").Scan(&before); err != nil {
			return err
		}
		// The observer commits a row between the two queries of the read.
		if _, err := obs.Exec(t.Context(), "INSERT INTO snapshot_rows VALUES (1)"); err != nil {
			t.Errorf("The observer could not commit a row: %v", err)
		}
		return tx.QueryRow(ctx, "SELECT count(*) FROM snapshot_rows").Scan(&after)
	})
	if err != nil {
		t.Fatalf("The read failed: %v", err)
	}
	if before != 0 || after != before {
		t.Errorf("The read saw %d rows and then %d, want one snapshot of 0 rows.", before, after)
	}
}

func TestMigrateAppliesPartsInNameOrder(t *testing.T) {
	t.Parallel()
	stores, obs := migrateOpen(t, "order", 1)
	// beta needs the table of alpha, and zeta comes last. The parts are given in another order.
	parts := []Migrations{
		{Part: "zeta", Files: migrateFiles(map[string]string{
			"0001_last.sql": "INSERT INTO migration_order (part) VALUES ('zeta');",
		})},
		{Part: "beta", Files: migrateFiles(map[string]string{
			"0001_second.sql": "INSERT INTO migration_order (part) VALUES ('beta');",
		})},
		{Part: "alpha", Files: migrateFiles(map[string]string{
			"0001_first.sql": "CREATE TABLE migration_order (seq serial PRIMARY KEY, part text NOT NULL);" +
				"INSERT INTO migration_order (part) VALUES ('alpha');",
		})},
	}
	if err := stores[0].Migrate(t.Context(), parts...); err != nil {
		t.Fatalf("The migration failed: %v", err)
	}
	rows, err := obs.Query(t.Context(), "SELECT part FROM migration_order ORDER BY seq")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"alpha", "beta", "zeta"}) {
		t.Errorf("The parts ran in the order %v, want alpha, beta, zeta.", got)
	}
}

func TestOpenLeavesCallerConfigurationUnchanged(t *testing.T) {
	t.Parallel()
	cfg := storetest.NewDatabase(t, "copy")
	cfg.MaxConns = 8
	dial := cfg.ConnConfig.DialFunc
	lookup := cfg.ConnConfig.LookupFunc
	cfg.BeforeConnect = func(context.Context, *pgx.ConnConfig) error { return nil }
	before := cfg.BeforeConnect
	params := maps.Clone(cfg.ConnConfig.RuntimeParams)

	s, err := Open(t.Context(), cfg, ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(s.Close)
	pointer := func(fn any) uintptr { return reflect.ValueOf(fn).Pointer() }
	if pointer(cfg.ConnConfig.DialFunc) != pointer(dial) || pointer(cfg.ConnConfig.LookupFunc) != pointer(lookup) ||
		pointer(cfg.BeforeConnect) != pointer(before) {
		t.Error("Open replaced a function of the caller's configuration.")
	}
	if !maps.Equal(cfg.ConnConfig.RuntimeParams, params) {
		t.Errorf("Open changed the caller's runtime parameters to %v, want %v.", cfg.ConnConfig.RuntimeParams, params)
	}
}

func TestOpenNamesASmallPool(t *testing.T) {
	t.Parallel()
	cfg := storetest.NewDatabase(t, "small")
	cfg.MaxConns = 4
	_, err := Open(t.Context(), cfg, ConnectionPolicy{})
	if !errors.Is(err, ErrPoolSize) {
		t.Fatalf("Open of a pool of four returned %v, want the pool size sentence.", err)
	}
}

func TestMigrationErrorNamesPartAndFile(t *testing.T) {
	t.Parallel()
	stores, _ := migrateOpen(t, "named", 1)
	err := stores[0].Migrate(t.Context(), Migrations{Part: "broken", Files: migrateFiles(map[string]string{
		"0001_fine.sql": "CREATE TABLE broken_fine (id integer);",
		"0002_typo.sql": "CREATE TABEL broken_typo (id integer);",
	})})
	var migration *MigrationError
	if !errors.As(err, &migration) || migration.Part != "broken" || migration.File != "0002_typo.sql" {
		t.Fatalf("The failed migration returned %v, want the part broken and the file 0002_typo.sql.", err)
	}
	if want := "The migration 0002_typo.sql of the part broken failed."; err.Error() != want {
		t.Errorf("The failed migration says %q, want %q.", err.Error(), want)
	}
	var database *Error
	if !errors.As(err, &database) || database.SQLState != "42601" || database.Outcome() != OutcomeRolledBack {
		t.Errorf("The failed migration does not carry the syntax error's state and a rollback: %v", err)
	}
}

func TestNestedUnknownOutcomeStaysUnknown(t *testing.T) {
	t.Parallel()
	s, _, _ := poolOpen(t, "nested")
	// The callback returns the error of an earlier write whose commit was not confirmed.
	inner := databaseError("08006", "", OutcomeUnknown)
	err := s.Read(t.Context(), func(context.Context, *ReadTx) error { return inner })
	var outer *Error
	if !errors.As(err, &outer) || outer.Outcome() != OutcomeUnknown {
		t.Fatalf("A read that returned an unconfirmed write's error reported %v, want the unknown outcome.", err)
	}
}

func TestCloseReturnsAfterCancelledCallback(t *testing.T) {
	t.Parallel()
	cfg := storetest.NewDatabase(t, "closing")
	cfg.MaxConns = 8
	s, err := Open(t.Context(), cfg, ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	started := make(chan struct{})
	read := make(chan error, 1)
	go func() {
		read <- s.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
			close(started)
			_, err := tx.Exec(ctx, "SELECT pg_sleep(60)")
			return err
		})
	}()
	<-started
	closed := make(chan struct{})
	go func() {
		s.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close returned while a callback still held its connection.")
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	select {
	case <-closed:
	case <-time.After(15 * time.Second):
		t.Fatal("Close did not return after the running callback's context was cancelled.")
	}
	if err := <-read; !errors.Is(err, context.Canceled) {
		t.Errorf("The cancelled read returned %v, want the cancellation.", err)
	}
}
