package projects

import (
	"context"
	"errors"
	"path"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The limits of the folder scan and the folder tree of the guided first run of 2026-12-07.
const (
	// maxScanFolders is the most folders of one ScanFolders call.
	maxScanFolders = 16
	// maxScannedRepositories is the most repositories of one scanned folder.
	maxScannedRepositories = 500
	// maxChildFolders is the most child folders of one listed folder.
	maxChildFolders = 1000
)

// The kinds of a stored scan.
const (
	folderScanKindScan = "scan"
	folderScanKindList = "list"
)

// folderScanInvalidReply is the failure of a scan whose pages disagree.
const folderScanInvalidReply = "invalid_reply"

// ScanFolders sends the command ScanFolder for each named folder to the machine, waits for the
// paged reports under the clocks of InspectFolder, and answers one result for each folder in the
// order of the request. The call is read-only, needs no request key and keeps nothing after it
// answers.
func (s *Service) ScanFolders(ctx context.Context, req *connect.Request[webv1.ScanFoldersRequest]) (*connect.Response[webv1.ScanFoldersResponse], error) {
	msg := req.Msg
	folders := msg.GetFolders()
	if !projectID.MatchString(msg.GetRunnerId()) || len(folders) == 0 || len(folders) > maxScanFolders {
		return nil, invalidFolderInput()
	}
	for _, folder := range folders {
		if !validTypedFolderPath(folder) {
			return nil, invalidFolderInput()
		}
	}
	ids, err := s.startFolderScans(ctx, msg.GetRunnerId(), folderScanKindScan, folders)
	if err != nil {
		return nil, folderOperationError(err)
	}
	defer s.forgetFolderScans(ctx, ids)
	if err := s.waitFolderScans(ctx, ids); err != nil {
		return nil, err
	}
	reply := &webv1.ScanFoldersResponse{}
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		for i, id := range ids {
			result, err := readScannedFolder(ctx, tx, msg.GetRunnerId(), id)
			if err != nil {
				return err
			}
			result.Path = folders[i]
			reply.Folders = append(reply.Folders, result)
		}
		return nil
	})
	if err != nil {
		return nil, folderScanError(err)
	}
	return connect.NewResponse(reply), nil
}

// ListFolders sends the command ListChildren to the machine and answers the child folders of one
// folder, so that the website can show a folder tree. The call is read-only and needs no request
// key.
func (s *Service) ListFolders(ctx context.Context, req *connect.Request[webv1.ListFoldersRequest]) (*connect.Response[webv1.ListFoldersResponse], error) {
	msg := req.Msg
	if !projectID.MatchString(msg.GetRunnerId()) || !validTypedFolderPath(msg.GetPath()) {
		return nil, invalidFolderInput()
	}
	ids, err := s.startFolderScans(ctx, msg.GetRunnerId(), folderScanKindList, []string{msg.GetPath()})
	if err != nil {
		return nil, folderOperationError(err)
	}
	defer s.forgetFolderScans(ctx, ids)
	if err := s.waitFolderScans(ctx, ids); err != nil {
		return nil, err
	}
	var reply *webv1.ListFoldersResponse
	err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		reply, err = readListedFolder(ctx, tx, ids[0])
		return err
	})
	if err != nil {
		return nil, folderScanError(err)
	}
	return connect.NewResponse(reply), nil
}

