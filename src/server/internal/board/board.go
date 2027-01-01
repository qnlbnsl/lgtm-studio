// Package board holds the Board part: the sprints and tasks of a project, the readiness of a
// task, claims, finishing a task with an outcome, the history of each task, the moves of the
// project's workflow, and the calls of WorkService that follow and change them. Stage 1, part 3.
//
// A sprint belongs to one project and keeps a copy of the project's effective workflow from the
// moment it was planned. A task belongs to one sprint. The Teams part calls the functions of this
// package from the tools of the server lgtm, inside Link's write, which holds the lock of the
// machine. The website calls WorkService. Every write of the Board holds the lock of the machine
// that runs the project, so the writes of one project never interleave.
package board

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

//go:embed migrations/*.sql
var embeddedMigrations embed.FS

// Migrations provides the embedded schema of the Board part to the store.
func Migrations() store.Migrations {
	files, err := fs.Sub(embeddedMigrations, "migrations")
	if err != nil {
		panic(err)
	}
	return store.Migrations{Part: "board", Files: files}
}

// The topics of the change feed that the Board records.
const (
	// topicSprints is scoped by the project.
	topicSprints = "sprints"
	// topicRepositorySprints is scoped by the repository, for the Board of a repository.
	topicRepositorySprints = "repository_sprints"
	// topicTasks is scoped by the project.
	topicTasks = "tasks"
)

// The limits of the fields, as the contract states them.
const (
	maxIDBytes          = 128
	maxSprintNameBytes  = 256
	maxSprintGoalBytes  = 4096
	maxEpicBytes        = 128
	maxSprintDepends    = 32
	maxPlanBytes        = 32 << 10
	maxPlanPathBytes    = 1024
	maxOutputBytes      = 4096
	maxInventoryBytes   = 8192
	maxOutputURLBytes   = 2048
	maxTasksPerCall     = 16
	maxTasksCallBytes   = 61_440
	maxTitleBytes       = 256
	maxBriefBytes       = 16 << 10
	maxTaskFiles        = 64
	maxFilesBytes       = 8192
	maxPathBytes        = 1024
	maxTaskDepends      = 32
	maxDoneWhenBytes    = 4096
	maxPlanSectionBytes = 256
	maxSummaryBytes     = 20 << 10
	maxHandoffNoteBytes = 4096
	maxChangedFiles     = 256
	maxEventNoteBytes   = 1024
	maxHistory          = 128
	maxListedTasks      = 128
	// maxListBytes keeps a reply that lists records within the link's 65,536 bytes.
	maxListBytes = 60 << 10
)

// LeadMessageFunc sends a lead a message from LGTM Studio in the caller's write, which holds the
// lock of the lead's machine. The application wires it to the Agents part.
type LeadMessageFunc func(ctx context.Context, tx *store.Tx, machineID, leadID, text string) error

// Board is the Board part.
type Board struct {
	ImportReviewReply      func(context.Context, *store.Tx, string, string) (string, bool, error)
	ImportOperationPending func(context.Context, *store.Tx, string) (bool, error)
	CompositionProgress    func(context.Context, *store.ReadTx, string, *webv1.GetImportProgressResponse) error
	DrawingProgress        func(context.Context, *store.ReadTx, string) ([]*webv1.ImportDrawingWork, error)
	UIListPending          func(context.Context, *store.Tx, []string) (bool, error)
	ImportHistory          func(context.Context, string, machinecalls.Request) (machinecalls.Result, error)
	StopImport             func(context.Context, *store.Tx, string) error
	CancelImportMap        func(context.Context, *store.Tx, string) error
	ImportOnline           func(string) bool
	OnTaskCompleted        func(context.Context, *store.Tx, string, string) error
	registerSuites         func(context.Context, *store.Tx, string, []string) error
	effectiveLevel         levelReader
	highestLevel           levelReader
	beforeEdit             func(context.Context, machines.Querier, string, []string) (string, error)
	importSettings         func(context.Context, *store.Tx, string) error
	deliverLocal           func(context.Context, *store.Tx, string, string) (bool, error)
	checkImport            func(context.Context, *store.Tx, string, bool) (string, string, error)
	publishImport          func(context.Context, *store.Tx, string, string) error
	modelPolicy            *modelpolicy.Service
	db                     *store.Store
	registry               *machines.Registry
	workflows              *workflow.Service
	tellLead               LeadMessageFunc
	mergeFixSprint         func(context.Context, *store.Tx, string, string) (string, error)
}

