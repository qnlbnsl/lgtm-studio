package agents

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// LB3's message half: the owner's message to the lead names statements of the project's end
// result, and the lead receives each statement's number and text after the message. A number that
// is no statement of the project is refused before anything is written.
func TestSendMessageStatementReferences(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations()), "The Board schema could not migrate.")
	lead := f.idleLead(t, f.connected)
	work := board.New(f.db, nil, workflow.NewService(f.db))
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := work.WriteEndResult(ctx, tx, lead.agent, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
			{Text: "The owner plans a sprint on the Board."},
			{Text: "No mobile application.", Exclusion: true},
			{Text: "Approve each task.", Proposed: true, FailurePrevented: "Unreviewed changes.", OwnerWork: "Approve each task.", CanDefer: new(true)},
		}})
		return err
	})
	statement := func(number uint32) *webv1.MessageReference {
		return &webv1.MessageReference{Target: &webv1.MessageReference_StatementNumber{StatementNumber: number}}
	}

	before := f.observe(t, lead)
	_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: actionMessage, References: []*webv1.MessageReference{statement(9)},
	}, actionKey(t))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A reference to statement 9 returned %v, want invalid_argument.", err)
	}
	f.requireNoAction(t, lead, before)

	reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: actionMessage, References: []*webv1.MessageReference{statement(2), statement(3)},
	}, actionKey(t))
	requireActionReply(t, err)
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if reply.GetTurn() != 2 || len(prompts) != 1 {
		t.Fatalf("SendMessage replied with turn %d and queued %d prompts, want turn 2 and one prompt.", reply.GetTurn(), len(prompts))
	}
	text := prompts[0].GetPrompt().GetText()
	if !strings.HasPrefix(text, actionMessage+"\n\n") {
		t.Errorf("The delivered text does not begin with the owner's message:\n%s", text)
	}
	if want := "- Statement 2, an exclusion: No mobile application."; !strings.Contains(text, want) {
		t.Errorf("The delivered text lacks the statement's line %q:\n%s", want, text)
	}
	if !strings.Contains(text, "Statement 3, a proposal awaiting owner approval: Approve each task.") {
		t.Fatal("The reference lost the proposal's pending status.")
	}
	if strings.Contains(text, "Statement 1") {
		t.Errorf("The delivered text names a statement that the message does not name:\n%s", text)
	}
}

func TestImportChatReference(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations()), "The Board schema could not migrate.")
	lead := f.idleLead(t, f.connected)
	work := board.New(f.db, nil, workflow.NewService(f.db))
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := work.WriteEndResult(ctx, tx, lead.agent, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "First"}, {Text: "Check every page."}}})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_request_id='import',import_deliverables='["First","Capture pages: both themes"]' WHERE id=$1`, lead.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE end_result_statements SET removed=true WHERE project_id=$1 AND number=1", lead.project); err != nil {
			return err
		}
		line, err := statementReferenceLine(ctx, tx, lead.agent, 2)
		if err == nil && !strings.Contains(line, "deliverable 2. Capture pages: Check every page.") {
			t.Fatal(line)
		}
		return err
	})
}
