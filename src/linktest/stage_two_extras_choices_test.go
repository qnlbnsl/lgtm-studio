package linktest

import (
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestStageTwoExtrasChoices runs the paired checks E1 and E2 of the extras of a conversation
// (docs/specs/2026-12-02-conversation-extras-design.md, "Paired checks"). Each case starts a
// server, a client and the stand-in, and waits for no limit of the product. The two cases run side
// by side, and each takes about 10 to 20 seconds on a loaded host.
//
// The change of sign-in of the Subscription menu, a part of E1, is left to the paired checks of
// the sign-ins of part 6, which build it.
func TestStageTwoExtrasChoices(t *testing.T) {
	t.Parallel()
	t.Run("E1LivingAgent", parallel(testStageTwoChoicesLiving))
	t.Run("E2FinalAgent", parallel(testStageTwoChoicesFinal))
}

// E1. An idle lead gets another model and effort: the stand-in receives the model, then the
// effort, the agent shows the choice as pending and then as current, the thread holds the note
// with both labels, and the next prompt follows the change. A working lead finishes its turn
// with the old choice: the stand-in receives the change after the turn's end and before the next
// prompt. A new effort alone, as Project Settings sends it, arrives in the same way. A value that
// the stand-in refuses leaves the old values and adds the note that they did not change. The lead
// runs on the owner's own choice of an account.
func testStageTwoChoicesLiving(t *testing.T) {
	const goal = "stage two extras choices goal"
	const first, working, after, last = "stage two first message", "stage two working message", "stage two message after the turn", "stage two last message"
	f, account := newStageTwoChoicesFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id, start)
		config.Turns = [][]sprintSevenAction{
			{sevenText("the goal is read")},
			{sevenText("the first message is read")},
			{sevenMark("working"), sevenWait("go"), sevenText("the working turn ends")},
		}
		return config
	}
	lead, leadStart := f.createChosenLead(t, account, goal)
	f.idle(t, lead)

	// An idle lead gets the change at once.
	opened := len(f.journal(t, leadStart)) - 1
	f.mustSetChoices(t, lead, "fixture-model", "high")
	f.log.wait(t, sprintSixWait, "the lead's new model and effort", lead, func(agent *webv1.Agent) bool {
		return agent.GetModelId() == "fixture-model" && agent.GetEffortId() == "high" && agent.RequestedModelId == nil && agent.RequestedEffortId == nil
	})
	if !stageTwoPending(f.log.of(lead), "fixture-model", "high") {
		t.Fatal("The lead never showed the requested model and effort as pending.")
	}
	items := f.waitThread(t, lead, "the note that the model and effort changed", func(items []*webv1.ThreadItem) bool {
		return len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED)) == 1
	})
	if subject := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED)[0].GetNote().GetSubject(); subject != "Fixture model · High" {
		t.Fatalf("The note of the changed choices names %q, want both labels of the description.", subject)
	}
	if _, err := f.message(t, lead, first); err != nil {
		t.Fatalf("The message after the change was refused (%s).", connect.CodeOf(err))
	}
	f.waitThread(t, lead, "the answer to the first message", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetText() == "the first message is read" }) != nil
	})
	journal := f.journal(t, leadStart)
	idleChange := stageTwoChoices(t, journal, opened)
	prompt := stageTwoPrompt(t, journal, first)
	if len(idleChange) < 2 || !stageTwoPair(idleChange[:2], "fixture-model", "high") || prompt < idleChange[1].at {
		t.Fatalf("The stand-in received %+v and the next prompt at %d, want the model, then the effort, then the prompt.", idleChange, prompt)
	}

	// A working lead keeps the old choice until its turn ends. A new effort alone is the change of
	// Project Settings.
	f.idle(t, lead)
	if _, err := f.message(t, lead, working); err != nil {
		t.Fatalf("The working message was refused (%s).", connect.CodeOf(err))
	}
	f.waitMarker(t, leadStart, "working")
	f.mustSetChoices(t, lead, "fixture-model", "low")
	f.log.wait(t, sprintSixWait, "the working lead's pending effort", lead, func(agent *webv1.Agent) bool {
		return agent.GetRequestedEffortId() == "low" && agent.GetEffortId() == "high" && lifecycleWorking(agent)
	})
	f.release(t, leadStart, "go")
	f.log.wait(t, sprintSixWait, "the working turn to end", lead, stageTwoIdle)
	// The next message is sent as soon as the turn ended, so the server orders it after the change.
	if _, err := f.message(t, lead, after); err != nil {
		t.Fatalf("The message after the working turn was refused (%s).", connect.CodeOf(err))
	}
	f.log.wait(t, sprintSixWait, "the new effort", lead, func(agent *webv1.Agent) bool {
		return agent.GetEffortId() == "low" && agent.RequestedEffortId == nil
	})
	f.waitThread(t, lead, "the answer to the message after the turn", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetText() == sprintSixAnswer+after }) != nil
	})
	journal = f.journal(t, leadStart)
	turn := stageTwoPrompt(t, journal, working)
	ended := stageTwoSent(journal, turn)
	next := stageTwoPrompt(t, journal, after)
	changes := stageTwoChoices(t, journal, turn)
	if turn < 0 || ended < 0 || next < 0 || !stageTwoPair(changes, "fixture-model", "low") || changes[0].at < ended || changes[1].at > next {
		t.Fatalf("The stand-in received %+v, its turn ended at %d and the next prompt came at %d; want the change between them.", changes, ended, next)
	}
	items = f.waitThread(t, lead, "the note of the new effort", func(items []*webv1.ThreadItem) bool {
		return len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED)) == 2
	})
	if subject := stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED)[1].GetNote().GetSubject(); subject != "Fixture model · Low" {
		t.Fatalf("The note of the new effort names %q.", subject)
	}

	// A value that the stand-in refuses changes nothing.
	f.idle(t, lead)
	f.refuse(t, leadStart, "standard")
	before := len(f.journal(t, leadStart)) - 1
	f.mustSetChoices(t, lead, "standard", "high")
	f.waitThread(t, lead, "the note that the model and effort did not change", func(items []*webv1.ThreadItem) bool {
		return len(stageTwoNotes(items, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_NOT_CHANGED)) == 1
	})
	refused := f.log.wait(t, sprintSixWait, "the refused request to clear", lead, func(agent *webv1.Agent) bool {
		return agent.RequestedModelId == nil && agent.RequestedEffortId == nil
	})
	if refused.GetModelId() != "fixture-model" || refused.GetEffortId() != "low" {
		t.Fatalf("A refused change left the model %q and the effort %q.", refused.GetModelId(), refused.GetEffortId())
	}
	if tried := stageTwoChoices(t, f.journal(t, leadStart), before); len(tried) == 0 || tried[0].configID != "model" || tried[0].value != "standard" {
		t.Fatal("The refused model never reached the stand-in.")
	}
	if _, err := f.message(t, lead, last); err != nil {
		t.Fatalf("The message after the refusal was refused (%s).", connect.CodeOf(err))
	}
	f.waitThread(t, lead, "the answer after the refusal", func(items []*webv1.ThreadItem) bool {
		return sprintSixItem(items, func(item *webv1.ThreadItem) bool { return item.GetText() == sprintSixAnswer+last }) != nil
	})
}

