package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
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

// A refused or stopped wake has no new author. The earlier observation
// must still exclude its vendor from the review of the build.
func TestIdleUnobservedWakeKeepsAuthor(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"active", "completed"} {
		for _, reason := range []linkv1.AgentReportReason{
			linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER,
			linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED,
			linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED,
		} {
			t.Run(state+"/"+reason.String(), func(t *testing.T) {
				t.Parallel()
				eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
					worker, b := f.releaseBuilder(t)
					if state == "completed" {
						f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", b.agent)
						f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id='build'")
					}
					wake := f.wakeBuilder(t, b)
					f.dispatchWake(t, wake, true)
					w := reportLead{agent: b.agent, start: wake.Id, machine: b.machine, run: recordsID(t)}
					if reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
						f.stop(t, w, reason)
					} else {
						f.write(t, func(ctx context.Context, tx *store.Tx) error {
							return f.service.ApplyAgentStartFailed(ctx, tx, f.machine, &linkv1.AgentStartFailed{
								AgentId: w.agent, StartId: w.start, RunId: w.run, Reason: reason})
						})
					}
					if !read[bool](t, f, `SELECT EXISTS (SELECT 1 FROM model_policy_assignments a JOIN model_policy_resolutions r ON r.id=a.resolution_id
 WHERE a.id=$1 AND a.state=$2 AND a.start_id=$3 AND a.resolution_id=$4 AND a.request=r.request AND a.resolution=r.resolution)`,
						worker.Resolution.AssignmentId, state, b.start, worker.Resolution.Id) {
						t.Fatal("The original assignment did not return to its verified start.")
					}
					f.exec(t, "UPDATE tasks SET state='done',holder_agent_id=NULL WHERE id='build'")
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						r, err := f.service.modelPolicy.TaskRequest(ctx, tx, "review")
						if err == nil && (len(r.Request.AuthorVendors) != 1 || r.Request.AuthorVendors[0] != worker.Resolution.Selection.Vendor) {
							t.Errorf("The review lost its author: %v", r.Request.AuthorVendors)
						}
						return err
					})
					f.exhausted = "claude"
					if worker.Harness == "claude" {
						f.exhausted = "codex"
					}
					if _, err := f.start(t, v1.AgentRole_AGENT_ROLE_REVIEWER, "review"); err == nil {
						t.Fatal("The author's own vendor could review its work.")
					}
					f.exhausted = ""
					f.reviewStarts(t)
				})
			})
		}
	}
}

func (f *stoppedStartFixture) wakeBuilder(t *testing.T, b reportLead) *linkv1.Command {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.wakeFor(ctx, tx, f.machine, b.agent, idleNextCompact)
	})
	return f.builderWake(t, b)
}

func (f *stoppedStartFixture) builderWake(t *testing.T, b reportLead) *linkv1.Command {
	t.Helper()
	wakes := f.commands(t, func(c *linkv1.Command) bool {
		return c.GetStartAgent().GetAgentId() == b.agent && c.GetStartAgent().GetResumeSessionId() == "scripted-session"
	})
	if len(wakes) == 0 {
		t.Fatal("The builder did not wake.")
	}
	wake := wakes[len(wakes)-1]
	wake.Id = read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", b.agent)
	if wake.GetStartAgent().KeepCheckout {
		t.Fatal("The wake would retain the checkout after an ordinary stop.")
	}
	return wake
}

func (f *stoppedStartFixture) dispatchWake(t *testing.T, wake *linkv1.Command, want bool) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		ok, err := f.service.CheckCommandModel(ctx, tx, f.machine, wake)
		if err == nil && ok != want {
			t.Errorf("The wake was approved = %t, want %t.", ok, want)
		}
		return err
	})
}

func TestIdlePlacementWaitsBeforeAndAtDispatch(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		worker, b := f.releaseBuilder(t)
		waiting := func() {
			t.Helper()
			if !read[bool](t, f, `SELECT EXISTS(SELECT 1 FROM agents a JOIN agent_waiting_messages m ON m.agent_id=a.id AND m.start_id=a.start_id
 JOIN model_policy_assignments p ON p.agent_id=a.id AND p.start_id=a.start_id
 WHERE a.id=$1 AND a.start_id=$2 AND a.state='idle' AND a.idle_release='released' AND a.holds_folder AND p.state='active' AND m.unsent)`, b.agent, b.start) {
				t.Fatal("A temporary refusal lost the released agent or its waiting message.")
			}
		}
		retry := func() *linkv1.Command {
			t.Helper()
			f.exhausted = ""
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return f.service.wakeWaitingAgents(ctx, tx, f.machine, b.agent, true)
			})
			return f.builderWake(t, b)
		}
		f.exhausted = worker.Harness
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.DeliverMessage(ctx, tx, f.machine, b.agent, ownerMessage, "Keep this message.")
			return err
		})
		waiting()
		wake := retry()
		f.exhausted = worker.Harness
		f.dispatchWake(t, wake, false)
		f.exec(t, "UPDATE link_commands SET policy_refused=true WHERE id=$1", wake.Id)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.SettleCommand(ctx, tx, link.Settlement{MachineID: f.machine, Command: wake, Outcome: link.OutcomeFailed})
		})
		waiting()
		f.dispatchWake(t, retry(), true)
	})
}

func TestIdleAuthorReceivesReviewDuringWake(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, b := f.releaseBuilder(t)
		f.exec(t, "UPDATE model_policy_assignments SET state='completed' WHERE agent_id=$1", b.agent)
		wake := f.wakeBuilder(t, b)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.modelPolicy.ReturnForChanges(ctx, tx, b.agent, "build")
		})
		if !read[bool](t, f, "SELECT state='active' FROM model_policy_assignments WHERE agent_id=$1", b.agent) {
			t.Fatal("The review lost the author.")
		}
		f.dispatchWake(t, wake, true)
	})
}
