package linktest

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The owner's terminal answers a pending permission, clears the conversation and starts a model
// turn from a shell command. The card, the saved session and the thread all follow the terminal.
func TestInteractiveTerminalAnswerAndClear(t *testing.T) {
	t.Parallel()
	f := newInteractiveFixture(t)
	runModeSaveInteractive(t, f)
	lead, _, _ := f.createLead(t, "The first conversation.")
	defer runModeExplain(t, f, lead)()
	_, start := f.startAgentOf(t, lead)
	f.log.wait(t, 15*time.Second, "the lead to finish its first turn", lead, sprintFiveIdle)
	original := scalar[string](t, f.db, "SELECT session_id FROM agents WHERE id = $1", lead)

	http := *f.server.HTTPClient
	http.Timeout = 0
	terminal := lgtmv1connect.NewTerminalServiceClient(&http, f.server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	page, err := terminal.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{TerminalId: start.GetTerminalId()}))
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	if !page.Receive() || page.Msg().GetAttached() == nil {
		t.Fatalf("The terminal did not attach: %v.", page.Err())
	}
	attach := page.Msg().GetAttached().GetAttachId()
	var sequence uint64
	keys := func(text string) {
		t.Helper()
		sequence++
		if _, err := terminal.WriteTerminal(ctx, connect.NewRequest(&webv1.WriteTerminalRequest{
			TerminalId: start.GetTerminalId(), AttachId: attach, Sequence: sequence, Data: []byte(text),
		})); err != nil {
			t.Fatal(err)
		}
	}
	keys("ASK make check\r")
	requests := lgtmv1connect.NewRequestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	command := stageOneCommand(lead, "make check")
	open := stageOneWaitRequest(t, requests, "the terminal turn's permission card", stageOneOpen(command))
	var screen strings.Builder
	for page.Receive() {
		screen.Write(page.Msg().GetOutput().GetData())
		if strings.Contains(screen.String(), "Do you want to proceed?") {
			break
		}
	}
	if !strings.Contains(screen.String(), "Do you want to proceed?") {
		t.Fatalf("The program did not display the permission dialog: %v.", page.Err())
	}
	keys("\r")
	answered := stageOneWaitRequest(t, requests, "the permission closed as the owner's answer in the terminal",
		stageOneClosed(webv1.RequestOutcome_REQUEST_OUTCOME_ALLOWED, command))
	if by := answered.GetAnswer(); by.GetBy() != webv1.RequestAnswerer_REQUEST_ANSWERER_OWNER ||
		by.GetDecision() != webv1.RequestDecision_REQUEST_DECISION_ALLOW {
		t.Fatalf("The terminal's answer is recorded as %v.", by)
	}
	if _, err := stageOneAnswer(t, requests, &webv1.AnswerRequestRequest{RequestId: open.GetId(),
		Answer: &webv1.AnswerRequestRequest_Decision{Decision: webv1.RequestDecision_REQUEST_DECISION_DENY},
	}); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "no longer waiting") {
		t.Fatalf("A late card answer returned %v.", err)
	}
	f.log.wait(t, 15*time.Second, "the terminal permission turn to finish", lead, sprintFiveIdle)
	keys("/clear\r")
	waitFor(t, 5*time.Second, "the new session to become the saved session", func() bool {
		return scalar[string](t, f.db, "SELECT session_id FROM agents WHERE id = $1", lead) != original
	})
	const shell = "!printf example"
	keys(shell + "\r")
	f.waitThread(t, lead, "the shell command and its model answer in the new conversation", func(items []*webv1.ThreadItem) bool {
		var turn uint64
		for _, item := range items {
			if item.GetText() == shell && item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER {
				turn = item.GetTurn()
			}
			if turn != 0 && item.GetTurn() == turn && item.GetText() == "answer to "+shell {
				return true
			}
		}
		return false
	})
	// The shell command's turn ends: a Stop of the new session ends it even when it reuses an
	// identifier of the old session's prompts (issue 2009).
	f.log.wait(t, 15*time.Second, "the lead to be idle after the shell command's answer", lead, sprintFiveIdle)
}
