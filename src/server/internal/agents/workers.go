package agents

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

const (
	// workerStartTTL is the lifetime of a worker's StartAgent, as for a resume.
	workerStartTTL = resumeStartTTL
	// maxWorkerBranchBytes is the longest branch that a worker may be given.
	maxWorkerBranchBytes = 255
	// maxWorkerChoiceBytes is the longest harness, model or effort identifier.
	maxWorkerChoiceBytes = 128
	// maxMachineAgentLimit caps the limit that a machine reports, as CreateProject does.
	maxMachineAgentLimit = 64
	// maxWorkersListed is the most workers that ListWorkers returns.
	maxWorkersListed = 256
)

// WorkerRefusal is a refusal of a lead's request about a worker. The calling agent reads its
// sentence, so the sentence is fixed and chosen by the server.
type WorkerRefusal struct {
	Kind     linkv1.ToolRefusalKind
	Sentence string
}

func (r *WorkerRefusal) Error() string { return r.Sentence }

func refuseWorker(kind linkv1.ToolRefusalKind, sentence string) error {
	return &WorkerRefusal{Kind: kind, Sentence: sentence}
}

var (
	errWorkerNotALead     = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD, "Only a project lead has these tools.")
	errWorkerNotWorking   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING, "A tool works only during the lead's turn.")
	errWorkerMachineFull  = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, "The machine already runs as many agents as its limit allows.")
	errWorkerLevelTooHigh = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH, "A worker's permission level cannot be above its lead's.")
	errWorkerChoice       = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, "The harness, model or effort is not in the machine's latest description.")
	errWorkerBranch       = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_INVALID, "The branch breaks Git's rules for a branch name or is longer than 255 bytes.")
	errWorkerBranchHeld   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_HELD, "A living worker's worktree already holds this branch.")
	errWorkerBranchBeside = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A worker in the lead's checkout cannot have a branch.")
	errWorkerRole         = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The role must be builder, test writer or reviewer.")
	errWorkerComplexity   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The complexity must be low, medium or high.")
	errWorkerTask         = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The task is blank, is not valid text, or is longer than 32,768 bytes.")
	errWorkerUnknown      = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, "The worker does not exist, or this lead did not start it.")
	errWorkerEnded        = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED, "The worker has ended.")
)

// WorkerStart is a lead's request for a worker, which StartWorker stores.
type WorkerStart struct {
	// LeadID is the calling agent. StartWorker checks that it is a working lead of the machine.
	LeadID string
	// Role is builder, test writer or reviewer.
	Role webv1.AgentRole
	// Task is the worker's first message, at most 32,768 bytes.
	Task string
	// Harness is the harness slug, claude or codex. It may differ from the lead's.
	Harness string
	// ModelID and EffortID are what the lead named. When ModelID is absent, the selection
	// registry chooses the model and the effort by harness, role and Complexity, and a named
	// EffortID overrides the registry's effort.
	ModelID, EffortID *string
	// Complexity is how demanding the task is. Unspecified means medium.
	Complexity linkv1.WorkerComplexity
	// PermissionLevel is unspecified for the default: automatic review, or the lead's level when
	// that is narrower.
	PermissionLevel webv1.PermissionLevel
	// Branch is the branch of a worktree of the worker's own. When it is absent and InLeadCheckout
	// is false, the server chooses a branch.
	Branch *string
	// InLeadCheckout asks for a worker that works in its lead's folder with the lead's claim. It
	// may not be combined with Branch.
	InLeadCheckout bool
}

// StartedWorker names the worker that StartWorker stored and the start it queued.
type StartedWorker struct {
	ID, Name, StartID, ProjectID string
	// Branch is the branch of the worker's worktree, whether the lead named it or the server
	// chose it. It is absent for a worker in its lead's checkout.
	Branch *string
	// ModelID and EffortID are what the worker starts with, whether the lead named them or the
	// registry chose them. They are empty for the adapter's defaults.
	ModelID, EffortID string
}

