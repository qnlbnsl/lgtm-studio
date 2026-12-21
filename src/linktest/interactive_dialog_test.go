package linktest

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// dialogListed is the part of list_workers that the check of issue 1931 reads.
type dialogListed struct {
	Workers []struct {
		WorkerID string `json:"worker_id"`
		State    string `json:"state"`
		Requests []struct {
			Kind      string `json:"kind"`
			Answerer  string `json:"answerer"`
			RequestID string `json:"request_id"`
			Text      string `json:"text"`
		} `json:"requests"`
	} `json:"workers"`
}

// TestInteractiveWorkerWaitsAtItsDialog is the paired check of issue 1931 (rules 18 and 24 of the
// interactive parity design of 2026-12-04). It extends TestInteractiveAgentKeepsItsScreenAndDraft,
// which proves the waiting report, to a worker, so that its lead's list can name it. An ACP lead
// starts a builder, and the builder changes to the interactive mode. A message makes the stand-in
// program show its dialog, and the keeper reports the waiting state with the dialog's text.
//
//   - The builder's record carries the dialog once the terminal has waited for the limit of a
//     dialog, which is the server's default of three seconds.
//   - The bell, which the website builds from the records and the open requests, has one entry:
//     one agent carries a dialog and none has an open request.
//   - The lead's list_workers names the builder as waiting at a question that the owner answers,
//     under the builder's identifier, with the dialog's text and the statement that it is answered
//     in the worker's terminal.
//   - The owner answers the dialog in the terminal. The record no longer carries it, the bell has
//     no entry, and the lead's list names the builder as not waiting.
func TestInteractiveWorkerWaitsAtItsDialog(t *testing.T) {
	t.Parallel()
	const goal, task = "x1931 lead goal", "x1931 builder task"
	const question = "Which fixture option should be selected?"
	f := newInteractiveFixture(t)
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := runModeResumable(f.config(id), start)
		// A lead's opening input is its goal and the steps of its project's phase (issue 1894).
		switch openingGoal(start) {
		case goal:
			// The lead's one turn stays open, so that no notice begins another; each list waits
			// for the check's go.
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: modelPolicyWorkerArguments("builder", task)}),
				sevenCall(sprintSevenCall{Tool: "list_workers", Result: "dialog-list", ArgumentsFile: "list-dialog"}),
				sevenCall(sprintSevenCall{Tool: "list_workers", Result: "closed-list", ArgumentsFile: "list-closed"}),
				sevenText("the lead read its builder twice"),
			}}
		case task:
			config.Turns = [][]sprintSevenAction{{sevenText("the builder is ready")}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	defer runModeExplain(t, f, lead)()
	worker := f.workerWithTask(t, lead, task).GetId()
	defer runModeExplain(t, f, worker)()
	f.log.wait(t, runModeChangeWait, "the builder to finish its task", worker, sprintFiveIdle)

	runModeChange(t, f.agents, worker, webv1.RunMode_RUN_MODE_INTERACTIVE)
	f.log.wait(t, runModeChangeWait, "the builder in the interactive mode", worker, func(agent *webv1.Agent) bool {
		return agent.GetRunMode() == webv1.RunMode_RUN_MODE_INTERACTIVE && agent.GetRunModeChange() == webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_NONE
	})
	_, start := f.startAgentOf(t, worker)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE {
		t.Fatalf("The builder started in %v, want the interactive mode.", start.GetRunMode())
	}
	if _, err := f.agents.SendMessage(t.Context(), keyed(&webv1.SendMessageRequest{AgentId: worker, Text: "Ask a fixture screen question"})); err != nil {
		t.Fatalf("The message to the interactive builder was refused: %v.", err)
	}

	// The record carries the dialog, after the limit of a dialog.
	waiting := f.log.wait(t, runModeChangeWait, "the builder's record with its dialog", worker, func(agent *webv1.Agent) bool {
		return strings.Contains(agent.GetTerminalDialog(), question)
	})
	since := waiting.GetTerminalDialogSince()
	if since == nil {
		t.Fatal("The record carries the dialog without the moment at which it began.")
	}
	var reported time.Time
	if err := f.db.QueryRow(t.Context(), "SELECT terminal_waiting_since FROM agents WHERE id = $1", worker).Scan(&reported); err != nil {
		t.Fatal(err)
	}
	if !since.AsTime().Equal(reported) {
		t.Fatalf("The record's dialog began at %v, want the stored %v.", since.AsTime(), reported)
	}

	// The bell has one entry.
	bell := func() (dialogs, requests int) {
		t.Helper()
		for _, agent := range f.agentsWhere(func(agent *webv1.Agent) bool { return agent.TerminalDialog != nil }) {
			if agent.GetId() != worker {
				t.Fatalf("The agent %s also carries a dialog.", agent.GetId())
			}
			dialogs++
		}
		requests = scalar[int](t, f.db, "SELECT count(*)::int FROM requests WHERE open")
		return dialogs, requests
	}
	if dialogs, requests := bell(); dialogs != 1 || requests != 0 {
		t.Fatalf("The bell is built from %d dialogs and %d open requests, want the one dialog.", dialogs, requests)
	}

	// The lead's list names the builder at its dialog.
	list := func(name, arguments string) dialogListed {
		t.Helper()
		f.writeArguments(t, leadStart, arguments, map[string]any{})
		record := f.record(t, leadStart, name)
		requireSprintSevenGiven(t, record)
		var listed dialogListed
		if !record.succeeded() || json.Unmarshal([]byte(record.text()), &listed) != nil || len(listed.Workers) != 1 || listed.Workers[0].WorkerID != worker {
			t.Fatalf("list_workers returned %s %s, want the one builder.", record.Result, record.Error)
		}
		return listed
	}
	listed := list("dialog-list", "list-dialog").Workers[0]
	if listed.State != "waiting" || len(listed.Requests) != 1 {
		t.Fatalf("list_workers listed the builder at its dialog as %+v, want it waiting.", listed)
	}
	if wait := listed.Requests[0]; wait.Kind != "question" || wait.Answerer != "owner" || wait.RequestID != worker ||
		!strings.HasPrefix(wait.Text, `It is answered in the worker's terminal. The worker's program shows: "`) || !strings.Contains(wait.Text, question) {
		t.Fatalf("list_workers named the dialog as %+v, want a question for the owner with the dialog's text.", wait)
	}

	// The owner answers the dialog in the builder's terminal.
	http := *f.server.HTTPClient
	http.Timeout = 0
	terminal := lgtmv1connect.NewTerminalServiceClient(&http, f.server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	page, err := terminal.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{TerminalId: start.GetTerminalId()}))
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close()
	if !page.Receive() || page.Msg().GetAttached() == nil {
		t.Fatalf("terminal attachment: %v", page.Err())
	}
	if _, err := terminal.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
		TerminalId: start.GetTerminalId(), AttachId: page.Msg().GetAttached().GetAttachId(), Sequence: 1, Data: []byte("\r"),
	})); err != nil {
		t.Fatal(err)
	}

	// All three clear.
	f.log.wait(t, runModeChangeWait, "the builder's record without its dialog", worker, func(agent *webv1.Agent) bool {
		return agent.TerminalDialog == nil && agent.TerminalDialogSince == nil
	})
	if dialogs, requests := bell(); dialogs != 0 || requests != 0 {
		t.Fatalf("After the dialog closed, the bell is built from %d dialogs and %d open requests, want none.", dialogs, requests)
	}
	if closed := list("closed-list", "list-closed").Workers[0]; closed.State == "waiting" || len(closed.Requests) != 0 {
		t.Fatalf("After the dialog closed, list_workers listed the builder as %+v, want it not waiting.", closed)
	}

	f.stopAgent(t, worker)
	f.stopAgent(t, lead)
}
