package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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
