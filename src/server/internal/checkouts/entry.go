package checkouts

import (
	"context"

	"connectrpc.com/connect"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type startImport func(context.Context, *store.Tx, string, string, string, string, string, string, *web.ImportLeadChoice, []string) (string, error)

type stageImport func(context.Context, *store.Tx, string, *string, []string, []string, string) error

func (s *Service) SetStartImport(start startImport, stage stageImport) {
	s.startImport, s.stageImport = start, stage
}

const setupBranch = "lgtm-studio-import"

func setupChanged() error {
	return refuse(connect.CodeAborted, "The import changed. Refresh the setup check.")
}

func setupWriteError(err error) error {
	if _, ok := err.(*connect.Error); ok {
		return err
	}
	return publicerr.OrUnreachable(err)
}

func (s *fileService) directSetup(ctx context.Context, operation call, repo, source, request string, m *web.RepositorySetupRequest, out *web.RepositorySetupResponse, definition *string) (*connect.Response[web.RepositorySetupResponse], error) {
	inv := out.Inventory
	folder := m.Checkout.GetFolderId()
	targeted := len(m.ImportParts) > 0
	if targeted && (!inv.TargetedImport || inv.BasicSetup || inv.Summary == "" || inv.Changed || !objectName.MatchString(inv.Source)) {
		return nil, setupChanged()
	}
	if !out.DirectImport || m.ExpectedBranch == nil || inv.Branch == "" || inv.Branch == setupBranch || inv.Summary != "" && !inv.BasicSetup && !targeted {
		return nil, refuse(connect.CodeFailedPrecondition, "Select the original branch and refresh the setup check.")
	}
	if m.MergeLocalImport && !inv.LocalImportDelivery {
		return nil, setupChanged()
	}
	point := inv.Head
	if out.State != "" && !(out.State == "ready" && (inv.BasicSetup || targeted)) {
		return nil, setupChanged()
	}
	reuseSetup := targeted && inv.TargetedImport || (inv.BasicSetup || targeted) && inv.ImportTip == point
	if inv.ImportTip != "" && !reuseSetup {
		return nil, refuse(connect.CodeAlreadyExists, "The import branch already contains other work.")
	}
	// Claim the import through the repository key. The new project and its lead command commit together.
	err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state)
 VALUES($1,$2,'importing') ON CONFLICT(repository_id) DO UPDATE SET
 folder_id=excluded.folder_id,state=excluded.state,commit_id='',proposal_id=NULL
 WHERE repository_imports.folder_id=$5 AND repository_imports.state=$3 AND repository_imports.commit_id=$4`, repo, folder, out.State, out.Commit, source)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return setupChanged()
		}
		out.ActiveImportProjectId, err = s.startImport(ctx, tx, repo, folder, out.MachineId, request, inv.Branch, point, m.ImportLead, m.ImportParts)
		if err == nil {
			var source string
			if targeted {
				source = inv.Source
			}
			err = s.stageImport(ctx, tx, out.ActiveImportProjectId, definition, inv.TestMarkers, m.ImportParts, source)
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
		return nil, setupWriteError(err)
	}
	out.State, out.Commit = "importing", ""
	return connect.NewResponse(out), nil
}
