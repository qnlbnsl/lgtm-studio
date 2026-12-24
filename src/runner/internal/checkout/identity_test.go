package checkout

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
)

// The owner's commit and update carry the identity of the account that pushes, and an update with
// removal on leaves the agent credits out of its message (s2-rest-B-C).
func TestCommitAndUpdateCarryTheIdentity(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	identity := &linkv1.GitIdentity{Name: "Maya Okafor", Email: "1+maya@users.noreply.github.com"}
	c := f.open(t, f.worktree)

	write(t, filepath.Join(f.worktree, "README.md"), "one\ntwo\nthree\nfour\n")
	if _, err := c.Commit(ctx, &linkv1.GitCommit{Message: "owner's change", OnlyPaths: []string{"README.md"}, Identity: identity}); err != nil {
		t.Fatal(err)
	}
	want := "Maya Okafor <1+maya@users.noreply.github.com>|Maya Okafor <1+maya@users.noreply.github.com>"
	if got := run(t, f.worktree, "log", "-1", "--format=%an <%ae>|%cn <%ce>"); got != want {
		t.Fatalf("the commit's author and committer are %q, want %q", got, want)
	}

	write(t, filepath.Join(f.main, "src", "app.go"), "package app\n\nconst x = 1\n")
	run(t, f.main, "commit", "-q", "-am", "main side")
	message := "Update from base\n\nCo-Authored-By: Claude <noreply@anthropic.com>\n🤖 Generated with Claude Code\n"
	merged, err := c.MergeRef(ctx, &linkv1.GitMergeRef{Ref: "main", NoFastForward: true, Message: message, Identity: identity, RemoveCredits: true})
	if err != nil || merged.GetOutcome() != linkv1.GitMergeOutcome_GIT_MERGE_OUTCOME_MERGED {
		t.Fatalf("update %v %v", merged, err)
	}
	if got := run(t, f.worktree, "log", "-1", "--format=%an <%ae>|%cn <%ce>"); got != want {
		t.Fatalf("the update's author and committer are %q, want %q", got, want)
	}
	if body := run(t, f.worktree, "log", "-1", "--format=%B"); body != "Update from base" {
		t.Fatalf("the update's message is %q, want it without the agent credits", body)
	}

	_, err = c.Commit(ctx, &linkv1.GitCommit{Message: "x", Identity: &linkv1.GitIdentity{Name: "A<b>", Email: "a@example.com"}})
	if refusal := AsCallError(err); refusal.GetKind() != linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER || !strings.Contains(refusal.GetDetail(), "identity") {
		t.Fatalf("a commit with an invalid identity: %v", refusal)
	}
}

// TestCommitSignsWithTheMachinesKey checks the decision of 2026-12-07: an identity that asks for
// signing signs the owner's commit with the machine's key in the state folder.
func TestCommitSignsWithTheMachinesKey(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen is not installed.")
	}
	f := newFixture(t)
	f.locator.StateDir = t.TempDir()
	public, refusal := signing.MakeKey(t.Context(), f.locator.StateDir)
	if refusal != linkv1.SigningKeyRefusal_SIGNING_KEY_REFUSAL_UNSPECIFIED {
		t.Fatal(refusal)
	}
	c := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, "README.md"), "signed\n")
	identity := &linkv1.GitIdentity{Name: "Maya Okafor", Email: "maya@example.com", Sign: true}
	if _, err := c.Commit(t.Context(), &linkv1.GitCommit{Message: "signed change", OnlyPaths: []string{"README.md"}, Identity: identity}); err != nil {
		t.Fatal(err)
	}
	allowed := filepath.Join(t.TempDir(), "allowed_signers")
	write(t, allowed, "maya@example.com "+public+"\n")
	if got := run(t, f.worktree, "-c", "gpg.ssh.allowedSignersFile="+allowed, "log", "-1", "--format=%G?"); got != "G" {
		t.Fatalf("the commit's signature is %q, want a good one", got)
	}
}
