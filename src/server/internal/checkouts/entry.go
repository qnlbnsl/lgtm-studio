package checkouts

import (
	"context"
	"errors"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/encoding/protojson"
)

type startImport func(context.Context, *store.Tx, string, string, string, string, string, string, *web.ImportLeadChoice, []string, bool, *web.ImportDiscovery) (string, error)

type stageImport func(context.Context, *store.Tx, string, *string, []string, []string, string) error

func (s *Service) SetStartImport(start startImport, stage stageImport) {
	s.startImport, s.stageImport = start, stage
}

const setupBranch = importdestination.Branch

var errImportBranchOccupied = store.NewDomainError("The import branch already contains other work.")

func setupChanged() error {
	return refuse(connect.CodeAborted, "The import changed. Refresh the setup check.")
}

func setupWriteError(err error) error {
	if err == errImportBranchOccupied {
		return refuse(connect.CodeAlreadyExists, err.Error())
	}
	return publicerr.OrUnreachable(err)
}

// writeSetup is a write whose function may refuse with a public error. The store reports only the
// outcomes of a database, so a refusal from inside the transaction would read as an outage. The
// refusal rolled the write back, and it is what the owner must see.
func (s *fileService) writeSetup(ctx context.Context, write func(context.Context, *store.Tx) error) error {
	var refusal *connect.Error
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		refusal = nil
		err := write(ctx, tx)
		errors.As(err, &refusal)
		return err
	})
	if err != nil && refusal != nil && ctx.Err() == nil {
		return refusal
	}
	return setupWriteError(err)
}

func (s *fileService) directSetup(ctx context.Context, repo, source, request string, m *web.RepositorySetupRequest, out *web.RepositorySetupResponse, definition *string) (*connect.Response[web.RepositorySetupResponse], error) {
	inv := out.Inventory
	folder := m.Checkout.GetFolderId()
	targeted := len(m.ImportParts) > 0
	if targeted && (!inv.TargetedImport || inv.Summary == "" || inv.Changed || !objectName.MatchString(inv.Source)) {
		return nil, setupChanged()
	}
	if !out.DirectImport || m.ExpectedBranch == nil || inv.Branch == "" || importdestination.IsLocalBranch(inv.Branch) || inv.Summary != "" && !targeted {
		return nil, refuse(connect.CodeFailedPrecondition, "Select the original branch and refresh the setup check.")
	}
	if m.MergeLocalImport && !inv.LocalImportDelivery {
		return nil, setupChanged()
	}
	point := inv.Head
	// A fresh scan can prove that the owner reset a delivered branch.
	// A failed scan, a dirty setup or a different checkout cannot do so.
	reset := out.Commit != "" && out.MainCheckout && inv.SetupRead == web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING && !inv.Changed && inv.SetupObject == "" && source == folder
	repeat := out.State == "ready" && !targeted && (out.Commit == "" || reset)
	if out.State != "" && !(out.State == "ready" && targeted) && !repeat {
		return nil, setupChanged()
	}
	// Claim the import through the repository key. The new project and its lead command commit together.
	err := s.writeSetup(ctx, func(ctx context.Context, tx *store.Tx) error {
		if err := lockSetup(ctx, tx, repo, out.MachineId); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state)
 VALUES($1,$2,'importing') ON CONFLICT(repository_id) DO UPDATE SET
 folder_id=excluded.folder_id,state=excluded.state,commit_id=''
 WHERE repository_imports.folder_id=$5 AND repository_imports.state=$3 AND repository_imports.commit_id=$4`, repo, folder, out.State, out.Commit, source)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return setupChanged()
		}
		if repeat && !reset {
			var complete bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE repository_id=$1 AND kind='import'
 AND NOT archived AND NOT deleted AND import_status=$2)`, repo, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE)).Scan(&complete); err != nil {
				return err
			}
			if !complete {
				return setupChanged()
			}
		}
		// A completed or archived project may still have its branch checked out, even at the base commit.
		var replacement bool
		if inv.ImportTip != "" {
			if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM projects WHERE repository_id=$1 AND kind='import' AND (archived OR import_status=$3) AND branch=$2)", repo, setupBranch, int32(web.ImportStatus_IMPORT_STATUS_COMPLETE)).Scan(&replacement); err != nil {
				return err
			}
			if !replacement && !targeted {
				return errImportBranchOccupied
			}
		}
		out.ActiveImportProjectId, err = s.startImport(ctx, tx, repo, folder, out.MachineId, request, inv.Branch, point, m.ImportLead, m.ImportParts, replacement, inv.Discovery)
		if err == nil {
			var source string
			if targeted {
				source = inv.Source
			}
			err = s.stageImport(ctx, tx, out.ActiveImportProjectId, definition, inv.TestMarkers, m.ImportParts, source)
		}
		if err == nil {
			triggers := m.ActionTriggers
			if targeted {
				triggers = inv.ActionTriggers
			}
			snapshot := &web.RepositoryInventory{Discovery: inv.Discovery, ActionTriggers: triggers, Head: point, Components: inv.Components, Estimates: inv.Estimates, Partial: inv.Partial}
			data, err := protojson.Marshal(snapshot)
			if err != nil {
				return err
			}
			saved, err := tx.Exec(ctx, `UPDATE projects SET import_extras_inventory=$1 WHERE id=$2 AND folder_id=$3 AND import_start_commit=$4`,
				string(data), out.ActiveImportProjectId, folder, point)
			if err != nil {
				return err
			}
			if saved.RowsAffected() != 1 {
				return setupChanged()
			}
		}
		var previous string
		if targeted && inv.ImportTip == inv.Head {
			previous = inv.ImportTip
		}
		if err == nil && m.ExpectedImportRepository != "" {
			_, err = tx.Exec(ctx, "INSERT INTO import_github_delivery(project_id,repository,base_commit,base_branch,previous_basic) VALUES($1,$2,$3,$4,$5)", out.ActiveImportProjectId, m.ExpectedImportRepository, inv.Head, inv.Branch, previous)
		}
		if err == nil && m.MergeLocalImport {
			_, err = tx.Exec(ctx, "INSERT INTO import_local_delivery(project_id,base_commit,base_branch) VALUES($1,$2,$3)", out.ActiveImportProjectId, inv.Head, inv.Branch)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	out.State, out.Commit = "importing", ""
	return connect.NewResponse(out), nil
}
