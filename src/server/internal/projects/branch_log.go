package projects

import (
	"context"
	"encoding/binary"
	"errors"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	baseBranchCommits    = 20
	maxCommitSubject     = 256
	maxCommitAuthorBytes = 128
)

var errNoMainCheckout = store.NewDomainError("The repository has no main checkout.")

// ReadBaseBranch asks the machine of the main checkout for the latest 20 commits of the
// repository's base branch, as a folder operation that waits at most 25 seconds.
func (s *Service) ReadBaseBranch(ctx context.Context, req *connect.Request[webv1.ReadBaseBranchRequest]) (*connect.Response[webv1.ReadBaseBranchResponse], error) {
	if req.Msg == nil || !projectID.MatchString(req.Msg.RepositoryId) {
		return nil, invalidFolderInput()
	}
	repositoryID := req.Msg.RepositoryId
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 {
		return nil, folderOperationError(store.ErrInvalidRequestKey)
	}
	key := keys[0]
	var fingerprint []byte
	fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(repositoryID)))
	fingerprint = append(fingerprint, repositoryID...)
	const version = 1
	receipt := store.Request{
		Key: key, Caller: "owner", Procedure: lgtmv1connect.ProjectServiceReadBaseBranchProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	result := folderResult{state: "open"}
	savedID, err := s.store.WriteOnceRetained(ctx, receipt,
		func(ctx context.Context, tx *store.Tx) ([]byte, error) {
			return s.startBranchLog(ctx, tx, key, repositoryID)
		},
		func(ctx context.Context, tx *store.Tx, savedID []byte) error {
			var err error
			result, err = readBranchLogResult(ctx, tx, string(savedID))
			return err
		},
	)
	if err != nil {
		if errors.Is(err, errNoMainCheckout) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errNoMainCheckout)
		}
		return nil, folderOperationError(err)
	}
	if result.state == "open" {
		if result, err = s.waitBranchLog(ctx, string(savedID)); err != nil {
			return nil, folderOperationError(err)
		}
	}
	switch result.state {
	case "succeeded":
		var response webv1.ReadBaseBranchResponse
		if proto.Unmarshal(result.reply, &response) == nil {
			return connect.NewResponse(&response), nil
		}
	case "failed":
		return nil, storedFolderFailure(result.failure)
	}
	return nil, projectError(connect.CodeInternal, messageProjectInternal)
}

func (s *Service) startBranchLog(ctx context.Context, tx *store.Tx, key, repositoryID string) ([]byte, error) {
	checkout, found, err := readMainCheckout(ctx, tx, repositoryID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errNoMainCheckout
	}
	machine, err := s.registry.Lock(ctx, tx, checkout.machineID)
	if err != nil {
		return nil, err
	}
	if machine.Approval != machines.ApprovalApproved || s.commands == nil {
		return nil, errFolderMachineUnavailable
	}
	presence, err := s.commands.Presence(ctx, tx, []string{checkout.machineID})
	if err != nil {
		return nil, err
	}
	if !presence[checkout.machineID].Held {
		return nil, errFolderMachineUnavailable
	}
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	command := &linkv1.Command{Action: &linkv1.Command_ReadBranchLog{ReadBranchLog: &linkv1.ReadBranchLog{
		OperationId: id, ResolvedPath: checkout.path, Branch: checkout.baseBranch, Limit: baseBranchCommits,
		FolderTarget: foldertarget.Attached(checkout.folderID, checkout.roots),
	}}}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, checkout.machineID, command, folderCommandTTL)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO branch_log_operations (id, machine_id, repository_id, request_key, command_id, state)
VALUES ($1, $2, $3, $4, $5, 'open')`, id, checkout.machineID, repositoryID, key, commandID); err != nil {
		return nil, err
	}
	return []byte(id), nil
}

func readBranchLogResult(ctx context.Context, q machines.Querier, id string) (folderResult, error) {
	var result folderResult
	err := q.QueryRow(ctx, `
