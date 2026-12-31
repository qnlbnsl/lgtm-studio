package workflow

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// Studio's limits of a run. A workflow can raise or lower each one. They are apart from the capacity
// of a machine.
const (
	// DefaultAgentLimit is the most agents of a run at one time, over every delegation.
	DefaultAgentLimit = 12
	// DefaultPlaceLimit is the most agents of one place of a run at one time.
	DefaultPlaceLimit = 4
	// DefaultStepAttempts is how often a step is done before its run stops.
	DefaultStepAttempts = 3
	maxLimit            = 256
)

// Refusal is a rule of the caller's assignment that a call broke. The Teams part returns it as the
// refusal of the tool call.
type Refusal struct {
	Kind     linkv1.ToolRefusalKind
	Sentence string
	// Passes is true for a shortage that ends without a change of the workflow, a profile or the
	// repository. A start that meets one keeps its place in the queue.
	Passes bool
	// Failure is the failure reason of a first agent that does not start because of the refusal. Without
	// one, the agent is stopped.
	Failure string
}

func (r *Refusal) Error() string { return r.Sentence }

func notAssigned(sentence string) error {
	return &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, Sentence: sentence}
}

var errStepNotCurrent = &Refusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STEP_NOT_CURRENT,
	Sentence: "This attempt of the step is over. Its result was given or refused before, and nothing changed."}

// withOwnerText gives a shipped profile the owner's text of it.
func withOwnerText(ctx context.Context, q RowsQuerier, p *webv1.AgentProfile) (*webv1.AgentProfile, error) {
	role, ok := ownerTexts[p.GetId()]
	if !ok {
		return p, nil
	}
	text, err := roles.Replacing(ctx, q, role)
	if err != nil || text == "" {
		return p, err
	}
	own := &webv1.AgentProfile{Id: p.Id, Name: p.Name, Purpose: p.Purpose, Label: p.Label, Prompt: text, Tools: p.Tools, Permissions: p.Permissions}
	return own, nil
}

// parsedCopies keeps the parsed workflows of the runs. The key is the SHA-256 of the copy, which
// never changes.
var parsedCopies sync.Map

func keptParsed(ctx context.Context, q Querier, sum []byte) (*webv1.Workflow, error) {
	key := string(sum)
	if w, ok := parsedCopies.Load(key); ok {
		return w.(*webv1.Workflow), nil
	}
	w, err := Kept(ctx, q, sum)
	if err == nil {
		parsedCopies.Store(key, w)
	}
	return w, err
}

// run is one stored run.
type run struct {
	id, projectID, state      string
	number                    int
	sum                       []byte
	workflowID, scope, repoID string
	version                   uint32
	parentRun, parentStep     string
	parentAttempt             int
	startedAt                 time.Time
	endedAt                   *time.Time
	// revoked says that the owner revoked the version of the workflow that the run keeps, or that a run
	// above it keeps. It is empty otherwise.
	revoked  string
	workflow *webv1.Workflow
}

const runColumns = `id, project_id, state, number, workflow_sha256, workflow_id, workflow_scope, workflow_repository_id,
    workflow_version, coalesce(parent_run_id, ''), coalesce(parent_step_id, ''), coalesce(parent_attempt, 0), started_at, ended_at,
    coalesce((WITH RECURSIVE line (parent_id, scope, repository_id, id, version) AS (
        SELECT l.parent_run_id, l.workflow_scope, l.workflow_repository_id, l.workflow_id, l.workflow_version FROM workflow_runs l WHERE l.id = workflow_runs.id
        UNION ALL SELECT l.parent_run_id, l.workflow_scope, l.workflow_repository_id, l.workflow_id, l.workflow_version FROM line JOIN workflow_runs l ON l.id = line.parent_id)
    SELECT CASE WHEN line.parent_id IS NULL THEN 'top ' ELSE 'below ' END || CAST(d.version AS text) || ' ' || d.name FROM line JOIN definitions d ON d.kind = 'workflow'
        AND d.scope = line.scope AND d.repository_id = line.repository_id AND d.id = line.id AND d.version = line.version AND d.state = 'revoked' LIMIT 1), '')`

