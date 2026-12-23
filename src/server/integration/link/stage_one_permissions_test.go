package linktest

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// TestStageOnePermissions runs the paired checks P1 to P6 of permissions
// (docs/specs/2026-12-01-permissions-design.md, "How the part is proven done"). Each case starts a
// server, a runner and the stand-in, and waits for no limit of the product: the stall of P6 is
// shortened through the server's limits. The six cases run side by side, and each takes about 10
// to 15 seconds on a loaded host, so the whole test can take more than 20 seconds.
func TestStageOnePermissions(t *testing.T) {
	t.Parallel()
	t.Run("P1AnswerOnce", parallel(testStageOneAnswerOnce))
	t.Run("P2StandingRules", parallel(testStageOneStandingRules))
	t.Run("P3WorkerWithinLead", parallel(testStageOneWorkerWithinLead))
	t.Run("P4NoAlwaysOfTheHarness", parallel(testStageOneNoAlwaysOfTheHarness))
	t.Run("P5Questions", parallel(testStageOneQuestions))
	t.Run("P6RequestsClose", parallel(testStageOneRequestsClose))
}

// P1. A stand-in in Codex's shape asks to run a command in a folder. WatchRequests shows the
// request open with the command and the folder, and the thread holds its item after the tool
// call. Allow selects the option allow_once. A second request is denied, and the stand-in receives
// decline, not cancel, and its turn goes on.
func testStageOneAnswerOnce(t *testing.T) {
	const goal = "stage one permissions answer once goal"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		config.Turns = [][]sprintSevenAction{{
			stageOneAsk("first", stageOneCodexCommand("call-first", "go test ./src/x")),
			stageOneAsk("second", stageOneCodexCommand("call-second", "rm -rf build")),
			sevenText("the turn goes on after the denial"),
		}}
		return config
	}
	lead, leadStart := f.createCodexLead(t, goal)

	first := f.waitRequest(t, "the open request to run go test", stageOneOpen(stageOneCommand(lead, "go test ./src/x")))
	if project := f.log.latest(lead).GetProjectId(); project == "" || first.GetProjectId() != project || first.GetRunnerId() != f.id {
		t.Fatal("The request does not name the lead's project and machine.")
	}
	folder := stageOneOpeningFolder(t, f.journal(t, leadStart))
	if first.GetPermission().GetAction() != webv1.RequestAction_REQUEST_ACTION_EXECUTE || first.GetPermission().GetFolder() != folder {
		t.Fatalf("The request shows the action %s in the folder %q, want a command in the session's folder.",
			first.GetPermission().GetAction(), first.GetPermission().GetFolder())
	}
	items := f.waitThread(t, lead, "the request's item in the lead's thread", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, func(item *webv1.ThreadItem) bool { return item.GetRequestId() == first.GetId() }) != nil
	})
	card := stageOneThreadItem(items, func(item *webv1.ThreadItem) bool { return item.GetRequestId() == first.GetId() })
	call := stageOneThreadItem(items, func(item *webv1.ThreadItem) bool { return item.GetTool().GetTitle() == "go test ./src/x" })
	if card.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_REQUEST || card.GetNumber() != first.GetThreadItem() ||
		call == nil || call.GetNumber() >= card.GetNumber() {
		t.Fatal("The request's card is not a request item after the tool call it is about.")
	}

	answered := f.decide(t, first, webv1.RequestDecision_REQUEST_DECISION_ALLOW, nil)
	if answered.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED {
		t.Fatalf("The allowed request closed as %s.", answered.GetOutcome())
	}
	if step := f.step(t, leadStart, "first"); step.Outcome != "selected" || step.Option != "allow_once" {
		t.Fatalf("The stand-in received %s %q for an allowed request, want allow_once.", step.Outcome, step.Option)
	}

	second := f.waitRequest(t, "the open request to remove the build", stageOneOpen(stageOneCommand(lead, "rm -rf build")))
	f.decide(t, second, webv1.RequestDecision_REQUEST_DECISION_DENY, nil)
	if step := f.step(t, leadStart, "second"); step.Option != "decline" {
		t.Fatalf("The stand-in received %q for a denied request, want decline, which lets the turn go on.", step.Option)
	}
	f.waitThread(t, lead, "the lead's text after the denial", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, stageOneText("the turn goes on after the denial")) != nil
	})
}

