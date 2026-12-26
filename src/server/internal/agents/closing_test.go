package agents

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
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
	storetest.Exec(t, f.observer, "CREATE TABLE chats (id text, agent_id text PRIMARY KEY, repository_id text)")
	workflowtest.RoleTexts(t, f.db)
	storetest.Exec(t, f.observer, "UPDATE session_report_settings SET enabled=true, enabled_at=clock_timestamp()-interval '1 day'")
	f.service.Closings = &settings.Closings{}
	f.service.WorkerBoard = board.New(f.db, f.registry, workflow.NewService(f.db))
	workflowtest.Adopt(t, f.db)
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

// writingChat makes a working chat that may write.
func (f *actionsFixture) writingChat(t *testing.T, parent reportLead, role string) reportLead {
	t.Helper()
	chat := f.seedIdleTestChat(t, parent, role, "working")
	storetest.Exec(t, f.observer, "UPDATE agents SET permission_level=$2 WHERE id=$1", chat.agent, int32(webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING))
	return chat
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

func (f *actionsFixture) edited(t *testing.T, agent reportLead, turn int) {
	t.Helper()
	f.used(t, agent, turn, linkv1.ToolKind_TOOL_KIND_EDIT, "Edit")
}

// used gives a turn one completed tool call, as the machine reports it.
func (f *actionsFixture) used(t *testing.T, agent reportLead, turn int, kind linkv1.ToolKind, title string) {
	t.Helper()
	f.usedWith(t, agent, turn, kind, title, linkv1.ToolStatus_TOOL_STATUS_COMPLETED)
}

func (f *actionsFixture) usedWith(t *testing.T, agent reportLead, turn int, kind linkv1.ToolKind, title string, status linkv1.ToolStatus) {
	t.Helper()
	f.output(t, agent, turn, &linkv1.ThreadOutput{Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS, Part: &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: title, Revision: 1, Status: status, Kind: kind}}})
}

// finishedProject records that the project of a lead is finished.
func (f *actionsFixture) finishedProject(t *testing.T, lead reportLead) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error { return f.service.Closings.Finished(ctx, tx, lead.agent) })
}

// died ends the program of an agent with an error.
func (f *actionsFixture) died(t *testing.T, agent reportLead, turn int) {
	t.Helper()
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.finishLeadState(ctx, tx, agent.agent, "failed", "unexpected_exit", false, false, int64(turn), 0, "")
	})
}

func (f *actionsFixture) said(t *testing.T, agent reportLead, turn int, text string) {
	t.Helper()
	f.output(t, agent, turn, &linkv1.ThreadOutput{Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT, Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: text}}})
}

func (f *actionsFixture) output(t *testing.T, agent reportLead, turn int, out *linkv1.ThreadOutput) {
	t.Helper()
	// The machine writes only to a turn of its own start.
	storetest.Exec(t, f.observer, "UPDATE thread_items SET start_id=$2 WHERE agent_id=$1 AND number=$3 AND start_id IS NULL", agent.agent, agent.start, int64(turn))
	out.AgentId, out.StartId, out.RunId, out.Turn, out.ItemId = agent.agent, agent.start, agent.run, uint64(turn), recordsID(t)
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyThreadOutput(ctx, tx, agent.machine, out)
	})
}

// joined lets a message of the owner join a turn.
func (f *actionsFixture) joined(t *testing.T, agent reportLead, turn uint64) {
	t.Helper()
	storetest.Exec(t, f.observer, `
WITH next AS (UPDATE agents SET last_item_number=last_item_number+1, thread_revision=thread_revision+1 WHERE id=$1 RETURNING last_item_number, thread_revision)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, delivery)
SELECT $1, last_item_number, $2, clock_timestamp(), thread_revision, 'user', 'One more thing.', 'owner', 'sent' FROM next`, agent.agent, int64(turn))
}

// file sends a reason without a lesson as the runner does, with the request of the prompt.
func (f *actionsFixture) file(t *testing.T, agent reportLead, prompt *linkv1.Command) (refusal string) {
	t.Helper()
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) (err error) {
		refusal, err = settings.SubmitAgentReport(ctx, tx, &linkv1.CallToolRequest{AgentId: agent.agent, StartId: agent.start,
			ClosingRequestId: prompt.GetPrompt().GetClosingRequestId(), Tool: &linkv1.CallToolRequest_SubmitSessionReport{
				SubmitSessionReport: &linkv1.SubmitSessionReportRequest{NoLesson: "Routine work."}}})
		return err
	})
	return refusal
}

func (f *actionsFixture) owes(t *testing.T, agent reportLead) (owes bool) {
	t.Helper()
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) (err error) {
		owes, err = f.service.Closings.Owes(ctx, tx, agent.agent)
		return err
	})
	return owes
}

