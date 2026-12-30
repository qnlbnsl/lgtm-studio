package workflow

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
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

// StartProblem names the step, the profile and the machine of a waiting start that the machine or its
// accounts do not allow now, with the cause and who can change it.
func StartProblem(ctx context.Context, q Querier, w QueuedStart, cause string) (string, error) {
	r, found, err := readRun(ctx, q, w.RunID)
	if err != nil || !found {
		return cause, err
	}
	var machine string
	if err := q.QueryRow(ctx, "SELECT coalesce((SELECT name FROM machines WHERE id = $1), '')", w.MachineID).Scan(&machine); err != nil {
		return "", err
	}
	id, _, isStep := w.StepOf()
	if steps := r.workflow.GetSteps(); !isStep && len(steps) > 0 {
		id = steps[0].GetId()
	}
	return startProblem(ctx, q, r, id, w.Place, machine, cause)
}

// FirstStartProblem is StartProblem for the first start of a new project. It is empty for a workflow
// without steps.
func FirstStartProblem(ctx context.Context, q Querier, projectID, machine, cause string) (string, error) {
	r, found, err := newestFirstRun(ctx, q, projectID)
	if err != nil || !found || len(r.workflow.GetSteps()) == 0 {
		return "", err
	}
	step := r.workflow.GetSteps()[0]
	return startProblem(ctx, q, r, step.GetId(), step.GetAgent(), machine, cause)
}

func startProblem(ctx context.Context, q Querier, r run, stepID, place, machine, cause string) (string, error) {
	what := "The agent " + place
	if step := Step(r.workflow, stepID); step != nil {
		what = "The step " + step.GetName()
	}
	name := Place(r.workflow, place).GetProfile()
	var body []byte
	err := q.QueryRow(ctx, "SELECT body FROM workflow_run_agents WHERE run_id = $1 AND place = $2", r.id, place).Scan(&body)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if p, err := parseProfile(body); err == nil {
		name = p.GetName()
	}
	return what + " cannot begin on the machine " + machine + " with the profile " + name + ". " + cause +
		" The owner can change the models, the accounts or the harnesses of the machine.", nil
}

// Available is what a project offers to the actions that the parts of its workflow name.
type Available struct {
	// NoRepository is true for a project without a repository, which has nothing of the below.
	NoRepository bool
	// Map is true when the owner shares the architecture map with the project's agents.
	Map bool
	// Actions are the names and paths of the repository's actions. It is nil until Studio read them.
	Actions map[string]bool
	// Suites are the suites of the repository's test definition. It is nil without a definition.
	Suites map[string]bool
	// ReadOnly is true for a start at the read-only level.
	ReadOnly bool
}

const readOnlyStart = "this start is at the read-only level. The owner can choose a higher permission level for the project and for new agents."

const (
	resolverRepository = "someone who can change the repository"
	resolverMachine    = "someone who can connect the machine"
)

// lacks returns why a project does not offer an action now, and who can change that, or empty texts.
func (p *Available) lacks(permission, target string) (what, resolver string) {
	if missing := map[string]string{agentactions.MapRead: "architecture map", agentactions.ActionsRun: "actions", agentactions.TestsRun: "tests"}[permission]; missing != "" && p.NoRepository {
		return "a project without a repository has no " + missing + ". The owner can start the project with a repository, or choose another workflow.", resolverOwner
	}
	switch permission {
	case agentactions.RepositoryWrite:
		if p.ReadOnly {
			return readOnlyStart, resolverOwner
		}
	case agentactions.MapRead:
		if !p.Map {
			return "the project does not share its architecture map with agents. The owner can share the map in the repository's settings.", resolverOwner
		}
	case agentactions.ActionsRun:
		switch {
		case target == "" || p.Actions[target]:
		case p.Actions == nil:
			return "Studio has not read the repository's actions, so it does not know " + target + ". Studio reads them while the repository's machine is connected.", resolverMachine
		default:
			return "the repository has no action " + target + ". Someone who can change the repository can add it.", resolverRepository
		}
	case agentactions.TestsRun:
		switch {
		case target == "" || p.Suites[target]:
		case p.Suites == nil:
			return "the repository has no approved test definition, so it has no test suite " + target + ". The owner can approve a definition with this suite.", resolverOwner
		default:
			return "the repository's test definition has no test suite " + target + ". Someone who can change the repository can add it, and the owner approves the change.", resolverRepository
		}
	}
	return "", ""
}

