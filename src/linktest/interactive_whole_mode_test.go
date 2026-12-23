package linktest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestInteractiveWholeMode is the paired check of the whole interactive mode, as the section "How
// this design is proven done" of docs/specs/2026-12-04-interactive-parity-design.md states it. It
// joins the steps that the other TestInteractive checks prove one by one into one story of a team,
// and asserts at the end what the owner would see.
//
//  1. The owner saved Interactive for Claude Code, so the lead of a new project starts in the
//     interactive mode (rule 7). Its program calls start_worker twice in its first turn, and both
//     builders start in the ACP mode.
//  2. Builder A asks to run make check. The owner allows it on the card and keeps a rule of the
//     project for the command. Builder A requests review on the board and ends its turn.
//  3. Meanwhile the owner types a prompt into the lead's terminal page, and submits it after the
//     handoff of builder A reached the keeper. The keeper does not type into the owner's draft
//     (rule 12). The owner's prompt is a turn of the lead (rule 15), and builder A's handoff follows in its own turn, with its receipt.
//  4. Builder B asks to run make check too, and the rule answers it. Builder B's handoff reaches the
//     idle lead in its own turn.
//  5. The lead changes to the ACP mode and back (rules 2 to 5). An ignored file of its checkout is
//     kept through both changes, and each start resumes the same session.
//  6. A message of the owner reaches the resumed program with its receipt and is answered in its
//     own turn (rule 10 and the section "Delivery receipt").
//  7. The owner sees the lead's thread in the order of these events, every message delivered and
//     none with a note that it did not reach the agent, the three agents idle in their modes, and
//     no open request.
//
// The case starts a real server and runner beside the stand-in, whose interactive part is
// testdata/stand-in/native.go with native_mode.go and native_hooks.go. It joins seven steps that
// wait for each other, so it takes about 21 seconds, a little over the budget of a new check. It
// waits for no limit of the product.
func TestInteractiveWholeMode(t *testing.T) {
	t.Parallel()
	const (
		taskA, taskB     = "x6 builder a task", "x6 builder b task"
		reviewA, reviewB = "Review the checks from builder A.", "Review the checks from builder B."
		owner            = "x6 the owner's prompt in the terminal"
		message          = "x6 the owner's message after the changes"
		ignored          = "x6-cache"
	)
	f := newInteractiveFixture(t)
	runModeSaveInteractive(t, f)
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := requests.SetPermissionSettings(t.Context(), keyed(&webv1.SetPermissionSettingsRequest{Settings: &webv1.PermissionSettings{
		LeadLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, WorkerLevel: webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		RulesAnswer: true,
	}})); err != nil {
		t.Fatalf("The server refused the permission settings (%s).", connect.CodeOf(err))
	}
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := runModeResumable(f.config(id), start)
		switch openingGoal(start) {
		case taskA:
			config.Turns = [][]sprintSevenAction{{
				stageOneAsk("a-check", stageOneClaudeCommand("toolu_x6_a", "make check")),
				sevenCall(sprintSevenCall{Tool: "post", Result: "handoff", Arguments: map[string]any{"to_lead": true, "kind": "handoff", "action_required": true, "text": reviewA}}),
				sevenText("The checks finished."),
			}}
		case taskB:
			config.Turns = [][]sprintSevenAction{{
				sevenWait("b-go"),
				stageOneAsk("b-check", stageOneClaudeCommand("toolu_x6_b", "make check")),
				sevenCall(sprintSevenCall{Tool: "post", Result: "handoff", Arguments: map[string]any{"to_lead": true, "kind": "handoff", "action_required": true, "text": reviewB}}),
				sevenText("The checks finished."),
			}}
		}
		return config
	}

	// Step 1: the interactive lead starts two ACP builders.
	var calls []string
	for _, task := range []string{taskA, taskB} {
		arguments, err := json.Marshal(modelPolicyWorkerArguments("builder", task))
		if err != nil {
			t.Fatal(err)
		}
		calls = append(calls, "call start_worker "+string(arguments))
	}
	lead, leadStart, _ := f.createLead(t, strings.Join(calls, "; "))
	defer explainDelivery(t, f, lead)()
	_, native := f.startAgentOf(t, lead)
	if native.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || native.GetTerminalId() == "" {
		t.Fatalf("The lead started in %v, want the saved Interactive with a terminal.", native.GetRunMode())
	}
	if answers := wholeModeCalls(t, f.scripts, "start_worker", 2); answers[0].IsError || answers[1].IsError {
		t.Fatalf("The interactive lead's start_worker calls answered %+v.", answers)
	}
	builderA := f.workerWithTask(t, lead, taskA).GetId()
	builderB := f.workerWithTask(t, lead, taskB).GetId()
	defer runModeExplain(t, f, builderA)()
	defer runModeExplain(t, f, builderB)()
	startA, commandA := f.startAgentOf(t, builderA)
	startB, commandB := f.startAgentOf(t, builderB)
	for _, command := range []*linkv1.StartAgent{commandA, commandB} {
		if command.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || command.TerminalId != nil {
			t.Fatalf("A builder of the interactive lead started in %v, want the ACP mode (rule 7).", command.GetRunMode())
		}
	}
	f.log.wait(t, runModeChangeWait, "the lead to finish its first turn", lead, sprintFiveIdle)
	opening := runModePrompts(t, f.scripts)
	if len(opening) != 1 {
		t.Fatalf("After its first turn, the lead's program read %q, want only its opening input.", opening)
	}

	// Step 3, first half: the owner's page of the lead's terminal holds a draft.
	page := (&restCFixture{terminals: lgtmv1connect.NewTerminalServiceClient(wholeModeStreaming(f), f.server.URL)}).attach(t, native.GetTerminalId())
	// The page sends its keys without holding the terminal, as the website does for a terminal that
	// names an agent (rule 9).
	if err := page.write(t, owner); err != nil {
		t.Fatalf("The lead's terminal refused the owner's keys: %v (rule 9).", err)
	}
	page.wait(t, owner, "the owner's draft in the lead's program")

	// Step 2: the owner allows builder A's request and keeps a rule for the command.
	checkA := stageOneWaitRequest(t, requests, "builder A's request to run make check", stageOneOpen(stageOneCommand(builderA, "make check")))
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: checkA.GetId(),
		Answer:     &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_ALLOW},
		RuleOption: stageOneRuleOption(t, checkA, func(m *webv1.RuleMatch) bool { return m.GetCommand() == "make check" }),
	}); err != nil {
		t.Fatalf("The server refused the owner's answer with a rule (%s: %v).", connect.CodeOf(err), err)
	}
	f.waitMarker(t, startA, "a-check")
	if step := readSprintSevenFile[stageOneStepRecord](t, f.marker(startA, "a-check")); step.Option != "allow-once" {
		t.Fatalf("Builder A's make check received %q, want allow-once from the owner's card.", step.Option)
	}

	// Step 3, second half: builder A's handoff reaches the lead's keeper, which stops at its gate of
	// the editor because the input box holds the owner's draft (rule 12).
	var handoffANumber uint64
	f.waitThread(t, lead, "builder A's handoff to appear in the lead's thread", func(items []*webv1.ThreadItem) bool {
		handoffs := sprintSevenNotices(items, builderA)
		if len(handoffs) != 1 {
			return false
		}
		handoffANumber = handoffs[0].GetNumber()
		return true
	})
	interactiveCheckpoint(t, f, "native-prompt-waits-for-editor", lead, func(number uint64) bool { return number == handoffANumber })
	draftAt := interactiveRequireDraft(t, f.scripts, owner)
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, opening) {
		t.Fatalf("While the owner's draft was in the input box, the lead's program read %q, want only its opening input (rule 12).", prompts)
	}
	if err := page.write(t, "\r"); err != nil {
		t.Fatalf("The lead's terminal refused the owner's Return: %v.", err)
	}
	var handoffA *webv1.ThreadItem
	f.waitThread(t, lead, "the owner's turn and the turn of builder A's handoff to end with their answers", func(items []*webv1.ThreadItem) bool {
		turn := wholeModeOwnerTurn(items, owner)
		handoffs := sprintSevenNotices(items, builderA)
		if turn == 0 || len(handoffs) != 1 || !wholeModeAnswered(items, turn, "answer to "+owner) {
			return false
		}
		handoffA = handoffs[0]
		return wholeModeAnswered(items, handoffA.GetNumber(), reviewA)
	})
	if !strings.Contains(handoffA.GetText(), reviewA) || handoffA.GetDelivery() != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
		t.Fatalf("Builder A's handoff is %q with the delivery %v, want builder A's request in a turn of its own.", handoffA.GetText(), handoffA.GetDelivery())
	}
	f.log.wait(t, runModeChangeWait, "the lead to be idle after builder A's handoff", lead, sprintFiveIdle)
	if next := interactiveEditor(t, f.scripts)[draftAt]; next != (interactiveEditorEntry{Text: owner, Submitted: true}) {
		t.Fatalf("The editor's next change after the owner's draft is %+v, want the owner's Return of the draft as it was.", next)
	}

	// Step 4: the rule answers builder B's request.
	f.release(t, startB, "b-go")
	byRule := stageOneWaitRequest(t, requests, "builder B's request answered by the rule",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED_BY_RULE, stageOneCommand(builderB, "make check")))
	if byRule.GetAnswer().GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_RULE {
		t.Fatalf("Builder B's request names %v as its answerer, want the rule.", byRule.GetAnswer().GetBy())
	}
	f.waitMarker(t, startB, "b-check")
	if step := readSprintSevenFile[stageOneStepRecord](t, f.marker(startB, "b-check")); step.Option != "allow-once" {
		t.Fatalf("Builder B's make check received %q, want allow-once from the rule.", step.Option)
	}
	f.waitThread(t, lead, "the turn of builder B's handoff to end with its answer", func(items []*webv1.ThreadItem) bool {
		handoffs := sprintSevenNotices(items, builderB)
		return len(handoffs) == 1 && wholeModeAnswered(items, handoffs[0].GetNumber(), reviewB)
	})
	f.log.wait(t, runModeChangeWait, "the lead to be idle after builder B's handoff", lead, sprintFiveIdle)
	before := runModePrompts(t, f.scripts)
	if len(before) != 4 || before[1] != owner || !strings.Contains(before[2], reviewA) || !strings.Contains(before[3], reviewB) {
		t.Fatalf("The lead's program read %q, want its opening input, the owner's prompt and the two handoffs once each.", before)
	}

	// Step 5: the lead changes to the ACP mode and back, and keeps its ignored file.
	folder := f.folder(leadStart)
	common := sprintSevenGit(t, folder, "rev-parse", "--path-format=absolute", "--git-common-dir")
	exclude := filepath.Join(common, "info", "exclude")
	if os.MkdirAll(filepath.Dir(exclude), 0o700) != nil {
		t.Fatal("Could not make the folder of the exclude file.")
	}
	file, err := os.OpenFile(exclude, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal("Could not open the exclude file.")
	}
	_, _ = file.WriteString("\n" + ignored + "\n")
	_ = file.Close()
	cache := filepath.Join(folder, ignored)
	if os.WriteFile(cache, []byte("kept"), 0o600) != nil {
		t.Fatal("Could not write the ignored file.")
	}
	if status := sprintSevenGit(t, folder, "status", "--porcelain"); status != "" {
		t.Fatalf("The lead's checkout is not clean apart from its ignored file: %q.", status)
	}
	requireIgnored := func(when string) {
		t.Helper()
		if data, err := os.ReadFile(cache); err != nil || string(data) != "kept" {
			t.Fatalf("The ignored file of the lead's checkout is gone %s (rule 5).", when)
		}
	}
	session := scalar[string](t, f.db, "SELECT session_id FROM agents WHERE id = $1", lead)
	runModeChange(t, f.agents, lead, webv1.RunMode_RUN_MODE_ACP)
	f.log.wait(t, runModeChangeWait, "the lead in the ACP mode", lead, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_ACP && agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE &&
			sprintFiveIdle(agent)
	})
	_, acp := f.startAgentOf(t, lead)
	if acp.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || acp.GetResumeSessionId() != session || acp.GetGoal() != "" ||
		acp.GetWriterFence() <= native.GetWriterFence() {
		t.Fatalf("The change to the ACP mode did not resume the session %s without a turn and with a grown fence: %v.", session, acp)
	}
	requireIgnored("after the change to the ACP mode")
	runModeChange(t, f.agents, lead, webv1.RunMode_RUN_MODE_INTERACTIVE)
	f.log.wait(t, runModeChangeWait, "the lead back in the interactive mode", lead, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE && agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE &&
			sprintFiveIdle(agent)
	})
	_, resumed := f.startAgentOf(t, lead)
	if resumed.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || resumed.GetResumeSessionId() != session || resumed.GetGoal() != "" ||
		resumed.GetWriterFence() <= acp.GetWriterFence() {
		t.Fatalf("The change back did not resume the session %s in the program without a turn and with a grown fence: %v.", session, resumed)
	}
	requireIgnored("after the change back to the interactive mode")

	// Step 6: a message reaches the resumed program with its receipt and is answered in its own turn.
	// The relay holds the lead's next report of a delivery, which is the message's receipt: the
	// message reads as sent while the receipt is held, and as begun once the server has it (rule 5
	// of "Delivery receipt").
	receipt := f.holds.hold(t, lead, "message_delivered")
	item := sendDelivery(t, f, lead, message)
	held := receipt.wait(t)
	if report, ok := lifecycleReceived(f.allLegs(), held); !ok || report.turn != uint64(item) {
		t.Fatalf("The relay held the report %+v, want the receipt of the message %d.", report, item)
	}
	delivery := func() string {
		return scalar[string](t, f.db, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2", lead, item)
	}
	if got := delivery(); got != "sent" {
		t.Fatalf("While its receipt is held, the message reads %q, want sent.", got)
	}
	receipt.open()
	waitFor(t, runModeChangeWait, "the message to be answered in its own turn", func() bool {
		return turnAnswer(t, f, lead, item) == "answer to "+message
	})
	f.log.wait(t, runModeChangeWait, "the lead to be idle after the message", lead, sprintFiveIdle)
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, []string{message}) {
		t.Fatalf("The resumed program read %q, want the message once.", prompts)
	}
	// The receipt is the program's prompt hook that names the message as the keeper typed it, with
	// nothing added, and the machine reported it before any output of the message's turn.
	if receipts := interactiveReceipts(t, f.scripts, message); receipts != 1 {
		t.Fatalf("The program's prompt hooks name the message %d times, want once.", receipts)
	}
	if got := delivery(); got != "began_turn" {
		t.Fatalf("After its receipt, the message reads %q, want began_turn.", got)
	}
	for _, leg := range f.allLegs() {
		for _, report := range leg.observeSprintFive().reports {
			if report.stage == "received" && report.kind == "thread_output" && report.agentID == lead && report.turn == uint64(item) && report.number < held {
				t.Fatalf("The output %d of the message's turn came before its receipt %d.", report.number, held)
			}
		}
	}
	// Each builder's task is the goal of its start in the ACP mode, which began the builder's first
	// turn with its receipt (finding 1 of the second review of x6).
	for _, builder := range []string{builderA, builderB} {
		if got := scalar[string](t, f.db, `
SELECT coalesce(string_agg(coalesce(delivery, '') || ' ' || text, ', ' ORDER BY number), '') FROM thread_items
WHERE agent_id = $1 AND kind = 'user'`, builder); got != "began_turn "+map[string]string{builderA: taskA, builderB: taskB}[builder] {
			t.Fatalf("The builder %s's messages are %q, want its task as its goal, begun.", builder, got)
		}
	}
	// The builders receive no prompt: each one's task is the goal of its start. Each prompt to the
	// lead went out once, in one attempt, and ended as done, because the keeper had its receipt
	// within the deadline; a prompt without a receipt is withheld and sent again (rule 6 of
	// "Delivery receipt").
	prompts := f.delivered("prompt", lead)
	waitFor(t, runModeChangeWait, "the results of the prompts to the lead", func() bool {
		return scalar[bool](t, f.db, "SELECT NOT EXISTS (SELECT FROM link_commands WHERE action = 'prompt' AND outcome IS NULL)")
	})
	if got := scalar[string](t, f.db, "SELECT coalesce(string_agg(outcome || ' ' || attempt, ', ' ORDER BY seq), '') FROM link_commands WHERE action = 'prompt'"); len(prompts) != 3 ||
		got != "done 1, done 1, done 1" {
		t.Fatalf("The server sent %d prompts to the lead, and its prompts ended as %q, want the two handoffs and the message, each done in its first attempt.", len(prompts), got)
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM agent_waiting_messages)") {
		t.Fatal("A message still waits at the server.")
	}

	// Step 7: what the owner sees, as one ordered snapshot of the lead's thread with its messages
	// and the program's answers.
	items := f.thread(t, lead)
	labels := map[uint64]string{}
	var snapshot []string
	for _, item := range items {
		switch item.GetKind() {
		case webv1.ThreadItemKind_THREAD_ITEM_KIND_USER:
			label := goalPart(item.GetText())
			if item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT && item.GetPostId() != "" {
				label = "handoff of " + map[string]string{builderA: "A", builderB: "B"}[item.GetOriginAgentId()]
			}
			labels[item.GetNumber()] = label
			snapshot = append(snapshot, fmt.Sprintf("%s %v", label, item.GetDelivery()))
		case webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT:
			snapshot = append(snapshot, fmt.Sprintf("answer in the turn of %s: %t", labels[item.GetTurn()], wholeModeAnswerOf(items, item, opening[0])))
		}
	}
	// The handoff of builder A was stored when builder A finished, before the owner submitted the
	// prompt that it waited behind, so it keeps that place in the thread, and its answer follows the
	// answer to the owner's prompt. The keeper reported each delivery that began a turn on its
	// receipt (rule 5 of "Delivery receipt"): the goal, both handoffs and the message. The owner's
	// prompt in the terminal is no delivery of the server and keeps "sent". The website shows no
	// delivery, only a note of a message that did not reach the agent.
	sent, began := webv1.MessageDelivery_MESSAGE_DELIVERY_SENT.String(), webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN.String()
	goal := strings.Join(calls, "; ")
	if want := []string{
		goal + " " + began, "answer in the turn of " + goal + ": true",
		"handoff of A " + began,
		owner + " " + sent, "answer in the turn of " + owner + ": true",
		"answer in the turn of handoff of A: true",
		"handoff of B " + began, "answer in the turn of handoff of B: true",
		message + " " + began, "answer in the turn of " + message + ": true",
	}; !slices.Equal(snapshot, want) {
		t.Fatalf("The lead's thread reads\n%s\nwant\n%s", strings.Join(snapshot, "\n"), strings.Join(want, "\n"))
	}
	for _, item := range items {
		if item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetTurn() != item.GetNumber() {
			t.Fatalf("The message %d of the lead's thread is in turn %d, want a turn of its own.", item.GetNumber(), item.GetTurn())
		}
		if item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_NOTE {
			t.Fatalf("The lead's thread holds the note %v.", item.GetNote())
		}
	}
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM thread_items WHERE kind = 'note'"); got != 0 {
		t.Fatalf("The threads hold %d notes, want none.", got)
	}
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM requests WHERE open"); got != 0 {
		t.Fatalf("%d requests are open, want none.", got)
	}
	for _, agent := range []struct {
		id   string
		mode webv1.RunMode
	}{{lead, webv1.RunMode_RUN_MODE_INTERACTIVE}, {builderA, webv1.RunMode_RUN_MODE_ACP}, {builderB, webv1.RunMode_RUN_MODE_ACP}} {
		// The contract reads an unspecified run mode as ACP and an unspecified change as none.
		seen := f.log.latest(agent.id)
		mode, change := seen.GetRunMode(), seen.GetRunModeChange()
		if mode == webv1.RunMode_RUN_MODE_UNSPECIFIED {
			mode = webv1.RunMode_RUN_MODE_ACP
		}
		if change == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_UNSPECIFIED {
			change = webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
		}
		if !sprintFiveIdle(seen) || mode != agent.mode || change != webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE || seen.TerminalDialog != nil {
			t.Fatalf("The agent %s is %v in %v with the change %v and the dialog %q, want idle in %v with no change and no dialog.",
				agent.id, seen.GetState(), mode, change, seen.GetTerminalDialog(), agent.mode)
		}
	}
	if ended := runModeEnded(t, f.scripts); len(ended) != 0 {
		t.Fatalf("The resumed program ended with %q.", ended)
	}
}

