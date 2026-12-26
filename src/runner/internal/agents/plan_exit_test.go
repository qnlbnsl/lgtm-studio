package agents

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of a Claude Code agent at the level Read only, whose mode is the plan mode. Its report
// was lost when the runner refused ExitPlanMode with the option that ends the turn (2026-12-25).

// planSessionParams are the parameters of a session, with the tools that it withholds.
func planSessionParams(t *testing.T, directory string, withheld ...any) acpFields {
	t.Helper()
	data, err := json.Marshal(acpNewSessionParams(directory, false))
	if err != nil {
		t.Fatal(err)
	}
	var params acpFields
	if err := json.Unmarshal(data, &params); err != nil {
		t.Fatal(err)
	}
	if len(withheld) != 0 {
		options := params["_meta"].(map[string]any)["claudeCode"].(map[string]any)["options"].(map[string]any)
		options["disallowedTools"] = withheld
	}
	return params
}

// A start at Read only offers no tool that leaves the plan mode, in a new and in a resumed session,
// and a start at a higher level keeps Claude Code's own plan mode.
func TestReadOnlyClaudeStartHasNoPlanTools(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name     string
		level    linkv1.PermissionLevel
		mode     string
		resumed  bool
		withheld []any
	}{
		{"read only", linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, "plan", false, []any{"ExitPlanMode", "EnterPlanMode"}},
		{"read only, resumed", linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, "plan", true, []any{"ExitPlanMode", "EnterPlanMode"}},
		{"automatic review", linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, "auto", false, nil},
		{"raised and resumed", linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, "auto", true, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newRunnerFixture(t, build, 1)
			dir := f.repo(t, "lead")
			physical, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			params := planSessionParams(t, physical, tc.withheld...)
			if folder := f.runner.agentAttachments(runnerAgent); folder != "" {
				params["additionalDirectories"] = []any{folder}
			}
			command, turn := runnerStartCommand(runnerAgent, runnerStart, dir, nil), uint64(1)
			opened := acpFields{"sessionId": acpFixtureSession, "configOptions": acpFixtureConfig("default", "local", "medium")}
			script := acpScript{}.initialize().expect("session/new", params).reply(opened)
			if tc.resumed {
				command, turn = runnerResumeCommand(dir), resumeOpening
				params["sessionId"] = acpFixtureSession
				script = acpResumeScript(acpFields{"sessionCapabilities": acpFields{"resume": acpFields{}}}).
					expect(acpResumeMethod, params).reply(opened)
			}
			command.GetStartAgent().PermissionLevel = tc.level
			report := runnerCleanReport(dir)
			report.Mode = tc.mode
			f.scriptReported(t, runnerStart, script.config("mode", tc.mode, acpFixtureConfig(tc.mode, "local", "medium")).
				turn(command.GetStartAgent().GetGoal()).startReport(acpFixtureSession, report).
				frame(runnerText("The report.")).reply(acpFields{"stopReason": "end_turn"}).wait("stay"))
			f.admit(t, command, nil).require(t, runnerDone)
			f.turnEnded(t, runnerStart, turn, runnerFinished)
			if text := runnerTurnText(f.reports.snapshot(), turn); text != "The report." {
				t.Fatalf("the turn's answer was %q", text)
			}
		})
	}
}

// A session that was lowered to Read only still has ExitPlanMode. The runner never allows it, and it
// refuses with the outcome cancelled, which refuses the call and lets the turn go on to its report.
// The option reject would end the turn as cancelled.
func TestPlanExitAfterLoweringKeepsTheTurn(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	config := func(mode string) acpFields { return acpConfigResult(acpFixtureConfig(mode, "local", "medium")) }
	exit := func(id int) acpFields {
		return acpFields{"id": id, "method": "session/request_permission", "params": acpFields{
			"sessionId": acpFixtureSession,
			"toolCall":  acpFields{"toolCallId": "exit", "title": "Ready to code?", "kind": "switch_mode", "rawInput": acpFields{"plan": "The report."}},
			"options": []acpFields{acpPermissionOption("exit-plan-auto", "allow_always"), acpPermissionOption("exit-plan-bypass", "allow_always"),
				acpPermissionOption("exit-plan-default", "allow_once"), acpPermissionOption("reject", "reject_once")},
		}}
	}
	script := acpAutoScript().turn(acpFixtureGoal).
		// The owner declines the first request, and the level is lowered while the second one waits.
		frame(exit(41)).permissionReply("reject").
		frame(exit(42)).
		expect(acpSetConfigMethod, acpSelection("mode", "plan")).reply(config("plan")).
		permissionReply("").
		// The runner refuses a request at Read only by itself.
		frame(exit(43)).permissionReply("").
		promptReply(acpFields{"stopReason": "end_turn"})
	f := build.start(t, script)
	session := f.autoSession(t)
	asked := make(chan uint64, 4)
	session.requests.beginTurn(requestTurn{agent: "fixture-agent", start: "fixture-start", run: "fixture-run", number: 1,
		emit: func(_ context.Context, event *linkv1.Event) error {
			asked <- event.GetRequestAsked().GetRequest()
			return nil
		}})
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(new(outputEventRecorder)))
	next := func() uint64 {
		t.Helper()
		select {
		case number := <-asked:
			return number
		case <-time.After(5 * time.Second):
			t.Fatal("the runner reported no request")
			return 0
		}
	}
	choose := func(number uint64, choice uint32) bool {
		t.Helper()
		answered, err := session.answerRequest(f.ctx, &linkv1.AnswerRequest{AgentId: "fixture-agent", StartId: "fixture-start",
			Request: number, Answer: &linkv1.AnswerRequest_Choice{Choice: choice}})
		if err != nil {
			t.Fatalf("the answer could not be written: %v", err)
		}
		return answered
	}

	if !choose(next(), 3) {
		t.Fatal("the owner could not decline to leave the plan mode")
	}
	f.requirePermissionReply(t, "41", "reject")
	waiting := next()
	if !session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY) {
		t.Fatal("the lowering was not confirmed")
	}
	if choose(waiting, 0) {
		t.Fatal("a choice above the lowered level was taken")
	}
	f.requirePermissionReply(t, "42", "")
	f.requirePermissionReply(t, "43", "")
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if len(asked) != 0 {
		t.Fatal("the owner was asked for a mode above Read only")
	}
}
