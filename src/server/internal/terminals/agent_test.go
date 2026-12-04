package terminals

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestInteractiveTerminalRequiresAnExplicitCurrentInputGrant(t *testing.T) {
	f := newFixture(t, Limits{})
	f.enable(true)
	stream, _ := f.connect()
	id := "0190a000-0000-7000-8000-0000000000ab"
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "ALTER TABLE agents ADD COLUMN terminal_id text"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET terminal_id = $1 WHERE id = $2", id, lead); err != nil {
			return err
		}
		return AdmitAgent(ctx, tx, id, lead, machine)
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := f.service.attach(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer page.leave()
	call := stream.call(t)
	if call.GetAttachTerminal().GetTerminalId() != id {
		t.Fatalf("The machine got %v, want AttachTerminal for the native keeper.", call)
	}
	stream.opened(call.GetCallId(), 0, 0)
	if got := nextChange(t, page).GetAttached(); got == nil || got.GetHoldsInput() {
		t.Fatalf("The page did not attach read-only: %v", got)
	}
	stream.output(call.GetCallId(), 0, "$ ")
	wantOutput(t, page, 0, "$ ")

	take := func() error {
		_, err := f.service.TakeOverTerminal(t.Context(), connect.NewRequest(&webv1.TakeOverTerminalRequest{
			TerminalId: id, AttachId: page.id,
		}))
		return err
	}
	write := func(seq uint64) error {
		_, err := f.service.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
			TerminalId: id, AttachId: page.id, Sequence: seq, Data: []byte("hello"),
		}))
		return err
	}
	setOwner := func(revision int64) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return SetAgentOwner(ctx, tx, id, lead, revision)
		}); err != nil {
			t.Fatal(err)
		}
	}

	wantCode(t, take(), connect.CodeFailedPrecondition, sentenceAgentHolds)
	wantCode(t, write(1), connect.CodeFailedPrecondition, sentenceAgentHolds)
	_, err = f.service.ResizeTerminal(t.Context(), connect.NewRequest(&webv1.ResizeTerminalRequest{
		TerminalId: id, AttachId: page.id, Cols: 80, Rows: 24,
	}))
	wantCode(t, err, connect.CodeFailedPrecondition, sentenceAgentHolds)
	setOwner(2)
	if err := take(); err != nil {
		t.Fatal(err)
	}
	if !nextChange(t, page).GetHoldsInput() {
		t.Fatal("The page did not receive its input grant.")
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: call.GetCallId(), Chunks: 1}}})
	if err := write(1); err != nil {
		t.Fatal(err)
	}
	wantInput(t, stream, call.GetCallId(), "hello")

	setOwner(-3)
	wantCode(t, write(2), connect.CodeFailedPrecondition, sentenceAgentHolds)
	if nextChange(t, page).GetHoldsInput() {
		t.Fatal("The attachment kept its input grant after give-back.")
	}
	setOwner(4)
	wantCode(t, write(2), connect.CodeFailedPrecondition, "")
	_, err = f.service.RenameTerminal(t.Context(), keyed(f, &webv1.RenameTerminalRequest{TerminalId: id, Name: "Renamed"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The terminal belongs to an agent.")
	_, err = f.service.CloseTerminal(t.Context(), keyed(f, &webv1.CloseTerminalRequest{TerminalId: id}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The terminal belongs to an agent.")
}
