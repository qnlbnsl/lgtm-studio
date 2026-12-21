package link

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	bolt "go.etcd.io/bbolt"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
)

// The tests of this file close the findings of issue 1644 that belong to client.db.

// Read returns payloads in memory of their own. A payload that points into the database's map is
// valid only inside its transaction. The payload is larger than a quarter of a page, so the events
// bucket has pages of its own; bbolt copies a small bucket that it keeps inline on every read, and
// that copy would hide a missing one.
func TestReadReturnsPayloadsOfTheirOwn(t *testing.T) {
	t.Parallel()
	f, _ := newState(t)
	s := mustCreate(t, f, StoreOptions{})
	defer s.Close()
	if _, err := s.Append(bytes.Repeat([]byte("alpha"), 1000)); err != nil {
		t.Fatal(err)
	}
	first, err := s.Read(1, 1)
	if err != nil || len(first) != 1 {
		t.Fatalf("first Read gave %v, %v", first, err)
	}
	second, err := s.Read(1, 1)
	if err != nil || len(second) != 1 {
		t.Fatalf("second Read gave %v, %v", second, err)
	}
	if &first[0].Payload[0] == &second[0].Payload[0] {
		t.Error("two reads of one event share the payload's memory, so Read did not copy it")
	}
}

// The open that creates client.db commits with a sync, as the later opens do.
func TestCreationOpenSyncs(t *testing.T) {
	// Serial. This case changes the shared commit setting.
	f, _ := newState(t)
	var creations, unsynced int
	t.Cleanup(swapCommit(func(db *bolt.DB, write func(*bolt.Tx) error) error {
		if strings.HasPrefix(filepath.Base(db.Path()), state.TempPrefix) {
			creations++
			if db.NoSync {
				unsynced++
			}
		}
		return db.Update(write)
	}))
	s := mustCreate(t, f, StoreOptions{})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if creations == 0 || unsynced != 0 {
		t.Errorf("the creation committed %d times, %d of them without a sync; want at least one, all synced", creations, unsynced)
	}
}
