package agents

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestAutomaticResumeKeepsTheSendBudget checks finding 7 of the review of x8. The runner died after
// the server's third prompt of two messages and before the keeper reported anything of them, so
// both rows still wait as sent, with their budget of sends spent. An automatic resume sends neither
// again: the small one is not in the opening message, and the large one is not queued again as a
// notice. Both are settled as not delivered, with the note that says so. A third message, which was
// sent once, is carried as before.
func TestAutomaticResumeKeepsTheSendBudget(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	const ending = "Wait for my approval before making the change."
	large := strings.Repeat("Large message. ", (messageTextLimit-len(ending))/15) + ending
	texts := []string{"A message that went out three times.", large, survivalWaitingMessage}
	items := make([]int64, 0, len(texts))
	for _, text := range texts {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			delivered, err := f.service.DeliverMessage(ctx, tx, lead.machine, lead.agent, ownerMessage, text)
			items = append(items, int64(delivered.Item))
			return err
		})
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agent_waiting_messages SET dispatched = true, sends = $3 WHERE agent_id = $1 AND item = ANY($2)",
			lead.agent, items[:2], messageSendLimit)
		return err
	})

	oldRun, newRun := f.restartRunner(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	startsBefore := len(f.resumeStarts(t, f.connected))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, lead.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
	})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	starts := f.resumeStarts(t, f.connected)[startsBefore:]
	if len(starts) != 1 {
		t.Fatalf("The inventory queued %d starts, want the lead's.", len(starts))
	}
	if goal, want := starts[0].GetStartAgent().GetGoal(), restartMessage+"\n\n"+repeatLine+"\n"+survivalWaitingMessage; goal != want {
		t.Fatalf("The resumed start opens with %d bytes, want the fixed message and the message that was sent once.", len(goal))
	}
	if got := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", lead.agent); got != 0 {
		t.Fatalf("The resume queued %d notices, want none for a message whose budget is spent.", got)
	}
	for _, item := range items[:2] {
		if f.messageWaits(t, lead, item) || storetest.Scalar[string](t, f.observer,
			"SELECT coalesce(delivery, 'sent') FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, item) != "not_delivered" {
			t.Errorf("Message %d, whose budget is spent, was not settled as not delivered.", item)
		}
	}
	if got := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2`,
		lead.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED)); got != 2 {
		t.Errorf("The thread has %d notes of a message that was not delivered, want 2.", got)
	}
}