func scanRun(ctx context.Context, q Querier, row pgx.Row) (run, bool, error) {
	var r run
	var version int32
	var revoked string
	err := row.Scan(&r.id, &r.projectID, &r.state, &r.number, &r.sum, &r.workflowID, &r.scope, &r.repoID, &version,
		&r.parentRun, &r.parentStep, &r.parentAttempt, &r.startedAt, &r.endedAt, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return run{}, false, nil
	}
	if err != nil {
		return run{}, false, err
	}
	r.version = uint32(version)
	if word := strings.SplitN(revoked, " ", 3); len(word) == 3 {
		r.revoked = revokedSentence("workflow", word[1], word[2], word[0] == "below")
	}
	r.workflow, err = keptParsed(ctx, q, r.sum)
	return r, err == nil, err
}

func readRun(ctx context.Context, q Querier, id string) (run, bool, error) {
	return scanRun(ctx, q, q.QueryRow(ctx, `SELECT `+runColumns+` FROM workflow_runs WHERE id = $1`, id))
}

// newestRun returns the newest run of a project that no other run started.
func newestRun(ctx context.Context, q Querier, projectID string) (run, bool, error) {
	return scanRun(ctx, q, q.QueryRow(ctx, `SELECT `+runColumns+` FROM workflow_runs
WHERE project_id = $1 AND parent_run_id IS NULL ORDER BY number DESC LIMIT 1`, projectID))
}

func record(tx *store.Tx, projectID string) error {
	// The list of projects shows the state of the run.
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectID, Change: store.Saved}); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topicRuns, Scope: projectID, Key: projectID, Change: store.Saved})
}

// AgentChanged records that an agent started or ended, which the run shows at its step. A write that
// ends many agents asks the watches of the projects and of the runs for a new snapshot once.
func (s *Service) AgentChanged(ctx context.Context, tx *store.Tx, agentID string) error {
	if link.UseFeedRefresh(ctx) {
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: projectsRefreshKey, Change: store.Saved}); err != nil {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: topicRuns, Key: runsRefreshKey, Change: store.Saved})
	}
	var projectID string
	err := tx.QueryRow(ctx, "SELECT r.project_id FROM workflow_assignments w JOIN workflow_runs r ON r.id = w.run_id WHERE w.agent_id = $1", agentID).Scan(&projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return record(tx, projectID)
}

// NoteStart keeps at an agent's step why the server did not start the agent again. An empty text takes
// it back. The run shows it while the step stands still.
func (s *Service) NoteStart(ctx context.Context, tx *store.Tx, agentID, why string) error {
	tag, err := tx.Exec(ctx, "UPDATE workflow_run_steps SET result = $2 WHERE agent_id = $1 AND state = 'working' AND result <> $2", agentID, why)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return s.AgentChanged(ctx, tx, agentID)
}

func limitOr(value uint32, fallback int) int {
	if value == 0 {
		return fallback
	}
	return int(min(value, maxLimit))
}

// OpenRun starts a run of a project's workflow in the write that creates the project or chooses
// another workflow for it. The run keeps the workflow, the profile of each place and the limits as
// they are now. An empty identifier uses the repository's choice.
func (s *Service) OpenRun(ctx context.Context, tx *store.Tx, projectID, workflowID string) error {
	e, repositoryID, err := s.resolve(ctx, tx, projectID, workflowID)
	if err != nil {
		return err
	}
	return s.OpenRunOf(ctx, tx, projectID, repositoryID, e)
}

// OpenRunOf starts a run of one version of a workflow. The profiles come from the repository, the
// server and the shipped ones, in this order.
func (s *Service) OpenRunOf(ctx context.Context, tx *store.Tx, projectID, repositoryID string, e Effective) error {
	profiles, err := pinProfiles(ctx, tx, repositoryID, e.Workflow, nil)
	if err != nil {
		return err
	}
	if first := e.Workflow.GetAgents()[0]; profiles[first.GetId()].profile == nil {
		return notAssigned("The workflow's first agent uses the profile " + first.GetProfile() + ", which does not exist.")
	}
	_, err = s.open(ctx, tx, projectID, e, profiles, nil)
	return err
}

