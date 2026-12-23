package linktest

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// C8-1, item 2. The pinned Codex adapter advertises steering under _meta.steering.supported, and
// offers _session/steering with the option idleBehavior. A message to a working Codex lead steers
// its running turn. A Codex adapter that does not advertise steering keeps the held-message rule:
// the message waits for the end of the turn and begins the next turn.
//
// Each case starts a server, a runner and the stand-in, and waits for no limit of the product.
func TestSprintEightCodexSteering(t *testing.T) {
	t.Parallel()
	t.Run("RunningTurn", parallel(testSprintEightCodexSteered))
	t.Run("WithoutSteering", parallel(testSprintEightCodexHeld))
}

func testSprintEightCodexSteered(t *testing.T) {
	const goal, message = "sprint eight codex steering goal", "sprint eight codex steering message"
	f := newSprintEightFixture(t)
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{
			sevenText("first part"), sevenMark("first-written"), sevenSteered(1), sevenEcho("heard: "), sevenText(" done"),
		}}
		return config
	}
	lead, start := f.createCodexLead(t, goal)
	f.waitMarker(t, start, "first-written")
	f.workingOn(t, lead, 1)

	reply, err := f.message(t, lead, message)
	if err != nil || reply.GetTurn() != 1 {
		t.Fatalf("A message to the working Codex lead did not join its running turn (%s).", connect.CodeOf(err))
	}
	f.waitThread(t, lead, "the Codex answer that heard the steered message", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(1, "heard: "+message)) != nil
	})
	f.idle(t, lead)

	journal := f.journal(t, start)
	steers := sprintSixCalls(journal, "_session/steering")
	if len(steers) != 1 || steers[0].text(t) != message || steers[0].params(t).Meta.Steering.IdleBehavior != "promptRequired" {
		t.Fatal("The message did not reach the Codex stand-in once through the steering method with idleBehavior promptRequired.")
	}
	if prompts := sprintSixCalls(journal, "session/prompt"); len(prompts) != 1 || goalPart(prompts[0].text(t)) != goal {
		t.Fatal("The steered message was also written as a prompt.")
	}
	items := f.thread(t, lead)
	sent := sprintSixItem(items, sprintSixUser(message))
	if sent == nil || sent.GetTurn() != 1 || sent.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED {
		t.Fatal("The thread did not show the message as steered inside the running Codex turn.")
	}
	if f.turnsEnded(lead, 1) != 1 || slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return item.GetTurn() != 1 }) {
		t.Fatal("The steered message began another turn, or the turn did not end once.")
	}
}

func testSprintEightCodexHeld(t *testing.T) {
	const goal, message = "sprint eight codex held goal", "sprint eight codex held message"
	f := newSprintEightFixture(t)
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Steering = false
		config.Turns = [][]sprintSevenAction{{sevenText("first part"), sevenMark("first-written"), sevenWait("finish")}}
		return config
	}
	lead, start := f.createCodexLead(t, goal)
	f.waitMarker(t, start, "first-written")
	f.workingOn(t, lead, 1)

	if _, err := f.message(t, lead, message); err != nil {
		t.Fatalf("A message to the working Codex lead was refused (%s).", connect.CodeOf(err))
	}
	// The runner holds the message: the stand-in's turn waits for its marker, and the stand-in
	// refuses a steering call because it advertised none.
	f.release(t, start, "finish")
	items := f.waitThread(t, lead, "the answer of the held message", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, func(item *webv1.ThreadItem) bool {
			return item.GetTurn() > 1 && sprintSixAgentText(item.GetTurn(), sprintSixAnswer+message)(item)
		}) != nil
	})
	f.idle(t, lead)

	journal := f.journal(t, start)
	if len(sprintSixCalls(journal, "_session/steering")) != 0 {
		t.Fatal("The runner called the steering method of a Codex adapter that does not advertise it.")
	}
	prompts := sprintSixCalls(journal, "session/prompt")
	if len(prompts) != 2 || prompts[1].text(t) != message {
		t.Fatal("The held message was not written as the next prompt once the turn ended.")
	}
	sent := sprintSixItem(items, sprintSixUser(message))
	if sent == nil || sent.GetTurn() == 1 || sent.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
		t.Fatal("The thread did not show the held message as the beginning of the next turn.")
	}
}
