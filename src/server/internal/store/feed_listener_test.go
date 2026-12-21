package store

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// flTerminateBackend ends one server process of the fixture database, as a lost connection would.
func flTerminateBackend(t *testing.T, obs *pgx.Conn, pid int32) {
	t.Helper()
	if !storetest.Scalar[bool](t, obs, "SELECT pg_terminate_backend($1)", pid) {
		t.Fatalf("the fixture could not end backend %d", pid)
	}
}

// TestFeedListenerLossIsReported covers point 1 of issue 1654.
// A lost listener is reported once for each outage, and the next outage after a new registration is reported again.
func TestFeedListenerLossIsReported(t *testing.T) {
	t.Parallel()
	s, obs := rfFixture(t)
	lost := make(chan error, 16)
	h := rfStart(t, s, 0, func(o *feedReaderOptions) { o.onListenLost = func(err error) { lost <- err } })

	first := storetest.Receive(t, "the first listener registration", h.listening)
	flTerminateBackend(t, obs, first)
	if err := storetest.Receive(t, "the report of the lost listener", lost); !errors.Is(err, ErrFeedListenerLost) {
		t.Fatalf("the reader reported %v, want the fixed sentence of a lost listener", err)
	}

	second := storetest.Receive(t, "the listener registering again", h.listening)
	if second == first {
		t.Fatalf("the listener registered again on the ended backend %d", first)
	}
	select {
	case err := <-lost:
		t.Fatalf("one outage was reported twice, the second report was %v", err)
	default:
	}
	flTerminateBackend(t, obs, second)
	if err := storetest.Receive(t, "the report of the second outage", lost); !errors.Is(err, ErrFeedListenerLost) {
		t.Fatalf("the reader reported %v for the second outage, want the fixed sentence of a lost listener", err)
	}
}

// TestFollowerReportsALostListener covers point 1 of issue 1654 through the follower's report function.
// A follower that closes reports nothing.
func TestFollowerReportsALostListener(t *testing.T) {
	t.Parallel()
	s, obs := rfFixture(t)
	reports := make(chan error, 16)
	f, err := StartFollower(t.Context(), s, func(err error) { reports <- err })
	if err != nil {
		t.Fatalf("starting the follower failed: %v", err)
	}
	t.Cleanup(f.Close)

	var pid int32
	storetest.Poll(t, "the follower's listening backend", func() bool {
		pids := storetest.Rows[int32](t, obs, `
SELECT pid FROM pg_stat_activity
WHERE datname = current_database() AND pid <> pg_backend_pid() AND query = 'LISTEN lgtm_feed_changed'`)
		if len(pids) == 1 {
			pid = pids[0]
		}
		return len(pids) == 1
	})
	flTerminateBackend(t, obs, pid)
	if err := storetest.Receive(t, "the follower's report of the lost listener", reports); !errors.Is(err, ErrFeedListenerLost) {
		t.Fatalf("the follower reported %v, want the fixed sentence of a lost listener", err)
	}

	f.Close()
	select {
	case err := <-reports:
		t.Fatalf("closing the follower was reported as %v", err)
	default:
	}
}
