package agents

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestLeadOutputText(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	item := recordsID(t)
	prefix := strings.Repeat("a", 16383)
	head := f.state(t)
	at := f.apply(t, f.machine, textOutput(item, 0, prefix))
	f.requireText(t, 2, 2, prefix)
	first := f.state(t)
	if first.lastOutput == nil || !at.contains(*first.lastOutput) || first.barrier != 1 {
		t.Fatal("Accepted text must update the server persistence time and preserve the state barrier.")
	}
	f.requireFeed(t, head.feed, "2/2", true)

	at = f.apply(t, f.machine, textOutput(item, 16383, "🌱b"))
	f.requireText(t, 2, 3, prefix+"🌱b")
	second := f.state(t)
	if second.lastOutput == nil || !at.contains(*second.lastOutput) {
		t.Fatal("The next accepted piece must update the server persistence time.")
	}
	f.requireFeed(t, first.feed, "2/3", !second.lastOutput.Equal(*first.lastOutput))
	last := strings.Repeat("c", 32768-16388)
	f.apply(t, f.machine, textOutput(item, 16388, last))
	full := prefix + "🌱b" + last
	f.requireText(t, 2, 4, full)

	unchanged := f.state(t)
	f.apply(t, f.machine, textOutput(item, 16383, "🌱b"))
	f.apply(t, f.machine, textOutput(item, 16387, "b"))
	f.apply(t, f.machine, textOutput(item, 32768, "d"))
	f.apply(t, f.machine, textOutput(item, 32768, ""))
	f.apply(t, f.machine, textOutput(recordsID(t), 0, strings.Repeat("é", 8192)+"x"))
	f.apply(t, f.machine, textOutput(recordsID(t), 0, ""))
	f.requireUnchanged(t, unchanged)
	f.requireText(t, 2, 4, full)

	next := recordsID(t)
	rollover := strings.Repeat("r", 16384)
	f.apply(t, f.machine, textOutput(next, 0, rollover))
	f.requireText(t, 3, 5, rollover)

	f.apply(t, f.machine, textOutput(next, 16383, "rs"))
	f.requireNote(t, 4, 6, webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING, nil)
	f.requireText(t, 3, 5, rollover)

	f.apply(t, f.machine, textOutput(item, 0, "x"))
	f.requireNote(t, 5, 7, webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING, nil)
	f.requireText(t, 2, 4, full)
}

