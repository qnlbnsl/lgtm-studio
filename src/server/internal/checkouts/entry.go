package checkouts

import (
	"context"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type startImport func(context.Context, *store.Tx, string, string, string, string, string, string, *web.ImportLeadChoice) (string, error)

func (s *Service) SetStartImport(start startImport) { s.startImport = start }

const setupBranch = "lgtm-studio-import"

func setupChanged() error {
	return refuse(connect.CodeAborted, "The import changed. Refresh the setup check.")
}

func (s *fileService) directSetup(ctx context.Context, operation call, repo, request string, m *web.RepositorySetupRequest, out *web.RepositorySetupResponse) (*connect.Response[web.RepositorySetupResponse], error) {
	inv := out.Inventory
	folder := m.Checkout.GetFolderId()
	skip := m.Action == "skip_import"
	if !out.DirectImport || m.ExpectedBranch == nil || inv.Branch == "" || inv.Branch == setupBranch || inv.Summary != "" && !inv.BasicSetup || skip && inv.BasicSetup {
		return nil, refuse(connect.CodeFailedPrecondition, "Select the original branch and refresh the setup check.")
	}
	if m.Action == "merge_basic" {
		if !inv.LocalImportDelivery || out.State != "ready" || out.BasicBase != inv.Head || out.BasicBranch != inv.Branch || !objectName.MatchString(out.Commit) || out.Commit != m.ExpectedBasicCommit || inv.ImportTip != out.Commit || inv.BasicSetup {
			return nil, setupChanged()
		}
		result, err := s.run(ctx, operation, func(call *link.MachineCall) {
			call.Kind = &link.MachineCall_CommitSetup{CommitSetup: &link.CommitSetup{Head: inv.Head, ImportBranch: setupBranch, LocalTargetBranch: inv.Branch, LocalImportCommit: out.Commit, BasicOnly: true}}
		})
		if err != nil {
			return nil, err
		}
		if result.Reply.GetCommitSetup().GetCommit() != out.Commit {
			return nil, wrongReply()
		}
		return connect.NewResponse(out), nil
	}
	if m.MergeLocalImport && !inv.LocalImportDelivery {
		return nil, setupChanged()
	}
	point := inv.Head
	reserved := out.BasicBase != ""
	if !skip && reserved && out.Commit != m.ExpectedBasicCommit {
		return nil, setupChanged()
	}
	if reserved && !inv.BasicSetup {
		if out.BasicBase != inv.Head || out.BasicBranch != inv.Branch {
			return nil, refuse(connect.CodeFailedPrecondition, "The base branch changed. Merge the basic setup before starting an import.")
		}
		if out.Commit != "" {
			if inv.ImportTip != out.Commit {
				return nil, setupChanged()
			}
			if skip {
				return connect.NewResponse(out), nil
			}
			point = out.Commit
		} else if !skip {
			return nil, refuse(connect.CodeFailedPrecondition, "Finish saving the basic setup first.")
		}
	}
	if out.State != "" && !(out.State == "ready" && (reserved || inv.BasicSetup)) {
		return nil, setupChanged()
	}
	recoverSkip := skip && reserved
	reuseSetup := !skip && (reserved || inv.BasicSetup) && inv.ImportTip == point
	if inv.ImportTip != "" && !recoverSkip && !reuseSetup {
		return nil, refuse(connect.CodeAlreadyExists, "The import branch already contains other work.")
	}
	// Claim both choices through the same repository key. A full start and
	// the lead command commit together. Skip spans a machine round trip, so
	// record its inputs first and allow a retry only for that exact base.
	if !recoverSkip {
		state, base, branch := "importing", "", ""
		if skip {
			state, base, branch = "ready", inv.Head, inv.Branch
		}
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			tag, err := tx.Exec(ctx, `INSERT INTO repository_imports(repository_id,folder_id,state,basic_base,basic_branch)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(repository_id) DO UPDATE SET
 state=excluded.state,commit_id='',basic_base=excluded.basic_base,basic_branch=excluded.basic_branch,proposal_id=NULL
 WHERE repository_imports.folder_id=$2 AND repository_imports.state=$6 AND repository_imports.commit_id=$7 AND repository_imports.basic_base=$8`, repo, folder, state, base, branch, out.State, out.Commit, out.BasicBase)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return setupChanged()
			}
			if skip {
				return nil
			}
			out.ActiveImportProjectId, err = s.startImport(ctx, tx, repo, folder, out.MachineId, request, inv.Branch, point, m.ImportLead)
			if err == nil && m.ExpectedImportRepository != "" {
				_, err = tx.Exec(ctx, "INSERT INTO import_github_delivery(project_id,repository,base_commit,base_branch) VALUES($1,$2,$3,$4)", out.ActiveImportProjectId, m.ExpectedImportRepository, inv.Head, inv.Branch)
			}
			if err == nil && m.MergeLocalImport {
				_, err = tx.Exec(ctx, "INSERT INTO import_local_delivery(project_id,base_commit,base_branch) VALUES($1,$2,$3)", out.ActiveImportProjectId, inv.Head, inv.Branch)
			}
			return err
		})
		if err != nil {
			return nil, publicerr.OrUnreachable(err)
		}
		out.State, out.BasicBase, out.BasicBranch, out.Commit = state, base, branch, ""
	}
	if !skip {
		return connect.NewResponse(out), nil
	}
	git, err := s.gitChoice(ctx, operation.checkout.projectID)
	if err != nil {
		return nil, err
	}
	result, err := s.run(ctx, operation, func(call *link.MachineCall) {
		call.Kind = &link.MachineCall_CommitSetup{CommitSetup: &link.CommitSetup{Head: m.Head, ImportBranch: setupBranch, BasicBaseBranch: inv.Branch, Identity: git.Identity}}
	})
	if err != nil {
		return nil, err
	}
	out.Commit = result.Reply.GetCommitSetup().GetCommit()
	if !objectName.MatchString(out.Commit) || out.Commit == m.Head {
		return nil, wrongReply()
	}
	err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE repository_imports SET commit_id=$1
 WHERE repository_id=$2 AND folder_id=$3 AND state='ready' AND basic_base=$4 AND basic_branch=$5 AND (commit_id='' OR commit_id=$1)`, out.Commit, repo, folder, m.Head, inv.Branch)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return setupChanged()
		}
		return nil
	})
	if err != nil {
		return nil, publicerr.OrUnreachable(err)
	}
	return connect.NewResponse(out), nil
}
