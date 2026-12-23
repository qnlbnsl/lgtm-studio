package link

import (
	"errors"
	"testing"

	bolt "go.etcd.io/bbolt"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
)

// Review client-runner, finding 8: the keeper's sequence of a report goes into the same write of
// the history file as the report. A write that fails stores neither, and the sequence survives a
// restart of the runner until the start's release forgets it.
func TestKeeperTakenInTheWriteOfItsReport(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	f, _ := newState(t)
	s := mustCreate(t, f, StoreOptions{})
	if _, err := s.appendContext(agents.WithKeeperTaken(t.Context(), "keeper-a", 7), []byte("report seven")); err != nil {
		t.Fatalf("the report was not written: %v", err)
	}
	if taken, err := s.KeeperTaken("keeper-a"); err != nil || taken != 7 {
		t.Fatalf("the store holds the keeper's sequence %d, %v, want 7", taken, err)
	}
	if taken, _ := s.KeeperTaken("keeper-b"); taken != 0 {
		t.Fatalf("another keeper's sequence is %d", taken)
	}

	// The runner dies inside the write of the next report.
	restore := swapCommit(func(db *bolt.DB, fn func(*bolt.Tx) error) error {
		return db.Update(func(tx *bolt.Tx) error {
			if err := fn(tx); err != nil {
				return err
			}
			return errors.New("the process ended before the commit")
		})
	})
	_, err := s.appendContext(agents.WithKeeperTaken(t.Context(), "keeper-a", 9), []byte("report nine"))
	restore()
	if err == nil {
		t.Fatal("a write that did not commit was reported as written")
	}
	s = reopen(t, f, s, StoreOptions{})
	if taken, err := s.KeeperTaken("keeper-a"); err != nil || taken != 7 || s.Len() != 1 {
		t.Fatalf("after a failed write the store holds %d events and the sequence %d, %v", s.Len(), taken, err)
	}

	if err := s.ForgetKeeperTaken("keeper-a"); err != nil {
		t.Fatalf("the sequence was not forgotten: %v", err)
	}
	if taken, err := s.KeeperTaken("keeper-a"); err != nil || taken != 0 {
		t.Fatalf("a forgotten sequence reads %d, %v", taken, err)
	}
}
