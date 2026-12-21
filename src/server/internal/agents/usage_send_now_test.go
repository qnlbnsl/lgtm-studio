package agents

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestSendNowLeadsTheUsageQueueAfterReset(t *testing.T) {
	t.Parallel()
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f.actionsFixture, lead)
	ordinary := sendOwnerMessage(t, f.actionsFixture, lead, "An older queued message.")
	priority := func(text string) *webv1.SendMessageResponse {
		t.Helper()
		reply, err := callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{
			AgentId: lead.agent, Text: text, SendNow: true,
		}, actionKey(t))
		requireActionReply(t, err)
		return reply
	}
	first := priority("First priority message.")
	second := priority("Second priority message.")
	sweepNow(t, f.actionsFixture)
	if prompts := promptsOf(t, f.actionsFixture, lead); len(prompts) != 0 {
		t.Fatal("Send now must wait for the account's reset.")
	}
	resetHold(t, f.actionsFixture, lead, slot)
	sweepNow(t, f.actionsFixture)
	for index, want := range []uint64{first.GetItem(), second.GetItem(), ordinary.GetItem()} {
		prompts := promptsOf(t, f.actionsFixture, lead)
		if len(prompts) != index+1 || prompts[index].GetTurn() != want {
			t.Fatalf("Prompt %d after reset must be message %d, got %v.", index+1, want, prompts)
		}
		f.delivered(t, lead, want, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
		f.turnEnd(t, lead, lead.run, want, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	}
}
