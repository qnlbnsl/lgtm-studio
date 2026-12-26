package link

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestStreamWriterWait(t *testing.T) {
	t.Parallel()
	t.Run("PostgreSQL", func(t *testing.T) {
		testStreamWriterWait(t, newPresenceFixture(t, nil))
	})
	t.Run("SQLite", func(t *testing.T) {
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "link.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		if err := db.Migrate(t.Context(), machines.Migrations(), Migrations()); err != nil {
			t.Fatal(err)
		}
		r := machines.NewRegistry()
		testStreamWriterWait(t, &presenceFixture{s: db, r: r, state: NewState(db, r, NewHub())})
	})
}

func testStreamWriterWait(t *testing.T, f *presenceFixture) {
	m := f.machine(t, bytes.Repeat([]byte{1}, 32), "busy writer")
	f.approve(t, m.ID)
	stream := f.admit(t, m.ID, 1)
	first := queueSendRestart(t, f, m.ID, 0)
	second := queueSendRestart(t, f, m.ID, 0)

	// Hold SQLite's only writer or PostgreSQL's machine row until this exact
	// operation has timed out and is about to retry.
	controls := &streamControls{writerWait: 50 * time.Millisecond}
	ctx := context.WithValue(t.Context(), streamControlsKey{}, controls)
	ctx = context.WithValue(ctx, commandSessionKey{}, &commandSession{})
	hold := func() {
		t.Helper()
		locked := make(chan struct{})
		release, unlock := storetest.Signal(t)
		holder := storetest.Start(t, func() error {
			return f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
				if _, err := f.r.Lock(ctx, tx, m.ID); err != nil {
					return err
				}
				close(locked)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
		})
		t.Cleanup(unlock)
		storetest.ReceiveFrom(t, holder, "the fixture writer", locked)
		controls.onWriterRetry = func() {
			unlock()
			if err := holder.Wait(t); err != nil {
				t.Fatal(err)
			}
		}
	}
	pause := func(context.Context, *linkv1.Command) error {
		hold()
		return nil
	}
	turn := context.WithValue(ctx, afterCommandClaimKey{}, pause)
	turn = context.WithValue(turn, afterCommandHandoffKey{}, pause)
	hold()
	var sent []string
	send := func(cmd *linkv1.Command) error {
		if cmd.Attempt != 1 {
			t.Errorf("The writer retry raised the attempt to %d.", cmd.Attempt)
		}
		sent = append(sent, cmd.Id)
		return nil
	}
	for i, call := range []context.Context{turn, ctx, ctx} {
		ok, err := f.state.SendNext(call, m.ID, stream.ID, send)
		if err != nil || ok != (i < 2) {
			t.Fatalf("SendNext %d returned %t, %v.", i, ok, err)
		}
	}
	if !slices.Equal(sent, []string{first.id, second.id}) {
		t.Fatalf("The stream sent %v, want %s then %s.", sent, first.id, second.id)
	}
	hold()
	if approved, err := f.state.Heartbeat(ctx, m.ID, stream.ID, &linkv1.Heartbeat{}); err != nil || !approved {
		t.Fatalf("Heartbeat returned %t, %v.", approved, err)
	}
	hold()
	if event, err := f.state.ApplyEvent(ctx, m.ID, stream.ID, factsEvent(1, "linux")); err != nil || !event.Applied {
		t.Fatalf("ApplyEvent returned %v, %v.", event, err)
	}
	hold()
	if err := f.state.AcceptResult(ctx, m.ID, stream.ID, commandResult(first.id, 1, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE)); err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{errLinkStopping, context.Canceled} {
		hold()
		stopping, stop := context.WithCancelCause(ctx)
		release := controls.onWriterRetry
		controls.onWriterRetry = func() { stop(cause) }
		_, err := f.state.SendNext(stopping, m.ID, stream.ID, send)
		release()
		if !errors.Is(err, cause) {
			t.Fatalf("The retry returned %v, want %v.", err, cause)
		}
	}
}

func TestStreamWriterCannotReachDatabase(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	m := f.machine(t, bytes.Repeat([]byte{1}, 32), "unresponsive database")
	stream := f.admit(t, m.ID, 1)
	// Block even the independent identity read. A dead database must not
	// look like a silent runner or leave the stream retrying forever.
	block, err := f.obs.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer block.Rollback(t.Context())
	storetest.Exec(t, block, "LOCK TABLE machines IN ACCESS EXCLUSIVE MODE")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, streamControlsKey{}, &streamControls{writerWait: 100 * time.Millisecond})
	_, _, err = f.state.claimNext(ctx, m.ID, stream.ID, new(commandCursor))
	if status := openStatus(err); connect.CodeOf(status) != connect.CodeUnavailable || !errors.Is(status, errDatabaseUnavailable) {
		t.Fatalf("The stalled database ended the stream with %v.", status)
	}
}
