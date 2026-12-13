package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
