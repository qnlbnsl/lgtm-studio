package link

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	outboxTopic      = "machine_outbox"
	CommandGrace     = 24 * time.Hour
	CommandRetention = 7 * 24 * time.Hour
)

// Enqueue implements the Machines command queue in the caller's machine write.
func (s *State) Enqueue(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) error {
	_, err := s.EnqueueCommand(ctx, tx, machineID, action, ttl)
	return err
}

// EnqueueCommand stores an action and its wake in the caller's write.
// The caller must lock the machine first and keep the returned identifier only on commit.
// A start is refused with ErrAgentStartsNotReady while the machine's start gate is closed.
func (s *State) EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, action *linkv1.Command, ttl time.Duration) (string, error) {
	if ttl <= 0 {
		return "", ErrInvalidMessage
	}
	if push := action.GetPushBranch(); push != nil {
		// Only branch names and the verified import binding come from the caller.
		// Resolve the tracked checkout here so a supplied path cannot redirect a push.
		saved := &linkv1.PushBranch{
			VerifiedImport: push.VerifiedImport,
			ImportCommit:   push.ImportCommit,
			FolderId:       push.GetFolderId(), Branch: push.GetBranch(), RemoteBranch: push.GetRemoteBranch(),
		}
		if !runUUID.MatchString(saved.FolderId) {
			return "", ErrInvalidMessage
		}
		// The push names the tracked folder by its root commits too (issues 1718 and 2033).
		var roots []string
		err := tx.QueryRow(ctx, `
SELECT resolved_path, first_commit, root_commits FROM repository_folders WHERE id = $1 AND machine_id = $2`,
			saved.FolderId, machineID).Scan(&saved.ResolvedPath, &saved.FirstCommit, &roots)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrInvalidMessage
		}
		if err != nil {
			return "", err
		}
		saved.FolderTarget = foldertarget.Attached(saved.FolderId, roots)
		action = &linkv1.Command{Action: &linkv1.Command_PushBranch{PushBranch: saved}}
	}
	kind, clean, err := commandAction(action)
	if err != nil {
		return "", err
	}
	payload, err := proto.Marshal(clean)
	if err != nil {
		return "", ErrInvalidMessage
	}
	if _, err := s.registry.Get(ctx, tx, machineID); err != nil {
		if err == machines.ErrNoMachine {
			return "", ErrUnknownMachine
		}
		return "", err
	}
	if kind == string(CommandStartAgent) {
		if err := s.requireAgentStartsReady(ctx, tx, machineID); err != nil {
			return "", err
		}
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	lifetime := pgtype.Interval{Microseconds: ttl.Microseconds(), Valid: true}
	var createdAt, expiresAt time.Time
	err = tx.QueryRow(ctx, `
SELECT created_at, created_at + $1::interval
FROM (SELECT clock_timestamp() AS created_at) AS sampled`, lifetime).Scan(&createdAt, &expiresAt)
	if err != nil {
		return "", err
	}
	if !commandWithinBudget(clean, id, expiresAt) {
		return "", ErrInvalidMessage
	}
	_, err = tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, requires_git_remote)
VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, machineID, kind, payload, createdAt, expiresAt, clean.GetPushCheckout() != nil)
	if err != nil {
		return "", err
	}
	if start := clean.GetStartAgent(); len(start.GetInstructionsSha256()) != 0 {
		if err := recordStartInstructions(ctx, tx, machineID, id, start); err != nil {
			return "", err
		}
	}
	if kind == "scan_harnesses" || kind == "restart" {
		tag, err := tx.Exec(ctx, `
UPDATE link_commands SET failed_request_until = NULL
WHERE machine_id = $1 AND action = $2 AND failed_request_until IS NOT NULL`, machineID, kind)
		if err != nil {
			return "", err
		}
		if tag.RowsAffected() != 0 {
			if err := s.registry.Touch(ctx, tx, machineID); err != nil {
				return "", err
			}
		}
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: outboxTopic, Key: machineID, Change: store.Saved}); err != nil {
		return "", err
	}
	return id, nil
}

