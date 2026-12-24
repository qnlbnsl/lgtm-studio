package workflow

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	maxResultBytes = 20 << 10
	maxReasonBytes = 4 << 10
	// maxStepMessageBytes is the largest first message of an agent.
	maxStepMessageBytes = 32 << 10
)

// attempt is the newest attempt of a step of a run.
type attempt struct {
	number        int
	state         string
	agent, result string
	startedAt     time.Time
}

func readAttempts(ctx context.Context, q RowsQuerier, runID string) (map[string]attempt, error) {
	rows, err := q.Query(ctx, `
SELECT step_id, attempt, state, agent_id, result, started_at FROM workflow_run_steps WHERE run_id = $1 ORDER BY attempt`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	attempts := map[string]attempt{}
	for rows.Next() {
		var id string
		var a attempt
		if err := rows.Scan(&id, &a.number, &a.state, &a.agent, &a.result, &a.startedAt); err != nil {
			return nil, err
		}
		attempts[id] = a
	}
	return attempts, rows.Err()
}

// ownStep locks the run of the caller's assignment and checks that the caller's attempt of its step
// is the one that works now.
func (s *Service) ownStep(ctx context.Context, tx *store.Tx, agentID string, decision bool) (*Assignment, *webv1.WorkflowStep, map[string]attempt, error) {
	a, err := ReadAssignment(ctx, tx, agentID)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := a.Current(); err != nil {
		return nil, nil, nil, err
	}
	step := Step(a.run.workflow, a.StepID)
	if step == nil || step.GetDecision() != decision {
		return nil, nil, nil, notAssigned("This agent's assignment has no step that this tool ends.")
	}
	if err := lockRun(ctx, tx, a.RunID); err != nil {
		return nil, nil, nil, err
	}
	attempts, err := readAttempts(ctx, tx, a.RunID)
	if err != nil {
		return nil, nil, nil, err
	}
	if now := attempts[a.StepID]; now.number != a.Attempt || now.state != "working" || now.agent != agentID {
		return nil, nil, nil, errStepNotCurrent
	}
	return a, step, attempts, a.CheckStep(ctx, tx, a.StepID)
}

func lockRun(ctx context.Context, tx *store.Tx, runID string) error {
	var state string
	return tx.QueryRow(ctx, "SELECT state FROM workflow_runs WHERE id = $1 FOR UPDATE", runID).Scan(&state)
}

// ReturnResult accepts the result of the caller's step and starts what follows it. A second result,
// and the result of an earlier attempt, change nothing.
func (s *Service) ReturnResult(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.ReturnResultRequest) (*linkv1.ReturnResultResult, error) {
	text := strings.TrimSpace(req.GetResult())
	if text == "" || len(text) > maxResultBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, &Refusal{linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The result is missing, longer than 20,480 bytes, or not valid text."}
	}
	a, step, _, err := s.ownStep(ctx, tx, agentID, false)
	if err != nil {
		return nil, err
	}
	if err := s.endAttempt(ctx, tx, a.RunID, step.GetId(), a.Attempt, "done", text); err != nil {
		return nil, err
	}
	return &linkv1.ReturnResultResult{StepId: step.GetId()}, s.advance(ctx, tx, a.run)
}

// DecideOwnStep is the decision of an agent whose place approves its step.
func (s *Service) DecideOwnStep(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.DecideStepRequest) (*linkv1.DecideStepResult, error) {
	a, step, attempts, err := s.ownStep(ctx, tx, agentID, true)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(a.place.GetApproves(), step.GetId()) {
		return nil, notAssigned("The workflow does not let the agent " + a.PlaceID + " approve the step " + step.GetName() + ".")
	}
	reason, ok := validReason(req.GetApproved(), req.GetReason())
	if !ok {
		return nil, &Refusal{linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The reason is missing or longer than 4,096 bytes."}
	}
	return &linkv1.DecideStepResult{StepId: step.GetId()}, s.decide(ctx, tx, a.run, step, attempts, req.GetApproved(), reason)
}

func validReason(approved bool, reason string) (string, bool) {
	reason = strings.TrimSpace(reason)
	return reason, (approved || reason != "") && len(reason) <= maxReasonBytes && utf8.ValidString(reason) && !strings.ContainsRune(reason, 0)
}

// decideAsOwner is the owner's decision of a step without an agent.
func (s *Service) decideAsOwner(ctx context.Context, tx *store.Tx, req *webv1.DecideStepRequest) error {
	reason, ok := validReason(req.GetApproved(), req.GetReason())
	if !ok {
		return refuse(connect.CodeInvalidArgument, "A refusal needs a reason of at most 4,096 bytes.")
	}
	r, found, err := readRun(ctx, tx, req.GetRunId())
	if err != nil {
		return err
	}
	step := Step(r.workflow, req.GetStepId())
	if !found || step == nil || step.GetAgent() != "" {
		return refuse(connect.CodeNotFound, "The step was not found.")
	}
	if err := lockRun(ctx, tx, r.id); err != nil {
		return err
	}
	attempts, err := readAttempts(ctx, tx, r.id)
	if err != nil {
		return err
	}
	if now := attempts[step.GetId()]; now.state != "decision" || now.number != int(req.GetAttempt()) {
		return refuse(connect.CodeAborted, "The step was decided before.")
	}
	return s.decide(ctx, tx, r, step, attempts, req.GetApproved(), reason)
}

func (s *Service) endAttempt(ctx context.Context, tx *store.Tx, runID, stepID string, number int, state, result string) error {
	_, err := tx.Exec(ctx, `UPDATE workflow_run_steps SET state = $4, result = $5, ended_at = $6 WHERE run_id = $1 AND step_id = $2 AND attempt = $3`,
		runID, stepID, number, state, result, s.now())
	return err
}

// decide ends a step that decides. A refusal ends every step between the refused ones and the
// decision, so that they are done again with the reason. When a refused step has no attempt left,
// the run stops.
func (s *Service) decide(ctx context.Context, tx *store.Tx, r run, step *webv1.WorkflowStep, attempts map[string]attempt, approved bool, reason string) error {
	number := attempts[step.GetId()].number
	if approved {
		if err := s.endAttempt(ctx, tx, r.id, step.GetId(), number, "done", reason); err != nil {
			return err
		}
		return s.advance(ctx, tx, r)
	}
	if err := s.endAttempt(ctx, tx, r.id, step.GetId(), number, "failed", reason); err != nil {
		return err
	}
	for _, id := range step.GetAfter() {
		before := Step(r.workflow, id)
		if attempts[id].number >= limitOr(before.GetMaxAttempts(), DefaultStepAttempts) {
			return s.endRun(ctx, tx, r, "stopped")
		}
	}
	again := slices.Clone(step.GetAfter())
	for _, other := range r.workflow.GetSteps() {
		if other.GetId() != step.GetId() && slices.ContainsFunc(other.GetAfter(), func(id string) bool { return slices.Contains(again, id) }) {
			again = append(again, other.GetId())
		}
	}
	for _, id := range again {
		if attempts[id].state == "done" {
			if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'failed' WHERE run_id = $1 AND step_id = $2 AND attempt = $3", r.id, id, attempts[id].number); err != nil {
				return err
			}
		}
	}
	return s.advance(ctx, tx, r)
}

func (s *Service) endRun(ctx context.Context, tx *store.Tx, r run, state string) error {
	at := s.now()
	if _, err := tx.Exec(ctx, "UPDATE workflow_runs SET state = $2, ended_at = $3 WHERE id = $1 AND state = 'open'", r.id, state, at); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE workflow_queued_starts SET state = 'cancelled', ended_at = $2, reason = 'The run ended.' WHERE run_id = $1 AND state = 'waiting'", r.id, at); err != nil {
		return err
	}
	return record(tx, r.projectID)
}

