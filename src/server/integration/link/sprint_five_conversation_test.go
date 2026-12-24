package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	pairedConversationWait = 12 * time.Second
	pairedFirstGoal        = "paired first goal"
	pairedSecondMessage    = "paired second message"
	pairedSuccessor        = "paired successor message"
	pairedImmediateAnswer  = "The whole answer arrived immediately."
	pairedSecondAnswer     = "The second message was answered."
	pairedSuccessorAnswer  = "The successor finished in the same session."
)

func TestSprintFiveConversation(t *testing.T) {
	t.Parallel()
	t.Run("GrowingAnswer", parallel(testPairedGrowingAnswer))
	t.Run("ImmediateAnswer", parallel(testPairedImmediateAnswer))
	t.Run("SecondMessageAndReplay", parallel(testPairedSecondMessage))
	t.Run("CancelWrittenTurn", parallel(testPairedCancelWritten))
	t.Run("CancelUnwrittenTurn", parallel(testPairedCancelUnwritten))
	t.Run("CancelBeforeStartApplied", parallel(testPairedCancelBeforeStartApplied))
}

func TestSprintFivePermission(t *testing.T) {
	t.Parallel()
	t.Run("ExplicitModeRefuses", func(t *testing.T) {
		t.Parallel()
		level := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
		testPairedPermission(t, &level, "plan", true)
	})
	t.Run("DefaultModeCancels", func(t *testing.T) {
		t.Parallel()
		testPairedPermission(t, nil, "auto", false)
	})
}

type pairedConversation struct {
	*lifecycleFixture
	agent, start, project string
}

func openPairedConversation(t *testing.T, f *lifecycleFixture, request *webv1.CreateProjectRequest,
	scenario func(string, *linkv1.StartAgent) []byte,
) pairedConversation {
	t.Helper()
	f.mu.Lock()
	f.scenario = scenario
	f.mu.Unlock()
	f.waitChoice(t)

	request.RunnerId, request.RepositoryId, request.Harness = f.id, f.repositoryID, "claude"
	req := connect.NewRequest(request)
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := f.projects.CreateProject(t.Context(), req)
	if err != nil || reply.Msg.GetLeadAgentId() == "" || reply.Msg.GetProjectId() == "" {
		t.Fatalf("The protected project creation did not return a lead and a project (%s).", connect.CodeOf(err))
	}
	agentID := reply.Msg.GetLeadAgentId()
	startID := scalar[string](t, f.db, "SELECT start_id FROM agents WHERE id=$1", agentID)
	if startID == "" {
		t.Fatal("The project did not bind a start identifier to its lead.")
	}
	return pairedConversation{f, agentID, startID, reply.Msg.GetProjectId()}
}

func (p pairedConversation) mark(t *testing.T, name string) {
	t.Helper()
	path := p.marker(p.start, name)
	waitFor(t, pairedConversationWait, "the scripted agent to reach "+name, func() bool {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		p.mu.Lock()
		failed := p.scriptFailed
		p.mu.Unlock()
		if failed {
			t.Fatal("The fixture could not write the private start scenario.")
		}
		switch p.log.latest(p.agent).GetState() {
		case webv1.AgentState_AGENT_STATE_FAILED, webv1.AgentState_AGENT_STATE_STOPPED:
			t.Fatalf("The lead ended before the scripted agent reached %s.", name)
		}
		return false
	})
}

func (p pairedConversation) release(t *testing.T, name string) {
	t.Helper()
	if os.WriteFile(p.marker(p.start, name), nil, 0o600) != nil {
		t.Fatal("Could not release the scripted agent.")
	}
}

func (p pairedConversation) idle(t *testing.T) *webv1.Agent {
	t.Helper()
	return p.log.wait(t, pairedConversationWait, "the lead to become idle", p.agent, sprintFiveIdle)
}

func (p pairedConversation) working(t *testing.T, turn uint64) {
	t.Helper()
	p.log.wait(t, pairedConversationWait, "the lead to work on the expected turn", p.agent, func(agent *webv1.Agent) bool {
		return lifecycleWorking(agent) && agent.GetActiveTurn() == turn
	})
}

// pairedThreadWatch is an open thread watch that tracks the receipt of the lead's opening goal.
// Since the merge of wt/x6 on 2026-12-05, the opening goal of the Agent Client Protocol mode reads
// as begun on the machine's receipt, which follows the start's report (requireOrderedStart).
type pairedThreadWatch struct {
	*connect.ServerStreamForClient[webv1.WatchThreadResponse]
	initial []*webv1.ThreadItem
	// goalSettled says that the watch has seen the goal's delivery settled, in its snapshot or in
	// the one save of the goal that the receipt causes.
	goalSettled bool
}

