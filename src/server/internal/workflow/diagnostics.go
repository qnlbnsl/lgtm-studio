package workflow

import (
	"context"
	"slices"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const resolverOwner = "the owner"

// work is one part of a workflow that one agent does: a step, a phase without blocks, or a block.
type work struct {
	id, name, place, phase string
	requires               []*webv1.WorkflowRequirement
}

// works lists every part of a workflow with the actions that it needs. Besides the declared actions,
// a step needs the tool that ends it, and a phase whose agent moves on needs the tool of the move.
func works(w *webv1.Workflow) []work {
	var list []work
	for _, step := range w.GetSteps() {
		if step.GetAgent() == "" {
			continue
		}
		requires := slices.Clone(step.GetRequires())
		end := "return_result"
		if step.GetDecision() {
			end = "decide_step"
		}
		if !slices.ContainsFunc(requires, func(r *webv1.WorkflowRequirement) bool { return r.GetAction() == end }) {
			requires = append(requires, &webv1.WorkflowRequirement{Action: end})
		}
		list = append(list, work{step.GetId(), step.GetName(), step.GetAgent(), step.GetId(), requires})
	}
	for _, phase := range w.GetPhases() {
		if len(phase.GetBlocks()) == 0 {
			requires := slices.Clone(phase.GetRequires())
			move := "move_sprint"
			if phase.GetScope() == webv1.PhaseScope_PHASE_SCOPE_PROJECT {
				move = "move_project"
			}
			if slices.Contains(Place(w, phase.GetAgent()).GetApproves(), phase.GetId()) && slices.ContainsFunc(w.GetMoves(), func(m *webv1.WorkflowMove) bool {
				return m.GetFromPhaseId() == phase.GetId() && m.GetBy() == webv1.MoveActor_MOVE_ACTOR_LEAD
			}) {
				requires = append(requires, &webv1.WorkflowRequirement{Action: move})
			}
			list = append(list, work{phase.GetId(), phase.GetName(), phase.GetAgent(), phase.GetId(), requires})
			continue
		}
		for _, block := range phase.GetBlocks() {
			list = append(list, work{block.GetId(), block.GetName(), block.GetAgent(), phase.GetId(), append(slices.Clone(phase.GetRequires()), block.GetRequires()...)})
		}
	}
	return list
}

func missingProfile(w *webv1.Workflow, place string) *webv1.WorkflowDiagnostic {
	profile := Place(w, place).GetProfile()
	return &webv1.WorkflowDiagnostic{Agent: place, ProfileId: profile, Action: "profile", Target: profile, Resolver: resolverOwner,
		Sentence: "The agent " + place + " uses the profile " + profile + ", which does not exist or is not approved. The owner can add it or approve it."}
}

// diagnose compares one part of a workflow with the profile of its agent. targets reports whether
// the target of an action exists. It may be nil when the project is not known yet.
func diagnose(w *webv1.Workflow, part work, profile *webv1.AgentProfile, targets func(action, target string) bool) []*webv1.WorkflowDiagnostic {
	if profile == nil {
		d := missingProfile(w, part.place)
		d.StepId, d.StepName = part.id, part.name
		d.Sentence = "The step " + part.name + " cannot begin. " + d.Sentence
		return []*webv1.WorkflowDiagnostic{d}
	}
	var list []*webv1.WorkflowDiagnostic
	add := func(action, target, what, resolver string) {
		if slices.ContainsFunc(list, func(d *webv1.WorkflowDiagnostic) bool { return d.GetAction() == action && d.GetTarget() == target }) {
			return
		}
		list = append(list, &webv1.WorkflowDiagnostic{StepId: part.id, StepName: part.name, Agent: part.place, ProfileId: profile.GetId(),
			Action: action, Target: target, Resolver: resolver, Sentence: "The step " + part.name + " cannot begin: " + what})
	}
	of := ""
	for _, r := range part.requires {
		action, target := r.GetAction(), r.GetTarget()
		of = ""
		if target != "" {
			of = " for " + target
		}
		permission, tool := agentactions.Of(action)
		switch {
		case !tool && !slices.Contains(profile.GetPermissions(), action):
			add(action, target, "the profile "+profile.GetName()+" lacks the permission "+action+of+". The owner can add it to the profile.", resolverOwner)
			continue
		case tool && !slices.Contains(profile.GetTools(), action):
			add(action, target, "the profile "+profile.GetName()+" lacks the tool "+action+of+". The owner can add it to the profile.", resolverOwner)
			continue
		case tool && !slices.Contains(profile.GetPermissions(), permission):
			add(permission, target, "the profile "+profile.GetName()+" has the tool "+action+" and lacks its permission "+permission+of+". The owner can add it to the profile.", resolverOwner)
			continue
		}
		if target == "" {
			continue
		}
		switch action {
		case "start_worker":
			if !slices.Contains(Place(w, part.place).GetStarts(), target) {
				add(action, target, "the workflow does not let the agent "+part.place+" start the agent "+target+". The owner can change the workflow.", resolverOwner)
			}
		case "run_action", agentactions.ActionsRun:
			if targets != nil && !targets(action, target) {
				add(action, target, "the repository has no action "+target+". Someone who can change the repository can add it.", "someone who can change the repository")
			}
		}
	}
	return list
}

// Diagnose returns the parts of a workflow that the profiles of its agents cannot do. profiles gives
// the profile of each place.
func Diagnose(w *webv1.Workflow, profiles map[string]*webv1.AgentProfile, targets func(action, target string) bool) []*webv1.WorkflowDiagnostic {
	list := []*webv1.WorkflowDiagnostic{}
	for _, part := range works(w) {
		list = append(list, diagnose(w, part, profiles[part.place], targets)...)
	}
	return list
}

// actionTargets reports whether the repository of a project has an action of a name or a path. It
// reads the listing that the server keeps. Before the first listing it knows nothing and blocks
// nothing.
func actionTargets(ctx context.Context, q RowsQuerier, projectID string) (func(action, target string) bool, error) {
	rows, err := q.Query(ctx, `
SELECT f.path, f.name FROM projects p JOIN action_files f ON f.scope IN ('project:' || p.id, 'repository:' || p.repository_id) WHERE p.id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]bool{}
	for rows.Next() {
		var path, name string
		if err := rows.Scan(&path, &name); err != nil {
			return nil, err
		}
		known[path], known[name] = true, true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var listed bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM projects p JOIN action_listings l ON l.scope IN ('project:' || p.id, 'repository:' || p.repository_id) WHERE p.id = $1)`,
		projectID).Scan(&listed); err != nil {
		return nil, err
	}
	return func(_, target string) bool { return !listed || known[target] }, nil
}

// CheckStep refuses the work of an agent on a step, or on the phase of a sprint or a project, when
// its pinned profile lacks an action of that part. An empty identifier checks nothing. It runs
// before a start, on a resume, and again when the agent ends the step.
func (a *Assignment) CheckStep(ctx context.Context, q RowsQuerier, id string) error {
	if a == nil || a.RunID == "" || id == "" {
		return nil
	}
	for _, part := range works(a.run.workflow) {
		if part.place != a.PlaceID || part.phase != id && part.id != id {
			continue
		}
		targets, err := actionTargets(ctx, q, a.run.projectID)
		if err != nil {
			return err
		}
		if problems := diagnose(a.run.workflow, part, a.Profile, targets); len(problems) > 0 {
			return notAssigned(problems[0].GetSentence())
		}
	}
	return nil
}

// CheckNow checks the part of the workflow that the agent is on: its own step, the phase of the
// sprint, or the phase of the project.
func (a *Assignment) CheckNow(ctx context.Context, q RowsQuerier, sprintID string) error {
	if err := a.Current(); err != nil {
		return err
	}
	if a.RunID == "" {
		return nil
	}
	id := a.StepID
	if id == "" {
		if err := q.QueryRow(ctx, `
SELECT coalesce((SELECT phase_id FROM sprints WHERE id = $1), (SELECT phase_id FROM project_stages WHERE project_id = $2), '')`,
			sprintID, a.run.projectID).Scan(&id); err != nil {
			return err
		}
	}
	return a.CheckStep(ctx, q, id)
}
