package agents

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/changes"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The checks of the first review round of issue 134. Each binds an agent's start to the machine's
// account of Claude Code, which is used up until a reset two hours ahead.

// holdAccount adds the Usage schema, installs the hold, and binds the agent's start to an account
// whose whole-account window is used up until two hours from now. It returns the account's row.
func holdAccount(t *testing.T, f *actionsFixture, agent reportLead) string {
	t.Helper()
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), board.Migrations(), usage.Migrations(), attachments.Migrations()), "The Usage schema could not be added.")
	f.service.SetUsageHold(usage.StartUsageHold)
	account := strings.Repeat("b", 64)
	slot := usage.SlotID(agent.machine, "claude")
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in, observed_at) VALUES ($1, $2, 'claude', $3, true, now())
ON CONFLICT (id) DO UPDATE SET account_id = EXCLUDED.account_id, signed_in = true`, slot, agent.machine, account); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id) VALUES ($1, $2, $3, 'claude', $4)`,
			agent.start, agent.agent, agent.machine, account); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_limits (account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal)
VALUES ($1, 'five_hour', '', 300, 10000, now(), now() + interval '2 hours', $2)`,
			slot, int16(linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED))
		return err
	})
	return slot
}

// resetHold moves the reset of the account's window into the past.
func resetHold(t *testing.T, f *actionsFixture, agent reportLead, slot string) {
	t.Helper()
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE usage_limits SET resets_at = now() - interval '1 second' WHERE account_row = $1", slot)
		return err
	})
}

func sendOwnerMessage(t *testing.T, f *actionsFixture, agent reportLead, text string) *webv1.SendMessageResponse {
	t.Helper()
	sent, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: agent.agent, Text: text}, actionKey(t))
	requireActionReply(t, err)
	return sent
}

// promptsOf decodes the agent's unsettled Prompts in their order, whatever their lifetime.
func promptsOf(t *testing.T, f *actionsFixture, agent reportLead) []*linkv1.Prompt {
	t.Helper()
	var prompts []*linkv1.Prompt
	for _, payload := range storetest.Rows[[]byte](t, f.observer,
		"SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'prompt' AND outcome IS NULL ORDER BY seq", agent.machine) {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored Prompt could not be decoded.")
		}
		if command.GetPrompt().GetAgentId() == agent.agent {
			prompts = append(prompts, command.GetPrompt())
		}
	}
	return prompts
}

func sweepNow(t *testing.T, f *actionsFixture) {
	t.Helper()
	if err := f.service.Sweep(t.Context(), storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")); err != nil {
		t.Fatal(err)
	}
}

// TestUsageHoldSurvivesRestart checks finding 1 of both review rounds. An idle worker's two
// messages wait for the reset, the first with a file. The machine's account row is then replaced by
// another account, and the machine restarts before the reset. The worker resumes its saved session
// on the recorded account without a turn, nothing of the held work reaches the opening message or
// the notices, and both messages and the file move to the new start. After the start report, the
// queue still waits for the recorded deadline. Once it has passed, the sweep sends the first
// message with its file, once.
func TestUsageHoldSurvivesRestart(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	worker := f.idleSurvivalWorker(t)
	slot := holdAccount(t, f.actionsFixture, worker)
	texts := []string{"The first held message, with a file.", "The second held message."}
	items := make([]int64, 0, len(texts))
	for _, text := range texts {
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			out, err := f.service.idleOutOfUsage(ctx, tx, worker.agent)
			if err != nil || !out {
				t.Fatal("The worker's account is not out of usage in the fixture.")
			}
			delivered, err := queueUsageMessage(ctx, tx, actionLead{agentID: worker.agent, startID: &worker.start}, ownerMessage, text)
			items = append(items, int64(delivered.Item))
			return err
		})
	}
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO attachments (id, agent_id, name, declared_media_type, size, received, digest_state, sha256, media_type, kind,
    sent_start_id, sent_item, sent_position)
VALUES ('01950000-0000-7000-8000-000000000001', $1, 'plan.txt', 'text/plain', 4, 4, '\x00', decode(repeat('ab', 32), 'hex'),
    'text/plain', 'file', $2, $3, 1)`, worker.agent, worker.start, items[0])
		if err != nil {
			return err
		}
		// The thread item names its file, as SendMessage stores it.
		return markMessageItem(ctx, tx, worker.agent, uint64(items[0]), attachmentReferences([]*webv1.Attachment{{
			Id: "01950000-0000-7000-8000-000000000001", Name: "plan.txt", Size: 4}}), "")
	})
	// A scan binds the machine's row of Claude Code to another account, without windows.
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE usage_accounts SET account_id = $2 WHERE id = $1", slot, strings.Repeat("c", 64)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM usage_limits WHERE account_row = $1", slot)
		return err
	})

	oldRun, newRun := f.restartRunner(t)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: f.connected, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	startsBefore := len(f.resumeStarts(t, f.connected))
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, worker.ended(newRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
	})
	if got := f.resumeMark(t, worker); got != "without_turn" {
		t.Fatalf("The idle worker with held work is marked %q, want without_turn.", got)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.AgentStartsApplied(ctx, tx, f.connected, &linkv1.AgentStarts{})
	})
	var resumed *linkv1.StartAgent
	for _, command := range f.resumeStarts(t, f.connected)[startsBefore:] {
		if start := command.GetStartAgent(); start.GetAgentId() == worker.agent {
			resumed = start
		}
	}
	if resumed == nil || resumed.GetResumeSessionId() == "" || resumed.GetGoal() != "" || resumed.GetOpeningTurn() != 0 {
		t.Fatalf("The worker resumed with %+v, want its saved session without a turn.", resumed)
	}
	again := worker
	again.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", worker.agent)
	if storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM agent_waiting_messages w JOIN thread_items i ON i.agent_id = w.agent_id AND i.number = w.item
