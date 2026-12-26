package linktest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of findings 1, 2 and 9 of the review of x8: the interactive keeper's delivery of
// a message, through a real runner and server beside the stand-in, whose interactive part is
// testdata/stand-in/native.go with native_mode.go. "slow-hook" makes the stand-in run a prompt hook
// late while its editor is idle, so the keeper's delivery reaches the program while the owner's turn
// runs, and "drop-once" makes it lose a prompt once with no hook.

// deliveryTerminal types keys into an interactive agent's terminal as the owner.
type deliveryTerminal func(text string)

// attachDelivery attaches the owner's terminal page to the lead's terminal.
func attachDelivery(t *testing.T, f *accountUsageFixture, terminalID string) deliveryTerminal {
	t.Helper()
	http := *f.server.HTTPClient
	http.Timeout = 0
	terminal := lgtmv1connect.NewTerminalServiceClient(&http, f.server.URL)
	ctx, cancel := fixtureContext(t, time.Minute)
	t.Cleanup(cancel)
	page, err := terminal.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{TerminalId: terminalID}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = page.Close() })
	if !page.Receive() || page.Msg().GetAttached() == nil {
		t.Fatalf("The terminal did not attach: %v.", page.Err())
	}
	attach := page.Msg().GetAttached().GetAttachId()
	go func() {
		for page.Receive() {
		}
	}()
	var sequence uint64
	return func(text string) {
		t.Helper()
		sequence++
		if _, err := terminal.WriteTerminal(ctx, connect.NewRequest(&webv1.WriteTerminalRequest{
			TerminalId: terminalID, AttachId: attach, Sequence: sequence, Data: []byte(text),
		})); err != nil {
			t.Fatal(err)
		}
	}
}

// startDeliveryLead starts an interactive lead and waits until it finished its goal.
func startDeliveryLead(t *testing.T, goal string) (*accountUsageFixture, string, deliveryTerminal) {
	t.Helper()
	f := newInteractiveFixture(t)
	runModeSaveInteractive(t, f)
	lead, _, _ := f.createLead(t, goal)
	_, start := f.startAgentOf(t, lead)
	f.log.wait(t, 15*time.Second, "the lead to finish its goal", lead, sprintFiveIdle)
	return f, lead, attachDelivery(t, f, start.GetTerminalId())
}

// explainDelivery logs the lead's thread, the program's prompts and its hooks when a case fails. A
// case defers it, because the test's context ends before its cleanups run.
func explainDelivery(t *testing.T, f *accountUsageFixture, lead string) func() {
	explain := runModeExplain(t, f, lead)
	return func() {
		if !t.Failed() {
			return
		}
		explain()
		t.Log(scalar[string](t, f.db, `
SELECT coalesce(string_agg(concat_ws(' ', number, turn, kind, coalesce(delivery, '-'), left(text, 60)), E'\n' ORDER BY number), '')
FROM thread_items WHERE agent_id = $1`, lead))
		t.Log(deliveryHooks(t, f.scripts))
	}
}

// sendDelivery sends a message to the lead and returns its item.
func sendDelivery(t *testing.T, f *accountUsageFixture, lead, text string) int64 {
	t.Helper()
	sent, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: lead, Text: text}))
	if err != nil {
		t.Fatalf("The message %q was refused: %v.", text, err)
	}
	return int64(sent.Msg.GetItem())
}

// ownerTurn returns the turn of the owner's prompt with the text, or 0.
func ownerTurn(t *testing.T, f *accountUsageFixture, lead, text string) int64 {
	t.Helper()
	return scalar[int64](t, f.db, `
SELECT coalesce(max(turn), 0) FROM thread_items WHERE agent_id = $1 AND kind = 'user' AND origin = 'owner' AND text = $2`, lead, text)
}

// turnAnswer returns the agent's text in a turn.
func turnAnswer(t *testing.T, f *accountUsageFixture, lead string, turn int64) string {
	t.Helper()
	return scalar[string](t, f.db, `
SELECT coalesce(string_agg(text, '' ORDER BY number), '') FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind = 'agent'`, lead, turn)
}

// deliveryHooks returns the prompt hooks and Stops that the stand-in's program ran, each as the event
// and its prompt identifier, from the program's trace hooks-<session>.json.
func deliveryHooks(t *testing.T, scripts string) []string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(scripts, "hooks-*.json"))
	var hooks []string
	for _, path := range found {
		var trace []struct {
			Event    string `json:"event"`
			PromptID string `json:"prompt_id"`
		}
		if data, err := os.ReadFile(path); err == nil && json.Unmarshal(data, &trace) == nil {
			for _, hook := range trace {
				if hook.Event == "UserPromptSubmit" || hook.Event == "Stop" {
					hooks = append(hooks, hook.Event+" "+hook.PromptID)
				}
			}
		}
	}
	return hooks
}

