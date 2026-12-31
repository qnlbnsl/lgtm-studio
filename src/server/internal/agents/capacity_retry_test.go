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

func workerLoad(t *testing.T, f *workersFixture, cpu int) {
	t.Helper()
	storetest.Exec(t, f.observer, "UPDATE link_connections SET cpu_percent=$1,memory_percent=20,load_at=clock_timestamp(),worker_cores=32,resource_window=16 WHERE machine_id=$2", cpu, f.connected)
}

func crashWaitingForCapacity(t *testing.T) (*workersFixture, reportLead, time.Time) {
	t.Helper()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	now := time.Now()
	workerLoad(t, f, 98)
	f.sweepAt(t, now)
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_crash_restarts WHERE agent_id=$1", worker.agent); n != 0 {
		t.Fatalf("Capacity delay consumed a restart decision (%d)", n)
	}
	return f, worker, now
}

func TestCapacityRetryAfterCrash(t *testing.T) {
	t.Parallel()
	f, worker, now := crashWaitingForCapacity(t)
	workerLoad(t, f, 10)
	f.sweepAt(t, now.Add(time.Minute))
	if f.record(t, worker.agent).GetState() != webv1.AgentState_AGENT_STATE_STARTING {
		t.Fatal("The crash was not retried.")
	}
}

func TestCapacityRetryDuringRenewal(t *testing.T) {
	t.Parallel()
	f, worker, report, started := idleRegistryTeamLead(t)
	f.endAgent(t, report, false)
	storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_renewal='stopping' WHERE id=$1", worker.ID)
	renew := func() {
		t.Helper()
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.startWaitingRenewals(ctx, tx, f.connected, false)
		})
	}
	workerLoad(t, f, 98)
	renew()
	if !storetest.Scalar[bool](t, f.observer, "SELECT state='stopped' AND sign_in_renewal IS NOT DISTINCT FROM 'stopping' FROM agents WHERE id=$1", worker.ID) {
		t.Fatal("Capacity delay cancelled a renewal.")
	}
	workerLoad(t, f, 10)
	renew()
	next := f.lastStart(t)
	if next.GetAgentId() != worker.ID || next.GetResumeSessionId() != started.SessionId || storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", worker.ID) == worker.StartID {
		t.Fatal("Renewal did not resume the session.")
	}
}

func TestCapacityRetryDuringReplacement(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	migrateBoard(t, f)
	storetest.Exec(t, f.observer, "CREATE TABLE requests(id text, agent_id text, open boolean,kind text,task_id text,sprint_id text);CREATE TABLE usage_turns(agent_id text)")
	worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET state='failed',failure_reason='other',failure_before_start=true,active_turn=NULL,holds_folder=false WHERE id=$1", worker.ID)
	work := stalledWork{Kind: "start", Machine: f.connected, Worker: worker.ID, ProjectLead: f.leadReport.agent}
	now := time.Now()
	recoverWork := func(at time.Time) {
		t.Helper()
		f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
			return f.service.recoverWork(ctx, tx, work, at)
		})
	}
	recoverWork(now)
	workerLoad(t, f, 98)
	recoverWork(now.Add(2 * time.Minute))
	if !storetest.Scalar[bool](t, f.observer, "SELECT attempts=0 AND tried=0 FROM work_recovery_budgets WHERE work_id=$1", work.id()) {
		t.Fatal("Capacity delay consumed a replacement attempt.")
	}
	workerLoad(t, f, 10)
	recoverWork(now.Add(3 * time.Minute))
	if !storetest.Scalar[bool](t, f.observer, "SELECT attempts=1 AND tried=$2 FROM work_recovery_budgets WHERE work_id=$1", work.id(), replaced) {
		t.Fatal("Did not start a replacement when capacity returned.")
	}
}

func TestCapacityRetryExpiresAfterCrash(t *testing.T) {
	t.Parallel()
	f, worker, now := crashWaitingForCapacity(t)
	workerLoad(t, f, 10)
	for _, n := range []int{1, 2} {
		f.sweepAt(t, now.Add(crashWindow+time.Duration(n)*time.Minute))
	}
	if f.record(t, worker.agent).GetState() != webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatal("A stale crash restarted.")
	}
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM thread_items WHERE agent_id=$1 AND note_subject LIKE '%restart window%'", worker.agent); n != 1 {
		t.Fatalf("The expired retry produced %d explanations, want one.", n)
	}
}
