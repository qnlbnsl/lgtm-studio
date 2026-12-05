package linktest

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks M1 and M2 of sprint 6: a message steers a running turn.
//
// Each case starts a server, a client and the stand-in, and waits for no limit of the product.
func TestSprintSixSteering(t *testing.T) {
	t.Run("RunningTurn", parallel(testSprintSixSteerRunningTurn))
	t.Run("AsTurnEnds", parallel(testSprintSixSteerAsTurnEnds))
	t.Run("WithoutSteering", parallel(testSprintSixHeldWithoutSteering))
}

// workingOn waits until the lead works on the given turn.
func (s *sprintSixFixture) workingOn(t *testing.T, agentID string, turn uint64) {
	t.Helper()
	s.log.wait(t, sprintSixWait, "the lead to work on its turn", agentID, func(agent *webv1.Agent) bool {
		return lifecycleWorking(agent) && agent.GetActiveTurn() == turn
	})
}

// steersSent counts the Steer commands for an agent that the server sent toward the client.
func (s *sprintSixFixture) steersSent(agentID string) int {
	s.upstream.mu.Lock()
	defer s.upstream.mu.Unlock()
	count := 0
	for _, command := range s.upstream.commands {
		if command.GetSteer().GetAgentId() == agentID {
			count++
		}
	}
	return count
}

// requireSprintSixNeverIdleBetween fails when the records show the lead idle and then working
// again, which would show the lead idle while a message waited to be written.
func requireSprintSixNeverIdleBetween(t *testing.T, records []*webv1.Agent) {
	t.Helper()
	idle := slices.IndexFunc(records, sprintFiveIdle)
	if idle >= 0 && slices.ContainsFunc(records[idle:], func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_WORKING
	}) {
		t.Fatal("The lead was shown idle while a message waited to be written.")
	}
}

// M1. The stand-in writes slowly. A message sent during the turn reaches it through the
// steering method, within the same turn. The thread shows the message inside that turn, the turn
// ends once, and the lead is idle afterwards.
func testSprintSixSteerRunningTurn(t *testing.T) {
	const goal, message = "sprint six steering goal", "sprint six steering message"
	f := newSprintSixFixture(t, lifecycleOptions{})
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Turns = [][]sprintSixAction{{
			{Text: "first part"}, {Mark: "first-written"}, {Steered: 1}, {Echo: "heard: "}, {Text: " done\U0001F600"},
		}}
		return config
	}
	lead, start, _ := f.createLead(t, goal)
	f.waitMarker(t, start, "first-written")
	f.workingOn(t, lead, 1)

	reply, err := f.message(t, lead, message)
	if err != nil || reply.GetTurn() != 1 {
		t.Fatalf("A message to the working lead did not join its running turn (%s).", connect.CodeOf(err))
	}
	f.waitThread(t, lead, "the answer that heard the steered message", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, sprintSixAgentText(1, "heard: "+message)) != nil
	})
	f.idle(t, lead)

	journal := f.journal(t, start)
	steers := sprintSixCalls(journal, "_session/steering")
	if len(steers) != 1 || steers[0].text(t) != message || steers[0].params(t).SessionID != sprintSixSession {
		t.Fatal("The message did not reach the stand-in once through the steering method of its session.")
	}
	prompts := sprintSixCalls(journal, "session/prompt")
	if len(prompts) != 1 || goalPart(prompts[0].text(t)) != goal {
		t.Fatal("The steered message was also written as a prompt.")
	}
	items := f.thread(t, lead)
	sent := sprintSixItem(items, sprintSixUser(message))
	if sent == nil || sent.GetTurn() != 1 || sent.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED ||
		sent.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER {
		t.Fatal("The thread did not show the owner's message as steered inside the running turn.")
	}
	if slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool { return item.GetTurn() != 1 }) {
		t.Fatal("The steered message began another turn.")
	}
	if f.turnsEnded(lead, 1) != 1 {
		t.Fatal("The steered turn did not end exactly once.")
	}
}