// TestInteractiveWithheldMessageGoesOutAgain checks finding 1 and finding 4 together. The owner's
// prompt displaces a message that the keeper waits to type. The keeper types it after the owner's
// turn, and the program loses it with no hook, so the keeper withholds it at the end of the wait for
// its receipt. The server sends it again with a newer dispatch order, the keeper admits that retry of
// the same item, and the program answers it in the message's own turn.
func TestInteractiveWithheldMessageGoesOutAgain(t *testing.T) {
	t.Parallel()
	const owner, message = "x8 the owner's prompt", "drop-once x8-dropped x8 the withheld message"
	f, lead, keys := startDeliveryLead(t, "x8 goal")
	requireDiagnostic := watchDiagnosticFailure(t, f)
	defer explainDelivery(t, f, lead)()
	keys(owner)
	item := sendDelivery(t, f, lead, message)
	waitFor(t, 15*time.Second, "the message's prompt to reach the runner", func() bool {
		return scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM link_commands WHERE action = 'prompt' AND dispatched)")
	})
	// The keeper admitted the prompt and waits for the owner's draft to leave the editor.
	time.Sleep(time.Second)
	keys("\r")
	waitFor(t, 30*time.Second, "the message to be answered in its own turn", func() bool {
		return strings.Contains(turnAnswer(t, f, lead, item), "x8 the withheld message")
	})
	requireDiagnostic(lead, "message_delivery", "withheld", uint64(item))
	if _, err := os.Stat(filepath.Join(f.scripts, "x8-dropped")); err != nil {
		t.Fatal("The program did not lose the first copy of the message.")
	}
	if got := scalar[string](t, f.db, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2", lead, item); got != "began_turn" {
		t.Fatalf("The message's delivery is %q, want began_turn.", got)
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note')", lead) {
		t.Fatal("The thread says that the message was not delivered.")
	}
	prompts := runModePrompts(t, f.scripts)
	if len(prompts) != 3 || !strings.HasSuffix(prompts[2], "\n"+message) {
		t.Fatalf("The program read %q, want the goal, the owner's prompt and the message once as a possible repeat.", prompts)
	}
}

// TestInteractiveOneTurnTakesSeveralDeliveries checks finding 2 and finding 9 for one turn of the
// program that takes several prompts. The owner's first prompt runs while the owner's second prompt
// and the keeper's delivery wait in the program's queue. The program then runs both in one turn,
// which the owner's second prompt opens. That turn holds the answer and ends once; the message is
// steered into it and has no turn of its own. The program's hooks name a new identifier at idle and
// the running turn's identifier for a queued prompt; the Stop names the turn's last prompt.
func TestInteractiveOneTurnTakesSeveralDeliveries(t *testing.T) {
	t.Parallel()
	const first, second, message = "slow-hook x8 the owner's first prompt", "x8 the owner's second prompt", "x8 the queued message"
	f, lead, keys := startDeliveryLead(t, "x8 goal")
	defer explainDelivery(t, f, lead)()
	keys(first + "\r")
	keys(second + "\r")
	item := sendDelivery(t, f, lead, message)
	waitFor(t, 30*time.Second, "the turn of the owner's second prompt to end with its answer", func() bool {
		turn := ownerTurn(t, f, lead, second)
		return turn != 0 && turnAnswer(t, f, lead, turn) == "answer to "+second && scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", lead) == "idle"
	})
	turn := ownerTurn(t, f, lead, second)
	// The message's item is earlier than the owner's turn, so it keeps its place in the thread.
	if got := scalar[string](t, f.db, "SELECT coalesce(delivery, '') || ' ' || turn FROM thread_items WHERE agent_id = $1 AND number = $2", lead, item); got != "steered "+strconv.FormatInt(item, 10) {
		t.Fatalf("The message's delivery and turn are %q, want steered at its own place.", got)
	}
	if got := scalar[int64](t, f.db, "SELECT last_answer_turn FROM agents WHERE id = $1", lead); got != turn {
		t.Fatalf("The last answer belongs to turn %d, want %d.", got, turn)
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind <> 'user')", lead, item) {
		t.Fatal("The message's own item number holds a turn.")
	}
	if got, want := deliveryHooks(t, f.scripts), []string{
		"UserPromptSubmit 1", "Stop 1", "UserPromptSubmit 2", "UserPromptSubmit 2", "UserPromptSubmit 2", "Stop 2", "Stop 4",
	}; !slices.Equal(got, want) {
		t.Fatalf("The program's hooks named %q, want %q.", got, want)
	}
}

