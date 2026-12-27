package workflow

import (
	"context"
	"errors"
	"slices"
	"strings"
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

// ownStep checks that the caller's assignment holds, and that the run accepts the end of its attempt.
func ownStep(ctx context.Context, tx *store.Tx, agentID string, decision bool) (*Assignment, run, *webv1.WorkflowStep, map[string]attempt, error) {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err == nil {
		err = a.Current()
	}
	if err != nil {
		return nil, run{}, nil, nil, err
	}
	if step := Step(a.run.workflow, a.StepID); step == nil || step.GetDecision() != decision {
		return nil, run{}, nil, nil, notAssigned("This agent's assignment has no step that this tool ends.")
	}
	r, step, attempts, err := accept(ctx, tx, event{runID: a.RunID, stepID: a.StepID, attempt: a.Attempt, agentID: agentID, states: []string{"working"}})
	return a, r, step, attempts, err
}

// ReturnResult accepts the result of the caller's step and starts what follows it. A second result,
// and the result of an earlier attempt, change nothing.
func (s *Service) ReturnResult(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.ReturnResultRequest) (*linkv1.ReturnResultResult, error) {
	text := strings.TrimSpace(req.GetResult())
	if text == "" || len(text) > maxResultBytes || !utf8.ValidString(text) || strings.ContainsRune(text, 0) {
		return nil, &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "The result is missing, longer than 20,480 bytes, or not valid text."}
	}
	a, r, step, _, err := ownStep(ctx, tx, agentID, false)
	if err != nil {
		return nil, err
	}
	if err := s.endAttempt(ctx, tx, a.RunID, step.GetId(), a.Attempt, "done", text); err != nil {
		return nil, err
	}
	return &linkv1.ReturnResultResult{StepId: step.GetId()}, s.advance(ctx, tx, r)
}

// DecideOwnStep is the decision of an agent whose place approves its step.
func (s *Service) DecideOwnStep(ctx context.Context, tx *store.Tx, agentID string, req *linkv1.DecideStepRequest) (*linkv1.DecideStepResult, error) {
	a, r, step, attempts, err := ownStep(ctx, tx, agentID, true)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(a.place.GetApproves(), step.GetId()) {
		return nil, notAssigned("The workflow does not let the agent " + a.PlaceID + " approve the step " + step.GetName() + ".")
	}
	reason, ok := validReason(req.GetApproved(), req.GetReason())
	if !ok {
		return nil, &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: "The reason is missing or longer than 4,096 bytes."}
	}
	return &linkv1.DecideStepResult{StepId: step.GetId()}, s.decide(ctx, tx, r, step, attempts, req.GetApproved(), reason)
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
	r, step, attempts, err := accept(ctx, tx, event{runID: req.GetRunId(), stepID: req.GetStepId(), attempt: int(req.GetAttempt()), states: []string{"decision"}})
	if err != nil {
		return err
	}
	return s.decide(ctx, tx, r, step, attempts, req.GetApproved(), reason)
}

// endAttempt ends an attempt of a step, and with it the run that the attempt started.
func (s *Service) endAttempt(ctx context.Context, tx *store.Tx, runID, stepID string, number int, state, result string) error {
	if _, err := tx.Exec(ctx, `UPDATE workflow_run_steps SET state = $4, result = $5, ended_at = $6 WHERE run_id = $1 AND step_id = $2 AND attempt = $3`,
		runID, stepID, number, state, result, s.now()); err != nil {
		return err
	}
	return s.endBelow(ctx, tx, runID, stepID, "The step above went on without this run.", false)
}

// decide ends a step that decides. After a refusal the refused steps are done again with the reason,
// and every other attempt that builds on their results is void, also one that still waits, works or
// asks for a decision. When a refused step has no attempt left, the run stops.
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
			return s.endRun(ctx, tx, r, "stopped", "The step "+step.GetName()+" refused the last attempt of the step "+before.GetName()+": "+reason)
		}
	}
	refused := step.GetAfter()
	for _, id := range refused {
		if err := s.endAttempt(ctx, tx, r.id, id, attempts[id].number, "failed", attempts[id].result); err != nil {
			return err
		}
	}
	stale := slices.Clone(refused)
	for _, other := range r.workflow.GetSteps() {
		if other.GetId() != step.GetId() && !slices.Contains(refused, other.GetId()) &&
			slices.ContainsFunc(other.GetAfter(), func(id string) bool { return slices.Contains(stale, id) }) {
			stale = append(stale, other.GetId())
		}
	}
	for _, id := range stale[len(refused):] {
		if now := attempts[id]; now.state != "" && now.state != "failed" && now.state != "void" {
			if err := s.endAttempt(ctx, tx, r.id, id, now.number, "void", ""); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE workflow_queued_starts SET state = 'cancelled', ended_at = $3, reason = $4 WHERE run_id = $1 AND work = $2 AND state = 'waiting'",
				r.id, stepWork(id, now.number), s.now(), "The step "+step.GetName()+" refused a result that this step builds on."); err != nil {
				return err
			}
		}
	}
	return s.advance(ctx, tx, r)
}

