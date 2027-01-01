package agents

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The stall watch of stage 2, part 9, sprint D. Each case installs the settings that it needs and
// drives the sweep with a controlled clock, so that no case waits for a limit of the product.

// mockStallWatch returns the mock's values of Settings → Stall watch, changed by change.
func mockStallWatch(change func(*webv1.StallWatch)) *webv1.StallWatch {
	watch := &webv1.StallWatch{
		On: true, WorkerMinutes: 10, LeadMinutes: 20, AssignedMinutes: 5, WakeOnce: true, ReplaceAfter: 3,
		UsageWaitMinutes: 5, UsageTries: 12, CrashRestarts: 1, TeamIdleMinutes: 60,
	}
	if change != nil {
		change(watch)
	}
	return watch
}

// stallEvents records the events of the stall watch that the Teams part would tell.
type stallEvents struct {
	mu       sync.Mutex
	events   []StallEvent
	requeued []string
}

func (e *stallEvents) of(kind StallEventKind) []StallEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	var found []StallEvent
	for _, event := range e.events {
		if event.Kind == kind {
			found = append(found, event)
		}
	}
	return found
}

// installStallWatch adds the Board's tables, which the sweep reads, installs the settings, and
// records the events and the returned tasks.
func installStallWatch(t *testing.T, f *workersFixture, watch *webv1.StallWatch) *stallEvents {
	t.Helper()
	migrateBoard(t, f)
	events := new(stallEvents)
	f.service.SetStallHooks(StallHooks{
		Watch: func(context.Context, machines.Querier) (*webv1.StallWatch, error) { return watch, nil },
		Notice: func(_ context.Context, _ *store.Tx, event StallEvent) error {
			events.mu.Lock()
			defer events.mu.Unlock()
			events.events = append(events.events, event)
			return nil
		},
		Requeue: func(_ context.Context, _ *store.Tx, workerID string) (string, error) {
			events.mu.Lock()
			defer events.mu.Unlock()
			events.requeued = append(events.requeued, workerID)
			return "", nil
		},
	})
	return events
}

// stallWorker starts a builder of the fixture's lead, reports its start, and ends the lead's turn,
// so that the lead is idle and the builder works on its first turn.
func stallWorker(t *testing.T, f *workersFixture, role webv1.AgentRole) reportLead {
	t.Helper()
	lead := f.leadReport
	started, err := f.start(t, WorkerStart{LeadID: lead.agent, Role: role, Task: workerTestTask, Harness: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	worker := f.workerReport(t, started)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, worker.machine, worker.started(worker.run))
	})
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	return worker
}

func (f *workersFixture) sweepAt(t *testing.T, at time.Time) {
	t.Helper()
	if err := f.service.Sweep(t.Context(), at); err != nil {
		t.Fatalf("The sweep at %s failed: %v", at, err)
	}
}

