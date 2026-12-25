package store

import (
	"context"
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

// A write that is ready to commit waits while the answer of the instance lock is late, and it is
// rolled back when the lock turns out to be lost.
func TestLateLockAnswerHoldsACommit(t *testing.T) {
	t.Parallel()
	s, _, obs := poolOpen(t, "instance_doubt")
	storetest.Exec(t, obs, "CREATE TABLE doubt (n integer)")
	insert := func(n int) *storetest.Task[error] {
		ready := make(chan struct{})
		task := storetest.Start(t, func() error {
			return s.Write(t.Context(), func(ctx context.Context, tx *Tx) error {
				s.gate.ask()
				s.gate.mu.Lock()
				s.gate.asked = time.Now().Add(-instanceDoubt)
				s.gate.mu.Unlock()
				_, err := tx.Exec(ctx, "INSERT INTO doubt VALUES ($1)", n)
				close(ready)
				return err
			})
		})
		storetest.Receive(t, "the write reaching its commit", ready)
		select {
		case <-task.Done():
			t.Error("A write committed while the answer of the lock was late.")
		case <-time.After(200 * time.Millisecond):
		}
		return task
	}
	held := insert(1)
	s.gate.answer(true)
	if err := held.Wait(t); err != nil {
		t.Errorf("The held write failed after a good answer: %v", err)
	}
	lost := insert(2)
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
