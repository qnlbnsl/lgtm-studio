package agents

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *stoppedStartFixture) updateBundle(t *testing.T, since string) {
	t.Helper()
	f.exec(t, `INSERT INTO harness_updates(update_id,machine_id,machine_name,harness,command_id,from_version,to_version,started_at,downloaded_at,models_checked_at,step,bundle_since)
 SELECT 'update',machine_id,'machine',harness,'install','1','2',clock_timestamp(),clock_timestamp(),clock_timestamp(),3,`+since+` FROM agents WHERE id=$1`, f.lead)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.beginHarnessRestarts(ctx, tx, f.machine, "install")
	})
}

func (f *stoppedStartFixture) updateStops(t *testing.T) []*linkv1.Command {
	return f.commands(t, func(c *linkv1.Command) bool { return c.GetStopAgent().GetHarnessUpdate() })
}

func (f *stoppedStartFixture) confirmUpdateStart(t *testing.T, agent string) {
	t.Helper()
	commands := f.commands(t, func(c *linkv1.Command) bool {
		return c.GetStartAgent().GetAgentId() == agent && c.GetStartAgent().GetResumeSessionId() != ""
	})
	if len(commands) != 1 {
		t.Fatalf("Expected one replacement of %s, got %v", agent, commands)
	}
	start := commands[0].GetStartAgent()
	if start.GetResumeSessionId() != "scripted-session" || (start.Goal != "" && !strings.Contains(start.Goal, "between two of your tool calls")) {
		t.Fatalf("Unexpected continuation %q, %q", start.GetResumeSessionId(), start.Goal)
	}
	report := &linkv1.AgentStarted{AgentId: agent, StartId: read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", agent), RunId: recordsID(t), SessionId: start.GetResumeSessionId()}
	if policy := start.LaunchPolicy; policy != nil {
		report.ObservedSelection = &v1.ModelObservedSelection{ResolutionId: policy.ResolutionId, Selection: policy.GetApprovedModel().GetModel(), Placement: policy.Placement}
		f.exec(t, "UPDATE model_policy_attempts SET state='uncertain' WHERE resolution_id=$1", policy.ResolutionId)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.machine, report)
	})
}

func TestHarnessUpdateTakesTheFirstGap(t *testing.T) {
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, worker, _ := f.team(t)
		f.service.RegisterWorkerChanges(func(_ context.Context, _ *store.Tx, change WorkerChange) error {
			if change.Kind == WorkerEnded {
				t.Error("The lead heard that a worker ended.")
			}
			return nil
		})
		f.updateBundle(t, "clock_timestamp()")
		stops := f.updateStops(t)
		if len(stops) != 1 || !stops[0].GetStopAgent().MayRefuse || !stops[0].GetStopAgent().KeepCheckout || read[int](t, f, "SELECT agents_total FROM harness_updates") != 2 {
			t.Fatalf("Expected one stop and two living agents, got %v", stops)
		}
		busy, free := lead, worker
		if stops[0].GetStopAgent().AgentId != lead.agent {
			busy, free = worker, lead
		}
		stops[0].Id = read[string](t, f, "SELECT command_id FROM agent_stop_intents WHERE agent_id=$1", busy.agent)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.SettleCommand(ctx, tx, link.Settlement{MachineID: f.machine, Command: stops[0], Outcome: link.OutcomeFailed})
		})
		stops = f.updateStops(t)
		if len(stops) != 2 || stops[1].GetStopAgent().AgentId != free.agent {
			t.Fatalf("The other agent waited for a long call. %v", stops)
		}
		f.end(t, free, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		same(t, "The replacement started", f.resumed(t), free.agent)
		// A new service recovers the outstanding replacement from the database.
		old := f.service
		f.service = NewService(f.db, old.sessions, old.registry, old.commands, old.projects, old.follower, t.Context())
		f.service.SetModelPolicy(old.modelPolicy)
		f.service.WorkerBoard, f.service.Workflows = old.WorkerBoard, old.Workflows
		f.service.RegisterWorkerChanges(old.workerChanges)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.advanceHarnessRestarts(ctx, tx, f.machine, "", true)
		})
		if len(f.updateStops(t)) != 2 || read[int](t, f, "SELECT agents_restarted FROM harness_updates") != 0 {
			t.Fatal("The next stop preceded the replacement's start report.")
		}
		f.confirmUpdateStart(t, free.agent)
		if len(f.updateStops(t)) != 3 || read[int](t, f, "SELECT agents_restarted FROM harness_updates") != 1 {
			t.Fatal("The next stop did not follow the start report.")
		}
		f.end(t, busy, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.confirmUpdateStart(t, busy.agent)
		if !read[bool](t, f, "SELECT agents_restarted=2 AND state=2 AND ended_at IS NOT NULL FROM harness_updates") {
			t.Fatal("The update did not finish.")
		}
	})
}

