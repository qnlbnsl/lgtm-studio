package agents

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"testing"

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
		options["disallowedTools"] = append([]any{"Agent", "Task", "Workflow", "TeamCreate", "SendMessage"}, withheld...)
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

// planExitFixture is a Claude Code session at Automatic review in a running turn, whose level the
// test lowers while the session asks to leave the plan mode.
type planExitFixture struct {
	acpFixture
	session  *acpSession
	asked    chan uint64
	recorded *outputEventRecorder
	terminal <-chan linkv1.TurnOutcome
}

// planExitRequest is Claude Code's request to leave the plan mode, with the choices of the pinned adapter.
func planExitRequest(id int) acpFields {
	return acpFields{"id": id, "method": "session/request_permission", "params": acpFields{
		"sessionId": acpFixtureSession,
		"toolCall":  acpFields{"toolCallId": "exit", "title": "Ready to code?", "kind": "switch_mode", "rawInput": acpFields{"plan": "The report."}},
		"options": []acpFields{acpPermissionOption("exit-plan-auto", "allow_always"), acpPermissionOption("exit-plan-bypass", "allow_always"),
			acpPermissionOption("exit-plan-default", "allow_once"), acpPermissionOption("reject", "reject_once")},
	}}
}

// lowered expects the change of the mode to the plan mode and confirms it.
func (s acpScript) lowered() acpScript {
	return s.expect(acpSetConfigMethod, acpSelection("mode", "plan")).
		reply(acpConfigResult(acpFixtureConfig("plan", "local", "medium")))
}

func startPlanExit(t *testing.T, build acpFixtureBuild, steps func(acpScript) acpScript, change ...func(*acpSession)) *planExitFixture {
	t.Helper()
	f := &planExitFixture{asked: make(chan uint64, 4), recorded: new(outputEventRecorder)}
	f.acpFixture = build.start(t, steps(acpAutoScript().turn(acpFixtureGoal)).promptReply(acpFields{"stopReason": "end_turn"}))
	f.session = f.autoSession(t)
	for _, apply := range change {
		apply(f.session)
	}
	f.session.requests.beginTurn(requestTurn{agent: "fixture-agent", start: "fixture-start", run: "fixture-run", number: 1,
		emit: func(_ context.Context, event *linkv1.Event) error {
			f.asked <- event.GetRequestAsked().GetRequest()
			return nil
		}})
	f.terminal = requireACPPrompt(t, f.acpFixture, f.session, acpFixtureGoal, acpPermissionOutput(f.recorded))
	return f
}

func (f *planExitFixture) next(t *testing.T) uint64 {
	t.Helper()
	select {
	case number := <-f.asked:
		return number
	case <-f.ctx.Done():
		t.Fatal("the runner reported no request")
		return 0
	}
}

func (f *planExitFixture) lower(t *testing.T) {
	t.Helper()
	if !f.session.setLevel(f.ctx, linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY) {
		t.Fatal("the lowering was not confirmed")
	}
}

func planExitChoice(number uint64, choice uint32) *linkv1.AnswerRequest {
	return &linkv1.AnswerRequest{AgentId: "fixture-agent", StartId: "fixture-start",
		Request: number, Answer: &linkv1.AnswerRequest_Choice{Choice: choice}}
}

func (f *planExitFixture) answer(t *testing.T, answer *linkv1.AnswerRequest) bool {
	t.Helper()
	answered, err := f.session.answerRequest(f.ctx, answer)
	if err != nil {
		t.Fatalf("the answer could not be written: %v", err)
	}
	return answered
}

// The runner refuses to leave the plan mode at Read only with the outcome cancelled, which refuses
// the call and lets the turn go on to its report. The option reject would end the turn as
// cancelled. It holds for a request of a lowered session, which still has ExitPlanMode, and for
// each answer to a request that waited through the lowering.
func TestPlanExitAfterLoweringKeepsTheTurn(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	for _, tc := range []struct {
		name   string
		answer func(uint64) *linkv1.AnswerRequest
		taken  bool
	}{
		{"a choice above the level", func(n uint64) *linkv1.AnswerRequest { return planExitChoice(n, 0) }, false},
		{"no, keep planning", func(n uint64) *linkv1.AnswerRequest { return planExitChoice(n, 3) }, true},
		{"the server's denial", func(n uint64) *linkv1.AnswerRequest {
			return &linkv1.AnswerRequest{AgentId: "fixture-agent", StartId: "fixture-start", Request: n,
				Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY}}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := startPlanExit(t, build, func(s acpScript) acpScript {
				// Above Read only, the owner's rejection keeps its meaning.
				return s.frame(planExitRequest(41)).permissionReply("reject").
					frame(planExitRequest(42)).lowered().permissionReply("").
					// The runner refuses a request at Read only by itself.
					frame(planExitRequest(43)).permissionReply("")
			})
			if !f.answer(t, planExitChoice(f.next(t), 3)) {
				t.Fatal("the owner could not decline to leave the plan mode")
			}
			f.requirePermissionReply(t, "41", "reject")
			waiting := f.next(t)
			f.lower(t)
			if taken := f.answer(t, tc.answer(waiting)); taken != tc.taken {
				t.Fatalf("the answer after the lowering was taken: %t, want %t", taken, tc.taken)
			}
			f.requirePermissionReply(t, "42", "")
			f.requirePermissionReply(t, "43", "")
			requireACPOutcome(t, f.ctx, f.terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			if len(f.asked) != 0 {
				t.Fatal("the owner was asked for a mode above Read only")
			}
		})
	}
}

// until waits, without a pause, for a state that another goroutine reaches.
func (f *planExitFixture) until(t *testing.T, what string, reached func() bool) {
	t.Helper()
	for !reached() {
		if f.ctx.Err() != nil {
			t.Fatalf("the runner did not reach the state: %s", what)
		}
		runtime.Gosched()
	}
}

