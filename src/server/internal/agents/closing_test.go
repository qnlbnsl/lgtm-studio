package agents

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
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
	enableClosings(t, f)
	return f
}

func enableClosings(t *testing.T, f *actionsFixture) {
	t.Helper()
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(),
		settings.Migrations(), board.Migrations(), workflow.Migrations()), "The closing fixture could not add its schemas.")
	storetest.Exec(t, f.observer, "CREATE TABLE chats (agent_id text PRIMARY KEY, repository_id text)")
	storetest.Exec(t, f.observer, "UPDATE session_report_settings SET enabled=true, enabled_at=clock_timestamp()-interval '1 day'")
	f.service.Closings = &settings.Closings{}
	f.service.WorkerBoard = board.New(f.db, f.registry, workflow.NewService(f.db, workflow.New(t.TempDir(), nil)))
}

func (f *actionsFixture) setRecording(t *testing.T, on bool) {
	t.Helper()
	service := settings.NewService(f.db, nil, nil, t.Context(), settings.Options{})
	service.EndClosings = f.service.EndClosings
	req := connect.NewRequest(&webv1.ConfigureSessionReportsRequest{Enabled: on})
	req.Header().Set(store.RequestKeyHeader, actionKey(t))
	if _, err := service.ConfigureSessionReports(t.Context(), req); err != nil {
		t.Fatal(err)
	}
}

// ask opens the turn of the closing report of an agent and returns its prompt.
func (f *actionsFixture) ask(t *testing.T, agent reportLead, closes bool) *linkv1.Command {
	t.Helper()
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		step, err := f.service.settleSession(ctx, tx, agent.machine, agent.agent, closes)
		if err == nil && step != closingAsked {
			t.Fatalf("The agent was not asked: step %d.", step)
		}
		return err
	})
	prompts := f.agentCommands(t, agent, link.CommandPrompt)
	if len(prompts) == 0 || prompts[len(prompts)-1].GetPrompt().GetText() != settings.ClosingRequest {
		t.Fatalf("The agent was not asked for its report: %v", prompts)
	}
	return prompts[len(prompts)-1]
}