// TestInteractiveDeliveryInsideTheOwnersTurn checks finding 2 for a delivery that a tool result takes
// into the owner's running turn. The owner's turn keeps its answer, its permission request and its
// end, and the message is steered into it.
func TestInteractiveDeliveryInsideTheOwnersTurn(t *testing.T) {
	t.Parallel()
	const owner, message = "ASK make check; slow-hook", "x8 the message beside the tool result"
	f, lead, keys := startDeliveryLead(t, "x8 goal")
	defer explainDelivery(t, f, lead)()
	keys(owner + "\r")
	item := sendDelivery(t, f, lead, message)
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	stageOneWaitRequest(t, requests, "the owner's permission card", stageOneOpen(stageOneCommand(lead, "make check")))
	waitFor(t, 15*time.Second, "the message to wait in the program's queue", func() bool {
		return scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM link_commands WHERE action = 'prompt' AND outcome = 'done')")
	})
	// The program's own dialog shows half a second into the permission hook.
	time.Sleep(time.Second)
	keys("\r")
	waitFor(t, 30*time.Second, "the owner's turn to end with its answer", func() bool {
		turn := ownerTurn(t, f, lead, owner)
		return turn != 0 && turnAnswer(t, f, lead, turn) == "answer to "+owner && scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", lead) == "idle"
	})
	turn := ownerTurn(t, f, lead, owner)
	// The message's item is earlier than the owner's turn, so it keeps its place in the thread.
	if got := scalar[string](t, f.db, "SELECT coalesce(delivery, '') || ' ' || turn FROM thread_items WHERE agent_id = $1 AND number = $2", lead, item); got != "steered "+strconv.FormatInt(item, 10) {
		t.Fatalf("The message's delivery and turn are %q, want steered at its own place.", got)
	}
	if got := scalar[int64](t, f.db, "SELECT last_answer_turn FROM agents WHERE id = $1", lead); got != turn {
		t.Fatalf("The last answer belongs to turn %d, want the owner's turn %d.", got, turn)
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND turn = $2 AND kind <> 'user')", lead, item) {
		t.Fatal("The message's own item number holds a turn.")
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM requests WHERE agent_id = $1 AND open)", lead) {
		t.Fatal("The owner's turn ended with an open request.")
	}
}

// TestInteractiveIdleMessageGoesOutAgain checks finding M1 of the second review of x8 at idle, with
// no prompt of the owner. The send of the message opens its own turn on the server. The program
// loses the first typing with no hook, so the keeper withholds it at the receipt's deadline. The
// server keeps the message, ends the turn with no answer, and sends it again with the line of a
// possible repeat, and the program answers it in the message's own turn.
func TestInteractiveIdleMessageGoesOutAgain(t *testing.T) {
	t.Parallel()
	const message = "drop-once x8-idle x8 the message lost at idle"
	f, lead, _ := startDeliveryLead(t, "x8 goal")
	defer explainDelivery(t, f, lead)()
	item := sendDelivery(t, f, lead, message)
	waitFor(t, 30*time.Second, "the message to be answered in its own turn", func() bool {
		return strings.Contains(turnAnswer(t, f, lead, item), "x8 the message lost at idle")
	})
	if _, err := os.Stat(filepath.Join(f.scripts, "x8-idle")); err != nil {
		t.Fatal("The program did not lose the first copy of the message.")
	}
	if got := scalar[string](t, f.db, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2", lead, item); got != "began_turn" {
		t.Fatalf("The message's delivery is %q, want began_turn.", got)
	}
	if scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note')", lead) {
		t.Fatal("The thread says that the message was not delivered.")
	}
	prompts := runModePrompts(t, f.scripts)
	if len(prompts) != 2 || !strings.HasSuffix(prompts[1], "\n"+message) || prompts[1] == message {
		t.Fatalf("The program read %q, want the goal and the message once as a possible repeat.", prompts)
	}
}

// TestInteractiveIdleMessageLostThreeTimes checks the end of the budget of sends at idle: the
// program loses each typing of the message, the server sends it three times, and the third loss
// settles it as not delivered, with the note that says so, and leaves the lead idle.
func TestInteractiveIdleMessageLostThreeTimes(t *testing.T) {
	t.Parallel()
	const message = "drop-always x8 the message that is always lost"
	f, lead, _ := startDeliveryLead(t, "x8 goal")
	defer explainDelivery(t, f, lead)()
	item := sendDelivery(t, f, lead, message)
	waitFor(t, 45*time.Second, "the message to be settled as not delivered", func() bool {
		return scalar[string](t, f.db, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2", lead, item) == "not_delivered"
	})
	if got := scalar[int64](t, f.db, "SELECT count(*) FROM link_commands WHERE action = 'prompt'"); got != 3 {
		t.Fatalf("The server sent %d prompts, want the message three times.", got)
	}
	if !scalar[bool](t, f.db, "SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note')", lead) {
		t.Fatal("The thread has no note that the message was not delivered.")
	}
	waitFor(t, 5*time.Second, "the lead to be idle", func() bool {
		return scalar[string](t, f.db, "SELECT state FROM agents WHERE id = $1", lead) == "idle"
	})
	if prompts := runModePrompts(t, f.scripts); len(prompts) != 1 {
		t.Fatalf("The program read %q, want only the goal.", prompts)
	}
}
