package agents

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (h actionRoutesDouble) RequestHandoff(ctx context.Context, req *connect.Request[webv1.RequestHandoffRequest]) (*connect.Response[webv1.RequestHandoffResponse], error) {
	return h.service.RequestHandoff(ctx, req)
}

// Only a call of save_handoff during the agent's last turn makes a saved handoff.
func TestHandoffReceipt(t *testing.T) {
	t.Parallel()
	const (
		requested = webv1.HandoffState_HANDOFF_STATE_REQUESTED
		saved     = webv1.HandoffState_HANDOFF_STATE_SAVED
		outdated  = webv1.HandoffState_HANDOFF_STATE_OUTDATED
	)
	f := newSteerFixture(t)
	ask := func(t *testing.T, lead reportLead) string {
		t.Helper()
		reply, err := callAction(t, f.actionsFixture, f.client.RequestHandoff, &webv1.RequestHandoffRequest{AgentId: lead.agent}, actionKey(t))
		requireActionReply(t, err)
		return reply.GetRequestId()
	}
	require := func(t *testing.T, lead reportLead, id string, want webv1.HandoffState) {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", lead.agent))
		if err != nil {
			t.Fatal(err)
		}
		if got := record.GetHandoff(); got.GetRequestId() != id || got.GetState() != want {
			t.Fatalf("The handoff is %v, want %s of the request %s.", got, want, id)
		}
	}
	save := func(t *testing.T, lead reportLead, start, text string) (err error) {
		t.Helper()
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			err = SaveHandoff(ctx, tx, lead.machine, &linkv1.CallToolRequest{AgentId: lead.agent, StartId: start,
				Tool: &linkv1.CallToolRequest_SaveHandoff{SaveHandoff: &linkv1.SaveHandoffRequest{Text: text}}})
			return nil
		})
		return err
	}

	for _, outcome := range []linkv1.TurnOutcome{
		linkv1.TurnOutcome_TURN_OUTCOME_FINISHED, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED,
		linkv1.TurnOutcome_TURN_OUTCOME_REFUSED, linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT,
	} {
		t.Run("not saved, "+outcome.String(), func(t *testing.T) {
			lead := f.lead(t, f.connected, "working", true)
			id := ask(t, lead)
			require(t, lead, id, requested)
			f.delivered(t, lead, 2, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
			f.turnEnd(t, lead, lead.run, 1, outcome)
			require(t, lead, id, requested)
		})
	}

	t.Run("saved, then woken", func(t *testing.T) {
		lead := f.lead(t, f.connected, "working", true)
		var refusal *WorkerRefusal
		if err := save(t, lead, lead.start, "Done."); !errors.As(err, &refusal) || !strings.HasPrefix(refusal.Sentence, "Nobody requested") {
			t.Fatalf("A handoff that nobody requested returned %v.", err)
		}
		id := ask(t, lead)
		f.delivered(t, lead, 2, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED)
		for _, bad := range []struct{ start, text string }{{recordsID(t), "Done."}, {lead.start, " "}, {lead.start, strings.Repeat("x", 4097)}} {
			if err := save(t, lead, bad.start, bad.text); !errors.As(err, &refusal) {
				t.Fatalf("The start %s saved %d bytes: %v", bad.start, len(bad.text), err)
			}
		}
		require(t, lead, id, requested)
		// The same handoff twice stands for a lost reply.
		for range 2 {
			if err := save(t, lead, lead.start, " The parser works. Tests remain. "); err != nil {
				t.Fatal(err)
			}
			require(t, lead, id, saved)
		}
		f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		require(t, lead, id, saved)
		if err := save(t, lead, lead.start, "Later."); !errors.Is(err, errToolAgentNotWorking) {
			t.Fatalf("An idle agent saved a handoff: %v", err)
		}
		opening := func() (goal string) {
			t.Helper()
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) (err error) {
				goal, err = withSavedHandoff(ctx, tx, lead.agent, "Build the parser.")
				return err
			})
			return goal
		}
		if got := opening(); got != "Build the parser.\n\n"+savedHandoffNote+"The parser works. Tests remain." {
			t.Fatalf("The opening of a new session is %q.", got)
		}

		if _, err := callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: "A worker finished."}, actionKey(t)); err != nil {
			t.Fatal(err)
		}
		require(t, lead, id, outdated)
		if got := opening(); got != "Build the parser." {
			t.Fatalf("An outdated handoff joined the opening %q.", got)
		}
		next := ask(t, lead)
		require(t, lead, next, requested)
	})

	t.Run("an idle agent begins a turn for it", func(t *testing.T) {
		lead := f.idleLead(t, f.connected)
		id := ask(t, lead)
		require(t, lead, id, requested)
		f.requireLastTurn(t, lead, 2)
		if prompts := f.agentCommands(t, lead, link.CommandPrompt); len(prompts) != 1 || prompts[0].GetPrompt().GetText() != handoffRequest {
			t.Fatalf("The agent received %v.", prompts)
		}
	})

	t.Run("a chat without tools", func(t *testing.T) {
		lead := f.idleLead(t, f.connected)
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET role = 'explorer', started_by_agent_id = id, task = 'Look.', permission_level = 1 WHERE id = $1", lead.agent)
			return err
		})
		_, err := callAction(t, f.actionsFixture, f.client.RequestHandoff, &webv1.RequestHandoffRequest{AgentId: lead.agent}, actionKey(t))
		if connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("An explorer accepted the request: %v", err)
		}
		require(t, lead, "", webv1.HandoffState_HANDOFF_STATE_UNSPECIFIED)
	})
}