func (p pairedConversation) threadWatch(t *testing.T) *pairedThreadWatch {
	t.Helper()
	ctx, cancel := fixtureContext(t, 3*pairedConversationWait)
	watch, err := p.agents.WatchThread(ctx, connect.NewRequest(&webv1.WatchThreadRequest{AgentId: p.agent}))
	if err != nil {
		cancel()
		t.Fatalf("The protected thread watch did not open (%s).", connect.CodeOf(err))
	}
	t.Cleanup(func() {
		cancel()
		_ = watch.Close()
	})
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatal("The thread watch did not begin with a snapshot.")
	}
	w := &pairedThreadWatch{ServerStreamForClient: watch, initial: watch.Msg().GetAll().GetItems()}
	for _, item := range w.initial {
		if item.GetNumber() == 1 {
			delivery := item.GetDelivery()
			w.goalSettled = delivery != webv1.MessageDelivery_MESSAGE_DELIVERY_UNSPECIFIED && delivery != webv1.MessageDelivery_MESSAGE_DELIVERY_SENT
		}
	}
	return w
}

func (w *pairedThreadWatch) receive(t *testing.T, what string) *webv1.ThreadItem {
	t.Helper()
	if !w.Receive() {
		t.Fatalf("The open thread watch did not deliver %s.", what)
	}
	return w.Msg().GetSaved()
}

// next returns the next saved item of the watch. While the snapshot showed the goal as sent, the
// first save must be that goal in turn 1, begun by its receipt. Any later save of the goal fails.
func (w *pairedThreadWatch) next(t *testing.T, what string) *webv1.ThreadItem {
	t.Helper()
	if !w.goalSettled {
		goal := w.receive(t, "the opening goal's receipt before "+what)
		if goal.GetNumber() != 1 || goal.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER || goal.GetTurn() != 1 ||
			goal.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
			t.Fatalf("The watch did not save the opening goal as begun before %s.", what)
		}
		w.goalSettled = true
	}
	item := w.receive(t, what)
	if item.GetNumber() == 1 {
		t.Fatalf("The watch saved the opening goal again before %s.", what)
	}
	return item
}

// requirePairedOpening checks a project lead's opening item, whose text is the goal, and which
// keeps the steps of the project's first phase apart (issues 1894 and 1967).
func requirePairedOpening(t *testing.T, item *webv1.ThreadItem, goal string) {
	t.Helper()
	if item.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER || item.GetTurn() != 1 || item.GetNumber() != 1 ||
		item.GetText() != goal || !strings.HasPrefix(item.GetPhaseSteps().GetText(), strings.TrimPrefix(firstPhaseHeading, "\n\n")) ||
		item.GetPhaseSteps().GetPhaseName() == "" {
		t.Fatal("The lead's opening item did not hold its goal, and the steps of the first phase apart.")
	}
}

func requirePairedThreadText(t *testing.T, item *webv1.ThreadItem, kind webv1.ThreadItemKind, turn uint64, text string) {
	t.Helper()
	if item.GetKind() != kind || item.GetTurn() != turn || item.GetNumber() == 0 || item.GetText() != text {
		t.Fatal("The thread item did not contain the expected kind, turn and text.")
	}
}

func nextPairedAnswer(t *testing.T, watch *pairedThreadWatch, turn uint64, text string) *webv1.ThreadItem {
	t.Helper()
	item := watch.next(t, "the next answer update")
	requirePairedThreadText(t, item, webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, turn, text)
	return item
}

func (p pairedConversation) receivedReports(kinds ...string) []sprintFiveRelayReport {
	var reports []sprintFiveRelayReport
	for _, leg := range p.allLegs() {
		for _, report := range sprintFiveReportsAtStage(leg, "received") {
			if report.agentID == p.agent && (len(kinds) == 0 || slices.Contains(kinds, report.kind)) {
				reports = append(reports, report)
			}
		}
	}
	return reports
}

func (p pairedConversation) requireOrderedStart(t *testing.T, session string) {
	t.Helper()
	commands := p.delivered("start_agent", p.agent)
	if len(commands) != 1 || commands[0].commandID != p.start {
		t.Fatal("The relay did not deliver exactly one start for the lead.")
	}
	reports := p.receivedReports()
	if len(reports) < 3 || reports[0].kind != "agent_started" || reports[0].sessionID != session ||
		reports[0].startID != p.start || reports[0].runID == "" || reports[0].number == 0 {
		t.Fatal("The raw relay trace did not begin with the matching AgentStarted before any answer.")
	}
	started := reports[0]
	var seenOutput, seenReceipt bool
	for i, report := range reports[1:] {
		if report.number <= reports[i].number || report.startID != p.start || report.runID != started.runID || report.turn != 1 {
			t.Fatal("First-turn relay reports lost their event order or start, run and turn identity.")
		}
		switch report.kind {
		case "message_delivered":
			// The written goal began the opening turn, and its receipt comes right after the start's
			// report, before any output (decision merged with wt/x6 on 2026-12-05).
			if i != 0 || report.delivery != linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN {
				t.Fatal("The goal's receipt did not follow the start's report as the beginning of the first turn.")
			}
			seenReceipt = true
		case "thread_output":
			if report.itemID == "" {
				t.Fatal("An answer report did not identify its output item.")
			}
			seenOutput = true
		case "turn_ended":
			if !seenOutput || report.turnOutcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || i+2 != len(reports) {
				t.Fatal("The first turn did not end once, after its raw answer reports.")
			}
		default:
			t.Fatal("The first turn produced an unexpected relay report.")
		}
	}
	if reports[len(reports)-1].kind != "turn_ended" {
		t.Fatal("The raw relay trace did not contain the terminal report.")
	}
	if !seenReceipt {
		t.Fatal("The raw relay trace did not contain the receipt of the goal that began the first turn.")
	}
}