// startFolderScans checks the machine and stores one scan and its command for each folder in one
// write under the machine lock.
func (s *Service) startFolderScans(ctx context.Context, machineID, kind string, folders []string) ([]string, error) {
	var ids []string
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		ids = ids[:0]
		machine, err := s.registry.Lock(ctx, tx, machineID)
		if err != nil {
			return err
		}
		if machine.Approval != machines.ApprovalApproved || machine.Starting() || s.commands == nil {
			return errFolderMachineUnavailable
		}
		if !machine.RunsAgents {
			return errMachineRunsNoAgents
		}
		presence, err := s.commands.Presence(ctx, tx, []string{machineID})
		if err != nil {
			return err
		}
		if !presence[machineID].Held {
			return errFolderMachineUnavailable
		}
		// A scan whose call ended without removing it is removed after an hour.
		if _, err := tx.Exec(ctx, `DELETE FROM folder_scans WHERE started_at < transaction_timestamp() - interval '1 hour'`); err != nil {
			return err
		}
		for _, folder := range folders {
			id, err := store.NewID()
			if err != nil {
				return err
			}
			command := &linkv1.Command{Action: &linkv1.Command_ScanFolder{ScanFolder: &linkv1.ScanFolder{OperationId: id, Path: folder}}}
			if kind == folderScanKindList {
				command.Action = &linkv1.Command_ListChildren{ListChildren: &linkv1.ListChildren{OperationId: id, Path: folder}}
			}
			commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, command, folderCommandTTL)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO folder_scans (id, machine_id, command_id, kind, state, started_at)
VALUES ($1, $2, $3, $4, 'open', transaction_timestamp())`, id, machineID, commandID, kind); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return nil
	})
	if errors.Is(err, errMachineRunsNoAgents) {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errMachineRunsNoAgents)
	}
	return ids, err
}

// waitFolderScans waits under the clock of InspectFolder until no scan is open, and returns the
// public error of the first scan that failed.
func (s *Service) waitFolderScans(ctx context.Context, ids []string) error {
	ctx, cancel := context.WithTimeout(ctx, s.limits.FolderWait)
	defer cancel()
	ticker := time.NewTicker(folderPollInterval)
	defer ticker.Stop()
	for {
		var open bool
		var failure string
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			return tx.QueryRow(ctx, `
SELECT coalesce(bool_or(state = 'open'), false),
       coalesce((SELECT failure FROM folder_scans WHERE id = ANY($1) AND state = 'failed' ORDER BY id LIMIT 1), '')
FROM folder_scans WHERE id = ANY($1)`, ids).Scan(&open, &failure)
		})
		if err := ctx.Err(); err != nil {
			return folderOperationError(folderWaitError(err))
		}
		if err != nil {
			return folderOperationError(errFolderWaitRead)
		}
		if failure != "" {
			return storedFolderFailure(failure)
		}
		if !open {
			return nil
		}
		select {
		case <-ctx.Done():
			return folderOperationError(folderWaitError(ctx.Err()))
		case <-ticker.C:
		}
	}
}

// forgetFolderScans removes the scans of a call that answered, failed or was canceled. A removal
// that fails leaves the rows to the next call, which removes them after an hour.
func (s *Service) forgetFolderScans(ctx context.Context, ids []string) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.store.Write(cleanup, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM folder_scans WHERE id = ANY($1)`, ids)
		return err
	})
}

func folderScanError(err error) error {
	if errors.Is(err, errInvalidFolderReply) {
		return storedFolderFailure(folderScanInvalidReply)
	}
	return folderOperationError(errFolderWaitRead)
}

// readFolderScanPages returns the stored pages of a finished scan in their order.
func readFolderScanPages(ctx context.Context, q machines.Querier, id string) ([][]byte, error) {
	rows, err := q.Query(ctx, `SELECT report FROM folder_scan_pages WHERE scan_id = $1 ORDER BY page`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[[]byte])
}

// readScannedFolder joins the pages of one scan, and marks each repository whose folder on this
// machine Studio already has. The count of worktrees that the machine left out comes from the
// first page, as the cut does.
func readScannedFolder(ctx context.Context, q machines.Querier, machineID, id string) (*webv1.ScannedFolder, error) {
	pages, err := readFolderScanPages(ctx, q, id)
	if err != nil {
		return nil, err
	}
	result := &webv1.ScannedFolder{}
	for i, raw := range pages {
		var page linkv1.FolderScanned
		if err := proto.Unmarshal(raw, &page); err != nil {
			return nil, errInvalidFolderReply
		}
		if i == 0 {
			result.ResolvedPath, result.Refusal, result.Cut = page.GetResolvedPath(), folderScanRefusal(page.GetRefusal()), page.GetCut()
			result.WorktreesLeftOut = page.GetWorktreesLeftOut()
		}
		for _, found := range page.GetRepositories() {
			if len(result.Repositories) == maxScannedRepositories {
				result.Cut = true
				break
			}
			repository := &webv1.ScannedRepository{
				Path: found.GetPath(), Name: found.GetName(), Branch: found.Branch, Clean: found.GetClean(),
				DetailsUnavailable: found.GetDetailsUnavailable(),
			}
			if found.Remote != nil {
				if _, valid := normalizeOrigin(found.GetRemote()); valid {
					repository.Remote = found.Remote
				}
			}
			var repositoryID string
			err := q.QueryRow(ctx, `
SELECT f.repository_id FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
WHERE f.machine_id = $1 AND f.resolved_path = $2 AND NOT r.removed ORDER BY f.id LIMIT 1`,
				machineID, path.Clean(found.GetPath())).Scan(&repositoryID)
			switch {
			case err == nil:
				repository.RepositoryId = &repositoryID
			case !errors.Is(err, pgx.ErrNoRows):
				return nil, err
			}
			result.Repositories = append(result.Repositories, repository)
		}
	}
	return result, nil
}