// wholeModeAnswerOf says whether an agent's text is the stand-in program's answer to the message
// that opened its turn. The program answers "answer to" and the text that it read, which is the
// opening input for the goal.
func wholeModeAnswerOf(items []*webv1.ThreadItem, answer *webv1.ThreadItem, opening string) bool {
	for _, item := range items {
		if item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetNumber() == answer.GetTurn() {
			read := item.GetText()
			if item.GetNumber() == 1 {
				read = opening
			}
			return answer.GetText() == "answer to "+read
		}
	}
	return false
}

// interactiveCheckpoint waits until the runner reached a named checkpoint for an agent with a number
// that matches, and returns that call. The checkpoints of the interactive keeper are
// native-steer-admitted, with the item that waits in the keeper's inbox for a hook, and
// native-prompt-waits-for-editor, with the item that the keeper does not type because the input
// box holds a draft.
func interactiveCheckpoint(t *testing.T, f *accountUsageFixture, name, agent string, number func(uint64) bool) itemSevenCall {
	t.Helper()
	var found itemSevenCall
	waitFor(t, runModeChangeWait, "the keeper to reach its checkpoint "+name, func() bool {
		for _, call := range f.gate.observed(name) {
			if call.agent == agent && number(call.number) {
				found = call
				return true
			}
		}
		return false
	})
	return found
}