// P2. The owner allows go test ./src/x always, with the rule "starts with go test". A worker of the
// same project in Claude Code's shape then asks for go test ./src/y, which the rule allows without
// an open request. go test ./src/y; rm -rf z waits for the owner. A denying rule wins over the
// allowing one. With the switch off, the same request waits. A rule made while two matching
// requests wait answers both.
func testStageOneStandingRules(t *testing.T) {
	const goal = "stage one permissions standing rules goal"
	const task = "stage one permissions rules builder task"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		switch openingGoal(start) {
		case goal:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task,
					map[string]any{"permission_level": "automatic_review"})}),
				stageOneAsk("lead-danger", stageOneCodexCommand("call-danger", "go test ./src/danger")),
				stageOneAsk("lead-x", stageOneCodexCommand("call-x", "go test ./src/x")),
				sevenWait("lead-alpha"),
				stageOneAsk("lead-alpha", stageOneCodexCommand("call-alpha", "make check alpha")),
				sevenText("the lead is done"),
			}}
		case task:
			config.Turns = [][]sprintSevenAction{{
				sevenWait("worker-go"),
				stageOneAsk("worker-y", stageOneClaudeCommand("toolu_y", "go test ./src/y")),
				stageOneAsk("worker-chain", stageOneClaudeCommand("toolu_chain", "go test ./src/y; rm -rf z")),
				stageOneAsk("worker-danger", stageOneClaudeCommand("toolu_danger", "go test ./src/danger")),
				sevenWait("worker-switch-off"),
				stageOneAsk("worker-z", stageOneClaudeCommand("toolu_z", "go test ./src/z")),
				stageOneAsk("worker-beta", stageOneClaudeCommand("toolu_beta", "make check beta")),
				sevenText("the worker is done"),
			}}
		}
		return config
	}
	f.claudeBuilders(t)
	lead, leadStart := f.createCodexLead(t, goal)
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart, workerCommand := f.startAgentOf(t, worker.GetId())
	if workerCommand.GetHarness() != "claude" {
		t.Fatal("The Codex lead's worker does not run on Claude Code.")
	}

	// A denying rule first, so that the allowing rule made next matches the same command too.
	danger := f.waitRequest(t, "the lead's open request for go test ./src/danger", stageOneOpen(stageOneCommand(lead, "go test ./src/danger")))
	denied := f.decide(t, danger, webv1.RequestDecision_REQUEST_DECISION_DENY,
		stageOneRuleOption(t, danger, func(m *webv1.RuleMatch) bool { return m.GetCommand() == "go test ./src/danger" }))
	if denied.GetRule() == nil || denied.GetRule().GetAllow() {
		t.Fatal("Denying always for the project made no denying rule.")
	}
	if step := f.step(t, leadStart, "lead-danger"); step.Option != "decline" {
		t.Fatalf("The Codex stand-in received %q for a denial, want decline.", step.Option)
	}
	x := f.waitRequest(t, "the lead's open request for go test ./src/x", stageOneOpen(stageOneCommand(lead, "go test ./src/x")))
	allowed := f.decide(t, x, webv1.RequestDecision_REQUEST_DECISION_ALLOW,
		stageOneRuleOption(t, x, func(m *webv1.RuleMatch) bool { return m.GetCommandPrefix() == "go test" }))
	if allowed.GetRule().GetMatch().GetCommandPrefix() != "go test" || !allowed.GetRule().GetAllow() {
		t.Fatal("Allowing always for the project made no rule that allows commands that start with go test.")
	}
	if step := f.step(t, leadStart, "lead-x"); step.Option != "allow_once" {
		t.Fatalf("The Codex stand-in received %q for an allowed request, want allow_once.", step.Option)
	}

	f.release(t, workerStart, "worker-go")
	if step := f.step(t, workerStart, "worker-y"); step.Option != "allow-once" {
		t.Fatalf("The worker's go test ./src/y received %q, want allow-once from the lead's rule.", step.Option)
	}
	byRule := f.waitRequest(t, "the worker's request that the rule allowed",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE, stageOneCommand(worker.GetId(), "go test ./src/y")))
	if byRule.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_RULE {
		t.Fatal("The worker's request that the rule allowed does not name the rule as its answerer.")
	}
	chain := f.waitRequest(t, "the worker's chained command to wait for the owner",
		stageOneOpen(stageOneCommand(worker.GetId(), "go test ./src/y; rm -rf z")))
	f.decide(t, chain, webv1.RequestDecision_REQUEST_DECISION_DENY, nil)
	if step := f.step(t, workerStart, "worker-chain"); step.Option != "reject" {
		t.Fatalf("The worker's denied chained command received %q, want reject.", step.Option)
	}
	if step := f.step(t, workerStart, "worker-danger"); step.Option != "reject" {
		t.Fatalf("The worker's go test ./src/danger received %q, want reject from the denying rule.", step.Option)
	}
	f.waitRequest(t, "the worker's request that the denying rule refused",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_DENIED_BY_RULE, stageOneCommand(worker.GetId(), "go test ./src/danger")))

	f.setRules(t, false)
	f.release(t, workerStart, "worker-switch-off")
	z := f.waitRequest(t, "the worker's go test ./src/z to wait while rules are off",
		stageOneOpen(stageOneCommand(worker.GetId(), "go test ./src/z")))
	f.decide(t, z, webv1.RequestDecision_REQUEST_DECISION_ALLOW, nil)
	if step := f.step(t, workerStart, "worker-z"); step.Option != "allow-once" {
		t.Fatalf("The worker's go test ./src/z received %q after the owner allowed it, want allow-once.", step.Option)
	}
	f.setRules(t, true)

	beta := f.waitRequest(t, "the worker's make check beta to wait", stageOneOpen(stageOneCommand(worker.GetId(), "make check beta")))
	f.release(t, leadStart, "lead-alpha")
	alpha := f.waitRequest(t, "the lead's make check alpha to wait", stageOneOpen(stageOneCommand(lead, "make check alpha")))
	f.decide(t, alpha, webv1.RequestDecision_REQUEST_DECISION_ALLOW,
		stageOneRuleOption(t, alpha, func(m *webv1.RuleMatch) bool { return m.GetCommandPrefix() == "make check" }))
	f.waitRequest(t, "the waiting make check beta to close by the new rule",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE, func(r *webv1.Request) bool { return r.GetId() == beta.GetId() }))
	if step := f.step(t, workerStart, "worker-beta"); step.Option != "allow-once" {
		t.Fatalf("The worker's make check beta received %q, want allow-once from the rule made while it waited.", step.Option)
	}
	if step := f.step(t, leadStart, "lead-alpha"); step.Option != "allow_once" {
		t.Fatalf("The lead's make check alpha received %q, want allow_once.", step.Option)
	}
}

