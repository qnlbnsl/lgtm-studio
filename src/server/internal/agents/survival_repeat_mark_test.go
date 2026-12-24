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
	t.Parallel()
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
		carried, resent, err = readCarriedMessages(ctx, tx, lead.agent, len(restartMessage))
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

func TestCarriedMessagesKeepAttachmentsForPrompt(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	first := f.waitingMessage(t, lead)
	file := f.waitingMessage(t, lead)
	last := f.waitingMessage(t, lead)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE thread_items SET message_references = ARRAY[$3] WHERE agent_id = $1 AND number = $2",
			lead.agent, file, attachmentReferencePrefix+"image")
		if err != nil {
			return err
		}
		carried, resent, err := readCarriedMessages(ctx, tx, lead.agent, len(restartMessage))
		if err != nil {
			return err
		}
		if len(carried) != 1 || carried[0].Item != first || len(resent) != 0 {
			t.Error("Only the text before the attachment belongs in the restart goal.")
		}
		if err = settleCarriedMessages(ctx, tx, lead.machine, lead.agent, carried, resent); err != nil {
			return err
		}
		var queued int
		if err = tx.QueryRow(ctx, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1 AND item IN ($2,$3) AND NOT dispatched", lead.agent, file, last).Scan(&queued); err != nil {
			return err
		}
		if queued != 2 {
			t.Error("The attachment and following message must remain queued in order.")
		}
		return nil
	})
}
