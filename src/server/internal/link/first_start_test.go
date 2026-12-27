package link

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The first start of a machine ends with a complete report of the program that the server hands out.
func TestFirstStartOfAMachine(t *testing.T) {
	t.Parallel()
	for _, database := range []struct {
		name string
		open func(*testing.T) *presenceFixture
	}{
		{"PostgreSQL", func(t *testing.T) *presenceFixture { return newPresenceFixture(t, nil) }},
		{"SQLite", sqlitePresenceFixture},
	} {
		t.Run(database.name, func(t *testing.T) {
			t.Parallel()
			f := database.open(t)
			t.Run("with an update", func(t *testing.T) { testFirstStart(t, f, "updated", true) })
			t.Run("without an update", func(t *testing.T) { testFirstStart(t, f, "current", false) })
		})
	}
}

func sqlitePresenceFixture(t *testing.T) *presenceFixture {
	t.Helper()
	db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "link.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if err := db.Migrate(t.Context(), machines.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	r, hub := machines.NewRegistry(), NewHub()
	return &presenceFixture{s: db, r: r, hub: hub, state: NewState(db, r, hub)}
}

func testFirstStart(t *testing.T, f *presenceFixture, host string, update bool) {
	key := sha256.Sum256([]byte(host))
	m := f.machine(t, key[:], host)
	facts := &linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Linux", Cores: 4}}}
	harnesses := &linkv1.Event{Report: &linkv1.Event_HarnessesFound{HarnessesFound: &linkv1.HarnessesFound{}}}
	var number uint64
	var generation int64
	connect := func(needsUpdate bool) string {
		t.Helper()
		generation++
		stream := f.admit(t, m.ID, generation)
		ctx, cancel := context.WithCancelCause(t.Context())
		handle := f.hub.Track(m.ID, stream.ID, ctx, cancel)
		handle.needsUpdate = needsUpdate
		t.Cleanup(func() { cancel(nil); f.hub.Unregister(handle) })
		if err := f.hub.Admit(handle, func() (int64, bool, error) { return generation, false, nil }); err != nil {
			t.Fatal(err)
		}
		return stream.ID
	}
	report := func(stream string, events ...*linkv1.Event) {
		t.Helper()
		for _, event := range events {
			number++
			event.Number = number
			if result, err := f.state.ApplyEvent(t.Context(), m.ID, stream, event); err != nil || !result.Applied {
				t.Fatalf("The report %d was not applied: %v.", number, err)
			}
		}
	}
	starting := func(want bool, when string) {
		t.Helper()
		var stored machines.Machine
		if err := f.s.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			stored, err = f.r.Get(ctx, tx, m.ID)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if got := stored.Starting(); got != want {
			t.Fatalf("The machine was in its first start: %t, want %t %s.", got, want, when)
		}
	}

	stream := connect(update)
	starting(false, "while it waits for approval")
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.r.SetApproved(ctx, tx, m.ID, host)
	}); err != nil {
		t.Fatal(err)
	}
	starting(true, "after its approval")
	if update {
		report(stream, facts, harnesses)
		starting(true, "after a report of the program that it replaces")
		connect(true)
		starting(true, "while it replaces its program")
		stream = connect(false)
	}
	report(stream, facts)
	starting(true, "before its harnesses are known")
	report(stream, harnesses)
	starting(false, "after a complete report")
	connect(true)
	starting(false, "during a later update")
}