func (f *actionsFixture) closingState(t *testing.T, lead reportLead) string {
	t.Helper()
	return storetest.Scalar[string](t, f.observer, "SELECT coalesce((SELECT state||'/'||reason FROM session_closings WHERE agent_id=$1 ORDER BY ask_turn DESC LIMIT 1),'')", lead.agent)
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
	chat := f.writingChat(t, parent, "project_chat")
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
	question := f.writingChat(t, parent, "repository_chat")
	f.turnEnd(t, question, question.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	closeChat(question)
	f.requireStops(t, question, 1)

	promoted := f.writingChat(t, parent, "repository_chat")
	f.edited(t, promoted, 1)
	f.turnEnd(t, promoted, promoted.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	storetest.Exec(t, f.observer, "UPDATE agents SET chat_idle_since=$2, last_output_at=NULL WHERE id=$1", promoted.agent, cutoff)
	f.stopIdleChat(t, promoted.agent, cutoff)
	f.requireStops(t, promoted, 1)
}

// newProjectStage puts the project of a lead into its first phase, and returns a move into the done
// phase or back.
func newProjectStage(t *testing.T, f *actionsFixture, lead reportLead) (move func(done bool)) {
	t.Helper()
	var first, done string
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		effective := workflow.Shipped()
		sum, err := workflow.Keep(ctx, tx, effective)
		if err != nil {
			return err
		}
		first = effective.Workflow.GetPhases()[0].GetId()
		for _, p := range effective.Workflow.GetPhases() {
			if p.GetLane() == webv1.SprintLane_SPRINT_LANE_DONE && p.GetScope() == webv1.PhaseScope_PHASE_SCOPE_PROJECT {
				done = p.GetId()
			}
		}
		_, err = tx.Exec(ctx, "INSERT INTO project_stages (project_id, repository_id, phase_id, workflow_sha256) VALUES ($1,$2,$3,$4)",
			lead.project, lead.repository, first, sum)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if done == "" {
		t.Fatal("The shipped workflow has no done phase of a project.")
	}
	return func(to bool) {
		t.Helper()
		storetest.Exec(t, f.observer, "UPDATE project_stages SET phase_id=CASE WHEN $2 THEN $3 ELSE $4 END, phase_entered_at=clock_timestamp() WHERE project_id=$1", lead.project, to, done, first)
	}
}

// A project lead is asked once its project is done, whatever it did, and a restart of the machine
// during that turn interrupts the request. Studio repeats it once. A question about the finished
// project owes nothing, and a project that finished again owes another report.
func TestDoneLeadReports(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	move := newProjectStage(t, f, lead)
	sweep := func(want int) []*linkv1.Command {
		t.Helper()
		if err := f.service.closeLeads(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != want {
			t.Fatalf("The lead has %d requests, want %d.", len(prompts), want)
		}
		return prompts
	}
	sweep(0)
	move(true)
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
	if state := f.closingState(t, lead); state != "missing/not_filed" {
		t.Fatal(state)
	}
	question := f.message(t, lead)
	f.used(t, lead, question, linkv1.ToolKind_TOOL_KIND_EXECUTE, "git log")
	f.turnEnd(t, lead, lead.run, uint64(question), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	sweep(2)
	move(false)
	sweep(2)
	move(true)
	sweep(3)
}

// A lead that ended owes nothing for an unfinished project, also after a command. When the project
// finishes without a report of its lead, one interruption is listed.
func TestEndedLeadLeavesOneInterruption(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	move := newProjectStage(t, f, lead)
	f.used(t, lead, 1, linkv1.ToolKind_TOOL_KIND_EXECUTE, "make generate")
	f.died(t, lead, 1)
	sweep := func(want string) {
		t.Helper()
		for range 2 {
			if err := f.service.closeLeads(t.Context(), time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		if state := f.closingState(t, lead); state != want {
			t.Fatalf("The report of the ended lead is %q, want %q.", state, want)
		}
		if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM session_closings"); n != min(len(want), 1) {
			t.Fatalf("%d records", n)
		}
	}
	sweep("")
	move(true)
	sweep("interrupted/failed")
}

// message opens a turn with a message of the owner on an idle agent and returns its number.
func (f *actionsFixture) message(t *testing.T, agent reportLead) int {
	t.Helper()
	storetest.Exec(t, f.observer, `
WITH next AS (UPDATE agents SET last_item_number=last_item_number+1, last_turn=last_item_number+1, active_turn=last_item_number+1, state='working',
    thread_revision=thread_revision+1 WHERE id=$1 RETURNING last_item_number, thread_revision)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, delivery)
SELECT $1, last_item_number, last_item_number, clock_timestamp(), thread_revision, 'user', 'Next.', 'owner', 'sent' FROM next`, agent.agent)
	return storetest.Scalar[int](t, f.observer, "SELECT active_turn::int FROM agents WHERE id=$1", agent.agent)
}

// Switching recording off ends the requests at once. A prompt that has not left Studio never does, a
// session that was closing stops, and a lead that stays open only has the turn cancelled. The last
// answer of the work stays.
func TestRecordingOffEndsTheRequests(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	f.worked(t, lead, 1)
	f.finishedProject(t, lead)
	chat := f.writingChat(t, f.idleLead(t, f.connected), "project_chat")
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

// A session never waits for its report without end. A message of a person in the same turn is
// answered without a deadline. Studio then asks once more with the same request, and a second message
// makes no third prompt.
func TestUnansweredRequestEnds(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	parent := f.idleLead(t, f.connected)
	silent := f.writingChat(t, parent, "project_chat")
	f.worked(t, silent, 1)
	f.ask(t, silent, true)
	joined := f.writingChat(t, parent, "project_chat")
	f.worked(t, joined, 1)
	turn := f.ask(t, joined, true).GetPrompt().GetTurn()
	f.joined(t, joined, turn)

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
	if state := f.closingState(t, joined); state != "interrupted/joined" {
		t.Fatal(state)
	}
	first := f.agentCommands(t, joined, link.CommandPrompt)[0].GetPrompt().GetClosingRequestId()
	again := f.ask(t, joined, true).GetPrompt()
	if again.GetClosingRequestId() != first {
		t.Fatal("The repeated prompt has another request.")
	}
	f.joined(t, joined, again.GetTurn())
	f.used(t, joined, int(again.GetTurn()), linkv1.ToolKind_TOOL_KIND_EXECUTE, "git log")
	f.turnEnd(t, joined, joined.run, again.GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if state := f.closingState(t, joined); state != "missing/not_filed" || f.owes(t, joined) {
		t.Fatalf("The chat is asked without end: %s", state)
	}
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM session_closings WHERE agent_id=$1", joined.agent); n != 1 {
		t.Fatalf("One stretch of work has %d requests.", n)
	}
}

// Stop now ends an agent at once, also while Studio waits for its report.
func TestStopNowDoesNotWaitForTheReport(t *testing.T) {
	t.Parallel()
	for _, asked := range []bool{false, true} {
		t.Run(fmt.Sprintf("asked %t", asked), func(t *testing.T) {
			t.Parallel()
			f := newClosingFixture(t)
			chat := f.writingChat(t, f.idleLead(t, f.connected), "project_chat")
			f.worked(t, chat, 1)
			if asked {
				f.ask(t, chat, false)
			}
			if _, err := callAction(t, f, f.client.StopAgent, &webv1.StopAgentRequest{AgentId: chat.agent}, actionKey(t)); err != nil {
				t.Fatal(err)
			}
			f.requireStops(t, chat, 1)
			f.apply(t, chat.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, chat.machine, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			if state := f.closingState(t, chat); state != "interrupted/stopped" {
				t.Fatal(state)
			}
			if n := len(f.agentCommands(t, chat, link.CommandPrompt)); asked && n > 1 || !asked && n != 0 {
				t.Fatalf("The stopped chat has %d requests.", n)
			}
		})
	}
}

// newClosingTeam makes a team lead that finished a turn.
func newClosingTeam(t *testing.T) (*workersFixture, *stallEvents, reportLead) {
	t.Helper()
	f := newWorkersFixture(t, 4)
	events := installStallWatch(t, f, mockStallWatch(nil))
	enableClosings(t, f.actionsFixture)
	team := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD)
	f.turnEnd(t, team, team.run, f.record(t, team.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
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

// placeNotices counts the messages that told a lead of a free place.
const placeNotices = `SELECT (SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND (text LIKE '%Its place is free.' OR text LIKE '%has a free place for an agent.' OR text LIKE '%was removed, so %'))
    + (SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1)`

// A worker that its lead stops files its report first and stops right after it. A second stop joins
// the first one. A lead that asked for the place on the full machine hears once that it is free, at
// whatever moment it asked, and not before the machine released it.
func TestStoppedWorkerReportsAndFreesItsPlace(t *testing.T) {
	t.Parallel()
	for _, asked := range []string{"", "before the report", "between the report and the end of the turn", "between the end of the turn and the stop", "between the stop and the release", "at every moment"} {
		for _, retired := range []bool{false, true} {
			t.Run(fmt.Sprintf("asked %s, retired %t", asked, retired), func(t *testing.T) {
				t.Parallel()
				f := newWorkersFixture(t, 2)
				enableClosings(t, f.actionsFixture)
				worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
				f.turnEnd(t, worker, worker.run, f.record(t, worker.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				lead := f.leadReport
				told := func(want int) {
					t.Helper()
					if n := storetest.Scalar[int](t, f.observer, placeNotices, lead.agent); n != want {
						t.Fatalf("The lead heard %d times that the place is free, want %d.", n, want)
					}
				}
				at := func(moment string) {
					t.Helper()
					told(0)
					if asked != moment && asked != "at every moment" {
						return
					}
					storetest.Exec(t, f.observer, "UPDATE agents SET state='working', active_turn=1 WHERE id=$1", lead.agent)
					_, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"})
					requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL)
					refusal := refusalOf(err)
					if refusal.MachineID != worker.machine {
						t.Fatalf("The refusal names machine %q.", refusal.MachineID)
					}
					f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
						return f.service.AwaitPlace(ctx, tx, refusal, lead.agent)
					})
					storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', active_turn=NULL WHERE id=$1", lead.agent)
				}
				for range 2 {
					f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
						if retired {
							return f.service.retireWorker(ctx, tx, worker.machine, lead.agent, worker.agent)
						}
						closing, err := f.service.CloseWorker(ctx, tx, worker.machine, lead.agent, worker.agent)
						if err == nil && !closing {
							t.Fatal("The worker does not file its report.")
						}
						return err
					})
				}
				f.requireStops(t, worker, 0)
				prompts := f.agentCommands(t, worker, link.CommandPrompt)
				if len(prompts) != 1 {
					t.Fatalf("%d requests", len(prompts))
				}
				at("before the report")
				if refusal := f.file(t, worker, prompts[0]); refusal != "" {
					t.Fatal(refusal)
				}
				at("between the report and the end of the turn")
				f.turnEnd(t, worker, worker.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				f.requireStops(t, worker, 1)
				at("between the end of the turn and the stop")
				// The agent is final, but the machine still holds its folder.
				f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.finishLeadState(ctx, tx, worker.agent, "stopped", "", false, true, 3, 0, "")
				})
				at("between the stop and the release")
				for range 2 {
					f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
						return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
					})
				}
				if asked == "" && retired {
					told(0)
				} else {
					told(1)
				}
			})
		}
	}
}

// The turn of a report ends in time also when its report was saved. The report stays. A message
// that joined the turn keeps the agent. What it does in that turn belongs to the request, and its
// next work owes its own report.
func TestFiledTurnEndsInTime(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	parent := f.idleLead(t, f.connected)
	filed := func(closes bool) (reportLead, uint64) {
		t.Helper()
		chat := f.writingChat(t, parent, "project_chat")
		f.worked(t, chat, 1)
		prompt := f.ask(t, chat, closes)
		if refusal := f.file(t, chat, prompt); refusal != "" {
			t.Fatal(refusal)
		}
		return chat, prompt.GetPrompt().GetTurn()
	}
	closing, _ := filed(true)
	staying, turn := filed(false)
	joined, joinedTurn := filed(true)
	f.joined(t, joined, joinedTurn)
	f.edited(t, joined, int(joinedTurn))
	for _, at := range []time.Duration{time.Minute, 6 * time.Minute, 48 * time.Hour} {
		if err := f.service.EndClosings(t.Context(), time.Now().Add(at)); err != nil {
			t.Fatal(err)
		}
		if at == time.Minute {
			f.requireStops(t, closing, 0)
			continue
		}
		f.requireStops(t, closing, 1)
		if cancels := f.agentCommands(t, staying, link.CommandCancelTurn); len(cancels) != 1 || cancels[0].GetCancelTurn().GetTurn() != turn {
			t.Fatalf("The turn of the open agent was not cancelled once: %v", cancels)
		}
		f.requireStops(t, joined, 0)
	}
	for _, chat := range []reportLead{closing, staying, joined} {
		if state := f.closingState(t, chat); state != "no_lesson/" {
			t.Fatalf("The saved report became %q.", state)
		}
	}
	f.turnEnd(t, joined, joined.run, joinedTurn, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireStops(t, joined, 0)
	if f.owes(t, joined) {
		t.Fatal("The answer in the turn of the request owes another report.")
	}
	f.worked(t, joined, f.message(t, joined))
	f.ask(t, joined, true)
}

// Who owes a report follows from the assignment, and for an agent without one from its own edits,
// commands and changes of the board. Nothing compares the checkout, so no change of somebody else
// counts, and a program that ends right after its command still leaves the interruption.
func TestWhoOwesAReport(t *testing.T) {
	t.Parallel()
	const execute, other, read = linkv1.ToolKind_TOOL_KIND_EXECUTE, linkv1.ToolKind_TOOL_KIND_OTHER, linkv1.ToolKind_TOOL_KIND_READ
	answer := func(f *workersFixture, t *testing.T, agent reportLead, turn int) {
		f.used(t, agent, turn, read, "Read parser.go")
		f.said(t, agent, turn, "The parser is from May.")
	}
	command := func(status linkv1.ToolStatus) func(f *workersFixture, t *testing.T, agent reportLead, turn int) {
		return func(f *workersFixture, t *testing.T, agent reportLead, turn int) {
			f.usedWith(t, agent, turn, execute, "make generate", status)
		}
	}
	completed := command(linkv1.ToolStatus_TOOL_STATUS_COMPLETED)
	tool := func(f *workersFixture, t *testing.T, agent reportLead, turn int) {
		f.used(t, agent, turn, other, "mcp__lgtm__submit_session_report")
		f.said(t, agent, turn, "The report was refused.")
	}
	// The agent chooses the title of a command, so no title hides one.
	titled := func(f *workersFixture, t *testing.T, agent reportLead, turn int) {
		f.used(t, agent, turn, execute, "make generate_submit_session_report_docs")
	}
	for _, test := range []struct {
		name string
		role webv1.AgentRole
		// lead is true for the project lead, and otherwise an agent without a role is a chat in the
		// checkout of that lead.
		lead, readOnly bool
		turn           func(f *workersFixture, t *testing.T, agent reportLead, turn int)
		owes           bool
	}{
		{name: "a reviewer that only answered", role: webv1.AgentRole_AGENT_ROLE_REVIEWER, turn: answer, owes: true},
		{name: "a builder that did nothing", role: webv1.AgentRole_AGENT_ROLE_BUILDER, turn: func(*workersFixture, *testing.T, reportLead, int) {}, owes: true},
		{name: "a team lead", role: webv1.AgentRole_AGENT_ROLE_TEAM_LEAD, turn: answer, owes: true},
		{name: "a project lead with an unfinished project", lead: true, turn: completed},
		{name: "a chat that only read", turn: answer},
		{name: "a chat that only called a tool of Studio", turn: tool},
		{name: "a chat that ran a command titled like the reporting tool", turn: titled, owes: true},
		{name: "a chat that ran a command", turn: completed, owes: true},
		{name: "a chat whose command failed", turn: command(linkv1.ToolStatus_TOOL_STATUS_FAILED), owes: true},
		{name: "a chat whose command never ran", turn: command(linkv1.ToolStatus_TOOL_STATUS_PENDING)},
		{name: "a read-only chat that ran a command", readOnly: true, turn: completed},
	} {
		for _, dies := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, dies %t", test.name, dies), func(t *testing.T) {
				t.Parallel()
				f := newWorkersFixture(t, 4)
				enableClosings(t, f.actionsFixture)
				neighbour := f.writingChat(t, f.leadReport, "project_chat")
				agent, turn := f.leadReport, 1
				switch {
				case test.role != 0:
					agent = stallWorker(t, f, test.role)
					turn = int(f.record(t, agent.agent).GetActiveTurn())
				case !test.lead:
					agent = f.writingChat(t, f.leadReport, "project_chat")
				}
				if test.readOnly {
					storetest.Exec(t, f.observer, "UPDATE agents SET permission_level=$2 WHERE id=$1", agent.agent, int32(webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY))
				}
				test.turn(f, t, agent, turn)
				if f.owes(t, neighbour) {
					t.Fatal("An agent owes a report for the command of its neighbour in the checkout.")
				}
				want := ""
				if dies {
					f.died(t, agent, turn)
					if test.owes {
						want = "interrupted/failed"
					}
				} else {
					f.turnEnd(t, agent, agent.run, uint64(turn), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				}
				if got := f.owes(t, agent); got != test.owes {
					t.Fatalf("The agent owes a report: %t, want %t.", got, test.owes)
				}
				if state := f.closingState(t, agent); state != want {
					t.Fatalf("The report is %q, want %q.", state, want)
				}
			})
		}
	}
}

// A refused start on another machine and its wait are one step. The refusal released the lock of
// that machine, so the last agent there may end before the wait is recorded. The lead hears once in
// every order.
func TestRefusedStartNeverMissesAFreePlace(t *testing.T) {
	t.Parallel()
	branch := "lgtm/shared-branch"
	for _, held := range []bool{false, true} {
		for _, first := range []string{"wait", "release", "removal"} {
			t.Run(fmt.Sprintf("branch %t, %s first", held, first), func(t *testing.T) {
				t.Parallel()
				limit := uint32(1)
				if held {
					limit = 8
				}
				f, worker, request := newRemoteWorker(t, limit, branch)
				lead := f.leadReport
				if held {
					request.Branch = &branch
				}
				_, err := f.start(t, request)
				kind := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL
				if held {
					kind = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_HELD
				}
				requireWorkerRefusal(t, err, kind)
				refusal := refusalOf(err)
				if refusal.MachineID != worker.machine || (refusal.HolderID == worker.agent) != held {
					t.Fatalf("The refusal names %q on %q.", refusal.HolderID, refusal.MachineID)
				}
				wait := func() {
					t.Helper()
					f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
						return f.service.AwaitPlace(ctx, tx, refusal, lead.agent)
					})
				}
				switch first {
				case "wait":
					wait()
					f.told(t, 0)
					f.release(t, worker)
				case "release":
					f.release(t, worker)
					wait()
				case "removal":
					f.removeMachine(t, worker.machine)
					wait()
				}
				f.told(t, 1)
				for range 2 {
					f.sweepAt(t, time.Now())
				}
				f.told(t, 1)
				if first == "removal" {
					return
				}
				if _, err := f.start(t, request); err != nil {
					t.Fatalf("The place is not free: %v", err)
				}
			})
		}
	}
}

