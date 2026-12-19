package checkouts

import (
	"context"
	"time"

	"connectrpc.com/connect"
	wire "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

type basicGitHub interface {
	PrepareMergePull(context.Context, string, string, connections.PullRequest, string) (connections.PreparedMergePull, error)
	MergeReviewPull(context.Context, string, string, uint64, connections.PullRequest, string) (connections.PullMerge, error)
}

func (s *Service) SetBasicDelivery(provider basicGitHub) { s.basicGitHub = provider }

// A skipped wizard never creates a project or a lead. Keep the publication
// receipt with the repository until a full import supersedes this setup.
func (s *fileService) pushBasic(ctx context.Context, tx *store.Tx, repo string, m *web.RepositorySetupRequest, out *web.RepositorySetupResponse) error {
	if s.remoteCommands == nil {
		return setupChanged()
	}
	var machine string
	if err := tx.QueryRow(ctx, "SELECT id FROM machines WHERE id=$1 FOR NO KEY UPDATE", out.MachineId).Scan(&machine); err != nil {
		return err
	}
	v := &wire.VerifiedImportPush{Repository: m.BasicDestination, BaseBranch: out.BasicBranch, BaseCommit: out.BasicBase, VerifiedCommit: out.Commit, BasicOnly: true}
	cmd, err := s.remoteCommands.EnqueueCommand(ctx, tx, machine, &wire.Command{Action: &wire.Command_PushBranch{PushBranch: &wire.PushBranch{
		FolderId: m.Checkout.GetFolderId(), RemoteBranch: setupBranch, VerifiedImport: v,
	}}}, remotePushTTL)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO basic_import_delivery(repository_id,destination,base_branch,base_commit,local_commit,command_id,state)
 SELECT repository_id,$2,basic_branch,basic_base,commit_id,$3,'pushing' FROM repository_imports
 WHERE repository_id=$1 AND state='ready' AND folder_id=$4 AND basic_base=$5 AND basic_branch=$6 AND commit_id=$7
 ON CONFLICT(repository_id) DO UPDATE SET command_id=excluded.command_id, state='pushing',problem=''
 WHERE basic_import_delivery.state='blocked' AND basic_import_delivery.destination=$2 AND basic_import_delivery.local_commit=$7`,
		repo, m.BasicDestination, cmd, m.Checkout.GetFolderId(), out.BasicBase, out.BasicBranch, out.Commit)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return setupChanged()
	}
	out.BasicPublication, out.BasicDestination, out.BasicProblem = "pushing", m.BasicDestination, ""
	return nil
}

func SettleBasicPush(ctx context.Context, tx *store.Tx, result link.Settlement) error {
	v := result.Command.GetPushBranch().GetVerifiedImport()
	state, tip, problem := "blocked", "", result.PushBranch.GetFailure()
	if result.Outcome == link.OutcomeDone && result.PushBranch.GetLocalCommit() == v.GetVerifiedCommit() && objectName.MatchString(result.PushBranch.GetRemoteCommit()) {
		state, tip, problem = "published", result.PushBranch.GetRemoteCommit(), ""
	} else if problem == "" {
		problem = "Studio could not confirm the basic setup push. Check the import branch before retrying."
	}
	_, err := tx.Exec(ctx, `UPDATE basic_import_delivery SET state=$2,remote_commit=$3,problem=$4
 WHERE command_id=$1 AND local_commit=$5 AND state='pushing'`, result.Command.GetId(), state, tip, problem, v.GetVerifiedCommit())
	return err
}

func (s *fileService) basicDecision(ctx context.Context, repo string, m *web.RepositorySetupRequest, out *web.RepositorySetupResponse) (*connect.Response[web.RepositorySetupResponse], error) {
	inv := out.Inventory
	if m.BasicDestination == "" || out.BasicDestination != m.BasicDestination || out.BasicDestination != inv.ImportGithubRepository || out.BasicBase != inv.Head || out.BasicBranch != inv.Branch || inv.ImportTip != out.Commit || out.Commit != m.ExpectedBasicCommit || out.State != "ready" || inv.BasicSetup {
		return nil, setupChanged()
	}
	if m.Action == "retry_basic_push" {
		if out.BasicPublication != "blocked" {
			return nil, setupChanged()
		}
		if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return s.pushBasic(ctx, tx, repo, m, out) }); err != nil {
			return nil, err
		}
		return connect.NewResponse(out), nil
	}
	if !objectName.MatchString(out.BasicRemote) || out.BasicRemote != m.ExpectedBasicRemote || (out.BasicPublication != "published" && out.BasicPublication != "manual" && out.BasicPublication != "merging") {
		return nil, setupChanged()
	}
	change := func(ctx context.Context, next, problem string) error {
		return s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			tag, err := tx.Exec(ctx, `UPDATE basic_import_delivery SET state=$2,problem=$3 WHERE repository_id=$1 AND state=$4 AND destination=$5 AND local_commit=$6 AND remote_commit=$7 AND EXISTS(SELECT 1 FROM repository_imports WHERE repository_id=$1 AND state='ready' AND commit_id=$6)`, repo, next, problem, out.BasicPublication, out.BasicDestination, out.Commit, out.BasicRemote)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return setupChanged()
			}
			out.BasicPublication, out.BasicProblem = next, problem
			return nil
		})
	}
	if m.Action == "own_basic_merge" {
		if out.BasicPublication != "published" {
			return nil, setupChanged()
		}
		if err := change(ctx, "manual", ""); err != nil {
			return nil, err
		}
		return connect.NewResponse(out), nil
	}
	if m.Action != "merge_basic_github" || s.basicGitHub == nil {
		return nil, setupChanged()
	}
	if err := change(ctx, "merging", ""); err != nil {
		return nil, err
	}
	// A repeated decision after a disconnect reconciles the same pull and tip.
	address := "https://github.com/" + out.BasicDestination + ".git"
	pull := connections.PullRequest{Title: "Save basic Studio setup", Head: setupBranch, Base: out.BasicBranch, ExpectedBase: out.BasicBase}
	opened, err := s.basicGitHub.PrepareMergePull(ctx, "", address, pull, out.BasicRemote)
	commit, problem := opened.Commit, ""
	if err == nil && commit == "" && opened.Delivery.GetNumber() != 0 {
		merged, e := s.basicGitHub.MergeReviewPull(ctx, "", address, opened.Delivery.Number, pull, out.BasicRemote)
		commit, problem, err = merged.Commit, merged.Refusal, e
	}
	state := "published"
	if err == nil && objectName.MatchString(commit) {
		state = "merged"
	} else if problem == "" {
		problem = "Studio could not confirm the merge. Check GitHub and retry the same setup."
	}
	save, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := change(save, state, problem); err != nil {
		return nil, err
	}
	return connect.NewResponse(out), nil
}
