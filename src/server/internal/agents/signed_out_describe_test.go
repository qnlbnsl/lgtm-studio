package agents

import (
	"context"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentreports"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestSignedOutDescribesAgain checks issue 1724: a description that says signed in is a claim.
// When the harness refuses a goal with its authentication error, the runner ends the start, or a
// later turn, as signed out, and the server asks that machine to describe the harness again, so
// that the next description replaces the stale one.
func TestSignedOutDescribesAgain(t *testing.T) {
	t.Parallel()
	t.Run("StartFailed", func(t *testing.T) {
		t.Parallel()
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
		t.Parallel()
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

func TestIdentityFailureChecksOnlyTheFailedStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		reason          linkv1.AgentReportReason
		message, stored string
		checks          int
	}{
		{linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED, "", "account_changed", 1},
		{linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, agentreports.IdentityUnreadable, "account_unreadable", 1},
		// A harness that died says nothing about the account.
		{linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED, "", "account_check_died", 0},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			f := newSettlementFixture(t)
			machine, selected := f.machine(t), recordsID(t)
			f.saveChoice(t, machine)
			lead := f.lead(t, machine, "starting", true)
			storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$1,sign_in_revision=7 WHERE id=$2", selected, lead.agent)
			var checks int
			f.service.signIns.RecheckRegistry = func(_ context.Context, _ *store.Tx, _ CommandLink, host, id string, revision int64) (bool, error) {
				if host != machine || id != selected || revision != 7 {
					t.Fatal("The identity failure did not target the failed launch's account and revision.")
				}
				checks++
				return true, nil
			}
			for _, start := range []string{recordsID(t), lead.start, lead.start} {
				f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentStartFailed(ctx, tx, machine, &linkv1.AgentStartFailed{
						AgentId: lead.agent, StartId: start, RunId: recordsID(t),
						Reason: tc.reason, ErrorMessage: tc.message,
					})
				})
			}
			if checks != tc.checks {
				t.Fatalf("Expected %d checks for the released start, got %d.", tc.checks, checks)
			}
			f.requireLead(t, lead, "failed", "", 0, tc.stored, true, false, 2)
			requireDescribeCommands(t, f.leadRecordsFixture, machine, 0)
			f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
				a, err := scanAgentCollectionRecord(tx.QueryRow(ctx, agentCollectionSelect+" WHERE a.id=$1", lead.agent))
				if err != nil {
					return err
				}
				if a.GetFailure().GetReason().String() != "AGENT_FAILURE_REASON_"+strings.ToUpper(tc.stored) {
					t.Fatal(a.GetFailure())
				}
				return nil
			})
		})
	}
}

func TestRegistryChatAuthentication(t *testing.T) {
	t.Parallel()
	f := newSettlementFixture(t)
	machine, peer, id := f.machine(t), f.machine(t), recordsID(t)
	lead := f.lead(t, machine, "working", true)
	f.fixtureStudioSignIn(id)
	f.service.signIns.Outcome = func(context.Context, *store.Tx, string, string, bool, *string) error {
		t.Error("A registry launch overwrote the account verification")
		return nil
	}
	storetest.Exec(t, f.observer, `CREATE TABLE sign_ins(id text PRIMARY KEY, registry_id text, harness text, enabled boolean, revision bigint, document_revision bigint);
CREATE TABLE sign_in_machines(sign_in_id text, machine_id text, session_revision bigint, description_revision bigint, state text, check_failure integer, checked_at timestamptz, harness_description bytea, registry_check_id text)`)
	storetest.Exec(t, f.observer, "INSERT INTO sign_ins VALUES ($1,'claude-acp','claude',true,1,2)", id)
	for _, m := range []string{machine, peer} {
		storetest.Exec(t, f.observer, "INSERT INTO sign_in_machines VALUES ($1,$2,2,2,'works',0,now(),'profile','pending')", id, m)
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET sign_in_id=$1,sign_in_revision=2 WHERE id=$2", id, lead.agent)
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT)
	if !storetest.Scalar[bool](t, f.observer, `SELECT state='refused' AND check_failure=$2 AND registry_check_id IS NULL AND harness_description IS NULL FROM sign_in_machines WHERE machine_id=$1`, machine, int32(webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED)) {
		t.Fatal("Chat rejected the sign-in but the machine still offered it")
	}
	if !storetest.Scalar[bool](t, f.observer, "SELECT state='works' FROM sign_in_machines WHERE machine_id=$1", peer) {
		t.Fatal("A refusal invalidated the other machine")
	}
	storetest.Exec(t, f.observer, "UPDATE sign_ins SET document_revision=3")
	storetest.Exec(t, f.observer, "UPDATE sign_in_machines SET session_revision=3,description_revision=3,harness_description='profile',state='works',check_failure=0 WHERE machine_id=$1", machine)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.recordAgentOutcome(ctx, tx, machine, lead.agent, signInTurnRefused)
	})
	if !storetest.Scalar[bool](t, f.observer, "SELECT state='works' FROM sign_in_machines WHERE machine_id=$1", machine) {
		t.Fatal("An old turn invalidated the new sign-in")
	}
	if !storetest.Scalar[bool](t, f.observer, "SELECT sign_in_renewal='stopping' FROM agents WHERE id=$1", lead.agent) {
		t.Fatal("The idle chat did not request renewal on the new revision")
	}
}
