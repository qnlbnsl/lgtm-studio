package publish

import (
	"context"
	"errors"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/checkout"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
)

var errImportChanged = errors.New("The verified import, GitHub destination or base changed. Keep the work local and verify it again.")

// Select the concrete push address once. Even machine credentials must match
// the displayed repository. Never authorize a push by remote name alone.
func (repo repository) pushVerifiedImport(ctx context.Context, v *link.VerifiedImportPush, tip string, credentials *link.GetPushTokenResponse, machine string) (*link.PushBranchResult, error) {
	if tip != v.VerifiedCommit || credentials.GetRepository() != "" && !strings.EqualFold(credentials.GetRepository(), v.Repository) {
		return nil, errImportChanged
	}
	address, err := repo.output(ctx, "remote", "get-url", "--push", "--all", "origin")
	if err != nil || importdestination.Repository(address) != v.Repository {
		return nil, errImportChanged
	}
	fetch, err := repo.output(ctx, "remote", "get-url", "--all", "origin")
	if err != nil || importdestination.Repository(fetch) != v.Repository {
		return nil, errImportChanged
	}
	expanded, err := repo.output(ctx, "ls-remote", "--get-url", "--", address)
	if err != nil || expanded != address {
		return nil, errImportChanged
	}
	remote, err := repo.remoteAt(ctx, address, credentials)
	if err != nil {
		return nil, err
	}
	return repo.publishImport(ctx, remote, v, credentials, machine)
}

func (repo repository) publishImport(ctx context.Context, destination remote, v *link.VerifiedImportPush, credentials *link.GetPushTokenResponse, machine string) (*link.PushBranchResult, error) {
	target := transfer{remote: destination, branch: "refs/heads/" + v.BaseBranch}
	base, err := target.remoteTip(ctx)
	if err != nil || base != v.BaseCommit {
		return nil, errImportChanged
	}
	if _, err = repo.output(ctx, "--no-replace-objects", "merge-base", "--is-ancestor", base, v.VerifiedCommit); err != nil {
		return nil, errImportChanged
	}
	// Include intermediate commits. A later revert cannot hide unrelated
	// files from the history that Git would publish.
	changes, err := repo.output(ctx, "--no-replace-objects", "log", "--format=", "-m", "--name-only", "--no-renames", "-z", base+".."+v.VerifiedCommit, "--")
	if err != nil || !importPaths(changes) {
		return nil, errors.New("The import history includes changes outside Studio setup and design assets. Review the branch before publishing.")
	}
	if v.BasicOnly {
		want, err := checkout.BasicSetupJSON(base)
		if err != nil {
			return nil, err
		}
		data, err := repo.output(ctx, "--no-replace-objects", "cat-file", "blob", v.VerifiedCommit+":.lgtm/studio.json")
		if err != nil || data != want {
			return nil, errImportChanged
		}
		parents, err := repo.output(ctx, "--no-replace-objects", "rev-list", "--parents", "-1", v.VerifiedCommit)
		if err != nil || parents != v.VerifiedCommit+" "+base || changes != ".lgtm/studio.json\x00" {
			return nil, errImportChanged
		}
		diff, err := repo.output(ctx, "--no-replace-objects", "diff-tree", "--no-commit-id", "--raw", "-r", "--no-renames", "-z", base, v.VerifiedCommit)
		if err != nil || !strings.HasPrefix(diff, ":000000 100644 ") || !strings.HasSuffix(diff, " A\x00.lgtm/studio.json\x00") {
			return nil, errImportChanged
		}
	}
	target.branch = "refs/heads/" + importdestination.Branch
	target.tracking = "refs/remotes/origin/" + importdestination.Branch
	prior, err := target.remoteTip(ctx)
	if err != nil {
		return nil, err
	}
	if prior == v.VerifiedCommit {
		return &link.PushBranchResult{RemoteCommit: prior}, nil
	}
	if prior != "" && prior != v.PreviousBasic && (v.BasicOnly || !checkout.MergedImportTip(prior, base, func(args ...string) (string, error) {
		return repo.output(ctx, append([]string{"--no-replace-objects"}, args...)...)
	})) {
		return nil, errors.New("The remote import branch is already in use. Its contents were left unchanged.")
	}
	result, err := repo.pushTo(ctx, target, v.VerifiedCommit, credentials, machine)
	if err != nil {
		return nil, err
	}
	confirmed, err := target.remoteTip(ctx)
	if err != nil || confirmed != result.GetRemoteCommit() {
		return nil, errRemoteMoved
	}
	return result, nil
}

func importPaths(changes string) bool {
	setup := false
	for p := range strings.SplitSeq(changes, "\x00") {
		switch {
		case p == "":
		case p == ".lgtm/studio.json":
			setup = true
		case p == ".lgtm/repository.md", p == ".lgtm/tests.json", strings.HasPrefix(p, "design/"), strings.HasPrefix(p, "src/frontend/mockups/"), strings.HasPrefix(p, "docs/import/"):
		default:
			return false
		}
	}
	return setup
}
