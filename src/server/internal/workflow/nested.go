package workflow

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A step can start another workflow. Its run is a child: it is bound to one attempt of the step, works
// for the same project, and ends that attempt with its own result. One rule holds in every write: an open
// child has an open parent whose attempt works. What ends the attempt or the run above therefore ends the
// child in the same write.

// maxRunDepth is the most runs in one line, from the run that a project started down.
const maxRunDepth = 4

// onlyStudio reports whether only Studio gives a workflow to a project.
func onlyStudio(id string) bool { return id == RepositoryImport || id == repositoryAgent }

// circular returns why no run can have a workflow under the workflows of a line, whatever version it is,
// or an empty text. The line goes from the top workflow down.
func circular(id string, line []string) string {
	names := strings.Join(append(slices.Clone(line), id), ", ")
	switch {
	case slices.Contains(line, id):
		return "the workflow " + id + " would start itself: " + names + ". The owner can change one of the workflows."
	case len(line) >= maxRunDepth:
		return fmt.Sprintf("the workflow %s would be level %d of %s, and Studio runs at most %d levels. The owner can change one of the workflows.", id, len(line)+1, names, maxRunDepth)
	}
	return ""
}

// startable returns why no step starts a workflow under the workflows of a line, or an empty text.
func startable(id string, w *webv1.Workflow, line []string) string {
	switch why := circular(id, line); {
	case why != "":
		return why
	case w == nil || onlyStudio(id):
		return "the workflow " + id + " does not exist or is not approved. The owner can add it or approve it."
	case len(w.GetSteps()) == 0:
		return "the workflow " + w.GetName() + " has phases, and a step starts only a workflow with steps. The owner can name another workflow."
	}
	return ""
}

// tree finds the workflows that start each other in a repository: those that change now, and the versions
// in force of the others.
type tree struct {
	repositoryID string
	changed      map[string]treeWorkflow
	// drafts also takes the proposed versions of the repository, before the versions in force.
	drafts bool
}

type treeWorkflow struct {
	workflow *webv1.Workflow
	ref      *webv1.DefinitionVersionRef
}

// treeOver is the tree with an unsaved workflow. A profile changes nothing in it.
func treeOver(k definitionKey, w *webv1.Workflow) *tree {
	t := &tree{repositoryID: k.repositoryID, changed: map[string]treeWorkflow{}, drafts: true}
	if w != nil {
		t.changed[k.id] = treeWorkflow{workflow: w}
	}
	return t
}

func (t *tree) find(ctx context.Context, q RowsQuerier, id string) (treeWorkflow, error) {
	if w, ok := t.changed[id]; ok {
		return w, nil
	}
	if t.drafts && t.repositoryID != "" {
		versions, err := readVersions(ctx, q, definitionKey{"workflow", "repository", t.repositoryID, id})
		if err != nil {
			return treeWorkflow{}, err
		}
		if d := edited(versions); d != nil {
			w, err := Parse(d.body)
			return treeWorkflow{w, d.versionRef()}, err
		}
	}
	e, found, err := findWorkflow(ctx, q, t.repositoryID, id)
	if err != nil || !found {
		return treeWorkflow{}, err
	}
	return treeWorkflow{e.Workflow, &webv1.DefinitionVersionRef{Ref: e.Ref, Version: e.Version}}, nil
}

// problem returns why the changed workflows cannot take effect: one of them would start itself, or the
// workflows would go deeper than runs do. It looks from every workflow of the repository, because a
// workflow above can become too deep by a change below it.
func (t *tree) problem(ctx context.Context, q RowsQuerier) (string, error) {
	if len(t.changed) == 0 {
		return "", nil
	}
	rows, err := q.Query(ctx, "SELECT DISTINCT id FROM definitions WHERE kind = 'workflow' AND (scope = 'global' OR scope = 'repository' AND repository_id = $1) ORDER BY id", t.repositoryID)
	if err != nil {
		return "", err
	}
	tops, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	for id := range t.changed {
		tops = append(tops, id)
	}
	slices.Sort(tops)
	known := map[string]*webv1.Workflow{}
	var walk func(id string, line []string, touched bool) (string, error)
	walk = func(id string, line []string, touched bool) (string, error) {
		_, own := t.changed[id]
		touched = touched || own
		if why := circular(id, line); why != "" {
			if !touched {
				why = ""
			}
			return why, nil
		}
		w, read := known[id]
		if !read {
			found, err := t.find(ctx, q, id)
			if err != nil {
				return "", err
			}
			w, known[id] = found.workflow, found.workflow
		}
		seen := map[string]bool{"": true}
		for _, step := range w.GetSteps() {
			if seen[step.GetWorkflow()] {
				continue
			}
			seen[step.GetWorkflow()] = true
			if why, err := walk(step.GetWorkflow(), append(slices.Clone(line), id), touched); err != nil || why != "" {
				return why, err
			}
		}
		return "", nil
	}
	for _, id := range slices.Compact(tops) {
		if why, err := walk(id, nil, false); err != nil {
			return "", err
		} else if why != "" {
			return strings.ToUpper(why[:1]) + why[1:], nil
		}
	}
	return "", nil
}