// diagnose compares one part of a workflow with what the start of its agent offers: the tools that the
// profile gives and that the project offers now. A nil project is not known yet and lacks nothing.
func diagnose(w *webv1.Workflow, part work, profile *webv1.AgentProfile, project *Available) []*webv1.WorkflowDiagnostic {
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
			add(action, target, "the profile "+profile.GetName()+" lacks the permission"+lacksPermission(profile, action, of), resolverOwner)
			continue
		case tool && !slices.Contains(profile.GetTools(), action):
			add(action, target, "the profile "+profile.GetName()+" lacks the tool "+action+of+". The owner can add it to the profile.", resolverOwner)
			continue
		case tool && !slices.Contains(profile.GetPermissions(), permission):
			add(permission, target, "the profile "+profile.GetName()+" has the tool "+action+" and lacks its permission"+lacksPermission(profile, permission, of), resolverOwner)
			continue
		}
		if !tool {
			permission = action
		}
		if action == "start_worker" && target != "" && !slices.Contains(Place(w, part.place).GetStarts(), target) {
			add(action, target, "the workflow does not let the agent "+part.place+" start the agent "+target+". The owner can change the workflow.", resolverOwner)
		} else if project != nil {
			if what, resolver := project.lacks(permission, target); what != "" {
				add(action, target, "the profile "+profile.GetName()+" needs "+action+of+", and "+what, resolver)
			}
		}
	}
	return list
}

// Diagnose returns the parts of a workflow that the profiles of its agents cannot do, and the agents
// whose folder their profile may not read. profiles gives the profile of each place.
func Diagnose(w *webv1.Workflow, profiles map[string]*webv1.AgentProfile, project *Available) []*webv1.WorkflowDiagnostic {
	list := []*webv1.WorkflowDiagnostic{}
	for _, part := range works(w) {
		list = append(list, diagnose(w, part, profiles[part.place], project)...)
	}
	for _, place := range w.GetAgents() {
		p := startedPlace(w, place.GetId(), profiles[place.GetId()])
		reason := p.unreadable()
		if reason == "" && p.sharesCheckout() {
			reason = withoutLeadCheckout(w, p, profiles)
		}
		if reason != "" {
			list = append(list, &webv1.WorkflowDiagnostic{Agent: place.GetId(), ProfileId: place.GetProfile(), Action: agentactions.RepositoryRead,
				Target: "the lead's checkout", Resolver: resolverOwner, Sentence: reason})
		}
	}
	return list
}

// withoutLeadCheckout returns why an agent that shares its lead's checkout cannot start, or an empty
// text: a lead of it works in a private folder. The project's own lead is in the project's folder.
func withoutLeadCheckout(w *webv1.Workflow, p *StartedPlace, profiles map[string]*webv1.AgentProfile) string {
	for i, lead := range w.GetAgents() {
		profile := profiles[lead.GetId()]
		if i == 0 || profile == nil || !slices.Contains(lead.GetStarts(), p.ID) || startedPlace(w, lead.GetId(), profile).Folder != webv1.AgentFolder_AGENT_FOLDER_NONE {
			continue
		}
		return "The workflow gives the agent " + p.ID + " its lead's checkout, and its lead " + lead.GetId() +
			" works in a private folder without the repository. The owner can give one of the two another folder in the workflow, and the lead's profile needs " +
			agentactions.RepositoryRead + " for a checkout."
	}
	return ""
}

// available reads what a project offers now. The architecture map comes from the caller, because
// another part keeps the owner's consent.
func available(ctx context.Context, q RowsQuerier, projectID string, sharesMap bool) (*Available, error) {
	p := &Available{Map: sharesMap}
	if err := q.QueryRow(ctx, "SELECT coalesce((SELECT r.scratch FROM projects p JOIN repositories r ON r.id = p.repository_id WHERE p.id = $1), false)",
		projectID).Scan(&p.NoRepository); err != nil || p.NoRepository {
		return p, err
	}
	var listed bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM projects p JOIN action_listings l ON l.scope IN ('project:' || p.id, 'repository:' || p.repository_id) WHERE p.id = $1)`,
		projectID).Scan(&listed); err != nil {
		return nil, err
	}
	if listed {
		p.Actions = map[string]bool{}
	}
	rows, err := q.Query(ctx, `