func (f *workersFixture) ownerStopped(t *testing.T, agentID string) bool {
	t.Helper()
	return storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents i JOIN agents a ON a.id = i.agent_id AND a.start_id = i.start_id
    WHERE i.agent_id = $1 AND i.owner_requested_by IS NOT NULL)`, agentID)
}

func TestStallWatchReportsOnceWithoutProbing(t *testing.T) {
	t.Parallel()
	for _, on := range []bool{true, false} {
		t.Run(map[bool]string{true: "On", false: "Off"}[on], func(t *testing.T) {
			t.Parallel()
			f := newWorkersFixture(t, 4)
			installStallWatch(t, f, mockStallWatch(func(w *webv1.StallWatch) { w.On = on }))
			lead := f.leadReport
			f.service.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change WorkerChange) error {
				if change.Kind != WorkerStalled {
					return nil
				}
				return f.service.SendNotice(ctx, tx, change.MachineID, change.LeadID, change.LeadID, "notice: stalled")
			})
			worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
			wakes := func() int64 {
				return storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND origin = 'lgtm_studio' AND text = $2`,
					worker.agent, "You have written nothing for 10 minutes. Say what you are doing.")
			}
			notices := func() int64 {
				return storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND origin = 'notice' AND origin_agent_id = $2`, lead.agent, lead.agent)
			}
			now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

			f.sweepAt(t, now.Add(9*time.Minute))
			if wakes() != 0 || notices() != 0 {
				t.Fatal("The sweep acted on a worker before the worker time passed.")
			}
			f.sweepAt(t, now.Add(11*time.Minute))
			if !on {
				f.sweepAt(t, now.Add(60*time.Minute))
				if wakes() != 0 || notices() != 0 {
					t.Fatalf("With the stall watch off, the worker got %d wakes and its lead %d notices.", wakes(), notices())
				}
				return
			}
			if wakes() != 0 || notices() != 1 {
				t.Fatal("The stall should reach only the lead.")
			}
			f.sweepAt(t, now.Add(45*time.Minute))
			if wakes() != 0 || notices() != 1 {
				t.Fatal("The worker was woken again or its lead told twice in one turn.")
			}
		})
	}
}

// TestStallWatchSkipsATerminalDialog covers rule 19 of the interactive parity design of 2026-12-04:
// an agent whose program waits in a dialog of its terminal is not stalled, however long the dialog
// stays open, and the silence counts again once the program works.
func TestStallWatchSkipsATerminalDialog(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
	stalls := func() int64 {
		return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_stalls WHERE agent_id = $1 AND told_at IS NOT NULL AND woken_at IS NULL", worker.agent)
	}
	report := func(state linkv1.AgentTerminalState) {
		t.Helper()
		f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET terminal_state = $2 WHERE id = $1", worker.agent, int32(state))
			return err
		})
	}
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING)
	f.sweepAt(t, now.Add(11*time.Minute))
	f.sweepAt(t, now.Add(45*time.Minute))
	if stalls() != 0 {
		t.Fatal("The sweep called an agent stalled while its program waited in a dialog.")
	}
	report(linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING)
	f.sweepAt(t, now.Add(46*time.Minute))
	if stalls() != 1 {
		t.Fatalf("The silent agent got %d stalls after its dialog closed, want 1.", stalls())
	}
}

// TestStallWatchReplacesWorker covers rule "A replacement": the second stall in a row with
// replacement at 2 stops the worker, returns its task and tells the lead.
func TestStallWatchReplacesWorker(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	events := installStallWatch(t, f, mockStallWatch(func(w *webv1.StallWatch) { w.WakeOnce, w.ReplaceAfter = false, 2 }))
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

	f.sweepAt(t, now.Add(11*time.Minute))
	if f.ownerStopped(t, worker.agent) || len(events.of(StallReplaced)) != 0 {
		t.Fatal("The first stall replaced the worker.")
	}
	first := f.record(t, worker.agent).GetActiveTurn()
	f.turnEnd(t, worker, worker.run, first, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := f.service.DeliverMessage(ctx, tx, worker.machine, worker.agent,
			MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER}, "Carry on with the parser.")
		return err
	})
	if f.record(t, worker.agent).GetActiveTurn() <= first {
		t.Fatal("The message did not begin the worker's second turn.")
	}

	f.sweepAt(t, now.Add(22*time.Minute))
	if !f.ownerStopped(t, worker.agent) {
		t.Fatal("The second stall in a row did not stop the worker.")
	}
	replaced := events.of(StallReplaced)
	if len(replaced) != 1 || replaced[0].AgentID != worker.agent || replaced[0].LeadID != f.leadReport.agent || replaced[0].Stalls != 2 {
		t.Fatalf("The lead heard %+v, want one replacement of the worker after 2 stalls.", replaced)
	}
	if len(events.requeued) != 1 || events.requeued[0] != worker.agent {
		t.Fatalf("The tasks of %v were returned, want the replaced worker's.", events.requeued)
	}
}

// TestStallWatchTriesAfterUsageLimit covers rule "A wait after a usage limit": the agent is tried
// again after the wait, and stops after the last try.
func TestStallWatchTriesAfterUsageLimit(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(func(w *webv1.StallWatch) { w.UsageWaitMinutes, w.UsageTries = 5, 1 }))
	lead := f.leadReport
	f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

	f.sweepAt(t, now.Add(4*time.Minute))
	if f.record(t, lead.agent).GetState() != webv1.AgentState_AGENT_STATE_IDLE {
		t.Fatal("The agent was tried again before the wait passed.")
	}
	f.sweepAt(t, now.Add(6*time.Minute))
	record := f.record(t, lead.agent)
	if record.GetState() != webv1.AgentState_AGENT_STATE_WORKING || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND turn = $2 AND origin = 'lgtm_studio' AND text = $3)`,
		lead.agent, int64(record.GetActiveTurn()), usageTryMessage) {
		t.Fatal("The agent was not tried again with a turn of its own after the wait.")
	}
	if f.ownerStopped(t, lead.agent) {
		t.Fatal("The agent was stopped before its last try.")
	}
	f.turnEnd(t, lead, lead.run, record.GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT)
	f.sweepAt(t, now.Add(12*time.Minute))
	if !f.ownerStopped(t, lead.agent) {
		t.Fatal("The agent was not stopped after its last try.")
	}
}

