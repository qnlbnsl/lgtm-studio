package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func localFeed(t *testing.T, path string) *Store {
	t.Helper()
	s := openLocalDB(t, path)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSQLiteFeedCommitAndRestart(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "feed.sqlite")
	s := localFeed(t, path)
	// No poll ticks. A successful read requires a post-commit wake-up.
	ready := make(chan struct{}, 1)
	f, err := startFollower(ctx, s, nil, feedReaderOptions{ticks: make(chan time.Time), onPage: func(feedPage) {
		select {
		case ready <- struct{}{}:
		default:
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	select {
	case <-ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	sub, err := f.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	head, err := s.Snapshot(ctx, func(context.Context, *ReadTx) error { return nil })
	if err != nil || head != 0 {
		t.Fatalf("initial snapshot %d: %v", head, err)
	}
	if err := sub.Start(head); err != nil {
		t.Fatal(err)
	}
	changed := ChangeRef{Topic: "jobs", Key: "queued", Change: Saved}
	removed := ChangeRef{Topic: "jobs", Key: "old", Change: Removed}
	called := false
	req := receiptRequest()
	reply, err := s.WriteOnce(ctx, req, func(ctx context.Context, tx *Tx) ([]byte, error) {
		if err := tx.Savepoint(ctx, func(child *Tx) error {
			child.AfterCommit(func() { t.Error("rolled back callback ran") })
			if err := child.Record(removed); err != nil {
				return err
			}
			return ErrInvalidRequest
		}); !errors.Is(err, ErrInvalidRequest) {
			return nil, err
		}
		if err := tx.RecordRemovals([]ChangeRef{removed}); err != nil {
			return nil, err
		}
		if err := tx.Record(changed); err != nil {
			return nil, err
		}
		page, err := s.readFeedPage(ctx, 0)
		if err != nil || len(page.Rows) != 0 {
			t.Fatalf("uncommitted changes visible: %+v %v", page, err)
		}
		tx.AfterCommit(func() { called = true })
		return []byte("saved"), nil
	})
	if err != nil || !called {
		t.Fatalf("write %v, callback %v", err, called)
	}
	var cursor int64
	for _, want := range []ChangeRef{changed, removed} {
		row, err := sub.Next()
		if err != nil || row.Position <= cursor || row.ChangeRef != want || row.WrittenAt.IsZero() {
			t.Fatalf("row %+v: %v", row, err)
		}
		cursor = row.Position
		if err := sub.Ack(cursor); err != nil {
			t.Fatal(err)
		}
	}
	f.Close()
	s.Close()
	s = localFeed(t, path)
	receiptAssertReplay(t, s, req, reply, nil)
	page, err := s.readFeedPage(ctx, cursor)
	if err != nil || len(page.Rows) != 0 {
		t.Fatalf("replayed changes: %+v %v", page, err)
	}
	// Direct writes must not bypass the store's feed guards.
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM feed")
		return err
	}); err == nil {
		t.Fatal("unguarded feed delete succeeded")
	}
	if result, err := s.Prune(ctx); err != nil || result != (PruneResult{}) {
		t.Fatalf("stamp: %+v %v", result, err)
	}
	result, err := s.pruneBefore(ctx, time.Now().Add(time.Hour))
	if err != nil || result != (PruneResult{FeedRows: 2, ReceiptRows: 1}) {
		t.Fatalf("prune: %+v %v", result, err)
	}
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error { return tx.Record(changed) }); err != nil {
		t.Fatal(err)
	}
	page, err = s.readFeedPage(ctx, 0)
	if err != nil || page.PrunedThrough != cursor || len(page.Rows) != 1 || page.Rows[0].Position <= cursor {
		t.Fatalf("watermark: %+v %v", page, err)
	}
}

func TestSQLiteConcurrentWritersAndCancellation(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "jobs.sqlite")
	s := localFeed(t, path)
	other := localFeed(t, path)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := s.Write(ctx, func(ctx context.Context, tx *Tx) error {
		_, err := tx.Exec(ctx, "CREATE TABLE jobs (id INT PRIMARY KEY, owner TEXT); INSERT INTO jobs VALUES(1,NULL)")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var won, called atomic.Int32
	var wg sync.WaitGroup
	for i := range 16 {
		handle := []*Store{s, other}[i%2]
		wg.Go(func() {
			_, err := handle.WriteOnce(ctx, receiptRequest(), func(ctx context.Context, tx *Tx) ([]byte, error) {
				called.Add(1)
				return []byte{}, nil
			})
			if err != nil {
				t.Error(err)
				return
			}
			err = handle.Write(ctx, func(ctx context.Context, tx *Tx) error {
				var owner *string
				if err := tx.QueryRow(ctx, "SELECT owner FROM jobs WHERE id=1 FOR UPDATE").Scan(&owner); err != nil {
					return err
				}
				if owner != nil {
					return nil
				}
				name := fmt.Sprint(i)
				if _, err := tx.Exec(ctx, "UPDATE jobs SET owner=$1 WHERE id=1", name); err != nil {
					return err
				}
				tx.AfterCommit(func() { won.Add(1) })
				return tx.Record(ChangeRef{Topic: "jobs", Key: name, Change: Saved})
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 || called.Load() != 1 {
		t.Fatalf("%d owners, %d receipt callbacks", won.Load(), called.Load())
	}
	cancelCtx, stop := context.WithCancel(ctx)
	err := s.Write(cancelCtx, func(ctx context.Context, tx *Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM jobs"); err != nil {
			return err
		}
		stop()
		return tx.Record(ChangeRef{Topic: "jobs", Key: "1", Change: Removed})
	})
	stop()
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	var owner string
	head, err := s.Snapshot(ctx, func(ctx context.Context, tx *ReadTx) error {
		return tx.QueryRow(ctx, "SELECT owner FROM jobs").Scan(&owner)
	})
	if err != nil || head != 1 || owner == "" {
		t.Fatalf("head %d owner %q: %v", head, owner, err)
	}
}

func TestSQLiteFeedCatchesMissedWakeup(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "feed.sqlite")
	s := localFeed(t, path)
	other := localFeed(t, path)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ticks := make(chan time.Time, 1)
	pages := make(chan feedPage, 3)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runFeedReader(ctx, s, 0, feedReaderOptions{ticks: ticks}, func(p feedPage) { pages <- p })
	}()
	next := func() feedPage {
		select {
		case p := <-pages:
			return p
		case <-ctx.Done():
			t.Fatal(ctx.Err())
			return feedPage{}
		}
	}
	if p := next(); len(p.Rows) != 0 {
		t.Fatal(p)
	}
	// This independent writer cannot notify the reader in this store.
	if err := other.Write(ctx, func(ctx context.Context, tx *Tx) error {
		return tx.Record(ChangeRef{Topic: "test", Key: "1", Change: Saved})
	}); err != nil {
		t.Fatal(err)
	}
	ticks <- time.Now()
	if p := next(); len(p.Rows) != 1 || p.Rows[0].Position != 1 {
		t.Fatal(p)
	}
	ticks <- time.Now()
	if p := next(); len(p.Rows) != 0 {
		t.Fatalf("duplicate page %+v", p)
	}
	cancel()
	<-done
}

// Exit without closing the database or releasing its server lock. The first
// child exits after the database commit but before the local feed wake-up.
// The second exits after allocating a position, before committing anything.
func TestSQLiteCrashRecovery(t *testing.T) {
	t.Parallel()
	const childExit = 74
	const childPath = "LGTM_TEST_SQLITE_CRASH_PATH"
	const childStage = "LGTM_TEST_SQLITE_CRASH_STAGE"
	ctx := t.Context()
	if path := os.Getenv(childPath); path != "" {
		db := localFeed(t, path)
		lock, err := db.AcquireServerInstance(ctx, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close(ctx)
		stage := os.Getenv(childStage)
		err = db.withWrite(ctx, func(ctx context.Context, tx transaction) error {
			if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS items(k TEXT PRIMARY KEY)"); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO items(k) VALUES ($1)", stage); err != nil {
				return err
			}
			if err := tx.(*sqliteTx).flushFeed(ctx, []ChangeRef{{Topic: "items", Key: stage, Change: Saved}}, nil); err != nil {
				return err
			}
			if stage == "interrupted" {
				os.Exit(childExit)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		os.Exit(childExit)
	}
	path := filepath.Join(t.TempDir(), "crash.sqlite")
	for _, stage := range []string{"committed", "interrupted"} {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSQLiteCrashRecovery$")
		cmd.Env = append(os.Environ(), childPath+"="+path, childStage+"="+stage)
		output, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != childExit {
			t.Fatalf("crash fixture %s: %v, %s", stage, err, output)
		}
	}
	db := localFeed(t, path)
	lock, err := db.AcquireServerInstance(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close(ctx)
	var items string
	head, err := db.Snapshot(ctx, func(ctx context.Context, tx *ReadTx) error {
		return tx.QueryRow(ctx, "SELECT group_concat(k) FROM items").Scan(&items)
	})
	if err != nil || items != "committed" || head != 1 {
		t.Fatalf("snapshot after crash: items=%q, head=%d, err=%v", items, head, err)
	}
	page, err := db.readFeedPage(ctx, 0)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Position != head || page.Rows[0].Key != items {
		t.Fatalf("recovery page: %+v %v", page, err)
	}
	if page, err = db.readFeedPage(ctx, head); err != nil || len(page.Rows) != 0 {
		t.Fatalf("duplicate after resume: %+v %v", page, err)
	}
}

func TestSQLiteRetainedReceiptSurvivesPruning(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "held.sqlite")
	s := localFeed(t, path)
	req := receiptRequest()
	reply := []byte("operation")
	start := func(context.Context, *Tx) ([]byte, error) { return reply, nil }
	replay := func(context.Context, *Tx, []byte) error { return nil }
	if _, err := s.WriteOnceRetained(ctx, req, start, replay); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s = localFeed(t, path)
	for range 2 {
		got, err := s.pruneBefore(ctx, time.Now().Add(time.Hour))
		if err != nil || got.ReceiptRows != 0 {
			t.Fatalf("held receipt pruned: %+v %v", got, err)
		}
	}
	receiptAssertReplay(t, s, req, reply, nil)
	retired, err := s.RetireReceipt(ctx, req.Caller, req.Key, reply, func(context.Context, *Tx) (bool, error) { return true, nil })
	if err != nil || !retired {
		t.Fatalf("retirement %v: %v", retired, err)
	}
}