// Also a higher limit, a lead that was away when the place became free, and the removal of the
// machine end the wait.
func TestEveryWaitEnds(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *workersFixture, reportLead){
		"a higher limit": func(t *testing.T, f *workersFixture, worker reportLead) {
			f.setLimit(t, worker.machine, 2)
		},
		"a lead that was away": func(t *testing.T, f *workersFixture, worker reportLead) {
			storetest.Exec(t, f.observer, "UPDATE agents SET state='failed', failure_reason='machine_restarted', active_turn=NULL WHERE id=$1", f.leadReport.agent)
			f.release(t, worker)
			f.sweepAt(t, time.Now())
			f.told(t, 0)
			storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', failure_reason=NULL WHERE id=$1", f.leadReport.agent)
		},
		"a removed machine": func(t *testing.T, f *workersFixture, worker reportLead) {
			f.removeMachine(t, worker.machine)
		},
		"a machine that was removed while the lead was away": func(t *testing.T, f *workersFixture, worker reportLead) {
			storetest.Exec(t, f.observer, "UPDATE agents SET state='failed', failure_reason='machine_restarted', active_turn=NULL WHERE id=$1", f.leadReport.agent)
			f.removeMachine(t, worker.machine)
			f.sweepAt(t, time.Now())
			f.told(t, 0)
			storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', failure_reason=NULL WHERE id=$1", f.leadReport.agent)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, worker, request := newRemoteWorker(t, 1, "")
			_, err := f.start(t, request)
			requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL)
			f.apply(t, f.leadReport.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.AwaitPlace(ctx, tx, refusalOf(err), f.leadReport.agent)
			})
			f.sweepAt(t, time.Now())
			f.told(t, 0)
			end(t, f, worker)
			for range 2 {
				f.sweepAt(t, time.Now())
				f.told(t, 1)
			}
		})
	}
}