// open stores a new run with its limits and the profile of each place. The steps of a place without a
// profile are blocked, and the others go on. A run that a step starts has a parent.
func (s *Service) open(ctx context.Context, tx *store.Tx, projectID string, e Effective, profiles map[string]pinnedProfile, parent *parentStep) (string, error) {
	sum, err := Keep(ctx, tx, e)
	if err != nil {
		return "", err
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	root, number := id, 0
	var above, step, request *string
	var attempt *int
	if parent != nil {
		above, step, request, attempt = &parent.runID, &parent.stepID, &parent.request, &parent.attempt
		err = tx.QueryRow(ctx, "SELECT root_run_id, number FROM workflow_runs WHERE id = $1", parent.runID).Scan(&root, &number)
	} else {
		err = tx.QueryRow(ctx, "SELECT coalesce(max(number), 0) + 1 FROM workflow_runs WHERE project_id = $1", projectID).Scan(&number)
	}
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO workflow_runs (id, project_id, number, root_run_id, parent_run_id, parent_step_id, parent_attempt, parent_request, workflow_id, workflow_scope,
    workflow_repository_id, workflow_version, workflow_sha256, state, started_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 'open', $14)`,
		id, projectID, number, root, above, step, attempt, request, e.Ref.GetId(), scopeColumn(e.Ref.GetScope()), e.Ref.GetRepositoryId(), int32(e.Version), sum, s.now()); err != nil {
		return "", err
	}
	if err := saveLimits(ctx, tx, id, e.Workflow); err != nil {
		return "", err
	}
	if err := keepProfiles(ctx, tx, id, profiles); err != nil {
		return "", err
	}
	return id, record(tx, projectID)
}

// keepProfiles stores the profile of each place for a run.
func keepProfiles(ctx context.Context, tx *store.Tx, runID string, profiles map[string]pinnedProfile) error {
	for place, p := range profiles {
		if _, err := tx.Exec(ctx, `
INSERT INTO workflow_run_agents (run_id, place, profile_id, profile_scope, profile_repository_id, profile_version, body)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (run_id, place) DO UPDATE SET profile_id = EXCLUDED.profile_id, profile_scope = EXCLUDED.profile_scope,
    profile_repository_id = EXCLUDED.profile_repository_id, profile_version = EXCLUDED.profile_version, body = EXCLUDED.body`,
			runID, place, p.profile.GetId(), p.scope, p.repo, int32(p.version), p.body); err != nil {
			return err
		}
	}
	return nil
}

// RenewProfiles gives a repository's own agent, whose new conversation begins, the current version of
// its profile. Its run lasts as long as the repository, so the places of the agents that it starts
// later take their current versions too. An agent that runs or is resumed keeps its own version. It
// does nothing for another agent.
func (s *Service) RenewProfiles(ctx context.Context, tx *store.Tx, agentID string) error {
	a, err := lockedAssignment(ctx, tx, agentID)
	if err != nil || a == nil || a.run.workflow.GetId() != repositoryAgent || a.run.state != "open" || a.PlaceID != a.run.workflow.GetAgents()[0].GetId() {
		return err
	}
	var repositoryID string
	if err := tx.QueryRow(ctx, "SELECT repository_id FROM projects WHERE id = $1", a.run.projectID).Scan(&repositoryID); err != nil {
		return err
	}
	profiles, err := pinProfiles(ctx, tx, repositoryID, a.run.workflow, nil)
	if err != nil {
		return err
	}
	if err := keepProfiles(ctx, tx, a.RunID, profiles); err != nil {
		return err
	}
	_, err = s.Assign(ctx, tx, a.RunID, agentID, a.PlaceID, "", 0)
	return err
}

// resolve returns the workflow that a new run of a project uses, and the project's repository.
func (s *Service) resolve(ctx context.Context, q Querier, projectID, workflowID string) (Effective, string, error) {
	if projectID == "" || len(projectID) > maxProjectIDBytes || strings.ContainsRune(projectID, 0) {
		return Effective{}, "", errProjectID
	}
	var repositoryID, choice string
	var importing, repository bool
	err := q.QueryRow(ctx, `
SELECT p.repository_id, p.import_request_id IS NOT NULL, coalesce(p.kind = 'repository', false),
    coalesce((SELECT workflow_id FROM workflow_choices c WHERE c.repository_id = p.repository_id), '')
FROM projects p WHERE p.id = $1`, projectID).Scan(&repositoryID, &importing, &repository, &choice)
	if errors.Is(err, pgx.ErrNoRows) {
		return Effective{}, "", errNoProject
	}
	if err != nil {
		return Effective{}, "", err
	}
	id := workflowID
	switch {
	case importing:
		id = RepositoryImport
	case repository:
		id = repositoryAgent
	case id == "" && choice != "":
		id = choice
	case id == "":
		id = BuildLoop
	}
	if importing || repository {
		e, _ := ShippedWorkflow(id)
		return e, repositoryID, nil
	}
	if onlyStudio(id) {
		return Effective{}, "", errNoWorkflow
	}
	e, found, err := findWorkflow(ctx, q, repositoryID, id)
	if err == nil && !found {
		err = errNoWorkflow
	}
	return e, repositoryID, err
}

// ForProject returns the workflow of a project: the version that its newest run keeps, or, for a
// project without a run, the version that its first run would keep.
func (s *Service) ForProject(ctx context.Context, q Querier, projectID string) (Effective, error) {
	r, found, err := newestRun(ctx, q, projectID)
	if err != nil {
		return Effective{}, err
	}
	if !found {
		e, _, err := s.resolve(ctx, q, projectID, "")
		return e, err
	}
	var body []byte
	if err := q.QueryRow(ctx, "SELECT body FROM workflow_copies WHERE sha256 = $1", r.sum).Scan(&body); err != nil {
		return Effective{}, err
	}
	source := webv1.WorkflowSource_WORKFLOW_SOURCE_SHIPPED
	switch r.scope {
	case "global":
		source = webv1.WorkflowSource_WORKFLOW_SOURCE_SERVER
	case "repository":
		source = webv1.WorkflowSource_WORKFLOW_SOURCE_REPOSITORY
	}
	return Effective{Workflow: r.workflow, Source: source, Body: body, SHA256: sha256.Sum256(body), Version: r.version,
		Ref: refOf("workflow", r.scope, r.repoID, r.workflowID)}, nil
}

// Assignment is what an agent is and may do now. It is the only source of an agent's authority.
type Assignment struct {
	AgentID, RunID string
	// PlaceID is the place in the run's workflow. It is empty for a conversation outside a run.
	PlaceID      string
	StepID       string
	Attempt      int
	Profile      *webv1.AgentProfile
	profileScope string

	place   *webv1.WorkflowAgent
	run     run
	step    stepAttempt
	revoked string
}

// Assign gives an agent a place of a run. It replaces the agent's earlier assignment.
func (s *Service) Assign(ctx context.Context, tx *store.Tx, runID, agentID, placeID, stepID string, attempt int) (*Assignment, error) {
	r, found, err := readRun(ctx, tx, runID)
	if err != nil {
		return nil, err
	}
	if !found || r.state != "open" {
		return nil, notAssigned("The project has no open run of a workflow.")
	}
	var profileID, scope, repositoryID string
	var version int32
	var body []byte
	err = tx.QueryRow(ctx, `
SELECT profile_id, profile_scope, profile_repository_id, profile_version, body FROM workflow_run_agents WHERE run_id = $1 AND place = $2`,
		r.id, placeID).Scan(&profileID, &scope, &repositoryID, &version, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notAssigned("The workflow has no agent " + placeID + " with a profile.")
	}
	if err != nil {
		return nil, err
	}
	profile, err := parseProfile(body)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO workflow_assignments (agent_id, run_id, place, profile_id, profile_scope, profile_repository_id, profile_version, body, step_id, attempt, read_only, assigned_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
ON CONFLICT (agent_id) DO UPDATE SET run_id = EXCLUDED.run_id, place = EXCLUDED.place, profile_id = EXCLUDED.profile_id,
    profile_scope = EXCLUDED.profile_scope, profile_repository_id = EXCLUDED.profile_repository_id,
    profile_version = EXCLUDED.profile_version, body = EXCLUDED.body, step_id = EXCLUDED.step_id, attempt = EXCLUDED.attempt,
    read_only = EXCLUDED.read_only, assigned_at = EXCLUDED.assigned_at, stop_refused = ''`, agentID, r.id, placeID, profileID, scope, repositoryID, version, body, stepID, attempt,
		startedPlace(r.workflow, placeID, profile).ReadOnly() != "", s.now()); err != nil {
		return nil, err
	}
	if err := record(tx, r.projectID); err != nil {
		return nil, err
	}
	return ReadAssignment(ctx, tx, agentID)
}

