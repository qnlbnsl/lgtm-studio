package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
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
	if err := testsource.RecordBase(t.Context(), root, tested, testsource.Options{}); err != nil {
		t.Fatal(err)
	}
	checkOmitted := func(file string) {
		t.Helper()
		req := &linkv1.FinishTaskRequest{Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE}
		if err := observeFinish(t.Context(), root, req); err != nil || strings.Join(req.FilesChanged, ",") != file || req.TreeId != nil || req.GetHeadCommit() != git("rev-parse", "HEAD") {
			t.Fatalf("Observed %v, wanted %q, err=%v", req, file, err)
		}
	}
	checkOmitted("")
	if err := os.WriteFile(filepath.Join(root, "later.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	checkOmitted("later.txt")
	head := commit("later.txt")
	checkOmitted("later.txt")
	git("rm", "--quiet", "later.txt")
	checkOmitted("later.txt")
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
	git("checkout", "--quiet", "--detach", tested)
	if tree := finishTree(t.Context(), root, tested); tree == nil {
		t.Fatal("the commit that the checkout holds as its detached head named no tree")
	}
	if tree := finishTree(t.Context(), root, head); tree != nil {
		t.Fatalf("a commit that is no longer the head named the tree %s", *tree)
	}
	// The runner names the head itself, whatever the agent sent, and names none that it cannot read.
	forged := &linkv1.FinishTaskRequest{Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Commit: &tested, HeadCommit: &head}
	if err := observeFinish(t.Context(), root, forged); err != nil || forged.GetHeadCommit() != tested {
		t.Fatalf("The finish named the head %q (%v), want %q.", forged.GetHeadCommit(), err, tested)
	}
	if err := observeFinish(t.Context(), "", forged); err != nil || forged.HeadCommit != nil {
		t.Fatalf("A finish without a checkout named the head %q (%v).", forged.GetHeadCommit(), err)
	}
	if tree := finishTree(t.Context(), root, ""); tree != nil {
		t.Fatal("a finish without a commit named a tree")
	}
}
