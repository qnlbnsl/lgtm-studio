package agents

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	md "github.com/qnlbnsl/lgtm-studio/src/server/modeldefaults"
)

const (
	// workerStartTTL is the lifetime of a worker's StartAgent, as for a resume.
	workerStartTTL = resumeStartTTL
	// maxWorkerBranchBytes is the longest branch that a worker may be given.
	maxWorkerBranchBytes = 255
	// maxWorkerChoiceBytes is the longest harness, model or effort identifier.
	maxWorkerChoiceBytes = 128
	// maxWorkersListed is the most workers that ListWorkers returns.
	maxWorkersListed = 256
)

// WorkerRefusal is a refusal of a lead's request about a worker. The calling agent reads its
// sentence, so the sentence is fixed and chosen by the server.
type WorkerRefusal struct {
	Kind     linkv1.ToolRefusalKind
	Sentence string
	// Passes is true for a shortage that ends by itself, as workflow.Refusal says it.
	Passes bool
	// MachineID is the machine whose place or branch another agent holds. Empty for every other refusal.
	MachineID string
	// HolderID is the agent that holds the branch. Empty when the machine is full.
	HolderID string
}

func (r *WorkerRefusal) Error() string { return r.Sentence }

// Refusal returns the sentence, which is made for a person, to a part that does not know this type.
func (r *WorkerRefusal) Refusal() string { return r.Sentence }

func refuseWorker(kind linkv1.ToolRefusalKind, sentence string) error {
	return &WorkerRefusal{Kind: kind, Sentence: sentence}
}

// refusedElsewhere is a refusal of a start on another machine than the lead's.
type refusedElsewhere struct {
	error
	machineID string
}

func (r *refusedElsewhere) Unwrap() error { return r.error }

// RefusedMachine returns the machine that refused a start, or lead when it was the lead's own.
func RefusedMachine(err error, lead string) string {
	if r := (*refusedElsewhere)(nil); errors.As(err, &r) {
		return r.machineID
	}
	return lead
}

// refusedOn adds the machine, and the agent that holds the branch, to a refusal of refuseWorker.
func refusedOn(refusal error, machineID, holderID string) error {
	r := *refusal.(*WorkerRefusal)
	r.MachineID, r.HolderID = machineID, holderID
	return &r
}

var (
	errWorkerNotALead     = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD, "Only a project lead has these tools.")
	errWorkerNotWorking   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING, "A tool works only during the lead's turn.")
	errWorkerMachineFull  = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, workflow.MachineFull)
	errWorkerLevelTooHigh = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH, "A worker's permission level cannot be above its lead's.")
	errImportReadOnly     = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Studio could not start this import assignment with read-only access. The import lead needs to request write access from the owner before retrying without permission_level.")
	errWorkerChoice       = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, "The harness, model or effort is not in the machine's latest description.")
	// errWorkerLevelNotOffered refuses a worker at a level that its harness does not offer (issue 272).
	errWorkerLevelNotOffered = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, selection.ErrLevelNotOffered.Error())
	errWorkerBranch          = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_INVALID, "The branch breaks Git's rules for a branch name or is longer than 255 bytes.")
	errWorkerBranchHeld      = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_HELD, "A living worker's worktree already holds this branch.")
	errWorkerBranchBeside    = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A worker in the lead's checkout cannot have a branch.")
	errExplorerAssignment    = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Use role explorer for discovery only, with read_only, read_only_boundary, in_lead_checkout and just read_only_scouting.")
	errWorkerRole            = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Choose explorer, builder, test writer, reviewer or team lead.")
	errWorkerBoundary        = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Use read_only_boundary only for an explorer or a scouting builder with read_only_scouting and no writes_code. For a reviewer, omit read_only_boundary and use permission_level read_only.")
	errWorkerComplexity      = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The complexity must be low, medium or high.")
	errWorkerTaskRole        = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The role does not fit the kind of this task. A builder takes a build or other task, a test writer a tests task, and a reviewer a review task.")
	errWorkerTestsUnpaired   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "No build task names this tests task. Add the build task with this tests task in tests_task_id, then start the test writer.")
	errWorkerReviewSubject   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A reviewer needs submitted work: its review task, or the assignment of the reviewed worker in reviewed_subject_id. To look at something before work is submitted, start a builder with permission_level read_only.")
	errWorkerTask            = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The task is blank, is not valid text, or is longer than 32,768 bytes.")
	errWorkerUnknown         = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER, "The worker does not exist, or this lead did not start it.")
	errWorkerEnded           = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED, "The worker has ended.")
	errWorkerLeadWorktree    = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING, "The lead's worktree is not known yet.")
	errWorkerFallbacks       = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The fallback harnesses must be at most 8 "+
		"supported harnesses without repeats and without the named harness, and cannot come with a model or an effort.")
	errWorkerNoCheckout   = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The workflow gives this agent no checkout, so it takes no branch and no lead's checkout.")
	errWorkerLeadPrivate  = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The lead works in a private folder without the repository, so no agent can share its checkout.")
	errWorkerTeamCheckout = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A team lead works in a worktree of its own, "+
		"not in the lead's checkout.")
	errWorkerUsageLimit = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT, "Every permitted harness, model "+
		"and effort is close to a usage limit of its account.")
	errWorkerNoOtherVendor = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR, "No harness of another vendor than "+
		"the reviewed work's can start on the machine, and the workflow requires a review of another vendor.")
	errWorkerAskSameVendor = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR, "No model of another vendor than "+
		"the author's can review this task now. Ask the owner with ask_owner, the review's task_id and same_vendor_review true.")
	errWorkerAskSameVendorImport = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR, "No model of another vendor than "+
		"the author's can review this candidate now. Ask the owner with ask_owner, the same reviewed_subject_id and same_vendor_review true.")
	errWorkerReviewChanged = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_OTHER_VENDOR, "The review or the chosen reviewer "+
		"changed after the owner allowed it. Ask the owner again with ask_owner and same_vendor_review true.")
	errWorkerPlacement       = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The machine for new agents is not available.")
	errWorkerPlacementFolder = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, "The repository has no folder on the machine for new agents.")
	errWorkerWorkGone        = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, "The machine with the work that this start continues was removed.")
	errWorkerPlacementShared = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A worker in the lead's checkout must run on the lead's machine.")
	errWorkerReviewFallbacks = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A reviewer without a harness "+
		"gets the harness that LGTM Studio chooses, so it takes no fallback harnesses.")
)

// maxStartPointBytes is the longest start point of a worktree, as the contract allows.
const maxStartPointBytes = 255

// WorkerStart is a lead's request for a worker, which StartWorker stores.
type WorkerStart struct {
	// ImportRepairID is set only by the coordinator for a rejected candidate.
	ImportRepairID string
	// PreviousReviewer is resolved by the board from the submitted work.
	PreviousReviewer                                                string
	DiscoveryPart                                                   string
	TaskID, PairedAssignmentID, ReviewedSubjectID, UserModelGrantID string
	ImageReview                                                     bool
	// ReviewWork is the version of the reviewed work of a start with a grant, from the Board.
	ReviewWork           string
	ReadOnlyBoundary     bool
	WorkArea             webv1.ModelWorkArea
	ComplexityReason     string
	RequiredCapabilities []webv1.ModelCapability
	// LeadID is the calling agent. Its place in the workflow decides which agents it can start.
	LeadID string
	// Agent is the place of the new agent in the workflow. When it is empty, the workflow must have
	// one place of the role that the caller can start.
	Agent string
	// RunID, Step and Attempt name the step of a workflow run that the server starts the agent for. The run
	// is the one of the project, or one that a step started.
	RunID, Step string
	Attempt     int
	// StartPoint is the branch that the new branch of a step's agent starts from, and StartPointAgent is the
	// agent whose machine has it.
	StartPoint, StartPointAgent string
	// Queued marks a start that waited for a place, so its lead can be idle now.
	Queued bool
	// Role is explorer, builder, test writer, reviewer or team lead.
	Role webv1.AgentRole
	// Task is the worker's first message, at most 32,768 bytes.
	Task                                string
	AssignmentLabel, AssignmentSprintID string
	// Governed starts accept only legacy choices matching a one-start grant.
	// Fallback lists are for installations without the model policy.
	Harness           string
	FallbackHarnesses []string
	ModelID, EffortID *string
	// A board task supplies its saved classification.
	Complexity linkv1.WorkerComplexity
	// PermissionLevel is unspecified for the default: the worker level of the permission settings,
	// or the lead's effective level when that is narrower.
	PermissionLevel webv1.PermissionLevel
	// Branch is the branch of a worktree of the worker's own. When it is absent and InLeadCheckout
	// is false, the server chooses a branch.
	Branch *string
	// InLeadCheckout asks for a worker that works in its lead's folder with the lead's claim. It
	// may not be combined with Branch.
	InLeadCheckout bool
	// Review carries the workflow vendor rule and the reviewed work.
	Review *ReviewChoice
}

// ReviewChoice is what the start of a reviewer on a review task needs from the Board (stage 1,
// part 3, sprint B).
type ReviewChoice struct {
	// SubjectVendor is the vendor of the holder of the task under review.
	SubjectVendor string
	// Rule is the workflow's rule for the vendor of a reviewer. Unspecified means other preferred.
	Rule webv1.ReviewVendorRule
	// StartPoint is the commit from which the reviewer's new worktree branch is made, or
	// empty for the lead's commit. SubjectAgent is the agent whose machine has it.
	StartPoint, SubjectAgent string
}

// continues returns the agent whose work a start goes on from, or an empty text. folderLead is the agent
// whose checkout an agent of a step shares.
func (r WorkerStart) continues(folderLead string) string {
	switch {
	case r.InLeadCheckout && r.Step != "":
		return folderLead
	case r.InLeadCheckout:
		return ""
	case r.StartPoint != "":
		return r.StartPointAgent
	case r.Review != nil && r.Review.StartPoint != "":
		return r.Review.SubjectAgent
	}
	return ""
}

// StartedWorker names the worker that StartWorker stored and the start it queued.
type StartedWorker struct {
	// Continuing means the existing process needs the new brief after the claim.
	Continuing                   bool
	Resolution                   *webv1.ModelResolution
	ID, Name, StartID, ProjectID string
	// Branch is the branch of the worker's worktree, whether the lead named it or the server
	// chose it. It is absent for a worker in its lead's checkout.
	Branch *string
	// ModelID and EffortID are what the worker starts with, whether the lead named them or the
	// registry chose them. They are empty for the adapter's defaults.
	ModelID, EffortID string
	// Harness is the harness that the worker starts on: the named one, a fallback that usage
	// selected, or the one that the server chose.
	Harness string
	// SameVendor is true when a reviewer runs on the vendor of its subject's holder.
	SameVendor bool
}

// A read-only reviewer already has the requested restriction. The extra flag
// must not classify it as a scouting builder or change the review policy.
func (r WorkerStart) scoutingBoundary() (bool, error) {
	if !r.ReadOnlyBoundary || (r.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER && r.PermissionLevel == webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY) {
		return false, nil
	}
	if (r.Role != webv1.AgentRole_AGENT_ROLE_BUILDER && r.Role != webv1.AgentRole_AGENT_ROLE_EXPLORER) || !slices.Contains(r.RequiredCapabilities, webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING) || slices.Contains(r.RequiredCapabilities, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE) {
		return false, errWorkerBoundary
	}
	return true, nil
}

// StartWorker stores a worker, its first item, its start, its hold, its role instructions and the
// command StartAgent in the caller's write. The caller holds the lock of the machine, as Link does
// for CallTool.
// A request that breaks a rule returns a *WorkerRefusal before anything is written.
// link.ErrAgentStartsNotReady means that the machine's start gate is closed for a moment.
func (s *Service) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request WorkerStart) (StartedWorker, error) {
	var out StartedWorker
	err := tx.Savepoint(ctx, func(child *store.Tx) error {
		var err error
		out, err = s.startWorker(ctx, child, machineID, request)
		return err
	})
	return out, err
}