WHERE w.agent_id = $1 AND w.start_id = $2 AND i.start_id = $2 AND w.usage_held AND NOT w.dispatched`, worker.agent, again.start) != 2 {
		t.Error("The held messages do not wait, held, at the new start.")
	}
	if storetest.Scalar[string](t, f.observer, "SELECT sent_start_id FROM attachments WHERE agent_id = $1", worker.agent) != again.start {
		t.Error("The file of the held message did not move to the new start.")
	}
	if storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", worker.agent) != 0 {
		t.Error("The held work was moved into the notices.")
	}

	// The resume of a session keeps the account of the agent's latest start, as the Usage part's
	// PrepareAgentStart and AgentStartEnqueued record it, and the start reports that it began.
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id) VALUES ($1, $2, $3, 'claude', $4)`,
			again.start, worker.agent, worker.machine, strings.Repeat("b", 64)); err != nil {
			return err
		}
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, again.started(newRun))
	})
	sweepNow(t, f.actionsFixture)
	if got := promptsOf(t, f.actionsFixture, worker); len(got) != 0 {
		t.Fatalf("The resumed worker received %d prompts before the recorded reset, want none.", len(got))
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET usage_hold_until = clock_timestamp() - interval '1 second' WHERE id = $1", worker.agent)
		return err
	})
	sweepNow(t, f.actionsFixture)
	sweepNow(t, f.actionsFixture)
	got := promptsOf(t, f.actionsFixture, worker)
	if len(got) != 1 || got[0].GetTurn() != uint64(items[0]) || got[0].GetStartId() != again.start ||
		len(got[0].GetAttachments()) != 1 || got[0].GetAttachments()[0].GetName() != "plan.txt" {
		t.Fatalf("After the recorded reset the worker received %d prompts, want the first held message with its file once.", len(got))
	}
}