func (p pairedConversation) requirePromptAttempts(t *testing.T, turns ...uint64) {
	t.Helper()
	var observed []uint64
	for _, call := range p.gate.observed("before-prompt-write") {
		if call.agent == p.agent && call.id == p.start {
			observed = append(observed, call.number)
		}
	}
	if !slices.Equal(observed, turns) {
		t.Fatal("The runner did not reach the prompt write boundary once for each accepted turn.")
	}
}

// pairedA1Script keeps the frozen scenario's exchange and redirects its files
// to the lifecycle fixture. The agent remains alive so the owner can stop it.
func pairedA1Script(t *testing.T, checkout string) func(func(string) string) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "a1.json")
	writeSprintFiveA1Scenario(t, path, checkout)
	raw, err := os.ReadFile(path)
	var scenario struct {
		Steps []map[string]json.RawMessage `json:"steps"`
	}
	if err != nil || json.Unmarshal(raw, &scenario) != nil {
		t.Fatal("Could not read the frozen growing-answer scenario.")
	}
	return func(marker func(string) string) []byte {
		script := new(itemSevenScript)
		for _, step := range scenario.Steps {
			values := make(map[string]any, len(step))
			for key, value := range step {
				switch key {
				case "wait_file", "mark_file":
					var name string
					if err := json.Unmarshal(value, &name); err != nil {
						panic("the frozen scenario marker is invalid")
					}
					values[key] = marker(name)
				case "exit":
					values["wait_file"] = marker("never")
				default:
					values[key] = value
				}
			}
			script.steps = append(script.steps, values)
		}
		return script.encode()
	}
}