func (s *Service) startWorker(ctx context.Context, tx *store.Tx, machineID string, request WorkerStart) (_ StartedWorker, err error) {
	caller, place, err := s.startPlace(ctx, tx, &request)
	if err != nil {
		return StartedWorker{}, err
	}
	roleText, label, ok := workerRole(request.Role)
	if !ok {
		return StartedWorker{}, errWorkerRole
	}
	// Check the role independently of model selection, including on installations
	// without model defaults. An explorer cannot be repurposed as a board worker.
	if request.Role == webv1.AgentRole_AGENT_ROLE_EXPLORER {
		_, known := roles.DiscoveryTask(request.DiscoveryPart)
		if !known || request.PermissionLevel != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY ||
			!request.InLeadCheckout || request.Branch != nil || request.TaskID != "" || request.AssignmentSprintID != "" ||
			request.ReviewedSubjectID != "" || request.PairedAssignmentID != "" || !request.ReadOnlyBoundary ||
			!slices.Equal(request.RequiredCapabilities, []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}) {
			return StartedWorker{}, errExplorerAssignment
		}
	} else if request.DiscoveryPart != "" {
		return StartedWorker{}, errExplorerAssignment
	}
	if !validMessageText(request.Task) {
		return StartedWorker{}, errWorkerTask
	}
	if request.InLeadCheckout && request.Branch != nil {
		return StartedWorker{}, errWorkerBranchBeside
	}
	teamLead := roleText == roleTeamLead
	if teamLead && request.InLeadCheckout {
		return StartedWorker{}, errWorkerTeamCheckout
	}
	if request.Branch != nil && !validWorkerBranch(*request.Branch) {
		return StartedWorker{}, errWorkerBranch
	}
	// Ordinary starts leave the legacy choices empty for the saved assignment policy.
	if (request.Harness != "" && !validWorkerChoice(&request.Harness)) || !validOptionalWorkerChoice(request.ModelID) ||
		!validOptionalWorkerChoice(request.EffortID) {
		return StartedWorker{}, errWorkerChoice
	}
	serverChoosesReviewer := request.Harness == "" && request.Review != nil
	if serverChoosesReviewer && len(request.FallbackHarnesses) > 0 {
		return StartedWorker{}, errWorkerReviewFallbacks
	}
	if _, known := linkv1.WorkerComplexity_name[int32(request.Complexity)]; !known {
		return StartedWorker{}, errWorkerComplexity
	}
	if request.PermissionLevel != webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED && !validPermissionLevel(request.PermissionLevel) {
		return StartedWorker{}, errWorkerLevelTooHigh
	}
	if request.Harness != "" && !selection.ValidFallbacks(request.Harness, request.FallbackHarnesses, leadHarness,
		request.ModelID != nil || request.EffortID != nil) {
		return StartedWorker{}, errWorkerFallbacks
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return StartedWorker{}, err
	}

	var lead struct {
		role, state, projectID, harness string
		permission                      webv1.PermissionLevel
	}
	err = tx.QueryRow(ctx, `
SELECT role, state, project_id, harness, permission_level FROM agents WHERE id = $1 AND machine_id = $2`,
		request.LeadID, machineID).Scan(&lead.role, &lead.state, &lead.projectID, &lead.harness, &lead.permission)
	if errors.Is(err, pgx.ErrNoRows) {
		return StartedWorker{}, errWorkerNotALead
	}
	if err != nil {
		return StartedWorker{}, err
	}
	switch {
	case lead.state == "working" || request.Step != "":
	case !request.Queued:
		return StartedWorker{}, errWorkerNotWorking
	case lead.state != "idle" && lead.state != "starting":
		if caller == nil {
			return StartedWorker{}, errWorkerNotWorking
		}
		return StartedWorker{}, &NoPlace{RunID: caller.RunID, Agent: request.Agent, Reason: "The lead of this start has stopped."}
	}

	if paused, err := startsPaused(ctx, tx, lead.projectID, request.LeadID, teamLead); err != nil {
		return StartedWorker{}, err
	} else if paused {
		if caller == nil {
			return StartedWorker{}, projects.ErrPaused
		}
		return StartedWorker{}, &NoPlace{RunID: caller.RunID, Agent: request.Agent, Alone: true, Reason: projects.ErrPaused.Error()}
	}

	var projectMachine, projectFolder, repositoryID string
	if err := tx.QueryRow(ctx, "SELECT machine_id FROM projects WHERE id = $1", lead.projectID).Scan(&projectMachine); err != nil {
		return StartedWorker{}, err
	}
	// Tool calls already hold the caller's machine. Use a nonblocking lock for a second machine
	// so that two leads placing work on each other's machines can retry.
	if projectMachine != machineID {
		if _, err := s.registry.TryLock(ctx, tx, projectMachine); err != nil && !errors.Is(err, machines.ErrNoMachine) {
			return StartedWorker{}, err
		}
	}
	var selected *string
	var importing bool
	if err := tx.QueryRow(ctx, `
SELECT folder_id, repository_id, new_agents_machine_id, import_request_id IS NOT NULL FROM projects WHERE id = $1`, lead.projectID).
		Scan(&projectFolder, &repositoryID, &selected, &importing); err != nil {
		return StartedWorker{}, err
	}
	if request.ImportRepairID != "" {
		if !importing || place != nil && place.Folder != webv1.AgentFolder_AGENT_FOLDER_OWN {
			return StartedWorker{}, errImportRepair
		}
		if err := authorizeImportRepair(ctx, tx, lead.projectID, request); err != nil {
			return StartedWorker{}, err
		}
	}
	if importing {
		explorer := request.Role == webv1.AgentRole_AGENT_ROLE_EXPLORER
		allowed, err := projects.ImportWorkApproved(ctx, tx, lead.projectID, explorer)
		if err != nil {
			return StartedWorker{}, err
		}
		if !allowed {
			return StartedWorker{}, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Only read-only explorers can start during Define. Other work needs the owner's approval in an active import.")
		}
		if !explorer && request.TaskID == "" {
			switch {
			case request.ImportRepairID != "":
			case teamLead && request.AssignmentSprintID != "":
			case request.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER && request.ReviewedSubjectID != "":
			default:
				return StartedWorker{}, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Start an import worker with an approved task, a team lead with its sprint, or a reviewer with its submitted subject.")
			}
		}
	}
	// An agent that gets no checkout needs no folder of the repository. Its own folder follows below.
	private := place != nil && place.Folder == webv1.AgentFolder_AGENT_FOLDER_NONE
	folderLead := request.LeadID
	if request.Step != "" && !private {
		if folderLead, err = workflow.FolderLead(ctx, tx, request.RunID, request.Step, request.LeadID); err != nil {
			return StartedWorker{}, err
		}
	}
	target := projectMachine
	if selected != nil {
		target = *selected
	}
	// Only one machine has the work that the agent continues, so the choice of a machine for new agents does
	// not count for this start.
	var workFolder *string
	continued := request.continues(folderLead)
	if private {
		continued = ""
	}
	if continued != "" {
		if err := tx.QueryRow(ctx, "SELECT machine_id, checkout_folder_id FROM agents WHERE id = $1", continued).Scan(&target, &workFolder); err != nil {
			return StartedWorker{}, err
		}
	}
	onLeadMachine := target == machineID
	// The agent occupies a machine beside the one where the project or its lead works.
	away := !onLeadMachine || target != projectMachine
	if !onLeadMachine {
		if request.InLeadCheckout && continued == "" {
			return StartedWorker{}, errWorkerPlacementShared
		}
		machine, err = s.registry.TryLock(ctx, tx, target)
		if errors.Is(err, machines.ErrNoMachine) {
			if continued != "" {
				return StartedWorker{}, errWorkerWorkGone
			}
			return StartedWorker{}, errWorkerPlacement
		}
		if err != nil {
			return StartedWorker{}, err
		}
		closed := ""
		if machine.Approval != machines.ApprovalApproved || !machine.RunsAgents {
			closed = "runs no agents"
		} else if presence, err := s.commands.Presence(ctx, tx, []string{target}); err != nil {
			return StartedWorker{}, err
		} else if !presence[target].Held {
			closed = "is not connected"
		}
		switch {
		case closed == "":
		case continued != "" && caller != nil:
			return StartedWorker{}, &NoPlace{RunID: caller.RunID, Agent: request.Agent, Alone: true,
				Reason: "The machine " + machine.Name + " has the work that this start continues, and it " + closed + "."}
		default:
			return StartedWorker{}, errWorkerPlacement
		}
		machineID = target
		defer func() {
			if refusal := (*WorkerRefusal)(nil); errors.As(err, &refusal) || modelpolicy.Refusal(err) {
				err = &refusedElsewhere{err, target}
			}
		}()
	}

	var from leadCheckout
	var folderID, resolvedPath string
	var firstCommit *string
	var roots []string
	if !private {
		if from, err = readLeadCheckout(ctx, tx, folderLead, machineID); err != nil {
			return StartedWorker{}, err
		}
		if from.agentID != folderLead && request.InLeadCheckout {
			return StartedWorker{}, errWorkerLeadPrivate
		}
		checkoutID := from.folderID
		if checkoutID == nil {
			checkoutID = workFolder
		}
		if checkoutID == nil && target == projectMachine {
			checkoutID = &projectFolder
		}
		err = tx.QueryRow(ctx, `
SELECT id, resolved_path, first_commit, root_commits FROM repository_folders
WHERE repository_id = $1 AND machine_id = $2 AND ($3::text IS NULL OR id = $3)
ORDER BY id LIMIT 1`, repositoryID, machineID, checkoutID).Scan(&folderID, &resolvedPath, &firstCommit, &roots)
		if errors.Is(err, pgx.ErrNoRows) {
			return StartedWorker{}, errWorkerPlacementFolder
		}
		if err != nil {
			return StartedWorker{}, err
		}
	}

	// A worker's level is at most the level that its lead passes on, which counts a lowering that waits
	// to be applied. Without a level the worker gets the settings' worker level, capped by it.
	leadLevel, err := passedLevel(ctx, tx, request.LeadID)
	if err != nil {
		return StartedWorker{}, err
	}
	granted := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	if only := place.ReadOnly(); only != "" {
		if request.PermissionLevel > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			return StartedWorker{}, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH, only)
		}
		// A lead that may only read still passes its level on to the agents that it starts.
		if teamLead && !importing && request.PermissionLevel == webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED {
			if granted, err = s.workerStartLevel(ctx, tx, lead.role, leadLevel, request, importing); err != nil {
				return StartedWorker{}, err
			}
		}
		request.PermissionLevel = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	}
	permission, err := s.workerStartLevel(ctx, tx, lead.role, leadLevel, request, importing)
	if err != nil {
		return StartedWorker{}, err
	}
	if request.TaskID != "" {
		if err := board.CheckTaskAccess(ctx, tx, request.TaskID, permission); err != nil {
			return StartedWorker{}, err
		}
	}
	// The choice of a harness reads the worker's effective level, because a harness with a sandbox
	// of its own runs below "Full access" only where that sandbox nests (stage 2, part 12, rule 28).
	request.PermissionLevel = permission
	// A worker runs on any harness that a lead can run on, whatever its lead's harness is. The
	// model and the effort must be in the machine's latest description, as for CreateProject, and
	// the account of the harness must not be close to a usage limit.
	// A team lead gets the choices of a lead.
	choiceRole := roleText
	if request.Role == webv1.AgentRole_AGENT_ROLE_EXPLORER {
		// Reuse the read-only scouting model order without builder permissions.
		choiceRole = "builder"
	}
	if teamLead {
		choiceRole = "lead"
	}
	workerID, err := store.NewID()
	if err != nil {
		return StartedWorker{}, err
	}
	if private {
		// The agent gets no checkout. Its machine makes an empty folder for it alone.
		var name string
		if folderID, _, name, err = projects.AddPrivateFolder(ctx, tx, machineID, lead.projectID, workerID, "Studio"); err != nil {
			return StartedWorker{}, err
		}
		_, commit := projectfolder.FirstCommit()
		resolvedPath, firstCommit, roots = name, &commit, []string{commit}
	}
	var resolution *webv1.ModelResolution
	var launch workerLaunch
	var accountID string
	var sameVendor bool
	if s.modelPolicy != nil {
		if err = modelpolicy.CheckRunner(ctx, tx, machineID, false); err != nil {
			return StartedWorker{}, errWorkerChoice
		}
		req, e := modelpolicy.WorkRequest(request.Role, request.WorkArea, request.Complexity, request.RequiredCapabilities)
		if e != nil && request.TaskID == "" {
			return StartedWorker{}, errWorkerComplexity
		}
		r := modelpolicy.ResolveRequest{Request: req, TaskID: request.TaskID, AssignmentID: workerID, LaunchID: workerID, PairedAssignmentID: request.PairedAssignmentID, ReviewedSubjectID: request.ReviewedSubjectID, ComplexityReason: request.ComplexityReason, ClassificationRevision: 1}
		if request.TaskID != "" {
			saved, e := s.modelPolicy.TaskRequest(ctx, tx, request.TaskID)
			if errors.Is(e, modelpolicy.ErrAssignment) && request.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
				sentence := "Studio could not verify the review task or its author assignments."
				if author := (*modelpolicy.UnverifiedAuthor)(nil); errors.As(e, &author) {
					var name string
					if err := tx.QueryRow(ctx, "SELECT name FROM agents WHERE id = $1", author.AgentID).Scan(&name); err != nil {
						return StartedWorker{}, err
					}
					sentence = author.Sentence(name + " (" + author.AgentID + ")")
				}
				return StartedWorker{}, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, sentence)
			}
			if errors.Is(e, modelpolicy.ErrAssignment) && request.Role == webv1.AgentRole_AGENT_ROLE_TEST_WRITER {
				// The model of a test writer is chosen together with that of the builder (issue 2554).
				var unpaired bool
				if err := tx.QueryRow(ctx, `SELECT kind = $2 AND tests_task_id IS NULL AND paired_build_task_id IS NULL
 AND NOT EXISTS (SELECT 1 FROM tasks b WHERE b.tests_task_id = t.id) FROM tasks t WHERE t.id = $1`,
					request.TaskID, int32(linkv1.TaskKind_TASK_KIND_TESTS)).Scan(&unpaired); err != nil {
					return StartedWorker{}, err
				}
				if unpaired {
					return StartedWorker{}, errWorkerTestsUnpaired
				}
			}
			if e != nil {
				return StartedWorker{}, errWorkerChoice
			}
			if saved.Request.ProjectID != lead.projectID {
				return StartedWorker{}, errWorkerChoice
			}
			if req.Key.Kind != saved.Request.Key.Kind {
				return StartedWorker{}, errWorkerTaskRole
			}
			if request.ComplexityReason != "" && request.ComplexityReason != saved.ComplexityReason || request.ReviewedSubjectID != "" && request.ReviewedSubjectID != saved.ReviewedSubjectID || request.ReadOnlyBoundary && !saved.Request.ReadOnly {
				return StartedWorker{}, errWorkerComplexity
			}
			if len(request.RequiredCapabilities) > 0 {
				if len(req.Required) != len(saved.Request.Required) {
					return StartedWorker{}, errWorkerComplexity
				}
				for _, c := range req.Required {
					if !slices.Contains(saved.Request.Required, c) {
						return StartedWorker{}, errWorkerComplexity
					}
				}
			}
			if request.WorkArea != 0 && request.WorkArea != savedKeyArea(saved.Request.Key.Area) || request.Complexity != 0 && request.Complexity.String() != "WORKER_COMPLEXITY_"+strings.ToUpper(string(saved.Request.Key.Complexity)) {
				return StartedWorker{}, errWorkerComplexity
			}
			saved.AssignmentID = workerID
			saved.LaunchID = workerID
			r = saved
		} else if !teamLead && (strings.TrimSpace(request.ComplexityReason) == "" || len(request.ComplexityReason) > 1024 || !utf8.ValidString(request.ComplexityReason) || strings.ContainsRune(request.ComplexityReason, 0)) {
			return StartedWorker{}, errWorkerComplexity
		}
		if request.TaskID == "" && request.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
			if request.ReviewedSubjectID == "" {
				return StartedWorker{}, errWorkerReviewSubject
			}
			r.Request.ProjectID = lead.projectID
			r.Request.ReviewedSubjectID = request.ReviewedSubjectID
			if err = s.modelPolicy.ReviewContext(ctx, tx, &r.Request, ""); err != nil {
				return StartedWorker{}, err
			}
		}
		if request.TaskID == "" {
			r.Request.ReadOnly, err = request.scoutingBoundary()
			if err != nil {
				return StartedWorker{}, err
			}
		}
		if r.Request.ReadOnly && permission != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			return StartedWorker{}, errWorkerLevelTooHigh
		}
		r.Request.ProjectID = lead.projectID
		r.Request.TargetMachine = machineID
		r.Request.ImageReview = request.ImageReview
		r.Request.RunMode = "acp"
		if request.Harness != "" || request.ModelID != nil || request.EffortID != nil || len(request.FallbackHarnesses) > 0 {
			if request.UserModelGrantID == "" {
				return StartedWorker{}, errWorkerChoice
			}
		}
		if request.UserModelGrantID != "" {
			resolution, err = s.modelPolicy.ResolveGranted(ctx, tx, r, request.UserModelGrantID, request.ReviewWork)
			if errors.Is(err, modelpolicy.ErrReviewChanged) {
				err = errWorkerReviewChanged
			}
			var commit string
			if err == nil {
				commit, err = modelpolicy.GrantedCommit(ctx, tx, request.UserModelGrantID)
			}
			if commit != "" {
				request.StartPoint = commit
			}
		} else {
			resolution, err = s.modelPolicy.ResolveInTx(ctx, tx, r)
		}
		if err != nil {
			return StartedWorker{}, err
		}
		if resolution.GetSelection() == nil {
			cause := workerChoiceDiagnostic(resolution)
			if workerRejectedFor(resolution, webv1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED) {
				cause = errWorkerUsageLimit
			} else if request.Review != nil && workerRejectedFor(resolution, webv1.ModelRejectionCode_MODEL_REJECTION_CODE_REVIEW_CONSTRAINT) {
				// The import candidate is reviewed independently of tasks.
				cause = errWorkerAskSameVendorImport
				if request.TaskID != "" {
					cause = errWorkerAskSameVendor
				}
			}
			return StartedWorker{}, s.modelPolicy.RefusedStart(ctx, tx, resolution, cause)
		}
		c := resolution.Selection
		if request.Review != nil {
			sameVendor = selection.SameVendor(c.Vendor, request.Review.SubjectVendor)
		}
		p := resolution.Placement
		if request.Harness != "" && request.Harness != c.Harness || request.ModelID != nil && *request.ModelID != c.ModelId || request.EffortID != nil && *request.EffortID != c.EffortId || len(request.FallbackHarnesses) != 0 {
			return StartedWorker{}, errWorkerChoice
		}
		launch.Candidate = selection.Candidate{Harness: c.Harness, Model: c.ModelId, Effort: c.EffortId}
		if !strings.HasPrefix(p.SignInId, "local:") {
			launch.SignInID = p.SignInId
			launch.SignInRevision = int64(p.CredentialRevision)
		}
	} else {
		registry := selection.Shipped()
		if serverChoosesReviewer {
			launch, accountID, sameVendor, err = s.chooseReviewLaunch(ctx, tx, machineID, registry, request, choiceRole, lead.harness)
		} else {
			if request.Harness == "" {
				request.Harness = lead.harness
				if !selection.ValidFallbacks(request.Harness, request.FallbackHarnesses, leadHarness,
					request.ModelID != nil || request.EffortID != nil) {
					return StartedWorker{}, errWorkerFallbacks
				}
			}
			launch, accountID, err = s.chooseWorkerLaunch(ctx, tx, machineID, registry, request, choiceRole)
			if err == nil && request.Review != nil {
				sameVendor, err = s.checkNamedReviewer(ctx, tx, machineID, registry, request, choiceRole, launch.Candidate)
			}
		}
		if err != nil {
			return StartedWorker{}, err
		}
	}
	// A harness must support the resolved level. Never switch to a different one
	// just because the harness offers it (issue 272).
	if !selection.IsolationAllows(launch.Harness, permission == webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, machine.LastIsolation()) {
		return StartedWorker{}, errWorkerLevelNotOffered
	}
	if offered, err := selection.OfferedLevels(ctx, tx, machineID, launch.Harness); err != nil {
		return StartedWorker{}, err
	} else if !offered.Offers(permission) {
		return StartedWorker{}, errWorkerLevelNotOffered
	}
	modelID, effortID := optionalChoice(launch.Model), optionalChoice(launch.Effort)

	var facts linkv1.Facts
	if err := proto.Unmarshal(machine.Facts, &facts); err != nil {
		return StartedWorker{}, err
	}
	held, err := s.CountHeldLeads(ctx, tx, machineID)
	if err != nil {
		return StartedWorker{}, err
	}

	// A lead that works in a worktree of its own starts its workers from that worktree. A worker's
	// new branch then starts from the lead's commit, and a worker in the lead's checkout shares the
	// lead's worktree.
	leadInWorktree := from.branch != nil
	folderTarget := foldertarget.Attached(folderID, roots)
	if leadInWorktree && from.worktree == nil && (request.Step != "" || from.agentID != request.LeadID) {
		// The lead ended and its worktree is gone. The agent goes on from the branch of the work before
		// it, or from the lead's branch.
		if request.InLeadCheckout {
			// The lead's checkout is the checkout of its branch: the one that an earlier step left
			// behind, or a new one.
			if holder, err := workerBranchHeld(ctx, tx, folderID, *from.branch, ""); err != nil {
				return StartedWorker{}, err
			} else if holder != "" {
				return StartedWorker{}, refusedOn(errWorkerBranchHeld, machineID, holder)
			}
			err := tx.QueryRow(ctx, `
SELECT worktree_path FROM agents WHERE project_id = $1 AND machine_id = $2 AND branch = $3 AND worktree_path IS NOT NULL
ORDER BY created_at DESC, id DESC LIMIT 1`, lead.projectID, machineID, *from.branch).Scan(&from.worktree)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return StartedWorker{}, err
			}
			if from.worktree == nil {
				request.InLeadCheckout, request.Branch = false, from.branch
			}
		} else if request.StartPoint == "" {
			request.StartPoint = from.startPoint
		}
		leadInWorktree = from.worktree != nil
	}
	if leadInWorktree {
		if from.worktree == nil {
			return StartedWorker{}, errWorkerLeadWorktree
		}
		resolvedPath = *from.worktree
		// The lead's worktree is not the attached folder, so the start names a worktree (issue 1718).
		folderTarget = foldertarget.Worktree(roots)
	}
	name, err := workerLabel(ctx, tx, lead.projectID, request.LeadID, roleText, label, "")
	if err != nil {
		return StartedWorker{}, err
	}
	worker := StartedWorker{
		Resolution: resolution, ID: workerID, Name: name, ProjectID: lead.projectID, Branch: request.Branch,
		ModelID: launch.Model, EffortID: launch.Effort, Harness: launch.Harness, SameVendor: sameVendor,
	}
	var wait workflow.Full
	if held >= facts.GetAgentLimit() {
		wait.Reason = workflow.MachineFull
	}
	if caller != nil {
		full, err := s.Workflows.Room(ctx, tx, caller.RunID, request.Agent, "", away)
		if err != nil {
			return StartedWorker{}, err
		}
		if full.Reason != "" {
			wait = full
		}
	}
	if caller != nil {
		reason, err := workerBudget(ctx, tx, lead.projectID, machineID, roleText, "")
		if err != nil {
			return StartedWorker{}, err
		}
		if reason != "" {
			return StartedWorker{}, &NoPlace{RunID: caller.RunID, Agent: request.Agent, Reason: reason}
		}
	}
	if request.PreviousReviewer != "" && request.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER && request.Branch == nil &&
		(request.InLeadCheckout || request.Review != nil && request.Review.StartPoint != "" && len(request.Review.StartPoint) <= maxStartPointBytes) &&
		permission == webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY && request.UserModelGrantID == "" {
		same, e := caller.SamePlace(ctx, tx, request.PreviousReviewer, request.Agent)
		if e != nil {
			return StartedWorker{}, e
		}
		var reused StartedWorker
		if same {
			reused, e = s.reopenReviewer(ctx, tx, machineID, request, worker, launch, wait.Reason == "")
		}
		if e != nil {
			return StartedWorker{}, e
		}
		if reused.ID != "" {
			return reused, nil
		}
	}
	if wait.Reason != "" {
		if caller != nil {
			full := wait
			if full.Reason == workflow.MachineFull && !onLeadMachine {
				// The end of an agent on the lead's machine frees nothing on this one.
				full = workflow.Full{}
			}
			return StartedWorker{}, &NoPlace{RunID: caller.RunID, Agent: request.Agent, Reason: wait.Reason, Full: full, Alone: continued != ""}
		}
		return StartedWorker{}, refusedOn(errWorkerMachineFull, machineID, "")
	}
	if !request.InLeadCheckout {
		switch {
		case worker.Branch != nil:
		case teamLead:
			// A team lead's branch is lgtm/team-<number>-<six characters>.
			worker.Branch = proto.String("lgtm/team-" + strings.TrimPrefix(name, label+" ") + "-" + workerID[len(workerID)-6:])
		default:
			worker.Branch = proto.String(serverBranch(worker.Name, workerID))
		}
		holder, err := workerBranchHeld(ctx, tx, folderID, *worker.Branch, "")
		if err != nil {
			return StartedWorker{}, err
		}
		if holder != "" {
			return StartedWorker{}, refusedOn(errWorkerBranchHeld, machineID, holder)
		}
	}

	start := &linkv1.StartAgent{
		AgentId: workerID, Harness: launch.Harness, ResolvedPath: resolvedPath, FirstCommit: firstCommit,
		FolderTarget: folderTarget, Goal: request.Task, ModelId: modelID, EffortId: effortID,
		PermissionLevel: linkv1.PermissionLevel(linkv1.PermissionLevel_value[permission.String()]),
		// The task is the worker's first thread item, so it opens turn 1.
		OpeningTurn: 1,
		// From stage 1 a worker has the tools of a worker: the tasks of the board and the posts.
		ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER,
	}
	if request.Role == webv1.AgentRole_AGENT_ROLE_EXPLORER {
		// An explorer has no board or action tools. composeWorkerStart gives it the tool of its report.
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED
	}
	// The start offers the tools of the saved Architecture map only when the profile has them and the
	// project and the owner's consent allow a call now (issue 2447).
	if start.MapTools, err = s.MapToolsAtStart(ctx, tx, lead.projectID); err != nil {
		return StartedWorker{}, err
	}
	if teamLead {
		// A team lead has the tools of a lead, which the Teams part scopes to its team's sprints.
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
		start.TeamLead = true
	}
	if start.ToolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED {
		start.ImportLead = teamLead && importing
		start.ImportWorker = !teamLead && importing
	}
	// A worker's start carries its project's read-only folders. Stage 2, part 12, rule 51d.
	if start.ReadOnlyFolders, err = projects.ReadOnlyFolders(ctx, tx, lead.projectID); err != nil {
		return StartedWorker{}, err
	}
	// A worker's start carries the account that pushes for its project and the removal of agent
	// credits. Stage 2, part 9, sprint B.
	if start.GitIdentity, start.RemoveCredits, err = s.startGit(ctx, tx, lead.projectID); err != nil {
		return StartedWorker{}, err
	}
	// The delivery branch belongs to the lead, even when a step starts
	// from a different revision. A shared checkout delivers with its lead.
	if err := tx.QueryRow(ctx, `SELECT CASE WHEN $2 THEN coalesce(l.branch,p.branch,'') ELSE coalesce(p.merge_target,'') END
 FROM projects p JOIN agents l ON l.id=$3 WHERE p.id=$1`, lead.projectID, worker.Branch != nil, request.LeadID).Scan(&start.TestBaseBranch); err != nil {
		return StartedWorker{}, err
	}
	if worker.Branch != nil {
		start.WorktreeBranch = proto.String(*worker.Branch)
		// A reviewer's new branch starts from the reviewed commit.
		if review := request.Review; review != nil && review.StartPoint != "" && len(review.StartPoint) <= maxStartPointBytes {
			start.WorktreeStartPoint = proto.String(review.StartPoint)
		} else if request.StartPoint != "" && !private {
			start.WorktreeStartPoint = proto.String(request.StartPoint)
		}
	} else {
		start.SharedClaimAgentId = proto.String(folderLead)
	}
	if caller != nil {
		if _, err := s.Workflows.Reserve(ctx, tx, caller.RunID, request.Agent, workerID, away); err != nil {
			return StartedWorker{}, err
		}
		if _, err := s.Workflows.Assign(ctx, tx, caller.RunID, workerID, request.Agent, request.Step, request.Attempt); err != nil {
			return StartedWorker{}, workflowRefusal(err)
		}
		if _, err := workflow.FitLevel(ctx, tx, workerID, max(permission, granted)); err != nil {
			return StartedWorker{}, err
		}
	}
	// The start's instructions carry the guardrail text of its project after the profile's prompt,
	// and the start carries the hash of its agent files. Stage 2, part 10.
	sprint := request.AssignmentSprintID
	if request.TaskID != "" {
		if err := tx.QueryRow(ctx, "SELECT sprint_id FROM tasks WHERE id = $1", request.TaskID).Scan(&sprint); err != nil {
			return StartedWorker{}, err
		}
	}
	instructions, plan, err := s.composeWorkerStart(ctx, tx, request.Role, worker.Name, lead.projectID, launch.Harness, start, request.DiscoveryPart, sprint)
	if err != nil {
		return StartedWorker{}, err
	}
	// The start expects the account whose usage the choice was checked against.
	if accountID != "" {
		start.AccountId = proto.String(accountID)
	}
	// The start receives the sign-in of its choice. Stage 2, part 6.
	var signInID *string
	var signInRevision *int64
	if launch.SignInID != "" {
		signInID, signInRevision = proto.String(launch.SignInID), &launch.SignInRevision
		start.SignInId = signInID
	}
	if resolution != nil {
		start.LaunchPolicy, err = s.modelPolicy.LaunchPolicy(resolution)
		if err != nil {
			return StartedWorker{}, err
		}
	}
	binding, binds := s.commands.(accountStartBinding)
	if binds && resolution != nil {
		// Bind the exact account chosen by policy before serializing the command.
		if err := binding.PrepareAgentStart(ctx, tx, machineID, start); err != nil {
			return StartedWorker{}, err
		}
	}

	const firstTurn, firstRevision int64 = 1, 1
	if _, err := tx.Exec(ctx, `
INSERT INTO agents (
    id, project_id, machine_id, name, harness, model_id, effort_id, permission_level,
    state, holds_folder, last_turn, last_item_number, thread_revision, state_thread_revision,
    role, started_by_agent_id, task, branch, sign_in_id, sign_in_revision, checkout_folder_id, assignment_label, assignment_sprint_id
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'starting', true, $9, $9, $10, $10, $11, $12, $13, $14, $15, $16, $17, nullif($18, ''), nullif($19, ''))`,
		workerID, lead.projectID, machineID, worker.Name, launch.Harness, modelID, effortID,
		int32(permission), firstTurn, firstRevision, roleText, request.LeadID, request.Task, worker.Branch,
		signInID, signInRevision, folderID, request.AssignmentLabel, request.AssignmentSprintID); err != nil {
		return StartedWorker{}, err
	}
	if err := s.saveWorkerStartPoint(ctx, tx, start); err != nil {
		return StartedWorker{}, err
	}
	// A new worker starts in the ACP mode, also under an interactive lead (rule 7 of the
	// interactive parity design). The owner can change its run mode afterwards.
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	worker.StartID, err = s.commands.EnqueueCommand(ctx, tx, machineID, command, workerStartTTL)
	if err != nil {
		return StartedWorker{}, err
	}
	if resolution != nil {
		if err = s.modelPolicy.BindAssignment(ctx, tx, workerID, worker.StartID, resolution); err != nil {
			return StartedWorker{}, err
		}
	}
	if err := s.syncModelSelection(ctx, tx, workerID, worker.StartID); err != nil {
		return StartedWorker{}, err
	}
	if err := s.BindLeadStart(ctx, tx, workerID, worker.StartID); err != nil {
		return StartedWorker{}, err
	}
	if binds {
		if err := binding.AgentStartEnqueued(ctx, tx, machineID, worker.StartID, start); err != nil {
			return StartedWorker{}, err
		}
	}
	if err := s.saveStartSetup(ctx, tx, instructions, plan, machineID, workerID, worker.StartID); err != nil {
		return StartedWorker{}, err
	}
	origin := MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: request.LeadID}
	if err := insertMessageItem(ctx, tx, workerID, worker.StartID, firstTurn, firstTurn, firstRevision, origin, request.Task); err != nil {
		return StartedWorker{}, err
	}
	// A worker in the lead's checkout holds its lead's folder beside the lead. Every other worker
	// works in a worktree of its own, and the lead's folder gets no hold. A worker in the checkout
	// of a lead that works in a worktree gets no hold either, because a worktree is no folder of a
	// repository: the runner's shared claim keeps the worktree while the worker works in it.
	if worker.Branch == nil && !leadInWorktree {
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

// optionalChoice turns a chosen model or effort into the start's field: absent for the adapter's
// default.
func optionalChoice(id string) *string {
	if id == "" {
		return nil
	}
	return proto.String(id)
}

// chooseWorkerLaunch returns the harness, the model and the effort that a worker starts with, and
// the account that its start expects. For each harness, a named model is the only choice;
// otherwise the selection registry's entries come first, with a named effort in place of an
// entry's effort, and the adapter's default model last. The first choice that the machine's latest
// description offers and that its account's usage does not exclude is taken.
//
// The named harness comes first. Only when usage excluded every choice that it offers are the
// lead's fallbacks tried, in order; a fallback that offers no choice is passed over. When no
// fallback remains, the refusal is the usage refusal. A named harness that offers no choice keeps
// the refusal of the choice.
//
// Link's account binding names the account of each harness, and the Usage part, when registered,
// provides it. An account of unknown identity, or without a reading, excludes nothing.
func (s *Service) chooseWorkerLaunch(ctx context.Context, tx *store.Tx, machineID string, registry *selection.Registry, request WorkerStart, role string) (workerLaunch, string, error) {
	if !leadHarness(request.Harness) {
		return workerLaunch{}, "", errWorkerChoice
	}
	now := time.Now()
	for i, harness := range append([]string{request.Harness}, request.FallbackHarnesses...) {
		launch, accountID, outcome, err := s.launchOn(ctx, tx, machineID, harness, registry, request, role, now)
		if err != nil {
			return workerLaunch{}, "", err
		}
		switch {
		case outcome == selection.Chosen:
			return launch, accountID, nil
		case outcome == selection.Unavailable && i == 0:
			return workerLaunch{}, "", errWorkerChoice
		}
	}
	return workerLaunch{}, "", errWorkerUsageLimit
}

// launchOn returns the first choice of one harness that the machine's latest description offers
// and that the account's usage does not exclude, with the account that its start expects.
func (s *Service) launchOn(ctx context.Context, tx *store.Tx, machineID, harness string, registry *selection.Registry, request WorkerStart, role string,
	now time.Time) (workerLaunch, string, selection.Outcome, error) {
	description, err := readLeadHarnessDescription(ctx, tx, machineID, harness)
	if err != nil {
		return workerLaunch{}, "", 0, err
	}
	accountID, limits, err := s.workerAccount(ctx, tx, machineID, harness)
	if err != nil {
		return workerLaunch{}, "", 0, err
	}
	// Skip a harness if the machine cannot isolate it at the requested permission level.
	machine, err := s.registry.Get(ctx, tx, machineID)
	if err != nil {
		return workerLaunch{}, "", 0, err
	}
	isolated := selection.IsolationAllows(harness,
		request.PermissionLevel == webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS, machine.LastIsolation())
	candidates := registry.StartCandidates(harness, role, request.Complexity, request.ModelID, request.EffortID)
	choices := func(description *webv1.HarnessDescription) ([]selection.Candidate, func(selection.Candidate) bool) {
		supports := func(model, effort string) bool {
			return isolated && supportsLeadSelection(harness, description, model, effort)
		}
		resolved := make([]selection.Candidate, 0, len(candidates))
		for _, candidate := range candidates {
			resolved = append(resolved, resolveLaunchDefaults(candidate, description, supports))
		}
		return resolved, func(candidate selection.Candidate) bool { return supports(candidate.Model, candidate.Effort) }
	}
	held, err := s.harnessSignIns(ctx, tx, harness)
	if err != nil {
		return workerLaunch{}, "", 0, err
	}
	if held {
		// The harness's starts receive a sign-in of the server, and the usage of each sign-in's
		// account filters it. Stage 2, part 6.
		return s.launchWithSignIn(ctx, tx, machineID, harness, description, choices, now)
	}
	if harness == "claude" {
		return workerLaunch{}, "", selection.Unavailable, nil
	}
	resolved, offered := choices(description)
	launch, outcome := selection.Choose(resolved, now, offered, limits)
	if outcome == selection.UsageLimited {
		launch, _ = selection.Choose(resolved, now, offered, nil)
	}
	return workerLaunch{Candidate: launch}, accountID, outcome, nil
}

// launchWithSignIn tries the choices of each usable sign-in in its preferred order. Each
// account's usage gate sees the resolved model that the start would actually receive.
func (s *Service) launchWithSignIn(ctx context.Context, tx *store.Tx, machineID, harness string, preferredDescription *webv1.HarnessDescription,
	choices func(*webv1.HarnessDescription) ([]selection.Candidate, func(selection.Candidate) bool), now time.Time) (workerLaunch, string, selection.Outcome, error) {
	signIns, err := s.signIns.Candidates(ctx, tx, machineID, harness)
	if err != nil {
		return workerLaunch{}, "", 0, err
	}
	result := selection.Unavailable
	var blocked workerLaunch
	if len(signIns) == 0 {
		resolved, offered := choices(preferredDescription)
		if candidate, outcome := selection.Choose(resolved, now, offered, nil); outcome == selection.Chosen {
			blocked.Candidate, result = candidate, selection.UsageLimited
		}
	}
	for _, signIn := range signIns {
		description := preferredDescription
		if harness == "antigravity" {
			description, err = readStartHarnessDescription(ctx, tx, machineID, harness, signIn.ID)
			if err != nil {
				return workerLaunch{}, "", 0, err
			}
		}
		var accountID string
		var account selection.Usage
		if s.signIns.Usage != nil {
			id, limits, found, err := s.signIns.Usage(ctx, tx, machineID, harness, signIn.ID)
			if err != nil {
				return workerLaunch{}, "", 0, err
			}
			accountID = id
			if found {
				account = limits
			}
		}
		resolved, offered := choices(description)
		launch, outcome := selection.Choose(resolved, now, offered, account)
		if outcome == selection.Chosen {
			return workerLaunch{Candidate: launch, SignInID: signIn.ID, SignInRevision: signIn.Revision}, accountID, outcome, nil
		}
		if outcome == selection.UsageLimited && result != selection.UsageLimited {
			blocked.Candidate, _ = selection.Choose(resolved, now, offered, nil)
			result = outcome
		}
	}
	return blocked, "", result, nil
}

// workerLaunch is a launch choice of a worker with the sign-in of the server that its start
// receives and the revision of the sign-in's secret. The sign-in is empty for a harness without
// sign-ins. Stage 2, part 6.
type workerLaunch struct {
	selection.Candidate
	SignInID       string
	SignInRevision int64
}

// reviewLaunch is a harness that can start a reviewer now, with its choice and account.
type reviewLaunch struct {
	launch    workerLaunch
	accountID string
}

// reviewOffers returns the harnesses of the registry, in the order of its file, that can start a
// reviewer now: signed in, with a choice that the description offers, and not close to a usage limit.
// limited are the harnesses that offered a choice and that usage excluded, with their vendors.
func (s *Service) reviewOffers(ctx context.Context, tx *store.Tx, machineID string, registry *selection.Registry, request WorkerStart, role string) (
	offers []selection.Offer, launches map[string]reviewLaunch, limited []selection.Offer, err error) {
	launches = map[string]reviewLaunch{}
	now := time.Now()
	for _, harness := range registry.Harnesses() {
		if !leadHarness(harness) {
			continue
		}
		launch, accountID, outcome, err := s.launchOn(ctx, tx, machineID, harness, registry, request, role, now)
		if err != nil {
			return nil, nil, nil, err
		}
		switch outcome {
		case selection.Chosen:
			offers = append(offers, selection.Offer{Harness: harness, Vendor: registry.Vendor(harness, launch.Model)})
			launches[harness] = reviewLaunch{launch: launch, accountID: accountID}
		case selection.UsageLimited:
			limited = append(limited, selection.Offer{Harness: harness, Vendor: registry.Vendor(harness, launch.Model)})
		}
	}
	return offers, launches, limited, nil
}

// usageBlockedReview reports whether a harness that usage excluded would have fitted the workflow's
// rule where the available harnesses do not: then the refusal is the usage refusal, which the lead
// can wait out, not the refusal of a vendor (finding m1 of review s1-conform-account-usage).
func usageBlockedReview(offers, limited []selection.Offer, review *ReviewChoice, leadOwn string) bool {
	if len(limited) == 0 {
		return false
	}
	_, _, ok := selection.PickReview(append(slices.Clone(offers), limited...), review.SubjectVendor, review.Rule, leadOwn)
	return ok
}

// chooseReviewLaunch chooses the harness of a reviewer that the lead started without one: the first
// harness of the registry whose vendor differs from the subject holder's, or, by the workflow's
// rule, one of the same vendor with the mark. sameVendor reports the mark.
func (s *Service) chooseReviewLaunch(ctx context.Context, tx *store.Tx, machineID string, registry *selection.Registry, request WorkerStart, role, leadOwn string) (
	launch workerLaunch, accountID string, sameVendor bool, err error) {
	offers, launches, limited, err := s.reviewOffers(ctx, tx, machineID, registry, request, role)
	if err != nil {
		return workerLaunch{}, "", false, err
	}
	pick, same, ok := selection.PickReview(offers, request.Review.SubjectVendor, request.Review.Rule, leadOwn)
	switch {
	case ok:
		chosen := launches[pick.Harness]
		return chosen.launch, chosen.accountID, same, nil
	case usageBlockedReview(offers, limited, request.Review, leadOwn):
		return workerLaunch{}, "", false, errWorkerUsageLimit
	case len(offers) > 0:
		return workerLaunch{}, "", false, errWorkerNoOtherVendor
	default:
		return workerLaunch{}, "", false, errWorkerChoice
	}
}

// checkNamedReviewer checks a reviewer's harness that the lead named by the workflow's rule. A harness of the subject holder's vendor is refused while a harness of
// another vendor can start, unless the rule is "any"; without one, "other required" refuses it. It
// reports whether the reviewer runs on the subject holder's vendor.
func (s *Service) checkNamedReviewer(ctx context.Context, tx *store.Tx, machineID string, registry *selection.Registry, request WorkerStart, role string,
	launch selection.Candidate) (bool, error) {
	review := request.Review
	vendor := registry.Vendor(launch.Harness, launch.Model)
	if selection.DifferentVendors(vendor, review.SubjectVendor) {
		return false, nil
	}
	if review.Rule == webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_ANY {
		return selection.SameVendor(vendor, review.SubjectVendor), nil
	}
	offers, _, limited, err := s.reviewOffers(ctx, tx, machineID, registry, request, role)
	if err != nil {
		return false, err
	}
	for _, offer := range offers {
		if selection.DifferentVendors(offer.Vendor, review.SubjectVendor) {
			return false, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The harness "+offer.Harness+
				" of another vendor can review this task, and the workflow prefers it. Leave the harness out, or name "+offer.Harness+".")
		}
	}
	if review.Rule == webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_REQUIRED {
		// A harness of another vendor that usage excluded, the named one among them, makes the
		// refusal the usage refusal.
		for _, offer := range limited {
			if selection.DifferentVendors(offer.Vendor, review.SubjectVendor) {
				return false, errWorkerUsageLimit
			}
		}
		return false, errWorkerNoOtherVendor
	}
	return selection.SameVendor(vendor, review.SubjectVendor), nil
}

