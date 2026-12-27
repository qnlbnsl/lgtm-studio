package workflow

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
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
	list.StepName, list.StepState, err = pressing(ctx, q, r)
	return list, err
}

// pressing returns the step of a run that says most about it: one that stands still or waits for the owner
// before one that works. It looks into the runs that the steps started.
func pressing(ctx context.Context, q RowsQuerier, r run) (name string, state webv1.WorkflowStepState, err error) {
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return "", 0, err
	}
	order := []webv1.WorkflowStepState{webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED, webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION,
		webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING, webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED}
	best := len(order)
	for _, step := range r.workflow.GetSteps() {
		now := attempts[step.GetId()]
		stepName := step.GetName()
		stepState, _, _ := now.shown()
		if step.GetWorkflow() != "" && now.state == "working" {
			c, found, err := childAt(ctx, q, r.id, step.GetId(), now.number)
			if err != nil {
				return "", 0, err
			}
			if found {
				if stepName, stepState, err = pressing(ctx, q, c); err != nil {
					return "", 0, err
				}
			}
		}
		if i := slices.Index(order, stepState); i >= 0 && i < best {
			best, name, state = i, stepName, stepState
		}
	}
	return name, state, nil
}

// runView returns the newest run of a project as the website shows it, with the runs that its steps started.
func (s *Service) runView(ctx context.Context, tx *store.ReadTx, projectID string) (*webv1.WorkflowRun, bool, error) {
	r, found, err := newestRun(ctx, tx, projectID)
	if err != nil || !found {
		return nil, false, err
	}
	sharesMap, err := s.sharesMap(ctx, tx, projectID)
	if err != nil {
		return nil, false, err
	}
	project, err := available(ctx, tx, projectID, sharesMap)
	if err != nil {
		return nil, false, err
	}
	t := &tree{}
	if err := tx.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id = $1", projectID).Scan(&t.repositoryID); err != nil {
		return nil, false, err
	}
	view, err := s.viewOf(ctx, tx, r, project, t, nil)
	return view, err == nil, err
}

// viewOf returns one run with the runs under it. line holds the workflows above it.
func (s *Service) viewOf(ctx context.Context, tx *store.ReadTx, r run, project *Available, t *tree, line []string) (*webv1.WorkflowRun, error) {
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
		return nil, err
	}
	now, err := held(ctx, tx, r.id, resourceAgent)
	if err != nil {
		return nil, err
	}
	view.AgentLimit, view.AgentsNow = uint32(limits[""]), uint32(now[""])
	for _, kind := range workLimits {
		most, err := readLimits(ctx, tx, r.id, kind.resource)
		if err != nil {
			return nil, err
		}
		if most[""] == 0 {
			continue
		}
		has, err := held(ctx, tx, r.id, kind.resource)
		if err != nil {
			return nil, err
		}
		view.Limits = append(view.Limits, &webv1.WorkflowRunLimit{Kind: kind.wire, Limit: uint32(most[""]), Now: uint32(has[""])})
	}
	rows, err := tx.Query(ctx, `
SELECT p.place, p.profile_id, p.profile_scope, p.profile_repository_id, p.profile_version, p.body,
    EXISTS (SELECT 1 FROM definitions d WHERE d.kind = 'agent' AND d.scope = p.profile_scope AND d.repository_id = p.profile_repository_id
        AND d.id = p.profile_id AND d.version = p.profile_version AND d.state = 'revoked')
FROM workflow_run_agents p WHERE p.run_id = $1`, r.id)
	if err != nil {
		return nil, err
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
			return nil, err
		}
		p, err := parseProfile(body)
		if err != nil {
			return nil, err
		}
		a.Profile, a.ProfileVersion, a.ProfileName, a.Limit, a.Now = refOf("agent", scope, repositoryID, id), uint32(version), p.GetName(), uint32(limits[a.Id]), uint32(now[a.Id])
		profiles[a.Id], agents[a.Id] = p, a
	}
	if err := rows.Err(); err != nil {
		return nil, err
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
		return nil, err
	}
	waiting, err := Waiting(ctx, tx, r.id)
	if err != nil {
		return nil, err
	}
	staying, err := stayingAgents(ctx, tx, r.id)
	if err != nil {
		return nil, err
	}
	for _, step := range r.workflow.GetSteps() {
		now := attempts[step.GetId()]
		state, agent, result := now.shown()
		var refusal *Refusal
		var public *connect.Error
		again := r.beginsAgain(ctx, tx, step, now)
		if again != nil && !errors.As(again, &refusal) && !errors.As(again, &public) {
			return nil, again
		}
		shown := &webv1.WorkflowRunStep{Id: step.GetId(), Name: step.GetName(), State: state, Attempt: uint32(now.number), AgentId: agent, Result: result,
			OwnerDecides: step.GetAgent() == "" && step.GetWorkflow() == "", CanStartAgain: again == nil}
		if step.GetWorkflow() != "" {
			shown.WorkflowName = step.GetWorkflow()
			c, found, err := childAt(ctx, tx, r.id, step.GetId(), now.number)
			if err != nil {
				return nil, err
			}
			if found {
				if shown.Run, err = s.viewOf(ctx, tx, c, project, t, append(slices.Clone(line), r.workflowID)); err != nil {
					return nil, err
				}
				shown.WorkflowName = c.workflow.GetName()
			} else if w, err := t.find(ctx, tx, step.GetWorkflow()); err != nil {
				return nil, err
			} else if w.workflow != nil {
				shown.WorkflowName = w.workflow.GetName()
			}
		}
		if r.state == "open" {
			shown.WaitsFor, shown.Resolver = waitOf(r, step, attempts, shown, waiting)
		}
		if why := staying[numberedStep{step.GetId(), now.number}]; why != "" && shown.WaitsFor == "" {
			shown.WaitsFor, shown.Resolver = why, resolverOwner
		}
		view.Steps = append(view.Steps, shown)
	}
	for _, w := range waiting {
		view.Queue = append(view.Queue, &webv1.QueuedStart{Id: w.ID, Agent: w.Place, ProfileName: profiles[w.Place].GetName(), Work: w.words(r.workflow),
			Reason: w.Reason, QueuedAt: timestamppb.New(w.At)})
	}
	if r.state == "open" {
		grants, err := grantDiagnostics(ctx, tx, r.workflow, r.projectID)
		if err != nil {
			return nil, err
		}
		inForce := maps.Clone(profiles)
		maps.DeleteFunc(inForce, func(place string, _ *webv1.AgentProfile) bool { return agents[place].GetRevoked() })
		below, err := t.diagnose(ctx, tx, r.workflow, inForce, project, line, func(step string) bool { return attempts[step].state == "working" || attempts[step].state == "done" })
		if err != nil {
			return nil, err
		}
		view.Diagnostics = slices.Concat(revokedDiagnostics(r, agents), Diagnose(r.workflow, profiles, project), below, grants)
	}
	return view, nil
}

