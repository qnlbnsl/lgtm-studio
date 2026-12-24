package folders

import (
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of the removal of agent credits and of the identity of a merge (s2-rest-B-C), from the
// rules "Agent credits are lines of a commit message" and "The chosen account pushes and opens pull
// requests" of the design of 2026-12-02 about the rest of the website.

const creditedMessage = "Merge the project\n\nThe body stays.\n" +
	"Co-Authored-By: Claude Opus <noreply@anthropic.com>\n" +
	"Co-Authored-By: Owner <owner@example.invalid>\n" +
	"🤖 Generated with Claude Code\n" +
	"Generated with Claude Code\n"

func TestWithoutCredits(t *testing.T) {
	t.Parallel()
	person := func(email string) bool { return strings.EqualFold(email, "owner@example.invalid") }
	// The line of Claude Code starts with a robot face. A line that only holds the words is not a
	// credit.
	got := WithoutCredits(creditedMessage+"Text Generated with care\n", person)
	want := "Merge the project\n\nThe body stays.\n" +
		"Co-Authored-By: Owner <owner@example.invalid>\n" +
		"Text Generated with care\n"
	if got != want {
		t.Fatalf("WithoutCredits = %q, want %q", got, want)
	}
	if WithoutCredits("co-authored-by: Bot <bot@example.invalid>\nSubject", person) != "Subject" {
		t.Error("a credit line in another case stayed")
	}
}

func TestMergeRemovesCreditsAndCarriesTheIdentity(t *testing.T) {
	// Serial. This case changes the process environment.
	f, root, first := mergeCheckout(t)
	command := mergeCommand(root, first, "main", "work")
	// The fixture's commits are authored by fixture@example.invalid, a person of the repository.
	command.Message = strings.Replace(creditedMessage, "Owner <owner@example.invalid>", "Fixture <FIXTURE@example.invalid>", 1)
	command.RemoveCredits = true
	command.Identity = &linkv1.GitIdentity{Name: "Maya Okafor", Email: "1+maya@users.noreply.github.com"}
	result := runMerge(t, f.base, command)
	if result.Done == nil {
		t.Fatalf("merge result = %+v, want a merge", result)
	}
	body := f.gitCommand(t, root, "log", "-1", "--format=%B", "main")
	if strings.Contains(body, "noreply@anthropic.com") || strings.Contains(body, "\nGenerated with") {
		t.Fatalf("the merge message kept an agent credit:\n%s", body)
	}
	if !strings.Contains(body, "Co-Authored-By: Fixture <FIXTURE@example.invalid>") || !strings.Contains(body, "The body stays.") {
		t.Fatalf("the merge message lost a line that is not an agent credit:\n%s", body)
	}
	people := f.gitCommand(t, root, "log", "-1", "--format=%an <%ae>|%cn <%ce>", "main")
	if people != "Maya Okafor <1+maya@users.noreply.github.com>|Maya Okafor <1+maya@users.noreply.github.com>" {
		t.Fatalf("the merge's author and committer are %q, want the identity of the command", people)
	}
}

func TestMergeKeepsCreditsWhenRemovalIsOff(t *testing.T) {
	// Serial. This case changes the process environment.
	f, root, first := mergeCheckout(t)
	command := mergeCommand(root, first, "dev", "work")
	command.Message = creditedMessage
	result := runMerge(t, filepath.Join(f.base), command)
	if result.Done == nil {
		t.Fatalf("merge result = %+v, want a merge", result)
	}
	if body := f.gitCommand(t, root, "log", "-1", "--format=%B", "dev"); !strings.Contains(body, "noreply@anthropic.com") {
		t.Fatalf("the merge message lost a credit while removal was off:\n%s", body)
	}
	if author := f.gitCommand(t, root, "log", "-1", "--format=%an", "dev"); author != "Owner" {
		t.Fatalf("the merge's author is %q, want the runner's own Git identity", author)
	}
}

func TestMergeRefusesAnInvalidIdentity(t *testing.T) {
	// Serial. This case changes the process environment.
	f, root, first := mergeCheckout(t)
	command := mergeCommand(root, first, "dev", "work")
	command.Identity = &linkv1.GitIdentity{Name: "Bad\nName", Email: "bad@example.invalid"}
	if result := runMerge(t, f.base, command); result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_FAILED {
		t.Fatalf("merge result = %+v, want a refusal", result)
	}
}
