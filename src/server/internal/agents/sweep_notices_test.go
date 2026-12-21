package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestWorkerNotices covers the stall that the sweep notices, once in a turn, and the delivery of
// notices: a notice to an idle lead begins a turn, and a notice to a lead that stops waits until
// the lead is resumed and has started.
func TestWorkerNotices(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	lead := f.leadReport
	f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		text := map[WorkerChangeKind]string{WorkerTurnEnded: "turn ended", WorkerEnded: "ended", WorkerStalled: "stalled"}[change.Kind]
		return f.service.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.LeadID, "notice: "+text)
	})

	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)

	notices := func() int64 {
		return storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND origin = 'notice' AND origin_agent_id = $2`, lead.agent, lead.agent)
	}
	waiting := func() int64 {
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", lead.agent)
	}
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

	// The worker has stored nothing for less than the stall's time.
	if err := f.service.Sweep(t.Context(), now.Add(workerStallAfter-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if notices() != 0 {
		t.Fatal("The sweep called a worker stalled before the stall's time passed.")
	}
	if err := f.service.Sweep(t.Context(), now.Add(workerStallAfter+time.Minute)); err != nil {
		t.Fatal(err)
	}
	if notices() != 1 {
		t.Fatalf("The stalled worker gave its lead %d notices, want 1.", notices())
	}
	noticeItem := storetest.Scalar[int64](t, f.observer, `
SELECT coalesce((SELECT i.number FROM thread_items i JOIN agents a ON a.id = i.agent_id
    WHERE i.agent_id = $1 AND i.origin = 'notice' AND i.text = 'notice: stalled'
        AND i.turn = i.number AND a.active_turn = i.number AND a.state = 'working'), 0)`, lead.agent)
	if noticeItem == 0 {
		t.Fatal("The notice to the idle lead did not begin a turn of its own.")
	}
	// The notice reads as begun only on the machine's receipt (Delivery receipt, rule 5).
	noticeDelivery := func() string {
		return storetest.Scalar[string](t, f.observer, "SELECT coalesce(delivery, 'sent') FROM thread_items WHERE agent_id = $1 AND number = $2", lead.agent, noticeItem)
	}
	if got := noticeDelivery(); got != "sent" {
		t.Fatalf("The notice reads %q before the lead's machine received it, want sent.", got)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyMessageDelivered(ctx, tx, lead.machine, &linkv1.MessageDelivered{AgentId: lead.agent, StartId: lead.start,
			RunId: lead.run, Item: uint64(noticeItem), Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN})
	})
	if got := noticeDelivery(); got != "began_turn" {
		t.Fatalf("The notice reads %q after its receipt, want began_turn.", got)
	}
	if err := f.service.Sweep(t.Context(), now.Add(3*workerStallAfter)); err != nil {
		t.Fatal(err)
	}
	if notices() != 1 {
		t.Fatal("The lead heard twice of one stall in one turn.")
	}

	// The lead is asked to stop. A notice waits while it stops and after it stopped.
	f.intent(t, lead, false, true)
	f.turnEnd(t, worker, worker.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if notices() != 1 || waiting() != 1 {
		t.Fatalf("The notice to a stopping lead was delivered (%d notices, %d waiting).", notices(), waiting())
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if err := f.service.Sweep(t.Context(), now.Add(4*workerStallAfter)); err != nil {
		t.Fatal(err)
	}
	if notices() != 1 || waiting() != 1 {
		t.Fatal("The notice to a stopped lead did not keep waiting.")
	}

	// The resumed lead receives the waiting notice once it has started.
	if _, err := f.resume(t, lead.agent, "carry on"); err != nil {
		t.Fatalf("The stopped lead could not be resumed: %v", err)
	}
	resumed := lead
	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	resumed.run = recordsID(t)
	if waiting() != 1 {
		t.Fatal("The notice did not wait while the resumed lead was starting.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(resumed.run))
	})
	if notices() != 2 || waiting() != 0 {
		t.Fatalf("The started lead did not receive the waiting notice (%d notices, %d waiting).", notices(), waiting())
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items i JOIN agents a ON a.id = i.agent_id
    WHERE i.agent_id = $1 AND i.origin = 'notice' AND i.text = 'notice: turn ended'
        AND i.turn = a.active_turn AND i.number > i.turn AND i.start_id = $2)`, lead.agent, resumed.start) {
		t.Fatal("The waiting notice did not join the resumed lead's working turn.")
	}
}
