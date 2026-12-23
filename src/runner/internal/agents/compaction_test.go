package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestInteractiveCompactUsesTheTranscriptBoundary(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	f.l.agent, f.l.id = runnerAgent, runnerStart
	f.l.turn = newRunnerTurn(1)
	f.l.latest, f.l.native = 1, f.nativeSession
	f.exited, f.reported = make(chan struct{}), nativeIdle
	submit := func(number uint64) {
		f.host = nativeHoldHost(t)
		action, err := f.r.admitNative(&linkv1.Command{Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{
			AgentId: runnerAgent, StartId: runnerStart, Turn: number,
		}}}, f.l, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if outcome, err := action(ctx); err != nil || outcome != actionDone {
			t.Fatalf("The keeper did not submit the interactive compact command: %v %v.", outcome, err)
		}
	}

	submit(2)
	f.append(t, `{"type":"system","subtype":"compact_boundary","uuid":"earlier","timestamp":"2001-01-01T00:00:00Z","compactMetadata":{"trigger":"manual"}}
{"type":"system","subtype":"compact_boundary","uuid":"automatic","compactMetadata":{"trigger":"auto"}}`)
	f.pollTranscript()
	if turn := f.currentTranscriptTurn(); turn == nil || turn.t.number != 2 {
		t.Fatal("An unrelated boundary ended the pending compact command.")
	}
	f.append(t, `{"type":"system","subtype":"compact_boundary","uuid":"requested","compactMetadata":{"trigger":"manual"}}`)
	f.pollTranscript()

	submit(3)
	f.append(t, `{"type":"system","subtype":"local_command","uuid":"failed","commandRun":{"command":"compact"}}`)
	f.pollTranscript()

	submit(4)
	f.currentTranscriptTurn().compactAt = time.Now().Add(-nativeGoalLimit)
	f.pollTranscript()

	f.append(t, `{"type":"system","subtype":"compact_boundary","uuid":"terminal","compactMetadata":{"trigger":"manual"}}`)
	f.pollTranscript()
	var turns []uint64
	var ended []uint64
	var failed []uint64
	for _, event := range f.events {
		out := event.GetThreadOutput()
		if out.GetNote().GetKind() == linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED {
			turns = append(turns, out.GetTurn())
		}
		if out.GetNote().GetKind() == linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED {
			failed = append(failed, out.GetTurn())
		}
		if end := event.GetTurnEnded(); end.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			ended = append(ended, end.GetTurn())
		}
	}
	if len(turns) != 4 || turns[0] != 0 || turns[1] != 0 || turns[2] != 2 || turns[3] != 0 ||
		len(failed) != 2 || failed[0] != 3 || failed[1] != 4 ||
		len(ended) != 3 || ended[0] != 2 || ended[1] != 3 || ended[2] != 4 {
		t.Fatalf("Compaction notes went to turns %v, failures went to %v, and turns %v ended.", turns, failed, ended)
	}
}