func TestLeadOutputIdentity(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	a, b := recordsID(t), recordsID(t)
	at := f.apply(t, f.machine, textOutput(a, 9, "missing"))
	var reserved int64
	var began time.Time
	err := f.observer.QueryRow(t.Context(), `
SELECT item_number, began_at FROM thread_output_items WHERE agent_id = $1 AND item_id = $2`,
		f.agentID, a).Scan(&reserved, &began)
	if err != nil || reserved != 2 || !at.contains(began) {
		t.Fatal("A's first gap must reserve its number and beginning time before publishing the gap note.")
	}
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = 2)`, f.agentID) {
		t.Fatal("A gapped item is hidden until its first valid piece.")
	}
	f.requireNote(t, 3, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING, nil)
	f.apply(t, f.machine, textOutput(b, 0, "B"))
	f.requireText(t, 4, 3, "B")
	f.apply(t, f.machine, textOutput(a, 0, "A"))
	f.requireText(t, 2, 4, "A")
	if actual := storetest.Scalar[time.Time](t, f.observer,
		"SELECT began_at FROM thread_items WHERE agent_id = $1 AND number = 2", f.agentID); !actual.Equal(began) {
		t.Fatal("Recovering A must retain its first-sight beginning time.")
	}

	laterTurn := openLaterOutputTurnDouble(t, f)
	// The second machine's approved name and key differ from the producer's.
	otherMachine := f.secondMachine(t)
	head := f.state(t)
	for _, invalid := range []struct {
		name    string
		machine string
		report  *linkv1.ThreadOutput
	}{
		{"wrong producer", f.machine, &linkv1.ThreadOutput{RunId: recordsID(t)}},
		{"wrong start", f.machine, &linkv1.ThreadOutput{StartId: recordsID(t)}},
		{"wrong machine", otherMachine, &linkv1.ThreadOutput{}},
		{"different known turn", f.machine, &linkv1.ThreadOutput{Turn: uint64(laterTurn)}},
		{"unknown turn", f.machine, &linkv1.ThreadOutput{Turn: 2}},
	} {
		report := textOutput(a, 1, "!")
		report.RunId, report.StartId, report.Turn = invalid.report.RunId, invalid.report.StartId, invalid.report.Turn
		f.apply(t, invalid.machine, report)
		if !head.equal(f.state(t)) {
			t.Fatalf("The %s report changed the thread.", invalid.name)
		}
	}
	wrongKind := toolOutput(a, "Other kind", 1, linkv1.ToolStatus_TOOL_STATUS_PENDING)
	f.apply(t, f.machine, wrongKind)
	mismatchedPart := textOutput(recordsID(t), 0, "Wrong part")
	mismatchedPart.Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE
	f.apply(t, f.machine, mismatchedPart)
	f.requireUnchanged(t, head)
	f.requireText(t, 2, 4, "A")

	f.apply(t, f.machine, textOutput(a, 1, "!"))
	f.requireText(t, 2, head.revision+1, "A!")
	assertOutputLeadState(t, f, "working", &laterTurn, head.barrier, true)

	closeOutputLeadDouble(t, f)
	terminal := f.state(t)
	lateAt := f.apply(t, f.machine, textOutput(a, 2, "?"))
	f.requireText(t, 2, terminal.revision+1, "A!?")
	after := f.state(t)
	if after.lastOutput == nil || !lateAt.contains(*after.lastOutput) || after.number != terminal.number {
		t.Fatal("Late output must persist at the accepted report's server time under the original item number.")
	}
	assertOutputLeadState(t, f, "failed", nil, terminal.barrier, true)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT failure_reason = 'runner_restarted' AND NOT failure_before_start
FROM agents WHERE id = $1`, f.agentID) {
		t.Fatal("Late output must preserve the terminal failure reason and phase.")
	}
	f.requireFeed(t, terminal.feed, "2/"+threadDecimal(terminal.revision+1), true)

	// A new watch must follow item numbers even after an older item recovered and grew.
	watch := serveThreadWatch(t, f.leadRecordsFixture, nil, nil)
	reopened := watch.open(t, f.agentID, watch.credential)
	all := requireThreadSnapshot(t, nextThreadFrame(t, reopened), uint64(recordsFeedHead(t, f.observer)), 7, false, 1, 5)
	items := all.GetItems()
	if items[1].GetText() != "A!?" || items[1].GetThreadRevision() != 7 ||
		items[2].GetNote().GetKind() != webv1.ThreadNoteKind_THREAD_NOTE_KIND_OUTPUT_MISSING ||
		items[2].GetThreadRevision() != 2 || items[3].GetText() != "B" || items[3].GetThreadRevision() != 3 {
		t.Fatal("The replacement must order A, the gap note and B by their original numbers with their latest saved revisions.")
	}
}

