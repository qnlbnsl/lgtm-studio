package storetest

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestDatabaseSlots(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ limit, inUse, want int }{
		{12, 1, 1}, // The maintenance connection already counts towards the budget.
		{24, 13, 2},
		{24, 14, 0}, // A temporary shortage must wait, not fail.
		{2045, 1, 64},
	} {
		got, err := databaseSlots(tc.limit, tc.inUse)
		if err != nil || got != tc.want {
			t.Errorf("With %d of %d connections in use, got %d slots and %v, want %d.", tc.inUse, tc.limit, got, err, tc.want)
		}
	}
	// Issue 1645. A server that can never fit one fixture still explains why.
	if _, err := databaseSlots(11, 1); err == nil || !strings.Contains(err.Error(), "needs 12") {
		t.Errorf("The refusal of an undersized server was %v.", err)
	}
}

func TestReservationHonorsCancellation(t *testing.T) {
	// Serial. This test occupies the package's admission queue.
	admitting <- struct{}{}
	defer func() { <-admitting }()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reserveDatabase(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("Waiting for a database returned %v.", err)
	}
}

func TestFixtureFailureHidesCredentials(t *testing.T) {
	t.Parallel()
	err := &pgconn.PgError{Code: "53300", Message: "private login"}
	if got := fixtureFailure(t.Context(), err); got != "SQLSTATE 53300" {
		t.Fatalf("Unexpected database diagnostic %q.", got)
	}
}

func TestDatabaseSlotFollowsMaintenanceSession(t *testing.T) {
	t.Parallel()
	// Use a private database so this exercise cannot take another package's slots.
	cfg := NewDatabase(t, "slot_test")
	if cfg.MaxConns != 8 {
		t.Fatalf("The fixture allows %d pool connections, want eight.", cfg.MaxConns)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	connect := func() *pgx.Conn {
		conn, err := pgx.ConnectConfig(ctx, cfg.ConnConfig.Copy())
		if err != nil {
			t.Fatal("Could not open a fixture session.")
		}
		t.Cleanup(func() { closeConnection(conn) })
		return conn
	}
	first, second := connect(), connect()
	if ok, err := tryDatabaseSlot(ctx, first, 1); !ok || err != nil {
		t.Fatalf("The first session could not reserve the slot: %v", err)
	}
	if ok, err := tryDatabaseSlot(ctx, second, 1); ok || err != nil {
		t.Fatalf("The second session saw an occupied slot as available or failed: %v", err)
	}
	closeConnection(first)
	for {
		ok, err := tryDatabaseSlot(ctx, second, 1)
		if err != nil {
			t.Fatalf("The slot was not released: %v", err)
		}
		if ok {
			return
		}
	}
}