// retryStep begins a step again that stands still. The new attempt is a new one, so a late result of
// the ended agent changes nothing.
func (s *Service) retryStep(ctx context.Context, tx *store.Tx, req *webv1.RetryStepRequest) error {
	r, step, attempts, err := accept(ctx, tx, event{runID: req.GetRunId(), stepID: req.GetStepId(), attempt: int(req.GetAttempt()), states: []string{"blocked", "working"}})
	if err != nil {
		return err
	}
	now := attempts[step.GetId()]
	if err := r.beginsAgain(ctx, tx, step, now); err != nil {
		return err
	}
	if err := s.endAttempt(ctx, tx, r.id, step.GetId(), now.number, "failed", "The owner began the step again."); err != nil {
		return err
	}
	return s.advance(ctx, tx, r)
}

// advance begins every step whose earlier steps are done, and finishes the run after its last one. A step
// that starts a workflow works without an agent, so it holds no place while its run goes on.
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
		inputs, ready := inputsOf(step, attempts)
		if !ready || now.state != "" && now.state != "failed" && now.state != "void" {
			continue
		}
		next := now.number + 1
		state := "queued"
		switch {
		case step.GetWorkflow() != "":
			state = "working"
		case step.GetAgent() == "":
			state = "decision"
		}
		if _, err := tx.Exec(ctx, `INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, inputs, started_at) VALUES ($1, $2, $3, $4, $5, $6)`,
			r.id, step.GetId(), next, state, inputs, s.now()); err != nil {
			return err
		}
		if state == "decision" {
			continue
		}
		if step.GetWorkflow() != "" {
			var refusal *Refusal
			if err := s.startChild(ctx, tx, r, step, next); errors.As(err, &refusal) {
				if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'blocked', result = $4 WHERE run_id = $1 AND step_id = $2 AND attempt = $3",
					r.id, step.GetId(), next, refusal.Sentence); err != nil {
					return err
				}
			} else if err != nil {
				return err
			}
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
		return s.endRun(ctx, tx, r, "finished", "")
	}
	return record(tx, r.projectID)
}

// stepMessage is the first message of a step's agent: the goal, the instructions, the results that
// the step builds on, and the reason of the last refusal. In a run that a step started it also has what
// that step asks for.
func stepMessage(ctx context.Context, q RowsQuerier, r run, step *webv1.WorkflowStep) (string, error) {
	var goal string
	if err := q.QueryRow(ctx, "SELECT goal FROM projects WHERE id = $1", r.projectID).Scan(&goal); err != nil {
		return "", err
	}
	above, err := asked(ctx, q, r, len(step.GetAfter()) == 0)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(stepHeading(step)))
	b.WriteString("\n\nThe goal of the project:\n" + goal + above)
	if err := writeInputs(ctx, q, &b, r, step); err != nil {
		return "", err
	}
	text := b.String()
	if len(text) > maxStepMessageBytes {
		const cut = "\n\n[Studio cut the end of this message, because it is longer than 32,768 bytes.]"
		text = cutText(text, maxStepMessageBytes-len(cut)) + cut
	}
	return text, nil
}

// writeInputs adds the reason of the last refusal of a step, and the results that the step builds on.
func writeInputs(ctx context.Context, q RowsQuerier, b *strings.Builder, r run, step *webv1.WorkflowStep) error {
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return err
	}
	branches, err := stepBranches(ctx, q, r)
	if err != nil {
		return err
	}
	for _, other := range r.workflow.GetSteps() {
		if slices.Contains(other.GetAfter(), step.GetId()) && other.GetDecision() && attempts[other.GetId()].state == "failed" {
			b.WriteString("\n\nThe step " + other.GetName() + " refused the last result: " + attempts[other.GetId()].result)
		}
	}
	for _, id := range step.GetAfter() {
		before := Step(r.workflow, id)
		if !givesResult(r.workflow, before, step) {
			b.WriteString("\n\nThe step " + before.GetName() + " is done. The workflow does not give its result to this agent.")
			continue
		}
		b.WriteString("\n\nThe result of the step " + before.GetName())
		if branches[id].name != "" {
			b.WriteString(", with its work on the branch " + branches[id].name)
		}
		b.WriteString(":\n" + attempts[id].result)
	}
	return nil
}

// givesResult reports whether the agent of a step may read the result of an earlier one. Everybody may
// read what the owner decided and what a started workflow returned. A step that starts a workflow gives it
// the results of the steps that it follows.
func givesResult(w *webv1.Workflow, before, step *webv1.WorkflowStep) bool {
	return before.GetAgent() == "" || step.GetWorkflow() != "" || readsResults(Place(w, step.GetAgent()), before.GetAgent())
}