func TestLeadOutputToolAndNote(t *testing.T) {
	// Serial. The test replaces the process logger.
	f := newThreadOutputFixture(t)
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return attr
		},
	})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	tool := recordsID(t)
	title := strings.Repeat("é", 256)
	f.apply(t, f.machine, toolOutput(tool, title, 2, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS))
	f.requireTool(t, 2, 2, 2, title, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS)
	first := f.state(t)
	f.apply(t, f.machine, toolOutput(tool, "Earlier title", 1, linkv1.ToolStatus_TOOL_STATUS_PENDING))
	f.requireUnchanged(t, first)
	f.apply(t, f.machine, toolOutput(tool, title, 2, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS))
	f.requireUnchanged(t, first)
	requireFixedOutputDiagnostic(t, &logs, func(display string) {
		f.apply(t, f.machine, toolOutput(tool, display, 2, linkv1.ToolStatus_TOOL_STATUS_FAILED))
		f.requireUnchanged(t, first)
	})
	f.requireTool(t, 2, 2, 2, title, linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS)
	f.apply(t, f.machine, toolOutput(tool, "Completed title", 3, linkv1.ToolStatus_TOOL_STATUS_COMPLETED))
	f.requireTool(t, 2, 3, 3, "Completed title", linkv1.ToolStatus_TOOL_STATUS_COMPLETED)
	f.requireThreadKeys(t, 0, "1/1", "2/2", "2/3")

	note := recordsID(t)
	subject := strings.Repeat("é", 512)
	f.applyNumberedThreadOutputDouble(t, 21, noteOutput(note, subject))
	f.requireNote(t, 3, 4, webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED, &subject)
	first = f.state(t)
	f.applyNumberedThreadOutputDouble(t, 22, noteOutput(note, subject))
	f.requireUnchanged(t, first)
	var eventNumber uint64 = 23
	requireFixedOutputDiagnostic(t, &logs, func(display string) {
		f.applyNumberedThreadOutputDouble(t, eventNumber, noteOutput(note, display))
		eventNumber++
		f.requireUnchanged(t, first)
	})
	f.apply(t, f.machine, toolOutput(recordsID(t), title+"x", 1, linkv1.ToolStatus_TOOL_STATUS_PENDING))
	f.apply(t, f.machine, toolOutput(recordsID(t), "Invalid tool revision", 0, linkv1.ToolStatus_TOOL_STATUS_PENDING))
	f.apply(t, f.machine, noteOutput(recordsID(t), subject+"x"))
	f.requireUnchanged(t, first)
	f.requireNote(t, 3, 4, webv1.ThreadNoteKind_THREAD_NOTE_KIND_PERMISSION_REFUSED, &subject)
	f.requireThreadKeys(t, 0, "1/1", "2/2", "2/3", "3/4")
}

// TestLeadOutputItemNumberCapacity checks the item counter before each reservation: a new
// identity and a gap note each need one number, and a full counter refuses the report with the
// fixed error before it submits a wrapped value. The write rolls back at both boundaries.
func TestLeadOutputItemNumberCapacity(t *testing.T) {
	t.Parallel()
	f := newThreadOutputFixture(t)
	known := recordsID(t)
	f.apply(t, f.machine, textOutput(known, 0, "A"))
	for _, boundary := range []struct {
		name   string
		last   int64
		report *linkv1.ThreadOutput
	}{
		{"a new identity at the largest number", math.MaxInt64, textOutput(recordsID(t), 0, "B")},
		{"a gap note of a known item at the largest number", math.MaxInt64, textOutput(known, 9, "C")},
		{"a new identity and its gap note one below the largest number", math.MaxInt64 - 1, textOutput(recordsID(t), 9, "D")},
	} {
		f.setLastItemNumber(t, boundary.last)
		before := f.state(t)
		err := f.applyOutcome(t, boundary.report)
		if !errors.Is(err, errThreadItemsFull) {
			t.Fatalf("Reserving %s must return the fixed error of a full thread.", boundary.name)
		}
		f.requireUnchanged(t, before)
	}

	f.setLastItemNumber(t, math.MaxInt64-1)
	last := recordsID(t)
	f.apply(t, f.machine, textOutput(last, 0, "E"))
	if number := storetest.Scalar[int64](t, f.observer, `
SELECT item_number FROM thread_output_items WHERE agent_id = $1 AND item_id = $2`, f.agentID, last); number != math.MaxInt64 {
		t.Fatal("The last free item number must stay usable.")
	}
}

// setLastItemNumber moves the lead's item counter without adding items.
func (f *threadOutputFixture) setLastItemNumber(t *testing.T, number int64) {
	t.Helper()
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET last_item_number = $2 WHERE id = $1", f.agentID, number)
		return err
	})
	requireRecordsWrite(t, err, "The fixture could not move the item counter.")
}

