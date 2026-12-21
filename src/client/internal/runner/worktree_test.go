package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const worktreeRefused = linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED

type worktreeFixture struct {
	git, lead, workspace, first, head string
}

func newWorktreeFixture(t *testing.T) worktreeFixture {
	t.Helper()
	git := findWorktreeGit()
	if git == "" {
		t.Skip("Git is not installed")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("resolve the worktree fixture folder")
	}
	f := worktreeFixture{git: git, lead: filepath.Join(root, "lead"), workspace: filepath.Join(root, "workspace")}
	if err := os.Mkdir(f.lead, 0o700); err != nil {
		t.Fatal("make the lead's checkout")
	}
	f.run(t, f.lead, "init", "--quiet", "--initial-branch=main")
	f.commit(t, "first")
	f.first = f.run(t, f.lead, "rev-parse", "HEAD")
	f.commit(t, "second")
	f.head = f.run(t, f.lead, "rev-parse", "HEAD")
	return f
}

// rootCommitForTest returns the first commit that the server stores for the checkout at dir when
// it is attached, or nil for a checkout without a commit (issue 2033).
func rootCommitForTest(t *testing.T, dir string) *string {
	t.Helper()
	facts, refusal := folders.Inspect(t.Context(), dir, "")
	if facts == nil {
		t.Fatalf("the inspection of the checkout was refused with %s", refusal)
	}
	return facts.FirstCommit
}

// attachedTarget names the attached folder whose stored root is first, or which has none for nil.
func attachedTarget(first *string) *linkv1.FolderTarget {
	target := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED}
	if first != nil {
		target.RootCommits = []string{*first}
	}
	return target
}

func (f worktreeFixture) run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), f.git, args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=" + filepath.Dir(f.git), "HOME=" + os.DevNull, "LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s failed: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

func (f worktreeFixture) commit(t *testing.T, message string) {
	t.Helper()
	f.run(t, f.lead, "commit", "--quiet", "--allow-empty", "-m", message)
}

func (f worktreeFixture) request(branch string) *linkv1.StartAgent {
	first := f.first
	return &linkv1.StartAgent{AgentId: "worker-1", ResolvedPath: f.lead, FirstCommit: &first, WorktreeBranch: &branch,
		FolderTarget: attachedTarget(&first)}
}

func (f worktreeFixture) openLead(t *testing.T) *folders.Reserved {
	t.Helper()
	lead, reason, _ := folders.OpenAttached(t.Context(), f.lead, attachedTarget(&f.first))
	if lead == nil {
		t.Fatalf("open the lead's checkout, reason %d", reason)
	}
	t.Cleanup(func() { _ = lead.Dir.Close() })
	return lead
}

func TestSprint7WorktreeOfNewBranch(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	checkout, reason := openWorktree(t.Context(), f.workspace, "worker-1", f.request("feature/one"))
	if checkout == nil {
		t.Fatalf("the worktree of a new branch was refused, reason %d", reason)
	}
	defer checkout.Dir.Close()
	want := filepath.Join(f.workspace, worktreesFolder, "worker-1")
	if checkout.Path != want {
		t.Fatalf("the worktree is at %q, want the folder named after the agent %q", checkout.Path, want)
	}
	if checkout.Branch == nil || *checkout.Branch != "feature/one" {
		t.Fatal("the worktree must check out the new branch")
	}
	if got := f.run(t, checkout.Path, "rev-parse", "HEAD"); got != f.head {
		t.Fatal("the new branch must start at the commit that the lead's checkout holds")
	}
	if got := f.run(t, f.lead, "symbolic-ref", "--short", "HEAD"); got != "main" {
		t.Fatal("the lead's checkout must keep its own branch")
	}

	// The lead commits after the worktree was made. The same branch for another agent is refused,
	// because a living worker's worktree holds it.
	f.commit(t, "third")
	if _, reason := openWorktree(t.Context(), f.workspace, "worker-2", f.request("feature/one")); reason != worktreeRefused {
		t.Fatalf("a branch that another worktree holds must be refused, reason %d", reason)
	}

	// An earlier start of the same agent left the worktree. A later start uses it again.
	again, reason := openWorktree(t.Context(), f.workspace, "worker-1", f.request("feature/one"))
	if again == nil || again.Path != want {
		t.Fatalf("a later start of the agent could not use its worktree again, reason %d", reason)
	}
	_ = again.Dir.Close()
	if _, reason := openWorktree(t.Context(), f.workspace, "worker-1", f.request("feature/two")); reason != worktreeRefused {
		t.Fatalf("the agent's folder on another branch must be refused, reason %d", reason)
	}
}