func testPairedGrowingAnswer(t *testing.T) {
	requirePostgres(t)
	f := newLifecycleFixture(t, lifecycleOptions{})
	const repositoryName = "conversation-first-commit"
	checkout, err := filepath.EvalSymlinks(f.root)
	if err != nil {
		t.Fatal("Could not resolve the private repository root.")
	}
	checkout = filepath.Join(checkout, repositoryName)
	req := connect.NewRequest(&webv1.CreateRepositoryRequest{RunnerId: f.id, Name: repositoryName})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	repo, err := f.projects.CreateRepository(t.Context(), req)
	if err != nil || repo.Msg.GetFolder().GetResolvedPath() != checkout || repo.Msg.GetFolder().GetRunnerId() != f.id ||
		repo.Msg.GetRepository().GetFirstCommit() != "" || checkItemSevenUnbornMain(checkout) != nil {
		t.Fatal("The protected repository call did not create the expected unborn checkout.")
	}
	f.repositoryID = repo.Msg.GetRepository().GetId()

	scenario := pairedA1Script(t, checkout)
	model, effort := accountUsageOpus, "high"
	advertisePairedEffort(t, f, model, effort)
	level := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	// Since stage 1, part 5, only the repository agent works in the repository's checkout itself. A
	// work project's lead works in a worktree, which an unborn checkout cannot give ("The agent of a
	// repository is the lead of the repository's own project" in
	// docs/specs/2026-12-01-repositories-in-full-design.md).
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{
		Goal: pairedFirstGoal, PermissionLevel: &level, ModelId: &model, EffortId: &effort,
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
	}, func(id string, _ *linkv1.StartAgent) []byte {
		return scenario(func(name string) string { return f.marker(id, name) })
	})
	project := f.projectsSeen.waitItem(t, "the project saved by the protected call", func(project *webv1.Project) bool {
		return project.GetId() == p.project
	})
	if revision := f.leg.observeSprintFive().welcomeRevision; revision != linkRevision {
		t.Fatalf("The conversation received Welcome at revision %d, want %d.", revision, linkRevision)
	}
	if project.GetRunnerId() != f.id || project.GetRepositoryId() != f.repositoryID || project.GetFolderId() != repo.Msg.GetFolder().GetId() ||
		project.GetLeadAgentId() != p.agent || project.GetGoal() != pairedFirstGoal {
		t.Fatal("The watched project did not match the current route, selected checkout and lead.")
	}
	watch := p.threadWatch(t)
	initial := watch.initial
	if len(initial) != 1 {
		t.Fatal("The opening thread did not contain one goal before either answer release.")
	}
	requirePairedThreadText(t, initial[0], webv1.ThreadItemKind_THREAD_ITEM_KIND_USER, 1, pairedFirstGoal)
	for _, marker := range []string{"initialized", "session-open", "mode-set", "model-set", "effort-set", "goal-read"} {
		p.mark(t, marker)
	}
	p.working(t, 1)
	firstCommit := itemSevenCommit(t, checkout)
	p.release(t, "release-first")
	p.mark(t, "first-released")
	// The output filter holds the end of a text while that end could begin a registered secret, until the agent
	// writes on or the turn ends. The connection token and the machine key are registered secrets whose first
	// character is random, so the first update holds a non-empty beginning of "first" (issue 1837). The held end
	// arrives with the second text, which the check of the whole answer below covers.
	first := watch.next(t, "the next answer update")
	if shown := first.GetText(); shown == "" || !strings.HasPrefix("first", shown) {
		t.Fatal("The first answer update did not hold a beginning of the first text.")
	}
	requirePairedThreadText(t, first, webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, 1, first.GetText())
	p.release(t, "release-second")
	p.mark(t, "second-released")
	second := nextPairedAnswer(t, watch, 1, "first second")
	p.mark(t, "turn-finished")
	if first.GetNumber() != second.GetNumber() || first.GetThreadRevision() >= second.GetThreadRevision() {
		t.Fatal("The two growth steps did not update the same answer in revision order.")
	}
	if agent := p.idle(t); agent.GetPermissionLevel() != level || agent.GetModelId() != model ||
		agent.GetEffortId() != effort || agent.GetProjectId() != p.project {
		t.Fatal("The idle lead did not keep the project's selected mode, model and effort.")
	}
	items := f.thread(t, p.agent)
	if len(items) != 2 || items[1].GetNumber() != second.GetNumber() {
		t.Fatal("The saved thread did not retain one goal and one growing answer.")
	}
	requirePairedThreadText(t, items[0], webv1.ThreadItemKind_THREAD_ITEM_KIND_USER, 1, pairedFirstGoal)
	requirePairedThreadText(t, items[1], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, 1, "first second")
	p.requireOrderedStart(t, "fixture-session")
	p.requirePromptAttempts(t, 1)
	f.stopAgent(t, p.agent)
	f.log.wait(t, pairedConversationWait, "the stopped lead to release its checkout", p.agent, lifecycleStopped)
	saved := scalar[bool](t, f.db, `
SELECT r.first_commit IS NOT DISTINCT FROM $3::text AND f.first_commit IS NOT DISTINCT FROM $3::text
FROM repositories AS r JOIN repository_folders AS f ON f.repository_id=r.id
WHERE r.id=$1 AND f.id=$2`, f.repositoryID, project.GetFolderId(), firstCommit)
	if !saved {
		t.Fatal("The repository and folder did not save the first commit made in the held checkout.")
	}
}

// advertisePairedEffort gives the non-default model its choices through a real rescan.
func advertisePairedEffort(t *testing.T, f *lifecycleFixture, model, effort string) {
	t.Helper()
	f.waitChoice(t)
	session := signInSession()
	var script itemSevenScript
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.expect("session/new", nil)
	script.reply(map[string]any{"sessionId": itemSevenDescribeID,
		"configOptions": session.config("auto", session.models[0].id, "low", session.efforts)})
	script.expect("session/set_config_option", map[string]string{
		"sessionId": itemSevenDescribeID, "configId": "model", "value": model,
	})
	script.reply(map[string]any{"configOptions": session.config("auto", model, "low", session.efforts)})
	script.step("wait_file", filepath.Join(f.markers, "describe-never"))
	if writeLifecycleFile(filepath.Join(f.scripts, "describe.json"), script.encode()) != nil {
		t.Fatal("Could not advertise the chosen model's effort in the description scenario.")
	}
	req := connect.NewRequest(&webv1.ScanRunnerHarnessesRequest{Id: f.id})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.page.ScanRunnerHarnesses(t.Context(), req); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}

	ctx, cancel := fixtureContext(t, pairedConversationWait)
	defer cancel()
	watch, err := f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
	if err != nil {
		t.Fatalf("The harness choices watch did not open (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	offered := func(choice *webv1.HarnessChoice) bool {
		return choice.GetRunnerId() == f.id && choice.GetHarness() == "claude" && choice.GetDescription().GetSignedIn() &&
			slices.ContainsFunc(choice.GetDescription().GetModels(), func(option *webv1.HarnessModel) bool {
				return option.GetId() == model && slices.ContainsFunc(option.GetEfforts(), func(value *webv1.HarnessOption) bool {
					return value.GetId() == effort
				})
			})
	}
	for watch.Receive() {
		if offered(watch.Msg().GetSaved()) || slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), offered) {
			return
		}
	}
	t.Fatal("The rescanned harness choices did not offer the requested model and effort.")
}