// applyOutcome consumes one report of the fixture's producer and returns the write's error.
func (f *threadOutputFixture) applyOutcome(t *testing.T, report *linkv1.ThreadOutput) error {
	t.Helper()
	report.AgentId, report.StartId, report.RunId, report.Turn = f.agentID, f.startID, f.runID, 1
	return f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return f.service.ApplyThreadOutput(ctx, tx, f.machine, report)
	})
}

type threadOutputFixture struct {
	*leadRecordsFixture
	machine string
	agentID string
	startID string
	runID   string
}

func newThreadOutputFixture(t *testing.T) *threadOutputFixture {
	t.Helper()
	base := newLeadRecordsFixture(t)
	machineID := base.machine(t)
	base.saveChoice(t, machineID)
	lead := recordsLead(t, machineID)
	start := recordsID(t)
	requireRecordsWrite(t, base.create(t, lead, initialRecordsGoal, start), "The fixture could not create the output lead.")
	f := &threadOutputFixture{base, machineID, lead.GetId(), start, recordsID(t)}
	bindOutputProducerDouble(t, f)
	return f
}

func (f *threadOutputFixture) secondMachine(t *testing.T) string {
	t.Helper()
	tokenID := recordsID(t)
	publicKey := make([]byte, 32)
	publicKey[0] = 1
	var machine machines.Machine
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		machine, err = f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
			PublicKey: publicKey, HostName: "Other scripted machine", TokenID: tokenID,
		})
		if err != nil {
			return err
		}
		if err := f.registry.SetApproved(ctx, tx, machine.ID, machine.ID); err != nil {
			return err
		}
		return f.registry.NoteReady(ctx, tx, machine.ID)
	})
	requireRecordsWrite(t, err, "The fixture could not save a second approved machine.")
	return machine.ID
}

// bindOutputProducerDouble supplies item 2's applied start without routing a live report.
func bindOutputProducerDouble(t *testing.T, f *threadOutputFixture) {
	t.Helper()
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := tx.Exec(ctx, `
UPDATE agents
SET run_id = $2, state = 'working', active_turn = 1, started_at = transaction_timestamp()
WHERE id = $1`, f.agentID, f.runID)
		return err
	})
	requireRecordsWrite(t, err, "The fixture could not bind the output producer.")
}

// closeOutputLeadDouble supplies item 2's terminal projection with a deliberately held folder.
func closeOutputLeadDouble(t *testing.T, f *threadOutputFixture) {
	t.Helper()
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		_, err := tx.Exec(ctx, `
UPDATE agents SET state = 'failed', active_turn = NULL, state_thread_revision = thread_revision,
    failure_reason = 'runner_restarted', last_output_at = '2000-01-01 00:00:00+00'
WHERE id = $1`, f.agentID)
		return err
	})
	requireRecordsWrite(t, err, "The fixture could not close the output lead.")
}

// openLaterOutputTurnDouble seeds item 4's accepted follow-up without submitting a command.
func openLaterOutputTurnDouble(t *testing.T, f *threadOutputFixture) int64 {
	t.Helper()
	var number, revision int64
	err := f.write(t, f.machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		err := tx.QueryRow(ctx, `
UPDATE agents SET last_turn = last_item_number + 1, active_turn = last_item_number + 1,
    last_item_number = last_item_number + 1, thread_revision = thread_revision + 1,
    state_thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_item_number, thread_revision`, f.agentID).Scan(&number, &revision)
		if err != nil {
			return err
		}
		// A follow-up belongs to the running start, just as in promptIdleAgent.
		return insertMessageItem(ctx, tx, f.agentID, f.startID, number, number, revision, ownerMessage, "A later prompt")
	})
	requireRecordsWrite(t, err, "The fixture could not open the later turn.")
	return number
}

type threadOutputWriteTime struct {
	first, last time.Time
}

func (w threadOutputWriteTime) contains(at time.Time) bool {
	return !at.Before(w.first) && !at.After(w.last)
}

