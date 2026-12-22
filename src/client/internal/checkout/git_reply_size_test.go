package checkout

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestGitStatusTruncatesMergeConflicts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, prefix string
		count        int
	}{
		{name: "message limit", prefix: strings.Repeat("x", 240), count: 275},
		{name: "path count limit", prefix: "file", count: maxConflicted + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			paths := make([]string, tc.count)
			for i := range paths {
				paths[i] = fmt.Sprintf("%s-%03d", tc.prefix, i)
				write(t, filepath.Join(f.main, paths[i]), "main\n")
				write(t, filepath.Join(f.worktree, paths[i]), "lead\n")
			}
			for _, dir := range []string{f.main, f.worktree} {
				run(t, dir, "add", "-A")
				run(t, dir, "commit", "-qm", "Add files")
			}
			c := f.open(t, f.worktree)
			merged, err := c.MergeRef(t.Context(), &linkv1.GitMergeRef{Ref: "main"})
			if err != nil || merged.GetOutcome() != linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_CONFLICTS {
				t.Fatalf("merge outcome %v, error %v", merged.GetOutcome(), err)
			}
			if !fitsMessage(merged) {
				t.Errorf("merge reply size %d exceeds %d bytes", proto.Size(merged), messageLimit)
			}
			mergePaths := merged.GetConflicted()
			if len(mergePaths) == 0 || len(mergePaths) >= len(paths) || !slices.Equal(mergePaths, paths[:len(mergePaths)]) {
				t.Errorf("merge returned %d conflicts, want a nonempty prefix of %d paths", len(mergePaths), len(paths))
			}
			if tc.count > maxConflicted && len(mergePaths) != maxConflicted {
				t.Errorf("merge returned %d conflicts, want %d", len(mergePaths), maxConflicted)
			}
			if remaining := (&linkv1.GitMergeState{FromRef: "main", Conflicted: paths}); tc.count < maxConflicted && fitsMessage(remaining) {
				t.Fatal("the conflict list alone must exceed the message limit")
			}
			reply, err := c.Status(t.Context(), &linkv1.GitStatus{ParentRef: proto.String("main")})
			if err != nil {
				t.Fatal(err)
			}
			if !reply.GetTruncated() || !fitsMessage(reply) {
				t.Errorf("truncated %t, reply size %d", reply.GetTruncated(), proto.Size(reply))
			}
			if reply.GetBranch() != "lead" || reply.GetHead() != run(t, f.worktree, "rev-parse", "HEAD") ||
				reply.GetAhead() != 1 || reply.GetBehind() != 1 || reply.GetMerge().GetFromRef() != "main" {
				t.Errorf("status lost branch, head, distance, or merge source")
			}
			got := reply.GetMerge().GetConflicted()
			if len(got) == 0 || len(got) >= len(paths) || !slices.Equal(got, paths[:len(got)]) {
				t.Errorf("got %d conflicts, want a nonempty prefix of %d paths", len(got), len(paths))
			}
			if tc.count > maxConflicted && len(got) != maxConflicted {
				t.Errorf("got %d conflicts, want %d", len(got), maxConflicted)
			}
			if len(reply.GetChanges()) == 0 || reply.GetChanges()[0].GetPath() != paths[0] {
				t.Error("status lost the first change")
			}
		})
	}
}

func TestGitHistoryRefusesOversizedLogRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	// A single subject fills the scanner buffer before parseCommit can shorten it.
	message := filepath.Join(t.TempDir(), "message")
	write(t, message, strings.Repeat("x", 1<<20))
	run(t, f.worktree, "commit", "--allow-empty", "-qF", message)
	run(t, f.worktree, "commit", "--allow-empty", "-qm", "Newer commit")
	head := run(t, f.worktree, "rev-parse", "HEAD")

	for _, after := range []*string{nil, &head} {
		request := &linkv1.GitLog{Limit: maxLogPage, After: after}
		page, err := c.Log(t.Context(), request)
		if page != nil || kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
			t.Errorf("after %q, got %d commits with more=%t and error %v, want no page and TOO_LARGE",
				request.GetAfter(), len(page.GetCommits()), page.GetMore(), err)
		}
	}
}

func TestGitHistoryRefusesOversizedCommitMetadata(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	parent := run(t, f.worktree, "rev-parse", "HEAD")
	tree := run(t, f.worktree, "rev-parse", "HEAD^{tree}")
	// Write a commit directly so the test can create a parent list larger than a reply.
	commit := "tree " + tree + "\n" + strings.Repeat("parent "+parent+"\n", messageLimit/len(parent)+1) +
		"author Owner <owner@example.com> 1700000000 +0000\ncommitter Owner <owner@example.com> 1700000000 +0000\n\nMany parents\n"
	out, err := gitOutput(t.Context(), c.git, c.Path, []byte(commit), "hash-object", "-t", "commit", "-w", "--stdin")
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.TrimSpace(string(out))
	run(t, f.worktree, "update-ref", "HEAD", hash)
	run(t, f.worktree, "commit", "--allow-empty", "-qm", "Newer commit")
	head := run(t, f.worktree, "rev-parse", "HEAD")

	page, err := c.Log(t.Context(), &linkv1.GitLog{Limit: maxLogPage})
	if err != nil || len(page.GetCommits()) != 1 || page.GetCommits()[0].GetHash() != head || !page.GetMore() || !fitsMessage(page) {
		t.Fatalf("log returned %d commits with more=%t and error %v", len(page.GetCommits()), page.GetMore(), err)
	}
	if page, err := c.Log(t.Context(), &linkv1.GitLog{Limit: maxLogPage, After: proto.String(head)}); page != nil || kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
		t.Errorf("oversized history entry returned %d commits with error %v", len(page.GetCommits()), err)
	}
	if detail, err := c.ShowCommit(t.Context(), &linkv1.GitShowCommit{Commit: hash}); detail != nil || kindOf(err) != linkv1.CallErrorKind_CALL_ERROR_KIND_TOO_LARGE {
		t.Errorf("oversized commit returned a reply=%t with error %v", detail != nil, err)
	}
}