// P3. A worker at Read only asks to run a command, and the request closes as "refused by the level"
// without an open request. A request to leave plan mode reaches the website without the choices
// above the agent's level, and an answer that names such a choice is refused. The lead is lowered
// while a worker works: the worker's session receives the new mode, and both records show the new
// level. A lowering that the stand-in refuses stops the worker with its note.
func testStageOneWorkerWithinLead(t *testing.T) {
	const goal = "stage one permissions within the lead goal"
	const reader, follower = "stage one permissions reader task", "stage one permissions follower task"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		switch openingGoal(start) {
		case goal:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "reader", Arguments: sprintSevenStartArguments("builder", reader,
					map[string]any{"permission_level": "read_only"})}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "follower", Arguments: sprintSevenStartArguments("builder", follower,
					map[string]any{"permission_level": "automatic_review"})}),
				stageOneAsk("leave-plan", stageOneLeavePlan("toolu_plan")),
				sevenText("the lead left plan mode"),
			}}
		case reader:
			config.Turns = [][]sprintSevenAction{{
				stageOneAsk("reader-build", stageOneClaudeCommand("toolu_build", "go build ./...")),
				sevenText("the reader is done"),
			}}
		case follower:
			// The follower's session offers no plan mode, so it refuses a lowering to Read only.
			config.Options = stageOneSessionOptions("claude", "plan")
			config.Turns = [][]sprintSevenAction{{sevenText("the follower works"), sevenMark("following"), sevenWait("never")}}
		}
		return config
	}
	level := webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	f.claudeBuilders(t)
	lead := f.createLeadOn(t, f.repositoryID, goal, &level)
	leadStart, _ := f.startAgentOf(t, lead)
	f.started(t, leadStart, "reader")
	f.started(t, leadStart, "follower")

	readerAgent := f.workerWithTask(t, lead, reader)
	readerStart, _ := f.startAgentOf(t, readerAgent.GetId())
	if step := f.step(t, readerStart, "reader-build"); step.Option != "reject" {
		t.Fatalf("The Read only worker's command received %q, want reject.", step.Option)
	}
	refused := f.matching(t, stageOneCommand(readerAgent.GetId(), "go build ./..."))
	if len(refused) != 1 || refused[0].GetState() != webv1.RequestState_REQUEST_STATE_CLOSED ||
		refused[0].GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_REFUSED_BY_LEVEL ||
		refused[0].GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_LEVEL {
		t.Fatalf("The Read only worker's command is %v, want one request closed as refused by the level.", refused)
	}

	plan := f.waitRequest(t, "the lead's open request to leave plan mode", stageOneOpen(func(r *webv1.Request) bool {
		return r.GetAgentId() == lead && r.GetPermission().GetAction() == webv1.RequestAction_REQUEST_ACTION_MODE
	}))
	var edits *uint32
	for _, choice := range plan.GetPermission().GetChoices() {
		if choice.GetAllows() && choice.GetLevel() > level || choice.GetId() == stageOneBypassChoice {
			t.Fatalf("The request to leave plan mode offers the choice %q above the lead's level.", choice.GetLabel())
		}
		if choice.GetLevel() == webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING {
			id := choice.GetId()
			edits = &id
		}
	}
	if edits == nil {
		t.Fatal("The request to leave plan mode does not offer Edit without asking, which is within the lead's level.")
	}
	_, err := stageOneAnswer(t, f.requests, &webv1.AnswerRequestRequest{RequestId: plan.GetId(),
		Answer: &webv1.AnswerRequestRequest_Choice{Choice: stageOneBypassChoice}})
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("An answer with the choice above the level returned %s, want invalid_argument.", connect.CodeOf(err))
	}
	chosen, err := stageOneAnswer(t, f.requests, &webv1.AnswerRequestRequest{RequestId: plan.GetId(),
		Answer: &webv1.AnswerRequestRequest_Choice{Choice: *edits}})
	if err != nil || chosen.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_CHOSEN {
		t.Fatalf("The choice within the level was not taken (%s).", connect.CodeOf(err))
	}
	if step := f.step(t, leadStart, "leave-plan"); step.Option != "exit-plan-accept-edits" {
		t.Fatalf("The stand-in received %q for the choice Edit without asking, want exit-plan-accept-edits.", step.Option)
	}

	followerAgent := f.workerWithTask(t, lead, follower)
	followerStart, _ := f.startAgentOf(t, followerAgent.GetId())
	f.waitMarker(t, followerStart, "following")
	ask := webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	f.setLevel(t, lead, ask)
	for _, id := range []string{lead, followerAgent.GetId()} {
		f.log.wait(t, sprintSixWait, "the level Ask before every change to apply", id, func(agent *webv1.Agent) bool {
			return agent.GetPermissionLevel() == ask && agent.RequestedLevel == nil
		})
	}
	if modes := stageOneModeChoices(t, f.journal(t, followerStart)); len(modes) == 0 || modes[len(modes)-1] != "default" {
		t.Fatalf("The working follower's session last received the modes %v, want default.", modes)
	}
	if f.log.latest(readerAgent.GetId()).GetPermissionLevel() != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		t.Fatal("Lowering the lead changed the level of a worker that was below the new level.")
	}

	f.setLevel(t, lead, webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY)
	f.waitThread(t, followerAgent.GetId(), "the note that the level could not be lowered", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, sprintSixNote(webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED)) != nil
	})
	f.log.wait(t, sprintSixWait, "the follower to stop after the refused lowering", followerAgent.GetId(), func(agent *webv1.Agent) bool {
		return agent.GetState() != webv1.AgentState_AGENT_STATE_WORKING && agent.GetState() != webv1.AgentState_AGENT_STATE_IDLE
	})
	f.log.wait(t, sprintSixWait, "the lead to be at Read only", lead, func(agent *webv1.Agent) bool {
		return agent.GetPermissionLevel() == webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	})
}

