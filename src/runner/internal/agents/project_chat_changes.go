package agents

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// checkoutTurn holds the checkout of an agent as it was before its turn. Studio counts only a real
// change of a file or of the commit as work, and a harness names no file that a command changed. The
// comparison covers file metadata for the duration of the turn, including files that were already
// dirty. A concurrent edit of another agent in the same checkout can appear in it.
type checkoutTurn struct {
	checkout *folders.Reserved
	git      string
	commit   string
	before   map[string]chatFile
	// paths is true for a project chat, which shares its worktree with the lead. Its report also
	// names the changed files for the lead.
	paths bool
}

type chatFile struct {
	mode     os.FileMode
	size     int64
	modified int64
}

func (r *Runner) beginCheckoutTurn(ctx context.Context, l *lead) *checkoutTurn {
	r.mu.Lock()
	paths, checkout := l.toolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT, l.checkout
	r.mu.Unlock()
	// A keeper gets the path of Git from its runner, because its own environment may name none.
	git := r.opts.git
	if git == "" {
		git = worktreeGit()
	}
	if checkout == nil || git == "" {
		if !paths {
			return nil
		}
		return &checkoutTurn{paths: true}
	}
	turn := &checkoutTurn{checkout: checkout, git: git, paths: paths}
	turn.commit, turn.before = turn.read(ctx)
	return turn
}

// read returns the commit of the checkout and its files. The files are nil when they are unknown.
func (turn *checkoutTurn) read(ctx context.Context) (string, map[string]chatFile) {
	if turn.checkout == nil {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	// The commit comes first, because the files of a large repository can take the whole time.
	commit, err := worktreeGitOutput(ctx, turn.git, turn.checkout.Path, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		commit = ""
	}
	files := checkoutFiles(ctx, turn.git, turn.checkout)
	if !acpDirectoryMatches(turn.checkout.Dir) {
		return "", nil
	}
	return commit, files
}

// Ask Git for tracked and non-ignored paths without touching its index. Large or
// unavailable checkouts produce an incomplete notice, never a failed turn.
func checkoutFiles(ctx context.Context, git string, checkout *folders.Reserved) map[string]chatFile {
	if !acpDirectoryMatches(checkout.Dir) {
		return nil
	}
	root, err := os.OpenRoot(checkout.Path)
	if err != nil {
		return nil
	}
	defer root.Close()
	paths, err := worktreeGitOutputLimit(ctx, git, checkout.Path, 8<<20,
		"ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil || !acpDirectoryMatches(checkout.Dir) {
		return nil
	}
	files := make(map[string]chatFile)
	for name := range strings.SplitSeq(paths, "\x00") {
		if name == "" {
			continue
		}
		if ctx.Err() != nil || len(files) >= 100_000 {
			return nil
		}
		info, err := root.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil
		}
		if !info.IsDir() {
			files[name] = chatFile{mode: info.Mode(), size: info.Size(), modified: info.ModTime().UnixNano()}
		}
	}
	return files
}

func (turn *checkoutTurn) report(ctx context.Context, filter OutputFilter, ended *linkv1.TurnEnded) {
	if turn == nil {
		return
	}
	// The runner retains the last turn until the next prompt, which can be hours later.
	before := turn.before
	turn.before = nil
	commit, after := turn.read(ctx)
	ended.CheckoutChanged = commit != "" && turn.commit != "" && commit != turn.commit
	if before == nil || after == nil {
		ended.ProjectChatChangesIncomplete = turn.paths
		return
	}
	var paths []string
	for name, file := range after {
		if previous, found := before[name]; !found || previous != file {
			paths = append(paths, name)
		}
	}
	for name := range before {
		if _, found := after[name]; !found {
			paths = append(paths, name)
		}
	}
	ended.CheckoutChanged = ended.CheckoutChanged || len(paths) > 0
	if !turn.paths {
		return
	}
	slices.Sort(paths)
	total := 0
	for _, name := range paths {
		if len(ended.ProjectChatChangedPaths) >= 256 || total+len(name) > 8192 {
			ended.ProjectChatChangesIncomplete = true
			break
		}
		if len(name) > 4096 || !utf8.ValidString(name) || filter.SafeKey == nil || !filter.SafeKey(name) {
			ended.ProjectChatChangesIncomplete = true
			continue
		}
		total += len(name)
		ended.ProjectChatChangedPaths = append(ended.ProjectChatChangedPaths, name)
	}
}
