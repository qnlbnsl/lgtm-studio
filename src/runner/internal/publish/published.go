package publish

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
)

const publishedPrefix = "refs/lgtm/published/"

var errHistory = errors.New("Git could not read the commits to publish.")

type commit struct {
	tree, author, committer string
	parents                 []string
	message                 []byte
}

func objectID(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	for _, digit := range id {
		if !(digit >= '0' && digit <= '9' || digit >= 'a' && digit <= 'f') {
			return false
		}
	}
	return true
}

func (repo repository) readCommit(ctx context.Context, id string) (commit, error) {
	out, err := repo.gitCommand(ctx, "cat-file", "commit", id).Output()
	headers, message, ok := bytes.Cut(out, []byte("\n\n"))
	if err != nil || !ok {
		return commit{}, errHistory
	}
	result := commit{message: message, parents: []string{}}
	for line := range strings.SplitSeq(string(headers), "\n") {
		key, value, _ := strings.Cut(line, " ")
		switch key {
		case "tree":
			result.tree = value
		case "parent":
			if !objectID(value) {
				return commit{}, errHistory
			}
			result.parents = append(result.parents, value)
		case "author":
			result.author = value
		case "committer":
			result.committer = value
		}
	}
	if !objectID(result.tree) {
		return commit{}, errHistory
	}
	return result, nil
}

func (repo repository) commitsToPublish(ctx context.Context, tip string, target transfer) ([]string, error) {
	remote := "origin"
	if target.publication != nil {
		remote = target.publication.upstream.Remote
	}
	args := []string{"rev-list", "--reverse", "--topo-order", tip, "--not", "--remotes=" + remote}
	if target.onRemote != "" {
		args = append(args, target.onRemote)
	}
	out, err := repo.output(ctx, args...)
	if err != nil {
		return nil, errHistory
	}
	ids := strings.Fields(out)
	for _, id := range ids {
		if !objectID(id) {
			return nil, errHistory
		}
	}
	return ids, nil
}

type copies struct {
	known map[string]string
	new   map[string]string
}

func (repo repository) published(ctx context.Context) (copies, error) {
	out, err := repo.output(ctx, "for-each-ref", "--format=%(refname) %(objectname)", publishedPrefix)
	if err != nil {
		return copies{}, errHistory
	}
	result := copies{known: make(map[string]string), new: make(map[string]string)}
	for line := range strings.SplitSeq(out, "\n") {
		ref, id, _ := strings.Cut(line, " ")
		local, ok := strings.CutPrefix(ref, publishedPrefix)
		if ok && objectID(local) && objectID(id) {
			result.known[local] = id
		}
	}
	return result, nil
}

func (c copies) mapped(id string) string {
	if mapped, ok := c.known[id]; ok {
		return mapped
	}
	return id
}

func (c copies) parents(original []string) []string {
	parents := make([]string, 0, len(original))
	for _, id := range original {
		mapped := c.mapped(id)
		if !slices.Contains(parents, mapped) {
			parents = append(parents, mapped)
		}
	}
	return parents
}

func (c copies) add(local, published string) {
	c.known[local] = published
	c.new[local] = published
}

func (repo repository) savePublished(ctx context.Context, copies copies) error {
	if len(copies.new) == 0 {
		return nil
	}
	var updates strings.Builder
	for local, published := range copies.new {
		updates.WriteString("update " + publishedPrefix + local + " " + published + "\n")
	}
	cmd := repo.gitCommand(ctx, "update-ref", "--stdin")
	cmd.Stdin = strings.NewReader(updates.String())
	if err := cmd.Run(); err != nil {
		return errors.New("Git could not record the published commits.")
	}
	return nil
}

func (target transfer) confirm(ctx context.Context, tip string) error {
	fetched, err := target.fetch(ctx)
	if err != nil || fetched == "" {
		return errGit
	}
	if fetched == tip {
		return nil
	}
	err = target.repo.gitCommand(ctx, "merge-base", "--is-ancestor", tip, fetched).Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return target.moved()
	}
	if err != nil {
		return errGit
	}
	return nil
}
