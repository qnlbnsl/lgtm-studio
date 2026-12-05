package agents

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestCarriedMessagesMarkPossibleRepeats checks the choice of issue 194: a message that a resume
// after a restart sends again starts with one line that says it may be a repeat, when its Steer
// was queued before the restart. A message that waited without being sent, held for the owner,
// cannot be a repeat and is carried as it was written.
func TestCarriedMessagesMarkPossibleRepeats(t *testing.T) {
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	f.waitingMessage(t, lead)
	const held = "A message that waited for the owner and was never sent."
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := queueHeldMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &lead.start}, ownerMessage, held, false)
		return err
	})
	var carried, resent []carriedMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		carried, resent, err = readCarriedMessages(ctx, tx, lead.agent)
		return err
	})
	if len(carried) != 2 || len(resent) != 0 {
		t.Fatalf("The resume carries %d messages and resends %d, want both carried.", len(carried), len(resent))
	}
	if got, want := carried[0].Text, repeatLine+"\n"+survivalWaitingMessage; got != want {
		t.Errorf("The message whose Steer was queued is carried as %q, want %q.", got, want)
	}
	if got := carried[1].Text; got != held {
		t.Errorf("The message that was never sent is carried as %q, want it unmarked.", got)
	}
}
