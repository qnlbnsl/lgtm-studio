package agents

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// TestOutOfUsageAccountHoldsIdleAgents checks issue 134. The account of an idle lead's start is used
// up until a reset that lies ahead. The owner's message to the lead is accepted and waits in its
// queue, a notice joins the same queue behind it, and the sweep sends neither while the account is
// out. A window of another model holds nothing. Once the reset has passed, the next sweep sends
// the owner's message as a turn of its own, and the notice waits for the next turn.
func TestOutOfUsageAccountHoldsIdleAgents(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), usage.Migrations()), "The Usage schema could not be added.")
	f.service.SetUsageHold(usage.StartUsageHold)
	lead := f.idleLead(t, f.connected)
	account := strings.Repeat("b", 64)
	slot := usage.SlotID(lead.machine, "claude")
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in, observed_at) VALUES ($1, $2, 'claude', $3, true, now())`,
			slot, lead.machine, account); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id) VALUES ($1, $2, $3, 'claude', $4)`,
			lead.start, lead.agent, lead.machine, account); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE agents SET model_id = 'opus' WHERE id = $1", lead.agent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_limits (account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal)
VALUES ($1, 'five_hour', '', 300, 10000, now(), now() + interval '2 hours', $2),
       ($1, 'weekly_sonnet', 'sonnet', 10080, 10000, now(), now() + interval '2 days', $2)`,
			slot, int16(linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED))
		return err
	})
	prompts := func() []*linkv1.Command {
		t.Helper()
		return f.agentCommands(t, lead, link.CommandPrompt)
	}
	notices := func() int64 {
		t.Helper()
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", lead.agent)
	}
	sweep := func() {
		t.Helper()
		now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
		if err := f.service.Sweep(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	const message, notice = "The owner's message while the account is out.", "A notice while the account is out."

	sent, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: message}, actionKey(t))
	requireActionReply(t, err)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SendNotice(ctx, tx, lead.machine, lead.agent, lead.agent, notice)
	})
	sweep()
	if got := prompts(); len(got) != 0 {
		t.Fatalf("The idle lead of an out-of-usage account received %d prompts, want none.", len(got))
	}
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", lead.agent); state != "idle" {
		t.Fatalf("The lead is %s while its account is out, want idle.", state)
	}
	if storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1 AND item >= $2 AND usage_held AND NOT dispatched`,
		lead.agent, int64(sent.GetItem())) != 2 || notices() != 0 {
		t.Fatal("The owner's message and the notice do not wait in the queue of the reset while the account is out.")
	}
	// Compact names the cause of its refusal.
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal("The route fixture could not create its origin policy.")
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	routes := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	_, err = callAction(t, f, routes.CompactAgent, &webv1.CompactAgentRequest{AgentId: lead.agent}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The agent's account is out of usage until its reset.")

	// The reset of the account's window passes. The used-up window of another model does not hold
	// the lead's model.
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE usage_limits SET resets_at = now() - interval '1 second' WHERE account_row = $1 AND key = 'five_hour'", slot)
		return err
	})
	sweep()
	got := prompts()
	if len(got) != 1 || got[0].GetPrompt().GetText() != message || got[0].GetPrompt().GetTurn() != sent.GetItem() {
		t.Fatalf("The sweep after the reset sent %d prompts, want the owner's waiting message as its own turn.", len(got))
	}
	if turn := storetest.Scalar[int64](t, f.observer, "SELECT coalesce(active_turn, 0) FROM agents WHERE id = $1", lead.agent); turn != int64(sent.GetItem()) {
		t.Fatalf("The lead's active turn is %d after the reset, want the owner's message %d.", turn, sent.GetItem())
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_waiting_messages w JOIN thread_items i ON i.agent_id = w.agent_id AND i.number = w.item
WHERE w.agent_id = $1 AND i.text = $2 AND NOT w.dispatched)`, lead.agent, notice) {
		t.Fatal("The waiting notice did not keep its place in the queue behind the owner's message.")
	}
}
