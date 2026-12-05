package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The dialog of an interactive agent's program, issue 1931 and rule 18 of the interactive parity
// design of 2026-12-04.

const (
	dialogFirst  = "Do you trust the files in this folder?\n❯ 1. Yes\n  2. No"
	dialogRedraw = "Do you trust the files in this folder?\n  1. Yes\n❯ 2. No"
)

func reportDialog(t *testing.T, f interactiveActionsFixture, lead reportLead, start *linkv1.StartAgent, state linkv1.AgentTerminalState, text string) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentTerminal(ctx, tx, lead.machine, &linkv1.AgentTerminalReport{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, TerminalId: start.GetTerminalId(),
			WriterFence: start.GetWriterFence(), State: state, DialogText: text,
		})
	})
}

// dialogRecord reads the agent's record as the agents watch sends it.
func (f interactiveActionsFixture) dialogRecord(t *testing.T, id string) *webv1.Agent {
	t.Helper()
	record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", id))
	if err != nil {
		t.Fatal(err)
	}
	return record
}

type storedDialog struct {
	text  *string
	since *time.Time
	shown bool
}

func (f interactiveActionsFixture) storedDialog(t *testing.T, id string) storedDialog {
	t.Helper()
	var d storedDialog
	if err := f.observer.QueryRow(t.Context(), `
SELECT terminal_dialog_text, terminal_waiting_since, terminal_dialog_shown FROM agents WHERE id = $1`, id).Scan(&d.text, &d.since, &d.shown); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestTerminalDialogIsKeptAndShown checks decision 1 and the record of decision 2: the server keeps
// the dialog's text with the moment at which the wait began, a redraw keeps that moment, the record
// carries the dialog only once it has waited for the limit, and the dialog is forgotten when the
// state leaves WAITING and when the agent stops.
func TestTerminalDialogIsKeptAndShown(t *testing.T) {
	f, _, native, start := newChangedInteractiveAgent(t)
	waiting := linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	reportDialog(t, f, native, start, waiting, dialogFirst)
	first := f.storedDialog(t, native.agent)
	if first.text == nil || *first.text != dialogFirst || first.since == nil || first.shown {
		t.Fatalf("The stored dialog is %+v, want its text and the moment of the wait, not shown yet.", first)
	}
	if record := f.dialogRecord(t, native.agent); record.TerminalDialog != nil || record.TerminalDialogSince != nil {
		t.Fatalf("The record carries the dialog %q before the limit of a dialog.", record.GetTerminalDialog())
	}

	// A redraw of the dialog is the same wait.
	reportDialog(t, f, native, start, waiting, dialogRedraw)
	redrawn := f.storedDialog(t, native.agent)
	if redrawn.text == nil || *redrawn.text != dialogRedraw || redrawn.since == nil || !redrawn.since.Equal(*first.since) {
		t.Fatalf("The redrawn dialog is %+v, want the new text and the first moment %v.", redrawn, *first.since)
	}

	// The limit of a dialog passes.
	at := first.since.Add(terminalDialogWait)
	if _, err := f.service.confirmDialogs(t.Context(), "", &at); err != nil {
		t.Fatal(err)
	}
	record := f.dialogRecord(t, native.agent)
	if record.GetTerminalDialog() != dialogRedraw || record.GetTerminalDialogSince() == nil || !record.GetTerminalDialogSince().AsTime().Equal(*first.since) {
		t.Fatalf("The record carries the dialog %q since %v, want %q since %v.", record.GetTerminalDialog(), record.GetTerminalDialogSince(), dialogRedraw, *first.since)
	}
	reportDialog(t, f, native, start, waiting, dialogFirst)
	if again := f.storedDialog(t, native.agent); !again.shown || !again.since.Equal(*first.since) {
		t.Fatalf("A redraw of a shown dialog made a new wait: %+v.", again)
	}

	// The dialog closes.
	reportDialog(t, f, native, start, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING, "")
	if closed := f.storedDialog(t, native.agent); closed.text != nil || closed.since != nil || closed.shown {
		t.Fatalf("The closed dialog is still stored: %+v.", closed)
	}
	if record := f.dialogRecord(t, native.agent); record.TerminalDialog != nil {
		t.Fatalf("The record carries the closed dialog %q.", record.GetTerminalDialog())
	}

	// A stop forgets a shown dialog.
	reportDialog(t, f, native, start, waiting, dialogFirst)
	later := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()").Add(time.Minute)
	if _, err := f.service.confirmDialogs(t.Context(), native.agent, &later); err != nil {
		t.Fatal(err)
	}
	if !f.storedDialog(t, native.agent).shown {
		t.Fatal("The second dialog was not shown after the limit.")
	}
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, native.machine, native.ended(native.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if stopped := f.storedDialog(t, native.agent); stopped.text != nil || stopped.shown {
		t.Fatalf("The stopped agent still waits at its dialog: %+v.", stopped)
	}
}

// TestTerminalDialogThatFlickersIsNoWait checks decision 5: the dialog counts only after the
// terminal has waited for the limit without a break, and the server's own timer shows it then.
func TestTerminalDialogThatFlickersIsNoWait(t *testing.T) {
	f, _, native, start := newChangedInteractiveAgent(t)
	f.service.limits.Dialog = 300 * time.Millisecond
	waiting := linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING
	reportDialog(t, f, native, start, waiting, dialogFirst)
	reportDialog(t, f, native, start, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING, "")
	time.Sleep(3 * f.service.limits.Dialog)
	if d := f.storedDialog(t, native.agent); d.shown || d.text != nil {
		t.Fatalf("A dialog that closed within the limit counts as a wait: %+v.", d)
	}

	reportDialog(t, f, native, start, waiting, dialogFirst)
	deadline := time.Now().Add(5 * time.Second)
	for !f.storedDialog(t, native.agent).shown {
		if time.Now().After(deadline) {
			t.Fatal("The dialog that stayed open was not shown after the limit.")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := f.dialogRecord(t, native.agent).GetTerminalDialog(); got != dialogFirst {
		t.Fatalf("The record carries %q, want the dialog.", got)
	}
}

// showDialog makes the worker wait at a shown dialog.
func (f *workersFixture) showDialog(t *testing.T, worker reportLead, text string, since time.Time) {
	t.Helper()
	storetest.Exec(t, f.observer, `
UPDATE agents SET terminal_state = 5, terminal_dialog_text = $2, terminal_waiting_since = $3, terminal_dialog_shown = true WHERE id = $1`,
		worker.agent, text, since)
}

// TestWorkerDialogShowsInList checks decision 3: list_workers names a worker that waits at a shown
// dialog with the dialog's text and the statement that it is answered in the worker's terminal,
// for the owner, under the worker's own identifier. A worker with an open request is shown by the
// request alone, and a dialog that has not waited for the limit is no wait.
func TestWorkerDialogShowsInList(t *testing.T) {
	f, waits, _, workers := waitingFixture(t)
	since := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	storetest.Exec(t, f.observer, `
UPDATE agents SET terminal_state = 5, terminal_dialog_text = $2, terminal_waiting_since = $3 WHERE id = $1`,
		workers[0].agent, dialogFirst, since)
	if wait := f.listWorkers(t)[workers[0].agent].Wait; wait != nil {
		t.Fatalf("A dialog before the limit is listed as a wait: %+v.", *wait)
	}

	f.showDialog(t, workers[0], dialogFirst, since)
	listed := f.listWorkers(t)
	wait := listed[workers[0].agent].Wait
	want := RequestWait{ID: workers[0].agent, Dialog: true, Question: true, AskedAt: since, Open: 1,
		Text:     "It is answered in the worker's terminal: Do you trust the files in this folder? · ❯ 1. Yes · 2. No",
		Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}
	if wait == nil || !wait.AskedAt.Equal(since) {
		t.Fatalf("The waiting worker is listed with %+v, want %+v.", wait, want)
	}
	wait.AskedAt = since
	if *wait != want || len(listed[workers[0].agent].Requests) != 1 {
		t.Fatalf("The wait is %+v, want %+v.", *wait, want)
	}
	if listed[workers[1].agent].Wait != nil {
		t.Fatal("A worker without a dialog is listed as waiting.")
	}

	// An open request of the gate shows the worker by the request.
	waits.set(workers[0].agent, &RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "Edit main.go", AskedAt: since})
	if wait := f.listWorkers(t)[workers[0].agent].Wait; wait == nil || wait.Dialog || wait.ID != "r1" {
		t.Fatalf("A worker with an open request is listed with %+v, want the request.", wait)
	}
}

// TestWorkerDialogIsToldToTheLead checks the wait notice of decision 3: the sweep passes a worker
// that waits at a dialog to the lead's notice, on the schedule of the waits.
func TestWorkerDialogIsToldToTheLead(t *testing.T) {
	f, _, notices, workers := waitingFixture(t)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.showDialog(t, workers[1], dialogFirst, now)
	f.sweepAt(t, now.Add(time.Minute))
	if got := notices.take(); len(got) != 0 {
		t.Fatalf("The lead was told after 1 minute: %d notices.", len(got))
	}
	f.sweepAt(t, now.Add(2*time.Minute))
	got := notices.take()
	if len(got) != 1 || len(got[0].Waiting.Workers) != 1 {
		t.Fatalf("The sweep passed %d wait notices, want 1 that names the worker at the dialog.", len(got))
	}
	if worker := got[0].Waiting.Workers[0]; worker.ID != workers[1].agent || !worker.Wait.Dialog ||
		!strings.Contains(worker.Wait.Text, "Do you trust the files in this folder?") {
		t.Fatalf("The notice names %+v, want the worker at its dialog.", worker)
	}
}