// numberedStep is one attempt of a step.
type numberedStep struct {
	step    string
	attempt int
}

// stayingAgents returns the finished agents of a run that keep their place, because their runner refused the
// stop for what the terminal holds. An agent without a step of its own counts for the step that it works for.
func stayingAgents(ctx context.Context, q RowsQuerier, runID string) (map[numberedStep]string, error) {
	rows, err := q.Query(ctx, `SELECT w.agent_id, w.step_id, w.attempt, a.name, w.stop_refused FROM workflow_assignments w JOIN agents a ON a.id = w.agent_id
WHERE w.run_id = $1 AND w.stop_refused <> '' AND a.state = 'idle' ORDER BY w.agent_id`, runID)
	if err != nil {
		return nil, err
	}
	type refused struct {
		Agent, Step string
		Attempt     int
		Name, Holds string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[refused])
	if err != nil {
		return nil, err
	}
	staying := map[numberedStep]string{}
	for _, w := range list {
		a := &Assignment{AgentID: w.Agent, RunID: runID, StepID: w.Step, Attempt: w.Attempt}
		step, number, err := a.workedFor(ctx, q)
		if err != nil {
			return nil, err
		}
		staying[numberedStep{step, number}] = "The agent " + w.Name + ". " + w.Holds
	}
	return staying, nil
}

// waitOf returns what a step of an open run waits for, and who can end the wait. A step that started a
// workflow waits for the step below that a person has to look at, or else for a start below that waits.
func waitOf(r run, step *webv1.WorkflowStep, attempts map[string]attempt, shown *webv1.WorkflowRunStep, waiting []QueuedStart) (waitsFor, resolver string) {
	switch shown.GetState() {
	case webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED:
		return shown.GetResult(), resolverOwner
	case webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DECISION:
		return "The owner's decision.", resolverOwner
	case webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED:
		for _, w := range waiting {
			if id, _, ok := w.StepOf(); ok && id == step.GetId() || w.First() && step == r.workflow.GetSteps()[0] {
				return w.Reason, ""
			}
		}
	case webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING:
		if shown.GetRun() == nil {
			return "", ""
		}
		waitsFor = "The workflow " + shown.GetWorkflowName() + "."
		for _, below := range shown.GetRun().GetSteps() {
			if below.GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_DONE {
				continue
			}
			why := "The step " + below.GetName() + " of the workflow " + shown.GetWorkflowName() + ". " + below.GetWaitsFor()
			if below.GetResolver() != "" {
				return why, below.GetResolver()
			}
			// A start that waits says why, over every level. A step whose own run works says nothing more.
			if below.GetState() == webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED ||
				below.GetRun().GetState() == webv1.WorkflowRunState_WORKFLOW_RUN_STATE_OPEN && below.GetWaitsFor() != "The workflow "+below.GetWorkflowName()+"." {
				waitsFor = why
			}
		}
		return waitsFor, ""
	case webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WAITING:
		var names []string
		for _, id := range step.GetAfter() {
			if attempts[id].state != "done" {
				names = append(names, Step(r.workflow, id).GetName())
			}
		}
		if len(names) == 1 {
			return "The step " + names[0] + ".", ""
		}
		return "The steps " + strings.Join(names, ", ") + ".", ""
	}
	return "", ""
}
