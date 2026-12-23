package checkout

import (
	"context"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
)

// A local delivery is a fast-forward to an exact verified object. Do not
// switch branches, stash files, follow a moving source ref or invoke hooks.
func (c *Checkout) advanceLocalImport(ctx context.Context, req *link.CommitSetup) (*link.GitCommitReply, error) {
	base, tip := req.LocalTargetBranch, req.LocalImportCommit
	if !c.ReadOnly || base == "" || importdestination.IsLocalBranch(base) || !importdestination.IsLocalBranch(req.ImportBranch) || !validObjectName(req.Head) || !validObjectName(tip) ||
		tip == req.Head || req.Identity != nil || req.Summary != "" || req.Design != "" || len(req.Screens) > 0 {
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
	source, ok := c.resolveCommit(ctx, "refs/heads/"+req.ImportBranch)
	if !ok || !inv.LocalImportDelivery || inv.Branch != base || source != tip || inv.Head != req.Head && inv.Head != tip {
		return nil, changed()
	}
	setup := &web.RepositoryInventory{Head: tip}
	c.readSetup(ctx, setup)
	if setup.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID {
		return nil, changed()
	}
	if _, ok := ImportHistory(req.Head, tip, func(args ...string) (string, error) {
		b, err := c.gitRead(ctx, args...)
		return string(b), err
	}); !ok {
		return nil, refuse(link.CallErrorKind_CALL_ERROR_KIND_CHANGED, "The import history includes changes outside Studio setup and design assets. Review the branch before delivery.")
	}
	if inv.Head != tip {
		if inv.Changed {
			return nil, changed()
		}
		if _, err := c.gitRead(ctx, "--no-replace-objects", "merge-base", "--is-ancestor", req.Head, tip); err != nil {
			return nil, changed()
		}
		if _, err := c.gitRead(ctx, "--no-replace-objects", "merge", "--ff-only", "--no-edit", "--no-autostash", "--no-overwrite-ignore", tip); err != nil {
			return nil, changed()
		}
	}
	after, err := c.SetupInventory(ctx)
	if err != nil || after.Head != tip || after.Branch != base || !after.LocalImportDelivery || after.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID {
		return nil, changed()
	}
	return &link.GitCommitReply{Commit: tip}, nil
}

// ImportHistory checks every commit that local or remote delivery would
// publish, including changes later reverted. It also returns the
// exact path list, without trimming any bytes from file names.
func ImportHistory(base, tip string, read func(...string) (string, error)) (string, bool) {
	if !validObjectName(base) || !validObjectName(tip) {
		return "", false
	}
	// A refresh merge inherits the owner's changes from its second parent.
	// Inspect ordinary commits (including reverted edits), merge resolutions
	// that differ from all parents, and the complete result against the base.
	changes, err := read("--no-replace-objects", "log", "--format=", "--diff-merges=combined", "--name-only", "--no-renames", "-z", base+".."+tip, "--")
	if err != nil {
		return "", false
	}
	result, err := read("--no-replace-objects", "diff", "--no-ext-diff", "--no-textconv", "--name-only", "--no-renames", "-z", base, tip, "--")
	if err != nil {
		return "", false
	}
	changes += result
	setup := false
	for p := range strings.SplitSeq(changes, "\x00") {
		switch {
		case p == "":
		case p == ".lgtm/studio.json":
			setup = true
		case p == ".lgtm/repository.md", p == ".lgtm/tests.json", strings.HasPrefix(p, "design/"), strings.HasPrefix(p, "src/frontend/mockups/"), strings.HasPrefix(p, "docs/import/"):
		default:
			return "", false
		}
	}
	return changes, setup
}
