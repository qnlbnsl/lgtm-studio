package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Issue 1666, point 2: a failed unlock leaves a line in the log, and Close returns it.
func TestReleaseReportsFailedUnlock(t *testing.T) {
	t.Parallel()
	cfg := storetest.NewDatabase(t, "public")
	s, err := store.Open(t.Context(), cfg, store.ConnectionPolicy{})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	observer, err := pgx.ConnectConfig(t.Context(), cfg.ConnConfig.Copy())
	if err != nil {
		t.Fatal("Could not connect the observer.")
	}
	t.Cleanup(func() { _ = observer.Close(context.Background()) })
	lock, err := s.AcquireServerInstance(t.Context(), 3*time.Second)
	if err != nil {
		t.Fatalf("Acquiring the instance lock failed: %v", err)
	}
	// The backend ends between the last probe and the unlock.
	terminateInstance(t, observer)
	storetest.Poll(t, "the instance backend to end", func() bool {
		return storetest.Scalar[int](t, observer, `
SELECT count(*)::int FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1`, instanceApplication) == 0
	})

	output := &fixtureLog{}
	life, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	st := &startup{ctx: t.Context(), life: life, cancel: cancel, store: s, lock: lock,
		log: slog.New(slog.NewJSONHandler(output, nil))}
	err = st.release()
	const sentence = "The server could not release its PostgreSQL instance lock."
	if err == nil || err.Error() != sentence {
		t.Errorf("The release returned %v, want %q.", err, sentence)
	}
	if !strings.Contains(output.String(), sentence) || !strings.Contains(output.String(), storeReportMessage) {
		t.Errorf("The log does not name the failed unlock: %s", output.String())
	}
}

// Issue 1666, point 6: Wait returns the fixed sentence after the server lost its lock, so the
// command exits with a failure.
func TestWaitReportsLostLock(t *testing.T) {
	t.Parallel()
	cfg, observer := appConfig(t)
	server := started(t, launchApp(t, cfg, testBudgets(), &fixtureLog{}))
	terminateInstance(t, observer)
	done := make(chan error, 1)
	go func() { done <- server.Wait() }()
	select {
	case err := <-done:
		if err == nil || err.Error() != lineInstanceLost {
			t.Errorf("Wait returned %v after the lock was lost, want %q.", err, lineInstanceLost)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("The server did not stop after it lost its lock.")
	}
}

// Issue 1666, point 3, and issue 1645, point 2: each setting fault has its own sentence.
func TestStartNamesTheFaultySetting(t *testing.T) {
	t.Parallel()
	t.Run("private_stack", func(t *testing.T) {
		t.Parallel()
		_, err := start(t.Context(), config.Config{PrivateStackInvalid: true, Password: fixturePassword}, nil, testBudgets())
		var refused *StartupError
		if !errors.As(err, &refused) || !hasLine(refused.Lines(), linePrivateStack) || hasLine(refused.Lines(), lineDatabaseConfig) {
			t.Errorf("Startup with an invalid private-stack value said %v, want its own sentence only.", err)
		}
	})
	t.Run("pool_size", func(t *testing.T) {
		t.Parallel()
		cfg, _ := appConfig(t)
		cfg.Postgres.MaxConns = 4
		_, err := start(t.Context(), cfg, nil, testBudgets())
		var refused *StartupError
		if !errors.As(err, &refused) || !hasLine(refused.Lines(), store.ErrPoolSize.Error()) {
			t.Errorf("Startup with a pool of four said %v, want the pool size sentence.", err)
		}
	})
	t.Run("migration", func(t *testing.T) {
		t.Parallel()
		cfg, observer := databaseConfig(t, storetest.NewDatabase(t, "public"))
		// A table of the same name makes the Store's first file fail.
		if _, err := observer.Exec(t.Context(), "CREATE TABLE feed (id integer)"); err != nil {
			t.Fatal(err)
		}
		_, err := start(t.Context(), cfg, nil, testBudgets())
		var refused *StartupError
		if !errors.As(err, &refused) || !hasLine(refused.Lines(), lineMigrate) ||
			!hasLine(refused.Lines(), "The migration 0001_store.sql of the part store failed.") {
			t.Errorf("Startup with a failing migration said %v, want the migration sentence and the file.", err)
		}
	})
}

func hasLine(lines []string, want string) bool {
	for _, line := range lines {
		if line == want {
			return true
		}
	}
	return false
}