SELECT state, reply, coalesce(failure, '') FROM branch_log_operations WHERE id = $1`, id).
		Scan(&result.state, &result.reply, &result.failure)
	return result, err
}

func (s *Service) waitBranchLog(ctx context.Context, id string) (folderResult, error) {
	ctx, cancel := context.WithTimeout(ctx, s.limits.FolderWait)
	defer cancel()
	ticker := time.NewTicker(folderPollInterval)
	defer ticker.Stop()
	for {
		var result folderResult
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			result, err = readBranchLogResult(ctx, tx, id)
			return err
		})
		if err := ctx.Err(); err != nil {
			return folderResult{}, folderWaitError(err)
		}
		if err != nil || result.state != "open" {
			return result, err
		}
		select {
		case <-ctx.Done():
			return folderResult{}, folderWaitError(ctx.Err())
		case <-ticker.C:
		}
	}
}

// ApplyBranchLogSeen applies a branch log report in Link's write under the authenticated machine
// lock. A report that is not whole, or that matches no open read, changes nothing.
func (s *Service) ApplyBranchLogSeen(ctx context.Context, tx *store.Tx, machineID string, seen *linkv1.BranchLogSeen) error {
	if !projectID.MatchString(seen.GetOperationId()) || !projectID.MatchString(seen.GetCommandId()) {
		return nil
	}
	var reply []byte
	var failure string
	switch result := seen.GetResult().(type) {
	case *linkv1.BranchLogSeen_Log:
		if result == nil || result.Log == nil {
			return nil
		}
		response := branchLogResponse(result.Log)
		if response == nil {
			return nil
		}
		var err error
		if reply, err = proto.Marshal(response); err != nil {
			return errInvalidFolderReply
		}
	case *linkv1.BranchLogSeen_Refusal:
		if result == nil {
			return nil
		}
		if failure = folderReportFailure(result.Refusal); failure == "" {
			return nil
		}
	default:
		return nil
	}
	var id string
	err := tx.QueryRow(ctx, `
SELECT id FROM branch_log_operations
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND state = 'open'
FOR UPDATE`, seen.GetOperationId(), seen.GetCommandId(), machineID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if failure != "" {
		_, err = tx.Exec(ctx, `UPDATE branch_log_operations SET state = 'failed', failure = $2 WHERE id = $1`, id, failure)
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE branch_log_operations SET state = 'succeeded', reply = $2 WHERE id = $1`, id, reply)
	return err
}

// branchLogResponse checks the reported commits and translates them, or returns nil.
func branchLogResponse(log *linkv1.BranchLog) *webv1.ReadBaseBranchResponse {
	if len(log.GetCommits()) > baseBranchCommits {
		return nil
	}
	response := &webv1.ReadBaseBranchResponse{BranchMissing: log.GetBranchMissing()}
	for _, commit := range log.GetCommits() {
		if commit == nil || !validCommitText(commit.GetCommit()) ||
			!validDisplayText(commit.GetSubject(), maxCommitSubject) || !validDisplayText(commit.GetAuthor(), maxCommitAuthorBytes) {
			return nil
		}
		response.Commits = append(response.Commits, &webv1.BaseBranchCommit{
			Commit: commit.GetCommit(), Subject: commit.GetSubject(), Author: commit.GetAuthor(),
			CommittedAt: timestamppb.New(time.Unix(commit.GetCommittedUnix(), 0)),
		})
	}
	return response
}

// validDisplayText allows empty text, because a masked subject or author can be empty.
func validDisplayText(value string, limit int) bool {
	return len(value) <= limit && utf8.ValidString(value) && (value == "" || validFolderFactText(value))
}

// settleBranchLog fails an open read whose command ended without a report.
func (s *Service) settleBranchLog(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	var failure string
	switch settlement.Outcome {
	case link.OutcomeDone, link.OutcomeFailed, link.OutcomeHistoryRestored:
		failure = "no_answer"
	case link.OutcomeExpired, link.OutcomeUnsupported:
		failure = "not_taken"
	case link.OutcomeInterrupted, link.OutcomeTimedOut:
		failure = "unknown"
	case link.OutcomeRemoved:
		failure = "machine_removed"
	default:
		return nil
	}
	_, err := tx.Exec(ctx, `
UPDATE branch_log_operations SET state = 'failed', failure = $3
WHERE machine_id = $1 AND command_id = $2 AND state = 'open'`, settlement.MachineID, settlement.Command.GetId(), failure)
	return err
}