// interactiveEditorEntry is one line of native-editor-<session>.jsonl of the stand-in: the editor's
// text after a key, or the text that a Return submitted.
type interactiveEditorEntry struct {
	Text      string `json:"text"`
	Submitted bool   `json:"submitted,omitempty"`
}

// interactiveEditor reads the editor's log of the stand-in's interactive program. A check runs one
// interactive program, whose resumed starts keep its session and its log.
func interactiveEditor(t *testing.T, scripts string) []interactiveEditorEntry {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(scripts, "native-editor-*.jsonl"))
	if len(found) != 1 {
		t.Fatalf("The stand-in wrote %d logs of an editor, want one.", len(found))
	}
	file, err := os.Open(found[0])
	if err != nil {
		t.Fatal("Could not open the editor's log.")
	}
	defer file.Close()
	var entries []interactiveEditorEntry
	lines := bufio.NewScanner(file)
	lines.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for lines.Scan() {
		var entry interactiveEditorEntry
		if json.Unmarshal(lines.Bytes(), &entry) != nil {
			t.Fatalf("The editor's log holds the line %q.", lines.Text())
		}
		entries = append(entries, entry)
	}
	return entries
}

// interactiveRequireDraft checks that the editor holds exactly the draft, and that every change
// since the program's last submission typed the draft's next part, so that nothing else wrote into
// the input box. It returns the number of the log's entries.
func interactiveRequireDraft(t *testing.T, scripts, draft string) int {
	t.Helper()
	entries := interactiveEditor(t, scripts)
	start := 0
	for i, entry := range entries {
		if entry.Submitted {
			start = i + 1
		}
	}
	typed := entries[start:]
	for i, entry := range typed {
		if !strings.HasPrefix(draft, entry.Text) || i > 0 && len(entry.Text) <= len(typed[i-1].Text) {
			t.Fatalf("The editor's changes since the last submission are %+v, want only the draft %q typed in order.", typed, draft)
		}
	}
	if len(typed) == 0 || typed[len(typed)-1].Text != draft {
		t.Fatalf("The editor's changes since the last submission are %+v, want the input box to hold %q.", typed, draft)
	}
	return len(entries)
}