func (f *threadOutputFixture) apply(t *testing.T, machineID string, report *linkv1.ThreadOutput) threadOutputWriteTime {
	t.Helper()
	report.AgentId = f.agentID
	if report.StartId == "" {
		report.StartId = f.startID
	}
	if report.RunId == "" {
		report.RunId = f.runID
	}
	if report.Turn == 0 {
		report.Turn = 1
	}
	var window threadOutputWriteTime
	err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&window.first); err != nil {
			return err
		}
		if err := f.service.ApplyThreadOutput(ctx, tx, machineID, report); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&window.last)
	})
	requireRecordsWrite(t, err, "The thread output report could not be consumed.")
	return window
}

// applyNumberedThreadOutputDouble models Link item 3 dispatching each fresh event to the same callback.
func (f *threadOutputFixture) applyNumberedThreadOutputDouble(t *testing.T, number uint64, report *linkv1.ThreadOutput) {
	t.Helper()
	event := &linkv1.Event{Number: number, Report: &linkv1.Event_ThreadOutput{ThreadOutput: report}}
	f.apply(t, f.machine, event.GetThreadOutput())
}

func textOutput(item string, position uint32, text string) *linkv1.ThreadOutput {
	return &linkv1.ThreadOutput{
		ItemId: item, Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
		Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Position: position, Text: text}},
	}
}

func toolOutput(item, title string, revision uint64, status linkv1.ToolStatus) *linkv1.ThreadOutput {
	return &linkv1.ThreadOutput{
		ItemId: item, Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS,
		Part: &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{Title: title, Revision: revision, Status: status}},
	}
}

func noteOutput(item, subject string) *linkv1.ThreadOutput {
	return &linkv1.ThreadOutput{
		ItemId: item, Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE,
		Part: &linkv1.ThreadOutput_Note{Note: &linkv1.OutputNote{
			Kind: linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED, Subject: &subject,
		}},
	}
}

type threadOutputState struct {
	number, revision, barrier, feed, identities int64
	lastOutput                                  *time.Time
}

func (f *threadOutputFixture) state(t *testing.T) threadOutputState {
	t.Helper()
	var state threadOutputState
	err := f.observer.QueryRow(t.Context(), `
SELECT last_item_number, thread_revision, state_thread_revision, last_output_at,
       (SELECT count(*) FROM thread_output_items WHERE agent_id = $1)
FROM agents WHERE id = $1`, f.agentID).Scan(
		&state.number, &state.revision, &state.barrier, &state.lastOutput, &state.identities)
	if err != nil {
		t.Fatal("The fixture could not read the output lead's counters.")
	}
	state.feed = recordsFeedHead(t, f.observer)
	return state
}

func (f *threadOutputFixture) requireUnchanged(t *testing.T, before threadOutputState) {
	t.Helper()
	got := f.state(t)
	if !before.equal(got) {
		t.Fatal("A refused or repeated report changed the number, revision, state barrier, output time, identity, or feed.")
	}
}

func (before threadOutputState) equal(got threadOutputState) bool {
	if before.lastOutput != nil && got.lastOutput != nil && before.lastOutput.Equal(*got.lastOutput) {
		before.lastOutput = got.lastOutput
	}
	return before == got
}

func (f *threadOutputFixture) requireText(t *testing.T, number, revision int64, expected string) {
	t.Helper()
	var actual string
	var gotRevision, turn int64
	err := f.observer.QueryRow(t.Context(), `
SELECT text, revision, turn FROM thread_items WHERE agent_id = $1 AND number = $2 AND kind = 'agent'`,
		f.agentID, number).Scan(&actual, &gotRevision, &turn)
	if err != nil || actual != expected || gotRevision != revision || turn != 1 {
		t.Fatalf("Item %d must contain exactly %d text bytes on turn 1 at revision %d. It contained %d bytes at revision %d.",
			number, len(expected), revision, len(actual), gotRevision)
	}
}