// TestUsageQueueKeepsTheAcceptedOrder checks finding 3 of both rounds. The owner queues A, B and C
// while the account is out, and a notice N arrives after them. After the reset and before a sweep,
// the owner sends D, and E while A's turn runs. Nothing passes the queue: A opens its turn, and
// each turn's end opens the next in the accepted order A, B, C, N, D, E. Nothing is steered into
// the turns of the queue.
func TestUsageQueueKeepsTheAcceptedOrder(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f, lead)
	var order []uint64
	for _, text := range []string{"Message A.", "Message B.", "Message C."} {
		order = append(order, sendOwnerMessage(t, f, lead, text).GetItem())
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SendNotice(ctx, tx, lead.machine, lead.agent, lead.agent, "Notice N.")
	})
	order = append(order, uint64(storetest.Scalar[int64](t, f.observer,
		"SELECT number FROM thread_items WHERE agent_id = $1 AND text = 'Notice N.'", lead.agent)))
	resetHold(t, f, lead, slot)
	order = append(order, sendOwnerMessage(t, f, lead, "Message D.").GetItem())
	if got := promptsOf(t, f, lead); len(got) != 1 || got[0].GetTurn() != order[0] {
		t.Fatalf("After the reset %d prompts opened, want message A's.", len(got))
	}
	order = append(order, sendOwnerMessage(t, f, lead, "Message E.").GetItem())

	for i, want := range order {
		got := promptsOf(t, f, lead)
		if len(got) != i+1 || got[i].GetTurn() != want {
			t.Fatalf("Turn %d opened %v, want the accepted order %v.", i+1, got, order)
		}
		f.turnEnd(t, lead, lead.run, want, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	}
	if storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'steer'", lead.machine) != 0 {
		t.Fatal("A later message was steered into a turn of the queue.")
	}
}

// TestUsageQueueTakesOneDecision checks finding 5 of round 2. A message waits for the reset, and
// another arrives after it. The account's reading changes between two readings of the same write:
// the first says that the account works, every later one that it is out again. One reading
// decides: the waiting message opens its turn, and the new message queues behind it.
func TestUsageQueueTakesOneDecision(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	holdAccount(t, f, lead)
	var held DeliveredMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		held, err = queueUsageMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &lead.start}, ownerMessage, "Held before.")
		return err
	})
	var readings atomic.Int32
	f.service.SetUsageHold(func(ctx context.Context, q machines.Querier, startID, modelID string) (string, time.Time, bool, error) {
		if readings.Add(1) == 1 {
			return strings.Repeat("b", 64), time.Time{}, true, nil
		}
		return strings.Repeat("b", 64), time.Now().Add(time.Hour), true, nil
	})
	later := sendOwnerMessage(t, f, lead, "Arrives after the reset.")
	for _, prompt := range promptsOf(t, f, lead) {
		if prompt.GetTurn() == later.GetItem() {
			t.Fatal("The new message opened a turn while the queue of the reset waited.")
		}
	}
	if got := promptsOf(t, f, lead); len(got) != 1 || got[0].GetTurn() != held.Item {
		t.Fatalf("The lead received %d prompts, want the waiting message's.", len(got))
	}
}