// workerAccount returns the account that a new start of the harness would expect, and its usage.
// Link's binding names the slot's current account; without a binding, or for an account of unknown
// identity, both are empty and nothing is excluded. The usage comes from the installed reader.
func (s *Service) workerAccount(ctx context.Context, tx *store.Tx, machineID, harness string) (string, selection.Usage, error) {
	binding, binds := s.commands.(accountStartBinding)
	if !binds {
		return "", nil, nil
	}
	// A start without an agent of its own has no earlier binding, so the slot's binding answers.
	probe := &linkv1.StartAgent{Harness: harness}
	if err := binding.PrepareAgentStart(ctx, tx, machineID, probe); err != nil || probe.GetAccountId() == "" {
		return "", nil, err
	}
	if s.accountUsage == nil {
		return probe.GetAccountId(), nil, nil
	}
	accountID, limits, found, err := s.accountUsage(ctx, tx, machineID, harness)
	if err != nil || !found || accountID != probe.GetAccountId() {
		return probe.GetAccountId(), nil, err
	}
	return accountID, limits, nil
}

// AccountUsageFunc reads the stored usage of a machine's account of one harness. accountID is
// empty while the account's identity is unknown, and found is false when the machine described no
// such account. The app wires the Usage part in, so that this package does not import it.
type AccountUsageFunc func(ctx context.Context, tx *store.Tx, machineID, harness string) (accountID string, limits selection.Usage, found bool, err error)

