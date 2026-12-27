package agents

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func (f *leadRecordsFixture) promotionChat(t *testing.T, machine, state string) string {
	t.Helper()
	parent := f.seedCountLead(t, machine, "stopped", false)
	source := f.seedCountLead(t, machine, state, state == "idle")
	storetest.Exec(t, f.observer, `
UPDATE agents SET chat_id = $2, role = 'repository_chat', started_by_agent_id = $3,
    project_id = (SELECT project_id FROM agents WHERE id = $3), name = 'Repository chat',
    chat_retired = true WHERE id = $1`, source, recordsID(t), parent)
	return source
}

func TestPromotionHistoryAndOpeningTurn(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	machine := f.machine(t)
	f.saveChoice(t, machine)
	source := f.promotionChat(t, machine, "stopped")
	lead := recordsLead(t, machine)
	start, run := recordsID(t), recordsID(t)
	const goal = "Keep the complete goal.\nInclude the follow-up."
	steps := &webv1.PhaseSteps{PhaseName: "Define", Text: "Ask about the goal."}

	// The source has a gap, a turn with a receipt, a request, and a revision
	// higher than its last reserved number. Neither counter follows the row count.
	storetest.Exec(t, f.observer, `
UPDATE agents SET last_turn = 6, last_item_number = 9,
    thread_revision = 20, state_thread_revision = 20 WHERE id = $1`, source)
	storetest.Exec(t, f.observer, `
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, text, tool_title,
    tool_status, tool_revision, tool_preview, tool_output_bytes, note_kind, note_subject, request_id)
VALUES
    ($1, 3, 1, now(), 9, 'tools', NULL, 'tool', 1, 2, 'preview', 6, NULL, NULL, NULL),
    ($1, 4, 1, now(), 10, 'agent', 'First reply.', NULL, NULL, NULL, '', 0, NULL, NULL, NULL),
    ($1, 5, 1, now(), 11, 'request', NULL, NULL, NULL, NULL, '', 0, NULL, NULL, $2),
    ($1, 7, 6, now(), 15, 'note', NULL, NULL, NULL, NULL, '', 0, 1, 'internal', NULL),
    ($1, 8, 6, now(), 20, 'agent', 'Last reply.', NULL, NULL, NULL, '', 0, NULL, NULL, NULL)`,
		source, "question")
	storetest.Exec(t, f.observer, `
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, text, origin,
    delivery, start_id, answered_request_id, message_references, terminal_turn_id)
SELECT id, 6, 6, now(), 14, 'user', 'Owner reply.', 'owner', 'began_turn', start_id,
    'question', ARRAY['task:example'], $2 FROM agents WHERE id = $1`, source, recordsID(t))
	storetest.Exec(t, f.observer, "INSERT INTO thread_tool_outputs VALUES ($1, 3, 'output')", source)

	copyLead := func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		if err := f.service.CreateLead(ctx, tx, lead, goal, steps); err != nil {
			return err
		}
		opening, handover, err := f.service.CopyChatHistory(ctx, tx, source, lead.Id)
		if err != nil {
			return err
		}
		if opening != 10 || handover != "First reply.\n\nLast reply." {
			t.Fatalf("The lead opens on %d with handover %q.", opening, handover)
		}
		return f.service.BindLeadStart(ctx, tx, lead.Id, start)
	}

	before := recordsFeedHead(t, f.observer)
	abort := store.NewDomainError("The project could not start.")
	err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		if err := copyLead(ctx, tx, service); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatalf("The fixture could not interrupt the promotion: %v", err)
	}
	requireNoRecordsWrite(t, f.leadRecordsFixture, lead, before)
	requireRecordsWrite(t, f.write(t, machine, copyLead), "The promotion failed.")
	if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 7 AND bool_and((to_jsonb(i) - 'agent_id') = (to_jsonb(j) - 'agent_id'))