func pairedConversationScript(f *lifecycleFixture, goal string, level linkv1.PermissionLevel,
	play func(*itemSevenScript, func(string) string),
) func(string, *linkv1.StartAgent) []byte {
	return func(id string, actual *linkv1.StartAgent) []byte {
		marker := func(name string) string { return f.marker(id, name) }
		// The script expects the lead's whole first prompt when its goal's part is the goal, which
		// is then followed by the steps of the project's first phase (issue 1894).
		prompt := goal
		if openingGoal(actual) == goal {
			prompt = actual.GetGoal()
		}
		start := &linkv1.StartAgent{ResolvedPath: f.checkout, Goal: prompt, PermissionLevel: level,
			ModelId: actual.ModelId, EffortId: actual.EffortId}
		script := lifecycleScript(start, marker, false)
		play(script, marker)
		script.step("wait_file", marker("never"))
		return script.encode()
	}
}

func pairedFinish(script *itemSevenScript, answer string) {
	if answer != "" {
		lifecycleText(script, answer)
	}
	script.reply(map[string]string{"stopReason": "end_turn"})
}

func pairedPrompt(script *itemSevenScript, message string) {
	script.expect("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": message}}})
}

func testPairedImmediateAnswer(t *testing.T) {
	requirePostgres(t)
	const goal = "paired immediate goal"
	f := newLifecycleFixture(t, lifecycleOptions{})
	prompt := f.gate.hold(t, "before-prompt-write", func(call itemSevenCall) bool { return call.number == 1 })
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{Goal: goal},
		pairedConversationScript(f, goal, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			func(script *itemSevenScript, marker func(string) string) {
				pairedFinish(script, pairedImmediateAnswer)
				script.step("mark_file", marker("immediate-answer-written"))
			}))
	call := prompt.wait(t)
	if call.agent != p.agent || call.id != p.start {
		t.Fatal("The held first prompt had the wrong agent or start.")
	}
	watch := p.threadWatch(t)
	prompt.open()
	p.mark(t, "immediate-answer-written")
	waitFor(t, pairedConversationWait, "the terminal report to reach the raw relay", func() bool {
		return len(p.forwarded(p.agent, "turn_ended")) > 0
	})
	p.requireOrderedStart(t, itemSevenSessionID)
	nextPairedAnswer(t, watch, 1, pairedImmediateAnswer)
	p.idle(t)
	items := f.thread(t, p.agent)
	if len(items) != 2 {
		t.Fatal("The immediate answer was not saved as one whole item after the goal.")
	}
	requirePairedOpening(t, items[0], goal)
	requirePairedThreadText(t, items[1], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, 1, pairedImmediateAnswer)
}

func (p pairedConversation) message(t *testing.T, key, text string) (*webv1.SendMessageResponse, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: p.agent, Text: text})
	req.Header().Set("Lgtm-Request-Key", key)
	reply, err := p.agents.SendMessage(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return reply.Msg, nil
}

func (p pairedConversation) send(t *testing.T, key, text string) *webv1.SendMessageResponse {
	t.Helper()
	reply, err := p.message(t, key, text)
	if err != nil || reply.GetTurn() <= 1 {
		t.Fatalf("The protected message call did not return a successor turn (%s).", connect.CodeOf(err))
	}
	return reply
}

func (p pairedConversation) commandCount(t *testing.T, action string) int {
	t.Helper()
	return itemSevenCount(t, p.db, "SELECT count(*) FROM link_commands WHERE machine_id=$1 AND action=$2", p.id, action)
}

