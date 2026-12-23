package publish

import (
	"context"
	"errors"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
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
	_, ok := checkout.ImportHistory(base, v.VerifiedCommit, func(args ...string) (string, error) {
		return repo.output(ctx, args...)
	})
	if !ok {
		return nil, errors.New("The import history includes changes outside Studio setup and design assets. Review the branch before publishing.")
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
	if prior != "" && prior != v.PreviousBasic && (!checkout.MergedImportTip(prior, base, func(args ...string) (string, error) {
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