// interactiveReceipts counts the program's prompt hooks that name the text exactly as the keeper
// typed it, from the trace hooks-<session>.json.
func interactiveReceipts(t *testing.T, scripts, text string) int {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(scripts, "hooks-*.json"))
	count := 0
	for _, path := range found {
		var trace []struct {
			Event  string `json:"event"`
			Prompt string `json:"prompt"`
		}
		if data, err := os.ReadFile(path); err != nil || json.Unmarshal(data, &trace) != nil {
			t.Fatal("Could not read the program's trace of its hooks.")
		}
		for _, hook := range trace {
			if hook.Event == "UserPromptSubmit" && hook.Prompt == text {
				count++
			}
		}
	}
	return count
}

// wholeModeStreaming is the server's runner without a time limit, for a page's attachment.
func wholeModeStreaming(f *accountUsageFixture) connect.HTTPClient {
	http := *f.server.HTTPClient
	http.Timeout = 0
	return &http
}

// wholeModeOwnerTurn returns the turn of the owner's message with the text, or 0.
func wholeModeOwnerTurn(items []*webv1.ThreadItem, text string) uint64 {
	for _, item := range items {
		if item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER &&
			item.GetText() == text {
			return item.GetTurn()
		}
	}
	return 0
}

// wholeModeAnswered says whether the agent's text in a turn holds the answer.
func wholeModeAnswered(items []*webv1.ThreadItem, turn uint64, answer string) bool {
	return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
		return item.GetTurn() == turn && item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT && strings.Contains(item.GetText(), answer)
	})
}