// starts returns the versions of the workflows that a workflow starts now, over every level.
func (t *tree) starts(ctx context.Context, q RowsQuerier, id string) ([]*webv1.DefinitionVersionRef, error) {
	var list []*webv1.DefinitionVersionRef
	seen := map[string]bool{id: true}
	for next := []string{id}; len(next) > 0; next = next[1:] {
		w, err := t.find(ctx, q, next[0])
		if err != nil {
			return nil, err
		}
		if next[0] != id && w.ref != nil {
			list = append(list, w.ref)
		}
		for _, step := range w.workflow.GetSteps() {
			if below := step.GetWorkflow(); below != "" && !seen[below] {
				seen[below] = true
				next = append(next, below)
			}
		}
	}
	return list, nil
}

// diagnose names what the steps of a workflow cannot start, and what the agents below cannot do with the
// permissions that the workflow above has. line holds the workflows above, and skip the steps that began.
func (t *tree) diagnose(ctx context.Context, q RowsQuerier, w *webv1.Workflow, profiles map[string]*webv1.AgentProfile, project *Available, line []string,
	skip func(step string) bool) ([]*webv1.WorkflowDiagnostic, error) {
	line = append(slices.Clone(line), w.GetId())
	allowed := slices.Clone(ownRun)
	for _, p := range profiles {
		allowed = append(allowed, p.GetPermissions()...)
	}
	var list []*webv1.WorkflowDiagnostic
	for _, step := range w.GetSteps() {
		if step.GetWorkflow() == "" || skip != nil && skip(step.GetId()) {
			continue
		}
		c, err := t.find(ctx, q, step.GetWorkflow())
		if err != nil {
			return nil, err
		}
		if why := startable(step.GetWorkflow(), c.workflow, line); why != "" {
			list = append(list, &webv1.WorkflowDiagnostic{StepId: step.GetId(), StepName: step.GetName(), Action: "workflow", Target: step.GetWorkflow(),
				Resolver: resolverOwner, Sentence: "The step " + step.GetName() + " cannot begin: " + why})
			continue
		}
		pinned, err := pinProfiles(ctx, q, t.repositoryID, c.workflow, allowed)
		if err != nil {
			return nil, err
		}
		below := map[string]*webv1.AgentProfile{}
		for place, p := range pinned {
			below[place] = p.profile
		}
		deeper, err := t.diagnose(ctx, q, c.workflow, below, project, line, nil)
		if err != nil {
			return nil, err
		}
		for _, d := range append(Diagnose(c.workflow, below, project), deeper...) {
			d.StepId, d.StepName = step.GetId(), step.GetName()
			d.Sentence = "In the workflow " + c.workflow.GetName() + " of the step " + step.GetName() + ": " + d.Sentence
			list = append(list, d)
		}
	}
	return list, nil
}

// lineOf returns the workflows of a run and of the runs above it, from the top one down.
func lineOf(ctx context.Context, q Querier, r run) ([]string, error) {
	line := []string{r.workflowID}
	for r.parentRun != "" {
		var err error
		if r, _, err = readRun(ctx, q, r.parentRun); err != nil {
			return nil, err
		}
		line = append(line, r.workflowID)
	}
	slices.Reverse(line)
	return line, nil
}

// child is what a step of a run starts: the version in force of its workflow, with the profile of each
// place as the child would keep it.
type child struct {
	Effective
	repositoryID string
	profiles     map[string]pinnedProfile
}

