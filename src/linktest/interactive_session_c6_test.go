package linktest

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestInteractiveC6AgentSession is check C6 of stage 2, "An agent's session", rewritten from rules
// 9 to 13 of docs/specs/2026-12-04-interactive-parity-design.md, which replace rules 6 to 12 of
// docs/specs/2026-12-03-agent-terminal-design.md. It was TestStageTwoRestC6AgentSession in
// stage_two_rest_c_terminals_test.go, whose fixture runs scripted agents and no interactive program.
//
//   - The terminal panel lists the lead's session as a terminal that names the lead. The owner
//     cannot rename or close it.
//   - Two pages attach. Each one gets the current screen first and sends its keys. No page holds
//     the input, and a take-over is refused (rule 9). Each page shows what the other typed.
//   - A message that the owner sends while the first page's draft is in the input box reaches the
//     keeper at once (rule 10). The keeper stops at its gate of the editor, which holds the draft as
//     typed. The second page clears the input box, and the keeper then types the message, which is
//     answered in its own turn (rule 12).
//   - The first page submits a prompt, whose turn holds. A message sent during that turn joins it
//     as a steered message (rule 13). The turn is released after the keeper admitted the message to
//     its inbox. The hook at the end of the turn hands it to the program, and the turn continues,
//     with nothing written into the input box (rule 11).
//
// The stand-in's editor log (native-editor-<session>.jsonl) shows every key that reached the input
// box, and the client's checkpoints native-prompt-waits-for-editor and native-steer-admitted are the
// keeper's side of each wait. Rule 13's fallback, a Steer that arrives after the Stop, has no case
// here.
//
// The case starts a real server and client beside the stand-in, whose interactive part is
// testdata/stand-in/native.go with native_screen.go and native_hooks.go, and waits for no limit of
// the product.
func TestInteractiveC6AgentSession(t *testing.T) {
	const (
		goal      = "c6 the lead's goal"
		draft     = "c6 the first page's draft"
		idle      = "c6 the message at idle"
		turn      = "c6 the owner's turn hold c6-release"
		steered   = "c6 the message during the owner's turn"
		belongsTo = "The terminal belongs to an agent."
	)
	f := newAccountUsageFixture(t)
	runModeSaveInteractive(t, f)
	lead, _, _ := f.createLead(t, goal)
	defer explainDelivery(t, f, lead)()
	_, start := f.startAgentOf(t, lead)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.GetTerminalId() == "" {
		t.Fatalf("The lead started in %v, want the saved Interactive with a terminal.", start.GetRunMode())
	}
	f.log.wait(t, runModeChangeWait, "the lead to finish its goal", lead, sprintFiveIdle)
	opening := runModePrompts(t, f.scripts)

	// The terminal panel lists the agent's session.
	panel := &restCFixture{terminals: lgtmv1connect.NewTerminalServiceClient(wholeModeStreaming(f), f.server.URL)}
	var session *webv1.Terminal
	waitFor(t, restCWait, "the lead's session in the terminal panel", func() bool {
		session = panel.find(t, start.GetTerminalId())
		return session != nil
	})
	if session.GetAgentId() != lead || session.GetState() != webv1.TerminalState_TERMINAL_STATE_OPEN {
		t.Fatalf("The terminal panel lists the lead's session for the agent %q in the state %v, want the lead's open session.",
			session.GetAgentId(), session.GetState())
	}
	_, err := panel.terminals.RenameTerminal(t.Context(), keyed(&webv1.RenameTerminalRequest{TerminalId: session.GetId(), Name: "c6 renamed"}))
	restARequireError(t, err, connect.CodeFailedPrecondition, belongsTo)
	_, err = panel.terminals.CloseTerminal(t.Context(), keyed(&webv1.CloseTerminalRequest{TerminalId: session.GetId()}))
	restARequireError(t, err, connect.CodeFailedPrecondition, belongsTo)

	// Rule 9: two pages, each with the current screen first, and each sends keys.
	first := panel.attach(t, session.GetId())
	second := panel.attach(t, session.GetId())
	for _, page := range []*restCPage{first, second} {
		page.wait(t, "answer to "+goal, "the current screen of the lead's program")
		if page.holdsInput() {
			t.Fatal("A page holds the input of the lead's terminal, want no holder (rule 9).")
		}
	}
	_, err = panel.terminals.TakeOverTerminal(t.Context(), connect.NewRequest(&webv1.TakeOverTerminalRequest{TerminalId: session.GetId(), AttachId: second.attachID}))
	restARequireError(t, err, connect.CodeFailedPrecondition, "The agent's terminal takes keys from every attached page.")
	if err := first.write(t, draft); err != nil {
		t.Fatalf("The lead's terminal refused the first page's keys: %v.", err)
	}
	second.wait(t, draft, "the first page's draft on the second page")

	// Rules 10 and 12: the message reaches the keeper at once and waits for an empty input box.
	// The keeper stops at its gate of the editor, and the input box holds the draft as typed.
	idleItem := sendDelivery(t, f, lead, idle)
	interactiveCheckpoint(t, f, "native-prompt-waits-for-editor", lead, func(number uint64) bool { return number == uint64(idleItem) })
	draftAt := interactiveRequireDraft(t, f.scripts, draft)
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, opening) {
		t.Fatalf("While the first page's draft was in the input box, the program read %q, want only its opening input.", prompts)
	}
	if err := second.write(t, "\x15"); err != nil {
		t.Fatalf("The lead's terminal refused the second page's keys while the first page is attached: %v (rule 9).", err)
	}
	for _, page := range []*restCPage{first, second} {
		page.wait(t, "answer to "+idle, "the answer to the message on both pages")
	}
	waitFor(t, restCWait, "the message to be answered in its own turn", func() bool {
		return turnAnswer(t, f, lead, idleItem) == "answer to "+idle
	})
	f.log.wait(t, runModeChangeWait, "the lead to be idle after the message", lead, sprintFiveIdle)
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, append(slices.Clone(opening), idle)) {
		t.Fatalf("The program read %q, want its opening input and the message without the cleared draft.", prompts)
	}
	// The editor's next change after the draft is the second page's clear, and the next submission
	// is the keeper's delivery of the message.
	editor := interactiveEditor(t, f.scripts)
	if editor[draftAt] != (interactiveEditorEntry{}) {
		t.Fatalf("The editor's next change after the draft is %+v, want the second page's clear of the input box.", editor[draftAt])
	}
	submitted := slices.IndexFunc(editor[draftAt:], func(entry interactiveEditorEntry) bool { return entry.Submitted })
	if _, rest, _ := strings.Cut(editor[draftAt+max(submitted, 0)].Text, "\n"); submitted < 0 || rest != idle {
		t.Fatalf("After the clear, the editor's changes are %+v, want the keeper's delivery of the message as the next submission.", editor[draftAt:])
	}

	// Rules 11 and 13: a message during the owner's turn joins it through the hook at its end.
	if err := first.write(t, turn+"\r"); err != nil {
		t.Fatalf("The lead's terminal refused the first page's prompt: %v.", err)
	}
	var ownerTurn uint64
	f.log.wait(t, runModeChangeWait, "the lead to work on the owner's turn", lead, func(agent *webv1.Agent) bool {
		ownerTurn = agent.GetActiveTurn()
		return lifecycleWorking(agent) && ownerTurn > uint64(idleItem)
	})
	sent, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: lead, Text: steered}))
	if err != nil {
		t.Fatalf("The message to the working interactive lead was refused: %v (rule 13).", err)
	}
	if sent.Msg.GetTurn() != ownerTurn {
		t.Fatalf("The message joined the turn %d, want the owner's running turn %d.", sent.Msg.GetTurn(), ownerTurn)
	}
	// The message waits in the keeper's inbox before the turn ends, so that it can only arrive
	// through a hook of the running turn.
	interactiveCheckpoint(t, f, "native-steer-admitted", lead, func(number uint64) bool { return number == sent.Msg.GetItem() })
	if err := writeLifecycleFile(filepath.Join(f.scripts, "c6-release"), nil); err != nil {
		t.Fatal("Could not release the owner's turn.")
	}
	var record interactiveGateRecord
	waitFor(t, restCWait, "the hook at the end of the owner's turn to hand over the message", func() bool {
		record = interactiveGateRecord{}
		found, _ := wholeModeGateRecords(f.scripts)
		for _, one := range found {
			record.Continued = append(record.Continued, one.Continued...)
		}
		return len(record.Continued) > 0
	})
	if len(record.Continued) != 1 || !strings.Contains(record.Continued[0], steered) {
		t.Fatalf("The owner's turn continued with %q, want the message %q once.", record.Continued, steered)
	}
	f.log.wait(t, runModeChangeWait, "the lead to be idle after the owner's turn", lead, sprintFiveIdle)
	if got := scalar[string](t, f.db, "SELECT coalesce(delivery, '') || ' ' || turn FROM thread_items WHERE agent_id = $1 AND number = $2",
		lead, int64(sent.Msg.GetItem())); got != "steered "+strconv.FormatUint(ownerTurn, 10) {
		t.Fatalf("The message's delivery and turn are %q, want steered into the owner's turn %d.", got, ownerTurn)
	}
	if prompts := runModePrompts(t, f.scripts); slices.Contains(prompts, steered) {
		t.Fatalf("The keeper typed the steered message into the input box: the program read %q (rule 11).", prompts)
	}
	// Nothing reached the editor after the first page's Return of the owner's prompt.
	editor = interactiveEditor(t, f.scripts)
	if last := editor[len(editor)-1]; last != (interactiveEditorEntry{Text: turn, Submitted: true}) {
		t.Fatalf("The editor's last change is %+v, want the first page's Return of the owner's prompt, with no write of the keeper after it (rule 11).", last)
	}
	if got := scalar[string](t, f.db, "SELECT text FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'user' AND origin = 'owner' ORDER BY number LIMIT 1",
		lead, int64(ownerTurn)); got != turn {
		t.Fatalf("The owner's turn opens with %q, want the first page's prompt (rule 15).", got)
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note')", lead) {
		t.Fatal("The lead's thread holds a note.")
	}
}