// StartWorker stores a worker, its first item, its start, its hold, its role instructions and the
// command StartAgent in the caller's write. The caller holds the lock of the machine, as Link does
// for CallTool.
// A request that breaks a rule returns a *WorkerRefusal before anything is written.
// link.ErrAgentStartsNotReady means that the machine's start gate is closed for a moment.
func (s *Service) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request WorkerStart) (StartedWorker, error) {
	roleText, label, ok := workerRole(request.Role)
	if !ok {
		return StartedWorker{}, errWorkerRole
	}
	if !validMessageText(request.Task) {
		return StartedWorker{}, errWorkerTask
	}
	if request.InLeadCheckout && request.Branch != nil {
		return StartedWorker{}, errWorkerBranchBeside
	}
	if request.Branch != nil && !validWorkerBranch(*request.Branch) {
		return StartedWorker{}, errWorkerBranch
	}
	if !validWorkerChoice(&request.Harness) || !validOptionalWorkerChoice(request.ModelID) ||
		!validOptionalWorkerChoice(request.EffortID) {
		return StartedWorker{}, errWorkerChoice
	}
	if _, known := linkv1.WorkerComplexity_name[int32(request.Complexity)]; !known {
		return StartedWorker{}, errWorkerComplexity
	}
	if request.PermissionLevel != webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED && !validPermissionLevel(request.PermissionLevel) {
		return StartedWorker{}, errWorkerLevelTooHigh
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return StartedWorker{}, err
	}

	var lead struct {
		role, state, projectID string
		permission             webv1.PermissionLevel
	}
	err = tx.QueryRow(ctx, `
SELECT role, state, project_id, permission_level FROM agents WHERE id = $1 AND machine_id = $2`,
		request.LeadID, machineID).Scan(&lead.role, &lead.state, &lead.projectID, &lead.permission)
	if errors.Is(err, pgx.ErrNoRows) {
		return StartedWorker{}, errWorkerNotALead
	}
	if err != nil {
		return StartedWorker{}, err
	}
	if lead.role != "lead" {
		return StartedWorker{}, errWorkerNotALead
	}
	if lead.state != "working" {
		return StartedWorker{}, errWorkerNotWorking
	}

	permission := request.PermissionLevel
	if permission == webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED {
		permission = min(webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, lead.permission)
	}
	if permission > lead.permission {
		return StartedWorker{}, errWorkerLevelTooHigh
	}
	// A worker runs on any harness that a lead can run on, whatever its lead's harness is. The
	// model and the effort must be in the machine's latest description, as for CreateProject.
	if !leadHarness(request.Harness) {
		return StartedWorker{}, errWorkerChoice
	}
	description, err := readLeadHarnessDescription(ctx, tx, machineID, request.Harness)
	if err != nil {
		return StartedWorker{}, err
	}
	modelID, effortID := selectWorkerChoice(request, roleText, description)
	if !supportsLeadSelection(request.Harness, description, modelID.id(), effortID.id()) {
		return StartedWorker{}, errWorkerChoice
	}

	var facts linkv1.Facts
	if err := proto.Unmarshal(machine.Facts, &facts); err != nil {
		return StartedWorker{}, err
	}
	held, err := s.CountHeldLeads(ctx, tx, machineID)
	if err != nil {
		return StartedWorker{}, err
	}
	if held >= min(facts.GetAgentLimit(), maxMachineAgentLimit) {
		return StartedWorker{}, errWorkerMachineFull
	}

	var folderID, resolvedPath string
	var firstCommit *string
	if err := tx.QueryRow(ctx, `
SELECT f.id, f.resolved_path, f.first_commit
FROM projects p JOIN repository_folders f
    ON f.id = p.folder_id AND f.machine_id = p.machine_id AND f.repository_id = p.repository_id
WHERE p.id = $1 AND p.machine_id = $2`, lead.projectID, machineID).Scan(&folderID, &resolvedPath, &firstCommit); err != nil {
		return StartedWorker{}, err
	}
	var sameRole int
	if err := tx.QueryRow(ctx, "SELECT count(*) FROM agents WHERE project_id = $1 AND role = $2",
		lead.projectID, roleText).Scan(&sameRole); err != nil {
		return StartedWorker{}, err
	}
	workerID, err := store.NewID()
	if err != nil {
		return StartedWorker{}, err
	}
	worker := StartedWorker{
		ID: workerID, Name: label + " " + strconv.Itoa(sameRole+1), ProjectID: lead.projectID, Branch: request.Branch,
		ModelID: modelID.id(), EffortID: effortID.id(),
	}
	if !request.InLeadCheckout {
		if worker.Branch == nil {
			worker.Branch = proto.String(serverBranch(worker.Name, workerID))
		}
		branchHeld, err := workerBranchHeld(ctx, tx, folderID, *worker.Branch, "")
		if err != nil {
			return StartedWorker{}, err
		}
		if branchHeld {
			return StartedWorker{}, errWorkerBranchHeld
		}
	}

	start := &linkv1.StartAgent{
		AgentId: workerID, Harness: request.Harness, ResolvedPath: resolvedPath, FirstCommit: firstCommit,
		Goal: request.Task, ModelId: modelID.pointer(), EffortId: effortID.pointer(),
		PermissionLevel: linkv1.PermissionLevel(linkv1.PermissionLevel_value[permission.String()]),
		// The task is the worker's first thread item, so it opens turn 1.
		OpeningTurn: 1,
	}
	if worker.Branch != nil {
		start.WorktreeBranch = proto.String(*worker.Branch)
	} else {
		start.SharedClaimAgentId = proto.String(request.LeadID)
	}
	var instructions roles.Instructions
	if s.roles != nil {
		if instructions, err = s.roles.Compose(request.Role, worker.Name); err != nil {
			return StartedWorker{}, err
		}
		start.InstructionsSha256 = instructions.Hash()
	}

	const firstTurn, firstRevision int64 = 1, 1
	if _, err := tx.Exec(ctx, `
INSERT INTO agents (
    id, project_id, machine_id, name, harness, model_id, effort_id, permission_level,
    state, holds_folder, last_turn, last_item_number, thread_revision, state_thread_revision,
    role, started_by_agent_id, task, branch
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'starting', true, $9, $9, $10, $10, $11, $12, $13, $14)`,
		workerID, lead.projectID, machineID, worker.Name, request.Harness, modelID.pointer(), effortID.pointer(),
		int32(permission), firstTurn, firstRevision, roleText, request.LeadID, request.Task, worker.Branch); err != nil {
		return StartedWorker{}, err
	}
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	worker.StartID, err = s.commands.EnqueueCommand(ctx, tx, machineID, command, workerStartTTL)
	if err != nil {
		return StartedWorker{}, err
	}
	if err := s.BindLeadStart(ctx, tx, workerID, worker.StartID); err != nil {
		return StartedWorker{}, err
	}
	if s.roles != nil {
		if err := instructions.Save(ctx, tx, machineID, workerID, worker.StartID); err != nil {
			return StartedWorker{}, err
		}
	}
	origin := MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: request.LeadID}
	if err := insertMessageItem(ctx, tx, workerID, worker.StartID, firstTurn, firstTurn, firstRevision, origin, request.Task); err != nil {
		return StartedWorker{}, err
	}
	// A worker in the lead's checkout holds its lead's folder beside the lead. Every other worker
	// works in a worktree of its own, and the lead's folder gets no hold.
	if worker.Branch == nil {
		if err := projects.AddFolderHold(ctx, tx, folderID, workerID, worker.StartID); err != nil {
			return StartedWorker{}, err
		}
		if err := recordFolderNeighbours(ctx, tx, folderID, workerID); err != nil {
			return StartedWorker{}, err
		}
	}
	return worker, tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: workerID, Change: store.Saved})
}