// childOf returns what a step starts now, or the refusal that says why it starts nothing. It is the one
// check before every start of a child, and the website asks it for the step that the owner can begin again.
func childOf(ctx context.Context, q RowsQuerier, r run, step *webv1.WorkflowStep) (child, error) {
	c := child{}
	if err := q.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id = $1", r.projectID).Scan(&c.repositoryID); err != nil {
		return c, err
	}
	line, err := lineOf(ctx, q, r)
	if err != nil {
		return c, err
	}
	if c.Effective, _, err = findWorkflow(ctx, q, c.repositoryID, step.GetWorkflow()); err != nil {
		return c, err
	}
	cannot := func(why string) error { return notAssigned("The step " + step.GetName() + " cannot begin: " + why) }
	if why := startable(step.GetWorkflow(), c.Workflow, line); why != "" {
		return c, cannot(why)
	}
	allowed, err := permissionsOf(ctx, q, r.id)
	if err != nil {
		return c, err
	}
	if c.profiles, err = pinProfiles(ctx, q, c.repositoryID, c.Workflow, allowed); err != nil {
		return c, err
	}
	first := c.Workflow.GetAgents()[0].GetId()
	if _, ok := c.profiles[first]; !ok {
		return c, cannot("in the workflow " + c.Workflow.GetName() + ", " + lowerFirst(missingProfile(c.Workflow, first).GetSentence()))
	}
	return c, nil
}

func lowerFirst(s string) string { return strings.ToLower(s[:1]) + s[1:] }

// newestFirstRun returns the run of the project's first agent: the newest run, or the run below it that its
// first step started.
func newestFirstRun(ctx context.Context, q Querier, projectID string) (run, bool, error) {
	r, found, err := newestRun(ctx, q, projectID)
	for err == nil && found && len(r.workflow.GetSteps()) > 0 && r.workflow.GetSteps()[0].GetWorkflow() != "" {
		r, found, err = childAt(ctx, q, r.id, r.workflow.GetSteps()[0].GetId(), 1)
	}
	return r, found, err
}

// firstRun returns the run whose first step the first agent of a project does: the given one, or the run
// that its first step starts here.
func (s *Service) firstRun(ctx context.Context, tx *store.Tx, r run) (run, error) {
	for {
		step := r.workflow.GetSteps()[0]
		if step.GetWorkflow() == "" {
			return r, nil
		}
		if _, err := tx.Exec(ctx, "INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, started_at) VALUES ($1, $2, 1, 'working', $3)", r.id, step.GetId(), s.now()); err != nil {
			return r, err
		}
		c, err := childOf(ctx, tx, r, step)
		if err != nil {
			return r, err
		}
		id, err := s.open(ctx, tx, r.projectID, c.Effective, c.profiles, stepRequest(r.id, step.GetId(), 1))
		if err != nil {
			return r, err
		}
		if r, _, err = readRun(ctx, tx, id); err != nil {
			return r, err
		}
	}
}

// startChild starts the workflow of a step for one attempt, in the write that begins the attempt. A
// repeated request for the attempt finds the run that is there.
func (s *Service) startChild(ctx context.Context, tx *store.Tx, r run, step *webv1.WorkflowStep, number int) error {
	parent := stepRequest(r.id, step.GetId(), number)
	var id string
	err := tx.QueryRow(ctx, "SELECT id FROM workflow_runs WHERE parent_run_id = $1 AND parent_step_id = $2 AND parent_attempt = $3 AND parent_request = $4",
		parent.runID, parent.stepID, parent.attempt, parent.request).Scan(&id)
	if err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	c, err := childOf(ctx, tx, r, step)
	if err != nil {
		return err
	}
	if id, err = s.open(ctx, tx, r.projectID, c.Effective, c.profiles, parent); err != nil {
		return err
	}
	started, _, err := readRun(ctx, tx, id)
	if err != nil {
		return err
	}
	return s.advance(ctx, tx, started)
}

// parentStep binds a child to the attempt of its parent and to the request that asked for it.
type parentStep struct {
	runID, stepID, request string
	attempt                int
}

func stepRequest(runID, stepID string, attempt int) *parentStep {
	return &parentStep{runID: runID, stepID: stepID, attempt: attempt, request: stepWork(stepID, attempt)}
}

