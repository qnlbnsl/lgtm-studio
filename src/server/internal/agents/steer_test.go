package agents

import (
	"context"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const steerWaitingRefusal = "Earlier messages have not reached the agent yet."

// TestSteerJoinsRunningTurn checks that a message to a working lead can steer into its active turn,
// and that the report "steered" settles it without changing the turn.
func TestSteerJoinsRunningTurn(t *testing.T) {
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)

	reply := f.send(t, lead, "Also update the notes.", 2, 3)
	if reply.GetTurn() != 2 || reply.GetItem() != 3 {
		t.Fatalf("SendMessage during the turn replied turn %d item %d, want turn 2 item 3.", reply.GetTurn(), reply.GetItem())
	}
	f.requireAgent(t, lead, "working", 2)
	f.requireMessage(t, lead, 3, 2, "owner", "sent")
	steers := f.commands.steersOf(lead)
	if len(steers) != 1 {
		t.Fatalf("SendMessage queued %d Steer commands, want one.", len(steers))
	}
	wantSteer := &linkv1.Steer{
		AgentId: lead.agent, StartId: lead.start, Turn: 2, Item: 3, Text: "Also update the notes.", SteerOnly: true,
	}
	if !proto.Equal(steers[0].steer, wantSteer) || steers[0].ttl != 2*time.Minute {
		t.Fatal("SendMessage must queue the exact steering-only command for turn 2 and item 3 with a two-minute lifetime.")
	}
	if prompts := f.agentCommands(t, lead, link.CommandPrompt); len(prompts) != 1 {
		t.Errorf("The lead has %d prompts, want only the one that began turn 2.", len(prompts))
	}

	f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
	f.requireMessage(t, lead, 3, 2, "owner", "steered")
	f.requireAgent(t, lead, "working", 2)
	f.requireWaiting(t, lead)

	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "idle", 0)
}

