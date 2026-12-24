package agents

import (
	"context"
	"fmt"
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

func (f *actionsFixture) edited(t *testing.T, agent reportLead, turn int) {
	t.Helper()
	f.used(t, agent, turn, linkv1.ToolKind_TOOL_KIND_EDIT, "Edit")
}

// used gives a turn one finished tool call, as the machine reports it.
func (f *actionsFixture) used(t *testing.T, agent reportLead, turn int, kind linkv1.ToolKind, title string) {
	t.Helper()
	f.output(t, agent, turn, &linkv1.ThreadOutput{Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS, Part: &linkv1.ThreadOutput_Tool{Tool: &linkv1.OutputTool{
		Title: title, Revision: 1, Status: linkv1.ToolStatus_TOOL_STATUS_COMPLETED, Kind: kind}}})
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
	storetest.Exec(t, f.observer, "UPDATE agents SET chat_idle_since=$2, last_output_at=NULL WHERE id=$1", promoted.agent, cutoff)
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
				worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
				enableClosings(t, f.actionsFixture)
				f.worked(t, worker, int(f.record(t, worker.agent).GetActiveTurn()))
				lead := f.leadReport
				told := func(want int) {
					t.Helper()
					if n := storetest.Scalar[int](t, f.observer, `SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND text LIKE '%has ended. Its place is free.'`, lead.agent); n != want {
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
					refusal := err.(*WorkerRefusal)
					if refusal.MachineID != worker.machine {
						t.Fatalf("The refusal names machine %q.", refusal.MachineID)
					}
					f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
						return f.service.Closings.AwaitAnyPlace(ctx, tx, refusal.MachineID, lead.agent)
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
// that joined the turn keeps the agent, and its work owes its own report.
func TestFiledTurnEndsInTime(t *testing.T) {
	t.Parallel()
	f := newClosingFixture(t)
	parent := f.idleLead(t, f.connected)
	filed := func(closes bool) (reportLead, uint64) {
		t.Helper()
		chat := f.seedIdleTestChat(t, parent, "project_chat", "working")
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
	f.ask(t, joined, true)
}

// Only verified work owes a report. The kind of a tool call alone is no work, and a call of the
// reporting tool never is.
func TestVerifiedWorkOwesAReport(t *testing.T) {
	t.Parallel()
	const execute, other, read = linkv1.ToolKind_TOOL_KIND_EXECUTE, linkv1.ToolKind_TOOL_KIND_OTHER, linkv1.ToolKind_TOOL_KIND_READ
	report := func(f *workersFixture, agent reportLead, turn int) {
		f.used(t, agent, turn, other, "mcp__lgtm__submit_session_report")
		f.said(t, agent, turn, "The report was refused.")
	}
	for _, test := range []struct {
		name string
		role webv1.AgentRole
		// shared is true for a chat in the checkout of its lead, while that lead works, and lead turns
		// the two around.
		shared  bool
		lead    bool
		changed bool
		outcome linkv1.TurnOutcome
		turn    func(f *workersFixture, agent reportLead, turn int)
		owes    bool
	}{
		{name: "a clean verdict of a read-only reviewer", role: webv1.AgentRole_AGENT_ROLE_REVIEWER, owes: true, turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, read, "Read parser.go")
			f.said(t, agent, turn, "The change is clean.")
		}},
		{name: "a reviewer that was interrupted", role: webv1.AgentRole_AGENT_ROLE_REVIEWER, outcome: linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED, turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, read, "Read parser.go")
			f.said(t, agent, turn, "I begin with the parser.")
		}},
		{name: "a reviewer that only called the reporting tool", role: webv1.AgentRole_AGENT_ROLE_REVIEWER, turn: report},
		{name: "a chat that only called the reporting tool", turn: report, changed: true},
		{name: "a question that needed a command", turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, execute, "git log")
			f.used(t, agent, turn, read, "Read parser.go")
			f.said(t, agent, turn, "The parser is from May.")
		}},
		{name: "a command that changed the checkout", changed: true, owes: true, turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, execute, "make generate")
		}},
		{name: "a change of the lead during a command", shared: true, changed: true, turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, execute, "git log")
		}},
		{name: "a change of a chat during a command of its lead", shared: true, lead: true, changed: true, turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, execute, "git log")
		}},
		{name: "a change of somebody else", changed: true, turn: func(f *workersFixture, agent reportLead, turn int) {
			f.used(t, agent, turn, read, "Read parser.go")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newWorkersFixture(t, 4)
			enableClosings(t, f.actionsFixture)
			var agent reportLead
			turn := 1
			if test.role != 0 {
				agent = stallWorker(t, f, test.role)
				turn = int(f.record(t, agent.agent).GetActiveTurn())
			} else {
				agent = f.seedIdleTestChat(t, f.leadReport, "project_chat", "working")
				if !test.shared {
					f.turnEnd(t, f.leadReport, f.leadReport.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				}
				if test.lead {
					agent = f.leadReport
				}
			}
			test.turn(f, agent, turn)
			outcome := max(test.outcome, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.apply(t, agent.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyTurnEnded(ctx, tx, agent.machine, &linkv1.TurnEnded{
					AgentId: agent.agent, StartId: agent.start, RunId: agent.run, Turn: uint64(turn), Outcome: outcome, CheckoutChanged: test.changed})
			})
			if got := f.owes(t, agent); got != test.owes {
				t.Fatalf("The agent owes a report: %t, want %t.", got, test.owes)
			}
		})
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
	message := func() int {
		t.Helper()
		storetest.Exec(t, f.observer, `
WITH next AS (UPDATE agents SET last_item_number=last_item_number+1, last_turn=last_item_number+1, active_turn=last_item_number+1, state='working',
    thread_revision=thread_revision+1 WHERE id=$1 RETURNING last_item_number, thread_revision)
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, delivery)
SELECT $1, last_item_number, last_item_number, clock_timestamp(), thread_revision, 'user', 'Next.', 'owner', 'sent' FROM next`, lead.agent)
		return storetest.Scalar[int](t, f.observer, "SELECT active_turn::int FROM agents WHERE id=$1", lead.agent)
	}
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