// AssignFirst gives the lead of a new project the first place of its workflow, and begins the first
// step when the workflow has steps. When that step starts a workflow, the lead gets the first step of the
// new run, and so on down. It returns the message with the step's instructions.
func (s *Service) AssignFirst(ctx context.Context, tx *store.Tx, projectID, agentID string) (*Assignment, *webv1.PhaseSteps, error) {
	r, found, err := newestRun(ctx, tx, projectID)
	if err != nil {
		return nil, nil, err
	}
	if !found {
		return nil, nil, notAssigned("The project has no run of a workflow.")
	}
	place := r.workflow.GetAgents()[0].GetId()
	if len(r.workflow.GetSteps()) == 0 {
		a, err := s.Assign(ctx, tx, r.id, agentID, place, "", 0)
		if err == nil {
			_, err = s.Reserve(ctx, tx, r.id, place, agentID, false)
		}
		return a, nil, err
	}
	if r, err = s.firstRun(ctx, tx, r); err != nil {
		return nil, nil, err
	}
	step := r.workflow.GetSteps()[0]
	place = step.GetAgent()
	a, err := s.Assign(ctx, tx, r.id, agentID, place, step.GetId(), 1)
	if err != nil {
		return nil, nil, err
	}
	sharesMap, err := s.sharesMap(ctx, tx, projectID)
	if err != nil {
		return nil, nil, err
	}
	if err := a.checkPart(ctx, tx, step.GetId(), sharesMap, false); err != nil {
		return nil, nil, err
	}
	if _, err := s.Reserve(ctx, tx, r.id, place, agentID, false); err != nil {
		return nil, nil, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO workflow_run_steps (run_id, step_id, attempt, state, agent_id, started_at) VALUES ($1, $2, 1, 'working', $3, $4)`,
		r.id, step.GetId(), agentID, s.now()); err != nil {
		return nil, nil, err
	}
	message, err := openingStep(ctx, tx, r, step)
	return a, message, err
}

// AssignConversation gives an agent outside a run the current version of a profile.
func (s *Service) AssignConversation(ctx context.Context, tx *store.Tx, agentID, repositoryID, profileID string) (*Assignment, error) {
	p, found, err := findProfile(ctx, tx, repositoryID, profileID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, notAssigned("The profile " + profileID + " does not exist.")
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO workflow_assignments (agent_id, run_id, place, profile_id, profile_scope, profile_repository_id, profile_version, body, read_only, assigned_at)
VALUES ($1, NULL, '', $2, $3, $4, $5, $6, $7, $8) ON CONFLICT (agent_id) DO NOTHING`, agentID, p.profile.GetId(), p.scope, p.repo, int32(p.version), p.body,
		(&StartedPlace{Profile: p.profile}).ReadOnly() != "", s.now()); err != nil {
		return nil, err
	}
	return ReadAssignment(ctx, tx, agentID)
}