func (f *threadOutputFixture) requireTool(t *testing.T, number, revision, toolRevision int64, title string, status linkv1.ToolStatus) {
	t.Helper()
	var actual string
	var gotRevision, gotToolRevision, turn int64
	var gotStatus int32
	err := f.observer.QueryRow(t.Context(), `
SELECT tool_title, tool_status, tool_revision, revision, turn
FROM thread_items WHERE agent_id = $1 AND number = $2 AND kind = 'tools'`,
		f.agentID, number).Scan(&actual, &gotStatus, &gotToolRevision, &gotRevision, &turn)
	if err != nil || actual != title || gotStatus != int32(status) || gotToolRevision != toolRevision ||
		gotRevision != revision || turn != 1 {
		t.Fatalf("Item %d must store the exact tool title, status %d, tool revision %d and thread revision %d on turn 1.",
			number, status, toolRevision, revision)
	}
}

func (f *threadOutputFixture) requireNote(t *testing.T, number, revision int64, kind webv1.ThreadNoteKind, subject *string) {
	t.Helper()
	var actual *string
	var gotKind int32
	var gotRevision, turn int64
	err := f.observer.QueryRow(t.Context(), `
SELECT note_kind, note_subject, revision, turn FROM thread_items
WHERE agent_id = $1 AND number = $2 AND kind = 'note'`, f.agentID, number).Scan(&gotKind, &actual, &gotRevision, &turn)
	subjectMatches := (actual == nil && subject == nil) || (actual != nil && subject != nil && *actual == *subject)
	if err != nil || gotKind != int32(kind) || !subjectMatches || gotRevision != revision || turn != 1 {
		t.Fatalf("Item %d must store note kind %d with its original optional subject at revision %d on turn 1.", number, kind, revision)
	}
}

func (f *threadOutputFixture) requireThreadKeys(t *testing.T, after int64, keys ...string) {
	t.Helper()
	got := storetest.Rows[string](t, f.observer, `
SELECT key FROM feed WHERE topic = 'agent_thread' AND scope = $1 AND change = 'saved' AND position > $2
ORDER BY position`, f.agentID, after)
	if !slices.Equal(got, keys) {
		t.Fatalf("Expected %d scoped thread saves with the ordered item and revision keys. Found %d.", len(keys), len(got))
	}
}

func (f *threadOutputFixture) requireFeed(t *testing.T, after int64, threadKey string, requireAgent bool) {
	t.Helper()
	f.requireThreadKeys(t, after, threadKey)
	threadCount := storetest.Scalar[int](t, f.observer,
		"SELECT count(*) FROM feed WHERE topic = 'agent_thread' AND position > $1", after)
	if threadCount != 1 {
		t.Fatalf("An ordinary output write must publish one thread reference. It published %d.", threadCount)
	}
	agentCount := storetest.Scalar[int](t, f.observer,
		"SELECT count(*) FROM feed WHERE topic = 'agents' AND scope = '' AND key = $1 AND change = 'saved' AND position > $2",
		f.agentID, after)
	if agentCount > 1 || (agentCount == 1) != requireAgent {
		t.Fatal("The output write must publish one global Agent save exactly when its output timestamp changes.")
	}
}

func assertOutputLeadState(t *testing.T, f *threadOutputFixture, state string, turn *int64, barrier int64, held bool) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = $2 AND active_turn IS NOT DISTINCT FROM $3::bigint AND state_thread_revision = $4
       AND holds_folder = $5 AND start_id = $6 AND run_id = $7
FROM agents WHERE id = $1`, f.agentID, state, turn, barrier, held, f.startID, f.runID) {
		t.Fatal("Historical output changed lead state, active turn, state barrier, hold or producer.")
	}
}

func requireFixedOutputDiagnostic(t *testing.T, logs *bytes.Buffer, conflict func(string)) {
	t.Helper()
	const first, second = "Synthetic display A", "Synthetic display B"
	logs.Reset()
	conflict(first)
	diagnostic := logs.String()
	logs.Reset()
	conflict(second)
	if diagnostic == "" || diagnostic != logs.String() || strings.Contains(diagnostic, first) || strings.Contains(diagnostic, second) {
		t.Fatal("Conflicting output must emit the same fixed diagnostic without either supplied display value.")
	}
}