// ownRun are the permissions that act only on the agent's own step and session. A child needs them for its
// result, so they do not come from the workflow above.
var ownRun = []string{agentactions.ResultReturn, agentactions.StepDecide, agentactions.SessionRecord}

// permissionsOf returns what a child of a run may have: the permissions of the profiles that the run keeps
// and that the owner did not revoke.
func permissionsOf(ctx context.Context, q RowsQuerier, runID string) ([]string, error) {
	profiles, err := activeProfiles(ctx, q, runID)
	allowed := slices.Clone(ownRun)
	for _, p := range profiles {
		allowed = append(allowed, p.GetPermissions()...)
	}
	return allowed, err
}

// activeProfiles returns the profiles that a run keeps, by place, without the revoked ones.
func activeProfiles(ctx context.Context, q RowsQuerier, runID string) (map[string]*webv1.AgentProfile, error) {
	rows, err := q.Query(ctx, `SELECT place, body FROM workflow_run_agents p WHERE run_id = $1 AND NOT EXISTS (SELECT 1 FROM definitions d
    WHERE d.kind = 'agent' AND d.scope = p.profile_scope AND d.repository_id = p.profile_repository_id AND d.id = p.profile_id AND d.version = p.profile_version AND d.state = 'revoked')`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := map[string]*webv1.AgentProfile{}
	for rows.Next() {
		var place string
		var body []byte
		if err := rows.Scan(&place, &body); err != nil {
			return nil, err
		}
		if list[place], err = parseProfile(body); err != nil {
			return nil, err
		}
	}
	return list, rows.Err()
}

// pinProfiles returns the version in force of the profile of each place, without the permissions that the
// list lacks. A nil list withholds nothing. A place whose profile does not exist is absent.
func pinProfiles(ctx context.Context, q RowsQuerier, repositoryID string, w *webv1.Workflow, allowed []string) (map[string]pinnedProfile, error) {
	list := map[string]pinnedProfile{}
	for _, place := range w.GetAgents() {
		p, found, err := findProfile(ctx, q, repositoryID, place.GetProfile())
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		if narrow := narrowed(p.profile, allowed); narrow != p.profile {
			p.profile = narrow
			if p.body, err = marshalProfile(narrow); err != nil {
				return nil, err
			}
		}
		list[place.GetId()] = p
	}
	return list, nil
}

// narrowed returns a profile without the permissions that a list lacks. It names them, so that a step that
// needs one says why it cannot begin.
func narrowed(p *webv1.AgentProfile, allowed []string) *webv1.AgentProfile {
	lacks := func(permission string) bool { return allowed != nil && !slices.Contains(allowed, permission) }
	if !slices.ContainsFunc(p.GetPermissions(), lacks) {
		return p
	}
	narrow := &webv1.AgentProfile{Id: p.Id, Name: p.Name, Purpose: p.Purpose, Label: p.Label, Prompt: p.Prompt, Tools: p.Tools}
	for _, permission := range p.GetPermissions() {
		if lacks(permission) {
			narrow.WithheldPermissions = append(narrow.WithheldPermissions, permission)
		} else {
			narrow.Permissions = append(narrow.Permissions, permission)
		}
	}
	return narrow
}

// lacksPermission ends the sentence that a profile lacks a permission: which one, and who can change that.
func lacksPermission(p *webv1.AgentProfile, permission, target string) string {
	if slices.Contains(p.GetWithheldPermissions(), permission) {
		return " " + permission + target + ", which no agent of the workflow above has. The owner can add it to a profile of that workflow."
	}
	return " " + permission + target + ". The owner can add it to the profile."
}

// endBelow ends every open run under a run, or under one step of it. The runs themselves go no further, so
// nothing is reported up. After a revocation their agents keep their folders for the owner. Otherwise the
// folders are given back when the whole tree is over. The list RevokedAgents stops the agents.
func (s *Service) endBelow(ctx context.Context, tx *store.Tx, runID, stepID, reason string, revoked bool) error {
	rows, err := tx.Query(ctx, `
WITH RECURSIVE below (id) AS (
    SELECT id FROM workflow_runs WHERE parent_run_id = $1 AND ($2 = '' OR parent_step_id = $2) AND state = 'open'
    UNION ALL SELECT r.id FROM workflow_runs r JOIN below b ON r.parent_run_id = b.id WHERE r.state = 'open')
SELECT id FROM below`, runID, stepID)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range runs {
		if err := s.closeRun(ctx, tx, id, "stopped", reason, true); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "UPDATE workflow_assignments SET folder_kept = $2 WHERE run_id = $1", id, !revoked); err != nil {
			return err
		}
	}
	return nil
}

