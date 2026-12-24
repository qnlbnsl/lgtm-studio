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
	var carried []openingMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		carried, err = releaseWaitingRows(ctx, tx, lead.agent, false)
		return err
	})
	if len(carried) != 2 || carried[0].Alone || carried[1].Alone {
		t.Fatalf("The resume carries %+v, want two messages that can share the opening.", carried)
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
		plan, err := readOpeningPlan(ctx, tx, lead.agent, lead.start, "", false, resumeRequest{automatic: true})
		if err != nil {
			return err
		}
		goal, err := plan.compose(restartMessage, func(goal string) (string, error) { return goal, nil })
		if err != nil {
			return err
		}
		if plan.carried != 1 || plan.messages[0].Item != first || goal != restartMessage+"\n\n"+repeatLine+"\n"+survivalWaitingMessage {
			t.Error("Only the text before the attachment belongs in the restart goal.")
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