// wholeModeCalls waits for the answers to the stand-in program's calls of a tool, n of them.
func wholeModeCalls(t *testing.T, scripts, tool string, n int) []nativeCallAnswer {
	t.Helper()
	var answers []nativeCallAnswer
	waitFor(t, runModeChangeWait, fmt.Sprintf("the interactive program's %d calls of %s", n, tool), func() bool {
		answers = nil
		found, _ := filepath.Glob(filepath.Join(scripts, "native-calls-*.jsonl"))
		for _, path := range found {
			file, err := os.Open(path)
			if err != nil {
				continue
			}
			lines := bufio.NewScanner(file)
			for lines.Scan() {
				var answer nativeCallAnswer
				if json.Unmarshal(lines.Bytes(), &answer) == nil && answer.Tool == tool {
					answers = append(answers, answer)
				}
			}
			_ = file.Close()
		}
		return len(answers) >= n
	})
	return answers
}

// nativeCallAnswer is one line of native-calls-<session>.jsonl of the stand-in.
type nativeCallAnswer struct {
	Tool    string `json:"tool"`
	IsError bool   `json:"is_error"`
	Text    string `json:"text"`
}

// wholeModeGateRecords reads native-gate-<session>.json of each session of the stand-in's program.
func wholeModeGateRecords(scripts string) ([]interactiveGateRecord, error) {
	found, err := filepath.Glob(filepath.Join(scripts, "native-gate-*.json"))
	records := make([]interactiveGateRecord, 0, len(found))
	for _, path := range found {
		var record interactiveGateRecord
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &record) == nil {
			records = append(records, record)
		}
	}
	return records, err
}
