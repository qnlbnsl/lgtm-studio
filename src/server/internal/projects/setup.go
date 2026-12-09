package projects

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// The states of a stored set-up.
const (
	setupStateCloning = "cloning"
	setupStateFailed  = "failed"
)

// setupMessage is the first message of a repository agent that a set-up starts. It asks for a
// report and no change, as choice 12 of the design of part 5 takes by default.
const setupMessage = "This repository was just cloned for you. Read the repository. " +
	"Introduce its instructions file in the conversation and summarise it as material awaiting approval. " +
	"Point to Approve, Refuse and Open file in the conversation. Opening the file does not approve it. " +
	"Find out how it is built and how its tests run, and run its tests when that is safe. " +
	"Then report what you found. Do not change, add or remove any file."

var errSetupFolderOnMachine = store.NewDomainError("The repository already has a folder on this machine.")

// errSetupParentUnusable refuses a parent folder whose child of the chosen name would be too long.
var errSetupParentUnusable = store.NewDomainError("The parent folder is invalid.")

// cleanParentFolder returns the clean spelling of a parent folder under the rules of
// InspectFolderRequest.path: an absolute folder, or a folder that starts at the client user's home
// with "~/". A path that climbs above the home is refused.
func cleanParentFolder(typed string) (string, bool) {
	if !validTypedFolderPath(typed) {
		return "", false
	}
	if typed == "~" {
		return typed, true
	}
	if rest, home := strings.CutPrefix(typed, "~/"); home {
		rest = path.Clean(rest)
		switch {
		case rest == ".":
			return "~", true
		case rest == ".." || strings.HasPrefix(rest, "../") || path.IsAbs(rest):
			return "", false
		}
		return "~/" + rest, true
	}
	return path.Clean(typed), true
}

// cloneFailureReasons translates a stored failure of a set-up into its public reason.
var cloneFailureReasons = map[string]webv1.CloneFailureReason{
	"name_exists":     webv1.CloneFailureReason_CLONE_FAILURE_REASON_NAME_EXISTS,
	"path_not_usable": webv1.CloneFailureReason_CLONE_FAILURE_REASON_PATH_NOT_USABLE,
	"not_readable":    webv1.CloneFailureReason_CLONE_FAILURE_REASON_NOT_READABLE,
	"clone_failed":    webv1.CloneFailureReason_CLONE_FAILURE_REASON_CLONE_FAILED,
	"timed_out":       webv1.CloneFailureReason_CLONE_FAILURE_REASON_TIMED_OUT,
	"unknown":         webv1.CloneFailureReason_CLONE_FAILURE_REASON_UNKNOWN,
	"not_taken":       webv1.CloneFailureReason_CLONE_FAILURE_REASON_NOT_TAKEN,
	"machine_removed": webv1.CloneFailureReason_CLONE_FAILURE_REASON_MACHINE_REMOVED,
	"agent_refused":   webv1.CloneFailureReason_CLONE_FAILURE_REASON_AGENT_REFUSED,
	// The refusals of a clone into a parent folder that the person chose. The guided first run of
	// 2026-12-07.
	"parent_missing":      webv1.CloneFailureReason_CLONE_FAILURE_REASON_PARENT_MISSING,
	"parent_not_writable": webv1.CloneFailureReason_CLONE_FAILURE_REASON_PARENT_NOT_WRITABLE,
}

