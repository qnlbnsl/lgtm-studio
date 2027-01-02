package agents

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The stall watch of stage 2, part 9, sprint D ("The stall watch" in
// docs/specs/2026-12-02-rest-of-the-website-design.md). The agent sweep runs it for each machine,
// in the write that holds the machine's lock, with the settings that the sweep read at its start.

const (
	// stallWakeWait is the time between the wake of a stalled agent and the notice to its lead,
	// when the agent stays silent.
	stallWakeWait = 10 * time.Minute
	// crashWindow is the time in which the restarts after a crash are counted.
	crashWindow = time.Hour

	usageTryMessage     = "LGTM Studio tries again after the usage limit. Continue the work where it stopped."
	crashRestartMessage = "The harness's process died, and LGTM Studio started it again on this conversation. " +
		"Commands and tool calls that were running then were stopped. Check their effects, then continue the work where it stopped."
)

// StallNotice is the notice of a worker that is working and has stored no output for the stall's
// time. The Agents part's stall watch notices the stall, once in each turn.
func StallNotice(who string, stall time.Duration) string {
	return who + " has written nothing for " + StallSpan(stall) + "."
}

// StallSpan writes the stall's time in whole minutes, or in seconds when it is shorter than a
// minute or not a whole number of minutes.
func StallSpan(stall time.Duration) string {
	if stall >= time.Minute && stall%time.Minute == 0 {
		minutes := int64(stall / time.Minute)
		if minutes == 1 {
			return "1 minute"
		}
		return strconv.FormatInt(minutes, 10) + " minutes"
	}
	seconds := max(int64(stall/time.Second), 1)
	if seconds == 1 {
		return "1 second"
	}
	return strconv.FormatInt(seconds, 10) + " seconds"
}

// StallEventKind is the kind of an event of the stall watch that the Teams part tells a lead.
type StallEventKind int

const (
	// StallLeadSilent is a team lead that stayed silent after its wake, or for the lead time
	// without a wake. LeadID is its project lead.
	StallLeadSilent StallEventKind = iota + 1
	// StallAssignedNotStarted is a task that its holder had not started when the assigned time
	// passed. AgentID is the holder, LeadID its lead, and TaskID the task.
	StallAssignedNotStarted
	// StallReplaced is a worker that the watch stopped after its stalls in a row. TaskID is the
	// task that returned to the queue, or empty.
	StallReplaced
	// StallTeamClosed is an idle team whose agents the watch stopped. AgentID is the team lead and
	// LeadID its project lead.
	StallTeamClosed
)

// StallEvent is one event of the stall watch, passed in the write of the sweep.
type StallEvent struct {
	Kind StallEventKind
	// MachineID runs the agent and its lead.
	MachineID string
	// AgentID is the agent that the event is about, and LeadID is the lead that hears of it.
	AgentID, LeadID string
	// TaskID is the task of the event, or empty.
	TaskID string
	// Silence is the time of the rule that the agent passed.
	Silence time.Duration
	// Stalls is the number of stalls in a row of a replaced worker.
	Stalls int
}

// RunPending reports whether one of the agents is waiting for a run or its result message. A run that only
// needs machines that are away brings no result.
type RunPending func(ctx context.Context, tx *store.Tx, agentIDs, away []string) (bool, error)

// StallHooks are the answers that the stall watch needs from other parts. The app wires them in,
// so that this package imports neither the Settings part nor the Board part.
type StallHooks struct {
	PendingRuns []RunPending
	// Watch reads the service's settings of the stall watch. Without it the sweep follows the rule
	// of sprint 7 alone: a worker that stays silent for Limits.Stall is told to its lead.
	Watch func(ctx context.Context, q machines.Querier) (*webv1.StallWatch, error)
	// Notice tells a lead of an event. Without it no such event is told.
	Notice func(ctx context.Context, tx *store.Tx, event StallEvent) error
	// Requeue returns the claimed task of a replaced worker to the queue, and returns its
	// identifier, or empty when the worker held none. Without it the task stays with the worker.
	Requeue func(ctx context.Context, tx *store.Tx, workerID string) (string, error)
}

// The hooks and the worker time of each service. The Service type predates the stall watch, so
// they are kept beside it, as the Board part keeps its wake function.
var (
	stallHookSets    sync.Map // *Service → StallHooks
	stallWorkerTimes sync.Map // *Service → time.Duration
)

// SetStallHooks installs the answers of the stall watch before the service starts serving.
func (s *Service) SetStallHooks(hooks StallHooks) {
	stallHookSets.Store(s, hooks)
}

func (s *Service) stallHooks() StallHooks {
	hooks, _ := stallHookSets.Load(s)
	installed, _ := hooks.(StallHooks)
	return installed
}

// stallRules are the settings of the stall watch as times and counts. A zero time or count turns
// its rule off.
type stallRules struct {
	on                     bool
	worker, lead, assigned time.Duration

	wakeWait      time.Duration
	replaceAfter  int
	usageWait     time.Duration
	usageTries    int
	crashRestarts int
	teamIdle      time.Duration
}

// readStallRules reads the settings of the stall watch. A test that shortens Limits.Stall shortens
// the worker time and the wait after a wake with it, so that it waits for no limit of the product.
func (s *Service) readStallRules(ctx context.Context, q machines.Querier) (stallRules, error) {
	hooks := s.stallHooks()
	if hooks.Watch == nil {
		return stallRules{on: true, worker: s.limits.Stall}, nil
	}
	watch, err := hooks.Watch(ctx, q)
	if err != nil {
		return stallRules{}, err
	}
	minutes := func(value uint32) time.Duration { return time.Duration(value) * time.Minute }
	rules := stallRules{
		on: watch.GetOn(), worker: minutes(watch.GetWorkerMinutes()), lead: minutes(watch.GetLeadMinutes()),
		assigned: minutes(watch.GetAssignedMinutes()), wakeWait: stallWakeWait,
		replaceAfter: int(watch.GetReplaceAfter()), usageWait: minutes(watch.GetUsageWaitMinutes()),
		usageTries: int(watch.GetUsageTries()), crashRestarts: int(watch.GetCrashRestarts()),
		teamIdle: minutes(watch.GetTeamIdleMinutes()),
	}
	if s.limits.Stall != workerStallAfter {
		rules.worker, rules.wakeWait = s.limits.Stall, s.limits.Stall
	}
	return rules, nil
}

// noteWorkerTime keeps the worker time of the current sweep for the text of a worker's notice.
func (s *Service) noteWorkerTime(rules stallRules) {
	if rules.worker > 0 {
		stallWorkerTimes.Store(s, rules.worker)
	}
}

// silenceThreshold is the shortest time of silence after which some agent stalls, or zero.
func (r stallRules) silenceThreshold() time.Duration {
	switch {
	case r.worker > 0 && r.lead > 0:
		return min(r.worker, r.lead)
	case r.worker > 0:
		return r.worker
	default:
		return r.lead
	}
}

// stallMachines returns the machines on which the stall watch may have something to do at the
// supplied time, or at the database's time when it is nil.
func (s *Service) stallMachines(ctx context.Context, tx *store.ReadTx, rules stallRules, now *time.Time) ([]string, error) {
	if !rules.on {
		// The messages that wait for an account's usage leave without the stall watch. Issue 134.
		rules = stallRules{}
	}
	// The arm names $1, the sweep's time, only to give the parameter its type.
	arms := []string{`
SELECT a.machine_id FROM agents a WHERE ($1::timestamptz IS NULL OR true) AND ` + usageWaitingAgents}
	args := []any{now}
	if s.WorkerBoard != nil {
		arms = append(arms, "\nSELECT a.machine_id"+unfiledWork)
		if s.requests.Supervised {
			arms = append(arms, "\nSELECT DISTINCT machine_id FROM work_recoveries", "\nSELECT DISTINCT machine_id FROM ("+recoveryWork+") candidates")
		}
	}
	if threshold := rules.silenceThreshold(); threshold > 0 {
		args = append(args, threshold.Microseconds())
		arms = append(arms, `
SELECT a.machine_id FROM agents a
WHERE a.state = 'working' AND a.active_turn IS NOT NULL AND a.chat_id IS NULL
    AND `+stallSince+` <= COALESCE($1::timestamptz, statement_timestamp()) - $`+strconv.Itoa(len(args))+`::bigint * interval '1 microsecond'
    AND NOT EXISTS (SELECT FROM agent_stalls st WHERE st.agent_id = a.id AND st.turn = a.active_turn
        AND (st.told_at IS NOT NULL OR (st.woken_at IS NOT NULL AND a.last_output_at > st.woken_at)))`)
	}
	if rules.usageWait > 0 {
		arms = append(arms, `
SELECT a.machine_id FROM agents a WHERE a.state = 'idle' AND `+UsageLimitedTurn+`
    AND NOT EXISTS (SELECT FROM agent_usage_waits w WHERE w.agent_id = a.id AND w.turn = a.last_turn)`)
	}
	// A queued crash still needs a delivery decision if the watch was turned
	// off or its restart window elapsed while the start gate was closed.
	arms = append(arms, `
SELECT a.machine_id FROM agents a WHERE `+crashCandidates("COALESCE($1::timestamptz, statement_timestamp())", rules.crashRestarts > 0))
	if rules.assigned > 0 {
		arms = append(arms, `
SELECT a.machine_id FROM tasks t JOIN agents a ON a.id = t.holder_agent_id
WHERE t.state = 'claimed' AND a.started_by_agent_id IS NOT NULL AND a.state IN ('starting', 'working', 'idle')
    AND EXISTS (SELECT FROM task_events ev WHERE ev.task_id = t.id AND ev.kind IN (3, 4)
        AND (a.last_output_at IS NULL OR a.last_output_at < ev.at)
        AND NOT EXISTS (SELECT FROM task_assignment_stalls s WHERE s.task_id = t.id AND s.event_number = ev.number))`)
	}
	if rules.teamIdle > 0 {
		arms = append(arms, `
SELECT a.machine_id FROM teams tm JOIN agents a ON a.id = tm.id
WHERE NOT tm.deleted AND a.state = 'idle'
`+protectImportTeam+`    AND NOT EXISTS (SELECT FROM team_idle_closes c WHERE c.team_lead_id = tm.id AND c.start_id = a.start_id)`)
	}
	if len(arms) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, strings.Join(arms, "\nUNION")+"\nORDER BY machine_id", args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// UsageLimitedTurn holds when the latest turn of the agent, aliased a, ended at a usage limit.
const UsageLimitedTurn = `EXISTS (SELECT FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
    AND i.kind = 'note' AND i.note_kind = 3)`

// A replacement releases the previous review assignment. Repair workers
// retain their branch receipt. Neither belongs to generic crash recovery.
const importReviewWorker = `((a.role = 'reviewer' AND EXISTS (SELECT 1 FROM projects origin
    WHERE origin.id = a.project_id AND origin.import_request_id IS NOT NULL AND origin.lead_agent_id = a.started_by_agent_id))
    OR (a.role = 'builder' AND EXISTS (SELECT 1 FROM import_repair_workers repair
    WHERE repair.project_id=a.project_id AND repair.worker_id=a.id)))`

const undecidedStart = `a.start_id IS NOT NULL AND NOT ` + importReviewWorker + ` AND NOT EXISTS (
    SELECT FROM agent_crash_restarts c WHERE c.agent_id = a.id AND c.failed_start_id = a.start_id)`

const restartedStart = `EXISTS (
    SELECT FROM agent_crash_restarts c WHERE c.agent_id = a.id AND c.resumed_start_id = a.start_id)`

func crashCutoff(at string) string {
	return at + " - " + strconv.FormatInt(crashWindow.Microseconds(), 10) + " * interval '1 microsecond'"
}

func recentCrash(at string) string {
	return "GREATEST(a.created_at, a.started_at, a.last_output_at) > " + crashCutoff(at)
}

func recentRestarts(at string) string {
	return `(SELECT count(*) FROM agent_crash_restarts c WHERE c.agent_id = a.id
        AND c.resumed_start_id IS NOT NULL AND c.at > ` + crashCutoff(at) + ")"
}

func crashCandidates(at string, enabled bool) string {
	condition := `a.run_id IS NOT NULL AND EXISTS (
        SELECT FROM agent_waiting_messages w JOIN thread_items t ON t.agent_id = w.agent_id AND t.number = w.item
        WHERE w.agent_id = a.id AND NOT (` + ownersOwnMessage + `))`
	if enabled {
		condition += " OR a.crash_capacity_start=a.start_id OR " + recentCrash(at)
	}
	return `a.state = 'failed' AND a.failure_reason = 'process_ended' AND NOT a.holds_folder
    AND a.resume_mark IS NULL AND NOT ` + projects.PausedAgent("a") + ` AND ` + undecidedStart + " AND (" + condition + ")"
}

// keepCrashMessages runs before the report clears the active turn. Only a
// governed restart on a saved session can rebind individually dispatched
// messages. The watch rechecks the budget and the assignment before resuming.
func (s *Service) keepCrashMessages(ctx context.Context, tx *store.Tx, agentID string, beforeStart bool) (bool, error) {
	if err := keepUnreadPrompt(ctx, tx, agentID); err != nil {
		return false, err
	}
	if s.commands == nil {
		return false, nil
	}
	rules, err := s.readStallRules(ctx, tx)
	if err != nil || !rules.on || rules.crashRestarts == 0 {
		return false, err
	}
	var start string
	err = tx.QueryRow(ctx, `
SELECT a.start_id FROM agents a WHERE a.id = $1 AND a.session_id IS NOT NULL AND NOT a.owner_harness_default
    AND NOT a.chat_retired
    AND `+undecidedStart+` AND `+recentCrash("statement_timestamp()")+`
    AND NOT ($2 AND `+restartedStart+`) AND `+recentRestarts("statement_timestamp()")+` < $3
    AND EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id)`,
		agentID, beforeStart, rules.crashRestarts).Scan(&start)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	previous, err := s.resumeSelection(ctx, tx, agentID, start, true)
	if errors.Is(err, errResumeSessionChanged) || previous.GetModelDiscrepancy() {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := s.retireWaitingMessages(ctx, tx, agentID, waitingRetirement{
		answers: true, otherMessages: true, keepOwnerStart: start,
	}); err != nil {
		return false, err
	}
	return true, settleExhaustedMessages(ctx, tx, agentID)
}

// watchStalls applies every rule of the stall watch to the agents of one machine. The caller's
// write holds the machine's lock, and the machine can receive commands.
func (s *Service) watchStalls(ctx context.Context, tx *store.Tx, machine machines.Machine, checkedAt time.Time, rules stallRules) error {
	if !machine.RunsAgents {
		return nil
	}
	if !rules.on {
		// Filing, waiting messages and crash queues are independent of the silence timers.
		rules = stallRules{}
	}
	type watch struct {
		name string
		do   func(*store.Tx) error
	}
	return sweepEach(ctx, tx, "stall watch", []watch{
		{"usage holds", func(tx *store.Tx) error { return s.releaseUsageHolds(ctx, tx, machine.ID) }},
		{"silent agents", func(tx *store.Tx) error { return s.watchSilence(ctx, tx, machine, checkedAt, rules) }},
		{"unfiled work", func(tx *store.Tx) error { return s.watchUnfiled(ctx, tx, machine.ID, checkedAt) }},
		{"assigned work", func(tx *store.Tx) error { return s.watchAssignedWork(ctx, tx, machine.ID, checkedAt, rules) }},
		{"usage limits", func(tx *store.Tx) error { return s.watchUsageLimits(ctx, tx, machine, checkedAt, rules) }},
		{"crashed programs", func(tx *store.Tx) error { return s.watchCrashes(ctx, tx, machine.ID, checkedAt, rules) }},
		{"idle teams", func(tx *store.Tx) error { return s.watchIdleTeams(ctx, tx, machine, checkedAt, rules) }},
	}, func(w watch) string { return w.name }, func(tx *store.Tx, w watch) error { return w.do(tx) })
}

// stallKind is how the watch treats a silent agent.
type stallKind int

const (
	stallOfWorker stallKind = iota + 1
	stallOfTeamLead
	stallOfProjectLead
)

type silentAgent struct {
	ID         string
	Turn       int64
	Role       string
	LeadID     *string
	Repository bool
	Since      time.Time
	LastOutput *time.Time
	Recorded   bool
	WokenAt    *time.Time
	ToldAt     *time.Time
}

// kind says how the watch treats the agent and the time of its rule, or zero when it is not
// watched: a worker by the worker time, and a team lead or a project lead by the lead time. The
// repository agent is not watched.
func (a silentAgent) kind(rules stallRules) (stallKind, time.Duration) {
	switch {
	case a.Role == "team_lead" && a.LeadID != nil:
		return stallOfTeamLead, rules.lead
	case a.Role == "lead" && !a.Repository:
		return stallOfProjectLead, rules.lead
	case a.Role != "lead" && a.Role != "team_lead" && a.LeadID != nil:
		return stallOfWorker, rules.worker
	}
	return 0, 0
}

// terminalDialogExemption keeps an interactive agent out of the silence watch while its program
// waits in a dialog: such an agent waits, and is not stalled (rule 19 of the interactive parity
// design of 2026-12-04). 5 is AGENT_TERMINAL_STATE_WAITING, which only an interactive start reports.
const terminalDialogExemption = "a.terminal_state = 5"

// watchSilence handles working agents whose output and recorded progress have stopped. A new stall wakes
// the agent once, or tells at once without a wake, and a woken agent that stays silent for the
// wait after the wake is told. A worker's stall in a row on the same work may replace it.
func (s *Service) watchSilence(ctx context.Context, tx *store.Tx, machine machines.Machine, checkedAt time.Time, rules stallRules) error {
	if rules.silenceThreshold() == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT a.id, a.active_turn, a.role, a.started_by_agent_id, coalesce(p.kind = 'repository', false), `+stallSince+`,
    a.last_output_at, st.agent_id IS NOT NULL, st.woken_at, st.told_at
FROM agents a
LEFT JOIN projects p ON p.id = a.project_id AND p.machine_id = a.machine_id
LEFT JOIN agent_stalls st ON st.agent_id = a.id AND st.turn = a.active_turn
WHERE a.machine_id = $1 AND NOT `+pausePending("a")+` AND a.state = 'working' AND a.active_turn IS NOT NULL AND a.chat_id IS NULL
    AND NOT (`+terminalDialogExemption+`)
ORDER BY a.id`, machine.ID)
	if err != nil {
		return err
	}
	agents, err := pgx.CollectRows(rows, pgx.RowToStructByPos[silentAgent])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "silent agent", agents, func(a silentAgent) string { return a.ID }, func(tx *store.Tx, agent silentAgent) error {
		kind, silence := agent.kind(rules)
		if kind == 0 || silence == 0 {
			return nil
		}
		switch {
		case !agent.Recorded:
			if agent.Since.After(checkedAt.Add(-silence)) {
				return nil
			}
			if err := s.newStall(ctx, tx, machine, agent, kind, silence, checkedAt, rules); err != nil {
				return err
			}
		case agent.WokenAt != nil && agent.ToldAt == nil:
			// Output after the wake ends the stall. Silence for the wait after it is told.
			if agent.LastOutput != nil && agent.LastOutput.After(*agent.WokenAt) {
				return nil
			}
			if agent.WokenAt.Add(rules.wakeWait).After(checkedAt) {
				return nil
			}
			// The agent can ask a question after the probe. Allow the full
			// wait after its answer without sending another probe.
			waiting, err := s.requestWaiting(ctx, tx, agent.ID, checkedAt.Add(-rules.wakeWait))
			if err != nil {
				return err
			}
			if waiting {
				return nil
			}
			if err := s.tellStall(ctx, tx, machine.ID, agent, kind, silence, checkedAt); err != nil {
				return err
			}
		}
		return nil
	})
}

// newStall records the first stall of an agent in its turn. A worker that waits for the owner's
// answer to a request is not stalled, and nothing is recorded, so the sweep looks at it again once
// it no longer waits. A request that closed within the time counts as a wait as well.
func (s *Service) newStall(ctx context.Context, tx *store.Tx, machine machines.Machine, agent silentAgent, kind stallKind, silence time.Duration, checkedAt time.Time, rules stallRules) error {
	waiting, err := s.requestWaiting(ctx, tx, agent.ID, checkedAt.Add(-silence))
	if err != nil || waiting {
		return err
	}
	var task *string
	if kind == stallOfWorker && rules.replaceAfter > 0 {
		if task, err = claimedTask(ctx, tx, agent.ID); err != nil {
			return err
		}
		streak, err := stallStreak(ctx, tx, agent.ID, agent.Turn, task, rules.replaceAfter)
		if err != nil {
			return err
		}
		if streak+1 >= rules.replaceAfter {
			return s.replaceWorker(ctx, tx, machine, agent, task, streak+1, checkedAt)
		}
	}
	if err := insertStall(ctx, tx, agent, task, checkedAt, nil); err != nil {
		return err
	}
	return s.tellStall(ctx, tx, machine.ID, agent, kind, silence, checkedAt)
}

func insertStall(ctx context.Context, tx *store.Tx, agent silentAgent, task *string, checkedAt time.Time, wokenAt *time.Time) error {
	_, err := tx.Exec(ctx, `
INSERT INTO agent_stalls (agent_id, turn, task_id, noticed_at, woken_at) VALUES ($1, $2, $3, $4, $5)`,
		agent.ID, agent.Turn, task, checkedAt, wokenAt)
	return err
}

// tellStall tells the lead of a stalled agent: a worker's lead through the notice of sprint 7, a
// team lead's project lead through the Teams part, and the owner of a project lead's stall. A
// project lead's stall is recorded for the owner and the agent's record changes; the contract has
// no field for it on the bell yet.
func (s *Service) tellStall(ctx context.Context, tx *store.Tx, machineID string, agent silentAgent, kind stallKind, silence time.Duration, checkedAt time.Time) error {
	if _, err := tx.Exec(ctx, `
UPDATE agent_stalls SET told_at = $3, told_owner = $4 WHERE agent_id = $1 AND turn = $2`,
		agent.ID, agent.Turn, checkedAt, kind == stallOfProjectLead); err != nil {
		return err
	}
	switch kind {
	case stallOfWorker:
		if _, err := tx.Exec(ctx, "UPDATE agents SET stalled_turn = $2 WHERE id = $1", agent.ID, agent.Turn); err != nil {
			return err
		}
		return s.workerChanged(ctx, tx, agent.ID, WorkerChange{Kind: WorkerStalled, Turn: agent.Turn})
	case stallOfTeamLead:
		notice := s.stallHooks().Notice
		if notice == nil {
			return nil
		}
		return notice(ctx, tx, StallEvent{Kind: StallLeadSilent, MachineID: machineID, AgentID: agent.ID, LeadID: *agent.LeadID, Silence: silence})
	default:
		return recordLeadReference(tx, false, "agents", "", agent.ID)
	}
}

// claimedTask returns the task that the worker holds as claimed, or nil.
func claimedTask(ctx context.Context, tx *store.Tx, workerID string) (*string, error) {
	var task string
	err := tx.QueryRow(ctx, "SELECT id FROM tasks WHERE holder_agent_id = $1 AND state = 'claimed'", workerID).Scan(&task)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &task, nil
}

// stallStreak counts the stalls in a row of the agent before the turn, on the same task: each
// earlier stall counts while it held the same task and no turn of the agent began between it and
// the next stall. It counts at most limit stalls.
func stallStreak(ctx context.Context, tx *store.Tx, agentID string, turn int64, task *string, limit int) (int, error) {
	rows, err := tx.Query(ctx, `
SELECT st.turn, st.task_id IS NOT DISTINCT FROM $3,
    (SELECT count(*) FROM thread_items i WHERE i.agent_id = st.agent_id AND i.number = i.turn AND i.number > st.turn AND i.number < $2)
FROM agent_stalls st WHERE st.agent_id = $1 AND st.turn < $2
ORDER BY st.turn DESC LIMIT $4`, agentID, turn, task, limit)
	if err != nil {
		return 0, err
	}
	type earlierStall struct {
		Turn     int64
		SameTask bool
		Turns    int64
	}
	earlier, err := pgx.CollectRows(rows, pgx.RowToStructByPos[earlierStall])
	if err != nil {
		return 0, err
	}
	// Turns counts the turns that began after each earlier stall and before the new one. The
	// stalls are in a row while only stalled turns began in between.
	streak := 0
	for i, stall := range earlier {
		if !stall.SameTask || stall.Turns != int64(i) {
			break
		}
		streak++
	}
	return streak, nil
}

// replaceWorker stops a worker after its stalls in a row, returns its task to the queue, and tells
// its lead.
func (s *Service) replaceWorker(ctx context.Context, tx *store.Tx, machine machines.Machine, agent silentAgent, task *string, stalls int, checkedAt time.Time) error {
	if _, err := tx.Exec(ctx, `
INSERT INTO agent_stalls (agent_id, turn, task_id, noticed_at, told_at, replaced) VALUES ($1, $2, $3, $4, $4, true)`,
		agent.ID, agent.Turn, task, checkedAt); err != nil {
		return err
	}
	if err := s.watchStop(ctx, tx, machine, agent.ID); err != nil {
		return err
	}
	hooks := s.stallHooks()
	var requeued string
	if hooks.Requeue != nil {
		var err error
		if requeued, err = hooks.Requeue(ctx, tx, agent.ID); err != nil {
			return err
		}
	}
	if hooks.Notice == nil {
		return nil
	}
	return hooks.Notice(ctx, tx, StallEvent{Kind: StallReplaced, MachineID: machine.ID, AgentID: agent.ID,
		LeadID: *agent.LeadID, TaskID: requeued, Stalls: stalls})
}

// watchStop stops an agent for the watch, as the owner's StopAgent and a lead's stop_worker do, so
// that it ends stopped. An agent that has ended already is left alone.
func (s *Service) watchStop(ctx context.Context, tx *store.Tx, machine machines.Machine, agentID string) error {
	target := actionLead{agentID: agentID}
	if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1",
		agentID).Scan(&target.startID, &target.state, &target.activeTurn); err != nil {
		return err
	}
	if err := s.stopAgent(ctx, tx, machine, target); err != nil && !errors.Is(err, errActionEnded) {
		return err
	}
	return nil
}

// watchAssignedWork tells the lead of each task of the machine that its holder got as an
// assignment or a claim and has not started on within the assigned time: the holder stored no
// output since. The lead hears of each assignment once.
func (s *Service) watchAssignedWork(ctx context.Context, tx *store.Tx, machineID string, checkedAt time.Time, rules stallRules) error {
	notice := s.stallHooks().Notice
	if rules.assigned == 0 || notice == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT t.id, e.number, a.id, a.started_by_agent_id
FROM tasks t
JOIN agents a ON a.id = t.holder_agent_id
JOIN LATERAL (
    SELECT ev.number, ev.at FROM task_events ev WHERE ev.task_id = t.id AND ev.kind IN ($4, $5)
    ORDER BY ev.number DESC LIMIT 1
) e ON true
WHERE a.machine_id = $1 AND NOT `+pausePending("a")+` AND t.state = 'claimed' AND a.started_by_agent_id IS NOT NULL
    AND a.state IN ('starting', 'working', 'idle')
    AND e.at <= $2::timestamptz - $3::bigint * interval '1 microsecond'
    AND (a.last_output_at IS NULL OR a.last_output_at < e.at)
    AND NOT EXISTS (SELECT FROM task_filing_reminders r WHERE r.task_id = t.id AND r.event_number = e.number)
    AND NOT EXISTS (SELECT FROM task_assignment_stalls s WHERE s.task_id = t.id AND s.event_number = e.number)
ORDER BY t.id`, machineID, checkedAt, rules.assigned.Microseconds(),
		int32(webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED), int32(webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED))
	if err != nil {
		return err
	}
	type unstarted struct {
		TaskID      string
		EventNumber int32
		HolderID    string
		LeadID      string
	}
	tasks, err := pgx.CollectRows(rows, pgx.RowToStructByPos[unstarted])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "assigned work", tasks, func(t unstarted) string { return t.TaskID }, func(tx *store.Tx, task unstarted) error {
		if s.WorkerBoard != nil && s.requests.Supervised {
			var sprint string
			if err := tx.QueryRow(ctx, "SELECT sprint_id FROM tasks WHERE id=$1", task.TaskID).Scan(&sprint); err != nil {
				return err
			}
			work := stalledWork{Kind: "task", Sprint: sprint, Task: task.TaskID, Worker: task.HolderID}
			if waits, err := s.waitsOnPurpose(ctx, tx, work, checkedAt); err != nil || waits {
				return err
			}
			if wait, err := s.recoveryWait(ctx, tx, work, checkedAt); err != nil || wait {
				return err
			}
		}
		waiting, err := s.requestWaiting(ctx, tx, task.HolderID, checkedAt.Add(-rules.assigned))
		if err != nil {
			return err
		}
		if waiting {
			return nil
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO task_assignment_stalls (task_id, event_number, told_at) VALUES ($1, $2, $3)`,
			task.TaskID, task.EventNumber, checkedAt); err != nil {
			return err
		}
		if err := notice(ctx, tx, StallEvent{Kind: StallAssignedNotStarted, MachineID: machineID, AgentID: task.HolderID,
			LeadID: task.LeadID, TaskID: task.TaskID, Silence: rules.assigned}); err != nil {
			return err
		}
		return nil
	})
}

// watchUsageLimits tries again each idle agent of the machine whose latest turn a usage limit
// ended, once the wait after that turn passed, with a turn of its own. After the last try, the
// agent is stopped. The tries count from the agent's last turn that no usage limit ended.
func (s *Service) watchUsageLimits(ctx context.Context, tx *store.Tx, machine machines.Machine, checkedAt time.Time, rules stallRules) error {
	if rules.usageWait == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
SELECT a.id, a.last_turn, coalesce(w.tries, 0), w.turn = a.last_turn
FROM agents a LEFT JOIN agent_usage_waits w ON w.agent_id = a.id
WHERE a.machine_id = $1 AND NOT `+pausePending("a")+` AND a.state = 'idle' AND `+UsageLimitedTurn+`
    AND (SELECT max(i.began_at) FROM thread_items i WHERE i.agent_id = a.id AND i.turn = a.last_turn
        AND i.kind = 'note' AND i.note_kind = 3) <= $2::timestamptz - $3::bigint * interval '1 microsecond'
ORDER BY a.id`, machine.ID, checkedAt, rules.usageWait.Microseconds())
	if err != nil {
		return err
	}
	type limited struct {
		ID      string
		Turn    int64
		Tries   int
		ActedOn *bool
	}
	agents, err := pgx.CollectRows(rows, pgx.RowToStructByPos[limited])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "usage limit", agents, func(a limited) string { return a.ID }, func(tx *store.Tx, agent limited) error {
		if agent.ActedOn != nil && *agent.ActedOn {
			return nil
		}
		// An agent that hit the limit in the turn of its closing report has no work to go on with.
		if _, hidden, err := s.closingTurn(ctx, tx, agent.ID, agent.Turn); err != nil {
			return err
		} else if hidden {
			return nil
		}
		givenUp := agent.Tries >= rules.usageTries
		if givenUp {
			// The failure comes to the owner; the contract has no field for it on the bell yet, so
			// the stop and the record of the given-up tries are what the owner sees.
			if err := s.watchStop(ctx, tx, machine, agent.ID); err != nil {
				return err
			}
		} else {
			_, err := s.deliverProbe(ctx, tx, machine.ID, agent.ID,
				MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}, usageTryMessage)
			if noticeWaits(err) {
				return nil
			}
			if err != nil {
				return err
			}
			// A try that begins a turn reads as begun once the machine's receipt says that the agent
			// took it (settleOwnTurnMessage).
			agent.Tries++
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_usage_waits (agent_id, turn, tries, given_up, at) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (agent_id) DO UPDATE SET turn = EXCLUDED.turn, tries = EXCLUDED.tries, given_up = EXCLUDED.given_up, at = EXCLUDED.at`,
			agent.ID, agent.Turn, agent.Tries, givenUp, checkedAt); err != nil {
			return err
		}
		return nil
	})
}

// watchCrashes resumes each agent of the machine that failed because its harness process died, at
// most the allowed restarts in one hour. A restart's start that fails before it starts ends the
// restarts, and so does a refused resume.
func (s *Service) watchCrashes(ctx context.Context, tx *store.Tx, machineID string, checkedAt time.Time, rules stallRules) error {
	enabled := rules.crashRestarts > 0 && s.commands != nil
	rows, err := tx.Query(ctx, `
SELECT a.id, a.start_id, a.failure_before_start AND `+restartedStart+`,
    `+recentRestarts("$2::timestamptz")+`, `+recentCrash("$2::timestamptz")+`,
    a.session_id IS NOT NULL AND NOT a.owner_harness_default, a.last_turn,
    a.crash_capacity_start IS NOT DISTINCT FROM a.start_id
FROM agents a
WHERE a.machine_id = $1 AND `+crashCandidates("$2::timestamptz", enabled)+`
ORDER BY a.role <> 'lead', a.id`, machineID, checkedAt)
	if err != nil {
		return err
	}
	type crashed struct {
		ID, StartID        string
		RestartFailed      bool
		Recent             int64
		InWindow           bool
		SavedSession       bool
		LastTurn           int64
		WaitingForCapacity bool
	}
	agents, err := pgx.CollectRows(rows, pgx.RowToStructByPos[crashed])
	if err != nil {
		return err
	}
	gateClosed := false
	return sweepEach(ctx, tx, "crashed program", agents, func(a crashed) string { return a.ID }, func(tx *store.Tx, agent crashed) error {
		if s.WorkerBoard != nil && s.requests.Supervised {
			// Recovery alone owns an unstarted claim. Crash recovery may
			// continue a saved session only if that work can still run.
			var sprint, task string
			var before, stopped bool
			err := tx.QueryRow(ctx, `SELECT coalesce(
 (SELECT t.sprint_id FROM tasks t WHERE t.holder_agent_id=a.id AND t.state='claimed' LIMIT 1),''),
 coalesce((SELECT t.id FROM tasks t WHERE t.holder_agent_id=a.id AND t.state='claimed' LIMIT 1),''),a.failure_before_start, a.owner_stopped_start IS NOT DISTINCT FROM a.start_id
 FROM agents a WHERE a.id=$1`, agent.ID).Scan(&sprint, &task, &before, &stopped)
			if err != nil || stopped || sprint != "" && before {
				return err
			}
			if sprint != "" {
				work := stalledWork{Sprint: sprint, Task: task, Worker: agent.ID}
				if waits, err := s.waitsOnPurpose(ctx, tx, work, checkedAt); err != nil || waits {
					return err
				}
				if wait, err := s.recoveryWait(ctx, tx, work, checkedAt); err != nil || wait {
					return err
				}
			}
		}
		// A saved session may have disappeared since the crash report. The owner's messages wait for
		// the next start in every case. What Studio or another agent sent is given up.
		canRestart := enabled && agent.InWindow
		canCarry := canRestart && agent.SavedSession && s.modelPolicy != nil
		if !canCarry {
			if err := withholdWaitingMessages(ctx, tx, agent.ID, false); err != nil {
				return err
			}
		}
		if !canRestart {
			// The original crash was already reported. Explain once why
			// an automatic attempt delayed by capacity no longer waits.
			if enabled && agent.WaitingForCapacity {
				if _, err := tx.Exec(ctx, "UPDATE agents SET crash_capacity_start=NULL WHERE id=$1", agent.ID); err != nil {
					return err
				}
				return s.noteNotStarted(ctx, tx, agent.ID, agent.LastTurn, &WorkerRefusal{Sentence: "The restart window closed while the agent was waiting for machine capacity. Resume it manually."})
			}
			return nil
		}
		var resumed *string
		if !agent.RestartFailed && agent.Recent < int64(rules.crashRestarts) {
			if gateClosed {
				return nil
			}
			// A savepoint keeps a refusal that comes after a write from leaving any part of it.
			if _, err := tx.Exec(ctx, "SAVEPOINT crash_restart"); err != nil {
				return err
			}
			_, err := s.resumeLocked(ctx, tx, machineID, agent.ID, resumeRequest{crash: true})
			switch {
			case err == nil:
				if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT crash_restart"); err != nil {
					return err
				}
				var start string
				if err := tx.QueryRow(ctx, "SELECT start_id FROM agents WHERE id = $1", agent.ID).Scan(&start); err != nil {
					return err
				}
				resumed = &start
			case errors.Is(err, errChatCapacity):
				// A different role might still fit, so keep sweeping.
				if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT crash_restart"); err != nil {
					return err
				}
				if agent.WaitingForCapacity {
					return nil
				}
				_, err := tx.Exec(ctx, "UPDATE agents SET crash_capacity_start=start_id WHERE id=$1", agent.ID)
				return err
			case errors.Is(err, errResumeNotReady):
				// Defer further starts, but still settle expired and exhausted queues.
				if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT crash_restart"); err != nil {
					return err
				}
				gateClosed = true
				return nil
			case failsAlone(ctx, err):
				if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT crash_restart"); err != nil {
					return err
				}
				// A later sweep tries again when the check of the sign-in is on its way (issue 2577).
				if !errors.Is(err, errActionNoAgent) {
					if waits, err := s.waitsForSignInCheck(ctx, tx, machineID, agent.ID, err, false); err != nil {
						return err
					} else if waits {
						return nil
					}
					if err := s.noteNotStarted(ctx, tx, agent.ID, agent.LastTurn, err); err != nil {
						return err
					}
				}
			default:
				return err
			}
		}
		if resumed == nil && canCarry {
			// Settle after rolling back a refusal, so the receipts survive it.
			if err := withholdWaitingMessages(ctx, tx, agent.ID, false); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_crash_restarts (agent_id, failed_start_id, at, resumed_start_id) VALUES ($1, $2, $3, $4)`,
			agent.ID, agent.StartID, checkedAt, resumed); err != nil {
			return err
		}
		return nil
	})
}

// protectImportTeam keeps the team until the import sprint ends, and any team whose work waits on purpose.
const protectImportTeam = `    AND NOT EXISTS (SELECT FROM work_waits ww WHERE ww.sprint_id = ANY(tm.sprint_ids))
    AND NOT EXISTS (SELECT FROM sprints sp JOIN projects project ON project.id=sp.project_id
        WHERE sp.id=ANY(tm.sprint_ids) AND sp.project_id=tm.project_id AND sp.phase_id <> 'done'
        AND project.import_request_id IS NOT NULL AND NOT project.deleted AND NOT project.archived)
`

// teamWorkClosed is shared by the idle watch and the finished status of a team.
const teamWorkClosed = protectImportTeam + `
    AND NOT EXISTS (SELECT 1 FROM agents w WHERE w.started_by_agent_id = tm.id AND (w.state NOT IN ('idle', 'stopped', 'failed') OR w.resume_mark IS NOT NULL))
    AND NOT EXISTS (SELECT 1 FROM workflow_queued_starts q WHERE q.lead_agent_id=tm.id AND q.state='waiting')
    AND NOT EXISTS (SELECT 1 FROM tasks t WHERE t.sprint_id = ANY (tm.sprint_ids) AND t.state NOT IN ('done', 'dropped'))
    AND NOT EXISTS (SELECT 1 FROM agents m WHERE (m.id = tm.id OR m.started_by_agent_id = tm.id) AND m.state = 'idle' AND (
        m.handoff_mode IS NOT NULL OR m.sign_in_renewal IS NOT NULL OR EXISTS (SELECT 1 FROM agent_waiting_messages q WHERE q.agent_id = m.id)
        OR EXISTS (SELECT 1 FROM agent_waiting_notices n WHERE n.lead_id = m.id)))
`

const noOpenTeamPost = ` AND NOT EXISTS (SELECT 1 FROM posts p JOIN agents a ON a.id=p.author_agent_id
     WHERE (a.id=tm.id OR a.started_by_agent_id=tm.id) AND p.status=2 AND NOT p.purged)`

// A team waiting on an answer or an asynchronous job still has open work.
func (s *Service) teamWaits(ctx context.Context, tx *store.Tx, ids []string) (bool, error) {
	waits, err := s.waitsOf(ctx, tx, ids, ids)
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		if len(waits[id]) > 0 {
			return true, nil
		}
	}
	return s.recoveryRunsPending(ctx, tx, ids)
}