// The removal of a machine settles the open request of its agent, before and after the report was
// saved. The next sweep then reaches the leads on the other machines.
func TestRemovalDuringARequest(t *testing.T) {
	t.Parallel()
	for _, saved := range []bool{false, true} {
		t.Run(fmt.Sprintf("saved %t", saved), func(t *testing.T) {
			t.Parallel()
			f, worker, request := newRemoteWorker(t, 1, "")
			f.turnEnd(t, worker, worker.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			prompt := f.ask(t, worker, true)
			if saved {
				if refusal := f.file(t, worker, prompt); refusal != "" {
					t.Fatal(refusal)
				}
			}
			_, err := f.start(t, request)
			requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL)
			f.apply(t, f.leadReport.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.AwaitPlace(ctx, tx, refusalOf(err), f.leadReport.agent)
			})
			storetest.Exec(t, f.observer, "UPDATE agents SET state='idle', active_turn=NULL WHERE id=$1", f.leadReport.agent)
			f.removeMachine(t, worker.machine)
			want := "missing/machine_removed"
			if saved {
				want = "no_lesson/"
			}
			for range 2 {
				f.sweepAt(t, time.Now().Add(48*time.Hour))
				if state := f.closingState(t, worker); state != want {
					t.Fatalf("The report is %q, want %q.", state, want)
				}
				f.told(t, 1)
				if queued := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1", f.leadReport.agent); queued != 0 {
					t.Fatal("The message to the lead was not delivered.")
				}
			}
			if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM session_closings WHERE deadline IS NOT NULL"); n != 0 {
				t.Fatalf("%d deadlines are left.", n)
			}
		})
	}
}