FROM thread_items i JOIN thread_items j ON j.agent_id = $2 AND j.number = i.number
WHERE i.agent_id = $1`, source, lead.Id) {
		t.Fatal("The copied items lost their content, timestamps, turn identities or delivery records.")
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT start_turn = 10 AND last_turn = 10 AND last_item_number = 10 AND thread_revision = 21
    AND state_thread_revision = 21 AND NOT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1)
FROM agents WHERE id = $1`, lead.Id) {
		t.Fatal("The new lead did not start with the right counters and an empty delivery queue.")
	}

	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, machine, &linkv1.AgentStarted{
			AgentId: lead.Id, StartId: start, RunId: run, SessionId: "lead-session",
		})
	})
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		for _, item := range []uint64{1, 10} {
			if err := f.service.ApplyMessageDelivered(ctx, tx, machine, &linkv1.MessageDelivered{
				AgentId: lead.Id, StartId: start, RunId: run, Item: item,
				Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN,
			}); err != nil {
				return err
			}
			report := textOutput(recordsID(t), 0, "Lead reply.")
			report.AgentId, report.StartId, report.RunId, report.Turn = lead.Id, start, run, item
			if err := f.service.ApplyThreadOutput(ctx, tx, machine, report); err != nil {
				return err
			}
		}
		return nil
	})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT active_turn = 10 AND last_item_number = 11
    AND (SELECT start_id IS NULL AND delivery IS NULL FROM thread_items WHERE agent_id = $1 AND number = 1)
    AND (SELECT turn = 10 AND kind = 'agent' FROM thread_items WHERE agent_id = $1 AND number = 11)
FROM agents WHERE id = $1`, lead.Id) {
		t.Fatal("The new run must only write to its own opening turn.")
	}

	// Presentation resolves model notes against the chat without copying its assignments.
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), settings.Migrations(), modelpolicy.Migrations()), "The fixture needs model notes.")
	policy := modelpolicy.New(modelpolicy.Options{Store: f.db})
	f.service.SetModelPolicy(policy)
	note := &webv1.ThreadNote{Subject: proto.String("Original model."), ModelResolution: &webv1.ModelResolution{Id: "original"}}
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return policy.SaveThreadNote(ctx, tx, source, 7, note)
	})
	err = f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		items, _, err := readThreadItems(ctx, tx, lead.Id, 11, 20, threadWindowBytes)
		if err != nil {
			return err
		}
		if err := f.service.fillModelNotes(ctx, tx, lead.Id, items); err != nil {
			return err
		}
		if len(items) != 9 || !proto.Equal(items[5].GetNote(), note) {
			t.Fatal("The visible history lost its model note.")
		}
		opening := items[7]
		if opening.Number != 10 || opening.GetText() != goal || !proto.Equal(opening.GetPhaseSteps(), steps) ||
			opening.Delivery != webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN {
			t.Fatalf("The opening item lost the goal, steps or delivery: %v", opening)
		}
		output, err := readToolOutput(ctx, tx, lead.Id, 3)
		if err == nil && output.GetText() != "output" {
			t.Fatal("The promoted thread lost the tool output.")
		}
		return err
	})
	requireRecordsWrite(t, err, "The promoted thread could not be read.")
}

func TestPromotionHistoryBoundsOnlyTheHandover(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	machine := f.machine(t)
	f.saveChoice(t, machine)
	source := f.promotionChat(t, machine, "idle")
	lead := recordsLead(t, machine)
	storetest.Exec(t, f.observer, `
INSERT INTO thread_items(agent_id, number, turn, began_at, revision, kind, text)
SELECT $1, n, 1, now(), n, 'agent', CASE WHEN n = 501 THEN repeat('界', 3000) || 'End.' ELSE 'Earlier.' END
FROM generate_series(2, 501) AS n`, source)
	storetest.Exec(t, f.observer, "UPDATE agents SET last_item_number = 501, thread_revision = 501 WHERE id = $1", source)
	err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		if err := service.CreateLead(ctx, tx, lead, initialRecordsGoal, nil); err != nil {
			return err
		}
		opening, handover, err := f.service.CopyChatHistory(ctx, tx, source, lead.Id)
		if err != nil {
			return err
		}
		if opening != 502 || len(handover) > chatHandoverBytes || !utf8.ValidString(handover) || !strings.HasSuffix(handover, "界End.") {
			t.Fatal("The handover did not retain the latest complete characters within its byte limit.")
		}
		return nil
	})
	requireRecordsWrite(t, err, "The long chat could not be promoted.")
	if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 502 AND max(octet_length(text)) = 9004 FROM thread_items WHERE agent_id = $1`, lead.Id) {
		t.Fatal("The handover limit truncated the stored thread.")
	}
}