SELECT f.path, f.name FROM projects p JOIN action_files f ON f.scope IN ('project:' || p.id, 'repository:' || p.repository_id) WHERE p.id = $1`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var path, name string
		if err := rows.Scan(&path, &name); err != nil {
			return nil, err
		}
		if listed {
			p.Actions[path], p.Actions[name] = true, true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The owner's approved definition comes first. Without one, Studio's preset for the repository runs.
	var text string
	err = q.QueryRow(ctx, `
SELECT coalesce(d.definition, r.definition, '') FROM projects p LEFT JOIN test_definitions d ON d.repository_id = p.repository_id
LEFT JOIN test_repository_presets r ON r.repository_id = p.repository_id WHERE p.id = $1`, projectID).Scan(&text)
	if err != nil || text == "" {
		return p, err
	}
	definition, err := testdefinition.Parse(text)
	if err != nil {
		// A definition that cannot be read has no suite, as for a test run.
		return p, nil
	}
	p.Suites = map[string]bool{}
	for _, suite := range definition.Suites {
		p.Suites[suite.Key] = true
	}
	return p, nil
}

// checkPart refuses the work of an agent on a step, or on the phase of a sprint or a project, when
// its start does not offer an action of that part. An empty identifier checks nothing. It runs before
// every start, the first one and a resume.
func (a *Assignment) checkPart(ctx context.Context, q RowsQuerier, id string, sharesMap, readOnly bool) error {
	if a == nil || a.RunID == "" || id == "" {
		return nil
	}
	for _, part := range works(a.run.workflow) {
		if part.place != a.PlaceID || part.phase != id && part.id != id {
			continue
		}
		project, err := available(ctx, q, a.run.projectID, sharesMap)
		if err != nil {
			return err
		}
		project.ReadOnly = readOnly
		if problems := diagnose(a.run.workflow, part, a.Profile, project); len(problems) > 0 {
			refusal := &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, Sentence: problems[0].GetSentence()}
			refusal.Passes = problems[0].GetResolver() == resolverMachine
			return refusal
		}
	}
	return nil
}

// checkNow checks the part of the workflow that the agent is on: its own step, the phase of the
// sprint, or the phase of the project.
func (a *Assignment) checkNow(ctx context.Context, q RowsQuerier, sprintID string, sharesMap, readOnly bool) error {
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
	return a.checkPart(ctx, q, id, sharesMap, readOnly)
}

// CheckLevel refuses a workflow for a project whose level does not let a step do what the step
// requires. The level that the owner chooses for a project is the most that an agent of its run gets. The
// check covers the workflows that the steps start too, over every level.
func CheckLevel(ctx context.Context, q RowsQuerier, projectID string, level webv1.PermissionLevel) error {
	r, found, err := newestRun(ctx, q, projectID)
	if err != nil || !found || level > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return err
	}
	t := &tree{}
	if err := q.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id = $1", projectID).Scan(&t.repositoryID); err != nil {
		return err
	}
	return t.checkReads(ctx, q, r.workflow, nil)
}

// checkReads refuses a workflow with a step that writes. line has the workflows above it.
func (t *tree) checkReads(ctx context.Context, q RowsQuerier, w *webv1.Workflow, line []string) error {
	of := ""
	if len(line) > 0 {
		of = " of the workflow " + w.GetName()
	}
	line = append(slices.Clone(line), w.GetId())
	for _, step := range w.GetSteps() {
		if step.GetWorkflow() == "" {
			continue
		}
		below, err := t.find(ctx, q, step.GetWorkflow())
		if err != nil {
			return err
		}
		// A step that starts nothing says so itself.
		if startable(step.GetWorkflow(), below.workflow, line) != "" {
			continue
		}
		if err := t.checkReads(ctx, q, below.workflow, line); err != nil {
			return err
		}
	}
	for _, part := range works(w) {
		for _, needed := range part.requires {
			what := needed.GetAction()
			if permission, tool := agentactions.Of(what); tool && permission == agentactions.RepositoryWrite {
				what += " with the permission " + permission
			} else if what != agentactions.RepositoryWrite {
				continue
			}
			return notAssigned("The step " + part.name + of + " cannot begin: it needs " + what +
				", and the level of the project is read-only. The owner can choose a higher level, or another workflow.")
		}
	}
	return nil
}