func TestInteractiveCompactKeepsTheNextOwnerStop(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	compact := &nativeTurn{t: newRunnerTurn(2), compact: true, returned: true, submitted: true, compactAt: time.Now()}
	f.turn = compact
	f.hook(t, `"hook_event_name":"UserPromptSubmit","prompt_id":"owner","prompt":"Check the result."`)
	f.append(t, `{"type":"user","uuid":"prompt","promptId":"owner","message":{"content":"Check the result."}}
{"type":"assistant","uuid":"answer","message":{"content":"The result is ready."}}`)
	f.hook(t, `"hook_event_name":"Stop","prompt_id":"owner","last_assistant_message":"The result is ready."`)
	if f.turn != compact {
		t.Fatal("The owner's Stop closed the compaction before its deadline.")
	}
	compact.compactAt = time.Now().Add(-nativeGoalLimit)
	f.pollTranscript()
	f.flushTranscriptEnd(true)

	var failed, compactEnd, opened, ownerEnd int
	var terminalID string
	for i, event := range f.events {
		out := event.GetThreadOutput()
		if out.GetTurn() == 2 && out.GetNote().GetKind() == linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED {
			failed = i + 1
		}
		if out.GetOwnerPrompt() == "Check the result." {
			opened, terminalID = i+1, out.GetTerminalTurnId()
		}
		end := event.GetTurnEnded()
		if end.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
			switch {
			case end.GetTurn() == 2:
				compactEnd = i + 1
			case terminalID != "" && end.GetTerminalTurnId() == terminalID:
				ownerEnd = i + 1
			}
		}
	}
	if failed == 0 || compactEnd <= failed || opened <= compactEnd || ownerEnd <= opened || f.turn != nil {
		t.Fatalf("Expected the compaction failure and end before the owner's opening and end. Got event positions %d, %d, %d, and %d.",
			failed, compactEnd, opened, ownerEnd)
	}
	if answer := f.answer(terminalID); answer != "The result is ready." {
		t.Fatalf("The terminal turn stored answer %q.", answer)
	}
}

func TestInteractiveCompactDoesNotClaimATerminalRetry(t *testing.T) {
	t.Parallel()
	f := newTranscriptReviewFixture(t)
	compact := &nativeTurn{t: newRunnerTurn(2), compact: true, returned: true, submitted: true, compactAt: time.Now()}
	f.turn = compact
	f.append(t, `{"type":"user","uuid":"other-command","message":{"content":"<command-name>/other</command-name>"}}
{"type":"system","subtype":"local_command","uuid":"other-result","content":"<local-command-stdout>Interrupted</local-command-stdout>"}`)
	f.pollTranscript()
	if f.turn != compact {
		t.Fatal("An interruption of another command closed the website compaction.")
	}
	f.append(t, `{"type":"user","uuid":"website-command","message":{"content":"<command-name>/compact</command-name>\n    <command-message>compact</command-message>\n    <command-args></command-args>"}}`)
	f.pollTranscript()
	f.append(t, `{"type":"system","subtype":"local_command","uuid":"interrupted","content":"<local-command-stdout>Interrupted</local-command-stdout>"}
{"type":"system","subtype":"compact_boundary","uuid":"terminal-retry","compactMetadata":{"trigger":"manual"}}`)
	f.pollTranscript()

	var failed, compacted []uint64
	var ended bool
	for _, event := range f.events {
		out := event.GetThreadOutput()
		switch out.GetNote().GetKind() {
		case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED:
			failed = append(failed, out.GetTurn())
		case linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED:
			compacted = append(compacted, out.GetTurn())
		}
		end := event.GetTurnEnded()
		ended = ended || end.GetTurn() == 2 && end.GetOutcome() == linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
	}
	if len(failed) != 1 || failed[0] != 2 || len(compacted) != 1 || compacted[0] != 0 || !ended || f.turn != nil {
		t.Fatalf("Expected a failure on turn 2 and a standalone completion. Got failures %v and completions %v.", failed, compacted)
	}
}

// compactionUpdate is a report of one compaction in the adapters' shape: the kind comes first.
// A completed update of Claude Code can carry the summary, which the thread never shows.
func compactionUpdate(id, status, summary string) acpFields {
	update := `{"sessionUpdate":"compaction_update","compactionId":` + compactionJSON(id) + `,"status":` + compactionJSON(status)
	if summary != "" {
		update += `,"summary":[{"type":"text","text":` + compactionJSON(summary) + `}]`
	}
	return acpFields{"method": "session/update", "params": json.RawMessage(
		`{"sessionId":"` + acpFixtureSession + `","update":` + update + `}}`)}
}

func compactionSummaryChunk(id, text string) acpFields {
	return acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession +
		`","update":{"sessionUpdate":"compaction_summary_chunk","compactionId":` + compactionJSON(id) +
		`,"content":{"type":"text","text":` + compactionJSON(text) + `}}}`)}
}

