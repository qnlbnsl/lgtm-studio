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

// A project chat shares its worktree. Compare file metadata only for the duration
// of its turn, including files that were already dirty. A concurrent edit can
// appear in the result, so the notice describes the time of the changes.
type projectChatTurn struct {
	checkout *folders.Reserved
	before   map[string]chatFile
}

type chatFile struct {
	mode     os.FileMode
	size     int64
	modified int64
}

func (r *Runner) beginProjectChatTurn(ctx context.Context, l *lead) *projectChatTurn {
	r.mu.Lock()
	project, checkout := l.toolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT, l.checkout
	r.mu.Unlock()
	if !project {
		return nil
	}
	return &projectChatTurn{checkout: checkout, before: projectChatFiles(ctx, checkout)}
}

// Ask Git for tracked and non-ignored paths without touching its index. Large or
// unavailable checkouts produce an incomplete notice, never a failed turn.
func projectChatFiles(ctx context.Context, checkout *folders.Reserved) map[string]chatFile {
	if checkout == nil || !acpDirectoryMatches(checkout.Dir) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	root, err := os.OpenRoot(checkout.Path)
	if err != nil {
		return nil
	}
	defer root.Close()
	paths, err := worktreeGitOutputLimit(ctx, worktreeGit(), checkout.Path, 8<<20,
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

func (turn *projectChatTurn) report(ctx context.Context, filter OutputFilter, ended *linkv1.TurnEnded) {
	if turn == nil {
		return
	}
	// The runner retains the last turn until the next prompt, which can be hours later.
	before := turn.before
	turn.before = nil
	if before == nil {
		ended.ProjectChatChangesIncomplete = true
		return
	}
	after := projectChatFiles(ctx, turn.checkout)
	if after == nil {
		ended.ProjectChatChangesIncomplete = true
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