// ReadAssignment returns the current assignment of an agent, or nil when it has none.
func ReadAssignment(ctx context.Context, q Querier, agentID string) (*Assignment, error) {
	a := &Assignment{AgentID: agentID}
	var runID *string
	var body []byte
	var revoked bool
	err := q.QueryRow(ctx, `
SELECT a.run_id, a.place, a.step_id, a.attempt, a.body,a.profile_scope, EXISTS (SELECT 1 FROM definitions d WHERE d.kind = 'agent'
    AND d.scope = a.profile_scope AND d.repository_id = a.profile_repository_id AND d.id = a.profile_id AND d.version = a.profile_version
    AND d.state = 'revoked')
FROM workflow_assignments a WHERE a.agent_id = $1`, agentID).Scan(&runID, &a.PlaceID, &a.StepID, &a.Attempt, &body, &a.profileScope, &revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if a.Profile, err = parseProfile(body); err != nil {
		return nil, err
	}
	if revoked {
		a.revoked = "The owner revoked this version of the profile " + a.Profile.GetName() + "."
	}
	if runID == nil {
		return a, nil
	}
	a.RunID = *runID
	var found bool
	if a.run, found, err = readRun(ctx, q, *runID); err != nil || !found {
		return nil, err
	}
	a.place = Place(a.run.workflow, a.PlaceID)
	if a.run.revoked != "" {
		a.revoked = a.run.revoked
	}
	return a, a.readStep(ctx, q)
}

// Tools returns the tools that a start of the agent offers now: those of the profile that it has the
// permission for, without the tools of the map when the project does not share it. An agent that only
// closes its session keeps the closing tools.
func (a *Assignment) Tools(sharesMap bool) []string {
	if a == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(a.Profile.GetTools()), func(tool string) bool {
		permission, _ := agentactions.Of(tool)
		return !allows(a.Profile, tool) || permission == agentactions.MapRead && !sharesMap || a.ended() && !slices.Contains(closingTools, tool)
	})
}