// worked gives an agent one finished turn that changed a file.
func (f *actionsFixture) worked(t *testing.T, agent reportLead, turn int) {
	t.Helper()
	f.edited(t, agent, turn)
	f.turnEnd(t, agent, agent.run, uint64(turn), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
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
	// It stops right after that turn, and not after another idle time.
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

// Switching recording off ends the requests at once. A prompt that has not left Studio never does, a
// session that was closing stops, and a lead that stays open only has the turn cancelled. The last
// answer of the work stays.
func TestRecordingOffEndsTheRequests(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	f.worked(t, lead, 1)
	chat := f.seedIdleTestChat(t, f.idleLead(t, f.connected), "project_chat", "working")
	f.worked(t, chat, 1)
	allowed := func(agent reportLead, prompt *linkv1.Command) (allowed bool) {
		t.Helper()
		f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) (err error) {
			allowed, err = f.service.CheckCommandModel(ctx, tx, agent.machine, prompt)
			return err
		})
		return allowed
	}
	prompts := map[reportLead]*linkv1.Command{lead: f.ask(t, lead, false), chat: f.ask(t, chat, true)}
	for agent, prompt := range prompts {
		if !allowed(agent, prompt) {
			t.Fatal("A standing request was refused.")
		}
	}
	f.setRecording(t, false)
	for agent, prompt := range prompts {
		if allowed(agent, prompt) {
			t.Error("A cancelled request may still leave Studio.")
		}
		f.service.WorkerBoard = nil
		if allowed(agent, prompt) {
			t.Error("A cancelled request may leave a server without a board.")
		}
	}
	f.requireStops(t, chat, 1)
	f.requireStops(t, lead, 0)
	if cancels := f.agentCommands(t, lead, link.CommandCancelTurn); len(cancels) != 1 || cancels[0].GetCancelTurn().GetTurn() != prompts[lead].GetPrompt().GetTurn() {
		t.Fatalf("The lead's request was not cancelled: %v", cancels)
	}
	f.turnEnd(t, lead, lead.run, prompts[lead].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if last := storetest.Scalar[int64](t, f.observer, "SELECT last_answer_turn FROM agents WHERE id=$1", lead.agent); last != 1 {
		t.Fatalf("The cancelled request replaced the lead's last answer with turn %d.", last)
	}
}

// A session never waits for its report without end. A message of a person in the same turn makes it
// a working turn, which has no deadline.
func TestUnansweredRequestEnds(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	parent := f.idleLead(t, f.connected)
	silent := f.seedIdleTestChat(t, parent, "project_chat", "working")
	f.worked(t, silent, 1)
	f.ask(t, silent, true)
	joined := f.seedIdleTestChat(t, parent, "project_chat", "working")
	f.worked(t, joined, 1)
	turn := f.ask(t, joined, true).GetPrompt().GetTurn()
	storetest.Exec(t, f.observer, `
WITH next AS (UPDATE agents SET last_item_number=last_item_number+1, thread_revision=thread_revision+1 WHERE id=$1 RETURNING last_item_number, thread_revision)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, delivery)
SELECT $1, last_item_number, $2, clock_timestamp(), thread_revision, 'user', 'One more thing.', 'owner', 'sent' FROM next`, joined.agent, int64(turn))

	sweep := func(at time.Time) {
		t.Helper()
		if err := f.service.Sweep(t.Context(), at); err != nil {
			t.Fatal(err)
		}
	}
	sweep(time.Now().Add(time.Minute))
	f.requireStops(t, silent, 0)
	sweep(time.Now().Add(6 * time.Minute))
	f.requireStops(t, silent, 1)
	if state := f.closingState(t, silent); state != "unavailable/no_answer" {
		t.Fatal(state)
	}
	f.requireStops(t, joined, 0)
	f.turnEnd(t, joined, joined.run, turn, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireStops(t, joined, 0)
	if last := storetest.Scalar[int64](t, f.observer, "SELECT last_answer_turn FROM agents WHERE id=$1", joined.agent); last != int64(turn) {
		t.Fatal("The answer to the person is not the chat's last answer.")
	}
	// Its report is still owed, so the chat is asked when it closes the next time.
	f.ask(t, joined, true)
}

// newClosingTeam makes a team lead whose finished turn changed a file.
func newClosingTeam(t *testing.T) (*workersFixture, *stallEvents, reportLead) {
	t.Helper()
	f := newWorkersFixture(t, 4)
	events := installStallWatch(t, f, mockStallWatch(nil))
	team := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD)
	enableClosings(t, f.actionsFixture)
	f.worked(t, team, int(f.record(t, team.agent).GetActiveTurn()))
	storetest.Exec(t, f.observer, "INSERT INTO teams(id,project_id,number,name,sprint_ids) VALUES($1,$2,1,'Team 1','{}')", team.agent, team.project)
	return f, events, team
}

// A team that stops for being idle files its reports like any other, unless its machine is gone.
func TestIdleTeamReportsBeforeItsStop(t *testing.T) {
	t.Parallel()
	t.Run("connected", func(t *testing.T) {
		t.Parallel()
		f, events, team := newClosingTeam(t)
		f.sweepAt(t, time.Now().Add(61*time.Minute))
		if f.ownerStopped(t, team.agent) {
			t.Fatal("The idle team stopped before its report.")
		}
		prompts := f.agentCommands(t, team, link.CommandPrompt)
		if len(prompts) != 1 || prompts[0].GetPrompt().GetText() != settings.ClosingRequest {
			t.Fatalf("The idle team was not asked for its report: %v", prompts)
		}
		f.turnEnd(t, team, team.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		if !f.ownerStopped(t, team.agent) {
			t.Fatal("The team did not stop after its report.")
		}
		if closed := events.of(StallTeamClosed); len(closed) != 1 {
			t.Fatalf("The project lead heard %+v.", closed)
		}
	})
	t.Run("machine away", func(t *testing.T) {
		t.Parallel()
		f, _, team := newClosingTeam(t)
		f.commands.mu.Lock()
		f.commands.held[team.machine] = false
		f.commands.mu.Unlock()
		settle := func(want closingStep, state string) {
			t.Helper()
			f.apply(t, team.machine, func(ctx context.Context, tx *store.Tx) error {
				step, err := f.service.settleSession(ctx, tx, team.machine, team.agent, true)
				if err == nil && step != want {
					t.Fatalf("step %d, want %d", step, want)
				}
				return err
			})
			if got := f.closingState(t, team); got != state {
				t.Fatalf("state %q, want %q", got, state)
			}
		}
		// A short interruption, such as a restart of the server, is waited for.
		settle(closingLater, "")
		f.service.started = time.Now().Add(-time.Hour)
		storetest.Exec(t, f.observer, "UPDATE machines SET last_seen_at=clock_timestamp()-interval '1 hour' WHERE id=$1", team.machine)
		settle(closingSettled, "unavailable/not_delivered")
	})
}

// A worker that its lead stops files its report first and stops right after it. The lead hears when
// the place is free. A second stop joins the first one.
func TestStoppedWorkerReportsAndFreesItsPlace(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 2)
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
	enableClosings(t, f.actionsFixture)
	f.worked(t, worker, int(f.record(t, worker.agent).GetActiveTurn()))
	lead := f.leadReport
	stop := func() {
		t.Helper()
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			closing, err := f.service.CloseWorker(ctx, tx, worker.machine, lead.agent, worker.agent)
			if err == nil && !closing {
				t.Fatal("The worker does not file its report.")
			}
			return err
		})
	}
	stop()
	stop()
	f.requireStops(t, worker, 0)
	prompts := f.agentCommands(t, worker, link.CommandPrompt)
	if len(prompts) != 1 {
		t.Fatalf("%d requests", len(prompts))
	}
	// Another start on the full machine names the worker's machine, so that the lead can wait.
	storetest.Exec(t, f.observer, "UPDATE agents SET state='working', active_turn=1 WHERE id=$1", lead.agent)
	_, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
	requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL)
	if refusal := err.(*WorkerRefusal); refusal.MachineID != worker.machine {
		t.Fatalf("The refusal names machine %q.", refusal.MachineID)
	}
	storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', active_turn=NULL WHERE id=$1", lead.agent)
	f.turnEnd(t, worker, worker.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireStops(t, worker, 1)
	told := func() int {
		return storetest.Scalar[int](t, f.observer, `SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND text LIKE '%has ended. Its place is free.'`, lead.agent)
	}
	if told() != 0 {
		t.Fatal("The lead heard of the place before it was free.")
	}
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.finishLeadState(ctx, tx, worker.agent, "stopped", "", false, false, 3, 0, "")
	})
	if n := told(); n != 1 {
		t.Fatalf("The lead heard %d times that the place is free.", n)
	}
}