// The project of a lead can finish after the removal of its machine. The lead is listed once.
func TestDoneLeadOfARemovedMachine(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	move := newProjectStage(t, f, lead)
	f.removeMachine(t, lead.machine)
	move(true)
	for range 2 {
		if err := f.service.closeLeads(t.Context(), time.Now()); err != nil {
			t.Fatal(err)
		}
		if state := f.closingState(t, lead); state != "missing/machine_removed" {
			t.Fatal(state)
		}
	}
}

// One agent or machine that cannot be handled is logged and does not stop the rest of the sweep.
func TestSweepSurvivesOneFault(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 8)
	enableClosings(t, f.actionsFixture)
	machine := f.connectedMachine(t)
	leads := []reportLead{f.lead(t, f.connected, "starting", true), f.lead(t, f.connected, "starting", true), f.lead(t, machine, "starting", true), f.lead(t, machine, "starting", true)}
	slices.SortFunc(leads, func(a, b reportLead) int { return strings.Compare(a.agent, b.agent) })
	broken := leads[0].agent
	storetest.Exec(t, f.observer, "UPDATE agents SET created_at=clock_timestamp()-interval '1 hour' WHERE state='starting'")
	storetest.Exec(t, f.observer, `CREATE FUNCTION broken_agent() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'broken'; END $$`)
	storetest.Exec(t, f.observer, "CREATE TRIGGER broken_agent BEFORE UPDATE ON agents FOR EACH ROW WHEN (OLD.id = '"+broken+"') EXECUTE FUNCTION broken_agent()")
	// The request of an agent whose machine has no record can never be handled.
	lost := recordsID(t)
	storetest.Exec(t, f.observer, `INSERT INTO agents SELECT (jsonb_populate_record(a, jsonb_build_object('id', $2::text, 'machine_id', $3::text, 'project_id', $4::text, 'state', 'failed', 'failure_reason', 'machine_removed', 'failure_before_start', false, 'holds_folder', false, 'start_id', NULL))).* FROM agents a WHERE id=$1`,
		leads[1].agent, lost, recordsID(t), recordsID(t))
	storetest.Exec(t, f.observer, "INSERT INTO session_closings(id,agent_id,project_id,repository_id,state,ask_turn) VALUES('lost',$1,'','','asked',7)", lost)
	if err := f.service.Sweep(t.Context(), time.Now()); err == nil {
		t.Fatal("The sweep hides that a request could not be handled.")
	}
	for _, lead := range leads {
		want := "failed"
		if lead.agent == broken {
			want = "starting"
		}
		if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id=$1", lead.agent); state != want {
			t.Fatalf("The agent %s is %s, want %s.", lead.agent, state, want)
		}
	}
}

