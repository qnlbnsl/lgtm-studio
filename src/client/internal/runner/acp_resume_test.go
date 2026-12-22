package runner

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of item C6-2: a start with a saved session resumes it, and its first turn has the
// number that StartAgent.opening_turn names.

const (
	resumeMessage = "Carry on with the work."
	// resumeOpening is the item that opens the resumed start's first turn.
	resumeOpening = 7
)

// acpResumeScript answers initialize with the given capabilities.
func acpResumeScript(capabilities acpFields) acpScript {
	return acpScript{}.expect("initialize", nil).reply(acpFields{
		"protocolVersion": 1, "agentInfo": acpFields{"name": "scripted-agent", "version": "fixture"},
		"agentCapabilities": capabilities,
	})
}

func runnerResumeCommand(dir string) *linkv1.Command {
	cmd := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	start := cmd.GetStartAgent()
	session := acpFixtureSession
	start.Goal, start.ResumeSessionId, start.OpeningTurn = resumeMessage, &session, resumeOpening
	return cmd
}

func TestSprint6ResumeStart(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	config := acpFixtureConfig("default", "local", "medium")
	opened := acpFields{"configOptions": config}

	t.Run("a resume continues the saved session and numbers its first turn", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpResumeScript(acpFields{
			"loadSession": true, "sessionCapabilities": acpFields{"resume": acpFields{}},
		}).expect(acpResumeMethod, nil).reply(opened).
			config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
			turn(resumeMessage).startReport(acpFixtureSession, runnerCleanReport(dir)).
			frame(runnerText("Resumed answer.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
		f.admit(t, runnerResumeCommand(dir), nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, resumeOpening, runnerFinished)
		rows := f.reports.snapshot()
		if runnerTurnText(rows, resumeOpening) != "Resumed answer." || runnerTurnText(rows, 1) != "" {
			t.Fatal("the resumed start did not number its first turn with the opening item")
		}
		for _, row := range rows {
			if started := row.GetAgentStarted(); started != nil && started.GetSessionId() != acpFixtureSession {
				t.Fatal("the resumed start did not report the saved session")
			}
		}
		// The next prompt must name a later item than the opening one.
		f.prompt(t, runnerStart, resumeOpening, "Again.").require(t, runnerFail)
	})

	t.Run("an adapter without resume loads the session and drops the replay", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpResumeScript(acpFields{"loadSession": true}).
			expect(acpLoadMethod, nil).frame(runnerText("Replayed answer.")).reply(opened).
			config("mode", "auto", acpFixtureConfig("auto", "local", "medium")).
			turn(resumeMessage).startReport(acpFixtureSession, runnerCleanReport(dir)).
			frame(runnerText("New answer.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
		f.admit(t, runnerResumeCommand(dir), nil).require(t, runnerDone)
		f.turnEnded(t, runnerStart, resumeOpening, runnerFinished)
		if text := runnerTurnText(f.reports.snapshot(), resumeOpening); text != "New answer." {
			t.Fatalf("the loaded session passed on %q, want only the new answer", text)
		}
	})

	t.Run("an adapter that cannot find the session fails the start with session missing", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpResumeScript(acpFields{
			"sessionCapabilities": acpFields{"resume": acpFields{}},
		}).expect(acpResumeMethod, nil).failure(acpResourceNotFound).wait("stay"))
		f.admit(t, runnerResumeCommand(dir), nil).require(t, runnerFail)
		f.failedStart(t, runnerAgent, runnerStart, runnerRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING)
	})

	t.Run("an adapter that offers neither resume nor load fails the start with other", func(t *testing.T) {
		t.Parallel()
		f := newRunnerFixture(t, build, 1)
		dir := f.repo(t, "lead")
		f.scriptReported(t, runnerStart, acpResumeScript(acpFields{}).wait("stay"))
		f.admit(t, runnerResumeCommand(dir), nil).require(t, runnerFail)
		f.failedStart(t, runnerAgent, runnerStart, runnerRun, runnerOther)
	})
}
