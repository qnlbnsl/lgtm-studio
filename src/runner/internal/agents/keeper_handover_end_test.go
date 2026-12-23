package agents

import (
	"testing"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
)

// TestKeeperReportsOneEndAfterHandover covers issue 1882. A keeper of an older build closed its
// agent's input for a handover, and the adapter exited with its session saved, so the keeper named
// the session in HandedOver. The runner took the session and sent EndNow as its word that it took
// the end. The keeper treated that EndNow as a stop: its agent supervisor released the start a second time,
// and the keeper sent GroupGone with the reason stopped. A runner that read it before the keeper's
// end gave up the handover, and the lead failed instead of moving to a keeper of the current build.
func TestKeeperReportsOneEndAfterHandover(t *testing.T) {
	t.Parallel()
	session := "handed-session"
	k := &keeper{changed: make(chan struct{}, 1), inputClosed: true, handSession: session,
		handed: &keeperv1.HandedOver{SessionId: session}}

	func() {
		defer func() {
			if recover() != nil {
				t.Error("EndNow after the handover stopped the agent again")
			}
		}()
		k.endNow()
	}()
	if k.ending || !k.acknowledged {
		t.Errorf("EndNow after the handover set ending %v and acknowledged %v, want only the acknowledgement", k.ending, k.acknowledged)
	}

	// A second end of the same agent, as a stop or a signal after the handover produces, is not
	// reported.
	k.ending = true
	k.ended(reasonStopped, false, "")
	if k.gone != nil {
		t.Fatalf("the keeper reported a second end with the reason %s after it handed the session over", k.gone.GetReason())
	}
}