// TestStallWatchRestartsAfterCrash covers rule "Restarts after a crash": a harness process that
// dies is resumed once with one restart, and not a second time within the hour.
func TestStallWatchRestartsAfterCrash(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, worker.ended(worker.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	if f.record(t, worker.agent).GetState() != webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatal("The worker whose process died did not fail.")
	}
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

	f.sweepAt(t, now.Add(time.Minute))
	if f.record(t, worker.agent).GetState() != webv1.AgentState_AGENT_STATE_STARTING {
		t.Fatal("The worker whose process died was not resumed.")
	}
	if start := f.lastStart(t); start.GetAgentId() != worker.agent || start.GetGoal() != crashRestartMessage {
		t.Fatalf("The restart opened with %q, want the message of a crash.", start.GetGoal())
	}
	again := worker
	again.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", worker.agent)
	again.run = recordsID(t)
	f.apply(t, worker.machine, func(ctx context.Context, tx *store.Tx) error {
		if err := f.service.ApplyAgentStarted(ctx, tx, worker.machine, again.started(again.run)); err != nil {
			return err
		}
		return f.service.ApplyAgentEnded(ctx, tx, worker.machine, again.ended(again.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	f.sweepAt(t, now.Add(2*time.Minute))
	if f.record(t, worker.agent).GetState() != webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatal("The worker was restarted a second time within the hour with one restart allowed.")
	}
}

// TestStallWatchAssignedWorkAndIdleTeams covers rules "Assigned work stalls" and "An idle team is
// closed", over the tables of the Board part.
func TestStallWatchAssignedWorkAndIdleTeams(t *testing.T) {
	t.Parallel()
	t.Run("AssignedWork", func(t *testing.T) {
		t.Parallel()
		f := newWorkersFixture(t, 4)
		events := installStallWatch(t, f, mockStallWatch(nil))
		worker := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_BUILDER)
		task := stallTask(t, f, worker.agent)
		now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

		f.sweepAt(t, now.Add(4*time.Minute))
		if len(events.of(StallAssignedNotStarted)) != 0 {
			t.Fatal("The lead heard of assigned work before the assigned time passed.")
		}
		f.sweepAt(t, now.Add(6*time.Minute))
		f.sweepAt(t, now.Add(8*time.Minute))
		assigned := events.of(StallAssignedNotStarted)
		if len(assigned) != 1 || assigned[0].TaskID != task || assigned[0].AgentID != worker.agent || assigned[0].LeadID != f.leadReport.agent {
			t.Fatalf("The lead heard %+v, want one notice of the unstarted task.", assigned)
		}
	})
	t.Run("IdleTeam", func(t *testing.T) {
		t.Parallel()
		f := newWorkersFixture(t, 4)
		events := installStallWatch(t, f, mockStallWatch(nil))
		teamLead := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD)
		f.turnEnd(t, teamLead, teamLead.run, f.record(t, teamLead.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.apply(t, teamLead.machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
INSERT INTO teams (id, project_id, number, name, sprint_ids) VALUES ($1, $2, 1, 'Team 1', '{}')`, teamLead.agent, teamLead.project)
			return err
		})
		now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")

		f.sweepAt(t, now.Add(59*time.Minute))
		if f.ownerStopped(t, teamLead.agent) {
			t.Fatal("The team was closed before its idle time passed.")
		}
		hooks := f.service.stallHooks()
		waiting := true
		hooks.PendingRuns = []RunPending{func(_ context.Context, _ *store.Tx, agents, _ []string) (bool, error) {
			return waiting && slices.Contains(agents, teamLead.agent), nil
		}}
		f.service.SetStallHooks(hooks)
		f.sweepAt(t, now.Add(61*time.Minute))
		if f.ownerStopped(t, teamLead.agent) {
			t.Fatal("The team was closed while the lead waited for a result.")
		}
		waiting = false
		f.sweepAt(t, now.Add(62*time.Minute))
		if !f.ownerStopped(t, teamLead.agent) {
			t.Fatal("The idle team's lead was not stopped after the idle time.")
		}
		closed := events.of(StallTeamClosed)
		if len(closed) != 1 || closed[0].AgentID != teamLead.agent || closed[0].LeadID != f.leadReport.agent {
			t.Fatalf("The project lead heard %+v, want one notice of the closed team.", closed)
		}
	})
}

// migrateBoard adds the tables of the Board part, which the sweep reads for tasks and teams.
func migrateBoard(t *testing.T, f *workersFixture) {
	t.Helper()
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		Migrations(), workflow.Migrations(), board.Migrations()); err != nil {
		t.Fatalf("The fixture could not add the Board's schema: %v", err)
	}
}

// stallTask stores a sprint and a task that the lead assigned to the worker now, as the Board part
// would, and returns the task's identifier.
func stallTask(t *testing.T, f *workersFixture, workerID string) string {
	t.Helper()
	lead := f.leadReport
	sprint, task := recordsID(t), recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256)
VALUES ($1, $2, $3, 1, 'Sprint 1', 'Parse the input.', 2, 'build', 2, 1, '{}', '', decode(repeat('00', 32), 'hex'))`,
			sprint, lead.project, lead.repository); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO tasks (id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity,
    state, holder_agent_id, added_by_owner, last_event_number)
VALUES ($1, $2, $3, 1, 'Build the parser', 'Build it.', 1, '{}', '{}', '', 1, 'claimed', $4, false, 1)`,
			task, lead.project, sprint, workerID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO task_events (task_id, number, kind, agent_id, by_owner) VALUES ($1, 1, $2, $3, false)`,
			task, int32(webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED), workerID)
		return err
	})
	return task
}

func TestImportCollectionKeepsIdleTeam(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	team := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_TEAM_LEAD)
	f.turnEnd(t, team, team.run, f.record(t, team.agent).GetActiveTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	id := recordsID(t)
	f.apply(t, team.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='request' WHERE id=$1", team.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints (id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256)
VALUES ($1,$2,$3,1,'Submit','Collect.',2,'collect',2,1,'{}','',decode(repeat('00',32),'hex'))`, id, team.project, f.leadReport.repository); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO teams (id,project_id,number,name,sprint_ids) VALUES ($1,$2,1,'Team',ARRAY[$3::text])`, team.agent, team.project, id)
		return err
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	// Exercise the final eligibility check even when another agent caused the sweep.
	f.apply(t, team.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.watchIdleTeams(ctx, tx, machines.Machine{ID: team.machine}, now.Add(61*time.Minute), stallRules{teamIdle: time.Hour})
	})
	f.sweepAt(t, now.Add(61*time.Minute))
	if f.ownerStopped(t, team.agent) {
		t.Fatal("ended the import team before its submission")
	}
}

// A completed start can still generate a late crash. Only the import
// coordinator may retry these workers against the frozen assignment.
func TestCandidateReviewerCrashStaysWithImport(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	installStallWatch(t, f, mockStallWatch(nil))
	reviewer := stallWorker(t, f, webv1.AgentRole_AGENT_ROLE_REVIEWER)
	f.apply(t, reviewer.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE projects SET import_request_id='request' WHERE id=$1", reviewer.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_candidate_reviews(project_id,commit_id,input_key,scope_revision,manifest) VALUES($1,'tip','input','scope','manifest')", reviewer.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO import_review_workers(project_id,assignment_id,manifest,area,worker_id) VALUES($1,'flow','manifest','integration',$2)", reviewer.project, reviewer.agent); err != nil {
			return err
		}
		return f.service.ApplyAgentEnded(ctx, tx, reviewer.machine, reviewer.ended(reviewer.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	now := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
	inQueue := func() bool {
		return storetest.Scalar[bool](t, f.observer, "SELECT EXISTS(SELECT 1 FROM agents a WHERE a.id=$1 AND "+crashCandidates("statement_timestamp()", true)+")", reviewer.agent)
	}
	if inQueue() {
		t.Fatal("the generic crash queue claimed a candidate reviewer")
	}
	// The coordinator releases the old assignment when starting a replacement.
	storetest.Exec(t, f.observer, "DELETE FROM import_review_workers WHERE worker_id=$1", reviewer.agent)
	if inQueue() {
		t.Fatal("the generic crash queue reclaimed a replaced reviewer")
	}
	f.sweepAt(t, now.Add(time.Minute))
	if got := f.record(t, reviewer.agent).GetState(); got != webv1.AgentState_AGENT_STATE_FAILED {
		t.Fatalf("the crash watch restarted the import reviewer: %v", got)
	}
}
