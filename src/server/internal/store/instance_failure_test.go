package store

import (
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
