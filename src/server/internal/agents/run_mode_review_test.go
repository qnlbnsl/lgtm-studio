package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The checks of the first review of item X4 of the interactive parity design.

// TestFirstRunModeChangeShowsOnTheWatch checks that the agents watch shows the first change of an
// ACP agent, whose writer fence is still zero, while it runs and when its stop fails.
func TestFirstRunModeChangeShowsOnTheWatch(t *testing.T) {
	f, client, acp := newInteractiveAgent(t)
	watched := func() *webv1.Agent {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", acp.agent))
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	if fence := storetest.Scalar[int64](t, f.observer, "SELECT writer_fence FROM agents WHERE id = $1", acp.agent); fence != 0 {
		t.Fatalf("The fixture's ACP agent has the writer fence %d, want 0.", fence)
	}
	if got := watched().GetRunModeChange(); got != webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_UNSPECIFIED {
		t.Fatalf("An ACP agent that never changed shows the change %v.", got)
	}
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	if got := watched().GetRunModeChange(); got != changeChanging {
		t.Fatalf("The watch shows the first change as %v, want changing.", got)
	}
	stops, ids := f.agentCommandIDs(t, acp, link.CommandStopAgent)
	if len(stops) != 1 {
		t.Fatalf("Got %d stops, want 1.", len(stops))
	}
	stop := stops[0]
	stop.Id, stop.Attempt = ids[0], 1
	settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: acp.machine, Command: stop, Outcome: link.OutcomeExpired})
	record := watched()
	if record.GetRunModeChange() != changeFailed || record.GetRunModeChangeCause() != causeCloseFailed {
		t.Fatalf("The watch shows the failed first change as %v with the cause %q.", record.GetRunModeChange(), record.GetRunModeChangeCause())
	}
	if record.GetRunMode() == modeInteractive {
		t.Fatal("The watch shows the agent in the mode that it failed to reach.")
	}
}

// TestRunModeChangeStartsWhenTheLastUnknownStartIsReleased checks that a change whose writer
// closed while an unknown start kept the machine's start gate shut starts its replacement as soon
// as the cleanup of that start opens the gate, as an ordinary restart does.
func TestRunModeChangeStartsWhenTheLastUnknownStartIsReleased(t *testing.T) {
	f, client, acp := newInteractiveAgent(t)
	f.service.commands = gatedStartCommands{resumeCommandFixture{f.commands}, f.service}
	unknown := reportLead{machine: acp.machine, agent: recordsID(t), start: recordsID(t)}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", acp.machine); err != nil {
			return err
		}
		return f.service.putStopIntent(ctx, tx, acp.machine, unknown.agent, unknown.start, true, nil, time.Now())
	})
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if len(f.resumeStarts(t, acp.machine)) != 0 {
		t.Fatal("The replacement started while an unknown start kept the gate shut.")
	}
	f.requireMode(t, acp, changeChanging, modeACP, "")
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, unknown.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	_, start := interactiveStart(t, f, acp, 1)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.GetResumeSessionId() != "scripted-session" {
		t.Fatalf("The release of the unknown start did not start the change's replacement: %v", start)
	}
}

// gatedStartCommands refuses a StartAgent while the machine's start gate is shut, as the link does.
type gatedStartCommands struct {
	resumeCommandFixture
	service *Service
}

func (g gatedStartCommands) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetStartAgent() != nil {
		open, err := g.service.AllowAgentStart(ctx, tx, machine)
		if err != nil {
			return "", err
		}
		if !open {
			return "", link.ErrAgentStartsNotReady
		}
	}
	return g.resumeCommandFixture.EnqueueCommand(ctx, tx, machine, command, ttl)
}