// An assignment that arrives while the agent answers a request gets a request of its own, before the
// agent stops. The answer never settles it, in whatever way the harness reports the tool call.
func TestLaterAssignmentGetsItsOwnRequest(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	enableClosings(t, f.actionsFixture)
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_REVIEWER)
	f.turnEnd(t, worker, worker.run, f.record(t, worker.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	first := f.ask(t, worker, true)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.Closings.Assigned(ctx, tx, worker.agent, "")
	})
	if refusal := f.file(t, worker, first); refusal != "" {
		t.Fatal(refusal)
	}
	f.turnEnd(t, worker, worker.run, first.GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireStops(t, worker, 0)
	prompts := f.agentCommands(t, worker, link.CommandPrompt)
	if len(prompts) != 2 || prompts[1].GetPrompt().GetClosingRequestId() == first.GetPrompt().GetClosingRequestId() {
		t.Fatalf("The later assignment has no request of its own: %v", prompts)
	}
	if refusal := f.file(t, worker, prompts[1]); refusal != "" {
		t.Fatal(refusal)
	}
	f.turnEnd(t, worker, worker.run, prompts[1].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireStops(t, worker, 1)
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(DISTINCT w.closing_id) FROM session_work w JOIN session_reports r ON r.id=w.closing_id WHERE w.agent_id=$1", worker.agent); n != 2 {
		t.Fatalf("The two assignments have %d reports.", n)
	}
}