// TestUsageReleaseHonoursOwnerStop checks finding 5. The owner's message waits for the reset, and the
// owner then asks the agent to stop. After the reset, the sweep opens no queued turn.
func TestUsageReleaseHonoursOwnerStop(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f, lead)
	sendOwnerMessage(t, f, lead, "A message held for the reset.")
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO agent_stop_intents (machine_id, agent_id, start_id, unknown_start, owner_requested_by, requested_at)
VALUES ($1, $2, $3, false, 'owner', now())`, lead.machine, lead.agent, lead.start)
		return err
	})
	resetHold(t, f, lead, slot)
	sweepNow(t, f)
	if got := f.agentCommands(t, lead, link.CommandPrompt); len(got) != 0 {
		t.Fatalf("The sweep opened %d queued turns of an agent that the owner asked to stop, want none.", len(got))
	}
}

// TestUsageHoldFollowsTheStartsAccount checks finding 6 of both rounds. The owner's message waits
// for the reset. The machine's row of Claude Code is then bound to another account, which has no
// windows, and later signed out: the queue still waits for the recorded deadline, and nothing is
// thrown away. Once the deadline has passed, the sweep sends the message once.
func TestUsageHoldFollowsTheStartsAccount(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f, lead)
	sent := sendOwnerMessage(t, f, lead, "A message held for the reset.")
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE usage_accounts SET account_id = $2 WHERE id = $1", slot, strings.Repeat("c", 64)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM usage_limits WHERE account_row = $1", slot)
		return err
	})
	sweepNow(t, f)
	if got := promptsOf(t, f, lead); len(got) != 0 {
		t.Fatal("The queue of the start left before its recorded reset when the machine's account was replaced.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE usage_accounts SET account_id = '', signed_in = false WHERE id = $1", slot)
		return err
	})
	sweepNow(t, f)
	if got := promptsOf(t, f, lead); len(got) != 0 {
		t.Fatal("The queue of a signed-out account left before its recorded reset.")
	}
	if storetest.Scalar[string](t, f.observer, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2",
		lead.agent, int64(sent.GetItem())) == "not_delivered" {
		t.Fatal("A missing reading of the account threw the accepted message away.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET usage_hold_until = clock_timestamp() - interval '1 second' WHERE id = $1", lead.agent)
		return err
	})
	sweepNow(t, f)
	sweepNow(t, f)
	if got := promptsOf(t, f, lead); len(got) != 1 || got[0].GetTurn() != sent.GetItem() {
		t.Fatalf("After the recorded deadline the lead received %d prompts, want the waiting message once.", len(got))
	}
}

// TestUsageHoldHonoursWindowlessDenial checks finding 7. The start used a sign-in of the server
// without usage windows, and the Usage part stored its denial a moment ago. The owner's message
// waits while the denial lasts, and the sweep sends it once the denial's hour has passed.
func TestUsageHoldHonoursWindowlessDenial(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), usage.Migrations()), "The Usage schema could not be added.")
	f.service.SetUsageHold(usage.StartUsageHold)
	row := usage.SignInSlotID("01950000-0000-7000-8000-0000000000aa")
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in, observed_at, denied)
VALUES ($1, $1, 'claude', encode(sha256(convert_to($1, 'UTF8')), 'hex'), true, now(), true)`, row); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id)
VALUES ($1, $2, $3, 'claude', encode(sha256(convert_to($4::text, 'UTF8')), 'hex'))`, lead.start, lead.agent, lead.machine, row)
		return err
	})
	sent := sendOwnerMessage(t, f, lead, "A message while the sign-in is denied.")
	sweepNow(t, f)
	if got := f.agentCommands(t, lead, link.CommandPrompt); len(got) != 0 {
		t.Fatal("The idle lead took a turn while the denial of its sign-in lasted.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE usage_accounts SET observed_at = now() - interval '61 minutes' WHERE id = $1", row)
		return err
	})
	sweepNow(t, f)
	if got := f.agentCommands(t, lead, link.CommandPrompt); len(got) != 1 || got[0].GetPrompt().GetTurn() != sent.GetItem() {
		t.Fatal("The waiting message was not sent after the denial's hour passed.")
	}
}

// TestWindowedSignInDenialHoldsNoHour checks finding 6 of round 2. A sign-in of the server with
// usage windows carries a stored denial, and a sparse reading has just moved its observation time.
// Its windows have reset. The fixed hour applies only to the synthetic account of a sign-in without
// windows, so the owner's message opens its turn at once.
func TestWindowedSignInDenialHoldsNoHour(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), usage.Migrations()), "The Usage schema could not be added.")
	f.service.SetUsageHold(usage.StartUsageHold)
	signIn := "01950000-0000-7000-8000-0000000000bb"
	row, account := usage.SignInSlotID(signIn), strings.Repeat("d", 64)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_accounts (id, machine_id, harness, account_id, signed_in, observed_at, denied)
VALUES ($1, $1, 'claude', $2, true, now(), true)`, row, account); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_sign_in_accounts (sign_in_id, machine_id, account_id) VALUES ($1, $2, $3)`,
			signIn, lead.machine, account); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO usage_limits (account_row, key, model_id, window_minutes, used_basis_points, observed_at, resets_at, signal)
VALUES ($1, 'five_hour', '', 300, 10000, now(), now() - interval '1 second', $2)`, row, int16(linkv1.LimitSignal_LIMIT_SIGNAL_ALLOWED)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO usage_starts (start_id, agent_id, machine_id, harness, account_id) VALUES ($1, $2, $3, 'claude', $4)`,
			lead.start, lead.agent, lead.machine, account)
		return err
	})
	sent := sendOwnerMessage(t, f, lead, "A message after the window's reset.")
	if got := promptsOf(t, f, lead); len(got) != 1 || got[0].GetTurn() != sent.GetItem() {
		t.Fatal("The denial of a windowed sign-in held the message for an hour after its window reset.")
	}
}

// TestIdleTeamWithHeldWorkStaysOpen checks finding 4. A team lead has been idle past the idle time,
// and a message waits in its queue for the account's reset. The idle-team watch keeps the team open.
func TestIdleTeamWithHeldWorkStaysOpen(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	teamLead := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD)
	f.turnEnd(t, teamLead, teamLead.run, f.record(t, teamLead.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	holdAccount(t, f.actionsFixture, teamLead)
	f.apply(t, teamLead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO teams (id, project_id, number, name, sprint_ids) VALUES ($1, $2, 1, 'Team 1', '{}')`, teamLead.agent, teamLead.project); err != nil {
			return err
		}
		_, err := queueUsageMessage(ctx, tx, actionLead{agentID: teamLead.agent, startID: &teamLead.start}, ownerMessage, "Work held for the reset.")
		return err
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	f.sweepAt(t, now.Add(61*time.Minute))
	if f.ownerStopped(t, teamLead.agent) {
		t.Fatal("The idle-team watch closed a team whose lead has work that waits for its account's reset.")
	}
	if storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", teamLead.agent) != "idle" {
		t.Fatal("The team lead's held work left before the reset.")
	}
}

