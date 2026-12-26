package workflow

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// attempt is one try of a step of a run. Its state is one of the table workflow_run_steps, and the
// empty state is a step that did not begin.
type attempt struct {
	number int
	state  string
	// inputs names the attempts whose results this one builds on, as inputsOf writes them.
	inputs, agent, agentState, result string
	startedAt                         time.Time
}

// readAttempts returns the newest attempt of each step of a run.
func readAttempts(ctx context.Context, q RowsQuerier, runID string) (map[string]attempt, error) {
	rows, err := q.Query(ctx, `
SELECT s.step_id, s.attempt, s.state, s.inputs, s.agent_id, coalesce(a.state, ''), s.result, s.started_at
FROM workflow_run_steps s LEFT JOIN agents a ON a.id = s.agent_id WHERE s.run_id = $1 ORDER BY s.attempt`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	attempts := map[string]attempt{}
	for rows.Next() {
		var id string
		var a attempt
		if err := rows.Scan(&id, &a.number, &a.state, &a.inputs, &a.agent, &a.agentState, &a.result, &a.startedAt); err != nil {
			return nil, err
		}
		attempts[id] = a
	}
	return attempts, rows.Err()
}

// over is true for an attempt that counts for nothing more, or whose result was taken.
func (a attempt) over() bool { return a.state == "done" || a.state == "failed" || a.state == "void" }

// deserted is true for an attempt whose agent ended before it returned a result.
func (a attempt) deserted() bool {
	return a.state == "working" && (a.agentState == "failed" || a.agentState == "stopped")
}

// inputsOf names the attempts that a step builds on now. It is false while one of them is not done.
func inputsOf(step *webv1.WorkflowStep, attempts map[string]attempt) (string, bool) {
	var list []string
	for _, id := range step.GetAfter() {
		before := attempts[id]
		if before.state != "done" {
			return "", false
		}
		list = append(list, id+":"+strconv.Itoa(before.number))
	}
	return strings.Join(list, ","), true
}

// closed returns why nothing changes a run any more, or nil: the run ended, the owner revoked the
// version of its workflow or of one above it, or archived the project. A run whose parent went on without
// it has ended.
func (r run) closed(ctx context.Context, q Querier) error {
	switch {
	case r.state != "open":
		return notAssigned("The run has ended.")
	case r.revoked != "":
		return notAssigned(r.revoked)
	}
	var archived bool
	if err := q.QueryRow(ctx, "SELECT archived FROM projects WHERE id = $1", r.projectID).Scan(&archived); err != nil {
		return err
	}
	if archived {
		return notAssigned("The project is archived.")
	}
	return nil
}

// event is what wants to change a step of a run: the result or the decision of its agent, the
// owner's decision, or the owner's new start of it.
type event struct {
	runID, stepID string
	attempt       int
	// agentID is the agent that sends the event. It is empty for the owner.
	agentID string
	// states are the states in which the attempt takes the event.
	states []string
}

// accept is the one rule for every event. It locks the run and then checks that the run is not
// closed, that the attempt is the newest one of its step, is still in a state for the event and
// belongs to the sender, and that the results it was given are still the current ones.
func accept(ctx context.Context, tx *store.Tx, e event) (run, *webv1.WorkflowStep, map[string]attempt, error) {
	r, found, err := readRun(ctx, tx, e.runID)
	if err != nil {
		return r, nil, nil, err
	}
	step := Step(r.workflow, e.stepID)
	if !found || step == nil {
		return r, nil, nil, refuse(connect.CodeNotFound, "The step was not found.")
	}
	if err := lockRun(ctx, tx, e.runID); err != nil {
		return r, nil, nil, err
	}
	// The run was read before its lock, so its state is read again.
	if r, _, err = readRun(ctx, tx, e.runID); err != nil {
		return r, nil, nil, err
	}
	if err := r.closed(ctx, tx); err != nil {
		return r, nil, nil, err
	}
	attempts, err := readAttempts(ctx, tx, r.id)
	if err != nil {
		return r, nil, nil, err
	}
	now := attempts[step.GetId()]
	if now.number != e.attempt || !slices.Contains(e.states, now.state) || e.agentID != "" && now.agent != e.agentID {
		return r, nil, nil, errStepNotCurrent
	}
	if inputs, done := inputsOf(step, attempts); !done || inputs != now.inputs {
		return r, nil, nil, errStepNotCurrent
	}
	return r, step, attempts, nil
}

// beginsAgain returns why the owner cannot begin a step again, or nil. The website offers the action
// exactly when this returns nil, and retryStep does it only then.
func (r run) beginsAgain(ctx context.Context, q RowsQuerier, step *webv1.WorkflowStep, now attempt) error {
	still := now.state == "blocked" || now.deserted()
	if !still && now.state == "working" && step.GetWorkflow() != "" {
		c, found, err := childAt(ctx, q, r.id, step.GetId(), now.number)
		if err != nil {
			return err
		}
		if found {
			if still, err = standsStill(ctx, q, c); err != nil {
				return err
			}
		}
	}
	if !still {
		return refuse(connect.CodeAborted, "The step does not stand still.")
	}
	if err := r.closed(ctx, q); err != nil {
		return err
	}
	switch {
	case step.GetWorkflow() != "":
		_, err := childOf(ctx, q, r, step)
		return err
	case step.GetAgent() == "":
		return nil
	}
	return r.placeStarts(ctx, q, step.GetAgent())
}

// placeStarts returns why no agent of a place starts in a run, or nil.
func (r run) placeStarts(ctx context.Context, q Querier, place string) error {
	var revoked bool
	var version int32
	var body []byte
	err := q.QueryRow(ctx, `
SELECT p.profile_version, p.body, EXISTS (SELECT 1 FROM definitions d WHERE d.kind = 'agent' AND d.scope = p.profile_scope
    AND d.repository_id = p.profile_repository_id AND d.id = p.profile_id AND d.version = p.profile_version AND d.state = 'revoked')
FROM workflow_run_agents p WHERE p.run_id = $1 AND p.place = $2`, r.id, place).Scan(&version, &body, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return notAssigned(missingProfile(r.workflow, place).GetSentence())
	}
	if err != nil || !revoked {
		return err
	}
	p, err := parseProfile(body)
	if err != nil {
		return err
	}
	return notAssigned(revokedSentence("agent", strconv.Itoa(int(version)), p.GetName(), r.parentRun != ""))
}

// lockedAssignment reads the assignment of an agent under the lock of its run, so what it says holds
// until the end of the write. The owner can give a stopped agent another run in between.
func lockedAssignment(ctx context.Context, tx *store.Tx, agentID string) (*Assignment, error) {
	for {
		var runID string
		err := tx.QueryRow(ctx, "SELECT coalesce(run_id, '') FROM workflow_assignments WHERE agent_id = $1", agentID).Scan(&runID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if runID != "" {
			if err := lockRun(ctx, tx, runID); err != nil {
				return nil, err
			}
		}
		if a, err := ReadAssignment(ctx, tx, agentID); err != nil || a == nil || a.RunID == runID {
			return a, err
		}
	}
}

// stepAttempt is what an assignment knows about the attempt of its step.
type stepAttempt struct {
	// works is true while the attempt is the newest one of its step and this agent works on it.
	works bool
	// over is true when a newer attempt took its place, or its result was taken or refused.
	over bool
}

func (a *Assignment) readStep(ctx context.Context, q Querier) error {
	if a.StepID == "" {
		return nil
	}
	var state, agent string
	var newest int
	err := q.QueryRow(ctx, `
SELECT s.state, s.agent_id, (SELECT max(n.attempt) FROM workflow_run_steps n WHERE n.run_id = s.run_id AND n.step_id = s.step_id)
FROM workflow_run_steps s WHERE s.run_id = $1 AND s.step_id = $2 AND s.attempt = $3`, a.RunID, a.StepID, a.Attempt).Scan(&state, &agent, &newest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	a.step = stepAttempt{works: state == "working" && agent == a.AgentID && newest == a.Attempt, over: newest > a.Attempt || attempt{state: state}.over()}
	return err
}

// Acts returns why the agent may do nothing in its run now, or nil. Besides the assignment, the
// agent's own attempt of its step must be the one that works. An agent of a workflow with phases has
// no step. These are the only exceptions:
//   - closingTools, which only store the agent's own report and handoff, unless a version was revoked;
//   - the reply to a call that was already answered, which CallTool of the Teams part sends again.
func (a *Assignment) Acts() error {
	if err := a.Current(); err != nil {
		return err
	}
	if a.StepID != "" && !a.step.works {
		return errStepNotCurrent
	}
	return nil
}

// closingTools are the tools that an agent keeps after its step or its run is over.
var closingTools = []string{reportTool, "save_handoff"}

const reportTool = "submit_session_report"

// ended reports whether the agent only closes its session: its step or its run is over.
func (a *Assignment) ended() bool {
	return a != nil && a.RunID != "" && a.revoked == "" && (a.run.state != "open" || a.step.over)
}