// closeRun ends one run, its waiting starts and its open steps.
func (s *Service) closeRun(ctx context.Context, tx *store.Tx, runID, state, reason string, above bool) error {
	at := s.now()
	if _, err := tx.Exec(ctx, "UPDATE workflow_runs SET state = $2, ended_at = $3, ended_above = $4 WHERE id = $1 AND state = 'open'", runID, state, at, above); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE workflow_queued_starts SET state = 'cancelled', ended_at = $2, reason = $3 WHERE run_id = $1 AND state = 'waiting'", runID, at, reason); err != nil {
		return err
	}
	// What was not finished counts for nothing now. A blocked step keeps the reason for the owner.
	_, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'void', ended_at = $2 WHERE run_id = $1 AND state IN ('queued', 'working', 'decision')", runID, at)
	return err
}

// endRun ends a run and everything under it. A finished child gives its result to the step that started
// it, and the parent goes on. A child that stopped blocks that step.
func (s *Service) endRun(ctx context.Context, tx *store.Tx, r run, state, reason string) error {
	if reason == "" {
		reason = "The run ended."
	}
	if err := s.endBelow(ctx, tx, r.id, "", reason, false); err != nil {
		return err
	}
	if err := s.closeRun(ctx, tx, r.id, state, reason, false); err != nil {
		return err
	}
	if r.parentRun == "" {
		return record(tx, r.projectID)
	}
	if state != "finished" {
		if _, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET state = 'blocked', result = $4 WHERE run_id = $1 AND step_id = $2 AND attempt = $3 AND state = 'working'",
			r.parentRun, r.parentStep, r.parentAttempt, "The workflow "+r.workflow.GetName()+" stopped. "+reason); err != nil {
			return err
		}
		return record(tx, r.projectID)
	}
	result, err := childResult(ctx, tx, r)
	if err != nil {
		return err
	}
	if err := s.endAttempt(ctx, tx, r.parentRun, r.parentStep, r.parentAttempt, "done", result); err != nil {
		return err
	}
	parent, _, err := readRun(ctx, tx, r.parentRun)
	if err != nil {
		return err
	}
	return s.advance(ctx, tx, parent)
}

