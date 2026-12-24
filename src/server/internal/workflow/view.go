package workflow

import (
	"context"
	"errors"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var runStates = map[string]webv1.WorkflowRunState{
	"open": webv1.WorkflowRunState_WORKFLOW_RUN_STATE_OPEN, "finished": webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED,
	"stopped": webv1.WorkflowRunState_WORKFLOW_RUN_STATE_STOPPED,
}

var stepStates = map[string]webv1.WorkflowStepState{
	"": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WAITING, "queued": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED,
	"working": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING, "decision": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION,
	"done": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DONE, "blocked": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED,
	"failed": webv1.WorkflowStepState_WORKFLOW_STEP_STATE_FAILED,
}

// shown is the state of an attempt as a person sees it. A step whose agent ended without a result
// stands still, and an attempt that counts for nothing waits for its next one.
func (a attempt) shown() (state webv1.WorkflowStepState, agent, result string) {
	switch {
	case a.deserted():
		return webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED, a.agent, strings.TrimSpace("The agent " + a.agentState + " before it returned a result. " + a.result)
	case a.state == "working":
		return webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING, a.agent, ""
	case a.state == "void":
		return webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WAITING, "", ""
	}
	return stepStates[a.state], a.agent, a.result
}

// ProjectRun returns the state of a project's newest run for the list of projects: the run's own
// state, and the step that says most about it. A workflow with phases has none, because the project's
// phase says it.
func ProjectRun(ctx context.Context, q RowsQuerier, projectID string) (*webv1.ProjectRun, error) {
	r, found, err := newestRun(ctx, q, projectID)
	if err != nil || !found || len(r.workflow.GetSteps()) == 0 {
		return nil, err
	}
	list := &webv1.ProjectRun{State: runStates[r.state]}
	if r.state != "open" {
		return list, nil
	}
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return nil, err
	}
	order := []webv1.WorkflowStepState{webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED, webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION,
		webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING, webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED}
	best := len(order)
	for _, step := range r.workflow.GetSteps() {
		state, _, _ := attempts[step.GetId()].shown()
		if i := slices.Index(order, state); i >= 0 && i < best {
			best, list.StepName, list.StepState = i, step.GetName(), state
		}
	}
	return list, nil
}

// runView returns the newest run of a project as the website shows it.
func (s *Service) runView(ctx context.Context, tx *store.ReadTx, projectID string) (*webv1.WorkflowRun, bool, error) {
	r, found, err := newestRun(ctx, tx, projectID)
	if err != nil || !found {
		return nil, false, err
	}
	view := &webv1.WorkflowRun{
		Id: r.id, ProjectId: r.projectID, Number: uint32(r.number), Workflow: refOf("workflow", r.scope, r.repoID, r.workflowID),
		WorkflowVersion: r.version, WorkflowName: r.workflow.GetName(), State: runStates[r.state], ParentRunId: r.parentRun, ParentStepId: r.parentStep,
		ParentAttempt: uint32(r.parentAttempt), StartedAt: timestamppb.New(r.startedAt),
	}
	if r.endedAt != nil {
		view.EndedAt = timestamppb.New(*r.endedAt)
	}
	limits, err := readLimits(ctx, tx, r.id, resourceAgent)
	if err != nil {
		return nil, false, err
	}
	now, err := held(ctx, tx, r.id, resourceAgent)
	if err != nil {
		return nil, false, err
	}
	view.AgentLimit, view.AgentsNow = uint32(limits[""]), uint32(now[""])
	rows, err := tx.Query(ctx, `
SELECT p.place, p.profile_id, p.profile_scope, p.profile_repository_id, p.profile_version, p.body,
    EXISTS (SELECT 1 FROM definitions d WHERE d.kind = 'agent' AND d.scope = p.profile_scope AND d.repository_id = p.profile_repository_id
        AND d.id = p.profile_id AND d.version = p.profile_version AND d.state = 'revoked')
FROM workflow_run_agents p WHERE p.run_id = $1`, r.id)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	profiles := map[string]*webv1.AgentProfile{}
	agents := map[string]*webv1.WorkflowRunAgent{}
	for rows.Next() {
		a := &webv1.WorkflowRunAgent{}
		var id, scope, repositoryID string
		var version int32
		var body []byte
		if err := rows.Scan(&a.Id, &id, &scope, &repositoryID, &version, &body, &a.Revoked); err != nil {
			return nil, false, err
		}
		p, err := parseProfile(body)
		if err != nil {
			return nil, false, err
		}
		a.Profile, a.ProfileVersion, a.ProfileName, a.Limit, a.Now = refOf("agent", scope, repositoryID, id), uint32(version), p.GetName(), uint32(limits[a.Id]), uint32(now[a.Id])
		profiles[a.Id], agents[a.Id] = p, a
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	for _, place := range r.workflow.GetAgents() {
		a := agents[place.GetId()]
		if a == nil {
			a = &webv1.WorkflowRunAgent{Id: place.GetId(), ProfileName: place.GetProfile()}
		}
		view.Agents = append(view.Agents, a)
	}
	attempts, err := readAttempts(ctx, tx, r.id)
	if err != nil {
		return nil, false, err
	}
	for _, step := range r.workflow.GetSteps() {
		now := attempts[step.GetId()]
		state, agent, result := now.shown()
		var refusal *Refusal
		var public *connect.Error
		again := r.beginsAgain(ctx, tx, step, now)
		if again != nil && !errors.As(again, &refusal) && !errors.As(again, &public) {
			return nil, false, again
		}
		view.Steps = append(view.Steps, &webv1.WorkflowRunStep{Id: step.GetId(), Name: step.GetName(), State: state,
			Attempt: uint32(now.number), AgentId: agent, Result: result, OwnerDecides: step.GetAgent() == "", CanStartAgain: again == nil})
	}
	waiting, err := Waiting(ctx, tx, r.id)
	if err != nil {
		return nil, false, err
	}
	for _, w := range waiting {
		view.Queue = append(view.Queue, &webv1.QueuedStart{Id: w.ID, Agent: w.Place, ProfileName: profiles[w.Place].GetName(), Work: w.words(r.workflow),
			Reason: w.Reason, QueuedAt: timestamppb.New(w.At)})
	}
	if r.state == "open" {
		sharesMap, err := s.sharesMap(ctx, tx, projectID)
		if err != nil {
			return nil, false, err
		}
		project, err := available(ctx, tx, projectID, sharesMap)
		if err != nil {
			return nil, false, err
		}
		grants, err := grantDiagnostics(ctx, tx, r.workflow, projectID)
		if err != nil {
			return nil, false, err
		}
		view.Diagnostics = slices.Concat(revokedDiagnostics(r, agents), Diagnose(r.workflow, profiles, project), grants)
	}
	return view, true, nil
}
