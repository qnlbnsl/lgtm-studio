package agents

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSendNowCancelsAndPromptsBeforeWaitingMessages(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	f.send(t, lead, "An ordinary follow-up.", 2, 3)
	request := &webv1.SendMessageRequest{AgentId: lead.agent, Text: "Change direction.", SendNow: true}
	key := actionKey(t)

	before := f.observe(t, lead)
	f.commands.fail.Store(true)
	_, err := callAction(t, f.actionsFixture, f.client.SendMessage, request, key)
	f.commands.fail.Store(false)
	if err == nil {
		t.Fatal("A refused CancelTurn enqueue must roll back SendMessage.")
	}
	f.requireNoAction(t, lead, before)
	f.requireWaiting(t, lead, 3)

	reply, err := callAction(t, f.actionsFixture, f.client.SendMessage, request, key)
	requireActionReply(t, err)
	if reply.GetItem() != 4 {
		t.Fatalf("SendMessage stored item %d, want 4.", reply.GetItem())
	}
	replayed, err := callAction(t, f.actionsFixture, f.client.SendMessage, request, key)
	requireActionReply(t, err)
	if !proto.Equal(reply, replayed) {
		t.Fatal("The request key must replay the saved receipt.")
	}
	ordinary := proto.CloneOf(request)
	ordinary.SendNow = false
	_, err = callAction(t, f.actionsFixture, f.client.SendMessage, ordinary, key)
	requireActionRefusal(t, err, connect.CodeAlreadyExists, actionKeyConflict)
	f.requireAgent(t, lead, "working", 2)
	f.requireWaiting(t, lead, 3, 4)
	f.requireCancels(t, lead, 2)
	if steers := f.commands.steersOf(lead); len(steers) != 1 || !steers[0].steer.GetSteerOnly() {
		t.Error("Only the ordinary follow-up should be sent as a steering-only command.")
	}
	if len(f.agentCommands(t, lead, link.CommandPrompt)) != 1 {
		t.Error("The next Prompt must wait for TurnEnded.")
	}

	var closedTurn int64
	f.service.RegisterRequestHooks(RequestHooks{
		TurnEnded: func(_ context.Context, _ *store.Tx, _, _ string, turn int64) error {
			closedTurn = turn
			return nil
		},
	})
	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	if closedTurn != 2 {
		t.Errorf("The request closing hook saw turn %d, want 2.", closedTurn)
	}
	f.requireAgent(t, lead, "working", 4)
	f.requireWaiting(t, lead, 3, 4)
	f.requireMessage(t, lead, 4, 4, "owner", "sent")
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if len(prompts) != 2 || prompts[1].GetPrompt().GetDispatchOrder() == 0 || !proto.Equal(prompts[1].GetPrompt(), &linkv1.Prompt{
		AgentId: lead.agent, StartId: lead.start, Turn: 4, Text: request.Text, DispatchOrder: prompts[1].GetPrompt().GetDispatchOrder(),
	}) {
		t.Fatalf("The next Prompt must carry the stored priority message, got %v.", prompts)
	}
	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
	if len(f.agentCommands(t, lead, link.CommandPrompt)) != 2 {
		t.Error("Replaying TurnEnded must leave a single Prompt for the message.")
	}

	f.delivered(t, lead, 4, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	f.turnEnd(t, lead, lead.run, 4, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "working", 3)
	f.requireWaiting(t, lead, 3)
	prompts = f.agentCommands(t, lead, link.CommandPrompt)
	if len(prompts) != 3 {
		t.Fatalf("The earlier message must be sent after the override, got %d prompts.", len(prompts))
	}
	ordinaryPrompt := prompts[2].GetPrompt()
	if ordinaryPrompt.GetTurn() != 3 || ordinaryPrompt.GetText() != "An ordinary follow-up." ||
		ordinaryPrompt.GetDispatchOrder() <= prompts[1].GetPrompt().GetDispatchOrder() {
		t.Fatal("The earlier message must keep its original item and get a later dispatch order.")
	}
	f.settleSteer(t, lead, 0, link.OutcomeExpired)
	f.requireAgent(t, lead, "working", 3)
	f.delivered(t, lead, 3, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
	f.requireMessage(t, lead, 3, 3, "owner", "began_turn")
	f.requireWaiting(t, lead)
	f.turnEnd(t, lead, lead.run, 3, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "idle", 0)
}

func TestSendNowOnIdleAndWhenCancellationFails(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	reply, err := callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: "Begin a turn.", SendNow: true,
	}, actionKey(t))
	requireActionReply(t, err)
	if reply.GetTurn() != 2 || reply.GetItem() != 2 {
		t.Fatalf("Send now on an idle agent must open turn 2, got %v.", reply)
	}
	f.requireCancels(t, lead)

	reply, err = callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: "After the current turn.", SendNow: true,
	}, actionKey(t))
	requireActionReply(t, err)
	cancellations := f.agentCommands(t, lead, link.CommandCancelTurn)
	if len(cancellations) != 1 {
		t.Fatal("Send now on a working agent must store one cancellation.")
	}
	settleAgentDouble(t, f.leadReportsFixture, link.Settlement{
		MachineID: lead.machine, Command: cancellations[0], Outcome: link.OutcomeFailed,
	})
	f.requireNote(t, lead, 4, 2, 4, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED)
	f.requireAgent(t, lead, "working", 2)
	f.requireWaiting(t, lead, int64(reply.GetItem()))
	if len(f.agentCommands(t, lead, link.CommandPrompt)) != 1 || len(f.commands.steersOf(lead)) != 0 {
		t.Error("A failed cancellation must leave the message waiting for the current turn to end.")
	}
	f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireAgent(t, lead, "working", 3)
	if prompts := f.agentCommands(t, lead, link.CommandPrompt); len(prompts) != 2 || prompts[1].GetPrompt().GetText() != "After the current turn." {
		t.Error("The message must go as a new Prompt after the turn finishes.")
	}
}
