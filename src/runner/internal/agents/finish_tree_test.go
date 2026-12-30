package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// TestFinishTreeOnlyForTheHead is issue 1173: the runner names the tree of a finish's commit only
// when the commit is the head of the worker's checkout. A commit that the checkout holds but that
// is not its head gets no tree, so the server's gate refuses the finish, even when that older tree
// passed its tests.
func TestFinishTreeOnlyForTheHead(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = root
		cmd.Env = []string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + root, "XDG_CONFIG_HOME=" + root, "GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_SYSTEM=" + os.DevNull,
			"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
			"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		}
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("the fixture Git command %q failed: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name string) string {
		t.Helper()
		if os.WriteFile(filepath.Join(root, name), []byte(name+"\n"), 0o600) != nil {
			t.Fatal("could not write the fixture file")
		}
		git("add", "--all")
		git("commit", "--quiet", "--no-gpg-sign", "-m", name)
		return git("rev-parse", "HEAD")
	}
	git("init", "--quiet", "--template=", "--initial-branch=main")
	tested := commit("tested.txt")
	git("branch", "delivery")

	checkOmitted := func(file string, clean bool) {
		t.Helper()
		req := &linkv1.FinishTaskRequest{Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE}
		if err := observeFinish(t.Context(), root, toolScope{testBaseBranch: "delivery"}, req); err != nil || strings.Join(req.FilesChanged, ",") != file || req.TreeId != nil || req.BaseCommit != "" {
			t.Fatalf("Observed %v, wanted %q, err=%v", req, file, err)
		}
		// The head is the record of the work only when the checkout holds nothing else.
		if clean && req.GetHeadCommit() != git("rev-parse", "HEAD") || !clean && req.HeadCommit != nil || req.GetUncommittedChanges() == clean {
			t.Fatalf("Observed the head %q and uncommitted changes %t in a checkout that is clean: %t.", req.GetHeadCommit(), req.GetUncommittedChanges(), clean)
		}
	}
	checkOmitted("", true)
	if err := os.WriteFile(filepath.Join(root, "later.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	checkOmitted("later.txt", false)
	head := commit("later.txt")
	checkOmitted("later.txt", true)
	git("rm", "--quiet", "later.txt")
	checkOmitted("later.txt", false)
	git("restore", "--source=HEAD", "--staged", "--worktree", "--", "later.txt")

	if tree := finishTree(t.Context(), root, head); tree == nil || *tree != git("rev-parse", head+"^{tree}") {
		t.Fatalf("the head's finish named the tree %v, want the head's tree", tree)
	}
	if tree := finishTree(t.Context(), root, tested); tree != nil {
		t.Fatalf("a commit below the head named the tree %s; only the head of the checkout names one", *tree)
	}
	for _, name := range []string{"later.txt", "new.go"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("untested"), 0600); err != nil {
			t.Fatal(err)
		}
		if finishTree(t.Context(), root, head) != nil {
			t.Fatalf("An untested edit to %q reused the previous result.", name)
		}
		git("add", "--", name)
		if finishTree(t.Context(), root, head) != nil {
			t.Fatalf("A staged edit to %q reused the previous result.", name)
		}
		git("restore", "--staged", "--", name)
		if name == "new.go" {
			if err := os.Remove(filepath.Join(root, name)); err != nil {
				t.Fatal(err)
			}
		} else {
			git("restore", "--", name)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".git", "lgtm-test-base"), []byte(head), 0600); err != nil {
		t.Fatal(err)
	}
	checkOmitted("later.txt", true)
	req := &linkv1.FinishTaskRequest{Commit: &head, BaseCommit: head}
	if err := observeFinish(t.Context(), root, toolScope{testBaseBranch: "delivery"}, req); err != nil || req.BaseCommit != tested {
		t.Fatalf("finish trusted an altered worktree marker: %v %v", req, err)
	}
	git("checkout", "--quiet", "--detach", tested)
	if tree := finishTree(t.Context(), root, tested); tree == nil {
		t.Fatal("the commit that the checkout holds as its detached head named no tree")
	}
	if tree := finishTree(t.Context(), root, head); tree != nil {
		t.Fatalf("a commit that is no longer the head named the tree %s", *tree)
	}
	// The runner names the head itself, whatever the agent sent, and names none that it cannot read.
	forged := &linkv1.FinishTaskRequest{Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Commit: &tested, HeadCommit: &head, UncommittedChanges: true}
	if err := observeFinish(t.Context(), root, toolScope{testBaseBranch: "delivery"}, forged); err != nil || forged.GetHeadCommit() != tested || forged.UncommittedChanges {
		t.Fatalf("The finish named the head %q (%v), want %q.", forged.GetHeadCommit(), err, tested)
	}
	if err := observeFinish(t.Context(), "", toolScope{testBaseBranch: "delivery"}, forged); err != nil || forged.HeadCommit != nil {
		t.Fatalf("A finish without a checkout named the head %q (%v).", forged.GetHeadCommit(), err)
	}
	// A lead's question for a reviewer names the head too, with uncommitted files or without.
	if err := os.WriteFile(filepath.Join(root, "untracked.go"), []byte("package x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ask := &linkv1.AskOwnerRequest{SameVendorReview: true, HeadCommit: &head}
	if observeReviewAsk(t.Context(), root, ask); ask.GetHeadCommit() != tested {
		t.Fatalf("The question for a reviewer named the head %q, want %q.", ask.GetHeadCommit(), tested)
	}
	if err := os.Remove(filepath.Join(root, "untracked.go")); err != nil {
		t.Fatal(err)
	}
	ask.SameVendorReview = false
	if observeReviewAsk(t.Context(), root, ask); ask.HeadCommit != nil {
		t.Fatalf("Another question named the head %q.", ask.GetHeadCommit())
	}
	// A status that cannot be read is unknown: the runner names no head and claims no changes.
	index := filepath.Join(root, ".git", "index")
	saved, err := os.ReadFile(index)
	if err != nil || os.WriteFile(index, []byte("broken"), 0o600) != nil {
		t.Fatal("could not break the index of the fixture")
	}
	if commit, uncommitted := finishHead(t.Context(), root); commit != nil || uncommitted {
		t.Fatalf("An unreadable checkout gave the head %v and uncommitted changes %t.", commit, uncommitted)
	}
	if err := observeFinish(t.Context(), root, toolScope{testBaseBranch: "delivery"}, &linkv1.FinishTaskRequest{Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE}); err != errFinishCheckout {
		t.Fatalf("The finish in an unreadable checkout gave %v, want %v.", err, errFinishCheckout)
	}
	if os.WriteFile(index, saved, 0o600) != nil {
		t.Fatal("could not repair the index of the fixture")
	}
	if tree := finishTree(t.Context(), root, ""); tree != nil {
		t.Fatal("a finish without a commit named a tree")
	}
}

// Delivery history is evidence for tests. It does not tell us which edits
// the reviewer made after receiving the builder's commit.
func TestReviewerFinishesWithoutCommit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := worktreeGitOutput(t.Context(), findWorktreeGit(), root, append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	git("init", "--quiet", "--template=", "--initial-branch=delivery")
	git("commit", "--quiet", "--allow-empty", "-m", "start")
	git("checkout", "-q", "-b", "review")
	write := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("builder")
	git("add", "builder")
	git("commit", "-q", "-m", "submitted")
	submitted := git("rev-parse", "HEAD")
	check := func(target, point, want string) {
		t.Helper()
		scope := startToolScope(&linkv1.StartAgent{WorktreeStartPoint: &point, TestBaseBranch: target})
		req := &linkv1.FinishTaskRequest{Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE}
		if err := observeFinish(t.Context(), root, scope, req); err != nil || strings.Join(req.FilesChanged, ",") != want {
			t.Fatalf("review against %s: files %v, want %q, error %v", target, req.FilesChanged, want, err)
		}
	}
	check("delivery", submitted, "")
	check("delivery", "", "builder")
	// Naming a commit still requires evidence from the delivery branch.
	scope := startToolScope(&linkv1.StartAgent{WorktreeStartPoint: &submitted, TestBaseBranch: "delivery"})
	req := &linkv1.FinishTaskRequest{Commit: &submitted}
	if err := observeFinish(t.Context(), root, scope, req); err != nil || req.BaseCommit != git("rev-parse", "delivery") {
		t.Fatalf("review start changed the base for tests: %v, %v", req, err)
	}
	check("missing", submitted, "")
	git("branch", "submitted", submitted)
	check("missing", "submitted", "")
	write("reviewer")
	check("delivery", submitted, "reviewer")
	git("add", "reviewer")
	git("commit", "-q", "-m", "review edit")
	check("delivery", submitted, "reviewer")

	// Two independent merges of the same parents have two merge bases.
	a := git("rev-parse", "HEAD")
	b := git("commit-tree", "HEAD^{tree}", "-p", submitted, "-m", "other")
	left := git("commit-tree", "HEAD^{tree}", "-p", a, "-p", b, "-m", "left")
	right := git("commit-tree", "HEAD^{tree}", "-p", b, "-p", a, "-m", "right")
	git("branch", "ambiguous", right)
	git("checkout", "--detach", "-q", left)
	if len(strings.Fields(git("merge-base", "--all", left, right))) != 2 {
		t.Fatal("expected two merge bases")
	}
	check("ambiguous", left, "")
	check("ambiguous", submitted, "reviewer")
}

// A keeper has no Git and sends what the agent said. The runner reads the checkout itself, so neither
// a missing nor an invented observation reaches the server.
func TestFinishOfAKeeperWithoutGit(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := worktreeGitOutput(t.Context(), findWorktreeGit(), root, append([]string{
			"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgSign=false"}, args...)...)
		if err != nil {
			t.Fatalf("the fixture Git command %q failed: %v", args, err)
		}
		return out
	}
	git("init", "--quiet", "--template=", "--initial-branch=main")
	git("commit", "--quiet", "--allow-empty", "-m", "Start")
	head := git("rev-parse", "HEAD")
	var received *linkv1.FinishTaskRequest
	r, l, link, keeperSide := keeperToolClient(t, t.Context(), &fakeTools{call: func(_ context.Context, request *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		received = request.GetFinishTask()
		return toolsRefusal(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, errToolsNoLink), nil
	}})
	l.checkout = &folders.Reserved{Path: root}
	finish := func(sent *linkv1.FinishTaskRequest) *linkv1.FinishTaskRequest {
		t.Helper()
		received = nil
		id := newToolCallID()
		link.mu.Lock()
		link.tools++
		link.mu.Unlock()
		go r.answerKeeperTool(l, link, &keeperv1.ToolCall{CallId: id, Request: &linkv1.CallToolRequest{
			CallId: id, Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: sent}}})
		if frame, err := readFrameWithin(t, keeperSide, 5*time.Second); err != nil || frame.GetToolAnswer() == nil || received == nil {
			t.Fatalf("The finish of the keeper did not reach the server: %v.", err)
		}
		return received
	}
	complete := linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE
	if got := finish(&linkv1.FinishTaskRequest{Outcome: complete, UncommittedChanges: true}); got.GetHeadCommit() != head || got.UncommittedChanges {
		t.Fatalf("The clean checkout gave %v, want the head %s.", got, head)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := finish(&linkv1.FinishTaskRequest{Outcome: complete, HeadCommit: &head}); got.HeadCommit != nil || !got.UncommittedChanges {
		t.Fatalf("The checkout with a new file gave %v, want uncommitted changes and no head.", got)
	}
}

func TestFinishCannotChooseItsBase(t *testing.T) {
	t.Parallel()
	if req, _ := boardToolRequest("finish_task", []byte(`{"task_id":"task","summary":"done","outcome":"complete","base_commit":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)); req != nil {
		t.Fatal("agent selected its own base")
	}
}