// TestRenewalKeepsWaitingMessages checks finding 7 of round 2. An idle lead has a message that
// waits for its account's reset when the setup of its start is renewed. The renewal stops the
// start and resumes the conversation without a turn: the waiting message is not marked as not
// delivered, and it waits at the new start.
func TestRenewalKeepsWaitingMessages(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), roles.Migrations(), changes.Migrations(), agentfiles.Migrations()),
		"The fixture could not migrate the role texts and agent files.")
	f.service.commands = resumeCommandFixture{f.commands}
	library := &roles.Library{}
	library.UseStartSetup(agentfiles.Starts{Record: link.RecordStartFiles})
	f.service.SetRoles(library)

	lead := f.lead(t, f.connected, "starting", true)
	f.signedInChoice(t, lead)
	run := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, lead.machine, lead.started(run))
	})
	f.turnEnd(t, lead, run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	var held DeliveredMessage
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		held, err = queueUsageMessage(ctx, tx, actionLead{agentID: lead.agent, startID: &lead.start}, ownerMessage, "Held through the renewal.")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO agent_setup_restarts (agent_id) VALUES ($1)", lead.agent); err != nil {
			return err
		}
		return f.service.RenewSetup(ctx, tx, lead.agent)
	})
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if starts := f.resumeStarts(t, lead.machine); len(starts) != 1 || starts[0].GetStartAgent().GetOpeningTurn() != 0 {
		t.Fatal("The renewal did not resume the conversation without a turn.")
	}
	newStart := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
	if storetest.Scalar[string](t, f.observer, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2",
		lead.agent, int64(held.Item)) == "not_delivered" || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2 AND start_id = $3 AND usage_held)`,
		lead.agent, int64(held.Item), newStart) {
		t.Fatal("The renewal threw away the waiting message instead of moving it to the new start.")
	}
}