// stageTwoPending reports whether a record of the agent showed the requested model and effort.
func stageTwoPending(records []*webv1.Agent, model, effort string) bool {
	for _, agent := range records {
		if agent.GetRequestedModelId() == model && agent.GetRequestedEffortId() == effort {
			return true
		}
	}
	return false
}

// E2. A stopped agent gets a new model and effort: no command is sent and no note is added, and
// the StartAgent of its resume carries them, which the stand-in receives when its session opens.
// An agent that Models assigned keeps its assignment: the server refuses a direct choice for it.
func testStageTwoChoicesFinal(t *testing.T) {
	const goal, governedGoal = "stage two extras final goal", "stage two extras governed goal"
	f, account := newStageTwoChoicesFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig { return f.config(id, start) }
	governed, _, _ := f.createLead(t, governedGoal)
	before := f.idle(t, governed)
	effort := "high"
	restBCheckError(t, f.setChoices(t, governed, "fixture-model", &effort), connect.CodeFailedPrecondition,
		"The selected agent choice is not available on this machine.")
	if after := f.log.latest(governed); after.GetModelId() != before.GetModelId() || after.RequestedModelId != nil {
		t.Fatal("A refused choice changed the agent that Models assigned.")
	}

	agent, firstStart := f.createChosenLead(t, account, goal)
	f.idle(t, agent)
	f.stopAgent(t, agent)
	f.log.wait(t, sprintSixWait, "the agent to stop", agent, lifecycleStopped)

	f.mustSetChoices(t, agent, "fixture-model", "high")
	f.log.wait(t, sprintSixWait, "the stopped agent's stored choice", agent, func(agent *webv1.Agent) bool {
		return agent.GetModelId() == "fixture-model" && agent.GetEffortId() == "high" && agent.RequestedModelId == nil
	})
	if sent := f.commands(t, "set_choices"); sent != 0 {
		t.Fatalf("The server stored %d SetChoices commands for a stopped agent, want none.", sent)
	}
	for _, kind := range []webv1.ThreadNoteKind{webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_NOT_CHANGED} {
		if notes := stageTwoNotes(f.thread(t, agent), kind); len(notes) != 0 {
			t.Fatalf("The stopped agent's thread holds the note %s.", kind)
		}
	}

	if _, err := f.resume(t, agent, nil); err != nil {
		t.Fatalf("The resume of the stopped agent was refused (%s).", connect.CodeOf(err))
	}
	var resumed string
	var start *linkv1.StartAgent
	waitFor(t, sprintSixWait, "the agent's new start", func() bool {
		resumed, start = f.startAgentOf(t, agent)
		return resumed != firstStart
	})
	if start.GetResumeSessionId() == "" || start.GetModelId() != "fixture-model" || start.GetEffortId() != "high" {
		t.Fatalf("The resume's StartAgent carries the session %q, the model %q and the effort %q.",
			start.GetResumeSessionId(), start.GetModelId(), start.GetEffortId())
	}
	f.waitMarker(t, resumed, "journal")
	waitFor(t, sprintSixWait, "the stand-in to receive the stored choice", func() bool {
		var model, effort bool
		for _, change := range stageTwoChoices(t, f.journal(t, resumed), -1) {
			model = model || (change.configID == "model" && change.value == "fixture-model")
			effort = effort || (change.configID == "effort" && change.value == "high")
		}
		return model && effort
	})
}