// New returns the Board part over the store, the machines' registry and the Workflow part.
func New(db *store.Store, registry *machines.Registry, workflows *workflow.Service) *Board {
	b := &Board{db: db, registry: registry, workflows: workflows}
	if workflows != nil {
		workflows.Replaced = b.restartStage
	}
	return b
}

// SetTaskExtras connects ordinary board tasks to both deferred import choices.
func (b *Board) SetTaskExtras(register func(context.Context, *store.Tx, string, []string) error, beforeEdit func(context.Context, machines.Querier, string, []string) (string, error)) {
	b.beforeEdit = beforeEdit
	b.registerSuites = register
}

// SetLeadMessages installs the function that tells a lead what the owner changed. Call it once,
// before the server serves. Without it, the lead is not told.
func (b *Board) SetLeadMessages(tell LeadMessageFunc) { b.tellLead = tell }

// SetFixSprintMerge installs the automatic integration of an invisible fix sprint. The function
// returns a gate refusal sentence when the run or the checkout prevents an integration.
func (b *Board) SetFixSprintMerge(merge func(context.Context, *store.Tx, string, string) (string, error)) {
	b.mergeFixSprint = merge
}

// Refusal is a rule that an agent's call broke. The Teams part returns it as the refusal of the
// tool call, with its kind and its one sentence.
type Refusal struct {
	PreviewFailure *webv1.ImportPreviewFailure
	Kind           linkv1.ToolRefusalKind
	Sentence       string
	// Passes is true for a refusal that another try can lift without a change of the task.
	Passes bool
}

func (r *Refusal) Error() string { return r.Sentence }

func refuse(kind linkv1.ToolRefusalKind, sentence string) error {
	return &Refusal{Kind: kind, Sentence: sentence}
}

func invalid(sentence string) error {
	return refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, sentence)
}

var (
	errNotLead      = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD, "Only a lead can use this tool.")
	errNotWorker    = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_WORKER, "Only a worker can use this tool.")
	errSprintUnkown = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SPRINT_UNKNOWN, "No sprint of this project has that identifier.")
	errTaskUnknown  = refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN, "No task of this project has that identifier.")
)

// querier reads rows. Both a write and a read transaction of the store are one.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Agent is the Agents part's record of an agent, as the Board reads it.
type Agent struct {
	ID        string
	ProjectID string
	MachineID string
	Name      string
	// Role is the stored role of a lead, worker or chat.
	Role string
	// LeadID names the parent of a worker or scoped chat.
	LeadID   string
	Harness  string
	ModelID  string
	EffortID string
	// State is "starting", "working", "idle", "stopped" or "failed".
	State string
}

// IsLead reports whether the agent is a lead: a project lead or a team lead.
func (a Agent) IsLead() bool { return a.Role == "lead" || a.Role == roleTeamLead }

// A chat takes no team assignments. Repository chats can address project leads directly.
func (a Agent) isChat() bool {
	return a.Role == "project_chat" || a.Role == "repository_chat" || a.Role == "global_chat"
}

// Ended reports whether the agent stopped or failed.
func (a Agent) Ended() bool { return a.State == "stopped" || a.State == "failed" }

// EndedForGood is the SQL condition that the agent with this alias has ended and does not start
// again by itself, after a restart of its machine, a pause or the renewal of its sign-in.
func EndedForGood(agent string) string {
	return "(" + agent + ".state IN ('stopped', 'failed') AND " + agent + ".resume_mark IS NULL AND coalesce(" + agent + ".sign_in_renewal, '') <> 'stopping')"
}

// ReadAgent returns the Board's view of an agent. It returns the refusal "unknown worker" when no
// agent has the identifier.
func ReadAgent(ctx context.Context, q querier, agentID string) (Agent, error) {
	var a Agent
	var lead, model, effort *string
	err := q.QueryRow(ctx, `
SELECT id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state
FROM agents WHERE id = $1`, agentID).Scan(&a.ID, &a.ProjectID, &a.MachineID, &a.Name, &a.Role, &lead,
		&a.Harness, &model, &effort, &a.State)
	if errors.Is(err, pgx.ErrNoRows) {
		return Agent{}, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, "No agent has that identifier.")
	}
	if err != nil {
		return Agent{}, err
	}
	a.LeadID, a.ModelID, a.EffortID = deref(lead), deref(model), deref(effort)
	return a, nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// validID reports whether an identifier from a request can name a record.