// SetAccountUsage installs the reader of account usage before the service starts serving. Without
// it, a worker's start excludes no choice for usage.
func (s *Service) SetAccountUsage(read AccountUsageFunc) {
	s.accountUsage = read
}

// startGits holds the reader of the account that pushes and of the removal of credits of each
// service, beside the Service type of the part's shared file.
var startGits sync.Map

// SetStartGit installs the reader of the account that pushes for a project and of the removal of
// agent credits, which each start of a worker carries. Call it once, before the service serves.
// Without it a start carries neither, and the worktree keeps the checkout's own Git identity.
// Stage 2, part 9, sprint B.
func (s *Service) SetStartGit(read settings.GitReader) { startGits.Store(s, read) }

// startGit returns the identity and the removal of credits of a start in a project.
func (s *Service) startGit(ctx context.Context, tx *store.Tx, projectID string) (*linkv1.GitIdentity, bool, error) {
	read, ok := startGits.Load(s)
	if !ok {
		return nil, false, nil
	}
	git, err := read.(settings.GitReader)(ctx, tx, projectID)
	return git.Identity, git.RemoveCredits, err
}

// serverBranch is the branch that the server chooses for a worker without one, such as
// lgtm/builder-1-3fa9c2. The role and the number come from the worker's name, and the last six
// hexadecimal digits of its identifier keep two projects on one repository apart.
func serverBranch(name, workerID string) string {
	return "lgtm/" + strings.ToLower(strings.ReplaceAll(name, " ", "-")) + "-" + workerID[len(workerID)-6:]
}

