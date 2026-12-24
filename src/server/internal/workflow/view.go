package workflow

import (
	"context"
	"slices"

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

// runView returns the newest run of a project as the website shows it.
func runView(ctx context.Context, tx *store.ReadTx, projectID string) (*webv1.WorkflowRun, bool, error) {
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
		view.Steps = append(view.Steps, &webv1.WorkflowRunStep{Id: step.GetId(), Name: step.GetName(), State: stepStates[now.state],
			Attempt: uint32(now.number), AgentId: now.agent, Result: now.result, OwnerDecides: step.GetAgent() == ""})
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
		targets, err := actionTargets(ctx, tx, projectID)
		if err != nil {
			return nil, false, err
		}
		revoked, err := revokedDiagnostics(ctx, tx, r, agents)
		if err != nil {
			return nil, false, err
		}
		grants, err := grantDiagnostics(ctx, tx, r.workflow, projectID)
		if err != nil {
			return nil, false, err
		}
		view.Diagnostics = slices.Concat(revoked, Diagnose(r.workflow, profiles, targets), grants)
	}
	return view, true, nil
}
