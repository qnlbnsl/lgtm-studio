package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestSignInInAgentWatch(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	lead := f.lead(t, f.machine(t), "idle", true)
	id := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET sign_in_id = $2, sign_in_revision = 1 WHERE id = $1", lead.agent, id)
		return err
	})
	record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", lead.agent))
	if err != nil {
		t.Fatal(err)
	}
	if record.GetSignInId() != id {
		t.Errorf("The agent watch shows sign-in %q, want %q.", record.GetSignInId(), id)
	}
}

// An agent that waits for the check of its new secret is stopped, but it starts again by itself. A
// stop asked for meanwhile ends that, and the watch then sends the agent again.
func TestAgentWatchTellsARenewalFromAStop(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	lead := f.lead(t, f.machine(t), "stopped", false)
	renewing := func() bool {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", lead.agent))
		if err != nil {
			t.Fatal(err)
		}
		if record.GetState() != webv1.AgentState_AGENT_STATE_STOPPED {
			t.Fatalf("The agent is %v, want stopped.", record.GetState())
		}
		return record.GetRenewingSignIn()
	}
	if renewing() {
		t.Error("A stopped agent without a renewal reads as renewing.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET sign_in_id = $2, sign_in_revision = 1, sign_in_renewal = 'stopping' WHERE id = $1", lead.agent, recordsID(t))
		return err
	})
	if !renewing() {
		t.Error("An agent that waits for its new secret reads as stopped for good.")
	}
	before := storetest.Scalar[int64](t, f.observer, "SELECT coalesce(max(position), 0) FROM feed")
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		waited, err := f.service.cancelWaitingRenewal(ctx, tx, lead.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED)
		if err == nil && !waited {
			t.Error("The agent did not wait for a renewal.")
		}
		return err
	})
	if renewing() {
		t.Error("The agent still reads as renewing after the owner's stop.")
	}
	if !storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM feed WHERE topic = 'agents' AND key = $1 AND position > $2)", lead.agent, before) {
		t.Error("The watch does not learn that the renewal ended.")
	}
}

func TestSignInRemovalExplainsStop(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	lead := f.lead(t, f.machine(t), "idle", true)
	owner := stopOwnerSignInRemoved
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		at, err := stopRequestTime(ctx, tx)
		if err != nil {
			return err
		}
		if err := f.service.putStopIntent(ctx, tx, lead.machine, lead.agent, lead.start, false, &owner, at); err != nil {
			return err
		}
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	f.requireLead(t, lead, "stopped", lead.run, 0, "", false, false, 2)
	f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGN_IN_REMOVED)
}
