package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestRunChangedLostAgents restarts the client while two leads and their workers run. RunChanged
// fails every lost agent before any lead hears of a worker, so each notice waits for its lead's
// resume, even for a worker whose identifier sorts before its lead's. Every lost agent carries the
// time of its loss until it is resumed. A start that the restart interrupted is lost too.
func TestRunChangedLostAgents(t *testing.T) {
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	var leadStates []string
	f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		var state string
		if err := tx.QueryRow(ctx, "SELECT state FROM agents WHERE id = $1", change.LeadID).Scan(&state); err != nil {
			return err
		}
		leadStates = append(leadStates, state)
		return f.service.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.WorkerID, "notice: ended")
	})

	startWorker := func() reportLead {
		t.Helper()
		started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
		if err != nil {
			t.Fatal(err)
		}
		worker := f.workerReport(t, started)
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
		})
		return worker
	}
	worker := startWorker()
	early := startWorker()
	// A second lead starts after the early worker, so the early worker's identifier sorts before
	// the identifier of the lead it now belongs to.
	later := f.lead(t, f.connected, "working", true)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET started_by_agent_id = $2 WHERE id = $1", early.agent, later.agent)
		return err
	})
	if early.agent > later.agent {
		t.Fatal("The fixture did not give the early worker an identifier before its lead's.")
	}
	interrupted, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}

	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: lead.run, RunID: recordsID(t), FirstEventNumber: 1})
	})
	for _, state := range leadStates {
		if state != "failed" {
			t.Fatalf("A lead heard of a worker while it was %s, want failed: %v.", state, leadStates)
		}
	}
	if len(leadStates) != 2 {
		t.Fatalf("The restart passed %d changes of workers, want 2.", len(leadStates))
	}
	for _, agent := range []string{lead.agent, worker.agent, early.agent, later.agent} {
		record := f.record(t, agent)
		if record.GetState() != webv1.AgentState_AGENT_STATE_FAILED ||
			record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_CLIENT_RESTARTED || record.LostAt == nil {
			t.Fatalf("Agent %s was not failed with client restarted and a time of loss.", agent)
		}
	}
	notices := func(leadID string) int64 {
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND origin = 'notice'", leadID)
	}
	waiting := func(leadID string) int64 {
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", leadID)
	}
	if notices(lead.agent) != 0 || notices(later.agent) != 0 || waiting(lead.agent) != 1 || waiting(later.agent) != 1 {
		t.Fatalf("The notices of the lost workers did not wait for their leads: %d and %d delivered, %d and %d waiting.",
			notices(lead.agent), notices(later.agent), waiting(lead.agent), waiting(later.agent))
	}

	// The restart interrupted the reviewer's start.
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleCommand(ctx, tx, link.Settlement{
			MachineID: f.connected, Outcome: link.OutcomeInterrupted,
			Command: &linkv1.Command{Id: interrupted.StartID, Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{AgentId: interrupted.ID}}},
		})
	})
	record := f.record(t, interrupted.ID)
	if record.GetFailure().GetReason() != webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_INTERRUPTED || record.LostAt == nil {
		t.Fatal("The interrupted start did not carry a time of loss.")
	}

	// The resume clears the mark, and the started lead hears of its worker after the carry-on message.
	// The next client proves the lead's process group gone and reports the cleanup.
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_RESTARTED))
	})
	if _, err := f.resume(t, lead.agent, ""); err != nil {
		t.Fatalf("The lost lead could not be resumed: %v", err)
	}
	if f.record(t, lead.agent).LostAt != nil {
		t.Fatal("The resumed lead kept its time of loss.")
	}
	if f.record(t, later.agent).LostAt == nil {
		t.Fatal("The resume of one lead cleared another agent's time of loss.")
	}
	resumed := lead
	resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	resumed.run = recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(resumed.run))
	})
	if waiting(lead.agent) != 0 || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items n JOIN thread_items c ON c.agent_id = n.agent_id
    WHERE n.agent_id = $1 AND n.origin = 'notice' AND n.origin_agent_id = $2 AND n.start_id = $3
        AND n.delivery IS DISTINCT FROM 'not_delivered'
        AND c.text = $4 AND c.start_id = $3 AND c.number < n.number)`, lead.agent, worker.agent, resumed.start, carryOnMessage) {
		t.Fatal("The resumed lead did not hear of its lost worker after the carry-on message.")
	}
}
