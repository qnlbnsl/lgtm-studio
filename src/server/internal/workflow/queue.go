package workflow

import (
	"cmp"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// QueuedStart is a start that waits for a place.
type QueuedStart struct {
	ID, RunID, MachineID, LeadID, Place string
	// Work is what the agent will do. Two starts for the same work are one.
	Work string
	// Request is the tool request of a lead's start. It is empty for a step that the server runs.
	Request []byte
	Reason  string
	At      time.Time
	// Failure is why a first start that is refused now failed. It is not stored.
	Failure string
}

// firstWork is the work of the project's lead, whose first start waits. Its request is a StartAgent.
const firstWork = "first"

// First reports whether the start is the first one of a project.
func (q QueuedStart) First() bool { return q.Work == firstWork }

func stepWork(stepID string, attempt int) string {
	return "step:" + stepID + ":" + strconv.Itoa(attempt)
}

// StepOf returns the step and the attempt of a start that the server runs itself.
func (q QueuedStart) StepOf() (step string, attempt int, ok bool) {
	rest, ok := strings.CutPrefix(q.Work, "step:")
	if !ok {
		return "", 0, false
	}
	step, number, _ := strings.Cut(rest, ":")
	attempt, err := strconv.Atoi(number)
	return step, attempt, err == nil
}

// Enqueue stores a start that waits. A start for work that already waits returns that start.
func (s *Service) Enqueue(ctx context.Context, tx *store.Tx, q QueuedStart) (id, reason string, err error) {
	if err := lockRun(ctx, tx, q.RunID); err != nil {
		return "", "", err
	}
	err = tx.QueryRow(ctx, "SELECT id, reason FROM workflow_queued_starts WHERE run_id = $1 AND work = $2 AND state = 'waiting'", q.RunID, q.Work).Scan(&id, &reason)
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return id, reason, err
	}
	if id, err = store.NewID(); err != nil {
		return "", "", err
	}
	if q.Request == nil {
		q.Request = []byte{}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO workflow_queued_starts (id, run_id, machine_id, lead_agent_id, place, work, request, state, reason, queued_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'waiting', $8, $9)`, id, q.RunID, q.MachineID, q.LeadID, q.Place, q.Work, q.Request, q.Reason, s.now()); err != nil {
		return "", "", err
	}
	return id, q.Reason, s.recordRun(ctx, tx, q.RunID)
}

// EnqueueFirst stores the first start of a project, whose lead has the first place of the run already.
// The start is a marshaled StartAgent.
func (s *Service) EnqueueFirst(ctx context.Context, tx *store.Tx, projectID, leadID, machineID string, start []byte, reason string) error {
	a, err := lockedAssignment(ctx, tx, leadID)
	if err != nil {
		return err
	}
	if err := a.Current(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'queued' WHERE run_id = $1 AND agent_id = $2 AND state = 'working'", a.RunID, leadID); err != nil {
		return err
	}
	if err := s.release(ctx, tx, a.RunID); err != nil {
		return err
	}
	_, _, err = s.Enqueue(ctx, tx, QueuedStart{RunID: a.RunID, MachineID: machineID, LeadID: leadID, Place: a.PlaceID, Work: firstWork, Request: start, Reason: reason})
	return err
}

func (s *Service) recordRun(ctx context.Context, tx *store.Tx, runID string) error {
	var projectID string
	if err := tx.QueryRow(ctx, "SELECT project_id FROM workflow_runs WHERE id = $1", runID).Scan(&projectID); err != nil {
		return err
	}
	return record(tx, projectID)
}

// Waiting returns every start of a run that waits, oldest first. An empty run returns those of all
// runs without their requests, which StillWaiting reads for the one start that is tried.
func Waiting(ctx context.Context, q RowsQuerier, runID string) ([]QueuedStart, error) {
	rows, err := q.Query(ctx, `
SELECT id, run_id, machine_id, lead_agent_id, place, work, CASE WHEN $1 = '' THEN NULL ELSE request END, reason, queued_at FROM workflow_queued_starts
WHERE state = 'waiting' AND ($1 = '' OR run_id = $1) ORDER BY queued_at, id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []QueuedStart
	for rows.Next() {
		var w QueuedStart
		if err := rows.Scan(&w.ID, &w.RunID, &w.MachineID, &w.LeadID, &w.Place, &w.Work, &w.Request, &w.Reason, &w.At); err != nil {
			return nil, err
		}
		list = append(list, w)
	}
	return list, rows.Err()
}

// StillWaiting locks a waiting start for the write that starts it, reads its request, and reports
// whether it waits.
func StillWaiting(ctx context.Context, tx *store.Tx, w *QueuedStart) (bool, error) {
	if err := lockRun(ctx, tx, w.RunID); err != nil {
		return false, err
	}
	var state string
	err := tx.QueryRow(ctx, "SELECT state, request, reason FROM workflow_queued_starts WHERE id = $1 FOR UPDATE", w.ID).Scan(&state, &w.Request, &w.Reason)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return state == "waiting", err
}

// KeepWaiting stores why a start still waits. It records a change only when the reason changed.
func (s *Service) KeepWaiting(ctx context.Context, tx *store.Tx, w QueuedStart, reason string) error {
	if reason == w.Reason {
		return nil
	}
	if _, err := tx.Exec(ctx, "UPDATE workflow_queued_starts SET reason = $2 WHERE id = $1 AND state = 'waiting'", w.ID, reason); err != nil {
		return err
	}
	return s.recordRun(ctx, tx, w.RunID)
}

// EndWaiting ends a waiting start: it began with an agent, or it was refused or cancelled. A step
// whose start was refused is blocked.
func (s *Service) EndWaiting(ctx context.Context, tx *store.Tx, w QueuedStart, state, reason, agentID string) error {
	if _, err := tx.Exec(ctx, "UPDATE workflow_queued_starts SET state = $2, reason = $3, agent_id = $4, ended_at = $5 WHERE id = $1 AND state = 'waiting'",
		w.ID, state, reason, agentID, s.now()); err != nil {
		return err
	}
	stepState := "working"
	if state != "started" {
		stepState = "blocked"
	}
	if w.First() {
		// The project's lead is the agent of the first step from the beginning.
		if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = $3, result = $4 WHERE run_id = $1 AND agent_id = $2 AND state = 'queued'",
			w.RunID, w.LeadID, stepState, reason); err != nil {
			return err
		}
		if state == "started" {
			if err := s.takePlaces(ctx, tx, w.RunID, w.Place, w.LeadID, false); err != nil {
				return err
			}
		} else if s.FirstCancelled != nil {
			if err := s.FirstCancelled(ctx, tx, w.LeadID, w.Failure, reason); err != nil {
				return err
			}
		}
	}
	if step, attempt, ok := w.StepOf(); ok {
		if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = $4, agent_id = $5, result = $6 WHERE run_id = $1 AND step_id = $2 AND attempt = $3 AND state IN ('queued', 'blocked')",
			w.RunID, step, attempt, stepState, agentID, reason); err != nil {
			return err
		}
	}
	return s.recordRun(ctx, tx, w.RunID)
}