// GetModelID returns the requested model, or an empty string for the adapter's default.
func (r WorkerStart) GetModelID() string {
	if r.ModelID == nil {
		return ""
	}
	return *r.ModelID
}

// GetEffortID returns the requested effort, or an empty string for the adapter's default.
func (r WorkerStart) GetEffortID() string {
	if r.EffortID == nil {
		return ""
	}
	return *r.EffortID
}

// workerChoice is a model or an effort that may be absent for the adapter's default.
type workerChoice struct {
	value   string
	present bool
}

func namedChoice(id *string) workerChoice {
	if id == nil {
		return workerChoice{}
	}
	return workerChoice{value: *id, present: true}
}

// id returns the identifier, or an empty string for the adapter's default.
func (c workerChoice) id() string { return c.value }

func (c workerChoice) pointer() *string {
	if !c.present {
		return nil
	}
	return proto.String(c.value)
}

// selectWorkerChoice returns the model and the effort that a worker starts with. A lead that
// names a model chooses both parts itself. Otherwise the first entry of the selection registry
// whose model and effort the description offers is taken, with a named effort in place of the
// entry's effort. When no entry is offered, the adapter's default model is used with the named
// effort, if any. The caller checks the result against the description.
func selectWorkerChoice(request WorkerStart, role string, description *webv1.HarnessDescription) (model, effort workerChoice) {
	model, effort = namedChoice(request.ModelID), namedChoice(request.EffortID)
	if model.present {
		return model, effort
	}
	for _, choice := range selection.Shipped().Choices(request.Harness, role, request.Complexity) {
		candidate := workerChoice{value: choice.Effort, present: true}
		if effort.present {
			candidate = effort
		}
		if supportsLeadSelection(request.Harness, description, choice.Model, candidate.value) {
			return workerChoice{value: choice.Model, present: true}, candidate
		}
	}
	return model, effort
}