// retryStep begins a step again whose start was refused, or whose agent ended without a result. The
// new attempt is a new one, so a late result of the ended agent changes nothing.
func (s *Service) retryStep(ctx context.Context, tx *store.Tx, req *webv1.RetryStepRequest) error {
	r, found, err := readRun(ctx, tx, req.GetRunId())
	if err != nil {
		return err
	}
	step := Step(r.workflow, req.GetStepId())
	if !found || step == nil {
		return refuse(connect.CodeNotFound, "The step was not found.")
	}
	if err := lockRun(ctx, tx, r.id); err != nil {
		return err
	}
	if r.state != "open" {
		return refuse(connect.CodeFailedPrecondition, "The run has ended.")
	}
	attempts, err := readAttempts(ctx, tx, r.id)
	if err != nil {
		return err
	}
	now := attempts[step.GetId()]
	still := now.state == "blocked"
	if now.state == "working" {
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM agents WHERE id = $1 AND state IN ('failed', 'stopped'))", now.agent).Scan(&still); err != nil {
			return err
		}
	}
	if !still || now.number != int(req.GetAttempt()) {
		return refuse(connect.CodeAborted, "The step does not stand still.")
	}
	if err := s.endAttempt(ctx, tx, r.id, step.GetId(), now.number, "failed", "The owner began the step again."); err != nil {
		return err
	}
	return s.advance(ctx, tx, r)
}

