package checkout

import (
	"context"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// A local delivery is a fast-forward to an exact verified object. Do not
// switch branches, stash files, follow a moving source ref or invoke hooks.
func (c *Checkout) advanceLocalImport(ctx context.Context, req *link.CommitSetup) (*link.GitCommitReply, error) {
	base, tip := req.LocalTargetBranch, req.LocalImportCommit
	if !c.ReadOnly || base == "" || base == importBranch || req.ImportBranch != importBranch || !validObjectName(req.Head) || !validObjectName(tip) ||
		tip == req.Head || req.BasicBaseBranch != "" || req.Identity != nil || req.Summary != "" || req.Design != "" || len(req.Screens) > 0 {
		return nil, readOnly()
	}
	release, ok := c.BeginGitRemote()
	if !ok {
		return nil, gitFailed()
	}
	defer release()
	changed := func() error {
		return refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "Local delivery needs the original clean base branch, no Git remote and the verified import commit.")
	}
	inv, err := c.SetupInventory(ctx)
	if err != nil {
		return nil, err
	}
	if !inv.LocalImportDelivery || inv.Branch != base || inv.ImportTip != tip || inv.Head != req.Head && inv.Head != tip {
		return nil, changed()
	}
	setup := &web.RepositoryInventory{Head: tip}
	c.readSetup(ctx, setup)
	if setup.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID || setup.BasicSetup != req.BasicOnly || req.BasicOnly && !c.SetupCommit(ctx, tip, req.Head) {
		return nil, changed()
	}
	if inv.Head != tip {
		if inv.Changed {
			return nil, changed()
		}
		if _, err := c.gitRead(ctx, "merge-base", "--is-ancestor", req.Head, tip); err != nil {
			return nil, changed()
		}
		if _, err := c.gitRead(ctx, "merge", "--ff-only", "--no-edit", "--no-autostash", "--no-overwrite-ignore", tip); err != nil {
			return nil, changed()
		}
	}
	after, err := c.SetupInventory(ctx)
	if err != nil || after.Head != tip || after.Branch != base || !after.LocalImportDelivery || after.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID {
		return nil, changed()
	}
	return &link.GitCommitReply{Commit: tip}, nil
}