// P4. A request that offers allow_always and allow_once gets allow_once, also when the owner
// answers "always for this project". A request that offers only allow_always is refused by the
// runner with the note. A mode change of the session above the level is set back, with its note.
func testStageOneNoAlwaysOfTheHarness(t *testing.T) {
	const goal = "stage one permissions no always goal"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		config.Turns = [][]sprintSevenAction{{
			stageOneAsk("always-offered", stageOneClaudeCommand("toolu_vet", "go vet ./...")),
			stageOneAsk("always-only", stageOneClaudeAlwaysOnly("toolu_generate", "go generate ./...")),
			stageOneMode("bypass", "bypassPermissions", "current_mode_update"),
			sevenWait("finish"),
			sevenText("the lead is done"),
		}}
		return config
	}
	level := webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	lead := f.createLeadOn(t, f.repositoryID, goal, &level)
	leadStart, _ := f.startAgentOf(t, lead)

	vet := f.waitRequest(t, "the open request for go vet", stageOneOpen(stageOneCommand(lead, "go vet ./...")))
	always := f.decide(t, vet, webv1.RequestDecision_REQUEST_DECISION_ALLOW,
		stageOneRuleOption(t, vet, func(m *webv1.RuleMatch) bool { return m.GetCommand() == "go vet ./..." }))
	if always.GetRule() == nil {
		t.Fatal("Allowing always for the project made no rule.")
	}
	if step := f.step(t, leadStart, "always-offered"); step.Option != "allow-once" {
		t.Fatalf("The stand-in received %q for an answer always for the project, want allow-once.", step.Option)
	}
	if step := f.step(t, leadStart, "always-only"); step.Option != "reject" {
		t.Fatalf("A request that offers only allow_always received %q, want reject from the runner.", step.Option)
	}
	f.waitThread(t, lead, "the note that the runner refused a request", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, sprintSixNote(webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED)) != nil
	})
	if requests := f.matching(t, stageOneCommand(lead, "go generate ./...")); len(requests) != 0 {
		t.Fatal("A request that the runner refused by itself reached the server.")
	}

	if step := f.step(t, leadStart, "bypass"); !step.Asked {
		t.Fatal("The stand-in could not report its mode while the turn ran.")
	}
	// The start set the mode auto once. The setting back sets it again.
	waitFor(t, sprintSixWait, "the runner to set the mode auto back on the session", func() bool {
		modes := stageOneModeChoices(t, f.journal(t, leadStart))
		return len(modes) >= 2 && modes[len(modes)-1] == "auto"
	})
	f.waitThread(t, lead, "the note that the mode was set back", func(items []*webv1.ThreadItem) bool {
		return stageOneThreadItem(items, sprintSixNote(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MODE_SET_BACK)) != nil
	})
	f.release(t, leadStart, "finish")
}