func recordStartInstructions(ctx context.Context, tx *store.Tx, machineID, startID string, start *linkv1.StartAgent) error {
	_, err := tx.Exec(ctx, `
INSERT INTO link_start_instructions (machine_id, agent_id, start_id, instructions_sha256)
VALUES ($1, $2, $3, $4)
ON CONFLICT (machine_id, agent_id) DO UPDATE
SET start_id = EXCLUDED.start_id, instructions_sha256 = EXCLUDED.instructions_sha256`,
		machineID, start.AgentId, startID, start.InstructionsSha256)
	return err
}

// commandAction rebuilds the payload from declared action fields.
func commandAction(command *linkv1.Command) (string, *linkv1.Command, error) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_ScanHarnesses:
		if action != nil && action.ScanHarnesses != nil {
			return "scan_harnesses", &linkv1.Command{
				Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}},
			}, nil
		}
	case *linkv1.Command_SetState:
		if action == nil || action.SetState == nil {
			break
		}
		state := action.SetState.GetState()
		if state.GetApproval() != linkv1.Approval_APPROVAL_APPROVED || state.GetRevision() == 0 {
			break
		}
		name, err := machines.NormalizeName(state.GetName())
		if err != nil {
			break
		}
		if limit := state.AgentLimit; limit != nil && (*limit < 1 || *limit > agentcapacity.Max) {
			break
		}
		return "set_state", &linkv1.Command{
			Action: &linkv1.Command_SetState{SetState: &linkv1.SetState{
				State: &linkv1.MachineState{
					Approval: state.GetApproval(), Name: name, Revision: state.GetRevision(),
					// The roles and test slots of stage 2, part 11.
					RunsAgents: state.GetRunsAgents(), RunsTests: state.GetRunsTests(), RunsPreviews: state.GetRunsPreviews(), TestSlots: state.GetTestSlots(),
					// The owner's agent limit of stage 2, part 9, sprint B.
					AgentLimit: state.AgentLimit,
				},
			}},
		}, nil
	case *linkv1.Command_Restart:
		if action != nil && action.Restart != nil {
			return "restart", &linkv1.Command{
				Action: &linkv1.Command_Restart{Restart: &linkv1.Restart{}},
			}, nil
		}
	case *linkv1.Command_PushBranch:
		if action == nil {
			break
		}
		push := action.PushBranch
		if push == nil || !runUUID.MatchString(push.GetFolderId()) ||
			(push.VerifiedImport == nil && !validWorktreeBranch(push.GetBranch())) ||
			(push.VerifiedImport != nil && (!importdestination.ValidPush(push) || !validWorktreeBranch(push.VerifiedImport.BaseBranch))) || !validWorktreeBranch(push.GetRemoteBranch()) || !importdestination.ValidCommit(push) || (push.ImportCommit != nil && !validWorktreeBranch(push.ImportCommit.BaseBranch)) ||
			!validResolvedPath(push.GetResolvedPath()) || !validOptionalReportText(push.FirstCommit, firstCommitTextLimit) {
			break
		}
		var verified *linkv1.VerifiedImportPush
		if v := push.VerifiedImport; v != nil {
			verified = &linkv1.VerifiedImportPush{Repository: v.Repository, BaseBranch: v.BaseBranch, BaseCommit: v.BaseCommit, VerifiedCommit: v.VerifiedCommit, PreviousBasic: v.PreviousBasic, ReplacementProjectId: v.ReplacementProjectId}
		}
		var single *linkv1.ImportCommit
		if c := push.ImportCommit; c != nil {
			single = &linkv1.ImportCommit{Title: c.Title, Author: copyGitIdentity(c.Author), BaseCommit: c.BaseCommit, VerifiedCommit: c.VerifiedCommit, PublishedCommit: c.PublishedCommit, BaseBranch: c.BaseBranch}
		}
		return string(CommandPushBranch), &linkv1.Command{
			Action: &linkv1.Command_PushBranch{PushBranch: &linkv1.PushBranch{
				FolderId: push.GetFolderId(), Branch: push.GetBranch(), RemoteBranch: push.GetRemoteBranch(),
				ResolvedPath: push.GetResolvedPath(), FirstCommit: copyOptionalString(push.FirstCommit),
				FolderTarget: foldertarget.Copy(push.GetFolderTarget()), VerifiedImport: verified, ImportCommit: single,
			}},
		}, nil
	case *linkv1.Command_PushCheckout:
		push := action.PushCheckout
		spec := push.GetSpec()
		upstream := spec.GetUpstream()
		if !runUUID.MatchString(push.GetFolderId()) || !runUUID.MatchString(push.GetOperationId()) ||
			!validResolvedPath(push.GetResolvedPath()) || !validWorktreeBranch(spec.GetExpectedBranch()) ||
			!actionCommit.MatchString(spec.GetExpectedHead()) || !ValidGitUpstream(upstream.GetRemote(), upstream.GetRef()) {
			break
		}
		return string(CommandPushBranch), &linkv1.Command{Action: &linkv1.Command_PushCheckout{
			PushCheckout: &linkv1.PushCheckout{
				FolderId: push.GetFolderId(), ResolvedPath: push.GetResolvedPath(), OperationId: push.GetOperationId(),
				Spec: &linkv1.GitRemoteSpec{StudioSetup: spec.GetStudioSetup(), ExpectedBranch: spec.GetExpectedBranch(), ExpectedHead: spec.GetExpectedHead(),
					Upstream: &linkv1.GitUpstream{Remote: upstream.GetRemote(), Ref: upstream.GetRef()}},
			},
		}}, nil
	case *linkv1.Command_LookAtFolder:
		if action == nil || action.LookAtFolder == nil {
			break
		}
		operationID := action.LookAtFolder.GetOperationId()
		typedPath := action.LookAtFolder.GetPath()
		if !runUUID.MatchString(operationID) || !validTypedFolderPath(typedPath) {
			break
		}
		return string(CommandLookAtFolder), &linkv1.Command{
			Action: &linkv1.Command_LookAtFolder{LookAtFolder: &linkv1.LookAtFolder{
				OperationId: operationID, Path: typedPath, SaveCheckout: action.LookAtFolder.GetSaveCheckout(),
			}},
		}, nil
	case *linkv1.Command_ScanFolder:
		scan := action.ScanFolder
		if !runUUID.MatchString(scan.GetOperationId()) || !validTypedFolderPath(scan.GetPath()) {
			break
		}
		return string(CommandScanFolder), &linkv1.Command{Action: &linkv1.Command_ScanFolder{
			ScanFolder: &linkv1.ScanFolder{OperationId: scan.GetOperationId(), Path: scan.GetPath()},
		}}, nil
	case *linkv1.Command_ListChildren:
		list := action.ListChildren
		if !runUUID.MatchString(list.GetOperationId()) || !validTypedFolderPath(list.GetPath()) {
			break
		}
		return string(CommandListChildren), &linkv1.Command{Action: &linkv1.Command_ListChildren{
			ListChildren: &linkv1.ListChildren{OperationId: list.GetOperationId(), Path: list.GetPath()},
		}}, nil
	case *linkv1.Command_MakeSigningKey:
		if action == nil || action.MakeSigningKey == nil {
			break
		}
		return string(CommandMakeSigningKey), &linkv1.Command{Action: &linkv1.Command_MakeSigningKey{
			MakeSigningKey: &linkv1.MakeSigningKey{},
		}}, nil
	default:
		// The commands of test runs, stage 2, part 11.
		if kind, clean, ok := testCommandAction(command); ok {
			return kind, clean, nil
		}
		// The commands of a sign-in attempt, stage 2, part 6.
		if kind, clean, ok := signInCommandAction(command); ok {
			return kind, clean, nil
		}
		// The commands of previews, stage 2, part 9, sprint G.
		if kind, clean, ok := previewCommandAction(command); ok {
			return kind, clean, nil
		}
		// The labels on files of a repository, stage 2, part 9, sprint J.
		if kind, clean, ok := labelsCommandAction(command); ok {
			return kind, clean, nil
		}
		// The commands of action runs, stage 2, part 9, sprint F.
		if kind, clean, ok := actionCommandAction(command); ok {
			return kind, clean, nil
		}
		return agentCommandAction(command)
	}
	return "", nil, ErrInvalidMessage
}

