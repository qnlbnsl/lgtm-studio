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

// This starts a real client and server alongside the stand-in, including building their fixtures.
func TestInteractiveWorkerKeepsItsScreenAndDraft(t *testing.T) {
	const question = "Which fixture option should be selected?"
	f := newAccountUsageFixture(t)
	f.sprintSevenFixture.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{
				sevenMark("before-worker"), sevenWait("start-worker"),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started",
					Arguments: sprintSevenStartArguments("builder", "Ask a fixture screen question", nil)}),
				sevenText("The lead started the worker."),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "Start the test worker when released.")
	f.waitMarker(t, leadStart, "before-worker")
	settings := lgtmv1connect.NewHarnessSettingsServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	if _, err := settings.SetHarnessSettings(t.Context(), keyed(&webv1.SetHarnessSettingsRequest{
		Settings: &webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{{
			Harness: "claude", RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
		}}},
	})); err != nil {
		t.Fatal(err)
	}
	f.release(t, leadStart, "start-worker")
	id := f.worker(t, lead).GetId()
	_, start := f.startAgentOf(t, id)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("worker run mode = %s", start.GetRunMode())
	}

	db := openObserver(t, f.server)
	waitFor(t, 15*time.Second, "the worker's waiting report", func() bool {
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

	takeAgent := func(revision uint64) uint64 {
		t.Helper()
		reply, err := f.agents.TakeOverAgent(t.Context(), keyed(&webv1.TakeOverAgentRequest{
			AgentId: id, ControlRevision: revision,
		}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.Msg.GetControlRevision()
	}
	agent := f.log.wait(t, 15*time.Second, "the interactive worker to start", id, func(row *webv1.Agent) bool {
		return row.GetControlRevision() != 0 && row.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE
	})
	revision := takeAgent(agent.GetControlRevision())

	http := *f.server.HTTPClient
	http.Timeout = 0
	terminal := lgtmv1connect.NewTerminalServiceClient(&http, f.server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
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
	takeInput := func() {
		t.Helper()
		_, err := terminal.TakeOverTerminal(t.Context(), connect.NewRequest(&webv1.TakeOverTerminalRequest{
			TerminalId: start.GetTerminalId(), AttachId: attach,
		}))
		if err != nil {
			t.Fatal(err)
		}
	}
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
	screenShows(question)
	takeInput()
	keys("\r")
	f.log.wait(t, 15*time.Second, "the worker to finish after the dialog", id, sprintFiveIdle)
	keys("owner draft")
	screenShows("owner draft")

	released, err := f.agents.GiveBackAgent(t.Context(), keyed(&webv1.GiveBackAgentRequest{
		AgentId: id, ControlRevision: revision, RunMode: webv1.RunMode_RUN_MODE_INTERACTIVE,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.message(t, id, "Queued fixture prompt"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 15*time.Second, "the pending prompt to reach the keeper", func() bool {
		return len(f.delivered("prompt", id)) > 0
	})
	takeAgent(released.Msg.GetControlRevision())
	takeInput()
	if _, err := terminal.ResizeTerminal(t.Context(), connect.NewRequest(&webv1.ResizeTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: attach, Cols: 100, Rows: 30,
	})); err != nil {
		t.Fatal(err)
	}
	screenShows("resize 100x30", "owner draft")
	keys("\x15")
	screenShows("answer to Queued fixture prompt")
}
