package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// Issue 1666, point 5: a lock query that fails for another reason than the admission wait reports
// the acquisition sentence and not a busy database, and closes its session.
func TestAcquireSeparatesFailureFromBusy(t *testing.T) {
	t.Parallel()
	s, _, obs := poolOpen(t, "instance_failure")
	release := storetest.HoldAdvisoryGate(t, obs, serverInstanceLockID)
	defer release()
	task := storetest.Start(t, func() error {
		_, err := s.AcquireServerInstance(t.Context(), 30*time.Second)
		return err
	})
	waiting := `
SELECT COALESCE(max(pid), 0) FROM pg_stat_activity
WHERE datname = current_database() AND application_name = $1 AND wait_event_type = 'Lock'`
	var pid int32
	storetest.Poll(t, "the acquisition waiting for the instance lock", func() bool {
		pid = storetest.Scalar[int32](t, obs, waiting, instanceApplicationName)
		return pid != 0
	})
	if !storetest.Scalar[bool](t, obs, "SELECT pg_terminate_backend($1)", pid) {
		t.Fatal("Could not terminate the waiting instance backend.")
	}
	if err := task.Wait(t); err != errInstanceAcquire {
		t.Errorf("A terminated lock query returned %v, want %q.", err, errInstanceAcquire)
	}
	storetest.Poll(t, "the instance session to close", func() bool {
		return storetest.Scalar[int](t, obs, `
SELECT count(*)::int FROM pg_stat_activity WHERE datname = current_database() AND application_name = $1`,
			instanceApplicationName) == 0
	})
}

// lateProbe sends a probe that got no answer within instanceDoubt.
func lateProbe(g *writeGate) {
	g.ask()
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = time.Now().Add(-instanceDoubt)
	g.shutLate()
}

func heldGate(t *testing.T, s *Store) {
	t.Helper()
	s.gate.ask()
	s.gate.answer(true)
}

// A write that is ready to commit waits while the answer of the instance lock is late. The late answer
// itself does not free it, only a later probe that is answered in time. It is rolled back when the lock
// turns out to be lost.
func TestLateLockAnswerHoldsACommit(t *testing.T) {
	t.Parallel()
	s, _, obs := poolOpen(t, "instance_doubt")
	storetest.Exec(t, obs, "CREATE TABLE doubt (n integer)")
	heldGate(t, s)
	stillHeld := func(task *storetest.Task[error], why string) {
		t.Helper()
		select {
		case <-task.Done():
			t.Error(why)
		case <-time.After(200 * time.Millisecond):
		}
	}
	insert := func(n int) *storetest.Task[error] {
		ready := make(chan struct{})
		task := storetest.Start(t, func() error {
			return s.Write(t.Context(), func(ctx context.Context, tx *Tx) error {
				lateProbe(&s.gate)
				_, err := tx.Exec(ctx, "INSERT INTO doubt VALUES ($1)", n)
				close(ready)
				return err
			})
		})
		storetest.Receive(t, "the write reaching its commit", ready)
		stillHeld(task, "A write committed while the answer of the lock was late.")
		return task
	}
	held := insert(1)
	s.gate.answer(true)
	stillHeld(held, "The late answer of an old probe let a write commit.")
	lateProbe(&s.gate)
	s.gate.answer(true)
	stillHeld(held, "A second late answer let a write commit.")
	s.gate.ask()
	stillHeld(held, "A probe without an answer let a write commit.")
	s.gate.answer(true)
	if err := held.Wait(t); err != nil {
		t.Errorf("The held write failed after a new probe was answered in time: %v", err)
	}
	lost := insert(2)
	s.gate.answer(true)
	s.gate.ask()
	s.gate.answer(false)
	if err := lost.Wait(t); err != errInstanceLost {
		t.Errorf("A write under a lost lock returned %v, want %q.", err, errInstanceLost)
	}
	if err := s.Write(t.Context(), func(context.Context, *Tx) error { return nil }); err != errInstanceLost {
		t.Errorf("A new write after the loss returned %v, want %q.", err, errInstanceLost)
	}
	if rows := storetest.Scalar[int](t, obs, "SELECT count(*)::int FROM doubt"); rows != 1 {
		t.Errorf("The database holds %d rows, want only the write under the held lock.", rows)
	}
	if err := s.Read(t.Context(), func(context.Context, *ReadTx) error { return nil }); err != nil {
		t.Errorf("A read after the loss failed: %v", err)
	}
}

// A commit that PostgreSQL has not finished when the writes stop is given up at that moment.
func TestLateLockAnswerEndsACommitOnItsWay(t *testing.T) {
	t.Parallel()
	s, _, obs := poolOpen(t, "instance_commit")
	const gate = 7391
	storetest.Exec(t, obs, `
CREATE TABLE slow (n integer);
CREATE FUNCTION slow_commit() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN PERFORM pg_advisory_xact_lock(7391); RETURN NULL; END $$;
CREATE CONSTRAINT TRIGGER slow_commit AFTER INSERT ON slow DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION slow_commit()`)
	release := storetest.HoldAdvisoryGate(t, obs, gate)
	defer release()
	heldGate(t, s)
	task := storetest.Start(t, func() error {
		return s.Write(t.Context(), func(ctx context.Context, tx *Tx) error {
			_, err := tx.Exec(ctx, "INSERT INTO slow VALUES (1)")
			return err
		})
	})
	storetest.Poll(t, "the commit waiting in PostgreSQL", func() bool {
		return storetest.Scalar[bool](t, obs, `SELECT EXISTS (SELECT FROM pg_stat_activity
WHERE datname = current_database() AND wait_event = 'advisory' AND lower(query) = 'commit')`)
	})
	start := time.Now()
	lateProbe(&s.gate)
	var failure *Error
	if err := task.Wait(t); !errors.As(err, &failure) || failure.Outcome() != OutcomeUnknown {
		t.Errorf("The commit on its way returned %v, want an unknown outcome.", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("The commit went on for %v after the writes stopped.", took)
	}
	storetest.Poll(t, "PostgreSQL giving the commit up", func() bool {
		return storetest.Scalar[bool](t, obs, `SELECT NOT EXISTS (SELECT FROM pg_stat_activity
WHERE datname = current_database() AND wait_event = 'advisory')`)
	})
	release()
	if storetest.Scalar[bool](t, obs, "SELECT EXISTS (SELECT FROM slow)") {
		t.Error("PostgreSQL finished a commit after the writes stopped.")
	}
}