// Has reports whether the pinned profile has a permission.
func (a *Assignment) Has(permission string) bool {
	return a != nil && slices.Contains(a.Profile.GetPermissions(), permission)
}

// HasSprints reports whether the caller's workflow plans its work in phases, which have sprints. A
// workflow of steps has none, so an agent there leads others without a sprint.
func (a *Assignment) HasSprints() bool {
	return a == nil || a.RunID == "" || len(a.run.workflow.GetPhases()) > 0
}

// Starts reports whether the agent may start agents of a place.
func (a *Assignment) Starts(place string) bool {
	return a != nil && slices.Contains(a.place.GetStarts(), place)
}

// Current returns the reason why the assignment gives no authority now, or nil.
func (a *Assignment) Current() error {
	switch {
	case a == nil:
		return notAssigned("This agent has no current assignment in a workflow.")
	case a.revoked != "":
		return notAssigned(a.revoked)
	case a.RunID != "" && a.run.state != "open":
		return notAssigned("The run of this agent's assignment has ended.")
	}
	return nil
}

// delegates is the one rule for giving another place a task of the board: with assign_task, with a start
// that carries a task, and with the reuse of an agent for a task.
func (a *Assignment) delegates(place string) error {
	if a != nil && slices.Contains(a.place.GetDelegatesTo(), place) {
		return nil
	}
	return notAssigned("The workflow does not let the agent " + a.placeName() + " give a task to the agent " + place + ".")
}

func (a *Assignment) placeName() string {
	if a == nil {
		return ""
	}
	return a.PlaceID
}

// readsResults is the one rule for the results of another place: for read_worker, for the first
// message of a step, and for the branch that the agent of a step starts from.
func readsResults(place *webv1.WorkflowAgent, of string) bool {
	return slices.Contains(place.GetResultsFrom(), of)
}