// TestSteerIdlePromptBeganOnItsReceipt checks Delivery receipt rule 5 for a message that the server
// sends to an idle lead as the Prompt of its own turn, with no waiting row. It reads as sent until
// the machine reports that it began its turn, and then as begun. A repeated receipt makes no new
// revision of the thread. A late report that names a steered message changes nothing, and no report
// changes the running turn.
func TestSteerIdlePromptBeganOnItsReceipt(t *testing.T) {
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	f.requireMessage(t, lead, 2, 2, "owner", "sent")
	f.requireWaiting(t, lead)

	f.delivered(t, lead, 2, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	f.requireMessage(t, lead, 2, 2, "owner", "began_turn")
	f.requireAgent(t, lead, "working", 2)
	revisions := func() string {
		return storetest.Scalar[string](t, f.observer, `
SELECT a.thread_revision || ' ' || i.revision FROM agents a JOIN thread_items i ON i.agent_id = a.id AND i.number = 2 WHERE a.id = $1`, lead.agent)
	}
	before := revisions()
	f.delivered(t, lead, 2, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	if after := revisions(); after != before {
		t.Errorf("A repeated receipt changed the revisions of the thread and the message from %s to %s.", before, after)
	}

	f.send(t, lead, "Also update the notes.", 2, 3)
	f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
	f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	f.requireMessage(t, lead, 3, 2, "owner", "steered")
	f.requireAgent(t, lead, "working", 2)
}

// TestSteerOwnTurnReceiptIsNarrow checks the items that a receipt without a waiting row may mark as
// begun: only a message of the reporting start that the server supplied as the opening of its own
// turn, whose delivery is unresolved (finding 2 of the second review of x6).
func TestSteerOwnTurnReceiptIsNarrow(t *testing.T) {
	began := linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN
	t.Run("an item of an earlier start", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		// The item stays from a start that the current one replaced, as the unanswered opening
		// item of a start that ended does.
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE thread_items SET start_id = $3 WHERE agent_id = $1 AND number = $2", lead.agent, 2, recordsID(t))
			return err
		})
		f.delivered(t, lead, 2, began)
		if got := storetest.Scalar[string](t, f.observer, "SELECT delivery FROM thread_items WHERE agent_id = $1 AND number = 2", lead.agent); got != "sent" {
			t.Errorf("A receipt of the current start marked the item of an earlier start as %s, want sent.", got)
		}
	})
	t.Run("an item typed in the terminal", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		// The owner's prompt in an interactive agent's terminal carries the program's turn
		// identifier (output.go).
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE thread_items SET terminal_turn_id = 'p1' WHERE agent_id = $1 AND number = $2", lead.agent, 2)
			return err
		})
		f.delivered(t, lead, 2, began)
		f.requireMessage(t, lead, 2, 2, "owner", "sent")
	})
	t.Run("a failed Prompt and a late receipt", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != 1 {
			t.Fatalf("The lead has %d prompts, want one.", len(prompts))
		}
		settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: lead.machine, Outcome: link.OutcomeFailed, Command: prompts[0]})
		f.requireMessage(t, lead, 2, 2, "owner", "not_delivered")
		if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND turn = 2 AND kind = 'note')", lead.agent) {
			t.Error("The failed Prompt has no note that its message did not reach the agent.")
		}
		f.delivered(t, lead, 2, began)
		f.requireMessage(t, lead, 2, 2, "owner", "not_delivered")
	})
	t.Run("a Prompt cancelled before its first write", func(t *testing.T) {
		// The runner ends a cancelled turn whose prompt it has not written at once, and the Prompt
		// fails afterwards (finding M1 of the review of w9-paired). The message is not delivered,
		// although the cancellation already closed its turn. The note and the next turn stay with the
		// cancellation's end, and a settled message never changes.
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != 1 {
			t.Fatalf("The lead has %d prompts, want one.", len(prompts))
		}
		f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		f.requireAgent(t, lead, "idle", 0)
		notes := func() int64 {
			return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND kind = 'note'", lead.agent)
		}
		before := notes()
		settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: lead.machine, Outcome: link.OutcomeFailed, Command: prompts[0]})
		f.requireMessage(t, lead, 2, 2, "owner", "not_delivered")
		f.requireAgent(t, lead, "idle", 0)
		if after := notes(); after != before {
			t.Errorf("The failed Prompt of a closed turn added %d notes, want none.", after-before)
		}
		f.delivered(t, lead, 2, began)
		f.requireMessage(t, lead, 2, 2, "owner", "not_delivered")
	})
	t.Run("a failed Prompt of a closed turn leaves a settled message", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != 1 {
			t.Fatalf("The lead has %d prompts, want one.", len(prompts))
		}
		f.delivered(t, lead, 2, began)
		f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: lead.machine, Outcome: link.OutcomeFailed, Command: prompts[0]})
		f.requireMessage(t, lead, 2, 2, "owner", "began_turn")
	})
}

// TestSteerWaitingMessagesBeginTurns checks that messages left when a turn ends, also a cancelled
// one, begin the next turns in the order of their items, and that the lead is never idle meanwhile.
func TestSteerWaitingMessagesBeginTurns(t *testing.T) {
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	f.send(t, lead, "First follow-up.", 2, 3)
	f.send(t, lead, "Second follow-up.", 2, 4)

	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	f.requireNote(t, lead, 5, 2, 5, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED)
	f.requireAgent(t, lead, "working", 3)
	f.requireMessage(t, lead, 3, 3, "owner", "sent")
	f.requireMessage(t, lead, 4, 2, "owner", "sent")
	f.requireWaiting(t, lead, 3, 4)

	f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	f.requireMessage(t, lead, 3, 3, "owner", "began_turn")
	f.requireAgent(t, lead, "working", 3)

	f.turnEnd(t, lead, lead.run, 3, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "working", 4)
	f.requireMessage(t, lead, 4, 4, "owner", "sent")
	f.delivered(t, lead, 4, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	f.turnEnd(t, lead, lead.run, 4, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "idle", 0)
	f.requireWaiting(t, lead)

	reply := f.send(t, lead, "Next task.", 0, 0)
	if reply.GetTurn() != reply.GetItem() || reply.GetTurn() <= 4 {
		t.Errorf("A message to the idle lead replied turn %d item %d, want a new turn at its own item.", reply.GetTurn(), reply.GetItem())
	}
}

// TestSteerWaitingLimit checks that a ninth message without MessageDelivered is refused.
func TestSteerWaitingLimit(t *testing.T) {
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	for i := range maxWaitingMessages {
		f.send(t, lead, "Follow-up.", 2, uint64(3+i))
	}
	before := f.observe(t, lead)
	_, err := callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: "One more."}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, steerWaitingRefusal)
	f.requireNoAction(t, lead, before)

	f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
	f.send(t, lead, "One more.", 2, 11)
}

