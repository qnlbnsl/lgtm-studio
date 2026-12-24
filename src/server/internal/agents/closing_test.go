package agents

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func newClosingFixture(t *testing.T) *actionsFixture {
	t.Helper()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(),
		settings.Migrations(), board.Migrations(), workflow.Migrations()), "The closing fixture could not add its schemas.")
	storetest.Exec(t, f.observer, "CREATE TABLE chats (agent_id text PRIMARY KEY, repository_id text)")
	storetest.Exec(t, f.observer, "UPDATE session_report_settings SET enabled=true, enabled_at=clock_timestamp()-interval '1 day'")
	f.service.Closings = &settings.Closings{}
	f.service.WorkerBoard = board.New(f.db, f.registry, workflow.NewService(f.db, workflow.New(t.TempDir(), nil)))
	return f
}

func (f *actionsFixture) edited(t *testing.T, lead reportLead, turn int) {
	t.Helper()
	storetest.Exec(t, f.observer, `
WITH next AS (UPDATE agents SET last_item_number=last_item_number+1, thread_revision=thread_revision+1 WHERE id=$1 RETURNING last_item_number, thread_revision)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, tool_kind, tool_title, tool_status, tool_revision)
SELECT $1, last_item_number, $2, clock_timestamp(), thread_revision, 'tools', 2, 'Edit', 3, thread_revision FROM next`, lead.agent, turn)
}

func (f *actionsFixture) closingState(t *testing.T, lead reportLead) string {
	t.Helper()
	return storetest.Scalar[string](t, f.observer, "SELECT coalesce((SELECT state||'/'||reason FROM session_closings WHERE agent_id=$1 ORDER BY from_turn DESC LIMIT 1),'')", lead.agent)
}

// An idle chat is asked for its report before the idle stop. A promotion does not wait for one.
func TestIdleChatReportsBeforeItsStop(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	parent := f.idleLead(t, f.connected)
	cutoff := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp() - interval '1 hour'")
	closeChat := func(chat reportLead) {
		t.Helper()
		storetest.Exec(t, f.observer, "UPDATE agents SET chat_idle_since=$2, last_output_at=NULL WHERE id=$1", chat.agent, cutoff)
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.CloseIdleChat(ctx, tx, chat.agent, cutoff)
		}); err != nil {
			t.Fatal(err)
		}
	}
	chat := f.seedIdleTestChat(t, parent, "project_chat", "working")
	f.edited(t, chat, 1)
	f.turnEnd(t, chat, chat.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	closeChat(chat)
	f.requireStops(t, chat, 0)
	prompts := f.agentCommands(t, chat, link.CommandPrompt)
	if len(prompts) != 1 || prompts[0].GetPrompt().GetText() != settings.ClosingRequest {
		t.Fatalf("The chat was not asked for its report: %v", prompts)
	}
	f.turnEnd(t, chat, chat.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if state := f.closingState(t, chat); state != "missing/not_filed" {
		t.Fatal(state)
	}
	if last := storetest.Scalar[int64](t, f.observer, "SELECT last_answer_turn FROM agents WHERE id=$1", chat.agent); last != 1 {
		t.Fatalf("The closing turn replaced the chat's last answer with turn %d.", last)
	}
	closeChat(chat)
	f.requireStops(t, chat, 1)

	// A chat that only answered a question owes nothing.
	question := f.seedIdleTestChat(t, parent, "repository_chat", "working")
	f.turnEnd(t, question, question.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	closeChat(question)
	f.requireStops(t, question, 1)

	promoted := f.seedIdleTestChat(t, parent, "repository_chat", "working")
	f.edited(t, promoted, 1)
	f.turnEnd(t, promoted, promoted.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	storetest.Exec(t, f.observer, "UPDATE agents SET chat_idle_since=$2 WHERE id=$1", promoted.agent, cutoff)
	f.stopIdleChat(t, promoted.agent, cutoff)
	f.requireStops(t, promoted, 1)
}

// A project lead is asked once its project is done, and a restart of the machine during that turn
// interrupts the request without repeating it.
func TestDoneLeadReports(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	f.edited(t, lead, 1)
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	var done string
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		effective := workflow.New(t.TempDir(), nil).Effective("")
		sum, err := workflow.Keep(ctx, tx, effective)
		if err != nil {
			return err
		}
		for _, p := range effective.Workflow.GetPhases() {
			if p.GetLane() == 4 && p.GetScope() == 1 {
				done = p.GetId()
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256) VALUES ($1,$2,$3,$4)",
			lead.project, lead.repository, effective.Workflow.GetPhases()[0].GetId(), sum)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sweep := func(want int) []*linkv1.Command {
		t.Helper()
		if err := f.service.closeLeads(t.Context()); err != nil {
			t.Fatal(err)
		}
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != want {
			t.Fatalf("The lead has %d requests, want %d.", len(prompts), want)
		}
		return prompts
	}
	sweep(0)
	if done == "" {
		t.Fatal("The shipped workflow has no done phase of a project.")
	}
	storetest.Exec(t, f.observer, "UPDATE project_stages SET phase_id=$2 WHERE project_id=$1", lead.project, done)
	turn := sweep(1)[0].GetPrompt().GetTurn()
	sweep(1)

	storetest.Exec(t, f.observer, "UPDATE agents SET session_id='scripted-session' WHERE id=$1", lead.agent)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.finishLeadState(ctx, tx, lead.agent, "failed", "machine_restarted", false, true, int64(turn), 0, "")
	})
	if state := f.closingState(t, lead); state != "interrupted/failed" {
		t.Fatal(state)
	}
	if mark := storetest.Scalar[string](t, f.observer, "SELECT resume_mark FROM agents WHERE id=$1", lead.agent); mark != "without_turn" {
		t.Fatalf("The resume repeats the request: %s", mark)
	}
	// The recovered session is still done, so its report is asked for again.
	storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', resume_mark=NULL, failure_reason=NULL WHERE id=$1", lead.agent)
	turn = sweep(2)[1].GetPrompt().GetTurn()
	f.turnEnd(t, lead, lead.run, turn, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	sweep(2)
}