func TestSprint7WorktreeOfExistingBranch(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	f.run(t, f.lead, "branch", "existing", f.first)
	checkout, reason := openWorktree(t.Context(), f.workspace, "worker-1", f.request("existing"))
	if checkout == nil {
		t.Fatalf("the worktree of an existing branch was refused, reason %d", reason)
	}
	defer checkout.Dir.Close()
	if got := f.run(t, checkout.Path, "rev-parse", "HEAD"); got != f.first {
		t.Fatal("the worktree must check out the existing branch where it is")
	}
	if checkout.Branch == nil || *checkout.Branch != "existing" {
		t.Fatal("the worktree must hold the existing branch, not a detached commit")
	}
}

func TestSprint7WorktreeRefusals(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	lead := f.openLead(t)
	for name, branch := range map[string]string{
		"branch of the lead's checkout": "main",
		"empty":                         "",
		"option":                        "-b",
		"head":                          "HEAD",
		"double dot":                    "a..b",
		"lock suffix":                   "topic.lock",
		"space":                         "a b",
		"too long":                      strings.Repeat("a", maxWorktreeBranchBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			// Serial. The cases change files in the same directory.
			_, err := makeWorktree(t.Context(), f.workspace, "worker-"+strings.ReplaceAll(name, " ", "-"), branch, lead)
			if startupReason(err) != worktreeRefused {
				t.Fatalf("the branch %q must be refused, got %v", branch, err)
			}
		})
	}
	for name, agent := range map[string]string{"parent": "..", "nested": "a/b", "empty": ""} {
		t.Run("agent "+name, func(t *testing.T) {
			// Serial. The cases change files in the same directory.
			if _, err := makeWorktree(t.Context(), f.workspace, agent, "topic", lead); startupReason(err) != worktreeRefused {
				t.Fatalf("the agent identifier %q must not name the folder", agent)
			}
		})
	}
	t.Run("relative workspace", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		if _, err := makeWorktree(t.Context(), "workspace", "worker-1", "topic", lead); startupReason(err) != worktreeRefused {
			t.Fatal("a relative workspace must be refused")
		}
	})
	t.Run("workspace inside the lead's checkout", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		if _, err := makeWorktree(t.Context(), filepath.Join(f.lead, "inner"), "worker-1", "topic", lead); startupReason(err) != worktreeRefused {
			t.Fatal("a worktree inside the lead's checkout must be refused")
		}
	})
	t.Run("foreign folder at the agent's place", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		place := filepath.Join(f.workspace, worktreesFolder, "worker-foreign")
		if err := os.MkdirAll(place, 0o700); err != nil {
			t.Fatal("make the foreign folder")
		}
		if _, err := makeWorktree(t.Context(), f.workspace, "worker-foreign", "topic", lead); startupReason(err) != worktreeRefused {
			t.Fatal("a folder that is not the agent's worktree must be refused")
		}
	})
	t.Run("unborn lead", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		unborn := &folders.Reserved{Dir: lead.Dir, Path: lead.Path, Unborn: true}
		if _, err := makeWorktree(t.Context(), f.workspace, "worker-unborn", "topic", unborn); startupReason(err) != worktreeRefused {
			t.Fatal("an unborn lead has no commit for a worktree and must be refused")
		}
	})
}

func TestSprint7WorktreeLeadChecks(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	request := f.request("topic")
	other := "0000000000000000000000000000000000000000"
	request.FirstCommit, request.FolderTarget = &other, attachedTarget(&other)
	if _, reason := openWorktree(t.Context(), f.workspace, "worker-1", request); reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED {
		t.Fatalf("a lead's checkout with another first commit must fail as changed, reason %d", reason)
	}
	request = f.request("topic")
	request.ResolvedPath = filepath.Join(filepath.Dir(f.lead), "missing")
	if _, reason := openWorktree(t.Context(), f.workspace, "worker-1", request); reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING {
		t.Fatalf("a missing lead's checkout must fail as missing, reason %d", reason)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, worktreesFolder, "worker-1")); !os.IsNotExist(err) {
		t.Fatal("a refused lead's checkout must leave no worktree")
	}
}

