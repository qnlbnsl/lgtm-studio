package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const framePermitTopic = "frame-permit"

// cheapSessions replaces the scrypt derivation, which takes seconds under the race detector, with a hash.
// The binding still depends on the salt, so a session's check goes through the same steps.
func cheapSessions(t *testing.T, f sessionFixture) *Sessions {
	t.Helper()
	s := NewSessions(f.s, mustPassword(t, "frame permit password"))
	s.deriveKey = func(_ Password, salt [16]byte) ([32]byte, error) { return sha256.Sum256(salt[:]), nil }
	return s
}

// permitWatch is one shared watch of a session. Its snapshot and change loads call hold before they return.
type permitWatch struct {
	frames chan watch.Message[string]
	task   *storetest.Task[error]
}

func servePermitWatch(t *testing.T, f sessionFixture, s *Sessions, verifier Verifier, holdSnapshot, holdLoad func()) *permitWatch {
	t.Helper()
	follower, err := store.StartFollower(t.Context(), f.s, nil)
	if err != nil {
		t.Fatalf("starting the follower failed: %v", err)
	}
	t.Cleanup(follower.Close)
	source := watch.Source[string]{
		Topic: framePermitTopic,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(context.Context, *store.ReadTx) ([]string, error) {
			if holdSnapshot != nil {
				holdSnapshot()
			}
			return nil, nil
		},
		Load: func(_ context.Context, _ *store.ReadTx, key string) (string, bool, error) {
			if holdLoad != nil {
				holdLoad()
			}
			return key, true, nil
		},
	}
	w := &permitWatch{frames: make(chan watch.Message[string], 16)}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w.task = storetest.Start(t, func() error {
		return watch.Serve(ctx, f.s, follower, source, func(_ context.Context, m watch.Message[string]) error {
			w.frames <- m
			return nil
		})
	})
	return w
}

// requireRefused requires the watch to end with the fixed refusal and to send no further frame.
func (w *permitWatch) requireRefused(t *testing.T, what string) {
	t.Helper()
	select {
	case m := <-w.frames:
		t.Fatalf("the watch sent a frame at position %d after %s", m.Position, what)
	case <-w.task.Done():
	case <-time.After(storetest.ObservationTimeout):
		t.Fatalf("the watch neither ended nor sent a frame within %v after %s", storetest.ObservationTimeout, what)
	}
	if err := w.task.Result(); !errors.Is(err, watch.ErrWatchUnauthorized) {
		t.Fatalf("the watch ended with %v after %s, want the fixed refusal of a watch without a session", err, what)
	}
	select {
	case m := <-w.frames:
		t.Fatalf("the watch sent a frame at position %d after %s", m.Position, what)
	default:
	}
}