// validTypedFolderPath accepts the path of LookAtFolder, ScanFolder and ListChildren: valid text
// of at most 4,096 bytes that is absolute or starts at the runner user's home.
func validTypedFolderPath(typedPath string) bool {
	return validReportText(typedPath, 4096) &&
		(runnerpath.Absolute(typedPath) || typedPath == "~" || strings.HasPrefix(typedPath, "~/"))
}

func commandWithinBudget(command *linkv1.Command, id string, expiresAt time.Time) bool {
	return proto.Size(&linkv1.Command{
		Id:        id,
		Attempt:   math.MaxUint32,
		ExpiresAt: timestamppb.New(expiresAt),
		Action:    command.GetAction(),
	}) <= commandEventLimit
}

// PendingPushBranch reads the command identifier and branch of the active push for a folder. Link holds the machine
// lock for this read. Refuse to choose an identity if two dispatched pushes name the folder.
func PendingPushBranch(ctx context.Context, tx *store.Tx, machineID, folderID string) (commandID, branch string, err error) {
	rows, err := tx.Query(ctx, `
SELECT c.id, c.payload FROM link_commands c JOIN link_connections l
  ON l.machine_id = c.machine_id AND l.stream_id = c.sent_stream_id
WHERE c.machine_id = $1 AND c.action = 'push_branch' AND c.dispatched
    AND c.outcome IS NULL AND c.staged_outcome IS NULL AND c.expires_at > clock_timestamp()`, machineID)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var payload []byte
		if err := rows.Scan(&id, &payload); err != nil {
			return "", "", err
		}
		var command linkv1.Command
		if err := proto.Unmarshal(payload, &command); err != nil {
			return "", "", errStoredCommand
		}
		if push := command.GetPushBranch(); push.GetFolderId() == folderID {
			if commandID != "" {
				return "", "", connect.NewError(connect.CodeFailedPrecondition, errors.New("More than one push is active for this folder."))
			}
			commandID, branch = id, push.GetBranch()
			if push.VerifiedImport != nil {
				if !importdestination.ValidPush(push) {
					return "", "", errStoredCommand
				}
				branch = importdestination.LocalBranch(push.VerifiedImport.ReplacementProjectId)
			}
		}
	}
	return commandID, branch, rows.Err()
}