// P5. The stand-in asks two questions with a form, one with several choices and one with text of
// the owner's own. The website shows both, and the stand-in receives the owner's answers. Another
// kind of elicitation is declined.
func testStageOneQuestions(t *testing.T) {
	const goal = "stage one permissions questions goal"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		config.Turns = [][]sprintSevenAction{{
			stageOneElicit("questions", stageOneTwoQuestions("toolu_ask")),
			stageOneElicit("url", stageOneURLElicitation("toolu_ask")),
			sevenText("the lead has its answers"),
		}}
		return config
	}
	lead, leadStart, project := f.createLead(t, goal)

	asked := f.waitRequest(t, "the open question of the lead", stageOneOpen(func(r *webv1.Request) bool {
		return r.GetAgentId() == lead && r.GetQuestion() != nil
	}))
	if asked.GetProjectId() != project {
		t.Fatal("The question does not name the lead's project.")
	}
	questions := asked.GetQuestion().GetQuestions()
	if len(questions) != 2 || !questions[0].GetMultiple() || len(questions[0].GetOptions()) != 3 || !questions[0].GetOwnText() ||
		questions[1].GetMultiple() || len(questions[1].GetOptions()) != 2 || !questions[1].GetOwnText() ||
		questions[1].GetOptions()[1].GetLabel() != "No" || len(asked.GetRuleOptions()) != 0 {
		t.Fatalf("The website does not show both questions as the form asks them: %v", asked.GetQuestion())
	}
	text := "after the review"
	answered, err := stageOneAnswer(t, f.requests, &webv1.AnswerRequestRequest{RequestId: asked.GetId(),
		Answer: &webv1.AnswerRequestRequest_Answers{Answers: &webv1.QuestionAnswers{Answers: []*webv1.QuestionAnswer{
			{Options: []uint32{0, 1}}, {Options: []uint32{1}, Text: &text}}}}})
	if err != nil || answered.GetOutcome() != webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED {
		t.Fatalf("The server did not take the owner's answers (%s).", connect.CodeOf(err))
	}
	step := f.step(t, leadStart, "questions")
	for _, part := range []string{`"action":"accept"`, `"question_0":["Vet","Race"]`, `"question_1":"No"`, `"question_1_custom":"after the review"`} {
		if !bytes.Contains(step.Result, []byte(part)) {
			t.Fatalf("The stand-in received %s, which lacks %s.", step.Result, part)
		}
	}
	if declined := f.step(t, leadStart, "url"); !bytes.Contains(declined.Result, []byte(`"action":"decline"`)) {
		t.Fatalf("An elicitation of another kind received %s, want a decline.", declined.Result)
	}
	if found := f.matching(t, func(r *webv1.Request) bool { return r.GetAgentId() == lead }); len(found) != 1 {
		t.Fatalf("The lead has %d requests, want only its form.", len(found))
	}
}