// The level that bounds an answer is the level at the answer's write. The test holds the writer
// while the runner has the answer in hand, and lowers the level before it lets the answer through.
func TestPlanExitAnswerTakesTheLevelOfItsWrite(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	readOnly := linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY

	t.Run("the owner's approval", func(t *testing.T) {
		t.Parallel()
		f := startPlanExit(t, build, func(s acpScript) acpScript {
			return s.frame(planExitRequest(41)).permissionReply("").lowered()
		})
		number := f.next(t)
		f.session.writer <- struct{}{}
		taken := make(chan bool, 1)
		go func() {
			answered, err := f.session.answerRequest(f.ctx, planExitChoice(number, 0))
			taken <- answered || err != nil
		}()
		f.until(t, "the approval waits for the writer", func() bool { return len(f.session.requests.heldNumbers()) == 0 })
		// setLevel lowers this bound first, and then writes the new mode.
		f.session.requests.setLevel(readOnly)
		<-f.session.writer
		f.requirePermissionReply(t, "41", "")
		if <-taken {
			t.Fatal("an approval above the lowered level was taken")
		}
		f.lower(t)
		requireACPOutcome(t, f.ctx, f.terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})

	t.Run("the runner's own refusal", func(t *testing.T) {
		t.Parallel()
		f := startPlanExit(t, build, func(s acpScript) acpScript {
			return s.mark("ready").wait("ask").frame(planExitRequest(41)).permissionReply("").lowered()
		})
		f.requireMarker(t, "ready")
		// A request that cannot be reported is refused by the runner above Read only as well.
		f.session.requests.mu.Lock()
		f.session.requests.turn.emit = func(context.Context, *linkv1.Event) error { return errors.New("no link") }
		f.session.requests.mu.Unlock()
		f.session.writer <- struct{}{}
		f.release(t, "ask")
		f.until(t, "the refusal waits for the writer", func() bool { return len(f.recorded.snapshot()) != 0 })
		f.session.requests.setLevel(readOnly)
		<-f.session.writer
		f.requirePermissionReply(t, "41", "")
		f.lower(t)
		requireACPOutcome(t, f.ctx, f.terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})
}

func (f *planExitFixture) setBound(level linkv1.PermissionLevel) { f.session.requests.setLevel(level) }

// An answer that allows an action is bounded by the level at its write, whoever decided it, and a
// refusal that the runner decides never ends the turn.
func TestAnswerIsBoundedByTheLevelAtItsWrite(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	readOnly := linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	edit := func() acpFields {
		return acpFields{"id": 41, "method": "session/request_permission", "params": acpFields{
			"sessionId": acpFixtureSession,
			"toolCall":  acpFields{"toolCallId": "edit", "title": "Write a.go", "kind": "edit", "rawInput": acpFields{"file_path": "a.go"}},
			"options":   []acpFields{acpPermissionOption("allow-once", "allow_once"), acpPermissionOption("reject", "reject_once")},
		}}
	}

	t.Run("the owner's approval of an edit", func(t *testing.T) {
		t.Parallel()
		f := startPlanExit(t, build, func(s acpScript) acpScript { return s.frame(edit()).permissionReply("reject").lowered() })
		number := f.next(t)
		f.session.writer <- struct{}{}
		taken := make(chan bool, 1)
		go func() {
			answered, err := f.session.answerRequest(f.ctx, &linkv1.AnswerRequest{AgentId: "fixture-agent", StartId: "fixture-start",
				Request: number, Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW}})
			taken <- answered || err != nil
		}()
		f.until(t, "the approval waits for the writer", func() bool { return len(f.session.requests.heldNumbers()) == 0 })
		f.setBound(readOnly)
		<-f.session.writer
		f.requirePermissionReply(t, "41", "reject")
		if <-taken {
			t.Fatal("the approval of an edit was taken at Read only")
		}
		f.lower(t)
		requireACPOutcome(t, f.ctx, f.terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})

	t.Run("the automatic approval of OpenCode", func(t *testing.T) {
		t.Parallel()
		f := startPlanExit(t, build, func(s acpScript) acpScript {
			return s.mark("ready").wait("ask").frame(edit()).permissionReply("reject").lowered()
		}, func(session *acpSession) {
			session.harness = openCodeHarness
			// The test starts the answers' writer itself, so a queued answer shows that it was decided.
			session.answersOnce.Do(func() { session.answers = make(chan func() any, 1) })
		})
		f.requireMarker(t, "ready")
		f.setBound(linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS)
		f.session.writer <- struct{}{}
		f.release(t, "ask")
		f.until(t, "the approval waits for the writer", func() bool { return len(f.session.answers) == 1 })
		f.setBound(readOnly)
		<-f.session.writer
		go f.session.writeAnswers()
		f.requirePermissionReply(t, "41", "reject")
		f.lower(t)
		requireACPOutcome(t, f.ctx, f.terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})

	t.Run("the runner's refusal before a raise", func(t *testing.T) {
		t.Parallel()
		f := startPlanExit(t, build, func(s acpScript) acpScript {
			return s.lowered().mark("ready").wait("ask").frame(planExitRequest(41)).permissionReply("")
		})
		f.lower(t)
		f.requireMarker(t, "ready")
		f.session.writer <- struct{}{}
		f.release(t, "ask")
		f.until(t, "the refusal waits for the writer", func() bool { return len(f.recorded.snapshot()) != 0 })
		f.setBound(linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE)
		<-f.session.writer
		f.requirePermissionReply(t, "41", "")
		requireACPOutcome(t, f.ctx, f.terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})
}