// serverBranch is the branch that the server chooses for a worker without one, such as
// lgtm/builder-1-3fa9c2. The role and the number come from the worker's name, and the last six
// hexadecimal digits of its identifier keep two projects on one repository apart.
func serverBranch(name, workerID string) string {
	return "lgtm/" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-" + workerID[len(workerID)-6:]
}

// workerBranchHeld reports whether a living worker's worktree of the folder's repository holds a
// branch. A worker lives until its cleanup has been applied. except names a worker to ignore.
func workerBranchHeld(ctx context.Context, q machines.Querier, folderID, branch, except string) (bool, error) {
	var held bool
	err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT FROM agents w JOIN projects p ON p.id = w.project_id AND p.machine_id = w.machine_id
    WHERE p.folder_id = $1 AND w.branch = $2 AND w.id <> $3
        AND (w.state NOT IN ('failed', 'stopped') OR w.holds_folder)
)`, folderID, branch, except).Scan(&held)
	return held, err
}

// workerRole returns the stored role and the name's label of a worker's role.
func workerRole(role webv1.AgentRole) (stored, label string, ok bool) {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return "builder", "Builder", true
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return "test_writer", "Test writer", true
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return "reviewer", "Reviewer", true
	default:
		return "", "", false
	}
}

var agentRoles = map[string]webv1.AgentRole{
	"lead":        webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD,
	"builder":     webv1.AgentRole_AGENT_ROLE_BUILDER,
	"test_writer": webv1.AgentRole_AGENT_ROLE_TEST_WRITER,
	"reviewer":    webv1.AgentRole_AGENT_ROLE_REVIEWER,
}

func validPermissionLevel(level webv1.PermissionLevel) bool {
	return level >= webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && level <= webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
}

func validWorkerChoice(value *string) bool {
	return value != nil && validLeadReportText(*value, maxWorkerChoiceBytes)
}

func validOptionalWorkerChoice(value *string) bool {
	return value == nil || validWorkerChoice(value)
}

// validWorkerBranch follows Git's rules for a branch name (git check-ref-format --branch) and
// allows at most 255 bytes.
func validWorkerBranch(branch string) bool {
	if branch == "" || len(branch) > maxWorkerBranchBytes || !utf8.ValidString(branch) ||
		branch == "@" || branch == "HEAD" || strings.HasPrefix(branch, "-") ||
		strings.HasPrefix(branch, "/") || strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "//") || strings.Contains(branch, "@{") ||
		strings.ContainsAny(branch, " ~^:?*[\\") {
		return false
	}
	for _, r := range branch {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for component := range strings.SplitSeq(branch, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

// WorkerChangeKind is the kind of a change of a worker that its lead hears of.
type WorkerChangeKind int

const (
	// WorkerTurnEnded is a turn that the machine reported as ended, in any way.
	WorkerTurnEnded WorkerChangeKind = iota + 1
	// WorkerEnded is a worker that became stopped or failed.
	WorkerEnded
	// WorkerStalled is a working worker that stored no output for the stall's time in its turn.
	// The Agents part's sweep reports it.
	WorkerStalled
)

// WorkerChange is one change of a worker, passed to the registered function in the write that
// applies it.
type WorkerChange struct {
	Kind WorkerChangeKind
	// MachineID runs both the worker and its lead.
	MachineID string
	// WorkerID is the worker, and LeadID is the lead that started it.
	WorkerID, LeadID string
	// Turn is the turn that ended or stalled, or the worker's last turn when it ended.
	Turn int64
	// Outcome is how the turn ended, for WorkerTurnEnded.
	Outcome linkv1.TurnOutcome
	// State is "stopped" or "failed", for WorkerEnded.
	State string
	// FailureReason is the stored failure reason of a failed worker, such as "process_ended".
	FailureReason string
}

// WorkerChangeFunc receives the changes of workers in the write that applies each one. An error
// rolls the write back.
type WorkerChangeFunc func(ctx context.Context, tx *store.Tx, change WorkerChange) error

// RegisterWorkerChanges installs the function that hears every change of a worker. Call it once,
// before the server serves.
func (s *Service) RegisterWorkerChanges(changed WorkerChangeFunc) {
	s.workerChanges = changed
}

// workerChanged passes a change of an agent to the registered function when the agent is a worker.
func (s *Service) workerChanged(ctx context.Context, tx *store.Tx, agentID string, change WorkerChange) error {
	if s.workerChanges == nil {
		return nil
	}
	var leadID *string
	if err := tx.QueryRow(ctx, "SELECT machine_id, started_by_agent_id FROM agents WHERE id = $1", agentID).
		Scan(&change.MachineID, &leadID); err != nil {
		return err
	}
	if leadID == nil {
		return nil
	}
	change.WorkerID, change.LeadID = agentID, *leadID
	return s.workerChanges(ctx, tx, change)
}

// Worker is the Agents part's record of one worker, as LGTM Studio's tools read it.
type Worker struct {
	ID, Name, LeadID, MachineID, StartID string
	Role                                 webv1.AgentRole
	State                                webv1.AgentState
	// ActiveTurn is present only while a turn is active.
	ActiveTurn *int64
	// FailureReason is the stored reason of a failed worker.
	FailureReason *string
	Branch        *string
	// Folder is the worker's worktree, or its lead's folder for a worker in the lead's checkout.
	// It is empty when the worker's worktree was removed.
	Folder string
}

// Final reports whether the worker has stopped or failed.
func (w Worker) Final() bool {
	return w.State == webv1.AgentState_AGENT_STATE_STOPPED || w.State == webv1.AgentState_AGENT_STATE_FAILED
}

const workerSelect = `
SELECT w.id, w.name, w.started_by_agent_id, w.machine_id, coalesce(w.start_id, ''), w.role, w.state,
       w.active_turn, w.failure_reason, w.branch,
       CASE WHEN w.branch IS NULL THEN f.resolved_path ELSE coalesce(w.worktree_path, '') END