// workerBranchHeld returns the living worker whose worktree of the folder's repository holds a branch,
// or no identifier. A worker lives until its cleanup has been applied. except names a worker to ignore.
func workerBranchHeld(ctx context.Context, q machines.Querier, folderID, branch, except string) (string, error) {
	var holder string
	err := q.QueryRow(ctx, `
SELECT coalesce(max(w.id), '') FROM agents w JOIN projects p ON p.id = w.project_id
WHERE coalesce(w.checkout_folder_id, p.folder_id) = $1 AND w.branch = $2 AND w.id <> $3
    AND (w.state NOT IN ('failed', 'stopped') OR w.holds_folder OR w.resume_mark IS NOT NULL)`, folderID, branch, except).Scan(&holder)
	return holder, err
}

// workerRole returns the stored role and the name's label of a worker's role.
func workerRole(role webv1.AgentRole) (stored, label string, ok bool) {
	switch role {
	case webv1.AgentRole_AGENT_ROLE_EXPLORER:
		return "explorer", "Explorer", true
	case webv1.AgentRole_AGENT_ROLE_BUILDER:
		return "builder", "Builder", true
	case webv1.AgentRole_AGENT_ROLE_TEST_WRITER:
		return "test_writer", "Test writer", true
	case webv1.AgentRole_AGENT_ROLE_REVIEWER:
		return "reviewer", "Reviewer", true
	case webv1.AgentRole_AGENT_ROLE_TEAM_LEAD:
		return roleTeamLead, "Team lead", true
	default:
		return "", "", false
	}
}

