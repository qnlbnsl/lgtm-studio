package terminals

import (
	"context"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestInteractiveTerminalHasNoHolder admits an agent's terminal with its input open to a page, as
// rule 1 of the interactive parity design says: nobody holds it. A stop of the owner revokes the
// input, and the owner's rename and close stay refused.
func TestInteractiveTerminalHasNoHolder(t *testing.T) {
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
	call := stream.call(t)
	if call.GetAttachTerminal().GetTerminalId() != id {
		t.Fatalf("The machine got %v, want AttachTerminal for the native keeper.", call)
	}
	stream.opened(call.GetCallId(), 0, 0)
	nextChange(t, page)
	stream.output(call.GetCallId(), 0, "$ ")
	wantOutput(t, page, 0, "$ ")

	write := func(seq uint64) error {
		_, err := f.service.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
			TerminalId: id, AttachId: page.id, Sequence: seq, Data: []byte("hello"),
		}))
		return err
	}
	if _, err := f.service.TakeOverTerminal(t.Context(), connect.NewRequest(&webv1.TakeOverTerminalRequest{
		TerminalId: id, AttachId: page.id,
	})); err != nil {
		t.Fatalf("A page could not type into an admitted agent terminal: %v", err)
	}
	stream.send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Credit{Credit: &linkv1.CallCredit{CallId: call.GetCallId(), Chunks: 1}}})
	if err := write(1); err != nil {
		t.Fatal(err)
	}
	wantInput(t, stream, call.GetCallId(), "hello")

	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return RevokeAgentInput(ctx, tx, id, lead)
	}); err != nil {
		t.Fatal(err)
	}
	wantCode(t, write(2), connect.CodeFailedPrecondition, sentenceAgentInputClosed)
	_, err = f.service.RenameTerminal(t.Context(), keyed(f, &webv1.RenameTerminalRequest{TerminalId: id, Name: "Renamed"}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The terminal belongs to an agent.")
	_, err = f.service.CloseTerminal(t.Context(), keyed(f, &webv1.CloseTerminalRequest{TerminalId: id}))
	wantCode(t, err, connect.CodeFailedPrecondition, "The terminal belongs to an agent.")
}