// SetUpRepository stores a set-up of a tracked repository and the command CloneRepository under
// the machine lock, in one keyed write, and returns at once. The clone's report starts the
// repository's agent. The person may choose the new folder's name and the parent folder of the
// clone, as the owner decided on 2026-12-07. Without them the clone keeps the repository's name and
// goes into the machine's repository folder. The owner also decided on 2026-12-07 that a clone
// does not need an agent: a request without a harness clones the repository and starts no agent,
// and CreateProject of the kind repository starts the agent later.
func (s *Service) SetUpRepository(ctx context.Context, req *connect.Request[webv1.SetUpRepositoryRequest]) (*connect.Response[webv1.SetUpRepositoryResponse], error) {
	msg := req.Msg
	if msg == nil || !projectID.MatchString(msg.RepositoryId) || !projectID.MatchString(msg.ClientId) ||
		!validSetupAgentChoice(msg) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	if msg.Name != nil && !validRepositoryCreationName(msg.GetName()) {
		return nil, projectError(connect.CodeInvalidArgument, "The folder name is invalid.")
	}
	if msg.ParentFolder != nil {
		parent, ok := cleanParentFolder(msg.GetParentFolder())
		if !ok {
			return nil, projectError(connect.CodeInvalidArgument, "The parent folder is invalid.")
		}
		msg = proto.CloneOf(msg)
		msg.ParentFolder = &parent
	}
	// An empty field encodes absence. Validation excludes empty supplied choices and permission zero.
	permission := ""
	if msg.PermissionLevel != nil {
		permission = strconv.FormatInt(int64(msg.GetPermissionLevel()), 10)
	}
	// A request without a harness has the empty harness in its fingerprint, which no earlier
	// request could have, because the earlier contract refused an empty harness.
	fields := []string{msg.RepositoryId, msg.ClientId, msg.GetHarness(), msg.GetModelId(), msg.GetEffortId(), permission}
	// A request without a name or a parent folder keeps the fingerprint of the earlier contract.
	if msg.Name != nil {
		fields = append(fields, "name="+msg.GetName())
	}
	if msg.ParentFolder != nil {
		fields = append(fields, "parent="+msg.GetParentFolder())
	}
	receipt, err := projectSettingsReceipt(req.Header(), lgtmv1connect.ProjectServiceSetUpRepositoryProcedure, fields...)
	if err != nil {
		return nil, err
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.startSetup(ctx, tx, msg)
	})
	if err != nil {
		if errors.Is(err, errMachineRunsNoAgents) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errMachineRunsNoAgents)
		}
		if errors.Is(err, errSetupParentUnusable) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errSetupParentUnusable)
		}
		return nil, trackError(err)
	}
	var response webv1.SetUpRepositoryResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

// validSetupAgentChoice reports whether the agent choice of a set-up is valid. A harness is from 1
// through 32 bytes. Without a harness the clone starts no agent, so the request names no model,
// effort or permission level either.
func validSetupAgentChoice(msg *webv1.SetUpRepositoryRequest) bool {
	if msg.Harness == nil {
		return msg.ModelId == nil && msg.EffortId == nil && msg.PermissionLevel == nil
	}
	harness := msg.GetHarness()
	return harness != "" && len(harness) <= 32 && validFolderFactText(harness) &&
		validOptionalProjectText(msg.ModelId, maxProjectChoiceBytes) &&
		validOptionalProjectText(msg.EffortId, maxProjectChoiceBytes) &&
		(msg.PermissionLevel == nil || validProjectPermission(msg.GetPermissionLevel()))
}