func TestHarnessUpdateRestartsOnlyAgentsOlderThanTheBundle(t *testing.T) {
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		f.team(t)
		f.updateBundle(t, "(SELECT min(coalesce(started_at,created_at)) FROM agents)")
		if len(f.updateStops(t)) != 0 || !read[bool](t, f, "SELECT state=2 AND agents_total=0 FROM harness_updates") {
			t.Fatal("An agent that already ran the bundle was restarted.")
		}
	})
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, worker, _ := f.team(t)
		f.updateBundle(t, "(SELECT started_at FROM agents WHERE id='"+worker.agent+"')")
		stops := f.updateStops(t)
		if len(stops) != 1 || stops[0].GetStopAgent().AgentId != lead.agent || read[int](t, f, "SELECT agents_total FROM harness_updates") != 1 {
			t.Fatal("Only the lead started before the bundle came.")
		}
	})
}

func TestHarnessUpdateYieldsToOwner(t *testing.T) {
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, worker, _ := f.team(t)
		outbox := f.service.commands.(interface{ RegisterPart(link.PartHooks) error })
		if err := outbox.RegisterPart(link.PartHooks{
			CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{link.CommandStopAgent: f.service.SettleCommand},
		}); err != nil {
			t.Fatal(err)
		}
		f.updateBundle(t, "clock_timestamp()")
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			m, err := f.service.registry.Lock(ctx, tx, f.machine)
			if err != nil {
				return err
			}
			return f.service.stopByOwner(ctx, tx, m, actionLead{agentID: worker.agent, startID: &worker.start, state: "working"})
		})
		f.pause(t, "")
		f.end(t, lead, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.end(t, worker, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		same(t, "Started while paused", f.resumed(t))
		if !read[bool](t, f, "SELECT state=2 AND agents_restarted=2 FROM harness_updates") {
			t.Fatal("The update kept waiting for a stopped agent.")
		}
		f.resume(t, "")
		same(t, "Started after the pause", f.resumed(t), lead.agent)
	})
}

func TestHarnessUpdateWaitsForOwnerAndContinuesAfterStartError(t *testing.T) {
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		lead, worker, _ := f.team(t)
		f.service.RegisterRequestHooks(RequestHooks{Waits: func(context.Context, machines.Querier, []string) (map[string][]RequestWait, error) {
			return map[string][]RequestWait{lead.agent: {{ID: "owner"}}}, nil
		}})
		f.updateBundle(t, "clock_timestamp()")
		if stops := f.updateStops(t); len(stops) != 1 || stops[0].GetStopAgent().AgentId != worker.agent {
			t.Fatal("The update interrupted a request.")
		}
		f.end(t, worker, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		start := read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", worker.agent)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, f.machine, &linkv1.AgentStartFailed{AgentId: worker.agent, StartId: start, RunId: worker.run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER})
		})
		if len(f.updateStops(t)) != 1 || read[int](t, f, "SELECT agents_restarted FROM harness_updates") != 1 {
			t.Fatal("The errored start held the place or interrupted the owner.")
		}
		f.service.RegisterRequestHooks(RequestHooks{})
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.advanceHarnessRestarts(ctx, tx, f.machine, lead.agent, false)
		})
		f.end(t, lead, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.confirmUpdateStart(t, lead.agent)
		if !read[bool](t, f, "SELECT state=2 AND agents_restarted=2 FROM harness_updates") {
			t.Fatal("The failed resume held the machine open.")
		}
	})
}