// StepStart is what the server needs to start the agent of a step.
type StepStart struct {
	Name, Message string
	// Subject is the model assignment of the agent whose result the step reviews, or empty.
	Subject string
	// Branch holds the work that the step goes on from: the earlier attempt of the step, or the step
	// before it. It is empty when neither has a branch.
	Branch string
	// BranchAgent is the agent whose machine has that branch.
	BranchAgent string
}

// PrepareStep returns the first message of the agent of a waiting step.
func PrepareStep(ctx context.Context, q RowsQuerier, w QueuedStart) (StepStart, error) {
	id, _, _ := w.StepOf()
	r, found, err := readRun(ctx, q, w.RunID)
	if err != nil {
		return StepStart{}, err
	}
	step := Step(r.workflow, id)
	if !found || step == nil {
		return StepStart{}, notAssigned("The step is not in the run's workflow.")
	}
	var refusal *Refusal
	if err := r.placeStarts(ctx, q, w.Place); errors.As(err, &refusal) {
		return StepStart{}, notAssigned("The step " + step.GetName() + " cannot begin. " + refusal.Sentence)
	} else if err != nil {
		return StepStart{}, err
	}
	start := StepStart{Name: step.GetName()}
	if start.Message, err = stepMessage(ctx, q, r, step); err != nil {
		return start, err
	}
	from, err := stepBranch(ctx, q, r, step)
	start.Branch, start.BranchAgent = from.name, from.agent
	if err != nil || kindOfWorker(Place(r.workflow, w.Place)) != webv1.AgentRole_AGENT_ROLE_REVIEWER {
		return start, err
	}
	// The model of a reviewer depends on the model of the agent whose work it reads.
	subjects, err := agentsBefore(ctx, q, r, step.GetAfter())
	if err != nil {
		return start, err
	}
	for _, agent := range subjects {
		err := q.QueryRow(ctx, "SELECT id FROM model_policy_assignments WHERE agent_id = $1 AND task_id = '' ORDER BY created_at DESC, id DESC LIMIT 1",
			agent).Scan(&start.Subject)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return start, err
		}
	}
	return start, nil
}