func testPairedSecondMessage(t *testing.T) {
	requirePostgres(t)
	const (
		goal        = "paired replay goal"
		busyMessage = "paired busy message"
		busyAnswer  = "paired busy answer"
	)
	f := newLifecycleFixture(t, lifecycleOptions{})
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{Goal: goal},
		pairedConversationScript(f, goal, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			func(script *itemSevenScript, marker func(string) string) {
				pairedFinish(script, pairedImmediateAnswer)
				pairedPrompt(script, pairedSecondMessage)
				script.step("mark_file", marker("second-prompt-read"))
				script.step("wait_file", marker("second-answer-release"))
				pairedFinish(script, pairedSecondAnswer)
				pairedPrompt(script, busyMessage)
				pairedFinish(script, busyAnswer)
			}))
	p.idle(t)
	p.threadWatch(t)
	key := newPairedID()
	accepted := p.send(t, key, pairedSecondMessage)
	p.mark(t, "second-prompt-read")
	p.working(t, accepted.GetTurn())
	third, err := p.message(t, newPairedID(), busyMessage)
	if err != nil || third.GetTurn() != accepted.GetTurn() {
		t.Fatalf("The third message did not join the running turn (%s).", connect.CodeOf(err))
	}
	p.release(t, "second-answer-release")
	p.idle(t)

	replay, err := p.message(t, key, pairedSecondMessage)
	if err != nil || !proto.Equal(replay, accepted) {
		t.Fatalf("The keyed replay did not return the original turn (%s).", connect.CodeOf(err))
	}
	// The server sends a message during a turn as a steering command only. A runner that cannot
	// steer completes it and leaves the message waiting, and the server sends it as the prompt of
	// the next turn (Send now, in the design of the Cursor and Gemini harnesses).
	if p.commandCount(t, "start_agent") != 1 || p.commandCount(t, "prompt") != 2 || p.commandCount(t, "steer") != 1 {
		t.Fatal("The goal and two messages did not produce one start, two prompts and one steering command.")
	}
	items := f.thread(t, p.agent)
	if len(items) != 6 {
		t.Fatal("The stored conversation did not contain exactly three user messages and three answers.")
	}
	prompts := f.delivered("prompt", p.agent)
	if len(prompts) != 2 || prompts[0].startID != p.start || prompts[0].turn != accepted.GetTurn() ||
		prompts[1].startID != p.start || prompts[1].turn != items[3].GetNumber() {
		t.Fatal("The relay did not deliver exactly the accepted second prompt and then the waiting message's prompt.")
	}
	requirePairedOpening(t, items[0], goal)
	requirePairedThreadText(t, items[1], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, 1, pairedImmediateAnswer)
	requirePairedThreadText(t, items[2], webv1.ThreadItemKind_THREAD_ITEM_KIND_USER, accepted.GetTurn(), pairedSecondMessage)
	// The stand-in does not advertise steering, so the waiting message begins the next turn.
	thirdTurn := items[3].GetNumber()
	requirePairedThreadText(t, items[3], webv1.ThreadItemKind_THREAD_ITEM_KIND_USER, thirdTurn, busyMessage)
	if items[3].GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
		t.Fatal("The waiting message was not marked as having begun its own turn.")
	}
	requirePairedThreadText(t, items[4], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, accepted.GetTurn(), pairedSecondAnswer)
	requirePairedThreadText(t, items[5], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, thirdTurn, busyAnswer)
	p.requirePromptAttempts(t, 1, accepted.GetTurn(), thirdTurn)
}

func (p pairedConversation) cancel(t *testing.T, turn uint64) error {
	t.Helper()
	req := connect.NewRequest(&webv1.CancelReplyRequest{AgentId: p.agent, Turn: turn})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	_, err := p.agents.CancelReply(t.Context(), req)
	return err
}

func (p pairedConversation) requireCancelled(t *testing.T, turn uint64) *webv1.ThreadItem {
	t.Helper()
	p.idle(t)
	items := p.thread(t, p.agent)
	var notes []*webv1.ThreadItem
	for _, item := range items {
		if item.GetNote().GetKind() == webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED {
			notes = append(notes, item)
		}
	}
	if len(notes) != 1 || notes[0].GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_NOTE ||
		notes[0].GetTurn() != turn || notes[0].GetNumber() <= turn {
		t.Fatal("The saved thread did not contain one cancellation note for the exact turn.")
	}
	var matches int
	for _, report := range p.receivedReports("turn_ended") {
		if report.startID == p.start && report.turn == turn &&
			report.turnOutcome == linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED {
			matches++
		}
	}
	if matches != 1 {
		t.Fatal("The relay did not receive exactly one cancellation report for the turn.")
	}
	return notes[0]
}

func (p pairedConversation) requireSuccessor(t *testing.T, turn uint64, cancelled *webv1.ThreadItem, turns int) {
	t.Helper()
	// The agent can still read as idle from before the successor, so the end of the successor's own
	// turn and its saved answer come first.
	waitFor(t, pairedConversationWait, "the successor to end its turn with a saved answer", func() bool {
		return slices.ContainsFunc(p.receivedReports("turn_ended"), func(report sprintFiveRelayReport) bool { return report.turn == turn }) &&
			len(sprintFiveAgentItems(p.thread(t, p.agent), turn)) > 0
	})
	p.idle(t)
	items := p.thread(t, p.agent)
	answers := sprintFiveAgentItems(items, turn)
	if len(answers) != 1 || answers[0].GetNumber() <= cancelled.GetNumber() {
		t.Fatal("The saved successor did not answer once after the cancellation note.")
	}
	requirePairedThreadText(t, answers[0], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, turn, pairedSuccessorAnswer)
	reports := p.receivedReports("agent_started", "turn_ended")
	if len(reports) != turns+1 {
		t.Fatal("The successor did not reuse one started session with the expected turns.")
	}
	started, last := reports[0], reports[len(reports)-1]
	if started.kind != "agent_started" || started.sessionID != itemSevenSessionID || last.kind != "turn_ended" ||
		last.startID != p.start || last.runID != started.runID || last.turn != turn ||
		last.turnOutcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || p.commandCount(t, "start_agent") != 1 {
		t.Fatal("The successor did not finish in the exact original run and session.")
	}
}

