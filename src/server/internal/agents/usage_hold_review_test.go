package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// The checks of the first review round of issue 134. Each binds an agent's start to the machine's
// account of Claude Code, which is used up until a reset two hours ahead.

// holdAccount adds the Usage schema, installs the hold, and binds the agent's start to an account
// whose whole-account window is used up until two hours from now. It returns the account's row.
func holdAccount(t *testing.T, f *actionsFixture, agent reportLead) string {
	t.Helper()
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), board.Migrations(), usage.Migrations(), attachments.Migrations()), "The Usage schema could not be added.")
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

func sweepNow(t *testing.T, f *actionsFixture) {
	t.Helper()
	if err := f.service.Sweep(t.Context(), storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")); err != nil {
		t.Fatal(err)
	}
}

// TestUsageHoldSurvivesRestart checks finding 1. An idle worker's two messages wait for the reset,
// the first with a file. The machine restarts with the reset ahead. The worker resumes its saved
// session without a turn, nothing of the held work reaches the opening message or the notices, and
// both messages and the file move to the new start, still held.
func TestUsageHoldSurvivesRestart(t *testing.T) {
	f, _ := newSurvivalFixture(t)
	worker := f.idleSurvivalWorker(t)
	holdAccount(t, f.actionsFixture, worker)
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
		return err
	})

	oldRun, newRun := f.restartClient(t)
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
	newStart := storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", worker.agent)
	if storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM agent_waiting_messages w JOIN thread_items i ON i.agent_id = w.agent_id AND i.number = w.item
WHERE w.agent_id = $1 AND w.start_id = $2 AND i.start_id = $2 AND w.usage_held AND NOT w.dispatched`, worker.agent, newStart) != 2 {
		t.Error("The held messages do not wait, held, at the new start.")
	}
	if storetest.Scalar[string](t, f.observer, "SELECT sent_start_id FROM attachments WHERE agent_id = $1", worker.agent) != newStart {
		t.Error("The file of the held message did not move to the new start.")
	}
	if storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", worker.agent) != 0 {
		t.Error("The held work was moved into the notices.")
	}
}

// TestUsageBacklogGoesFirst checks finding 3. The owner's message waits for the reset. After the
// reset and before a sweep, a second message opens no turn of its own: the waiting message opens
// its turn first, and the second follows into it as a steer.
func TestUsageBacklogGoesFirst(t *testing.T) {
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	slot := holdAccount(t, f, lead)
	first := sendOwnerMessage(t, f, lead, "The first message, held for the reset.")
	resetHold(t, f, lead, slot)
	second := sendOwnerMessage(t, f, lead, "The second message, after the reset.")
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if len(prompts) != 1 || prompts[0].GetPrompt().GetTurn() != first.GetItem() {
		t.Fatalf("The lead received %d prompts, want one for the waiting message %d.", len(prompts), first.GetItem())
	}
	var steers []*linkv1.Steer
	for _, payload := range storetest.Rows[[]byte](t, f.observer,
		"SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'steer' AND outcome IS NULL ORDER BY seq", lead.machine) {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal("A stored Steer could not be decoded.")
		}
		if command.GetSteer().GetAgentId() == lead.agent {
			steers = append(steers, command.GetSteer())
		}
	}
	if len(steers) != 1 || steers[0].GetItem() != second.GetItem() || steers[0].GetTurn() != first.GetItem() {
		t.Fatal("The second message did not follow into the turn of the waiting message.")
	}
}

// TestUsageReleaseHonoursOwnerStop checks finding 5. The owner's message waits for the reset, and the
// owner then asks the agent to stop. After the reset, the sweep opens no queued turn.
func TestUsageReleaseHonoursOwnerStop(t *testing.T) {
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

// TestUsageHoldFollowsTheStartsAccount checks finding 6. The owner's message waits for the reset.
// The machine's row of Claude Code is then bound to another account, which has no windows: the
// queue still waits for the recorded reset. The account is then signed out: the queue cannot
// leave, and its message is marked as not delivered.
func TestUsageHoldFollowsTheStartsAccount(t *testing.T) {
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
	if got := f.agentCommands(t, lead, link.CommandPrompt); len(got) != 0 {
		t.Fatal("The queue of the start left before its recorded reset when the machine's account was replaced.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE usage_accounts SET account_id = '', signed_in = false WHERE id = $1", slot)
		return err
	})
	sweepNow(t, f)
	if got := f.agentCommands(t, lead, link.CommandPrompt); len(got) != 0 {
		t.Fatal("The queue of a signed-out account was sent.")
	}
	if storetest.Scalar[string](t, f.observer, "SELECT coalesce(delivery, '') FROM thread_items WHERE agent_id = $1 AND number = $2",
		lead.agent, int64(sent.GetItem())) != "not_delivered" || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2)`,
		lead.agent, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED)) {
		t.Fatal("The queue of a signed-out account has no outcome, want its message marked as not delivered.")
	}
}

// TestUsageHoldHonoursWindowlessDenial checks finding 7. The start used a sign-in of the server
// without usage windows, and the Usage part stored its denial a moment ago. The owner's message
// waits while the denial lasts, and the sweep sends it once the denial's hour has passed.
func TestUsageHoldHonoursWindowlessDenial(t *testing.T) {
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), usage.Migrations()), "The Usage schema could not be added.")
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

// TestIdleTeamWithHeldWorkStaysOpen checks finding 4. A team lead has been idle past the idle time,
// and a message waits in its queue for the account's reset. The idle-team watch keeps the team open.
func TestIdleTeamWithHeldWorkStaysOpen(t *testing.T) {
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