// agentsBefore returns the agents whose results a step reads that follows the given steps. The result of a
// started workflow is the work of its last steps, and the first step of such a workflow reads what the
// step above follows. The owner's decision passes on what it accepted.
func agentsBefore(ctx context.Context, q RowsQuerier, r run, after []string) ([]string, error) {
	if len(after) == 0 {
		if r.parentRun == "" {
			return nil, nil
		}
		parent, _, err := readRun(ctx, q, r.parentRun)
		if err != nil {
			return nil, err
		}
		return agentsBefore(ctx, q, parent, Step(parent.workflow, r.parentStep).GetAfter())
	}
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return nil, err
	}
	var list []string
	for _, id := range after {
		step, more := Step(r.workflow, id), []string{attempts[id].agent}
		switch {
		case step.GetWorkflow() != "":
			c, _, err := childAt(ctx, q, r.id, id, attempts[id].number)
			if err != nil {
				return nil, err
			}
			var last []string
			for _, step := range lastSteps(c.workflow) {
				last = append(last, step.GetId())
			}
			if more, err = agentsBefore(ctx, q, c, last); err != nil {
				return nil, err
			}
		case step.GetAgent() == "":
			if more, err = agentsBefore(ctx, q, r, step.GetAfter()); err != nil {
				return nil, err
			}
		}
		list = append(list, more...)
	}
	return list, nil
}

// branch is a branch with work of a run, and the agent whose checkout has it. Only the machine of that agent
// has the branch.
type branch struct{ name, agent string }

// stepBranch returns the branch that the agent of a step starts from: its own earlier one, or that of a
// step whose result the workflow gives it. Without one it is the branch that the step above the run starts from.
func stepBranch(ctx context.Context, q RowsQuerier, r run, step *webv1.WorkflowStep) (branch, error) {
	branches, err := stepBranches(ctx, q, r)
	if err != nil || branches[step.GetId()].name != "" {
		return branches[step.GetId()], err
	}
	// A step that decides has no branch, so the search goes on to the steps before it.
	for before, seen := step.GetAfter(), map[string]bool{}; len(before) > 0; {
		var earlier []string
		for _, id := range before {
			if branches[id].name != "" && givesResult(r.workflow, Step(r.workflow, id), step) {
				return branches[id], nil
			}
			if !seen[id] {
				seen[id] = true
				earlier = append(earlier, Step(r.workflow, id).GetAfter()...)
			}
		}
		before = earlier
	}
	if r.parentRun == "" {
		return branch{}, nil
	}
	parent, _, err := readRun(ctx, q, r.parentRun)
	if err != nil {
		return branch{}, err
	}
	return stepBranch(ctx, q, parent, Step(parent.workflow, r.parentStep))
}

// InPrivateFolder is true for the agent a that works in an empty folder of its own. The folder is
// another Git repository than the project's folder, so no other agent can start from its branch.
const InPrivateFolder = `EXISTS (SELECT 1 FROM repository_folders f JOIN repositories r ON r.id = f.repository_id JOIN projects p ON p.id = a.project_id
    WHERE f.id = a.checkout_folder_id AND r.scratch AND f.id <> p.folder_id)`

// stepBranches returns the branch of the newest agent of each step of a run. An agent in a private
// folder has none that another agent can use. A step that starts a workflow has the branch of the last work
// in the newest run that it started.
func stepBranches(ctx context.Context, q RowsQuerier, r run) (map[string]branch, error) {
	list, err := agentBranches(ctx, q, r.id)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, "SELECT parent_step_id, id FROM workflow_runs WHERE parent_run_id = $1 ORDER BY parent_attempt, started_at, id", r.id)
	if err != nil {
		return nil, err
	}
	children, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Step, Run string }])
	if err != nil {
		return nil, err
	}
	for _, child := range children {
		c, _, err := readRun(ctx, q, child.Run)
		if err != nil {
			return nil, err
		}
		last, err := lastBranch(ctx, q, c)
		if err != nil {
			return nil, err
		}
		if last.name != "" {
			list[child.Step] = last
		}
	}
	return list, nil
}

