package agents

import (
	"context"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestSteerWaitingMessageAfterClientRestart checks that a message still waiting for delivery when
// the client restarts is shown as not delivered, with its note, instead of staying sent.
func TestSteerWaitingMessageAfterClientRestart(t *testing.T) {
	f := newSteerFixture(t)
	lead := f.idleLead(t, f.connected)
	f.send(t, lead, "Start the work.", 2, 2)
	f.send(t, lead, "Follow-up.", 2, 3)

	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{
			MachineID: lead.machine, PreviousRunID: lead.run, RunID: recordsID(t), FirstEventNumber: 1,
		})
	})

	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'failed' AND failure_reason = 'client_restarted' FROM agents WHERE id = $1`, lead.agent) {
		t.Fatal("The run change did not fail the lead with client restarted.")
	}
	f.requireMessage(t, lead, 3, 2, "owner", "not_delivered")
	f.requireWaiting(t, lead)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 1 FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND turn = 2 AND note_kind = $2`,
		lead.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED)) {
		t.Error("The waiting message has no note that it did not reach the agent.")
	}
}