FROM agents w
JOIN projects p ON p.id = w.project_id AND p.machine_id = w.machine_id
JOIN repository_folders f ON f.id = p.folder_id AND f.machine_id = p.machine_id`

func scanWorker(row pgx.Row) (Worker, error) {
	var worker Worker
	var role, state string
	err := row.Scan(&worker.ID, &worker.Name, &worker.LeadID, &worker.MachineID, &worker.StartID, &role, &state,
		&worker.ActiveTurn, &worker.FailureReason, &worker.Branch, &worker.Folder)
	worker.Role = agentRoles[role]
	worker.State = webv1.AgentState(webv1.AgentState_value["AGENT_STATE_"+strings.ToUpper(state)])
	return worker, err
}

// WorkerOf reads one worker that the lead started. A worker that does not exist, or that another
// agent started, returns a refusal of the kind unknown worker.
func WorkerOf(ctx context.Context, q machines.Querier, leadID, workerID string) (Worker, error) {
	worker, err := scanWorker(q.QueryRow(ctx, workerSelect+`
WHERE w.id = $1 AND w.started_by_agent_id = $2`, workerID, leadID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Worker{}, errWorkerUnknown
	}
	return worker, err
}

// ListWorkers reads the workers that the lead started, at most 256, in the order they were started.
func ListWorkers(ctx context.Context, q machines.Querier, leadID string) ([]Worker, error) {
	rows, err := q.Query(ctx, workerSelect+`
WHERE w.started_by_agent_id = $1 ORDER BY w.id LIMIT $2`, leadID, maxWorkersListed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Worker, error) { return scanWorker(row) })
}

// LastAnswer returns the text of the agent's last finished turn, cut at a complete character to
// at most limit bytes, and whether it was cut. It is empty when no turn finished.
func LastAnswer(ctx context.Context, q machines.Querier, agentID string, limit int) (string, bool, error) {
	var answer string
	err := q.QueryRow(ctx, `