// TestWorkerStartsFromItsLeadsWorktreeOnANewBranch holds issue 1718 for a lead in its own
// worktree: the server's start of its worker names the lead's worktree as the source with a
// worktree target, as the server's TestWorkersOfLeadInWorktree sends it, and the worker's worktree
// is made on a new branch. A worktree target on a folder outside the client's folder of worktrees
// is refused.
func TestWorkerStartsFromItsLeadsWorktreeOnANewBranch(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	lead, reason := openWorktree(t.Context(), f.workspace, "lead-1", f.request("lead/one"))
	if lead == nil {
		t.Fatalf("the lead's worktree was refused, reason %d", reason)
	}
	leadPath := lead.Path
	_ = lead.Dir.Close()

	branch := "worker/one"
	first := f.first
	request := &linkv1.StartAgent{AgentId: "worker-1", ResolvedPath: leadPath, FirstCommit: &first, WorktreeBranch: &branch,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}}
	worker, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", request)
	if worker == nil {
		t.Fatalf("the worker's start from its lead's worktree was refused with %s and %v", reason, err)
	}
	defer worker.Dir.Close()
	if worker.Branch == nil || *worker.Branch != branch {
		t.Fatalf("the worker's worktree holds the branch %v, want %q", worker.Branch, branch)
	}
	if want := filepath.Join(f.workspace, worktreesFolder, "worker-1"); worker.Path != want {
		t.Fatalf("the worker's worktree is at %q, want %q", worker.Path, want)
	}

	// The lead's own checkout is attached, not a worktree of the client, so a worktree target on it
	// is refused.
	request.ResolvedPath = f.lead
	if refused, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-2", request); refused != nil ||
		reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || err == nil {
		if refused != nil {
			_ = refused.Dir.Close()
		}
		t.Fatalf("a worktree target outside the folder of worktrees gave %s with %v, want FOLDER_CHANGED", reason, err)
	}
}

// TestAWorktreeStartTakesTheWholeSetOfRoots is the review's scenario of issue 2033: the saved set
// holds a root A that sorts first and the checkout's root B, and the checkout holds only B. Both
// sides of the worktree's creation compare the whole set, and the start carries the roots observed
// in the source.
func TestAWorktreeStartTakesTheWholeSetOfRoots(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	other := strings.Repeat("0", 40)
	request := f.request("topic")
	request.FirstCommit = &other
	request.FolderTarget = &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
		RootCommits: []string{other, f.first}}
	lead, reason, err := openAttachedWorktree(t.Context(), f.workspace, "lead-1", request)
	if lead == nil {
		t.Fatalf("the start of a worktree was refused with %s and %v", reason, err)
	}
	leadPath := lead.Path
	_ = lead.Dir.Close()
	if !slices.Equal(lead.Roots, []string{f.first}) {
		t.Fatalf("the start carries the roots %v, want the source's %v", lead.Roots, f.first)
	}

	branch := "worker/one"
	worker, reason, err := openAttachedWorktree(t.Context(), f.workspace, "worker-1", &linkv1.StartAgent{
		AgentId: "worker-1", ResolvedPath: leadPath, FirstCommit: &other, WorktreeBranch: &branch,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE, RootCommits: []string{other, f.first}},
	})
	if worker == nil {
		t.Fatalf("the worker's start from the lead's worktree was refused with %s and %v", reason, err)
	}
	_ = worker.Dir.Close()
}

func TestWorktreeGitPathOfOlderGit(t *testing.T) {
	// Serial. A concurrent fork can hold the script open for writing until exec.
	dir := t.TempDir()
	git := filepath.Join(dir, "git")
	// Git 2.23 echoes an unknown rev-parse option before the requested value.
	script := `#!/bin/sh
while [ "$#" -gt 0 ] && [ "$1" != rev-parse ]; do shift; done
shift
if [ "$1" = --path-format=absolute ]; then echo "$1"; shift; fi
case "$1" in
  --git-common-dir) echo .git ;;
  --show-toplevel) pwd ;;
  *) printf 'one\ntwo\n' ;;
esac
`
	if err := os.WriteFile(git, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	for flag, want := range map[string]string{"--git-common-dir": filepath.Join(dir, ".git"), "--show-toplevel": dir} {
		got, err := worktreeGitPath(t.Context(), git, dir, flag)
		if err != nil || got != want {
			t.Fatalf("%s returned %q, %v; want %q", flag, got, err, want)
		}
	}
	if _, err := worktreeGitPath(t.Context(), git, dir, "--git-dir"); err == nil {
		t.Fatal("accepted a multiline path")
	}
}
