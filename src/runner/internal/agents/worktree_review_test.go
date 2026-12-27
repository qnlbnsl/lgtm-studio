package agents

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of the findings 9, 10 and 12 of the review of the runner's agent supervisor in stage 1.

// TestStage1WorktreeAddErrorRefuses checks that a `git worktree add` that exits with an error
// refuses the start, also when it left a usable worktree behind. The test's Git runs the real
// command and then fails.
func TestStage1WorktreeAddErrorRefuses(t *testing.T) {
	// Serial. This case changes the shared worktreeGit setting.
	f := newWorktreeFixture(t)
	wrapper := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nprev=\nhit=\nfor a in \"$@\"; do\n" +
		"  if [ \"$prev\" = worktree ] && [ \"$a\" = add ]; then hit=1; fi\n  prev=$a\ndone\n" +
		"'" + f.git + "' \"$@\" || exit $?\n" +
		"if [ -n \"$hit\" ]; then echo 'fatal: the test fails after the worktree was made' >&2; exit 128; fi\n"
	if os.WriteFile(wrapper, []byte(script), 0o700) != nil {
		t.Fatal("write the test's Git")
	}
	saved := worktreeGit
	worktreeGit = func() string { return wrapper }
	t.Cleanup(func() { worktreeGit = saved })

	f.run(t, f.lead, "branch", "existing", f.first)
	for _, tc := range []struct{ agent, branch string }{
		{"worker-new", "feature/new"},
		{"worker-existing", "existing"},
	} {
		path, err := makeWorktree(t.Context(), f.workspace, tc.agent, tc.branch, f.openLead(t))
		if !errors.Is(err, errWorktreeRefused) || path != "" {
			t.Fatalf("a failed worktree add of the branch %s must refuse the start, got %q and %v", tc.branch, path, err)
		}
	}
}

// TestStage1WorktreeStartPointExact checks that a start point is read only as the exact local
// branch refs/heads/<point>, or as a full commit name of the repository's object format.
func TestStage1WorktreeStartPointExact(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	// rev-parse would read refs/heads/<point> as these references when the branch does not exist.
	f.run(t, f.lead, "update-ref", "refs/tags/refs/heads/sneaky", f.first)
	f.run(t, f.lead, "update-ref", "refs/refs/heads/other", f.first)
	for _, point := range []string{"sneaky", "other"} {
		if _, err := worktreeStartCommit(t.Context(), f.git, f.lead, &point); !errors.Is(err, errWorktreeRefused) {
			t.Fatalf("the start point %q names no local branch and must be refused, got %v", point, err)
		}
	}
	f.run(t, f.lead, "branch", "target", f.first)
	point := "target"
	if commit, err := worktreeStartCommit(t.Context(), f.git, f.lead, &point); err != nil || commit != f.first {
		t.Fatalf("the local branch target must resolve to its head, got %q and %v", commit, err)
	}
	if commit, err := worktreeStartCommit(t.Context(), f.git, f.lead, &f.first); err != nil || commit != f.first {
		t.Fatalf("a full SHA-1 commit name must resolve, got %q and %v", commit, err)
	}

	// In a SHA-256 repository, 40 hexadecimal characters are an abbreviated name.
	sha256 := worktreeFixture{git: f.git, lead: filepath.Join(filepath.Dir(f.lead), "sha256")}
	if os.Mkdir(sha256.lead, 0o700) != nil {
		t.Fatal("make the SHA-256 checkout")
	}
	sha256.run(t, sha256.lead, "init", "--quiet", "--object-format=sha256", "--initial-branch=main")
	sha256.commit(t, "first")
	full := sha256.run(t, sha256.lead, "rev-parse", "HEAD")
	if len(full) != 64 {
		t.Skip("Git made no SHA-256 repository")
	}
	short := full[:40]
	if _, err := worktreeStartCommit(t.Context(), f.git, sha256.lead, &short); !errors.Is(err, errWorktreeRefused) {
		t.Fatalf("40 characters in a SHA-256 repository must be refused, got %v", err)
	}
	if commit, err := worktreeStartCommit(t.Context(), f.git, sha256.lead, &full); err != nil || commit != full {
		t.Fatalf("a full SHA-256 commit name must resolve, got %q and %v", commit, err)
	}
	if strings.ToLower(full) != full {
		t.Fatal("Git printed a commit name in upper case")
	}
}

// TestStage1RemovedWorktreeNotJoinable checks that a worker that opened its lead's worktree
// before the lead's release removed it cannot join the folder afterwards through the lead's
// claim, which lasts until the lead's release is numbered.
func TestStage1RemovedWorktreeNotJoinable(t *testing.T) {
	t.Parallel()
	const accepted = linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED
	f := newWorktreeFixture(t)
	path := f.worktreeOf(t, "lead", "lgtm/project-gggggg")
	var mu sync.Mutex
	var claims checkoutClaims
	if claims.claimFor("lead-start", "lead", "", path, openClaimTestDirectory(t, path)) != accepted {
		t.Fatal("the lead must claim its worktree")
	}
	// The worker's start opened the folder outside the runner's lock, before the removal.
	early := openClaimTestDirectory(t, path)

	if !releaseWorktree(&mu, &claims, nil, f.workspace, "lead", "lead-start", path, runnerStop) {
		t.Fatal("the lead's clean worktree must go at its release")
	}
	requireFolder(t, path, false)
	if claims.shares("lead-start", "worker-1", "lead") {
		t.Fatal("the claim of a removed worktree must not be shared")
	}
	if claims.claimFor("worker-start", "worker-1", "lead", path, early) == accepted {
		t.Fatal("a worker must not join a worktree that the lead's release removed")
	}
	if _, err := claims.commitRelease("lead-start", func() (uint64, error) { return 1, nil }); err != nil {
		t.Fatal("number the release of the lead's start")
	}
	if len(claims.removing) != 0 || len(claims.byStart) != 0 {
		t.Fatal("the numbered release must retire the claim and the mark of the removal")
	}
}
