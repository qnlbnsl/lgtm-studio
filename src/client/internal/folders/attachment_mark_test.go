package folders

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// These tests hold issue 1718: a start opens only the folder that was attached, and the
// attachment mark tells it from another folder at the same path.

// attachedCheckout inspects the folder at root as an attachment does and returns its mark.
func attachedCheckout(t *testing.T, f checkoutFixture, root string) string {
	t.Helper()
	facts, refusal := Inspect(t.Context(), root, f.home)
	if refusal != folderOK || facts == nil {
		t.Fatalf("the inspection refused the fixture checkout with %s", refusal)
	}
	mark := facts.GetAttachmentMark()
	if !ValidAttachmentMark(mark) {
		t.Fatalf("the inspection reported the mark %q, want 32 lowercase hexadecimal characters", mark)
	}
	return mark
}

func TestInspectWritesOneAttachmentMarkIntoTheGitFolder(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "attached", "main")
	f.commit(t, root, "first")
	mark := attachedCheckout(t, f, root)

	data, err := os.ReadFile(filepath.Join(root, ".git", attachmentMarkName))
	if err != nil || strings.TrimSpace(string(data)) != mark {
		t.Fatalf("the Git folder does not hold the reported mark (error %v)", err)
	}
	if again := attachedCheckout(t, f, root); again != mark {
		t.Errorf("a second inspection reported %q, want the first mark %q", again, mark)
	}
	if status := f.gitCommand(t, root, "status", "--porcelain", "--ignored"); status != "" {
		t.Errorf("git status shows the mark: %q", status)
	}
	if other := attachedCheckout(t, f, f.repo(t, "other", "main")); other == mark {
		t.Error("two folders received the same mark")
	}
}

func TestInspectMarksALinkedWorktreeInItsOwnGitFolder(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "main-checkout", "main")
	f.commit(t, root, "first")
	worktree := filepath.Join(f.base, "linked")
	f.gitCommand(t, root, "worktree", "add", "--quiet", "-b", "side", worktree)

	mark := attachedCheckout(t, f, worktree)
	own := filepath.Join(root, ".git", "worktrees", "linked", attachmentMarkName)
	if data, err := os.ReadFile(own); err != nil || strings.TrimSpace(string(data)) != mark {
		t.Fatalf("the worktree's own Git folder does not hold its mark (error %v)", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".git", attachmentMarkName)); !os.IsNotExist(err) {
		t.Error("marking the linked worktree marked the main checkout")
	}
}

func TestOpenAttachedRefusesAFolderReplacedAtThePath(t *testing.T) {
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	first := f.commit(t, source, "first")
	root := filepath.Join(f.base, "checkout")
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	mark := attachedCheckout(t, f, root)

	held, reason, message := OpenAttached(t.Context(), root, &first, &mark)
	if held == nil {
		t.Fatalf("the attached folder was refused with %s and %q", reason, message)
	}
	_ = held.Dir.Close()

	// A clone made again at the same path has the same first commit and no mark.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	held, reason, message = OpenAttached(t.Context(), root, &first, &mark)
	if held != nil {
		_ = held.Dir.Close()
		t.Fatal("a new clone at the attached path was opened as the attached folder")
	}
	if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || message != NotAttachedSentence {
		t.Errorf("the new clone was refused with %s and %q, want FOLDER_CHANGED and %q", reason, message, NotAttachedSentence)
	}

	// The new clone has a mark of its own after an inspection, and that mark is another one.
	if attachedCheckout(t, f, root) == mark {
		t.Fatal("the new clone received the mark of the folder that was attached")
	}
	if held, reason, _ = OpenAttached(t.Context(), root, &first, &mark); held != nil || reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED {
		if held != nil {
			_ = held.Dir.Close()
		}
		t.Errorf("a folder with another mark gave %s, want FOLDER_CHANGED", reason)
	}

	// Without a mark the start is checked as before.
	if held, reason, message = OpenAttached(t.Context(), root, &first, nil); held == nil || message != "" {
		t.Fatalf("a start without a mark was refused with %s and %q", reason, message)
	}
	_ = held.Dir.Close()
}

func TestOpenAttachedFollowsTheFolderAcrossAMoveAndACopy(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	mark := attachedCheckout(t, f, root)
	open := func(label string) {
		t.Helper()
		held, reason, message := OpenAttached(t.Context(), root, &first, &mark)
		if held == nil {
			t.Fatalf("%s: the folder was refused with %s and %q", label, reason, message)
		}
		_ = held.Dir.Close()
	}

	away := filepath.Join(f.base, "away")
	if err := os.Rename(root, away); err != nil {
		t.Fatal(err)
	}
	if held, reason, _ := OpenAttached(t.Context(), root, &first, &mark); held != nil ||
		reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING {
		t.Fatalf("a folder moved away gave %s, want FOLDER_MISSING", reason)
	}
	if err := os.Rename(away, root); err != nil {
		t.Fatal(err)
	}
	open("moved away and back")

	// A copy that keeps the Git folder keeps the mark, so it passes at the attached path.
	copied := filepath.Join(f.base, "copied")
	if out, err := exec.Command("cp", "-a", root, copied).CombinedOutput(); err != nil {
		t.Fatalf("cp -a failed: %s", out)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(copied, root); err != nil {
		t.Fatal(err)
	}
	open("a copy made with cp -a")
}

func TestOpenAttachedRefusesAFolderWithoutAValidMark(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	mark := strings.Repeat("ab", 16)
	for _, content := range []string{"", "not a mark\n", strings.ToUpper(mark) + "\n"} {
		if content != "" {
			writeCheckoutFile(t, filepath.Join(root, ".git", attachmentMarkName), []byte(content), 0o644)
		}
		held, reason, message := OpenAttached(t.Context(), root, &first, &mark)
		if held != nil {
			_ = held.Dir.Close()
			t.Fatalf("a folder whose mark file holds %q was opened", content)
		}
		if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED || message != NotAttachedSentence {
			t.Errorf("a folder whose mark file holds %q gave %s and %q", content, reason, message)
		}
	}
	// An inspection replaces a file that holds no mark.
	if got := attachedCheckout(t, f, root); got == strings.ToUpper(mark) {
		t.Error("the inspection kept a mark of the wrong form")
	}
}

func TestMakeRepositoryReportsTheMarkOfTheNewRepository(t *testing.T) {
	_, root, opts := newMakeRepositoryFixture(t)
	facts, refusal, err := makeRepositoryForTest(t, root, root, "made", opts)
	if err != nil || refusal != repositoryOK || facts == nil {
		t.Fatalf("the creation failed with %s (error %v)", refusal, err)
	}
	data, err := os.ReadFile(filepath.Join(root, "made", ".git", attachmentMarkName))
	if err != nil || !ValidAttachmentMark(facts.GetAttachmentMark()) || strings.TrimSpace(string(data)) != facts.GetAttachmentMark() {
		t.Fatalf("the new repository's mark %q is not the reported one (error %v)", facts.GetAttachmentMark(), err)
	}
}