// TestSteerOutcomes checks delivery through Steer and the transfer of ownership to Prompt.
func TestSteerOutcomes(t *testing.T) {
	notDelivered := webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED

	// Rule 13 of the interactive parity design: a steering message that the machine did not
	// deliver stays queued, and the end of the running turn sends it as a prompt.
	for _, outcome := range []link.SettlementOutcome{link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported} {
		t.Run("UndeliveredStaysQueued/"+string(outcome), func(t *testing.T) {
			f := newSteerFixture(t)
			lead := f.idleLead(t, f.connected)
			f.send(t, lead, "Start the work.", 2, 2)
			f.send(t, lead, "Follow-up.", 2, 3)
			f.settleSteer(t, lead, 0, outcome)
			f.requireMessage(t, lead, 3, 2, "owner", "sent")
			f.requireAgent(t, lead, "working", 2)
			f.requireWaiting(t, lead, 3)
			f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.requireAgent(t, lead, "working", 3)
			prompts := f.agentCommands(t, lead, link.CommandPrompt)
			if len(prompts) != 2 || prompts[1].GetPrompt().GetTurn() != 3 || prompts[1].GetPrompt().GetText() != "Follow-up." {
				t.Fatal("The end of the turn did not send the undelivered steering message as a prompt.")
			}
		})
	}

	t.Run("UndeliveredToAnIdleAgentIsPrompted", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		f.send(t, lead, "Follow-up.", 2, 3)
		// The turn ended without a prompt of the message, as when a change of run mode held it.
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET state = 'idle', active_turn = NULL WHERE id = $1", lead.agent)
			return err
		})
		f.settleSteer(t, lead, 0, link.OutcomeUnsupported)
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != 2 || prompts[1].GetPrompt().GetTurn() != 3 {
			t.Fatal("An idle agent did not get the undelivered steering message as a prompt.")
		}
		f.requireAgent(t, lead, "working", 3)
	})

	for _, test := range []struct {
		name    string
		outcome link.SettlementOutcome
	}{
		{"ExpiredOwnTurnBecomesIdle", link.OutcomeExpired},
		{"TimedOutOwnTurnFails", link.OutcomeTimedOut},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newSteerFixture(t)
			lead := f.idleLead(t, f.connected)
			f.send(t, lead, "Start the work.", 2, 2)
			f.send(t, lead, "Follow-up.", 2, 3)
			f.requireAgent(t, lead, "working", 2)
			f.requireMessage(t, lead, 3, 2, "owner", "sent")
			f.requireWaiting(t, lead, 3)

			f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.requireAgent(t, lead, "working", 3)
			f.requireMessage(t, lead, 3, 3, "owner", "sent")
			f.requireWaiting(t, lead, 3)
			prompts, ids := f.agentCommandIDs(t, lead, link.CommandPrompt)
			wantPrompt := &linkv1.Prompt{
				AgentId: lead.agent, StartId: lead.start, Turn: 3, Text: "Follow-up.", DispatchOrder: 4,
			}
			if len(prompts) != 2 || !proto.Equal(prompts[1].GetPrompt(), wantPrompt) {
				t.Fatal("TurnEnded must queue the exact Prompt for item 3 at thread revision 4.")
			}

			before := f.observe(t, lead)
			f.settleSteer(t, lead, 0, test.outcome)
			f.requireNoAction(t, lead, before)
			f.requireWaiting(t, lead, 3)

			prompt := prompts[1]
			prompt.Id, prompt.Attempt = ids[1], 1
			settleAgentDouble(t, f.leadReportsFixture, link.Settlement{
				MachineID: lead.machine, Command: prompt, Outcome: test.outcome,
			})
			f.requireMessage(t, lead, 3, 3, "owner", "not_delivered")
			f.requireNote(t, lead, 4, 3, 6, notDelivered)
			f.requireWaiting(t, lead)
			f.requireLastTurn(t, lead, 3)
			if test.outcome == link.OutcomeExpired {
				f.requireAgent(t, lead, "idle", 0)
				requireSettlementIntent(t, f.leadReportsFixture, lead, false)
				return
			}
			if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'failed' AND active_turn IS NULL AND failure_reason = 'machine_did_not_answer'
FROM agents WHERE id = $1`, lead.agent) {
				t.Error("The timed-out Prompt must fail the lead with machine did not answer and clear its active turn.")
			}
			f.requireNote(t, lead, 5, 3, 7, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
			requireSettlementIntent(t, f.leadReportsFixture, lead, true)
		})
	}

	t.Run("DoneAndInterruptedChangeNothing", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		f.send(t, lead, "Follow-up.", 2, 3)
		before := f.snapshot(t, lead)
		f.settleSteer(t, lead, 0, link.OutcomeDone)
		f.settleSteer(t, lead, 0, link.OutcomeInterrupted)
		f.requireSnapshot(t, lead, before)
		f.requireWaiting(t, lead, 3)
	})

	t.Run("WithheldReport", func(t *testing.T) {
		f := newSteerFixture(t)
		lead := f.idleLead(t, f.connected)
		f.send(t, lead, "Start the work.", 2, 2)
		f.send(t, lead, "Follow-up.", 2, 3)
		f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD)
		f.requireMessage(t, lead, 3, 2, "owner", "not_delivered")
		f.requireNote(t, lead, 4, 2, 5, notDelivered)
		// A later outcome of the same Steer finds no waiting message and adds nothing.
		before := f.snapshot(t, lead)
		f.settleSteer(t, lead, 0, link.OutcomeFailed)
		f.requireSnapshot(t, lead, before)
	})
}

// TestDeliverMessageOrigins checks the Go function that sprint 7 calls for messages of agents and notices.
func TestDeliverMessageOrigins(t *testing.T) {
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	worker := recordsID(t)
	var delivered DeliveredMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		delivered, err = f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent,
			MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE, AgentID: worker}, "Builder 1 finished its turn.")
		return err
	})
	if delivered != (DeliveredMessage{Turn: 2, Item: 2}) {
		t.Errorf("DeliverMessage to the idle lead returned %+v, want turn 2 at item 2.", delivered)
	}
	f.requireMessage(t, lead, 2, 2, "notice", "sent")
	if !storetest.Scalar[bool](t, f.observer, `
SELECT origin_agent_id = $2 AND start_id = $3 FROM thread_items WHERE agent_id = $1 AND number = 2`, lead.agent, worker, lead.start) {
		t.Error("The notice did not keep the worker it is about and the start it was sent to.")
	}

	for _, origin := range []MessageOrigin{
		{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_UNSPECIFIED},
		{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT},
		{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER, AgentID: worker},
	} {
		before := f.snapshot(t, lead)
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, origin, "Text."); err != errMessageInvalid {
				t.Errorf("DeliverMessage with origin %v returned %v, want the invalid message error.", origin.Kind, err)
			}
			return nil
		})
		f.requireSnapshot(t, lead, before)
	}
}

type steerFixture struct {
	*actionsFixture
	commands *steerCommandsDouble
}

func newSteerFixture(t *testing.T) *steerFixture {
	t.Helper()
	f := newActionsFixture(t)
	commands := &steerCommandsDouble{actionCommandsDouble: f.commands}
	f.service.commands = commands
	return &steerFixture{actionsFixture: f, commands: commands}
}

// send calls SendMessage and checks the reply when item is not zero.
func (f *steerFixture) send(t *testing.T, lead reportLead, text string, turn, item uint64) *webv1.SendMessageResponse {
	t.Helper()
	reply, err := callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: text}, actionKey(t))
	requireActionReply(t, err)
	if item != 0 && (reply.GetTurn() != turn || reply.GetItem() != item) {
		t.Fatalf("SendMessage replied turn %d item %d, want turn %d item %d.", reply.GetTurn(), reply.GetItem(), turn, item)
	}
	return reply
}

func (f *steerFixture) delivered(t *testing.T, lead reportLead, item uint64, outcome linkv1.MessageDeliveryOutcome) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyMessageDelivered(ctx, tx, lead.machine, &linkv1.MessageDelivered{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, Item: item, Outcome: outcome,
		})
	})
}

// settleSteer settles the Steer at the index among the lead's recorded Steer commands.
func (f *steerFixture) settleSteer(t *testing.T, lead reportLead, index int, outcome link.SettlementOutcome) {
	t.Helper()
	steers := f.commands.steersOf(lead)
	if index >= len(steers) {
		t.Fatal("The fixture has no Steer command to settle.")
	}
	settleAgentDouble(t, f.leadReportsFixture, link.Settlement{
		MachineID: lead.machine, Outcome: outcome,
		Command: &linkv1.Command{Id: steers[index].id, Attempt: 1, Action: &linkv1.Command_Steer{Steer: steers[index].steer}},
	})
}

func (f *steerFixture) requireAgent(t *testing.T, lead reportLead, state string, active int64) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = $2 AND coalesce(active_turn, 0) = $3 AND failure_reason IS NULL FROM agents WHERE id = $1`,
		lead.agent, state, active) {
		t.Errorf("The lead is not %s with active turn %d.", state, active)
	}
}