// readListedFolder joins the pages of one list of child folders.
func readListedFolder(ctx context.Context, q machines.Querier, id string) (*webv1.ListFoldersResponse, error) {
	pages, err := readFolderScanPages(ctx, q, id)
	if err != nil {
		return nil, err
	}
	result := &webv1.ListFoldersResponse{}
	for i, raw := range pages {
		var page linkv1.ChildrenListed
		if err := proto.Unmarshal(raw, &page); err != nil {
			return nil, errInvalidFolderReply
		}
		if i == 0 {
			result.ResolvedPath, result.Refusal, result.Cut = page.GetResolvedPath(), folderScanRefusal(page.GetRefusal()), page.GetCut()
		}
		for _, child := range page.GetFolders() {
			if len(result.Folders) == maxChildFolders {
				result.Cut = true
				break
			}
			result.Folders = append(result.Folders, &webv1.ChildFolder{Name: child.GetName(), IsRepository: child.GetIsRepository()})
		}
	}
	return result, nil
}

func folderScanRefusal(refusal linkv1.FolderRefusal) webv1.FolderScanRefusal {
	switch refusal {
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_FOUND:
		return webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_NOT_FOUND
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER:
		return webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_NOT_A_FOLDER
	case linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE:
		return webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_NOT_READABLE
	case linkv1.FolderRefusal_FOLDER_REFUSAL_PATH_NOT_USABLE:
		return webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_PATH_NOT_USABLE
	default:
		return webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_UNSPECIFIED
	}
}

// folderPage holds the fields that the pages of FolderScanned and ChildrenListed share.
type folderPage struct {
	operationID, commandID string
	page, pages            uint32
	resolvedPath           string
	cut                    bool
}

// ApplyFolderScanned stores one page of a scan in Link's write under the authenticated machine
// lock. The scan succeeds when its last page arrives.
func (s *Service) ApplyFolderScanned(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.FolderScanned) error {
	raw, err := proto.Marshal(report)
	if err != nil {
		return err
	}
	return applyFolderPage(ctx, tx, machineID, folderScanKindScan, folderPage{
		operationID: report.GetOperationId(), commandID: report.GetCommandId(), page: report.GetPage(), pages: report.GetPages(),
		resolvedPath: report.GetResolvedPath(), cut: report.GetCut(),
	}, raw)
}

// ApplyChildrenListed stores one page of a list of child folders in Link's write under the
// authenticated machine lock.
func (s *Service) ApplyChildrenListed(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.ChildrenListed) error {
	raw, err := proto.Marshal(report)
	if err != nil {
		return err
	}
	return applyFolderPage(ctx, tx, machineID, folderScanKindList, folderPage{
		operationID: report.GetOperationId(), commandID: report.GetCommandId(), page: report.GetPage(), pages: report.GetPages(),
		resolvedPath: report.GetResolvedPath(), cut: report.GetCut(),
	}, raw)
}

// applyFolderPage checks that a page belongs to an open scan of this machine and agrees with the
// pages before it. A page that disagrees fails the scan, and a page that arrives again changes
// nothing.
func applyFolderPage(ctx context.Context, tx *store.Tx, machineID, kind string, page folderPage, raw []byte) error {
	if !projectID.MatchString(page.operationID) || !projectID.MatchString(page.commandID) {
		return nil
	}
	var pages *int32
	var resolved *string
	var cut *bool
	err := tx.QueryRow(ctx, `
SELECT pages, resolved_path, cut FROM folder_scans
WHERE id = $1 AND command_id = $2 AND machine_id = $3 AND kind = $4 AND state = 'open'
FOR UPDATE`, page.operationID, page.commandID, machineID, kind).Scan(&pages, &resolved, &cut)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if pages != nil && (*pages != int32(page.pages) || *resolved != page.resolvedPath || *cut != page.cut) {
		_, err := tx.Exec(ctx, `UPDATE folder_scans SET state = 'failed', failure = $2 WHERE id = $1`,
			page.operationID, folderScanInvalidReply)
		return err
	}
	if pages == nil {
		if _, err := tx.Exec(ctx, `UPDATE folder_scans SET pages = $2, resolved_path = $3, cut = $4 WHERE id = $1`,
			page.operationID, int32(page.pages), page.resolvedPath, page.cut); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO folder_scan_pages (scan_id, page, report) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		page.operationID, int32(page.page), raw); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE folder_scans s SET state = 'succeeded'
WHERE s.id = $1 AND (SELECT count(*) FROM folder_scan_pages p WHERE p.scan_id = s.id) = s.pages`, page.operationID)
	return err
}

// SettleFolderScan fails a scan or list whose command ended before every page arrived.
func (s *Service) SettleFolderScan(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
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
UPDATE folder_scans SET state = 'failed', failure = $3
WHERE machine_id = $1 AND command_id = $2 AND state = 'open'`, settlement.MachineID, settlement.Command.GetId(), failure)
	return err
}