// StartPlace returns the place of a new agent that the caller asks for: the named one, or the one
// place of a kind of work that the caller may start. The caller's place must be allowed to start it,
// and to give it a task when the start carries one.
func (a *Assignment) StartPlace(ctx context.Context, q Querier, place string, kind webv1.AgentRole, withTask bool) (*StartedPlace, error) {
	if err := a.Acts(); err != nil {
		return nil, err
	}
	var candidates []string
	if place != "" {
		if !a.Starts(place) {
			return nil, notAssigned("The workflow does not let the agent " + a.PlaceID + " start the agent " + place + ".")
		}
		candidates = []string{place}
	} else {
		candidates = a.place.GetStarts()
	}
	found := ""
	var profile *webv1.AgentProfile
	for _, id := range candidates {
		var body []byte
		err := q.QueryRow(ctx, "SELECT body FROM workflow_run_agents WHERE run_id = $1 AND place = $2", a.RunID, id).Scan(&body)
		if errors.Is(err, pgx.ErrNoRows) {
			if place != "" {
				return nil, notAssigned(missingProfile(a.run.workflow, id).GetSentence())
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		p, err := parseProfile(body)
		if err != nil {
			return nil, err
		}
		if place == "" && a.run.kindOf(id) != kind {
			continue
		}
		if found != "" {
			return nil, notAssigned("The workflow has more than one agent for this role. Name one of " + strings.Join(a.place.GetStarts(), ", ") + " in agent.")
		}
		found, profile = id, p
	}
	if found == "" {
		return nil, notAssigned("The workflow does not let the agent " + a.PlaceID + " start an agent for this role.")
	}
	if withTask {
		if err := a.delegates(found); err != nil {
			return nil, err
		}
	}
	started := startedPlace(a.run.workflow, found, profile)
	if reason := started.unreadable(); reason != "" {
		return nil, notAssigned(reason)
	}
	return started, nil
}

// SamePlace reports whether another agent has a place of the caller's run with the profile that the run
// pinned for it. Only such an agent is used again for new work of the place. Without a caller there
// are no places to compare.
func (a *Assignment) SamePlace(ctx context.Context, q Querier, agentID, place string) (bool, error) {
	if a == nil {
		return true, nil
	}
	var same bool
	err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM workflow_assignments w JOIN workflow_run_agents p ON p.run_id = w.run_id AND p.place = w.place
    AND p.profile_scope = w.profile_scope AND p.profile_repository_id = w.profile_repository_id AND p.profile_id = w.profile_id AND p.profile_version = w.profile_version
    WHERE w.agent_id = $1 AND w.run_id = $2 AND w.place = $3)`, agentID, a.RunID, place).Scan(&same)
	return same, err
}

// RunOfStep returns the assignment by which the server starts the agent of a step of a run. It has no agent
// of its own.
func RunOfStep(ctx context.Context, q Querier, runID string) (*Assignment, error) {
	r, found, err := readRun(ctx, q, runID)
	if err != nil || !found {
		return nil, err
	}
	return &Assignment{RunID: r.id, run: r}, nil
}

// PlaceOfStep returns a place with the profile that the run of an assignment pinned for it. The server uses
// it to start the agent of a step.
func (a *Assignment) PlaceOfStep(ctx context.Context, q Querier, place string) (*StartedPlace, error) {
	// The server starts a step, and not the project's lead, so a revoked profile of the lead holds back
	// only the lead's own steps.
	if a == nil || a.RunID == "" {
		return nil, a.Current()
	}
	if err := a.run.closed(ctx, q); err != nil {
		return nil, err
	}
	var body []byte
	err := q.QueryRow(ctx, "SELECT body FROM workflow_run_agents WHERE run_id = $1 AND place = $2", a.RunID, place).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notAssigned(missingProfile(a.run.workflow, place).GetSentence())
	}
	if err != nil {
		return nil, err
	}
	profile, err := parseProfile(body)
	if err != nil {
		return nil, err
	}
	started := startedPlace(a.run.workflow, place, profile)
	if reason := started.unreadable(); reason != "" {
		return nil, notAssigned(reason)
	}
	return started, nil
}

// Adopt gives a run to every project without one, and an assignment to every agent without one. The
// server calls it once at its start, for the projects that were made before runs existed. An agent
// gets the first place of its kind.
func (s *Service) Adopt(ctx context.Context, tx *store.Tx) error {
	rows, err := tx.Query(ctx, "SELECT p.id FROM projects p WHERE NOT p.deleted AND NOT EXISTS (SELECT 1 FROM workflow_runs r WHERE r.project_id = p.id) ORDER BY p.id")
	if err != nil {
		return err
	}
	projects, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, id := range projects {
		if err := s.OpenRun(ctx, tx, id, ""); err != nil {
			return err
		}
	}
	type agent struct {
		id, role, project, repository string
		holds                         bool
	}
	rows, err = tx.Query(ctx, `
SELECT a.id, a.role, a.architecture_chat, a.holds_folder OR a.resume_mark IS NOT NULL, coalesce(a.project_id, ''), coalesce(p.repository_id, c.repository_id, '') FROM agents a
LEFT JOIN projects p ON p.id = a.project_id LEFT JOIN chats c ON c.id = a.chat_id
WHERE NOT EXISTS (SELECT 1 FROM workflow_assignments w WHERE w.agent_id = a.id) AND NOT coalesce(p.deleted, false) ORDER BY a.id`)
	if err != nil {
		return err
	}
	var agents []agent
	for rows.Next() {
		var a agent
		var architecture bool
		if err := rows.Scan(&a.id, &a.role, &architecture, &a.holds, &a.project, &a.repository); err != nil {
			rows.Close()
			return err
		}
		if architecture {
			a.role = ProfileArchitecture
		}
		agents = append(agents, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, a := range agents {
		switch a.role {
		case ProfileArchitecture:
		case "project_chat", "repository_chat", "global_chat":
			a.role = strings.ReplaceAll(a.role, "_", "-")
		default:
			if a.project == "" {
				continue
			}
			r, found, err := newestRun(ctx, tx, a.project)
			if err != nil {
				return err
			}
			place := ""
			for i, candidate := range r.workflow.GetAgents() {
				if a.role == "lead" && i == 0 || strings.EqualFold("AGENT_ROLE_"+a.role, KindOf(r.workflow, candidate.GetId()).String()) {
					place = candidate.GetId()
					break
				}
			}
			if !found || r.state != "open" || place == "" {
				continue
			}
			if _, err := s.Assign(ctx, tx, r.id, a.id, place, "", 0); err != nil {
				return err
			}
			if a.holds {
				// The agent has its place already, also when the new limit is lower than what runs now.
				if err := s.takePlaces(ctx, tx, r.id, place, a.id, false); err != nil {
					return err
				}
			}
			continue
		}
		if _, err := s.AssignConversation(ctx, tx, a.id, a.repository, a.role); err != nil {
			return err
		}
	}
	return nil
}

// AdoptWork takes over the work that an earlier server left open. That server gave the place of a test job back
// when it sent the stop to a runner that was away. The runner can still run the job, so the job has its place
// again. It also kept no run with the tests and the actions that agents asked for. Work goes on when the
// assignment of its agent is older than the work, and so are those of the agents above it as far as a step. In
// every other case the run is lost, and the work is cancelled. Later work always has its run, so a later start of
// the server finds nothing here. The server calls it at its start, after the migrations of every part.
func (s *Service) AdoptWork(ctx context.Context, tx *store.Tx) error {
	if _, err := tx.Exec(ctx, `UPDATE workflow_reservations AS v SET released_at = NULL WHERE v.released_at IS NOT NULL
    AND EXISTS (SELECT 1 FROM test_jobs j WHERE j.left_running AND (v.resource = 'runner_request' AND j.id = v.holder OR v.resource = 'test' AND j.run_id = v.holder))`); err != nil {
		return err
	}
	// The second attempt of an action has the authority of the first one, so it counts from that one.
	rows, err := tx.Query(ctx, `WITH RECURSIVE asked (resource, holder, agent_id, at) AS (
    SELECT 'test', t.id, t.agent_id, t.created_at FROM test_runs t WHERE t.agent_id IS NOT NULL
        AND (t.finished_at IS NULL OR EXISTS (SELECT 1 FROM test_mutations m JOIN test_runs p ON p.id = m.run_id WHERE m.parent_id = t.id AND p.finished_at IS NULL))
    UNION ALL SELECT 'action', x.id, x.starter_agent_id, CASE WHEN x.attempt = 1 THEN x.created_at ELSE o.created_at END
    FROM action_runs x LEFT JOIN action_runs o ON o.id = x.retry_of WHERE x.starter_agent_id IS NOT NULL AND x.state <= 2
), line (resource, holder, agent_id, step_id, assigned_at) AS (
    SELECT k.resource, k.holder, v.agent_id, v.step_id, v.assigned_at FROM asked k JOIN workflow_assignments v ON v.agent_id = k.agent_id
    UNION ALL SELECT l.resource, l.holder, v.agent_id, v.step_id, v.assigned_at FROM line l JOIN agents c ON c.id = l.agent_id
    JOIN workflow_assignments v ON v.agent_id = c.started_by_agent_id WHERE l.step_id = '')
SELECT k.resource, k.holder, k.agent_id,
    k.at IS NULL OR EXISTS (SELECT 1 FROM line l WHERE l.resource = k.resource AND l.holder = k.holder AND l.assigned_at > k.at)
FROM asked k WHERE NOT EXISTS (SELECT 1 FROM workflow_work w WHERE w.resource = k.resource AND w.holder = k.holder)`)
	if err != nil {
		return err
	}
	type asked struct {
		Resource, Holder, AgentID string
		Lost                      bool
	}
	open, err := pgx.CollectRows(rows, pgx.RowToStructByPos[asked])
	if err != nil {
		return err
	}
	for _, w := range open {
		if !w.Lost {
			err = s.Ask(ctx, tx, w.Resource, w.Holder, w.AgentID)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO workflow_work (resource, holder, step_id, attempt, profile_id, profile_scope, profile_repository_id, profile_version, lost)
VALUES ($1, $2, '', 0, '', '', '', 0, true)`, w.Resource, w.Holder)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
