package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *stoppedStartFixture) releaseBuilder(t *testing.T) (StartedWorker, reportLead) {
	t.Helper()
	worker := f.builder(t)
	b := f.started(t, worker)
	f.exec(t, "UPDATE tasks SET state='claimed', holder_agent_id=$1 WHERE id='build'", b.agent)
	f.exec(t, "UPDATE agents SET state='idle',active_turn=NULL,idle_release='releasing' WHERE id=$1", b.agent)
	f.end(t, b, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
	return worker, b
}

// A pause while a worker has no process must not require another stop or
// consume a waiting message. Its assignment follows the same session.
func TestIdleWorkerWaitsThroughPause(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		worker, b := f.releaseBuilder(t)
		f.pause(t, "")
		same(t, "The pause stopped", f.stopped(t), f.lead)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			pause, err := projects.ReadPause(ctx, tx, f.project, "")
			if err != nil {
				return err
			}
			if pause.Stopped != 1 {
				t.Errorf("The released worker did not count as stopped: %v", pause)
			}
			_, err = f.service.DeliverMessage(ctx, tx, f.machine, b.agent, ownerMessage, "Continue after the pause.")
			if err != nil {
				return err
			}
			return f.service.wakeWaitingAgents(ctx, tx, f.machine, b.agent, true)
		})
		same(t, "While paused", f.resumed(t))
		if a := f.shown(t, b.agent); a.State != v1.AgentState_AGENT_STATE_IDLE || a.Failure != nil || !a.HoldsFolder {
			t.Fatalf("The pause lost the worker: %v", a)
		}
		f.resume(t, "")
		same(t, "After the pause", f.resumed(t), b.agent)
		if !read[bool](t, f, `SELECT EXISTS (SELECT 1 FROM agents a JOIN model_policy_assignments p ON p.agent_id=a.id AND p.start_id=a.start_id
            JOIN agent_waiting_messages m ON m.agent_id=a.id AND m.start_id=a.start_id WHERE a.id=$1 AND p.id=$2 AND a.idle_release='waking')`, b.agent, worker.Resolution.AssignmentId) {
			t.Fatal("The resumed start lost the waiting message or the assignment.")
		}
	})
}

func TestIdleWorkerCompactsAfterStart(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		worker, b := f.releaseBuilder(t)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.compactAgent(ctx, tx, f.machine, actionLead{agentID: b.agent, startID: &b.start, state: "idle"})
			return err
		})
		compactions := func(c *linkv1.Command) bool { return c.GetCompact().GetAgentId() == b.agent }
		wakes := f.commands(t, func(c *linkv1.Command) bool {
			return c.GetStartAgent().GetAgentId() == b.agent && c.GetStartAgent().GetResumeSessionId() == "scripted-session"
		})
		if len(wakes) != 1 || len(f.commands(t, compactions)) != 0 {
			t.Fatalf("Expected only a wake before confirmation, got %v.", wakes)
		}
		worker.StartID = read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", b.agent)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			selection, err := f.service.modelPolicy.Selection(ctx, tx, b.agent, worker.StartID)
			if err == nil {
				worker.Resolution = selection.GetRequested()
			}
			return err
		})
		f.started(t, worker)
		if got := f.commands(t, compactions); len(got) != 1 || got[0].GetCompact().StartId != worker.StartID || got[0].GetCompact().Turn == 0 {
			t.Fatalf("The resumed start did not receive one compaction: %v", got)
		}
	})
}

func TestIdleWorkerWaitsForUsageReset(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, b := f.releaseBuilder(t)
		until := time.Now().Add(time.Hour)
		f.service.SetUsageHold(func(context.Context, machines.Querier, string, string) (string, time.Time, bool, error) {
			return "account", until, true, nil
		})
		t.Cleanup(func() { usageHoldReaders.Delete(f.service) })
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.DeliverMessage(ctx, tx, f.machine, b.agent, ownerMessage, "Continue after reset.")
			return err
		})
		same(t, "Before the reset", f.resumed(t))
		if !read[bool](t, f, "SELECT EXISTS(SELECT 1 FROM agent_waiting_messages WHERE agent_id=$1 AND usage_held AND unsent)", b.agent) {
			t.Fatal("The release lost the owner's message during the usage hold.")
		}
		until = time.Time{}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.wakeWaitingAgents(ctx, tx, f.machine, b.agent, true)
		})
		same(t, "After the reset", f.resumed(t), b.agent)
	})
}

// A blocked task still belongs to its worker. Moving the task while the
// worker has no process must invalidate that worker's right to resume it.
func TestIdleWorkerNeedsItsTask(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, b := f.releaseBuilder(t)
		check := func(want bool) {
			t.Helper()
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				ok, err := f.service.modelPolicy.CanContinue(ctx, tx, b.agent, b.start)
				if err == nil && ok != want {
					t.Errorf("The worker may continue = %t, want %t.", ok, want)
				}
				return err
			})
		}
		f.exec(t, "UPDATE tasks SET state='blocked' WHERE id='build'")
		check(true)
		f.exec(t, "UPDATE tasks SET holder_agent_id=$1 WHERE id='build'", f.lead)
		check(false)
	})
}
