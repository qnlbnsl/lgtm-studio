package checkouts

import (
	"context"

	"connectrpc.com/connect"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/publicerr"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/encoding/protojson"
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
	skip := m.Action == "skip_import"
	targeted := len(m.ImportParts) > 0
	if targeted && (!inv.TargetedImport || inv.BasicSetup || inv.Summary == "" || inv.Changed || !objectName.MatchString(inv.Source)) {
		return nil, setupChanged()
	}
	if !out.DirectImport || m.ExpectedBranch == nil || inv.Branch == "" || inv.Branch == setupBranch || inv.Summary != "" && !inv.BasicSetup && !targeted || skip && inv.BasicSetup {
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
	if !skip && (out.BasicPublication == "pushing" || out.BasicPublication == "merging" || out.BasicPublication == "merged" && !inv.BasicSetup) {
		return nil, refuse(connect.CodeFailedPrecondition, "Wait for basic setup delivery and refresh the checkout before starting an import.")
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
	if out.State != "" && !(out.State == "ready" && (reserved || inv.BasicSetup || targeted)) {
		return nil, setupChanged()
	}
	recoverSkip := skip && reserved
	reuseSetup := !skip && (targeted && inv.TargetedImport || (reserved || inv.BasicSetup || targeted) && inv.ImportTip == point ||
		reserved && inv.BasicSetup && inv.ImportTip == out.Commit && out.BasicBranch == inv.Branch)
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
 folder_id=excluded.folder_id,state=excluded.state,commit_id='',basic_base=excluded.basic_base,basic_branch=excluded.basic_branch,proposal_id=NULL
 WHERE repository_imports.folder_id=$9 AND repository_imports.state=$6 AND repository_imports.commit_id=$7 AND repository_imports.basic_base=$8`, repo, folder, state, base, branch, out.State, out.Commit, out.BasicBase, source)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return setupChanged()
			}
			if skip {
				return nil
			}
			out.ActiveImportProjectId, err = s.startImport(ctx, tx, repo, folder, out.MachineId, request, inv.Branch, point, m.ImportLead, m.ImportParts)
			if err == nil {
				var source string
				if targeted {
					source = inv.Source
				}
				err = s.stageImport(ctx, tx, out.ActiveImportProjectId, definition, inv.TestMarkers, m.ImportParts, source)
			}
			if err == nil {
				// The optional basic commit adds only the Studio document.
				// The source inventory and definition both come from its base.
				snapshot := &web.RepositoryInventory{Head: point, Components: inv.Components, Estimates: inv.Estimates, Partial: inv.Partial}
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
			if err == nil && reserved {
				// A late push result must not affect the new project.
				tag, err := tx.Exec(ctx, "DELETE FROM basic_import_delivery WHERE repository_id=$1 AND state NOT IN ('pushing','merging') AND local_commit=$2", repo, out.Commit)
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 && out.BasicPublication != "" {
					return setupChanged()
				}
				var pending bool
				if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM basic_import_delivery WHERE repository_id=$1)", repo).Scan(&pending); err != nil {
					return err
				}
				if pending {
					return setupChanged()
				}
				if out.BasicDestination == m.ExpectedImportRepository {
					previous = out.BasicRemote
				}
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
		if m.BasicDestination != "" {
			return s.pushBasic(ctx, tx, repo, m, out)
		}
		return nil
	})
	if err != nil {
		return nil, setupWriteError(err)
	}
	return connect.NewResponse(out), nil
}
