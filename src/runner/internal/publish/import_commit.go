package publish

import (
	"context"
	"errors"
	"slices"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

var (
	errImportHistory  = errors.New("The import history includes changes outside Studio setup and design assets. Review the branch before publishing.")
	errImportBase     = errors.New("The base commit of the import is not on GitHub. Push the base branch first.")
	errImportOccupied = errors.New("The remote import branch is already in use. Its contents were left unchanged.")
)

func (repo repository) isAncestor(ctx context.Context, commit, of string) bool {
	return repo.gitCommand(ctx, "merge-base", "--is-ancestor", commit, of).Run() == nil
}

// pushImportCommit publishes an import that the owner delivers with the button as one commit.
func (repo repository) pushImportCommit(ctx context.Context, target transfer, c *link.ImportCommit, tip string, credentials *link.GetPushTokenResponse, machine, key string) (*link.PushBranchResult, error) {
	if tip != c.VerifiedCommit || !repo.isAncestor(ctx, c.BaseCommit, tip) {
		return nil, errImportChanged
	}
	if _, ok := checkout.ImportHistory(c.BaseCommit, tip, func(args ...string) (string, error) { return repo.output(ctx, args...) }); !ok {
		return nil, errImportHistory
	}
	if err := repo.requireBase(ctx, target.remote, c); err != nil {
		return nil, err
	}
	target.onRemote = c.BaseCommit
	prior, err := target.fetch(ctx)
	if err != nil {
		return nil, err
	}
	if prior != "" && prior != c.PublishedCommit && !repo.isAncestor(ctx, prior, tip) && !repo.publishes(ctx, prior, c) &&
		!checkout.MergedImportTip(prior, c.BaseCommit, func(args ...string) (string, error) { return repo.output(ctx, args...) }) {
		return nil, errImportOccupied
	}
	return repo.publishCommitOf(ctx, target, c, prior, credentials, machine, key)
}

// requireBase confirms that the remote base branch holds the base commit. Without it the commits before
// the import, which the owner did not publish, would go along with the one commit.
func (repo repository) requireBase(ctx context.Context, from remote, c *link.ImportCommit) error {
	tip, err := transfer{remote: from, branch: "refs/heads/" + c.BaseBranch}.remoteTip(ctx)
	if err != nil {
		return err
	}
	if tip == "" {
		return errImportBase
	}
	if tip != c.BaseCommit {
		if err := from.fetchCommit(ctx, tip); err != nil {
			return errGit
		}
		if !repo.isAncestor(ctx, c.BaseCommit, tip) {
			return errImportBase
		}
	}
	return nil
}

// publishes recognizes a commit of this import whose publication the server did not learn of. Its
// parents are the base, the last publication, or the delivered import of an earlier project.
func (repo repository) publishes(ctx context.Context, id string, c *link.ImportCommit) bool {
	published, err := repo.readCommit(ctx, id)
	verified, verifiedErr := repo.readCommit(ctx, c.VerifiedCommit)
	return err == nil && verifiedErr == nil && published.tree == verified.tree && len(published.parents) > 0 &&
		strings.TrimSpace(string(published.message)) == c.Title &&
		!slices.ContainsFunc(published.parents, func(parent string) bool {
			return parent != c.BaseCommit && parent != c.PublishedCommit &&
				!checkout.MergedImportTip(parent, c.BaseCommit, func(args ...string) (string, error) { return repo.output(ctx, args...) })
		})
}

// publishCommitOf puts the tree of the verified commit into one commit on top of the remote branch,
// whose tip prior the caller accepted and fetched. The local branch keeps its own commits.
func (repo repository) publishCommitOf(ctx context.Context, target transfer, c *link.ImportCommit, prior string, credentials *link.GetPushTokenResponse, machine, key string) (*link.PushBranchResult, error) {
	verified, err := repo.readCommit(ctx, c.VerifiedCommit)
	if err != nil {
		return nil, err
	}
	parents := []string{c.BaseCommit}
	if prior != "" {
		last, err := repo.readCommit(ctx, prior)
		if err != nil {
			return nil, err
		}
		switch {
		case last.tree == verified.tree:
			return &link.PushBranchResult{RemoteCommit: prior}, nil
		case repo.isAncestor(ctx, prior, c.BaseCommit):
		case repo.isAncestor(ctx, c.BaseCommit, prior):
			parents = []string{prior}
		default:
			// GitHub merged the last publication without its commit.
			parents = []string{prior, c.BaseCommit}
		}
	}
	if !c.Author.GetSign() {
		key = ""
	}
	id, err := repo.makeImportCommit(ctx, c, verified, parents, key)
	if errors.Is(err, signing.ErrUnlock) {
		return nil, signingFailure(machine)
	}
	if err != nil {
		return nil, err
	}
	var result *link.PushBranchResult
	if key != "" && credentials.GetPushPath() != link.PushPath_PUSH_PATH_GITHUB_API {
		// The commit has the signature of the machine's key already.
		result, err = &link.PushBranchResult{RemoteCommit: id, Published: 1}, target.push(ctx, id, machine)
	} else {
		result, err = repo.pushTo(ctx, target, id, credentials, machine)
	}
	if err != nil {
		return nil, err
	}
	confirmed, err := target.remoteTip(ctx)
	if err != nil || confirmed != result.GetRemoteCommit() {
		return nil, errRemoteMoved
	}
	return result, nil
}

func (repo repository) makeImportCommit(ctx context.Context, c *link.ImportCommit, verified commit, parents []string, key string) (string, error) {
	_, date, ok := strings.Cut(verified.committer, "> ")
	seconds, _, _ := strings.Cut(date, " ")
	if !ok || seconds == "" {
		return "", errHistory
	}
	// One date makes a repeated attempt give the same commit.
	env := append(signing.IdentityEnvironment(repo.env, c.Author, key),
		"GIT_AUTHOR_DATE=@"+seconds+" +0000", "GIT_COMMITTER_DATE=@"+seconds+" +0000")
	path, remove, err := signing.MessageFile([]byte(c.Title + "\n"))
	if err != nil {
		return "", errGit
	}
	defer remove()
	args := []string{"commit-tree", verified.tree, "-F", path}
	if key != "" {
		args = append(args, "-S")
	}
	for _, parent := range parents {
		args = append(args, "-p", parent)
	}
	out, err := signing.Run(ctx, repo.git, repo.dir, env, args...)
	if errors.Is(err, signing.ErrUnlock) {
		return "", err
	}
	id := strings.TrimSpace(string(out))
	if err != nil || !objectID(id) {
		return "", errGit
	}
	return id, nil
}