// roleTeamLead is the stored role of a team lead, which the project lead starts for a sprint.
const roleTeamLead = "team_lead"

var agentRoles = map[string]webv1.AgentRole{
	roleRepositoryChat: webv1.AgentRole_AGENT_ROLE_REPOSITORY_AGENT,
	"lead":             webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD,
	roleTeamLead:       webv1.AgentRole_AGENT_ROLE_TEAM_LEAD,
	"explorer":         webv1.AgentRole_AGENT_ROLE_EXPLORER,
	"builder":          webv1.AgentRole_AGENT_ROLE_BUILDER,
	"test_writer":      webv1.AgentRole_AGENT_ROLE_TEST_WRITER,
	"reviewer":         webv1.AgentRole_AGENT_ROLE_REVIEWER,
}

// A team lead choosing "edit without asking" for an implementation task
// otherwise turns every shell command into an owner decision (issue 2467).
// Resolve the owner's policy once, before selecting the harness or recording
// the launch. Manual changes to a running worker use SetAgentLevel instead.
func (s *Service) workerStartLevel(ctx context.Context, tx *store.Tx, leadRole string, ceiling webv1.PermissionLevel, request WorkerStart, importing bool) (webv1.PermissionLevel, error) {
	const (
		unset = webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED
		edit  = webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
		auto  = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	)
	requested := request.PermissionLevel
	if requested > ceiling {
		return unset, errWorkerLevelTooHigh
	}
	implementation := leadRole == roleTeamLead && !request.ReadOnlyBoundary && request.DiscoveryPart == "" &&
		(request.Role == webv1.AgentRole_AGENT_ROLE_BUILDER || request.Role == webv1.AgentRole_AGENT_ROLE_TEST_WRITER)
	// Recheck at both launches. The owner can change the worker setting
	// between starting a team and handing out its build tasks.
	importWrite := importing && (request.Role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD || request.Role == webv1.AgentRole_AGENT_ROLE_BUILDER)
	var scout bool
	var err error
	if request.TaskID != "" {
		// The saved task says whether it may only read. Only a read-only worker holds such a task.
		err = tx.QueryRow(ctx, "SELECT coalesce((SELECT read_only_boundary FROM tasks WHERE id = $1), false)", request.TaskID).Scan(&scout)
	} else if importWrite {
		scout, err = request.scoutingBoundary()
	}
	if err != nil {
		return unset, err
	}
	if scout {
		if requested > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			return unset, errWorkerLevelTooHigh
		}
		return webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, nil
	}
	if requested != unset && !implementation && !importWrite {
		return requested, nil
	}
	configured, err := s.defaultWorkerLevel(ctx, tx)
	if err != nil {
		return unset, err
	}
	effective := min(configured, ceiling)
	if importWrite {
		if requested != unset {
			effective = min(requested, effective)
		}
		if effective == webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			return unset, errImportReadOnly
		}
		// Only a planned edit needs a save. Registration and inspection of
		// the same file can proceed under Ask.
		if request.Role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD && request.AssignmentSprintID != "" && !CanSaveDrawing(effective) {
			var goal string
			if err := tx.QueryRow(ctx, "SELECT goal FROM sprints WHERE id=$1", request.AssignmentSprintID).Scan(&goal); err != nil {
				return unset, err
			}
			for _, check := range acceptance.Checks(request.AssignmentSprintID, goal, "") {
				if acceptance.Tag(check, "design-edit") != "" {
					return unset, refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
						"OpenPencil cannot save the planned edit with Ask before every change. The import lead must ask the owner about the blocked edit. Retry without permission_level only when both the lead and worker settings allow edits without a prompt.")
				}
			}
		}
		return effective, nil
	}
	if requested == unset || requested == edit && configured == auto {
		return effective, nil
	}
	// Never raise read-only or ask, or turn an explicit edit request into full access.
	return min(requested, effective), nil
}

// CanSaveDrawing is shared by import assignment and the OpenPencil save.
// OpenPencil has no per-edit approval path.
func CanSaveDrawing(level webv1.PermissionLevel) bool {
	return level == webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING ||
		level == webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW ||
		level == webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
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

// ExpectWorkerStart binds the launch to its request before the runner can
// receive the command. A later independent resume has a different start ID.
func ExpectWorkerStart(ctx context.Context, tx *store.Tx, worker StartedWorker, queued string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO agent_worker_starts (agent_id, start_id, queued_start_id) VALUES ($1,$2,$3)
ON CONFLICT (agent_id) DO UPDATE SET start_id = excluded.start_id, queued_start_id = excluded.queued_start_id`, worker.ID, worker.StartID, queued)
	return err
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
	// WorkerStarted is the first confirmation of a requested worker's runtime.
	WorkerStarted
)

// WorkerChange is one change of a worker, passed to the registered function in the write that
// applies it.
type WorkerChange struct {
	OwnerStoppedStart string
	Kind              WorkerChangeKind
	// MachineID runs both the worker and its lead.
	MachineID string
	// WorkerID is the worker, and LeadID is the lead that started it.
	WorkerID, LeadID string
	// RequestedStart and QueuedStart identify the start_worker call, if any.
	RequestedStart, QueuedStart string
	// Turn is the turn that ended or stalled, or the worker's last turn when it ended.
	Turn int64
	// Outcome is how the turn ended, for WorkerTurnEnded.
	Outcome linkv1.TurnOutcome
	// State is "stopped" or "failed", for WorkerEnded.
	State string
	// FailureReason is the stored failure reason of a failed worker, such as "process_ended".
	FailureReason string
	// ProjectLead is true when the agent is the lead of a project that the repository agent
	// started. WorkerID then names that lead, and LeadID names the repository agent. The worker
	// queries leave such a lead out, so the notice names the project instead.
	ProjectLead bool
}

// WorkerChangeFunc receives the changes of workers in the write that applies each one. An error
// rolls the write back.
type WorkerChangeFunc func(ctx context.Context, tx *store.Tx, change WorkerChange) error

// RegisterWorkerChanges installs the function that hears every change of a worker. Call it once,
// before the server serves.
func (s *Service) RegisterWorkerChanges(changed WorkerChangeFunc) {
	s.workerChanges = changed
}

// workerChanged passes a change of an agent to the registered function when another agent started
// it: a worker, or the lead of a project that the repository agent started. The end of an agent
// that is marked to resume by itself is not passed on: its lead hears of it only when the
// automatic resume is refused.
func (s *Service) workerChanged(ctx context.Context, tx *store.Tx, agentID string, change WorkerChange) error {
	if s.workerChanges == nil && s.RecordSessionReport == nil && s.LeadChanged == nil {
		return nil
	}
	var leadID *string
	var resumesByItself bool
	if err := tx.QueryRow(ctx, `
SELECT machine_id, CASE WHEN chat_id IS NULL THEN started_by_agent_id END, role = 'lead', resume_mark IS NOT NULL, coalesce(CASE WHEN owner_stopped_start=start_id THEN start_id END,'') FROM agents WHERE id = $1`, agentID).
		Scan(&change.MachineID, &leadID, &change.ProjectLead, &resumesByItself, &change.OwnerStoppedStart); err != nil {
		return err
	}
	if change.Kind == WorkerEnded && resumesByItself {
		return nil
	}
	if change.Kind == WorkerStarted || change.Kind == WorkerEnded && leadID != nil {
		err := tx.QueryRow(ctx, `SELECT s.start_id, s.queued_start_id
FROM agent_worker_starts s JOIN agents a ON a.id=s.agent_id AND a.start_id=s.start_id
WHERE a.id=$1`, agentID).Scan(&change.RequestedStart, &change.QueuedStart)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if change.Kind == WorkerStarted && change.RequestedStart == "" {
			return nil
		}
	}
	if s.RecordSessionReport != nil && (change.Kind == WorkerTurnEnded || change.State == "failed") {
		if err := s.RecordSessionReport(ctx, tx, agentID, change.Outcome, change.FailureReason); err != nil {
			return err
		}
	}
	if leadID == nil && change.ProjectLead && s.LeadChanged != nil {
		change.WorkerID = agentID
		return s.LeadChanged(ctx, tx, change)
	}
	if s.workerChanges == nil || leadID == nil {
		return nil
	}
	change.WorkerID, change.LeadID = agentID, *leadID
	if pending, _ := ctx.Value(retryStartKey{}).(*WorkerChange); pending != nil && pending.WorkerID == agentID && change.Kind == WorkerEnded {
		*pending = change
		return nil
	}
	return s.notifyWorkerChange(ctx, tx, change)
}

type retryStartKey struct{}

// Consume the request and post its result together. If the same write
// replaced a failed attempt, its successor now owns this notification.
func (s *Service) notifyWorkerChange(ctx context.Context, tx *store.Tx, change WorkerChange) error {
	if change.RequestedStart != "" {
		tag, err := tx.Exec(ctx, "DELETE FROM agent_worker_starts WHERE agent_id=$1 AND start_id=$2", change.WorkerID, change.RequestedStart)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
	}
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
	// Folder is the worker's worktree, or its lead's checkout for a worker in the lead's checkout:
	// the lead's worktree when the lead works in one, and the lead's folder otherwise. It is empty
	// when the worktree was removed.
	Folder string
	// Paused is true for a worker that the end of a pause starts again, and Finished for one that stopped
	// after its work was done.
	Paused, Finished bool
	// Wait is the oldest open request of a working worker that waits for an answer, or nil. Only
	// the Service's ReadWorker and ListWorkers read it.
	Wait *RequestWait
	// Requests are every open request of a waiting worker, oldest first, with who may answer each.
	// Issue 1904.
	Requests         []RequestWait
	ActiveTool       linkv1.ToolKind
	ActiveToolStatus linkv1.ToolStatus
	// Only a direct read includes activity. Never mix an unfinished turn with LastAnswer.
	Progress                                string
	ProgressCut                             bool
	ProgressAt, LastOutputAt, TurnStartedAt *time.Time
	ParentBranch                            *string
}

// Final reports whether the worker has stopped or failed.
func (w Worker) Final() bool {
	return w.State == webv1.AgentState_AGENT_STATE_STOPPED || w.State == webv1.AgentState_AGENT_STATE_FAILED
}

var workerSelect = `
SELECT w.id, w.name, w.started_by_agent_id, w.machine_id, coalesce(w.start_id, ''), w.role, w.state,
       w.active_turn, w.failure_reason, w.branch,
       CASE WHEN w.branch IS NOT NULL THEN coalesce(w.worktree_path, '')
            WHEN l.branch IS NOT NULL THEN coalesce(l.worktree_path, '')
            ELSE coalesce(f.resolved_path, '') END,
       w.state IN ('stopped', 'failed') AND coalesce(` + heldByPause("w") + `, false),
       coalesce(w.state = 'stopped' AND w.finished_start = w.start_id, false)
FROM agents w
JOIN agents l ON l.id = w.started_by_agent_id AND w.role IN ('explorer', 'builder', 'test_writer', 'reviewer', 'team_lead')
JOIN projects p ON p.id = w.project_id
LEFT JOIN repository_folders f ON f.id = coalesce(w.checkout_folder_id, p.folder_id) AND f.machine_id = w.machine_id`

func scanWorker(row pgx.Row) (Worker, error) {
	var worker Worker
	var role, state string
	err := row.Scan(&worker.ID, &worker.Name, &worker.LeadID, &worker.MachineID, &worker.StartID, &role, &state,
		&worker.ActiveTurn, &worker.FailureReason, &worker.Branch, &worker.Folder, &worker.Paused, &worker.Finished)
	if worker.Paused || worker.FailureReason != nil && *worker.FailureReason == pausedReason {
		state, worker.FailureReason = "stopped", nil
	}
	worker.Role = agentRoles[role]
	worker.State = webv1.AgentState(webv1.AgentState_value["AGENT_STATE_"+strings.ToUpper(state)])
	return worker, err
}

// WorkerOf reads one worker that the lead started. A worker that does not exist, or that another
// agent started, returns a refusal of the kind unknown worker. The lead of a project is no worker,
// although the repository agent started it.
func WorkerOf(ctx context.Context, q machines.Querier, leadID, workerID string) (Worker, error) {
	worker, err := scanWorker(q.QueryRow(ctx, workerSelect+`
WHERE w.id = $1 AND w.started_by_agent_id = $2`, workerID, leadID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Worker{}, errWorkerUnknown
	}
	return worker, err
}

// stoppableWorker reads a worker that the lead may stop: one that it started, or one that an ended
// team lead left to it.
func (s *Service) stoppableWorker(ctx context.Context, tx *store.Tx, leadID, workerID string) (Worker, error) {
	worker, err := WorkerOf(ctx, tx, leadID, workerID)
	if !errors.Is(err, errWorkerUnknown) || s.WorkerBoard == nil {
		return worker, err
	}
	if left, leftErr := board.LeftBehind(ctx, tx, leadID, workerID); leftErr != nil || !left {
		return Worker{}, cmp.Or(leftErr, err)
	}
	return scanWorker(tx.QueryRow(ctx, workerSelect+" WHERE w.id = $1", workerID))
}

// ListWorkers lists the current team. Archived sessions remain readable by ID.
// Chats and project leads can share a parent with workers but have independent threads.
func ListWorkers(ctx context.Context, q machines.Querier, leadID string) ([]Worker, error) {
	return listWorkers(ctx, q, leadID, false)
}

func listWorkers(ctx context.Context, q machines.Querier, leadID string, withBoard bool) ([]Worker, error) {
	// A stopped worker can still be responsible for a blocked task. Its
	// lead needs that identifier until the task is assigned or released.
	current := `w.role NOT IN ('builder','test_writer','reviewer') OR w.state NOT IN ('stopped','failed') OR w.resume_mark IS NOT NULL`
	if withBoard {
		current += ` OR EXISTS (SELECT 1 FROM tasks t WHERE t.holder_agent_id=w.id)`
	}
	rows, err := q.Query(ctx, workerSelect+`
WHERE w.started_by_agent_id = $1 AND (`+current+`) ORDER BY w.id LIMIT $2`, leadID, maxWorkersListed)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Worker, error) { return scanWorker(row) })
}

// LastAnswer returns the text of the agent's last finished turn, cut at a complete character to
// at most limit bytes, and whether it was cut. It is empty when no turn finished.
func LastAnswer(ctx context.Context, q machines.Querier, agentID string, limit int) (string, bool, error) {
	answer, err := LastTurnText(ctx, q, agentID)
	if err != nil {
		return "", false, err
	}
	preview, cut := AnswerPreview(answer, limit)
	return preview, cut, nil
}

// LastTurnText retains the final structured verdict even when a lead notice is clipped.
func LastTurnText(ctx context.Context, q machines.Querier, agentID string) (string, error) {
	var answer string
	err := q.QueryRow(ctx, `
SELECT coalesce(string_agg(i.text, E'\n\n' ORDER BY i.number), '')
FROM agents a JOIN thread_items i ON i.agent_id = a.id AND i.turn = a.last_answer_turn AND i.kind = 'agent'
WHERE a.id = $1`, agentID).Scan(&answer)
	return answer, err
}

// TurnRanAfter reports whether a turn of an agent ran after another one. The numbers do not say it,
// because Send now runs a later message before the ones that wait.
func TurnRanAfter(ctx context.Context, q machines.Querier, agentID string, turn, other int64) (after bool, err error) {
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM thread_items t JOIN thread_items o ON o.agent_id = t.agent_id
    WHERE t.agent_id = $1 AND t.number = $2 AND o.number = $3
        AND (coalesce(t.turn_opened_at, t.began_at) > coalesce(o.turn_opened_at, o.began_at)
            OR coalesce(t.turn_opened_at, t.began_at) = coalesce(o.turn_opened_at, o.began_at) AND t.number > o.number))`,
		agentID, turn, other).Scan(&after)
	return after, err
}

