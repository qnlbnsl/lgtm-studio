package terminals

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Pages send keys without a claim. The latest writer sets the terminal size, and a page that has
// not typed sets it only while no attached page has typed. A stop revokes input, and the terminal
// still belongs to the agent.
func TestInteractiveTerminalHasNoHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	id := "0190a000-0000-7000-8000-0000000000ab"
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "ALTER TABLE agents ADD COLUMN terminal_id text"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET terminal_id = $1 WHERE id = $2", id, lead); err != nil {
			return err
		}
		return AdmitAgent(ctx, tx, id, lead, machine, 2)
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.leave()
	// Register the page before the pump can request a viewport. Otherwise
	// its first call can predate the page and be discarded as stale.
	stream, _ := f.connect()
	call := stream.call(t)
	if call.GetAttachTerminal().GetTerminalId() != id {
		t.Fatalf("The machine got %v, want AttachTerminal for the native keeper.", call)
	}
	stream.attached(call.GetCallId(), 0, 0)
	nextChange(t, page)
	stream.output(call.GetCallId(), 0, "$ ")
	wantOutput(t, page, 0, "$ ")

	second, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer second.leave()
	// A new page requests a fresh viewport, so the pump replaces its machine call.
	for {
		call = stream.next(t).GetCall()
		if call != nil {
			break
		}
	}
	stream.attached(call.GetCallId(), 2, 2)
	if got := nextChange(t, second).GetAttached(); got == nil || got.GetHoldsInput() {
		t.Fatalf("The second page got %v, want an attachment with no holder.", got)
	}
	third, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer third.leave()
	for {
		call = stream.next(t).GetCall()
		if call != nil {
			break
		}
	}
	stream.attached(call.GetCallId(), 2, 2)
	nextChange(t, third)

	write := func(a *attachment, seq uint64, data string) error {
		_, err := f.service.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
			TerminalId: id, AttachId: a.id, Sequence: seq, Data: []byte(data),
		}))
		return err
	}
	resize := func(a *attachment, cols, rows uint32) error {
		_, err := f.service.ResizeTerminal(t.Context(), connect.NewRequest(&webv1.ResizeTerminalRequest{
			TerminalId: id, AttachId: a.id, Cols: cols, Rows: rows,
		}))
		return err
	}
	wantSize := func(cols, rows uint32) {
		t.Helper()
		request := stream.call(t)
		size := request.GetResizeTerminal()
		if size.GetTerminalId() != id || size.GetCols() != cols || size.GetRows() != rows {
			t.Fatalf("The machine got %v, want %d columns and %d rows.", request, cols, rows)
		}
		stream.done(request.GetCallId())
	}
	// Before a page typed, the terminal follows the page that reported its size last.
	resized := make(chan error, 1)
	go func() { resized <- resize(second, 90, 28) }()
	wantSize(90, 28)
	if err := <-resized; err != nil {
		t.Fatal(err)
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: call.GetCallId(), Chunks: 4}}})
	if err := write(page, 1, "first"); err != nil {
		t.Fatalf("The first page could not type without a claim: %v", err)
	}
	wantInput(t, stream, call.GetCallId(), "first")
	go func() { resized <- resize(page, 100, 30) }()
	wantSize(100, 30)
	if err := <-resized; err != nil {
		t.Fatal(err)
	}
	if err := resize(second, 84, 26); err != nil {
		t.Fatalf("The second page could not report its size: %v", err)
	}
	written := make(chan error, 1)
	go func() { written <- write(second, 1, "second") }()
	wantInput(t, stream, call.GetCallId(), "second")
	wantSize(84, 26)
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if err := resize(page, 108, 32); err != nil {
		t.Fatal(err)
	}
	go func() { written <- write(page, 2, "first again") }()
	wantInput(t, stream, call.GetCallId(), "first again")
	wantSize(108, 32)
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	// A page that typed last and left no longer decides the size.
	if err := write(third, 1, "third"); err != nil {
		t.Fatal(err)
	}
	wantInput(t, stream, call.GetCallId(), "third")
	if err := resize(second, 86, 27); err != nil {
		t.Fatal(err)
	}
	third.leave()
	go func() { resized <- resize(second, 92, 29) }()
	wantSize(92, 29)
	if err := <-resized; err != nil {
		t.Fatal(err)
	}

	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return RevokeAgentInput(ctx, tx, id, lead)
	}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, write(page, 3, "stopped"), connect.CodeFailedPrecondition, sentenceAgentInputClosed)
	wantCode(t, write(second, 2, "stopped"), connect.CodeFailedPrecondition, sentenceAgentInputClosed)
	_, err = f.service.RenameTerminal(t.Context(), keyed(f, &webv1.RenameTerminalRequest{TerminalId: id, Name: "Renamed"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The terminal belongs to an agent.")
	_, err = f.service.CloseTerminal(t.Context(), keyed(f, &webv1.CloseTerminalRequest{TerminalId: id}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The terminal belongs to an agent.")
}

// The removal of a machine ends its terminals with one change for all of them. Each part that watches
// the terminals reads all of them again, so an open page loses its input.
func TestSharedEndClosesInput(t *testing.T) {
	t.Parallel()
	f := newFixture(t, Limits{})
	f.enable(true)
	id := "0190a000-0000-7000-8000-0000000000ac"
	write := func(do func(context.Context, *store.Tx) error) {
		t.Helper()
		if err := f.db.Write(t.Context(), do); err != nil {
			t.Fatal(err)
		}
	}
	write(func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "ALTER TABLE agents ADD COLUMN terminal_id text DEFAULT '"+id+"'"); err != nil {
			return err
		}
		return AdmitAgent(ctx, tx, id, lead, machine, 2)
	})
	page, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.leave()
	open := func() bool {
		live := f.service.lookup(id)
		if live == nil {
			return false
		}
		live.mu.Lock()
		defer live.mu.Unlock()
		return live.ownerRevision > 0
	}
	if !open() {
		t.Fatal("The terminal does not take input.")
	}
	write(func(ctx context.Context, tx *store.Tx) error { return EndAgent(ctx, tx, id, lead, true) })
	for deadline := time.Now().Add(testtime.Wait(t, 10*time.Second)); open(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("The open page still takes input.")
		}
	}
}
