package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// follow records the start at which the waiting work of each agent waits.
func (f *stoppedStartFixture) follow(t *testing.T, agents ...reportLead) map[string]string {
	t.Helper()
	at := map[string]string{}
	for _, agent := range agents {
		at[agent.agent] = agent.start
	}
	f.service.Continued = func(_ context.Context, _ *store.Tx, agentID, from, to string) error {
		if at[agentID] != from || to == from {
			t.Errorf("The start %q continues %q of the agent %s, whose work waits at %q.", to, from, agentID, at[agentID])
		}
		at[agentID] = to
		return nil
	}
	return at
}

func (f *stoppedStartFixture) currentStart(t *testing.T, agent string) string {
	t.Helper()
	return read[string](t, f, "SELECT start_id FROM agents WHERE id=$1", agent)
}

// The resume after a restart hands the waiting work of an agent to the new start. An agent that crashed or that
// a person stopped hands nothing over, also when a person starts it again.
func TestWaitingWorkFollowsARestart(t *testing.T) {
	t.Parallel()
	for reason, follows := range map[linkv1.AgentReportReason]bool{
		linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_UPDATED:    true,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED: true,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED:     false,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED:           false,
	} {
		t.Run(reason.String(), func(t *testing.T) {
			t.Parallel()
			eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
				lead, _, _ := f.team(t)
				at := f.follow(t, lead)
				if reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
					f.write(t, func(ctx context.Context, tx *store.Tx) error {
						machine, err := f.service.registry.Lock(ctx, tx, f.machine)
						if err != nil {
							return err
						}
						return f.service.stopByOwner(ctx, tx, machine, actionLead{agentID: lead.agent, startID: &lead.start, state: "working"})
					})
				}
				f.end(t, lead, reason)
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					if follows {
						return f.service.resumeMarkedAgentsWhenReady(ctx, tx, f.machine)
					}
					_, err := f.service.resumeLocked(ctx, tx, f.machine, lead.agent, resumeRequest{})
					return err
				})
				next := f.currentStart(t, lead.agent)
				if next == lead.start || (at[lead.agent] == next) != follows {
					t.Fatalf("The start %q continues %q, and the work waits at %q.", next, lead.start, at[lead.agent])
				}
			})
		})
	}
}

// An agent that gave its process back before a pause keeps its start through the pause and a restart of its
// runner. Its next wake takes the waiting work, and a wake that the server takes back returns it.
func TestWaitingWorkFollowsAWake(t *testing.T) {
	t.Parallel()
	eachStoppedStart(t, func(t *testing.T, f *stoppedStartFixture) {
		_, builder := f.releaseBuilder(t)
		at := f.follow(t, builder)
		f.pause(t, "")
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			if err := f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.machine, PreviousRunID: builder.run, RunID: recordsID(t), FirstEventNumber: 1}); err != nil {
				return err
			}
			return f.service.AgentStartsApplied(ctx, tx, f.machine, &linkv1.AgentStarts{})
		})
		f.resume(t, "")
		if !read[bool](t, f, "SELECT state='idle' AND idle_release='released' AND start_id=$2 FROM agents WHERE id=$1", builder.agent, builder.start) {
			t.Fatal("The pause and the restart changed the released agent.")
		}
		wake := f.wakeBuilder(t, builder)
		if at[builder.agent] != wake.Id || f.currentStart(t, builder.agent) != wake.Id {
			t.Fatal("The wake did not take the work.")
		}
		f.exec(t, "UPDATE link_commands SET policy_refused=true WHERE id=$1", wake.Id)
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.service.SettleCommand(ctx, tx, link.Settlement{MachineID: f.machine, Command: wake, Outcome: link.OutcomeFailed})
		})
		if at[builder.agent] != builder.start || f.currentStart(t, builder.agent) != builder.start {
			t.Fatal("The work did not return with the wake.")
		}
	})
}