func testPairedCancelWritten(t *testing.T) {
	requirePostgres(t)
	const goal = "paired written cancellation goal"
	f := newLifecycleFixture(t, lifecycleOptions{})
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{Goal: goal},
		pairedConversationScript(f, goal, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			func(script *itemSevenScript, marker func(string) string) {
				script.expect("session/cancel", map[string]string{"sessionId": itemSevenSessionID})
				script.step("mark_file", marker("cancel-frame-read"))
				script.reply(map[string]string{"stopReason": "cancelled"})
				pairedPrompt(script, pairedSuccessor)
				script.step("mark_file", marker("successor-read"))
				script.step("wait_file", marker("finish-successor"))
				pairedFinish(script, pairedSuccessorAnswer)
			}))
	p.mark(t, "goal-read")
	p.working(t, 1)
	p.threadWatch(t)
	f.cancelReply(t, p.agent, 1)
	p.mark(t, "cancel-frame-read")
	note := p.requireCancelled(t, 1)
	turn := p.send(t, newPairedID(), pairedSuccessor).GetTurn()
	p.mark(t, "successor-read")
	p.working(t, turn)
	f.cancelReply(t, p.agent, 1)
	if p.commandCount(t, "cancel_turn") != 1 {
		t.Fatal("Repeating cancellation of the older turn queued a command while its successor was active.")
	}
	requireItemSevenRefusal(t, p.cancel(t, turn+100), connect.CodeNotFound, "The turn was not found.", "Cancellation of an unknown turn")
	p.working(t, turn)
	p.release(t, "finish-successor")
	p.requireSuccessor(t, turn, note, 2)
	cancellations := p.delivered("cancel_turn", p.agent)
	if len(cancellations) != 1 || cancellations[0].turn != 1 || cancellations[0].startID != p.start {
		t.Fatal("The relay did not deliver exactly one cancellation of the written turn.")
	}
}

func testPairedCancelUnwritten(t *testing.T) {
	requirePostgres(t)
	const goal = "paired unwritten cancellation goal"
	f := newLifecycleFixture(t, lifecycleOptions{})
	hold := f.gate.hold(t, "before-prompt-write", func(call itemSevenCall) bool { return call.number > 1 })
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{Goal: goal},
		pairedConversationScript(f, goal, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			func(script *itemSevenScript, marker func(string) string) {
				pairedFinish(script, pairedImmediateAnswer)
				pairedPrompt(script, pairedSuccessor)
				script.step("mark_file", marker("successor-after-withheld-prompt"))
				pairedFinish(script, pairedSuccessorAnswer)
			}))
	p.idle(t)
	p.threadWatch(t)
	turn := p.send(t, newPairedID(), "paired prompt that must be withheld").GetTurn()
	call := hold.wait(t)
	if call.agent != p.agent || call.id != p.start || call.number != turn {
		t.Fatal("The prompt checkpoint did not hold the exact established turn.")
	}
	p.working(t, turn)
	f.cancelReply(t, p.agent, turn)
	note := p.requireCancelled(t, turn)
	cancel := p.delivered("cancel_turn", p.agent)
	if len(cancel) != 1 || cancel[0].turn != turn || cancel[0].startID != p.start {
		t.Fatal("The relay did not deliver cancellation of the exact held prompt.")
	}
	hold.open()
	prompts := p.delivered("prompt", p.agent)
	if len(prompts) != 1 || prompts[0].turn != turn {
		t.Fatal("The relay did not deliver the prompt that reached the write checkpoint.")
	}
	var outcome string
	waitFor(t, pairedConversationWait, "the withheld prompt command to settle", func() bool {
		outcome = itemSevenCommandOutcome(t, p.db, prompts[0].commandID)
		return outcome != ""
	})
	if outcome == "done" {
		t.Fatal("The runner reported writing the prompt withheld by cancellation.")
	}
	// The cancellation closed the turn before the prompt failed, and the message still reads as not
	// delivered (finding M1 of the review of w9-paired, from the merge of wt/x6 on 2026-12-05).
	withheld := slices.IndexFunc(p.thread(t, p.agent), func(item *webv1.ThreadItem) bool {
		return item.GetNumber() == turn && item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER &&
			item.GetDelivery() == webv1.MessageDelivery_MESSAGE_DELIVERY_NOT_DELIVERED
	})
	if withheld < 0 {
		t.Fatal("The message of the prompt withheld by cancellation did not read as not delivered after the failed prompt.")
	}
	successor := p.send(t, newPairedID(), pairedSuccessor).GetTurn()
	p.mark(t, "successor-after-withheld-prompt")
	p.requireSuccessor(t, successor, note, 3)
	if len(sprintFiveAgentItems(p.thread(t, p.agent), turn)) != 0 {
		t.Fatal("The withheld prompt produced a saved answer.")
	}
}

