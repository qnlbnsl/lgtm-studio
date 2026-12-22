package agents

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func (f *leadReportsFixture) seedIdleTestChat(t *testing.T, parent reportLead, role, state string) reportLead {
	t.Helper()
	chat := reportLead{machine: parent.machine, project: parent.project, agent: f.seedCountLead(t, parent.machine, state, true)}
	if role == "global_chat" {
		chat.project, parent.agent = "", ""
	}
	err := f.observer.QueryRow(t.Context(), `
UPDATE agents SET role = $2, chat_id = $3, project_id = $4, started_by_agent_id = nullif($5, ''),
    permission_level = 1, name = 'Chat ' || id, created_at = clock_timestamp() - interval '2 hours',
    started_at = CASE WHEN state <> 'starting' THEN clock_timestamp() - interval '2 hours' END
WHERE id = $1 RETURNING start_id, coalesce(run_id, '')`, chat.agent, role, recordsID(t), chat.project, parent.agent).
		Scan(&chat.start, &chat.run)
	if err != nil {
		t.Fatal(err)
	}
	return chat
}

func (f *actionsFixture) stopIdleChat(t *testing.T, agentID string, cutoff time.Time) {
	t.Helper()
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.StopIdleChat(ctx, tx, agentID, cutoff)
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStopIdleChat(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	parent := f.idleLead(t, f.connected)
	for _, role := range []string{"repository_chat", "project_chat", "global_chat"} {
		t.Run(role, func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			// The opening turn has produced no output in two hours.
			chat := f.seedIdleTestChat(t, parent, role, "working")
			cutoff := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp() - interval '1 hour'")
			f.turnEnd(t, chat, chat.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			idle := storetest.Scalar[time.Time](t, f.observer, "SELECT chat_idle_since FROM agents WHERE id = $1", chat.agent)
			if !idle.After(cutoff) {
				t.Fatal("A turn that just ended was already idle for an hour.")
			}
			f.stopIdleChat(t, chat.agent, cutoff)
			f.requireStops(t, chat, 0)

			// A new turn wins the machine lock before the sweep sees its candidate.
			reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: chat.agent, Text: actionMessage}, actionKey(t))
			requireActionReply(t, err)
			if !storetest.Scalar[bool](t, f.observer, "SELECT chat_idle_since IS NULL FROM agents WHERE id = $1", chat.agent) {
				t.Fatal("The new turn kept the previous idle time.")
			}
			f.stopIdleChat(t, chat.agent, idle)
			f.requireStops(t, chat, 0)
			f.turnEnd(t, chat, chat.run, reply.Turn, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.stopIdleChat(t, chat.agent, idle)
			f.requireStops(t, chat, 0)

			// At exactly the cutoff, issue a single stop and keep the slot until cleanup.
			storetest.Exec(t, f.observer, "UPDATE agents SET chat_idle_since = $2 WHERE id = $1", chat.agent, cutoff)
			f.stopIdleChat(t, chat.agent, cutoff)
			f.stopIdleChat(t, chat.agent, cutoff)
			f.requireStops(t, chat, 1)
			f.requireLead(t, chat, "idle", chat.run, 0, "", false, true, 2)
			_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: chat.agent, Text: actionMessage}, actionKey(t))
			requireActionRefusal(t, err, connect.CodeFailedPrecondition, actionStopping)
			f.apply(t, chat.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, chat.machine, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			f.requireLead(t, chat, "stopped", chat.run, 0, "", false, false, 3)
			f.requireUserItem(t, chat, 2, 2, actionMessage)
			if !storetest.Scalar[bool](t, f.observer, `
SELECT chat_idle_since IS NULL AND session_id = 'scripted-session' FROM agents WHERE id = $1`, chat.agent) {
				t.Fatal("The stop must clear the timer and preserve the session for resume.")
			}
		})
	}
}

func TestStopIdleChatSkipsActivity(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	cutoff := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp() - interval '1 hour'")
	f.stopIdleChat(t, recordsID(t), cutoff)
	lead := f.idleLead(t, f.connected)
	f.stopIdleChat(t, lead.agent, cutoff.Add(2*time.Hour))
	f.requireStops(t, lead, 0)
	for _, tc := range []struct{ name, change string }{
		{"NoIdleEvidence", "UPDATE agents SET chat_idle_since = NULL WHERE id = $1"},
		{"Output", "UPDATE agents SET last_output_at = clock_timestamp() WHERE id = $1"},
		{"Handoff", "UPDATE agents SET handoff_mode = 2 WHERE id = $1"},
		{"Retired", "UPDATE agents SET chat_retired = true WHERE id = $1"},
		{"TerminalBusy", "UPDATE agents SET start_mode = 2, terminal_state = 2 WHERE id = $1"},
		{"Dialog", "UPDATE agents SET start_mode = 2, terminal_state = 5, terminal_dialog_text = 'Confirm', terminal_waiting_since = clock_timestamp() WHERE id = $1"},
		{"SignIn", "UPDATE agents SET sign_in_id = id, sign_in_revision = 1, sign_in_renewal = 'waiting' WHERE id = $1"},
		{"Model", "UPDATE agents SET requested_model_id = 'new-model' WHERE id = $1"},
		{"Queued", "INSERT INTO agent_waiting_messages (agent_id, item, start_id, usage_held) SELECT id, 1, start_id, true FROM agents WHERE id = $1"},
		{"Notice", "INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text) SELECT machine_id, id, 'owner', 'pending' FROM agents WHERE id = $1"},
		{"Wait", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			chat := f.seedIdleTestChat(t, lead, "repository_chat", "idle")
			storetest.Exec(t, f.observer, "UPDATE agents SET chat_idle_since = $2 WHERE id = $1", chat.agent, cutoff)
			if tc.change != "" {
				storetest.Exec(t, f.observer, tc.change, chat.agent)
			} else {
				f.service.RegisterRequestHooks(RequestHooks{Waiting: func(_ context.Context, _ *store.Tx, id string, since time.Time) (bool, error) {
					return id == chat.agent && since.Equal(cutoff), nil
				}})
				defer f.service.RegisterRequestHooks(RequestHooks{})
			}
			f.stopIdleChat(t, chat.agent, cutoff)
			f.requireStops(t, chat, 0)
		})
	}
}

func TestChatResumeWithoutTurnStartsIdleClock(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	parent := f.lead(t, f.machine(t), "idle", true)
	chat := f.seedIdleTestChat(t, parent, "project_chat", "starting")
	storetest.Exec(t, f.observer, `
UPDATE agents SET start_without_turn = true, session_id = 'scripted-session' WHERE id = $1`, chat.agent)
	report := chat.started(recordsID(t))
	f.apply(t, chat.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, chat.machine, report)
	})
	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'idle' AND chat_idle_since >= started_at FROM agents WHERE id = $1`, chat.agent) {
		t.Fatal("The resume without a turn did not start a new idle hour.")
	}
}