// watchIdleTeams closes each team of the machine whose lead and living workers have all been idle
// for the idle time, whose sprints have no open task, and none of whose idle agents
// has a message or a notice that waits, for example for its account's reset (issue 134): its
// agents stop, workers first, and its branch stays. The project lead hears of it. A team lead's start is closed once.
func (s *Service) watchIdleTeams(ctx context.Context, tx *store.Tx, machine machines.Machine, checkedAt time.Time, rules stallRules) error {
	if rules.teamIdle == 0 {
		return nil
	}
	eligible := `
FROM teams tm JOIN agents l ON l.id = tm.id
WHERE l.machine_id = $1 AND NOT ` + pausePending("l") + ` AND NOT tm.deleted AND l.state = 'idle' AND l.started_by_agent_id IS NOT NULL
    AND l.start_id IS NOT NULL
` + teamWorkClosed + `    AND NOT EXISTS (SELECT FROM team_idle_closes c WHERE c.team_lead_id = tm.id AND c.start_id = l.start_id)
    AND (SELECT max(GREATEST(m.started_at, m.last_output_at,
            (SELECT max(coalesce(i.turn_opened_at, i.began_at)) FROM thread_items i WHERE i.agent_id = m.id)))
        FROM agents m WHERE (m.id = tm.id OR m.started_by_agent_id = tm.id) AND m.state = 'idle')
        <= $2::timestamptz - $3::bigint * interval '1 microsecond'`
	if s.WorkerBoard != nil {
		eligible += noOpenTeamPost
	}
	rows, err := tx.Query(ctx, `
SELECT tm.id, l.start_id, l.started_by_agent_id, ARRAY(
    SELECT DISTINCT w.machine_id FROM agents w JOIN machines m ON m.id = w.machine_id WHERE w.started_by_agent_id = tm.id
        AND w.machine_id <> $1 ORDER BY w.machine_id)
`+eligible+" ORDER BY tm.id", machine.ID, checkedAt, rules.teamIdle.Microseconds())
	if err != nil {
		return err
	}
	type idleTeam struct {
		LeadID, StartID, ProjectLeadID string
		RemoteMachines                 []string
	}
	teams, err := pgx.CollectRows(rows, pgx.RowToStructByPos[idleTeam])
	if err != nil {
		return err
	}
	return sweepEach(ctx, tx, "idle team", teams, func(t idleTeam) string { return t.LeadID }, func(tx *store.Tx, team idleTeam) error {
		waits := false
		on := map[string]machines.Machine{machine.ID: machine}
		for _, id := range team.RemoteMachines {
			remote, err := s.registry.TryLock(ctx, tx, id)
			if errors.Is(err, machines.ErrNoMachine) {
				continue
			}
			if err != nil {
				return err
			}
			on[id] = remote
		}
		if len(team.RemoteMachines) > 0 {
			// A worker on another machine can take a turn until the sweep holds that machine.
			var stillIdle bool
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT "+eligible+" AND tm.id = $4)",
				machine.ID, checkedAt, rules.teamIdle.Microseconds(), team.LeadID).Scan(&stillIdle)
			if err != nil {
				return err
			}
			if !stillIdle {
				return nil
			}
		}
		rows, err := tx.Query(ctx, "SELECT id, machine_id FROM agents WHERE started_by_agent_id = $1 AND state = 'idle' ORDER BY id", team.LeadID)
		if err != nil {
			return err
		}
		type idleAgent struct{ ID, MachineID string }
		workers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[idleAgent])
		if err != nil {
			return err
		}
		members := append(workers, idleAgent{ID: team.LeadID, MachineID: machine.ID})
		ids := make([]string, 0, len(members))
		for _, member := range members {
			ids = append(ids, member.ID)
		}
		// A queued drawing list can outlive the turn that submitted it.
		if pending, err := s.teamWaits(ctx, tx, ids); err != nil || pending {
			return err
		}
		// Each agent files the closing report that it owes and stops after that turn. The lead comes
		// last, so that the team stays idle for the next sweep while a worker cannot be asked yet.
		for _, agent := range members {
			if waits = tx.Changes() >= sweepChanges; waits {
				break
			}
			if on[agent.MachineID].ID != "" {
				step, err := s.settleSession(ctx, tx, agent.MachineID, agent.ID, true)
				if err != nil {
					return err
				}
				if waits = step == closingLater; waits {
					break
				}
				if step == closingAsked {
					continue
				}
			}
			if err := s.watchStop(ctx, tx, on[agent.MachineID], agent.ID); err != nil {
				return err
			}
		}
		if waits {
			return nil
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO team_idle_closes (team_lead_id, start_id, closed_at) VALUES ($1, $2, $3)`, team.LeadID, team.StartID, checkedAt); err != nil {
			return err
		}
		if notice := s.stallHooks().Notice; notice != nil {
			if err := notice(ctx, tx, StallEvent{Kind: StallTeamClosed, MachineID: machine.ID, AgentID: team.LeadID,
				LeadID: team.ProjectLeadID, Silence: rules.teamIdle}); err != nil {
				return err
			}
		}
		return nil
	})
}
