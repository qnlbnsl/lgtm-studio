package runner

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestACPOpeningGoalReceipt checks finding 1 of the second review of x6: the goal that an ACP start
// writes began its opening turn, and the runner reports that receipt once, after the numbered
// AgentStarted and before the opening turn's output, as it does for a Prompt (announceMessage).
func TestACPOpeningGoalReceipt(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	requireReceipt := func(t *testing.T, rows []*linkv1.Event, item uint64) {
		t.Helper()
		started, output := -1, -1
		var receipts []int
		for i, row := range rows {
			switch {
			case row.GetAgentStarted() != nil && started < 0:
				started = i
			case row.GetMessageDelivered().GetItem() == item:
				if row.GetMessageDelivered().GetOutcome() != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
					t.Fatalf("The opening item %d was reported as %v, want began_turn.", item, row.GetMessageDelivered().GetOutcome())
				}
				receipts = append(receipts, i)
			case row.GetThreadOutput().GetTurn() == item && output < 0:
				output = i
			}
		}
		if len(receipts) != 1 || started < 0 || output < 0 || receipts[0] < started || receipts[0] > output {
			t.Fatalf("The start was reported at %d, the opening turn's output at %d and the goal's receipts at %v, want one receipt between them.",
				started, output, receipts)
		}
	}

	t.Run("a fresh goal", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpAutoScript().turn(runnerGoal).
			startReport(acpFixtureSession, runnerCleanReport(dir)).frame(runnerText("First turn.")).
			reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
		f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, 1, runnerFinished)
		requireReceipt(t, f.reports.snapshot(), 1)
	})

	t.Run("a resume with a goal", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		opened := acpFields{"configOptions": acpFixtureConfig("default", "local", "medium")}
		f.scriptReported(t, runnerStart, acpResumeScript(acpFields{
			"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}},
		}).expect(acpResumeMethod, nil).reply(opened).
			config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
			turn(resumeMessage).startReport(acpFixtureSession, runnerCleanReport(dir)).
			frame(runnerText("Resumed answer.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
		f.admit(t, runnerResumeCommand(dir), nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, resumeOpening, runnerFinished)
		requireReceipt(t, f.reports.snapshot(), resumeOpening)
	})
}

// TestACPIdlePromptReceipt checks that a Prompt to an idle ACP agent, which the server sends with no
// dispatch order and no waiting row (a message of the owner, a notice to an idle lead, a try of the
// usage watch), reports that it began its turn once the runner wrote it, before the turn's output.
// Since the merge of x6 on 2026-12-05 the server marks such a message as begun only on that receipt
// (settleOwnTurnMessage), so without it the message read as sent for ever.
func TestACPIdlePromptReceipt(t *testing.T) {
	t.Parallel()
	f := newRunnerFixture(t, buildACPFixture(t), 1)
	dir := f.repo(t, "lead")
	f.scriptReported(t, runnerStart, acpAutoScript().turn(runnerGoal).
		startReport(acpFixtureSession, runnerCleanReport(dir)).frame(runnerText("First turn.")).
		reply(acpFields{"stopReason": "end_turn"}).
		turn(runnerNext).startReport(acpFixtureSession, runnerCleanReport(dir)).frame(runnerText("Second turn.")).
		reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
	f.turnEnded(t, runnerStart, 1, runnerFinished)
	f.prompt(t, runnerStart, 2, runnerNext).require(t, runnerDone)
	f.turnEnded(t, runnerStart, 2, runnerFinished)
	output := -1
	var receipts []int
	for i, row := range f.reports.snapshot() {
		switch {
		case row.GetMessageDelivered().GetItem() == 2:
			if row.GetMessageDelivered().GetOutcome() != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
				t.Fatalf("The idle Prompt's item was reported as %v, want began_turn.", row.GetMessageDelivered().GetOutcome())
			}
			receipts = append(receipts, i)
		case row.GetThreadOutput().GetTurn() == 2 && output < 0:
			output = i
		}
	}
	if len(receipts) != 1 || output < 0 || receipts[0] > output {
		t.Fatalf("The second turn's output was reported at %d and the idle Prompt's receipts at %v, want one receipt before it.",
			output, receipts)
	}
}