func validID(id string) bool {
	return id != "" && len(id) <= maxIDBytes && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r == 0x7f })
}

// validLine reports whether a name or a title is nonblank, short enough, and free of control
// characters.
func validLine(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= limit && utf8.ValidString(s) &&
		!strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// validText reports whether text is short enough and holds no control character other than a
// line break or a tab.
func validText(s string, limit int) bool {
	return len(s) <= limit && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return (r < 0x20 && r != '\n' && r != '\t' && r != '\r') || r == 0x7f
	})
}

// cut returns s cut to at most limit bytes on a character boundary.
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

// lockProject takes the lock of the machine that runs a project, unless the caller's write holds
// it already, and returns the project's machine, lead and repository. It returns found false when
// no project has the identifier.
func (b *Board) lockProject(ctx context.Context, tx *store.Tx, projectID string, held bool) (project, bool, error) {
	p, found, err := readProject(ctx, tx, projectID)
	if err != nil || !found {
		return p, found, err
	}
	if !held && b.registry != nil {
		if _, err := b.registry.Lock(ctx, tx, p.MachineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
			return p, false, err
		}
	}
	return p, true, nil
}

// project is the Projects part's record of a project, as the Board reads it.
type project struct {
	ID           string
	RepositoryID string
	MachineID    string
	LeadID       string
	Import       bool
}

func readProject(ctx context.Context, q querier, projectID string) (project, bool, error) {
	p := project{ID: projectID}
	err := q.QueryRow(ctx, "SELECT repository_id, machine_id, lead_agent_id, import_request_id IS NOT NULL FROM projects WHERE id = $1", projectID).
		Scan(&p.RepositoryID, &p.MachineID, &p.LeadID, &p.Import)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, false, nil
	}
	return p, err == nil, err
}

// tellProjectLead sends the project's lead a message from LGTM Studio. The write holds the lock
// of the project's machine.
func (b *Board) tellProjectLead(ctx context.Context, tx *store.Tx, p project, text string) error {
	if b.tellLead == nil || p.LeadID == "" {
		return nil
	}
	return b.tellLead(ctx, tx, p.MachineID, p.LeadID, text)
}

// recordSprint records a change of a sprint for both watches of sprints.
func recordSprint(tx *store.Tx, p project, sprintID string) error {
	if err := tx.RecordOnce(store.ChangeRef{Topic: topicSprints, Scope: p.ID, Key: sprintID, Change: store.Saved}); err != nil {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: topicRepositorySprints, Scope: p.RepositoryID, Key: sprintID, Change: store.Saved})
}

// recordTask records a change of a task. The task's sprint changes with it, because the sprint
// counts its tasks.
func recordTask(ctx context.Context, tx *store.Tx, taskID string) error {
	var projectID, sprintID, repositoryID string
	var open bool
	err := tx.QueryRow(ctx, `
SELECT t.project_id, t.sprint_id, s.repository_id, t.state NOT IN ('done','dropped') FROM tasks t JOIN sprints s ON s.id = t.sprint_id
WHERE t.id = $1`, taskID).Scan(&projectID, &sprintID, &repositoryID, &open)
	if err != nil {
		return err
	}
	if open {
		if err := reopenSprintTeam(ctx, tx, sprintID); err != nil {
			return err
		}
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: topicTasks, Scope: projectID, Key: taskID, Change: store.Saved}); err != nil {
		return err
	}
	return recordSprint(tx, project{ID: projectID, RepositoryID: repositoryID}, sprintID)
}

func (b *Board) SetModelPolicy(policy *modelpolicy.Service) {
	b.modelPolicy = policy
	if policy != nil {
		policy.SetTaskChanged(recordTask)
	}
}

func (b *Board) AssignmentBinding(ctx context.Context, tx *store.Tx, agent string) (*webv1.ModelContinuationBinding, error) {
	if b.modelPolicy == nil {
		return nil, nil
	}
	return b.modelPolicy.Binding(ctx, tx, agent)
}
