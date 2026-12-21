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

// TestRunChangedLostAgents restarts the client while two leads and their workers run, and their
// keepers are gone with it. The run change fails nothing. The new client's recovery then reports
// each agent ended with "client restarted", a worker before its lead. A notice about a worker waits
// while its lead belongs to the older run, and then for the lead's resume, even for a worker whose
// identifier sorts before its lead's. Every lost agent carries the time of its loss until it is
// resumed. A start that the restart interrupted is lost too.
func TestRunChangedLostAgents(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	lead := f.leadReport
	changes := 0
	f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
		changes++
		return f.service.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.LeadID, "notice: ended")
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

	oldRun, newRun := f.restartClient(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	if changes != 0 || f.record(t, lead.agent).GetState() != webv1.AgentState_AGENT_STATE_WORKING {
		t.Fatal("The run change failed an agent before the client reported its end.")
	}
	// The recovery proves each keeper gone. The early worker ends while its lead still works.
	for _, ended := range []reportLead{early, worker, later, lead} {
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, f.connected, ended.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_CLIENT_RESTARTED))
		})
	}
	if changes != 2 {
		t.Fatalf("The restart passed %d changes of workers, want 2.", changes)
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

	// The new client's inventory arrives and opens the start gate. The resume clears the mark,
	// and the started lead hears of its worker after the carry-on message.
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", f.connected)
		return err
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
	resumed.run = newRun
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(resumed.run))
	})
	if waiting(lead.agent) != 0 || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items n JOIN thread_items c ON c.agent_id = n.agent_id
    WHERE n.agent_id = $1 AND n.origin = 'notice' AND n.origin_agent_id = $2 AND n.start_id = $3
        AND n.delivery IS DISTINCT FROM 'not_delivered'
        AND c.text = $4 AND c.start_id = $3 AND c.number < n.number)`, lead.agent, lead.agent, resumed.start, carryOnMessage) {
		t.Fatal("The resumed lead missed its pending system notice after the carry-on message.")
	}
}

// restartClient admits a new client process on the fixture's machine. Every agent of the machine
// that is bound to a run is bound to the older run, which the machine announced before.
func (f *workersFixture) restartClient(t *testing.T) (oldRun, newRun string) {
	t.Helper()
	admit := func(run string) {
		stream := recordsID(t)
		_, err := f.commands.BecomeCurrent(t.Context(), f.connected, stream, "127.0.0.1", link.RunAnnouncement{ID: run, FirstEventNumber: 1})
		requireRecordsWrite(t, err, "Link could not admit the scripted client run.")
		f.commands.mu.Lock()
		f.commands.streams[f.connected] = stream
		f.commands.mu.Unlock()
		f.commands.connect(f.connected)
	}
	oldRun, newRun = recordsID(t), recordsID(t)
	admit(oldRun)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET run_id = $2 WHERE machine_id = $1 AND run_id IS NOT NULL", f.connected, oldRun)
		return err
	})
	admit(newRun)
	return oldRun, newRun
}