func testPairedCancelBeforeStartApplied(t *testing.T) {
	requirePostgres(t)
	const goal = "paired start application goal"
	f := newLifecycleFixture(t, lifecycleOptions{})
	hold := f.gate.hold(t, "before-agent-started-buffered", nil)
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{Goal: goal},
		pairedConversationScript(f, goal, linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			func(script *itemSevenScript, marker func(string) string) {
				script.step("wait_file", marker("start-answer-release"))
				pairedFinish(script, pairedImmediateAnswer)
			}))
	call := hold.wait(t)
	if call.agent != p.agent || call.id != p.start || call.number != 0 {
		t.Fatal("The checkpoint did not hold the matching unnumbered start report.")
	}
	p.mark(t, "goal-read")
	f.log.wait(t, pairedConversationWait, "the lead to remain starting with the report held", p.agent, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STARTING
	})
	watch := p.threadWatch(t)
	f.cancelReply(t, p.agent, 1)
	if p.commandCount(t, "cancel_turn") != 0 || len(p.delivered("cancel_turn", p.agent)) != 0 {
		t.Fatal("The server queued cancellation before the lead's start was applied.")
	}
	hold.open()
	p.working(t, 1)
	p.release(t, "start-answer-release")
	nextPairedAnswer(t, watch, 1, pairedImmediateAnswer)
	p.idle(t)
	p.requireOrderedStart(t, itemSevenSessionID)
}

func testPairedPermission(t *testing.T, level *webv1.PermissionLevel, mode string, offerRefusal bool) {
	requirePostgres(t)
	const goal = "paired permission goal"
	const subject = "Inspect [redacted] in the checkout"
	f := newLifecycleFixture(t, lifecycleOptions{})
	private := sprintFiveOutputFirstSignIn[0]
	credentials, err := json.Marshal(map[string]map[string]string{"claudeAiOauth": {"accessToken": private}})
	if err != nil || writeLifecycleFile(f.tools.SignInPath, credentials) != nil {
		t.Fatal("Could not plant the synthetic sign-in value.")
	}
	expectedLevel := webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	wireLevel := linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	if level != nil {
		expectedLevel = *level
		wireLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	}
	p := openPairedConversation(t, f, &webv1.CreateProjectRequest{Goal: goal, PermissionLevel: level},
		pairedConversationScript(f, goal, wireLevel, func(script *itemSevenScript, marker func(string) string) {
			script.step("wait_file", marker("permission-release"))
			options := []map[string]string{
				{"optionId": "approve", "name": "Approve", "kind": "allow_once"},
				{"optionId": "deny-always", "name": "Deny always", "kind": "reject_always"},
			}
			outcome := map[string]string{"outcome": "cancelled"}
			if offerRefusal {
				options = append(options, map[string]string{"optionId": "deny-once", "name": "Deny once", "kind": "reject_once"})
				outcome = map[string]string{"outcome": "selected", "optionId": "deny-once"}
			}
			script.step("write_frame", map[string]any{
				"jsonrpc": "2.0", "id": "paired-permission", "method": "session/request_permission",
				"params": map[string]any{
					"sessionId": itemSevenSessionID, "options": options,
					"toolCall": map[string]string{"toolCallId": "paired-inspect", "title": "Inspect " + private + " in the checkout"},
				},
			})
			script.step("expect_response", map[string]any{"outcome": outcome})
			script.step("mark_file", marker("permission-reply-matched"))
			pairedFinish(script, pairedImmediateAnswer)
		}))
	p.mark(t, "goal-read")
	p.working(t, 1)
	if got := scalar[string](t, f.db, "SELECT mode_id FROM agents WHERE id=$1", p.agent); got != mode ||
		p.log.latest(p.agent).GetPermissionLevel() != expectedLevel {
		t.Fatal("The applied start did not record the expected mode selected before the goal.")
	}
	watch := p.threadWatch(t)
	p.release(t, "permission-release")
	p.mark(t, "permission-reply-matched")
	note := watch.next(t, "the permission refusal note")
	if note.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_NOTE || note.GetTurn() != 1 || note.GetNumber() <= 1 ||
		note.GetNote().GetKind() != webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED || note.GetNote().GetSubject() != subject {
		t.Fatal("The permission note did not contain the fixed kind, turn and masked subject after the goal.")
	}
	answer := nextPairedAnswer(t, watch, 1, pairedImmediateAnswer)
	if answer.GetNumber() <= note.GetNumber() || answer.GetThreadRevision() <= note.GetThreadRevision() {
		t.Fatal("The permission refusal note was not ordered before the answer.")
	}
	p.idle(t)
	items := p.thread(t, p.agent)
	if len(items) != 3 || items[1].GetNumber() != note.GetNumber() || items[1].GetTurn() != note.GetTurn() ||
		!proto.Equal(items[1].GetNote(), note.GetNote()) {
		t.Fatal("The saved thread did not retain exactly one observed permission refusal between the goal and answer.")
	}
	requirePairedOpening(t, items[0], goal)
	requirePairedThreadText(t, items[2], webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT, 1, pairedImmediateAnswer)
}