// lastBranch returns the branch of the last work of a run: that of a step that no other follows, or else
// of the nearest step before it that has one.
func lastBranch(ctx context.Context, q RowsQuerier, r run) (branch, error) {
	branches, err := stepBranches(ctx, q, r)
	if err != nil {
		return branch{}, err
	}
	seen := map[string]bool{}
	for steps := lastSteps(r.workflow); len(steps) > 0; {
		var earlier []*webv1.WorkflowStep
		for _, step := range steps {
			if branches[step.GetId()].name != "" {
				return branches[step.GetId()], nil
			}
			for _, id := range step.GetAfter() {
				if !seen[id] {
					seen[id] = true
					earlier = append(earlier, Step(r.workflow, id))
				}
			}
		}
		steps = earlier
	}
	return branch{}, nil
}

func agentBranches(ctx context.Context, q RowsQuerier, runID string) (map[string]branch, error) {
	rows, err := q.Query(ctx, `SELECT s.step_id, a.branch, a.id FROM workflow_run_steps s JOIN agents a ON a.id = s.agent_id
WHERE s.run_id = $1 AND a.branch IS NOT NULL AND NOT `+InPrivateFolder+` ORDER BY s.attempt`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := map[string]branch{}
	for rows.Next() {
		var id string
		var b branch
		if err := rows.Scan(&id, &b.name, &b.agent); err != nil {
			return nil, err
		}
		list[id] = b
	}
	return list, rows.Err()
}

// MachineFull is the reason of a start that waits for a place on its machine.
const MachineFull = "The machine already runs as many agents as its limit allows."

// workOver is true for the assignment w of an agent whose step or run is over. An agent that another one started
// has no step of its own. It works for the step of the agent that started it, over any number of agents,
// so its work ends with that step too. No step is above the agents of a workflow with phases.
const workOver = `EXISTS (WITH RECURSIVE above (agent_id, step_id, attempt) AS (
        SELECT w.agent_id, w.step_id, w.attempt
        UNION ALL
        SELECT v.agent_id, v.step_id, v.attempt FROM above JOIN agents c ON c.id = above.agent_id
            JOIN workflow_assignments v ON v.agent_id = c.started_by_agent_id AND v.run_id = w.run_id WHERE above.step_id = ''
    ) SELECT 1 FROM above JOIN workflow_run_steps s ON s.run_id = w.run_id AND s.step_id = above.step_id AND s.attempt = above.attempt
    WHERE s.state IN ('done', 'failed', 'void') OR EXISTS (SELECT 1 FROM workflow_runs e WHERE e.id = w.run_id AND e.state <> 'open'))`

// runGoesOn is true for a run of the project p while its agents can still use its folders. That is as long
// as the top run t of its tree is open, because a later step above can go on from any branch below. A
// project that is deleted has no more work, also when its run never ended.
const runGoesOn = `(t.state = 'open' AND NOT p.deleted)`

// Finished returns the agents that the server ends because their work in a run is over: the idle agents
// of steps that are over, and the idle agents that those started. An agent that the owner started again
// after the end of its run stays for the owner, who can be typing in its terminal. It keeps its place in the
// runs above, and a later step waits for that place. The list also has each ended agent whose folder was kept
// for its run, when the run is over and all of its agents ended, because one of them can work in that folder.
//
// The project's lead stays while its run goes on, because the owner talks to it. For a run and a machine,
// the list has the idle agents of that run's whole tree there, the lead included. The lead of a workflow with phases
// has no step and stays. With an agent, the list has at most that one.
func Finished(ctx context.Context, q RowsQuerier, runID, machineID, agentID string) ([]string, error) {
	rows, err := q.Query(ctx, `
SELECT a.id FROM workflow_assignments w JOIN agents a ON a.id = w.agent_id JOIN workflow_runs r ON r.id = w.run_id
    JOIN workflow_runs t ON t.id = r.root_run_id JOIN projects p ON p.id = r.project_id
WHERE ($3 = '' OR a.id = $3) AND (
    a.state = 'idle' AND ($1 = '' OR r.root_run_id = (SELECT root_run_id FROM workflow_runs WHERE id = $1) AND a.machine_id = $2)
        AND (p.lead_agent_id <> a.id OR t.state <> 'open' OR $1 <> '') AND (r.state = 'open' OR a.created_at <= r.ended_at) AND `+workOver+`
    OR $1 = '' AND w.folder_kept AND NOT `+runGoesOn+` AND a.state IN ('stopped', 'failed') AND NOT a.holds_folder
        AND a.worktree_path IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM workflow_assignments v JOIN agents b ON b.id = v.agent_id JOIN workflow_runs o ON o.id = v.run_id
            WHERE o.root_run_id = r.root_run_id AND b.holds_folder))
ORDER BY a.id`, runID, machineID, agentID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// KeepFolder reports whether an agent that ends leaves its folder as it is, and stores the answer. The
// folder stays while the run goes on, for the next steps. It is given back after the run.
func KeepFolder(ctx context.Context, tx *store.Tx, agentID string) (keep bool, err error) {
	err = tx.QueryRow(ctx, `
UPDATE workflow_assignments SET stop_refused = '', folder_kept = EXISTS (SELECT 1 FROM workflow_runs r JOIN workflow_runs t ON t.id = r.root_run_id JOIN projects p ON p.id = r.project_id
    WHERE r.id = workflow_assignments.run_id AND `+runGoesOn+`)
WHERE agent_id = $1 RETURNING folder_kept`, agentID).Scan(&keep)
	return keep, err
}

// RefuseStop stores that the runner of a finished agent refused its stop, with what the terminal holds.
func RefuseStop(ctx context.Context, tx *store.Tx, agentID, holds string, at time.Time) error {
	var project string
	err := tx.QueryRow(ctx, `UPDATE workflow_assignments SET stop_refused = $2, stop_refused_at = $3 WHERE agent_id = $1
RETURNING coalesce((SELECT r.project_id FROM workflow_runs r WHERE r.id = workflow_assignments.run_id), '')`, agentID, cmp.Or(holds, "Its terminal is in use."), at).Scan(&project)
	if err != nil || project == "" {
		return err
	}
	return record(tx, project)
}

// RefusedStop returns the name of an agent and what its terminal held when its runner refused the stop after a
// time, or two empty texts.
func RefusedStop(ctx context.Context, q Querier, agentID string, after time.Time) (name, holds string, err error) {
	err = q.QueryRow(ctx, `SELECT a.name, w.stop_refused FROM workflow_assignments w JOIN agents a ON a.id = w.agent_id
WHERE w.agent_id = $1 AND w.stop_refused <> '' AND w.stop_refused_at > $2`, agentID, after).Scan(&name, &holds)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return name, holds, err
}

// CancelWaiting ends every waiting start of a project that the owner stops or archives. The steps among
// them are blocked. The caller holds the locks of the project's machines.
func (s *Service) CancelWaiting(ctx context.Context, tx *store.Tx, projectID string) error {
	return s.cancelWhere(ctx, tx, "run_id IN (SELECT id FROM workflow_runs WHERE project_id = $1)", projectID, "The owner stopped the project.")
}

// CancelFirst ends the waiting first start of a project whose lead the owner stops. The caller holds
// the lock of the machine.
func (s *Service) CancelFirst(ctx context.Context, tx *store.Tx, leadID string) error {
	return s.cancelWhere(ctx, tx, "lead_agent_id = $1 AND work = '"+firstWork+"'", leadID, "The owner stopped the agent before it began.")
}

// CancelAsked ends the waiting starts that an agent asked for, because the owner stops that agent. The
// queue would refuse them for an agent that stops, and the owner's reason would be lost. The steps and
// the first start of the project are no requests of the agent. The caller holds the lock of the machine.
func (s *Service) CancelAsked(ctx context.Context, tx *store.Tx, agentID string) error {
	return s.cancelWhere(ctx, tx, "lead_agent_id = $1 AND work <> '"+firstWork+"' AND work NOT LIKE 'step:%'", agentID, "The owner stopped the agent that asked for it.")
}

// MachineRemoved ends every start that waits for a machine that is removed, and records that its agents
// end, which their runs show.
func (s *Service) MachineRemoved(ctx context.Context, tx *store.Tx, machineID string) error {
	if err := s.cancelWhere(ctx, tx, "machine_id = $1", machineID, "The machine was removed."); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT r.project_id FROM workflow_assignments w JOIN agents a ON a.id = w.agent_id JOIN workflow_runs r ON r.id = w.run_id
WHERE a.machine_id = $1 AND r.state = 'open' ORDER BY r.project_id`, machineID)
	if err != nil {
		return err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := record(tx, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) cancelWhere(ctx context.Context, tx *store.Tx, where, value, reason string) error {
	rows, err := tx.Query(ctx, "SELECT id, run_id, machine_id, lead_agent_id, place, work FROM workflow_queued_starts WHERE state = 'waiting' AND "+where+" ORDER BY run_id, id", value)
	if err != nil {
		return err
	}
	waiting, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (QueuedStart, error) {
		var w QueuedStart
		err := row.Scan(&w.ID, &w.RunID, &w.MachineID, &w.LeadID, &w.Place, &w.Work)
		return w, err
	})
	if err != nil {
		return err
	}
	for _, w := range waiting {
		if still, err := StillWaiting(ctx, tx, &w); err != nil {
			return err
		} else if !still {
			continue
		}
		if err := s.EndWaiting(ctx, tx, w, "cancelled", reason, ""); err != nil {
			return err
		}
		if err := s.noteCancelled(ctx, tx, w, reason); err != nil {
			return err
		}
	}
	return nil
}

// A cancellation is a final answer for a caller still waiting for a
// worker. An empty lockedMachine leaves delivery to the recipient's sweep.
func (s *Service) cancelNotice(ctx context.Context, tx *store.Tx, w QueuedStart, lockedMachine, reason string) error {
	if _, _, step := w.StepOf(); step || w.First() || s.SendNotice == nil {
		return nil
	}
	return s.SendNotice(ctx, tx, lockedMachine, w.LeadID, w.LeadID, "The queued_start_id "+w.ID+" failed. "+reason)
}

// noteCancelled keeps the reason of a cancelled start at the step that asked for the agent. The step shows
// it once its own agent ended. The start of a step and the first start of a project have the reason already.
func (s *Service) noteCancelled(ctx context.Context, tx *store.Tx, w QueuedStart, reason string) error {
	if _, _, isStep := w.StepOf(); isStep || w.First() {
		return nil
	}
	lead, err := ReadAssignment(ctx, tx, w.LeadID)
	if err != nil || lead == nil || lead.RunID != w.RunID {
		return err
	}
	step, attempt, err := lead.workedFor(ctx, tx)
	if err != nil || step == "" {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE workflow_run_steps SET result = CASE WHEN result = '' THEN $4 ELSE result || ' ' || $4 END
WHERE run_id = $1 AND step_id = $2 AND attempt = $3 AND state = 'working' AND result NOT LIKE '%' || $4`, w.RunID, step, attempt,
		"The start of the agent "+w.Place+" was cancelled. "+reason)
	return err
}

// StartedNow ends the waiting start for work that a lead's own call began.
func (s *Service) StartedNow(ctx context.Context, tx *store.Tx, runID, startWork, agentID string) (string, error) {
	var id string
	err := tx.QueryRow(ctx, "UPDATE workflow_queued_starts SET state = 'started', reason = '', agent_id = $3, ended_at = $4 WHERE run_id = $1 AND work = $2 AND state = 'waiting' RETURNING id",
		runID, startWork, agentID, s.now()).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// words names the work of a waiting start for a person.
func (q QueuedStart) words(w *webv1.Workflow) string {
	if q.First() {
		if steps := w.GetSteps(); len(steps) > 0 {
			return steps[0].GetName()
		}
		return "The first agent of the project"
	}
	if id, _, ok := q.StepOf(); ok {
		return Step(w, id).GetName()
	}
	if len(q.Request) > 0 {
		var req linkv1.CallToolRequest
		if proto.Unmarshal(q.Request, &req) == nil {
			line, _, _ := strings.Cut(strings.TrimSpace(req.GetStartWorker().GetTask()), "\n")
			return cutText(line, maxNameBytes)
		}
	}
	return q.Place
}