// M2. A message sent as the turn ends begins a new turn and is answered. The stand-in ends its
// turn at the moment the steering request arrives, and answers that a prompt is required.
func testSprintSixSteerAsTurnEnds(t *testing.T) {
	const goal, message = "sprint six late goal", "sprint six late message"
	f := newSprintSixFixture(t, lifecycleOptions{})
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Turns = [][]sprintSixAction{{{Text: "working on it\U0001F600"}, {Mark: "waiting"}, {EndOnSteer: true}}}
		return config
	}
	lead, start, _ := f.createLead(t, goal)
	f.waitMarker(t, start, "waiting")
	f.workingOn(t, lead, 1)
	before := len(f.log.of(lead))

	reply, err := f.message(t, lead, message)
	if err != nil || reply.GetTurn() != 1 {
		t.Fatalf("A message to the working lead did not join its running turn (%s).", connect.CodeOf(err))
	}
	items := f.waitThread(t, lead, "the answer to the late message", func(items []*webv1.ThreadItem) bool {
		sent := sprintSixItem(items, sprintSixUser(message))
		return sent != nil && sprintSixItem(items, sprintSixAgentText(sent.GetNumber(), sprintSixAnswer+message)) != nil
	})
	f.idle(t, lead)

	sent := sprintSixItem(items, sprintSixUser(message))
	if sent.GetTurn() != sent.GetNumber() || sent.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
		t.Fatal("The late message did not begin its own turn.")
	}
	journal := f.journal(t, start)
	steers := sprintSixCalls(journal, "_session/steering")
	if len(steers) != 1 || steers[0].text(t) != message || steers[0].params(t).Meta.Steering.IdleBehavior != "promptRequired" {
		t.Fatal("The runner did not steer once with the option that asks for a prompt when no turn runs.")
	}
	var prompts []string
	for _, frame := range sprintSixCalls(journal, "session/prompt") {
		prompts = append(prompts, goalPart(frame.text(t)))
	}
	if !slices.Equal(prompts, []string{goal, message}) {
		t.Fatal("The late message was lost or written twice.")
	}
	requireSprintSixPromptsAfterReplies(t, journal)
	if f.turnsEnded(lead, 1) != 1 || f.turnsEnded(lead, sent.GetNumber()) != 1 {
		t.Fatal("A turn did not end exactly once.")
	}
	requireSprintSixNeverIdleBetween(t, f.log.of(lead)[before:])
}

// M2. A stand-in without steering receives each message as the next prompt after its turn, one
// turn for each message, in their order.
func testSprintSixHeldWithoutSteering(t *testing.T) {
	const goal = "sprint six held goal"
	messages := []string{"sprint six first held message", "sprint six second held message"}
	f := newSprintSixFixture(t, lifecycleOptions{})
	f.plan = func(_ int, id string, _ *linkv1.StartAgent) sprintSixConfig {
		config := f.standIn(id)
		config.Steering = false
		config.Turns = [][]sprintSixAction{{{Text: "busy\U0001F600"}, {Mark: "busy"}, {Wait: "release"}}}
		return config
	}
	lead, start, _ := f.createLead(t, goal)
	f.waitMarker(t, start, "busy")
	f.workingOn(t, lead, 1)
	before := len(f.log.of(lead))
	for _, message := range messages {
		if reply, err := f.message(t, lead, message); err != nil || reply.GetTurn() != 1 {
			t.Fatalf("A message to the working lead did not join its running turn (%s).", connect.CodeOf(err))
		}
	}
	// Both messages reach the client while the turn still runs, so the runner holds them.
	waitFor(t, sprintSixWait, "both messages to be sent to the client", func() bool { return f.steersSent(lead) == len(messages) })
	f.release(t, start, "release")

	items := f.waitThread(t, lead, "the answers to both held messages", func(items []*webv1.ThreadItem) bool {
		for _, message := range messages {
			sent := sprintSixItem(items, sprintSixUser(message))
			if sent == nil || sprintSixItem(items, sprintSixAgentText(sent.GetNumber(), sprintSixAnswer+message)) == nil {
				return false
			}
		}
		return true
	})
	f.idle(t, lead)

	journal := f.journal(t, start)
	if sprintSixIndex(journal, "_session/steering") >= 0 {
		t.Fatal("The runner called the steering method of a harness that does not offer it.")
	}
	var prompts []string
	for _, frame := range sprintSixCalls(journal, "session/prompt") {
		prompts = append(prompts, goalPart(frame.text(t)))
	}
	if !slices.Equal(prompts, append([]string{goal}, messages...)) {
		t.Fatal("The held messages were not written once each, in order, after the turn.")
	}
	requireSprintSixPromptsAfterReplies(t, journal)
	var previous uint64
	for _, message := range messages {
		sent := sprintSixItem(items, sprintSixUser(message))
		if sent.GetTurn() != sent.GetNumber() || sent.GetNumber() <= previous ||
			sent.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN || f.turnsEnded(lead, sent.GetTurn()) != 1 {
			t.Fatal("A held message did not begin its own turn in order.")
		}
		previous = sent.GetNumber()
	}
	requireSprintSixNeverIdleBetween(t, f.log.of(lead)[before:])
}

// requireSprintSixPromptsAfterReplies checks that each prompt reached the stand-in only after its
// reply to the previous prompt left, so a runner that writes a held message ahead of the turn's
// end fails.
func requireSprintSixPromptsAfterReplies(t *testing.T, journal []sprintSixFrame) {
	t.Helper()
	var previous json.RawMessage
	for index, frame := range journal {
		if frame.Method != "session/prompt" {
			continue
		}
		if previous != nil && !slices.ContainsFunc(journal[:index], func(earlier sprintSixFrame) bool {
			return earlier.Sent && bytes.Equal(earlier.ID, previous)
		}) {
			t.Fatalf("The prompt %q reached the stand-in before its reply to the previous prompt.", frame.text(t))
		}
		previous = frame.ID
	}
}