func compactionJSON(value string) string {
	body, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(body)
}

// lockedLog collects a session's local log for a test.
type lockedLog struct {
	mu   sync.Mutex
	data bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.data.String()
}

// The runner declares session.compaction, a completed compaction becomes the note "compacted" and a
// failed one the note "compaction failed", once for each compaction identifier. The status
// in_progress and cancelled add nothing, the summary is never shown, and a compaction outside a turn
// is dropped with a fixed local diagnostic (s2-extras-C1).
func TestCompactionNotes(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	script := acpAutoScript().turn(acpFixtureGoal).
		frame(compactionUpdate("compaction-1", "in_progress", "")).
		frame(compactionSummaryChunk("compaction-1", acpFixturePrivate)).
		frame(compactionUpdate("compaction-1", "completed", acpFixturePrivate)).
		frame(compactionUpdate("compaction-1", "completed", "")).
		frame(compactionUpdate("compaction-2", "in_progress", "")).
		frame(compactionUpdate("compaction-2", "failed", "")).
		frame(compactionUpdate("compaction-2", "failed", "")).
		frame(compactionUpdate("compaction-3", "cancelled", "")).
		reply(acpFields{"stopReason": "end_turn"}).
		frame(compactionUpdate("compaction-4", "completed", "")).mark("outside").wait("stay")
	f := build.start(t, script)
	session := f.autoSession(t)
	log := new(lockedLog)
	session.logger = slog.New(slog.NewJSONHandler(log, nil))
	recorded := new(outputEventRecorder)
	terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(recorded))
	requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireMarker(t, "outside")

	frames := f.wire.frames(t)
	var init struct {
		Capabilities struct {
			Session struct {
				Compaction json.RawMessage `json:"compaction"`
			} `json:"session"`
		} `json:"clientCapabilities"`
	}
	if len(frames) == 0 || frames[0].Method != "initialize" || json.Unmarshal(frames[0].Params, &init) != nil ||
		!strings.HasPrefix(string(init.Capabilities.Session.Compaction), "{") {
		t.Fatal("the client did not declare the capability session.compaction as an object")
	}

	var kinds []linkv1.OutputNoteKind
	for _, event := range recorded.snapshot() {
		row := event.GetThreadOutput()
		if strings.Contains(event.String(), acpFixturePrivate) {
			t.Fatal("the turn's output showed the compaction's summary")
		}
		if row.GetKind() != linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_NOTE {
			t.Fatalf("the compaction gave the output %v, want only notes", row)
		}
		if row.GetTurn() != 1 || row.GetItemId() == "" || row.GetNote().Subject != nil {
			t.Fatalf("the compaction's note was %v", row)
		}
		kinds = append(kinds, row.GetNote().GetKind())
	}
	want := []linkv1.OutputNoteKind{linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTED, linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_COMPACTION_FAILED}
	if len(kinds) != len(want) || kinds[0] != want[0] || kinds[1] != want[1] {
		t.Fatalf("the turn's notes were %v, want %v", kinds, want)
	}
	if !guardFixtureWait(f.ctx, func() bool { return strings.Contains(log.String(), "compaction_outside_turn") }) {
		t.Fatal("a compaction outside a turn left no local diagnostic")
	}
	if strings.Contains(log.String(), acpFixturePrivate) {
		t.Fatal("the local diagnostic held the compaction's summary")
	}
}

// Both pinned harnesses name /compact as their compaction command in the harness profile, and a
// harness without one has none (s2-extras-C1).
func TestHarnessCompactionCommand(t *testing.T) {
	t.Parallel()
	for _, harness := range []string{"", claudeHarness, codexHarness} {
		if got := harnessCompactionCommand(harness); got != "/compact" {
			t.Fatalf("the compaction command of %q is %q, want /compact", harness, got)
		}
	}
	if got := harnessCompactionCommand("gemini"); got != "" {
		t.Fatalf("a harness without a compaction command names %q", got)
	}
}