// Every harness reports the call of the reporting tool in its own way. Codex reports it as a command.
// None of them makes another request, because the call belongs to the turn of the request.
func TestAnswerMakesNoOtherRequest(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	parent := f.idleLead(t, f.connected)
	for _, call := range []struct {
		kind  linkv1.ToolKind
		title string
	}{
		{linkv1.ToolKind_TOOL_KIND_OTHER, "mcp__lgtm__submit_session_report"},
		{linkv1.ToolKind_TOOL_KIND_EXECUTE, "mcp.lgtm.submit_session_report"},
		{linkv1.ToolKind_TOOL_KIND_EXECUTE, "submit_session_report"},
		{linkv1.ToolKind_TOOL_KIND_EDIT, "submit_session_report"},
	} {
		for _, status := range []linkv1.ToolStatus{linkv1.ToolStatus_TOOL_STATUS_COMPLETED, linkv1.ToolStatus_TOOL_STATUS_FAILED} {
			chat := f.writingChat(t, parent, "project_chat")
			f.worked(t, chat, 1)
			prompt := f.ask(t, chat, false)
			turn := prompt.GetPrompt().GetTurn()
			f.usedWith(t, chat, int(turn), call.kind, call.title, status)
			if refusal := f.file(t, chat, prompt); refusal != "" {
				t.Fatal(refusal)
			}
			f.usedWith(t, chat, int(turn), call.kind, call.title, status)
			f.turnEnd(t, chat, chat.run, turn, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			if f.owes(t, chat) {
				t.Fatalf("The answer %q with the kind %v owes another report.", call.title, call.kind)
			}
		}
	}
}

// newRemoteWorker starts one builder on a second machine with the limit. It returns the request of
// another builder there.
func newRemoteWorker(t *testing.T, limit uint32, branch string) (*workersFixture, reportLead, WorkerStart) {
	t.Helper()
	f := newWorkersFixture(t, 8)
	enableClosings(t, f.actionsFixture)
	target := f.connectedMachine(t)
	f.saveChoice(t, target)
	f.setLimit(t, target, limit)
	storetest.Exec(t, f.observer, "UPDATE link_connections SET agent_starts_received=true WHERE machine_id=$1", target)
	storetest.Exec(t, f.observer, "UPDATE projects SET new_agents_machine_id=$2 WHERE id=$1", f.leadReport.project, target)
	storetest.Exec(t, f.observer, `INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path)
SELECT $1, repository_id, $2, '/workspace/selected' FROM projects WHERE id = $3`, recordsID(t), target, f.leadReport.project)
	request := WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"}
	first := request
	if branch != "" {
		first.Branch = &branch
	}
	started, err := f.start(t, first)
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	if worker.machine = storetest.Scalar[string](t, f.observer, "SELECT machine_id FROM agents WHERE id=$1", worker.agent); worker.machine != target {
		t.Fatal("The builder is not on the second machine.")
	}
	f.apply(t, target, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, target, worker.started(worker.run))
	})
	return f, worker, request
}

// refusalOf returns the refusal of a start, or nil.
func refusalOf(err error) (refusal *WorkerRefusal) {
	errors.As(err, &refusal)
	return refusal
}

func (f *workersFixture) setLimit(t *testing.T, machine string, limit uint32) {
	t.Helper()
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyFacts(ctx, tx, machine, &linkv1.Facts{Os: "Linux", AgentLimit: limit})
	})
}