// PendingMergeSync authorizes a fetch only for the matching dispatched sync of this machine.
func PendingMergeSync(ctx context.Context, tx *store.Tx, machineID, folderID, commandID string) (branch, repository string, err error) {
	var payload []byte
	err = tx.QueryRow(ctx, `
SELECT c.payload FROM link_commands c JOIN link_connections l
  ON l.machine_id = c.machine_id AND l.stream_id = c.sent_stream_id
WHERE c.id = $1 AND c.machine_id = $2 AND c.action = 'merge_branch' AND c.dispatched
    AND c.outcome IS NULL AND c.staged_outcome IS NULL AND c.expires_at > clock_timestamp()`, commandID, machineID).Scan(&payload)
	refused := connect.NewError(connect.CodePermissionDenied, errors.New("There is no active merge sync for this folder."))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", refused
	}
	if err != nil {
		return "", "", err
	}
	var command linkv1.Command
	if err := proto.Unmarshal(payload, &command); err != nil {
		return "", "", errStoredCommand
	}
	merge := command.GetMergeBranch()
	if merge.GetGithubSync() == nil || merge.GetGithubSync().GetFolderId() != folderID {
		return "", "", refused
	}
	return merge.GetBranch(), merge.GetGithubSync().GetRepository(), nil
}
