package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

func openLocalDB(t *testing.T, path string) *Store {
	t.Helper()
	s, err := OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestSQLiteInstanceLock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "local #1.sqlite")
	first := openLocalDB(t, path)
	lock, err := first.AcquireServerInstance(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close(ctx)
	second := openLocalDB(t, path)
	if _, err := second.AcquireServerInstance(ctx, 30*time.Millisecond); !errors.Is(err, ErrServerInstanceBusy) {
		t.Fatalf("second server: %v", err)
	}
	if err := lock.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := lock.Check(ctx); err == nil {
		t.Fatal("closed lock passed probe")
	}
	next, err := second.AcquireServerInstance(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := next.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteTransactions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openLocalDB(t, filepath.Join(t.TempDir(), "local.sqlite"))
	now := time.Now().UTC()
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE data (k TEXT PRIMARY KEY, t TEXT, v BLOB NOT NULL, a TEXT) STRICT"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO data VALUES ($2, $1, $3, $4)", now, "saved", []byte{}, []string{"a", "b"}); err != nil {
			return err
		}
		err := tx.Savepoint(ctx, func(child *Tx) error {
			if _, err := child.Exec(ctx, "DELETE FROM data"); err != nil {
				return err
			}
			return ErrInvalidRequest
		})
		if !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("savepoint: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
		var got *time.Time
		var data []byte
		var list []string
		if err := tx.QueryRow(ctx, "SELECT t,v,a FROM data WHERE k=$1", "saved").Scan(&got, &data, &list); err != nil {
			return err
		}
		if got == nil || !got.Equal(now) || data == nil || len(list) != 2 {
			t.Fatalf("round trip: %v %#v %v", got, data, list)
		}
		if err := tx.QueryRow(ctx, "SELECT k FROM data WHERE false").Scan(new(string)); !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("missing row: %v", err)
		}
		if _, err := tx.Exec(ctx, "DELETE FROM data"); err == nil {
			t.Fatal("read transaction wrote")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteStatementFailureAbortsWrite(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openLocalDB(t, filepath.Join(t.TempDir(), "db.sqlite"))
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE machines(name TEXT NOT NULL); CREATE UNIQUE INDEX machines_approved_name ON machines(lower(name))")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO machines VALUES ($1)", "Private"); err != nil {
			return err
		}
		_, _ = tx.Exec(ctx, "INSERT INTO machines VALUES ($1)", "private")
		return nil
	})
	var failure *Error
	if !errors.As(err, &failure) || failure.SQLState != "23505" || failure.Constraint != "machines_approved_name" || failure.Outcome() != OutcomeRolledBack {
		t.Fatalf("unexpected error %#v", err)
	}
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO machines VALUES ($1)", "private"); err != nil {
			return err
		}
		err := tx.Savepoint(ctx, func(child *Tx) error {
			_, _ = child.Exec(ctx, "INSERT INTO machines VALUES ($1)", "private")
			return nil
		})
		if !errors.As(err, &failure) {
			t.Fatal("savepoint ignored a constraint error")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteRejectsInvalidPathsAndLostLock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	for _, path := range []string{"file::memory:?cache=shared", "relative.sqlite", t.TempDir()} {
		if s, err := OpenSQLite(ctx, path); err != errConnection {
			if s != nil {
				s.Close()
			}
			t.Fatalf("unexpected open error: %v", err)
		}
	}
	path := filepath.Join(t.TempDir(), "db.sqlite")
	s := openLocalDB(t, path)
	lock, err := s.AcquireServerInstance(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close(ctx)
	if err := os.Rename(path+".lock", path+".moved"); err != nil {
		if runtime.GOOS == "windows" {
			return
		}
		t.Fatal(err)
	}
	if err := lock.Check(ctx); err != errLocalLost {
		t.Fatal("replaced lock remained valid")
	}
}

func TestSQLiteTestEvidence(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s := openLocalDB(t, filepath.Join(t.TempDir(), "evidence.sqlite"))
	type selection struct{ Tests []string }
	const path = `src/check."one".go`
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE evidence (selection TEXT, frozen_tests TEXT, test_hashes TEXT) STRICT`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO evidence VALUES ($1,'{}',$2)`, selection{Tests: []string{path}}, map[string]string{path: "new"}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE evidence SET frozen_tests = frozen_tests || $2::jsonb WHERE $1 = 1`, 1, map[string]string{path: "old"})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
		var got selection
		var hashes map[string]string
		var changed string
		err := tx.QueryRow(ctx, `SELECT r.selection, r.test_hashes, f.key FROM evidence t
  CROSS JOIN LATERAL jsonb_each_text(t.frozen_tests) f JOIN evidence r ON true
  WHERE (r.test_hashes->>f.key) IS DISTINCT FROM f.value`).Scan(&got, &hashes, &changed)
		if err != nil {
			return err
		}
		if len(got.Tests) != 1 || got.Tests[0] != path || hashes[path] != "new" || changed != path {
			t.Fatalf("lost evidence: %+v, %v, %q", got, hashes, changed)
		}
		var due time.Time
		now := time.Now().UTC()
		if err := tx.QueryRow(ctx, "SELECT $1::timestamptz - make_interval(hours => $2)", now, 2).Scan(&due); err != nil {
			return err
		}
		if due.Sub(now) != -2*time.Hour {
			t.Fatal("unexpected full-run deadline", due)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Hold a snapshot on every ordinary reader before starting a follower.
// Nesting the callbacks keeps the pool saturated without a scheduling race.
func TestSQLiteFeedWithBusyReaders(t *testing.T) {
	t.Parallel()
	s := localFeed(t, filepath.Join(t.TempDir(), "busy.db"))
	ctx := t.Context()
	var hold func(context.Context, int) error
	hold = func(ctx context.Context, n int) error {
		if n > 0 {
			return s.Read(ctx, func(ctx context.Context, tx *ReadTx) error {
				if _, err := readHead(ctx, tx); err != nil {
					return err
				}
				return hold(ctx, n-1)
			})
		}
		follower, err := StartFollower(ctx, s, nil)
		if err != nil {
			t.Fatalf("starting follower with every ordinary reader busy: %v", err)
		}
		defer follower.Close()
		change := ChangeRef{Topic: "jobs", Key: "first", Change: Saved}
		if err := s.Write(ctx, func(_ context.Context, tx *Tx) error { return tx.Record(change) }); err != nil {
			return err
		}
		page, err := s.readFeedPageWithHook(ctx, 0, func(ctx context.Context, tx *ReadTx, _ int64) error {
			var mode int
			if err := tx.QueryRow(ctx, "PRAGMA query_only").Scan(&mode); err != nil {
				return err
			}
			if mode != 1 {
				t.Fatal("writable feed reader")
			}
			return nil
		})
		if err != nil || len(page.Rows) != 1 || page.Rows[0].ChangeRef != change {
			t.Fatalf("feed page under load: %+v, %v", page, err)
		}
		return nil
	}
	if err := hold(ctx, s.sqlite.readers.Stats().MaxOpenConnections); err != nil {
		t.Fatal(err)
	}
}

func TestSQLiteReadDeadline(t *testing.T) {
	t.Parallel()
	s := localFeed(t, filepath.Join(t.TempDir(), "deadline.db"))
	s.sqlite.readers.SetMaxOpenConns(1)
	err := s.Read(t.Context(), func(ctx context.Context, _ *ReadTx) error {
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
			t.Errorf("unbounded read deadline: %v", deadline)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	err = s.Read(ctx, func(read context.Context, tx *ReadTx) error {
		if _, err := readHead(read, tx); err != nil {
			return err
		}
		select {
		case <-read.Done():
		case <-time.After(testtime.Prompt(t, time.Second)):
			t.Fatal("read outlived its caller deadline")
		}
		// The expired transaction must release its snapshot even before
		// this idle callback returns. There is only one reader to acquire.
		wait, release := context.WithTimeout(t.Context(), testtime.Prompt(t, time.Second))
		defer release()
		conn, err := s.sqlite.readers.Conn(wait)
		if err != nil {
			t.Fatalf("expired snapshot still holds the reader: %v", err)
		}
		conn.Close()
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired read returned %v", err)
	}
}

func TestSQLiteInvalidArgumentRollsBack(t *testing.T) {
	t.Parallel()
	s := openLocalDB(t, filepath.Join(t.TempDir(), "arguments.db"))
	sqliteSchemaExec(t, s, "CREATE TABLE records(amount INT NOT NULL) STRICT")
	const secret = "fixture-private-amount"
	for _, arg := range []any{struct{ Value string }{secret}, map[string]any{secret: make(chan int)}} {
		err := s.Write(t.Context(), func(ctx context.Context, tx *Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO records VALUES (1)"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "INSERT INTO records VALUES ($1)", arg)
			return err
		})
		var failure *Error
		if !errors.As(err, &failure) || failure.Outcome() != OutcomeRolledBack {
			t.Fatalf("expected a rejected argument, got %v", err)
		}
		for _, text := range poolLeakText(err) {
			if strings.Contains(text, secret) {
				t.Fatal("database error included the private value")
			}
		}
		sqliteSchemaCheck(t, s, "0", "SELECT count(*) FROM records")
	}
}