func (s *Service) startSetup(ctx context.Context, tx *store.Tx, msg *webv1.SetUpRepositoryRequest) ([]byte, error) {
	// The machine lock comes before the repository lock, as in machine removal and in the clone's report.
	machine, err := s.registry.Lock(ctx, tx, msg.ClientId)
	if err != nil {
		return nil, err
	}
	var tracked, onMachine, hasAgent bool
	var cloneLink, setupState *string
	err = tx.QueryRow(ctx, `
SELECT r.tracked, r.clone_link,
       EXISTS (SELECT FROM repository_folders f WHERE f.repository_id = r.id AND f.machine_id = $2),
       EXISTS (SELECT FROM projects p WHERE p.repository_id = r.id AND p.kind = 'repository' AND NOT p.archived),
       (SELECT s.state FROM repository_setups s WHERE s.repository_id = r.id)
FROM repositories r WHERE r.id = $1 AND NOT r.removed
FOR UPDATE OF r`, msg.RepositoryId, msg.ClientId).Scan(&tracked, &cloneLink, &onMachine, &hasAgent, &setupState)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, errTrackRepositoryMissing
	case err != nil:
		return nil, err
	case !tracked || cloneLink == nil:
		return nil, errTrackNotTracked
	case onMachine:
		return nil, errSetupFolderOnMachine
	case hasAgent:
		return nil, errProjectRepositoryHasAgent
	case setupState != nil && *setupState == setupStateCloning:
		return nil, errTrackSettingUp
	}
	if machine.Approval != machines.ApprovalApproved || s.commands == nil {
		return nil, errFolderMachineUnavailable
	}
	if !machine.RunsAgents {
		return nil, errMachineRunsNoAgents
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	if err != nil {
		return nil, err
	}
	if !presence[machine.ID].Held {
		return nil, errFolderMachineUnavailable
	}
	// The stored level of a set-up without an agent is absent.
	var permission *int32
	if msg.Harness != nil {
		if !projectHarness(msg.GetHarness()) {
			return nil, errProjectHarnessUnsupported
		}
		level := msg.GetPermissionLevel()
		if msg.PermissionLevel == nil {
			level = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
		}
		// The level of the repository agent is checked before the clone is queued, so that a clone
		// never waits for an agent that its harness refuses (issue 272, review M3).
		if s.agents == nil {
			return nil, errProjectStartNotReady
		}
		if offered, err := s.agents.OfferedLevels(ctx, tx, machine.ID, msg.GetHarness()); err != nil {
			return nil, err
		} else if !offered.Offers(level) {
			return nil, selection.ErrLevelNotOffered
		}
		stored := int32(level)
		permission = &stored
	}
	parsed, ok := parseTrackedLink(*cloneLink)
	if !ok {
		return nil, errRepositoryRootUnusable
	}
	name := parsed.name
	if msg.Name != nil {
		name = msg.GetName()
	}
	if reservedRepositoryName(name) {
		return nil, errRepositoryNameReserved
	}
	operationID, err := store.NewID()
	if err != nil {
		return nil, err
	}
	clone := &linkv1.CloneRepository{OperationId: operationID, CloneLink: parsed.clone, Name: name}
	// The stored root of a clone into a chosen parent is that parent, which the clone's report is
	// compared with.
	root := msg.GetParentFolder()
	if msg.ParentFolder != nil {
		if !link.ValidCloneParent(root, name) {
			return nil, errSetupParentUnusable
		}
		clone.ParentFolder = &root
	} else {
		var workspace bool
		root, workspace, err = s.repositoryCreationRoot(ctx, tx, machine.ID, name)
		if err != nil {
			return nil, err
		}
		clone.ExpectedRoot, clone.UseWorkspace = root, workspace
	}
	command := &linkv1.Command{Action: &linkv1.Command_CloneRepository{CloneRepository: clone}}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machine.ID, command, folderCommandTTL)
	if err != nil {
		return nil, err
	}
	// A new set-up replaces the row of a failed one.
	if _, err := tx.Exec(ctx, "DELETE FROM repository_setups WHERE repository_id = $1", msg.RepositoryId); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO repository_setups (repository_id, operation_id, command_id, machine_id, requested_name, expected_root,
    state, started_at, harness, model_id, effort_id, permission_level)
VALUES ($1, $2, $3, $4, $5, $6, 'cloning', transaction_timestamp(), $7, $8, $9, $10)`,
		msg.RepositoryId, operationID, commandID, machine.ID, name, root,
		msg.Harness, msg.ModelId, msg.EffortId, permission); err != nil {
		return nil, err
	}
	if err := tx.Record(store.ChangeRef{Topic: "repositories", Key: msg.RepositoryId, Change: store.Saved}); err != nil {
		return nil, err
	}
	return proto.Marshal(&webv1.SetUpRepositoryResponse{OperationId: operationID})
}

// SettleCloneCommand applies a Link outcome of a CloneRepository command without a report. The
// outcomes are those of MakeRepository: an outcome that leaves the clone unknown fails the set-up
// with the reason "unknown", and a late report of the clone can still apply.
func (s *Service) SettleCloneCommand(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	clone := settlement.Command.GetCloneRepository()
	if clone == nil {
		return nil
	}
	var failure string
	switch settlement.Outcome {
	case link.OutcomeExpired, link.OutcomeUnsupported:
		failure = "not_taken"
	case link.OutcomeDone, link.OutcomeFailed, link.OutcomeInterrupted, link.OutcomeTimedOut, link.OutcomeHistoryRestored:
		failure = "unknown"
	case link.OutcomeRemoved:
		failure = "machine_removed"
	default:
		return nil
	}
	var repositoryID string
	err := tx.QueryRow(ctx, `