SELECT coalesce(string_agg(i.text, E'\n\n' ORDER BY i.number), '')
FROM agents a JOIN thread_items i ON i.agent_id = a.id AND i.turn = a.last_answer_turn AND i.kind = 'agent'
WHERE a.id = $1`, agentID).Scan(&answer)
	if err != nil {
		return "", false, err
	}
	if len(answer) <= limit {
		return answer, false, nil
	}
	cut := max(limit, 0)
	for cut > 0 && !utf8.RuneStart(answer[cut]) {
		cut--
	}
	return answer[:cut], true, nil
}

// StopWorker asks one of the lead's workers to stop, as the owner's StopAgent does. The caller
// holds the lock of the machine. The lead hears of the end in a notice.
func (s *Service) StopWorker(ctx context.Context, tx *store.Tx, machineID, leadID, workerID string) error {
	worker, err := WorkerOf(ctx, tx, leadID, workerID)
	if err != nil {
		return err
	}
	if worker.MachineID != machineID {
		return errWorkerUnknown
	}
	if worker.Final() {
		return errWorkerEnded
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	target := actionLead{agentID: workerID}
	if err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1",
		workerID).Scan(&target.startID, &target.state, &target.activeTurn); err != nil {
		return err
	}
	if err := s.stopAgent(ctx, tx, machine, target); errors.Is(err, errActionEnded) {
		return errWorkerEnded
	} else if err != nil {
		return err
	}
	return nil
}

var errResumeBranchHeld = store.NewDomainError("Another worker's worktree holds the branch.")

// resumedFolder is where a resumed start runs and how it holds its folder.
type resumedFolder struct {
	id, goal string
	// worker is true for a worker. A worker's original goal is its task.
	worker bool
	// hold is true when the start holds the folder: a lead, or a worker without a branch.
	hold bool
	// beside are the agents whose holds a resumed lead shares: its own workers.
	beside []string
}

// resumeFolder reads the folder of an agent's resume and completes the start's place. A worker
// without a branch shares its lead's claim. A worker with a branch runs in its stored worktree, or
// makes it again when its first start never reported one. A lead shares the folder with its own
// living workers, and a worker with its lead and the lead's other workers. Any other hold refuses.
func (s *Service) resumeFolder(ctx context.Context, tx *store.Tx, agentID, machineID string, start *linkv1.StartAgent) (resumedFolder, error) {
	var folder resumedFolder
	var startedBy, task, branch, worktree *string
	if err := tx.QueryRow(ctx, `
SELECT f.id, f.resolved_path, f.first_commit, p.goal, a.started_by_agent_id, a.task, a.branch, a.worktree_path
FROM agents a
JOIN projects p ON p.id = a.project_id AND p.machine_id = a.machine_id
JOIN repository_folders f ON f.id = p.folder_id AND f.machine_id = p.machine_id AND f.repository_id = p.repository_id
WHERE a.id = $1 AND a.machine_id = $2`, agentID, machineID).Scan(
		&folder.id, &start.ResolvedPath, &start.FirstCommit, &folder.goal, &startedBy, &task, &branch, &worktree); err != nil {
		return resumedFolder{}, err
	}
	group := agentID
	if startedBy != nil {
		folder.worker, folder.goal, group = true, *task, *startedBy
		if branch != nil {
			if worktree != nil {
				start.ResolvedPath = *worktree
				return folder, nil
			}
			held, err := workerBranchHeld(ctx, tx, folder.id, *branch, agentID)
			if err != nil {
				return resumedFolder{}, err
			}
			if held {
				return resumedFolder{}, errResumeBranchHeld
			}
			start.WorktreeBranch = proto.String(*branch)
			return folder, nil
		}
		start.SharedClaimAgentId = proto.String(*startedBy)
	}
	folder.hold = true
	var own, other bool
	if err := tx.QueryRow(ctx, `
SELECT coalesce(f.held_by_agent_id = $2, false)
           OR EXISTS (SELECT FROM folder_holds WHERE folder_id = f.id AND agent_id = $2),
       coalesce(f.held_by_agent_id NOT IN ($2, $3), false) OR EXISTS (
           SELECT FROM folder_holds h LEFT JOIN agents ha ON ha.id = h.agent_id
           WHERE h.folder_id = f.id AND h.agent_id <> $2
               AND coalesce(ha.started_by_agent_id, h.agent_id) <> $3)
FROM repository_folders f WHERE f.id = $1`, folder.id, agentID, group).Scan(&own, &other); err != nil {
		return resumedFolder{}, err
	}
	if own {
		return resumedFolder{}, errResumeCleaningUp
	}
	if other {
		return resumedFolder{}, errResumeFolderHeld
	}
	if !folder.worker {
		rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE started_by_agent_id = $1 ORDER BY id", agentID)
		if err != nil {
			return resumedFolder{}, err
		}
		if folder.beside, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return resumedFolder{}, err
		}
	}
	return folder, nil
}

// reserve holds the folder for the resumed start, when the start holds one.
func (f resumedFolder) reserve(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	switch {
	case !f.hold:
		return nil
	case f.worker:
		return projects.AddFolderHold(ctx, tx, f.id, agentID, startID)
	default:
		return projects.ReserveLeadFolderBeside(ctx, tx, f.id, agentID, startID, f.beside)
	}
}