// AnswerPreview limits a notification without splitting a Unicode character.
func AnswerPreview(answer string, limit int) (string, bool) {
	if len(answer) <= limit {
		return answer, false
	}
	cut := max(limit, 0)
	for cut > 0 && !utf8.RuneStart(answer[cut]) {
		cut--
	}
	return answer[:cut], true
}

// StopWorker asks a worker that the lead may stop to stop, as the owner's StopAgent does. The caller
// holds the lock of the machine. The lead hears of the end in a notice.
func (s *Service) StopWorker(ctx context.Context, tx *store.Tx, _, leadID, workerID string) error {
	worker, err := s.stoppableWorker(ctx, tx, leadID, workerID)
	if err != nil {
		return err
	}
	machine, err := s.registry.TryLock(ctx, tx, worker.MachineID)
	if err != nil {
		if worker.Final() {
			return errWorkerEnded
		}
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
	// The notice of a worker's end goes to the lead that started it.
	if worker.LeadID != leadID {
		return s.awaitEnd(ctx, tx, worker.MachineID, workerID, leadID)
	}
	return nil
}

var (
	errResumeBranchHeld   = store.NewDomainError("Another worker's worktree holds the branch.")
	errResumeLeadWorktree = store.NewDomainError("The lead's worktree is gone. Resume the lead first.")
)

// resumedFolder is where a resumed start runs and how it holds its folder.
type resumedFolder struct {
	id, goal string
	// worker is true for a worker. A worker's original goal is its task.
	worker bool
	// repository is true for the repository agent, the lead of the repository's own project.
	repository bool
	// hold is true when the start holds the folder: a lead without a worktree of its own, or a
	// worker without a branch whose lead works in the folder.
	hold bool
	// beside are the agents whose holds a resumed lead shares: its own workers.
	beside []string
}

// The command payload is discarded after delivery. Keep the board worker's
// starting point with its branch, including when a reviewer takes a new submission.
func (s *Service) saveWorkerStartPoint(ctx context.Context, tx *store.Tx, start *linkv1.StartAgent) error {
	if s.WorkerBoard == nil || start.GetWorktreeStartPoint() == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO worker_start_points(agent_id,branch,start_point) VALUES($1,$2,$3)
 ON CONFLICT(agent_id) DO UPDATE SET branch=excluded.branch,start_point=excluded.start_point`,
		start.AgentId, start.GetWorktreeBranch(), start.GetWorktreeStartPoint())
	return err
}

// resumeFolder reads the folder of an agent's resume and completes the start's place. An agent
// with a branch, a worker or the lead of a work project, runs in its stored worktree, or makes it
// again when the runner removed it; a lead's new worktree starts from the project's merge target.
// A worker without a branch shares its lead's claim, in the lead's worktree when the lead works in
// one. A lead in its folder shares the folder with its own living workers, and a worker with its
// lead and the lead's other workers. Any other hold refuses.
func (s *Service) resumeFolder(ctx context.Context, tx *store.Tx, agentID, machineID string, start *linkv1.StartAgent) (resumedFolder, error) {
	var folder resumedFolder
	var role, projectID string
	var recoverImport bool
	var startedBy, task, branch, worktree, leadBranch, leadWorktree, startPoint *string
	var roots []string
	if err := tx.QueryRow(ctx, `
SELECT f.id, f.resolved_path, f.first_commit, f.root_commits, p.goal, coalesce(p.kind = 'repository', false), coalesce(p.import_start_commit, p.merge_target), p.import_request_id IS NOT NULL,
       a.project_id, a.role, a.started_by_agent_id, coalesce(a.chat_opening, a.task), a.branch, a.worktree_path, l.branch, l.worktree_path,
       CASE WHEN a.branch IS NOT NULL AND a.role <> 'lead' THEN coalesce(l.branch,p.branch,'') ELSE coalesce(p.merge_target,'') END,
       p.import_start_commit IS NOT NULL AND a.id = p.lead_agent_id AND a.branch IS NOT NULL AND a.branch = p.branch
           AND (a.session_id IS NOT NULL OR a.started_at IS NOT NULL OR p.import_session IS NOT NULL)
FROM agents a
JOIN projects p ON p.id = a.project_id
JOIN repository_folders f ON f.id = coalesce(a.checkout_folder_id, p.folder_id) AND f.machine_id = a.machine_id AND (f.repository_id = p.repository_id OR a.checkout_folder_id IS NOT NULL)
LEFT JOIN agents l ON l.id = a.started_by_agent_id AND a.role <> 'lead'
WHERE a.id = $1 AND a.machine_id = $2 AND (a.chat_id IS NULL OR
    (p.lead_agent_id=l.id AND l.machine_id=a.machine_id AND l.project_id=a.project_id
     AND NOT p.archived AND NOT p.deleted AND EXISTS (SELECT FROM repositories r WHERE r.id=p.repository_id AND NOT r.removed)))`, agentID, machineID).Scan(
		&folder.id, &start.ResolvedPath, &start.FirstCommit, &roots, &folder.goal, &folder.repository, &startPoint, &start.ImportLead,
		&projectID, &role, &startedBy, &task, &branch, &worktree, &leadBranch, &leadWorktree, &start.TestBaseBranch, &recoverImport); err != nil {
		return resumedFolder{}, err
	}
	start.FolderTarget = foldertarget.Attached(folder.id, roots)
	// A team lead resumes with the tools of a lead in its own worktree, and with its task as goal.
	folder.worker = role != "lead" && role != roleTeamLead
	start.TeamLead = role == roleTeamLead
	start.ImportWorker = start.ImportLead && folder.worker && role != "explorer"
	start.ImportLead = start.ImportLead && !folder.worker
	if recoverImport && start.ImportLead {
		var data []byte
		if err := tx.QueryRow(ctx, "SELECT import_session FROM projects WHERE id=$1", projectID).Scan(&data); err != nil {
			return resumedFolder{}, err
		}
		session := new(linkv1.ImportSession)
		if err := proto.Unmarshal(data, session); err != nil {
			return resumedFolder{}, err
		}
		start.ImportRefreshCommit = session.GetRemaining().GetRevision()
	}
	folder.repository = folder.repository && role == "lead"
	// Leads, team leads and builders read the saved Architecture map with the owner's consent. A
	// resume offers the tools by the project and the consent at this moment (issue 2447).
	var err error
	if start.MapTools, err = s.MapToolsAtStart(ctx, tx, projectID); err != nil {
		return resumedFolder{}, err
	}
	group := agentID
	if folder.worker {
		folder.goal, group = valueOrBlank(task), *startedBy
	} else if role == roleTeamLead && task != nil {
		folder.goal = *task
	}
	if branch != nil {
		if s.WorkerBoard != nil && role != "lead" {
			if err := tx.QueryRow(ctx, `SELECT (SELECT start_point FROM worker_start_points WHERE agent_id=$1 AND branch=$2)`, agentID, *branch).Scan(&start.WorktreeStartPoint); err != nil {
				return resumedFolder{}, err
			}
		}
		if worktree != nil {
			// Carry the original attachment separately. The runner may recover
			// only this agent's own saved worktree on the recorded branch.
			start.CheckoutRecovery = &linkv1.CheckoutRecovery{
				AgentId: agentID, Branch: *branch, WorktreePath: *worktree,
				RepositoryPath: start.ResolvedPath, RepositoryTarget: start.FolderTarget,
			}
			// An agent's own worktree is not the attached folder (issue 1718).
			start.ResolvedPath, start.FolderTarget = *worktree, foldertarget.Worktree(roots)
			return folder, nil
		}
		holder, err := workerBranchHeld(ctx, tx, folder.id, *branch, agentID)
		if err != nil {
			return resumedFolder{}, err
		}
		if holder != "" {
			return resumedFolder{}, errResumeBranchHeld
		}
		start.WorktreeBranch = proto.String(*branch)
		// A direct import keeps its selected commit across failed first launches.
		// Other projects start from the merge target when the branch is absent.
		if role == "lead" && startPoint != nil && *startPoint != "" {
			start.WorktreeStartPoint = proto.String(*startPoint)
			start.RecoverImportBranch = start.ImportLead && recoverImport
		}
		return folder, nil
	}
	if folder.worker {
		folderLead, err := workflow.FolderLeadOf(ctx, tx, agentID, *startedBy)
		if err != nil {
			return resumedFolder{}, err
		}
		if folderLead != *startedBy {
			if err := tx.QueryRow(ctx, "SELECT branch, worktree_path FROM agents WHERE id = $1", folderLead).Scan(&leadBranch, &leadWorktree); err != nil {
				return resumedFolder{}, err
			}
		}
		start.SharedClaimAgentId = proto.String(folderLead)
		if leadBranch != nil {
			if leadWorktree == nil {
				return resumedFolder{}, errResumeLeadWorktree
			}
			start.ResolvedPath, start.FolderTarget = *leadWorktree, foldertarget.Worktree(roots)
			return folder, nil
		}
	}
	folder.hold = true
	var own, other bool
	if err := tx.QueryRow(ctx, `
SELECT coalesce(f.held_by_agent_id = $2, false)
           OR EXISTS (SELECT FROM folder_holds WHERE folder_id = f.id AND agent_id = $2),
       coalesce(f.held_by_agent_id NOT IN ($2, $3), false) OR EXISTS (
           SELECT FROM folder_holds h LEFT JOIN agents ha ON ha.id = h.agent_id
           WHERE h.folder_id = f.id AND h.agent_id <> $2
               AND coalesce(CASE WHEN ha.role <> 'lead' THEN ha.started_by_agent_id END, h.agent_id) <> $3)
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
		rows, err := tx.Query(ctx, "SELECT id FROM agents WHERE started_by_agent_id = $1 AND role <> 'lead' ORDER BY id", agentID)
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

func savedKeyArea(a md.Area) webv1.ModelWorkArea {
	return webv1.ModelWorkArea(webv1.ModelWorkArea_value["MODEL_WORK_AREA_"+strings.ToUpper(strings.ReplaceAll(string(a), "-", "_"))])
}

// Only examine the final ladder, including candidates removed during prefill.
var workerChoiceReasons = map[webv1.ModelRejectionCode]string{
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_CONFIGURED_RUNGS:         "No models are configured for this assignment. The owner can configure the model list.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_ELIGIBLE_RUNG:            "No configured model qualifies for this assignment. Check the role and complexity.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_SIGN_IN:                  "No eligible account is signed in. The owner can sign in under Harnesses.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MODEL_UNAVAILABLE:           "The requested model is unavailable on this machine. Check the installed harness model list.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_INCOMPLETE_INVENTORY:        "The machine has not reported a complete model inventory. Wait for a refresh.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MISSING_CAPABILITY:          "The available harnesses lack a capability required by the assignment.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_QUOTA_EXHAUSTED:             "The selected account has exhausted its quota.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_ACCOUNT_BLOCKED:             "The selected account is blocked. The owner can check the account under Harnesses.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_ELIGIBLE_MACHINE:         "No connected machine qualifies for this worker. Check the required platform and harness.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_PAIR_CONSTRAINT:             "No eligible model pair satisfies the assignment constraints.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_REVIEW_CONSTRAINT:           "No eligible reviewer satisfies the independent review policy.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_UNKNOWN_IDENTITY:            "Studio cannot verify the model identity for this assignment.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_INVALID_EFFORT:              "The selected model does not support the requested effort.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NONSTANDARD_TIER:            "The model tier is outside the configured policy.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_UNSUPPORTED_RUN_MODE:        "The harness does not support the required run mode.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_UNAPPROVED_POLICY:           "The owner has not approved the selected model policy.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_STALE_BINDING:               "The model selection refers to an outdated account or machine binding. Refresh the selection.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MODEL_DISCREPANCY:           "The model reported by the harness differs from the assigned model.",
	webv1.ModelRejectionCode_MODEL_REJECTION_CODE_MISSING_ADDITIONAL_REVIEWER: "The policy requires another eligible independent reviewer.",
}

func workerChoiceDiagnostic(r *webv1.ModelResolution) error {
	code := r.GetFailure()
	message := workerChoiceReasons[code]
	// A generic resolution failure may include a specific reason for the first candidate.
	if message == "" || code == webv1.ModelRejectionCode_MODEL_REJECTION_CODE_NO_ELIGIBLE_RUNG {
		for _, reason := range slices.Concat(r.GetRejections(), r.GetUnavailableShippedSuggestions()) {
			if detail := workerChoiceReasons[reason.GetCode()]; detail != "" && reason.GetCode() != code {
				message = "No model was selected. One candidate was rejected. " + detail
				break
			}
		}
	}
	if message == "" {
		return errWorkerChoice
	}
	return refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE, message)
}

func workerRejectedFor(r *webv1.ModelResolution, code webv1.ModelRejectionCode) bool {
	if r.GetSelection() != nil {
		return false
	}
	if r.GetFailure() == code {
		return true
	}
	for _, rejection := range slices.Concat(r.GetRejections(), r.GetUnavailableShippedSuggestions()) {
		if rejection.GetCode() == code || slices.Contains(rejection.GetAdditionalCodes(), code) {
			return true
		}
	}
	return false
}

const importAgentsFull = "The shared resource budget is full. Studio retries when capacity returns."

// NoPlace reports a start that the rules allow and that finds no free place now, in the run or on
// the machine. The caller queues it.
type NoPlace struct {
	RunID, Agent, Reason string
	// Full is set when the start needs the place of an agent that ends.
	Full workflow.Full
	// Alone is true when the reason holds back this start and no other one of its place.
	Alone bool
}

func (e *NoPlace) Error() string { return e.Reason }

// leadCheckout is the checkout of the project's repository that a lead starts its workers from.
type leadCheckout struct {
	agentID string
	// branch is the project's branch of a lead that works in a worktree of its own, and worktree is
	// the path that its start reported. startPoint is the branch when the lead made it, and otherwise
	// the project's merge target.
	branch, worktree, folderID *string
	startPoint                 string
}

// readLeadCheckout reads the checkout of a lead on the machine of the new agent. A lead in a private
// folder has none, so the checkout of the agent that started it counts, and so on. The result has no
// folder when that agent is on another machine.
func readLeadCheckout(ctx context.Context, tx *store.Tx, leadID, machineID string) (leadCheckout, error) {
	for from := (leadCheckout{agentID: leadID}); ; {
		var elsewhere, private bool
		var starter *string
		if err := tx.QueryRow(ctx, `
SELECT a.branch, a.worktree_path, a.checkout_folder_id, a.machine_id <> $2, `+workflow.InPrivateFolder+`, a.started_by_agent_id,
    coalesce(CASE WHEN a.started_at IS NOT NULL THEN a.branch END, p.merge_target, '')
FROM agents a JOIN projects p ON p.id = a.project_id WHERE a.id = $1`,
			from.agentID, machineID).Scan(&from.branch, &from.worktree, &from.folderID, &elsewhere, &private, &starter, &from.startPoint); err != nil {
			return leadCheckout{}, err
		}
		switch {
		case private && starter != nil:
			from.agentID = *starter
		case elsewhere || private:
			return leadCheckout{agentID: from.agentID}, nil
		default:
			return from, nil
		}
	}
}

// startPlace checks the start against the caller's assignment, and gives the request the place and
// the kind of work of the new agent. The server starts the agent of a step for the project's lead,
// so its place needs no permission of the lead.
func (s *Service) startPlace(ctx context.Context, tx *store.Tx, request *WorkerStart) (*workflow.Assignment, *workflow.StartedPlace, error) {
	if s.Workflows == nil {
		return nil, nil, nil
	}
	var caller *workflow.Assignment
	var err error
	if request.Step != "" {
		caller, err = workflow.RunOfStep(ctx, tx, request.RunID)
	} else {
		caller, err = workflow.ReadAssignment(ctx, tx, request.LeadID)
	}
	if err != nil {
		return nil, nil, err
	}
	var place *workflow.StartedPlace
	if request.Step != "" {
		place, err = caller.PlaceOfStep(ctx, tx, request.Agent)
		request.Complexity = linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM
		request.ComplexityReason = "The workflow names no complexity for its steps."
	} else {
		place, err = caller.StartPlace(ctx, tx, request.Agent, request.Role, request.TaskID != "")
	}
	if err != nil {
		return nil, nil, workflowRefusal(err)
	}
	request.Agent, request.Role = place.ID, place.Kind
	if request.WorkArea == 0 && request.TaskID == "" && place.Kind != webv1.AgentRole_AGENT_ROLE_TEAM_LEAD {
		request.WorkArea = place.Area
	}
	switch place.Folder {
	case webv1.AgentFolder_AGENT_FOLDER_LEAD, webv1.AgentFolder_AGENT_FOLDER_LEAD_READ_ONLY:
		request.InLeadCheckout, request.Branch = true, nil
	case webv1.AgentFolder_AGENT_FOLDER_NONE:
		if request.InLeadCheckout || request.Branch != nil {
			return nil, nil, errWorkerNoCheckout
		}
	}
	return caller, place, nil
}

var errImportRepair = refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "An import repair needs an unclaimed assignment from the current rejected candidate and its own worktree.")

