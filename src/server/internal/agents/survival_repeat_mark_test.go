package agents

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestCarriedMessagesMarkPossibleRepeats checks the choice of issue 194: a message that a resume
// after a restart sends again starts with one line that says it may be a repeat, when its Steer
// was queued before the restart. A message that waited for Send now without being sent cannot be
// a repeat and is carried as it was written. A message held for its account's reset is not
// carried at all: it stays held (issue 134).
func TestCarriedMessagesMarkPossibleRepeats(t *testing.T) {
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	f.waitingMessage(t, lead)
	waited := f.waitingMessage(t, lead)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE thread_items SET message_references = ARRAY[$3] WHERE agent_id = $1 AND number = $2",
			lead.agent, waited, sendNowReference)
		return err
	})
	const held = "A message that waited for usage and was never sent."
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := queueUsageMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &lead.start}, ownerMessage, held)
		return err
	})
	var carried, resent []carriedMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		carried, resent, err = readCarriedMessages(ctx, tx, lead.agent)
		return err
	})
	if len(carried) != 2 || len(resent) != 0 {
		t.Fatalf("The resume carries %d messages and resends %d, want two carried.", len(carried), len(resent))
	}
	if got, want := carried[0].Text, repeatLine+"\n"+survivalWaitingMessage; got != want {
		t.Errorf("The message whose Steer was queued is carried as %q, want %q.", got, want)
	}
	if got := carried[1].Text; got != survivalWaitingMessage {
		t.Errorf("The message that waited for Send now is carried as %q, want it unmarked.", got)
	}
}