// EndProject ends the runs of a project that the owner deletes, with every run below them. The caller holds
// the lock of the project's machine.
func (s *Service) EndProject(ctx context.Context, tx *store.Tx, projectID string) error {
	rows, err := tx.Query(ctx, "SELECT id FROM workflow_runs WHERE project_id = $1 AND parent_run_id IS NULL AND state = 'open' ORDER BY id", projectID)
	if err != nil {
		return err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range runs {
		if err := lockRun(ctx, tx, id); err != nil {
			return err
		}
		r, _, err := readRun(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := s.endRun(ctx, tx, r, "stopped", "The owner deleted the project."); err != nil {
			return err
		}
	}
	return nil
}

// lastSteps returns the steps that no other step follows.
func lastSteps(w *webv1.Workflow) []*webv1.WorkflowStep {
	return slices.DeleteFunc(slices.Clone(w.GetSteps()), func(step *webv1.WorkflowStep) bool {
		return slices.ContainsFunc(w.GetSteps(), func(other *webv1.WorkflowStep) bool { return slices.Contains(other.GetAfter(), step.GetId()) })
	})
}

// childResult is the result of a finished child: the results of its last steps. A step that decides gives
// the results that it accepted.
func childResult(ctx context.Context, q RowsQuerier, r run) (string, error) {
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return "", err
	}
	var give []*webv1.WorkflowStep
	for _, step := range lastSteps(r.workflow) {
		if step.GetDecision() {
			for _, id := range step.GetAfter() {
				give = append(give, Step(r.workflow, id))
			}
		}
		if !step.GetDecision() || attempts[step.GetId()].result != "" {
			give = append(give, step)
		}
	}
	if len(give) == 1 {
		return attempts[give[0].GetId()].result, nil
	}
	var parts []string
	for _, step := range give {
		parts = append(parts, "The result of the step "+step.GetName()+":\n"+attempts[step.GetId()].result)
	}
	const cut = "\n\n[Studio cut the end of these results, because they are longer than 20,480 bytes.]"
	text := strings.Join(parts, "\n\n")
	if len(text) > maxResultBytes {
		text = cutText(text, maxResultBytes-len(cut)) + cut
	}
	return text, nil
}

// childAt returns the run that an attempt of a step started, if there is one.
func childAt(ctx context.Context, q Querier, runID, stepID string, number int) (run, bool, error) {
	return scanRun(ctx, q, q.QueryRow(ctx, `SELECT `+runColumns+` FROM workflow_runs WHERE parent_run_id = $1 AND parent_step_id = $2 AND parent_attempt = $3
ORDER BY started_at DESC, id DESC LIMIT 1`, runID, stepID, number))
}

// standsStill reports whether nothing in an open run goes on without the owner: a step of it is blocked or
// lost its agent, and no other step works, waits for its start or waits for a decision.
func standsStill(ctx context.Context, q RowsQuerier, r run) (bool, error) {
	attempts, err := readAttempts(ctx, q, r.id)
	if err != nil {
		return false, err
	}
	blocked := false
	for id, now := range attempts {
		still := now.state == "blocked" || now.deserted()
		if step := Step(r.workflow, id); !still && now.state == "working" && step.GetWorkflow() != "" {
			c, found, err := childAt(ctx, q, r.id, id, now.number)
			if err != nil {
				return false, err
			}
			if found {
				if still, err = standsStill(ctx, q, c); err != nil {
					return false, err
				}
			}
		}
		if !still && !now.over() {
			return false, nil
		}
		blocked = blocked || still
	}
	return blocked, nil
}

// asked is what a child knows from the step that started it: the step's own words, and for the first step
// also the results that the step above builds on and the reason of its last refusal.
func asked(ctx context.Context, q RowsQuerier, r run, first bool) (string, error) {
	if r.parentRun == "" {
		return "", nil
	}
	parent, _, err := readRun(ctx, q, r.parentRun)
	if err != nil {
		return "", err
	}
	step := Step(parent.workflow, r.parentStep)
	var b strings.Builder
	b.WriteString("\n\nThis workflow does the step " + step.GetName() + " of the workflow " + parent.workflow.GetName() + ".")
	if text := strings.TrimSpace(step.GetInstructions()); text != "" {
		b.WriteString(" The step asks for this:\n" + text)
	}
	if first {
		if err := writeInputs(ctx, q, &b, parent, step); err != nil {
			return "", err
		}
	}
	above, err := asked(ctx, q, parent, first && len(step.GetAfter()) == 0)
	return b.String() + above, err
}

// FolderLead returns the agent whose checkout an agent shares that works in the folder of its lead. For a
// step of a run that another step started, it is the agent of the first step, when that one has a checkout
// of its own. For every other agent it is the lead that started it.
func FolderLead(ctx context.Context, q Querier, runID, stepID, leadID string) (string, error) {
	first := ""
	err := q.QueryRow(ctx, `
SELECT s.agent_id FROM workflow_runs r JOIN workflow_run_steps s ON s.run_id = r.id JOIN agents a ON a.id = s.agent_id
WHERE r.id = $1 AND $2 <> '' AND s.step_id <> $2 AND r.parent_run_id IS NOT NULL AND s.inputs = '' AND a.branch IS NOT NULL ORDER BY s.attempt DESC LIMIT 1`,
		runID, stepID).Scan(&first)
	if errors.Is(err, pgx.ErrNoRows) {
		return leadID, nil
	}
	return first, err
}

// FolderLeadOf is FolderLead for an agent that has started before.
func FolderLeadOf(ctx context.Context, q Querier, agentID, leadID string) (string, error) {
	var run *string
	var step string
	err := q.QueryRow(ctx, "SELECT run_id, step_id FROM workflow_assignments WHERE agent_id = $1", agentID).Scan(&run, &step)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && run == nil {
		return leadID, nil
	}
	if err != nil {
		return "", err
	}
	return FolderLead(ctx, q, *run, step, leadID)
}