// P6. A turn is cancelled while a request waits: the agent supervisor answers cancelled, the request closes
// as "turn ended", and a late AnswerRequest call is refused. The stand-in withdraws a request, and
// it closes as "withdrawn". A waiting worker gets no stall notice. A restart of the runner closes
// the open requests as "runner restarted".
//
// Since stage 1, part 1, a restart of the runner alone keeps the agents in their keepers. The case
// kills the runner and every keeper, as a crash of both does, so that the agents are lost
// ("Where this part meets the other parts" of the permissions design).
func testStageOneRequestsClose(t *testing.T) {
	const goal = "stage one permissions closing goal"
	const task = "stage one permissions waiting builder task"
	if !setSprintSevenServerField(&servertest.Options{}, sprintSevenStall, "Limits", "WorkerStall") {
		t.Fatal("app.Limits has no duration WorkerStall, so the check cannot shorten the stall of 10 minutes.")
	}
	f := newStageOnePermissionsFixture(t, lifecycleOptions{process: true, server: func(o *servertest.Options) {
		o.Limits.AgentSweep = sprintSevenStallSweep
		setSprintSevenServerField(o, sprintSevenStall, "Limits", "WorkerStall")
	}})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		switch openingGoal(start) {
		case goal:
			config.Turns = [][]sprintSevenAction{
				{
					sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
					stageOneAsk("cancelled", stageOneClaudeCommand("toolu_deploy", "make deploy")),
					sevenText("never written"),
				},
				{
					stageOneAsk("withdrawn", func() map[string]any {
						arguments := stageOneClaudeCommand("toolu_publish", "make publish")
						arguments["withdraw"] = "withdraw-now"
						return arguments
					}()),
					sevenText("the lead's request was withdrawn"),
				},
			}
		case task:
			config.Turns = [][]sprintSevenAction{{
				sevenText("the builder begins"),
				stageOneAsk("waits", stageOneClaudeCommand("toolu_release", "make release")),
				sevenText("never written either"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)
	workerStart, _ := f.startAgentOf(t, worker.GetId())

	deploy := f.waitRequest(t, "the lead's open request for make deploy", stageOneOpen(stageOneCommand(lead, "make deploy")))
	f.cancelReply(t, lead, deploy.GetTurn())
	if step := f.step(t, leadStart, "cancelled"); step.Outcome != "cancelled" {
		t.Fatalf("The waiting request of a cancelled turn received %s %q, want the outcome cancelled.", step.Outcome, step.Option)
	}
	f.waitRequest(t, "the request of the cancelled turn to close as turn ended",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_TURN_ENDED, func(r *webv1.Request) bool { return r.GetId() == deploy.GetId() }))
	if _, err := stageOneAnswer(t, f.requests, &webv1.AnswerRequestRequest{RequestId: deploy.GetId(),
		Answer: &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_ALLOW}}); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A late answer to the closed request returned %s, want failed_precondition.", connect.CodeOf(err))
	}

	f.idle(t, lead)
	if _, err := f.message(t, lead, "go on"); err != nil {
		t.Fatalf("The message to the idle lead was refused (%s).", connect.CodeOf(err))
	}
	publish := f.waitRequest(t, "the lead's open request for make publish", stageOneOpen(stageOneCommand(lead, "make publish")))
	f.release(t, leadStart, "withdraw-now")
	f.waitRequest(t, "the withdrawn request to close as withdrawn",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_WITHDRAWN, func(r *webv1.Request) bool { return r.GetId() == publish.GetId() }))
	if step := f.step(t, leadStart, "withdrawn"); !step.Withdrawn || step.Outcome != "cancelled" {
		t.Fatalf("The withdrawn request was answered with %s %q, want the outcome cancelled.", step.Outcome, step.Option)
	}

	// The worker waits for the owner for several stalls and sweeps. The lead hears nothing of it.
	waiting := f.waitRequest(t, "the worker's open request for make release", stageOneOpen(stageOneCommand(worker.GetId(), "make release")))
	deadline := time.Now().Add(3*sprintSevenStall + 4*sprintSevenStallSweep)
	for time.Now().Before(deadline) {
		if notices := sprintSevenNotices(f.thread(t, lead), worker.GetId()); len(notices) > 0 {
			t.Fatalf("The lead got a notice about a worker that waits for the owner: %q.", notices[0].GetText())
		}
		time.Sleep(sprintSevenStallSweep)
	}

	f.proc.kill(t)
	for _, start := range []string{leadStart, workerStart} {
		killSurvivalKeeper(t, f.opts.StateDir, start)
	}
	receive(t, f.leg.done, "the killed runner's stream to close")
	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted runner's stream")
	closed := f.waitRequest(t, "the worker's request to close as runner restarted",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_RUNNER_RESTARTED, func(r *webv1.Request) bool { return r.GetId() == waiting.GetId() }))
	if !strings.Contains(closed.GetPermission().GetCommand(), "make release") {
		t.Fatal("The closed request lost its command.")
	}
}
