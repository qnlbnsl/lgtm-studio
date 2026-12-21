package linktest

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestInteractiveAgentKeepsItsScreenAndDraft checks rules 9, 12, 18, 26 and 28 of the interactive
// parity design of 2026-12-04 (item X3) on an agent that nobody holds. The owner saved Interactive
// for Claude Code, so the lead of a new project starts in the interactive mode, as rule 7 says. Its
// program shows a dialog, and the keeper reports the waiting state with the dialog's text. A page
// that attaches gets the current screen first. The page's keys reach the program with no change of
// who holds the agent: they answer the dialog and leave a draft in the input box. A message that
// the owner sends meanwhile reaches the keeper, which does not type into the draft. A resize
// reaches the program, and the message is typed once the owner clears the box.
//
// The case starts a real client and server beside the stand-in, whose interactive part is
// testdata/stand-in/native.go with native_screen.go.
func TestInteractiveAgentKeepsItsScreenAndDraft(t *testing.T) {
	t.Parallel()
	const goal, question = "Ask a fixture screen question", "Which fixture option should be selected?"
	const queued = "Queued fixture prompt"
	f := newInteractiveFixture(t)
	runModeSaveInteractive(t, f)
	id, _, _ := f.createLead(t, goal)
	defer runModeExplain(t, f, id)()
	_, start := f.startAgentOf(t, id)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("The lead started in %v, want the saved Interactive.", start.GetRunMode())
	}

	db := openObserver(t, f.server)
	waitFor(t, 15*time.Second, "the lead's waiting report", func() bool {
		for _, leg := range f.allLegs() {
			for _, report := range leg.observe().reports {
				if term := report.terminal; term.GetAgentId() == id &&
					term.GetState() == linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING {
					if !strings.Contains(term.GetDialogText(), question) {
						t.Fatalf("dialog = %q", term.GetDialogText())
					}
					var saved int
					if err := db.QueryRow(t.Context(), "SELECT terminal_state FROM agents WHERE id = $1", id).Scan(&saved); err != nil {
						t.Fatal(err)
					}
					return saved == int(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING)
				}
			}
		}
		return false
	})
	f.log.wait(t, 15*time.Second, "the interactive lead with no change of run mode", id, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE &&
			agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
	})

	http := *f.server.HTTPClient
	http.Timeout = 0
	terminal := lgtmv1connect.NewTerminalServiceClient(&http, f.server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	page, err := terminal.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{
		TerminalId: start.GetTerminalId(),
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	if !page.Receive() || page.Msg().GetAttached() == nil {
		t.Fatalf("terminal attachment: %v", page.Err())
	}
	attach := page.Msg().GetAttached().GetAttachId()
	var seq uint64
	keys := func(data string) {
		t.Helper()
		seq++
		_, err := terminal.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
			TerminalId: start.GetTerminalId(), AttachId: attach, Sequence: seq, Data: []byte(data),
		}))
		if err != nil {
			t.Fatal(err)
		}
	}
	screenShows := func(want ...string) {
		t.Helper()
		var output strings.Builder
		for page.Receive() {
			output.Write(page.Msg().GetOutput().GetData())
			missing := slices.ContainsFunc(want, func(text string) bool {
				return !strings.Contains(output.String(), text)
			})
			if !missing {
				return
			}
		}
		t.Fatalf("terminal never displayed %q: %v", want, page.Err())
	}
	// Rule 28: the page gets the current screen first, which is the dialog.
	screenShows(question)
	// Rule 9: the page types into the agent's terminal with no claim.
	keys("\r")
	f.log.wait(t, 15*time.Second, "the lead to finish after the dialog", id, sprintFiveIdle)
	keys("owner draft")
	screenShows("owner draft")

	// Rules 10 and 12: nothing is held for a holder, so the message reaches the keeper at once, and
	// the keeper waits because the input box holds the owner's draft.
	if _, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: id, Text: queued})); err != nil {
		t.Fatalf("The message to the interactive lead was refused: %v.", err)
	}
	waitFor(t, 15*time.Second, "the pending prompt to reach the keeper", func() bool {
		return len(f.delivered("prompt", id)) > 0
	})
	// Rule 26: the resize reaches the program, which draws its size and the draft as the owner left it.
	if _, err := terminal.ResizeTerminal(t.Context(), connect.NewRequest(&webv1.ResizeTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attach, Cols: 100, Rows: 30,
	})); err != nil {
		t.Fatal(err)
	}
	screenShows("resize 100x30", "owner draft")
	// The lead's first input is its goal and then the steps of 1 Define, which the keeper types as one
	// bracketed paste and the program reads as one input (issue 1894).
	opening := start.GetGoal()
	if !strings.HasPrefix(opening, goal+firstPhaseHeading+"1 Define.") || !strings.Contains(opening, "\n") {
		t.Fatalf("The lead's start carries %q, want its goal and then the steps of 1 Define.", opening)
	}
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, []string{opening}) {
		t.Fatalf("The program read %q while the owner's draft was in the input box, want only the whole first input.", prompts)
	}
	keys("\x15")
	screenShows("answer to " + queued)
	if prompts := runModePrompts(t, f.scripts); !slices.Equal(prompts, []string{opening, queued}) {
		t.Fatalf("The program read %q, want the whole first input and the queued message without the owner's draft.", prompts)
	}
}