func (f *steerFixture) requireMessage(t *testing.T, lead reportLead, item, turn int64, origin, delivery string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND turn = $3 AND kind = 'user'
    AND origin = $4 AND delivery = $5 AND start_id = $6)`, lead.agent, item, turn, origin, delivery, lead.start) {
		t.Errorf("Message %d is not in turn %d with origin %s and delivery %s.", item, turn, origin, delivery)
	}
}

func (f *steerFixture) requireWaiting(t *testing.T, lead reportLead, items ...int64) {
	t.Helper()
	got := storetest.Rows[int64](t, f.observer, "SELECT item FROM agent_waiting_messages WHERE agent_id = $1 ORDER BY item", lead.agent)
	if len(got) != len(items) {
		t.Errorf("The waiting messages are %v, want %v.", got, items)
		return
	}
	for i := range got {
		if got[i] != items[i] {
			t.Errorf("The waiting messages are %v, want %v.", got, items)
			return
		}
	}
}

type recordedSteer struct {
	id    string
	steer *linkv1.Steer
	ttl   time.Duration
}

// steerCommandsDouble records Steer commands and leaves every other command to the action double.
type steerCommandsDouble struct {
	*actionCommandsDouble
	steerMu sync.Mutex
	steers  []recordedSteer
}

func (d *steerCommandsDouble) EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, command *linkv1.Command, ttl time.Duration) (string, error) {
	steer := command.GetSteer()
	if steer == nil {
		return d.actionCommandsDouble.EnqueueCommand(ctx, tx, machineID, command, ttl)
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	d.steerMu.Lock()
	defer d.steerMu.Unlock()
	d.steers = append(d.steers, recordedSteer{id: id, steer: proto.CloneOf(steer), ttl: ttl})
	return id, nil
}

func (d *steerCommandsDouble) steersOf(lead reportLead) []recordedSteer {
	d.steerMu.Lock()
	defer d.steerMu.Unlock()
	var found []recordedSteer
	for _, recorded := range d.steers {
		if recorded.steer.GetAgentId() == lead.agent {
			found = append(found, recorded)
		}
	}
	return found
}

func TestUndeliveredDirectMessageNotifiesSenderOnce(t *testing.T) {
	f := newSteerFixture(t)
	recipient := f.idleLead(t, f.connected)
	sender := f.idleLead(t, f.connected)
	f.send(t, recipient, "Begin.", 2, 2)
	f.apply(t, recipient.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := f.service.DeliverMessage(ctx, tx, recipient.machine, recipient.agent, MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: sender.agent}, "Check the page.")
		if err != nil {
			return err
		}
		for range 2 {
			if err := withholdWaitingMessages(ctx, tx, recipient.agent); err != nil {
				return err
			}
		}
		return nil
	})
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1 AND worker_id=$2", sender.agent, recipient.agent); n != 1 {
		t.Fatalf("got %d notices", n)
	}
}