// TestWatchFrameAfterSessionEnded covers issue 1705.
// A session that ends while a frame's record loads refuses the frame before its first write.
func TestWatchFrameAfterSessionEnded(t *testing.T) {
	t.Parallel()
	t.Run("sign-out while a change loads", func(t *testing.T) {
		t.Parallel()
		f := newSessionFixture(t, time.Now().UTC())
		s := cheapSessions(t, f)
		_, verifiers := issueN(t, s, 1)
		entered, enter := storetest.Signal(t)
		released, release := storetest.Signal(t)
		w := servePermitWatch(t, f, s, verifiers[0], nil, func() {
			enter()
			<-released
		})
		if m := storetest.Receive(t, "the snapshot of a live session", w.frames); m.Snapshot == nil {
			t.Fatal("the first frame of a live session was not its snapshot")
		}
		if err := f.s.Write(t.Context(), func(_ context.Context, tx *store.Tx) error {
			return tx.Record(store.ChangeRef{Topic: framePermitTopic, Key: "record", Change: store.Saved})
		}); err != nil {
			t.Fatalf("writing the change failed: %v", err)
		}
		storetest.Receive(t, "the load of the change after its authorization", entered)
		if err := s.Revoke(t.Context(), verifiers[0]); err != nil {
			t.Fatalf("signing out during the load failed: %v", err)
		}
		release()
		w.requireRefused(t, "a sign-out during the load")
	})

	t.Run("eviction while the snapshot loads", func(t *testing.T) {
		t.Parallel()
		f := newSessionFixture(t, time.Now().UTC())
		s := cheapSessions(t, f)
		_, verifiers := issueN(t, s, 1)
		entered, enter := storetest.Signal(t)
		released, release := storetest.Signal(t)
		w := servePermitWatch(t, f, s, verifiers[0], func() {
			enter()
			<-released
		}, nil)
		storetest.Receive(t, "the load of the snapshot after its authorization", entered)
		issueN(t, s, SessionLimit)
		release()
		w.requireRefused(t, "the eviction of the session by later sign-ins")
	})

	t.Run("expiry while the snapshot loads", func(t *testing.T) {
		t.Parallel()
		f := newSessionFixture(t, fixtureNow)
		s := cheapSessions(t, f)
		_, verifiers := issueN(t, s, 1)
		const left = 300 * time.Millisecond
		f.setClock(fixtureNow.Add(sessionLifetime - left))
		w := servePermitWatch(t, f, s, verifiers[0], func() { time.Sleep(2 * left) }, nil)
		w.requireRefused(t, "the expiry of the session during the load")
	})
}

// TestSignInWithoutRemovalAdmitsFrames covers finding m5 of review s1-review-today-server. A
// sign-in that ends no session does not hold back the frames of other sessions while its write
// waits in the database.
func TestSignInWithoutRemovalAdmitsFrames(t *testing.T) {
	t.Parallel()
	f := newSessionFixture(t, time.Now().UTC())
	s := cheapSessions(t, f)
	_, verifiers := issueN(t, s, 1)

	storetest.Exec(t, f.obs, `
CREATE FUNCTION gate_session_insert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_advisory_xact_lock(`+fmt.Sprint(sessionGateKey)+`);
    RETURN NEW;
END;
$$`)
	storetest.Exec(t, f.obs, "CREATE TRIGGER gate_insert BEFORE INSERT ON web_sessions FOR EACH ROW EXECUTE FUNCTION gate_session_insert()")
	release := storetest.HoldAdvisoryGate(t, f.obs, sessionGateKey)
	defer release()
	holder := storetest.Scalar[int32](t, f.obs, "SELECT pg_backend_pid()")
	key := storetest.BigintKey(sessionGateKey)

	// The sign-in reaches its insert and waits there. It removes no session, because one live
	// session is below the limit.
	issue := startIssue(t, s, t.Context())
	var backend int32
	storetest.Poll(t, "the sign-in waiting at the insert trigger", func() bool {
		backend = storetest.Scalar[int32](t, f.obs, `
SELECT COALESCE(max(pid), 0) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
  AND classid::bigint = $1 AND objid::bigint = $2 AND objsubid = $3`,
			int64(key.ClassID), int64(key.ObjectID), int16(key.SubID))
		return backend != 0
	})
	storetest.WaitForBlock(t, f.obs, backend, holder, key)

	permit := &framePermit{sessions: s, verifier: verifiers[0], expires: time.Now().Add(time.Hour)}
	admitted := make(chan error, 1)
	go func() { admitted <- permit.Admit() }()
	select {
	case err := <-admitted:
		if err != nil {
			t.Errorf("A frame of a live session was refused during another sign-in: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Error("A frame of a live session waited for a sign-in that removes no session.")
	}

	release()
	if result := issue.Wait(t); result.err != nil || result.token == "" {
		t.Fatalf("The sign-in returned (%q, %v), want a token.", result.token, result.err)
	}
	if err := permit.Admit(); err != nil {
		t.Errorf("A frame of a live session was refused after another sign-in: %v", err)
	}
}