// advance begins every step whose earlier steps are done, and finishes the run after its last one.
// The next step is stored in the same write as the result before it.
func (s *Service) advance(ctx context.Context, tx *store.Tx, r run) error {
	attempts, err := readAttempts(ctx, tx, r.id)
	if err != nil {
		return err
	}
	finished := true
	for _, step := range r.workflow.GetSteps() {
		now := attempts[step.GetId()]
		finished = finished && now.state == "done"
		ready := now.state == "" || now.state == "failed"
		for _, id := range step.GetAfter() {
			ready = ready && attempts[id].state == "done"
		}
		if !ready {
			continue
		}
		next := now.number + 1
		state := "queued"
		if step.GetAgent() == "" {
			state = "decision"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, started_at) VALUES ($1, $2, $3, $4, $5)`,
			r.id, step.GetId(), next, state, s.now()); err != nil {
			return err
		}
		if state == "decision" {
			continue
		}
		var machineID, leadID string
		if err := tx.QueryRow(ctx, "SELECT machine_id, lead_agent_id FROM projects WHERE id = $1", r.projectID).Scan(&machineID, &leadID); err != nil {
			return err
		}
		if _, _, err := s.Enqueue(ctx, tx, QueuedStart{RunID: r.id, MachineID: machineID, LeadID: leadID, Place: step.GetAgent(),
			Work: stepWork(step.GetId(), next), Reason: "The step is about to begin."}); err != nil {
			return err
		}
	}
	if finished {
		return s.endRun(ctx, tx, r, "finished")
	}
	return record(tx, r.projectID)
}

// stepMessage is the first message of a step's agent: the goal, the instructions, the results that
// the step builds on, and the reason of the last refusal.
func stepMessage(ctx context.Context, q RowsQuerier, r run, step *webv1.WorkflowStep) (string, error) {
	var goal string
	if err := q.QueryRow(ctx, "SELECT goal FROM projects WHERE id = $1", r.projectID).Scan(&goal); err != nil {
		return "", err
	}
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("Your step is " + step.GetName() + ".\n\n" + step.GetInstructions())
	for _, other := range r.workflow.GetSteps() {
		if slices.Contains(other.GetAfter(), step.GetId()) && other.GetDecision() && attempts[other.GetId()].state == "failed" {
			b.WriteString("\n\nThe step " + other.GetName() + " refused the last result: " + attempts[other.GetId()].result)
		}
	}
	b.WriteString("\n\nThe goal of the project:\n" + goal)
	for _, id := range step.GetAfter() {
		b.WriteString("\n\nThe result of the step " + Step(r.workflow, id).GetName() + ":\n" + attempts[id].result)
	}
	return cutText(b.String(), maxStepMessageBytes), nil
}
