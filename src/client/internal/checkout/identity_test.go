package checkout

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The owner's commit and update carry the identity of the account that pushes, and an update with
// removal on leaves the agent credits out of its message (s2-rest-B-C).
func TestCommitAndUpdateCarryTheIdentity(t *testing.T) {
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