SELECT repository_id FROM repository_setups
WHERE operation_id = $1 AND command_id = $2 AND machine_id = $3 AND state = 'cloning'
FOR UPDATE`, clone.GetOperationId(), settlement.Command.GetId(), settlement.MachineID).Scan(&repositoryID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return failSetup(ctx, tx, repositoryID, failure)
}

// failSetup stores a failed set-up after the caller locks its row, and publishes the repository.
func failSetup(ctx context.Context, tx *store.Tx, repositoryID, failure string) error {
	if _, err := tx.Exec(ctx, `
UPDATE repository_setups SET state = 'failed', failure = $2 WHERE repository_id = $1`, repositoryID, failure); err != nil {
		return err
	}
	return recordRepository(ctx, tx, repositoryID)
}

// recordRepository publishes a changed repository. A Link write that coalesces its changes
// publishes a refresh instead.
func recordRepository(ctx context.Context, tx *store.Tx, repositoryID string) error {
	if link.UseFeedRefresh(ctx) {
		return tx.RecordOnce(store.ChangeRef{Topic: "repositories", Key: repositoryRefreshKey, Change: store.Saved})
	}
	return tx.Record(store.ChangeRef{Topic: "repositories", Key: repositoryID, Change: store.Saved})
}

// setupAgentRefusals are the refusals of a project's start after which a clone still stores its
// folder. The repository then has no agent, and the owner can start one on the folder.
var setupAgentRefusals = []error{
	errProjectStartNotReady, errProjectFolderUnusable, errProjectFolderHeld, errProjectAgentLimit,
	errProjectHarnessUnsupported, errProjectRepositoryHasAgent, ErrLeadChoiceUnavailable,
	errFolderMachineUnavailable, errProjectRepositoryMissing, selection.ErrLevelNotOffered,
}

// startSetupAgent starts the repository agent of a set-up on its new folder, in the write of the
// clone's report. A refused start is undone to a savepoint, so that the folder is still stored, and
// returns false.
func (s *Service) startSetupAgent(ctx context.Context, tx *store.Tx, repositoryID, machineID string, choice setupChoice) (bool, error) {
	if _, err := tx.Exec(ctx, "SAVEPOINT repository_setup_agent"); err != nil {
		return false, err
	}
	request := &webv1.CreateProjectRequest{
		ClientId: machineID, RepositoryId: repositoryID, Goal: setupMessage, Harness: choice.harness,
		ModelId: choice.modelID, EffortId: choice.effortID, PermissionLevel: &choice.permission,
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
	}
	_, err := s.startProject(ctx, tx, request, choice.permission)
	// A machine without working isolation refuses the agent as the refusals below do. Stage 2,
	// part 12.
	if isIsolationUnavailable(err) {
		_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT repository_setup_agent")
		return false, err
	}
	for _, refusal := range setupAgentRefusals {
		if errors.Is(err, refusal) {
			_, err = tx.Exec(ctx, "ROLLBACK TO SAVEPOINT repository_setup_agent")
			return false, err
		}
	}
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, "RELEASE SAVEPOINT repository_setup_agent")
	return err == nil, err
}

// setupChoice holds the choices of the repository agent that a set-up stored. A set-up without an
// agent stores none.
type setupChoice struct {
	harness           string
	modelID, effortID *string
	permission        webv1.PermissionLevel
}
