package publish

import (
	"context"
	"errors"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/signing"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func (repo repository) pushSigned(ctx context.Context, target transfer, tip, machine string) (*linkv1.PushBranchResult, error) {
	if _, err := target.fetch(ctx); err != nil {
		return nil, err
	}
	commits, err := repo.commitsToPublish(ctx, tip, target)
	if err != nil {
		return nil, err
	}
	copies, err := repo.published(ctx)
	if err != nil {
		return nil, err
	}
	for _, local := range commits {
		if _, published := copies.known[local]; published {
			continue
		}
		original, err := repo.readCommit(ctx, local)
		if err != nil {
			return nil, err
		}
		signed, err := repo.signCommit(ctx, original, copies.parents(original.parents))
		if errors.Is(err, signing.ErrUnlock) {
			return nil, signingFailure(machine)
		}
		if err != nil {
			return nil, err
		}
		copies.add(local, signed)
	}
	publishedTip := copies.mapped(tip)
	if target.publication != nil {
		target.publication.mappings = copies.new
	}
	if err := target.push(ctx, publishedTip, machine); err != nil {
		return nil, err
	}
	if len(copies.new) > 0 {
		if err := target.confirm(ctx, publishedTip); err != nil {
			return nil, err
		}
		if err := repo.savePublished(ctx, copies); err != nil {
			return nil, err
		}
	}
	return &linkv1.PushBranchResult{RemoteCommit: publishedTip, Published: uint32(len(copies.new))}, nil
}

func (repo repository) signCommit(ctx context.Context, original commit, parents []string) (string, error) {
	author, authorOK := commitIdentity("AUTHOR", original.author)
	committer, committerOK := commitIdentity("COMMITTER", original.committer)
	if !authorOK || !committerOK {
		return "", errHistory
	}
	env := append(append(append([]string(nil), repo.env...), author...), committer...)
	path, remove, err := signing.MessageFile(original.message)
	if err != nil {
		return "", errGit
	}
	defer remove()
	args := []string{"commit-tree", "-S", original.tree, "-F", path}
	for _, parent := range parents {
		args = append(args, "-p", parent)
	}
	out, err := signing.Run(ctx, repo.git, repo.dir, env, args...)
	if errors.Is(err, signing.ErrUnlock) {
		return "", err
	}
	signed := strings.TrimSpace(string(out))
	if err != nil || !objectID(signed) {
		return "", errGit
	}
	return signed, nil
}

func commitIdentity(prefix, value string) ([]string, bool) {
	nameAndEmail, date, ok := strings.Cut(value, "> ")
	name, email, found := strings.Cut(nameAndEmail, " <")
	if !ok || !found {
		return nil, false
	}
	return []string{
		"GIT_" + prefix + "_NAME=" + name,
		"GIT_" + prefix + "_EMAIL=" + email,
		"GIT_" + prefix + "_DATE=" + date,
	}, true
}
