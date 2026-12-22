package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"testing/synctest"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestSprint5PermissionAtFullToolTable is the test of finding 1 of the review of the client
// item. A permission request with a title of 1,024 bytes arrives once the tool table is full.
// The agent receives its answer, the thread receives the note, and the agent keeps running.
// Untitled starts leave the smallest margin after the table is full, so that case fails while
// the permission room is still held when the note is recorded. An escaped title fails while the
// title is charged inside the note's record.
func TestSprint5PermissionAtFullToolTable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, title string
		startTitle  func(int) string
	}{
		{"plain_title", strings.Repeat("t", 1024), longToolTitle},
		{"escaped_title", strings.Repeat("<", 1024), longToolTitle},
		{"untitled_starts", strings.Repeat("t", 1024), func(int) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				var recorded outputEventRecorder
				var full, stops int
				opts := outputFixtureOptions(&recorded)
				opts.Diagnostic = func(note string) {
					if note == fullToolDiagnostic {
						full++
					}
				}
				opts.StopGroup = func(context.Context) error {
					stops++
					return nil
				}
				out := newACPTurnOutput(opts)
				defer out.discard()
				out.sink.Release(acpTurnProofRoom)
				turn := make(chan linkv1.TurnOutcome, 1)
				a := newBudgetAgent(t)
				defer a.close()
				a.session.mu.Lock()
				a.session.id = outputSession
				a.session.pending = &acpPending{id: 1, turn: turn, output: out, proved: true}
				a.session.mu.Unlock()

				const starts = 80
				for i := range starts {
					a.write(toolCallFrame(i, "tool_call", "in_progress", tc.startTitle(i)))
				}
				rows := recorded.snapshot()
				if len(rows) == 0 || full == 0 || len(rows)+full != starts {
					t.Fatalf("the tool table reported %d starts and %d full-table diagnostics for %d calls", len(rows), full, starts)
				}

				// Read the reply concurrently because the session writes it before recording the note.
				reply := make(chan []byte, 1)
				go func() {
					line, _ := a.requests.ReadBytes('\n')
					reply <- line
				}()
				a.write(`{"jsonrpc":"2.0","id":73,"method":"session/request_permission","params":{"sessionId":` +
					outputJSON(outputSession) + `,"options":[{"optionId":"deny","kind":"reject_once"}],"toolCall":{"title":` +
					outputJSON(tc.title) + "}}}\n")
				var answer struct {
					ID     int `json:"id"`
					Result struct {
						Outcome map[string]string `json:"outcome"`
					} `json:"result"`
				}
				select {
				case line := <-reply:
					if err := json.Unmarshal(line, &answer); err != nil || answer.ID != 73 ||
						answer.Result.Outcome["outcome"] != "selected" || answer.Result.Outcome["optionId"] != "deny" {
						t.Errorf("permission request received an unexpected reply %q", line)
					}
				default:
					t.Error("permission request received no reply")
				}
				events := recorded.snapshot()
				if len(events) != len(rows)+1 {
					t.Errorf("permission request added %d rows, want one note", len(events)-len(rows))
				} else if note := events[len(rows)].GetThreadOutput().GetNote(); note.GetKind() != linkv1.OutputNoteKind_OUTPUT_NOTE_KIND_PERMISSION_REFUSED || note.GetSubject() != tc.title {
					t.Error("permission note did not preserve the refused request's subject")
				}
				if a.ended() || stops != 0 {
					t.Fatalf("permission request ended the session: %t, stops: %d", a.ended(), stops)
				}

				a.write(toolCallFrame(0, "tool_call_update", "completed", ""))
				events = recorded.snapshot()
				if len(events) != len(rows)+2 || events[len(rows)+1].GetThreadOutput().GetTool().GetRevision() != 2 {
					t.Error("the turn did not report a tool completion after the permission note")
				}
				a.write(budgetReply(1, []byte(`{"stopReason":"end_turn"}`)))
				if outcome := <-turn; outcome != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED || stops != 0 {
					t.Errorf("the turn ended with %v and %d stops", outcome, stops)
				}
			})
		})
	}
}
