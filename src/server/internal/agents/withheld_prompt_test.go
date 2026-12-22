package agents

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestWithheldInteractivePromptWaitsAgain checks finding 4 of the second review of issue 1913, part
// A. The server sends a prompt to an idle interactive agent, and the owner types a turn in the
// terminal before the program takes the prompt. The owner cancels that turn, the program drops the
// queued prompt, and the keeper reports the prompt as withheld. The prompt is not lost: it waits
// again, with no note that it was not delivered, and the server sends it again once the agent is
// idle, as a possible repeat. A run-mode change finds the waiting row too, because it is no longer
// held by a sent command.
func TestWithheldInteractivePromptWaitsAgain(t *testing.T) {
	t.Parallel()
	f, _, native, _ := newChangedInteractiveAgent(t)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		sent, err := f.service.WakeAgent(ctx, tx, native.machine, native.agent, "", "", "The server's prompt.")
		if !sent || err != nil {
			t.Fatalf("The prompt to the idle interactive agent waited: sent = %t, err = %v", sent, err)
		}
		return nil
	})
	prompts := f.agentCommands(t, native, link.CommandPrompt)
	if len(prompts) != 1 {
		t.Fatalf("The server sent %d prompts.", len(prompts))
	}
	item := prompts[0].GetPrompt().GetTurn()

	terminalID := recordsID(t)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyThreadOutput(ctx, tx, native.machine, &linkv1.ThreadOutput{
			AgentId: native.agent, StartId: native.start, RunId: native.run, ItemId: recordsID(t), TerminalTurnId: &terminalID,
			Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "The owner typed first."}})
	})
	owner := storetest.Scalar[int64](t, f.observer, "SELECT active_turn FROM agents WHERE id = $1", native.agent)
	if owner == int64(item) {
		t.Fatal("The owner's turn did not run before the server's prompt.")
	}
	f.turnEnd(t, native, native.run, uint64(owner), linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyMessageDelivered(ctx, tx, native.machine, &linkv1.MessageDelivered{
			AgentId: native.agent, StartId: native.start, RunId: native.run, Item: item,
			Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD})
	})

	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2)`,
		native.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED)) {
		t.Fatal("The withheld prompt was marked as not delivered.")
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT a.active_turn = $2 AND w.dispatched AND w.sends = 2
FROM agents a
JOIN agent_waiting_messages w ON w.agent_id = a.id AND w.item = $2
WHERE a.id = $1`, native.agent, int64(item)) {
		t.Fatal("The withheld prompt does not wait as a message that the server sent again.")
	}
	prompts = f.agentCommands(t, native, link.CommandPrompt)
	if len(prompts) != 2 || prompts[1].GetPrompt().GetTurn() != item ||
		prompts[1].GetPrompt().GetText() != sentRepeatLine+"\nThe server's prompt." {
		t.Fatalf("The server did not send the withheld prompt again as a possible repeat: %v", prompts)
	}

	// The keeper withholds it again while the owner's next turn runs. It waits for the end of that
	// turn, and a run-mode change would move it to the next start.
	second := recordsID(t)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyThreadOutput(ctx, tx, native.machine, &linkv1.ThreadOutput{
			AgentId: native.agent, StartId: native.start, RunId: native.run, ItemId: recordsID(t), TerminalTurnId: &second,
			Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "The owner typed again."}})
	})
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyMessageDelivered(ctx, tx, native.machine, &linkv1.MessageDelivered{
			AgentId: native.agent, StartId: native.start, RunId: native.run, Item: item,
			Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD})
	})
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return rebindWaitingMessages(ctx, tx, native.agent, "next-start")
	})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2 AND start_id = 'next-start'
    AND NOT dispatched AND sends = 2)`, native.agent, int64(item)) {
		t.Fatal("A run-mode change does not find the withheld prompt.")
	}
	if got := len(f.agentCommands(t, native, link.CommandPrompt)); got != 2 || strings.Contains(prompts[1].GetPrompt().GetText(), sentRepeatLine+"\n"+sentRepeatLine) {
		t.Fatalf("The server sent the prompt during the owner's turn: %d prompts.", got)
	}
}

// TestWithheldInteractivePromptStopsAfterTheRepeatLimit checks issue 1999. A prompt that the keeper
// withholds each time, because the owner's turn runs first and is cancelled, goes out as often as
// messageSendLimit allows, the later sends as a possible repeat. The withholding of the last send
// settles it as not delivered, with the note that says so, and the server sends it no more.
func TestWithheldInteractivePromptStopsAfterTheRepeatLimit(t *testing.T) {
	t.Parallel()
	f, _, native, _ := newChangedInteractiveAgent(t)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		sent, err := f.service.WakeAgent(ctx, tx, native.machine, native.agent, "", "", "The server's prompt.")
		if !sent || err != nil {
			t.Fatalf("The prompt to the idle interactive agent waited: sent = %t, err = %v", sent, err)
		}
		return nil
	})
	item := f.agentCommands(t, native, link.CommandPrompt)[0].GetPrompt().GetTurn()
	notDelivered := func() bool {
		return storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2)`,
			native.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED))
	}
	for round := range messageSendLimit {
		terminalID := recordsID(t)
		f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyThreadOutput(ctx, tx, native.machine, &linkv1.ThreadOutput{
				AgentId: native.agent, StartId: native.start, RunId: native.run, ItemId: recordsID(t), TerminalTurnId: &terminalID,
				Part: &linkv1.ThreadOutput_OwnerPrompt{OwnerPrompt: "The owner typed first."}})
		})
		owner := storetest.Scalar[int64](t, f.observer, "SELECT active_turn FROM agents WHERE id = $1", native.agent)
		f.turnEnd(t, native, native.run, uint64(owner), linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyMessageDelivered(ctx, tx, native.machine, &linkv1.MessageDelivered{
				AgentId: native.agent, StartId: native.start, RunId: native.run, Item: item,
				Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD})
		})
		if round < messageSendLimit-1 && notDelivered() {
			t.Fatalf("The prompt was settled as not delivered after %d repeats.", round)
		}
	}
	prompts := f.agentCommands(t, native, link.CommandPrompt)
	if len(prompts) != messageSendLimit {
		t.Fatalf("The server sent the withheld prompt %d times, want %d.", len(prompts), messageSendLimit)
	}
	if !notDelivered() || storetest.Scalar[bool](t, f.observer,
		"SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2)", native.agent, int64(item)) {
		t.Fatal("The prompt still waits after the last repeat.")
	}
}