// release ends an agent, and its machine releases its folder.
func (f *workersFixture) release(t *testing.T, agent reportLead) {
	t.Helper()
	f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.finishLeadState(ctx, tx, agent.agent, "stopped", "", false, true, 1, 0, ""); err != nil {
			return err
		}
		return f.service.ApplyAgentEnded(ctx, tx, agent.machine, agent.ended(agent.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
}

// told checks how many messages told the lead that a place is free.
func (f *workersFixture) told(t *testing.T, want int) {
	t.Helper()
	if n := storetest.Scalar[int](t, f.observer, placeNotices, f.leadReport.agent); n != want {
		t.Fatalf("The lead heard %d times of a free place, want %d.", n, want)
	}
	if n := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM session_closing_waits WHERE lead_id=$1", f.leadReport.agent); n != 1-want {
		t.Fatalf("The lead has %d waits after %d messages.", n, want)
	}
}

// A repository agent has no phase that ends its work. It is asked once for one stretch of work, after
// it was quiet for a while, and never for an answer without work.
func TestRepositoryAgentReportsWhenItsWorkIsDone(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	lead := f.lead(t, f.connected, "working", true)
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", lead.project)
	sweep := func(after time.Duration, want int) *linkv1.Command {
		t.Helper()
		if err := f.service.closeLeads(t.Context(), time.Now().Add(after)); err != nil {
			t.Fatal(err)
		}
		prompts := f.agentCommands(t, lead, link.CommandPrompt)
		if len(prompts) != want {
			t.Fatalf("The repository agent has %d requests, want %d.", len(prompts), want)
		}
		if want == 0 {
			return nil
		}
		return prompts[want-1]
	}
	const quiet = repositoryQuiet + time.Minute
	message := func() int { t.Helper(); return f.message(t, lead) }
	answer := func(turn int) {
		t.Helper()
		f.used(t, lead, turn, linkv1.ToolKind_TOOL_KIND_READ, "Read parser.go")
		f.said(t, lead, turn, "The parser is from May.")
		f.turnEnd(t, lead, lead.run, uint64(turn), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	}
	answer(1)
	sweep(48*time.Hour, 0)

	f.edited(t, lead, message())
	sweep(quiet, 0)
	turn := storetest.Scalar[int64](t, f.observer, "SELECT active_turn FROM agents WHERE id=$1", lead.agent)
	f.turnEnd(t, lead, lead.run, uint64(turn), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	sweep(time.Minute, 0)
	// An answer in between belongs to the same stretch of work.
	answer(message())
	sweep(time.Minute, 0)
	// A question to the owner is no finished work, and neither is a worker that lives.
	storetest.Exec(t, f.observer, `INSERT INTO channels(id,project_id,kind,name) VALUES('channel',$1,3,'leads')`, lead.project)
	storetest.Exec(t, f.observer, `INSERT INTO posts(id,project_id,channel_id,sequence,author_agent_id,kind,text,to_agent_ids,to_owner,needs_reply,status)
VALUES('question',$1,'channel',1,$2,1,'Which one?','{}',true,true,2)`, lead.project, lead.agent)
	sweep(quiet, 0)
	storetest.Exec(t, f.observer, "UPDATE posts SET status=3, answered_at=clock_timestamp()")
	worker := f.seedIdleTestChat(t, lead, "project_chat", "idle")
	storetest.Exec(t, f.observer, "UPDATE agents SET role='builder', chat_id=NULL, task='Build it.' WHERE id=$1", worker.agent)
	sweep(quiet, 0)
	storetest.Exec(t, f.observer, "UPDATE agents SET state='stopped', holds_folder=false WHERE id=$1", worker.agent)

	prompt := sweep(quiet, 1)
	sweep(quiet, 1)
	if refusal := f.file(t, lead, prompt); refusal != "" {
		t.Fatal(refusal)
	}
	f.turnEnd(t, lead, lead.run, prompt.GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.requireStops(t, lead, 0)
	sweep(48*time.Hour, 1)
	answer(message())
	sweep(48*time.Hour, 1)
	next := message()
	f.edited(t, lead, next)
	f.turnEnd(t, lead, lead.run, uint64(next), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if again := sweep(quiet, 2); again.GetPrompt().GetClosingRequestId() == prompt.GetPrompt().GetClosingRequestId() {
		t.Fatal("Two stretches of work have one request.")
	}
}

// Only an agent that opened its session received the text of its profile. A start that failed, a report
// of another start and a repeated report count nothing, and the run counts once.
func TestOnlyAnOpenedSessionReceivesItsProfile(t *testing.T) {
	f := newWorkersFixture(t, 8)
	enableClosings(t, f.actionsFixture)
	request := WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude"}
	received := func(want int) string {
		t.Helper()
		const of = " FROM workflow_run_receipts WHERE profile_id='builder'"
		if n := storetest.Scalar[int](t, f.observer, "SELECT count(*)"+of); n != want {
			t.Fatalf("%d runs received the builder's profile, want %d.", n, want)
		}
		return storetest.Scalar[string](t, f.observer, "SELECT coalesce(max(received_at)::text, '')"+of)
	}
	begin := func() reportLead {
		t.Helper()
		started, err := f.start(t, request)
		if err != nil {
			t.Fatal(err)
		}
		return f.workerReport(t, started)
	}
	opened := func(worker reportLead) {
		t.Helper()
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			f.service.Workflows = workflow.NewService(f.db)
			return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
		})
		f.service.Workflows = nil
	}
	failed := begin()
	f.release(t, failed)
	received(0)
	worker := begin()
	other := worker
	other.start = recordsID(t)
	opened(other)
	received(0)
	opened(worker)
	at := received(1)
	opened(worker)
	opened(begin())
	if again := received(1); again != at {
		t.Fatalf("The run received its profile at %s, and later at %s.", at, again)
	}
}

// The server asks a finished agent for its report before it stops it. The end of that turn does not stop
// the agent, because the step that waited for its place can be gone by then. The next check decides.
func TestFinishedAgentIsDecidedAgainAfterItsReport(t *testing.T) {
	f, _, team := newClosingTeam(t)
	// The step of the agent is over, and a start of the same run waits for its place.
	storetest.Exec(t, f.observer, "UPDATE workflow_assignments SET step_id = 'do', attempt = 1 WHERE agent_id = $1", team.agent)
	storetest.Exec(t, f.observer, "INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, started_at) SELECT run_id, 'do', 1, 'done', assigned_at FROM workflow_assignments WHERE agent_id = $1", team.agent)
	run := storetest.Scalar[string](t, f.observer, "SELECT run_id FROM workflow_assignments WHERE agent_id = $1", team.agent)
	finished := func() {
		t.Helper()
		f.apply(t, team.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := f.service.StopFinished(ctx, tx, team.agent, run)
			return err
		})
	}
	finished()
	prompts := f.agentCommands(t, team, link.CommandPrompt)
	if len(prompts) != 1 || f.ownerStopped(t, team.agent) {
		t.Fatalf("The finished agent got %v, or it stopped before its report.", prompts)
	}
	finished()
	if refusal := f.file(t, team, prompts[0]); refusal != "" {
		t.Fatal(refusal)
	}
	f.turnEnd(t, team, team.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if f.ownerStopped(t, team.agent) {
		t.Fatal("The report stopped the agent without another decision.")
	}
	finished()
	if !f.ownerStopped(t, team.agent) || len(f.agentCommands(t, team, link.CommandPrompt)) != 1 {
		t.Fatal("The finished agent did not stop after its report.")
	}
}