// The coordinator binds the new worker to this row in the same transaction.
// A repair has no board task. Its saved assignment supplies the entire brief.
func authorizeImportRepair(ctx context.Context, tx *store.Tx, project string, r WorkerStart) error {
	if !r.Queued || r.Role != webv1.AgentRole_AGENT_ROLE_BUILDER || r.InLeadCheckout || r.Branch != nil || r.ReadOnlyBoundary ||
		r.StartPoint == "" || r.StartPointAgent != r.LeadID || r.Step != "" || r.RunID != "" || r.TaskID != "" || r.AssignmentSprintID != "" ||
		r.Review != nil || r.ReviewedSubjectID != "" || r.PairedAssignmentID != "" || r.UserModelGrantID != "" ||
		!slices.Contains(r.RequiredCapabilities, webv1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE) {
		return errImportRepair
	}
	var pending []byte
	var manifest, area string
	err := tx.QueryRow(ctx, `SELECT c.pending,c.manifest,w.area FROM import_candidate_reviews c
 JOIN import_repair_workers w ON w.project_id=c.project_id AND w.manifest=c.manifest
 JOIN projects p ON p.id=c.project_id JOIN agents a ON a.id=p.lead_agent_id
 WHERE c.project_id=$1 AND p.kind='import' AND p.lead_agent_id=$2 AND a.role='lead' AND NOT a.writer_closed
 AND a.state IN ('idle','working') AND a.owner_stopped_start IS DISTINCT FROM a.start_id
 AND c.commit_id=$3 AND c.verdict='' AND c.problem<>'' AND length(c.review)>0
 AND w.assignment_id=$4 AND w.worker_id='' AND w.branch='' AND w.answer IS NULL AND NOT w.handed_off
 FOR UPDATE OF c,w`, project, r.LeadID, r.StartPoint, r.ImportRepairID).Scan(&pending, &manifest, &area)
	if errors.Is(err, pgx.ErrNoRows) {
		return errImportRepair
	}
	if err != nil {
		return err
	}
	var progress linkv1.ImportReviewProgress
	if proto.Unmarshal(pending, &progress) != nil || progress.Manifest != manifest || progress.Commit != r.StartPoint || progress.Verdict != "" {
		return errImportRepair
	}
	for _, repair := range progress.Repairs {
		if repair.Id == r.ImportRepairID && repair.Area == area && repair.Brief == r.Task {
			return nil
		}
	}
	return errImportRepair
}
