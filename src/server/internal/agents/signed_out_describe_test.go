package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestSignedOutDescribesAgain checks issue 1724: a description that says signed in is a claim.
// When the harness refuses a goal with its authentication error, the client ends the start, or a
// later turn, as signed out, and the server asks that machine to describe the harness again, so
// that the next description replaces the stale one.
func TestSignedOutDescribesAgain(t *testing.T) {
	t.Run("StartFailed", func(t *testing.T) {
		f := newSettlementFixture(t)
		machine := f.machine(t)
		choice := f.saveChoice(t, machine)
		other := f.lead(t, machine, "starting", true)
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, machine, &linkv1.AgentStartFailed{
				AgentId: other.agent, StartId: other.start, RunId: recordsID(t),
				Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER,
			})
		})
		requireDescribeCommands(t, f.leadRecordsFixture, machine, 0)

		lead := f.lead(t, machine, "starting", true)
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, machine, &linkv1.AgentStartFailed{
				AgentId: lead.agent, StartId: lead.start, RunId: recordsID(t),
				Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
			})
		})
		f.requireLead(t, lead, "failed", "", 0, "signed_out", true, false, 2)
		ids := requireDescribeCommands(t, f.leadRecordsFixture, machine, 1)
		requirePendingDescription(t, f, choice.GetId(), ids[0])
	})

	t.Run("TurnEnded", func(t *testing.T) {
		f := newSettlementFixture(t)
		machine := f.machine(t)
		choice := f.saveChoice(t, machine)
		lead := f.lead(t, machine, "working", true)
		f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FAILED)
		requireDescribeCommands(t, f.leadRecordsFixture, machine, 0)

		next := f.lead(t, machine, "working", true)
		f.turnEnd(t, next, next.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT)
		ids := requireDescribeCommands(t, f.leadRecordsFixture, machine, 1)
		requirePendingDescription(t, f, choice.GetId(), ids[0])
	})
}

func requirePendingDescription(t *testing.T, f *leadReportsFixture, choiceID, commandID string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer,
		"SELECT present AND describe_command_id = $2 FROM harness_choices WHERE id = $1", choiceID, commandID) {
		t.Error("The machine's harness choice does not wait for the new description.")
	}
}
