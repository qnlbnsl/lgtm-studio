package folders

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// These tests hold issue 2033: an attached folder is identified by its resolved path and the
// first commit of the repository that it holds, and the client writes nothing into it.

// attachedTarget names the attached folder whose stored first commit is first, or a folder that
// had no commit when it was attached for nil.
func attachedTarget(first *string) *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
		FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3", FirstCommit: first}
}

// requireRefusal checks that CheckTarget and OpenAttached refuse the folder at root with want and
// reason.
func requireRefusal(t *testing.T, label, root string, first *string, want error, reason linkv1.AgentReportReason) {
	t.Helper()
	if err := CheckTarget(t.Context(), root, attachedTarget(first)); !errors.Is(err, want) || err.Error() != want.Error() {
		t.Errorf("%s: the check gave %v, want %q", label, err, want)
	}
	held, got, err := OpenAttached(t.Context(), root, first, attachedTarget(first))
	if held != nil {
		_ = held.Dir.Close()
		t.Fatalf("%s: the folder was opened", label)
	}
	if got != reason || !errors.Is(err, want) {
		t.Errorf("%s: the start gave %s and %v, want %s and %q", label, got, err, reason, want)
	}
}

func requireAccepted(t *testing.T, label, root string, first *string) {
	t.Helper()
	if err := CheckTarget(t.Context(), root, attachedTarget(first)); err != nil {
		t.Errorf("%s: the check gave %v", label, err)
	}
	held, reason, err := OpenAttached(t.Context(), root, first, attachedTarget(first))
	if held == nil {
		t.Fatalf("%s: the folder was refused with %s and %v", label, reason, err)
	}
	_ = held.Dir.Close()
}

// A command is refused with one sentence that says whether the folder at the saved path is gone,
// is not a Git repository or holds another repository.
func TestAnAttachedFolderIsRefusedWithTheSentenceOfItsFault(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	requireAccepted(t, "the attached folder", root, &first)

	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	requireRefusal(t, "a removed folder", root, &first, ErrFolderGone, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING)

	makeCheckoutDir(t, root)
	requireRefusal(t, "a plain folder", root, &first, ErrNotGitRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}

	other := f.repo(t, "checkout", "main")
	f.commit(t, other, "another history")
	requireRefusal(t, "another repository", root, &first, ErrOtherRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	requireRefusal(t, "a folder with a commit that had none", root, nil, ErrOtherRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
}

// A fresh clone of the same repository at the same path is the same folder, without any step, and
// so is a history that gained another root commit.
func TestAFreshCloneOfTheSameRepositoryIsTheSameFolder(t *testing.T) {
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	first := f.commit(t, source, "first")
	root := filepath.Join(f.base, "checkout")
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	requireAccepted(t, "the attached clone", root, &first)

	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	requireAccepted(t, "a fresh clone at the same path", root, &first)

	// Another history merged into the main branch adds a root commit, whose identifier may sort
	// before the stored one. The stored first commit is still one of the roots.
	f.gitCommand(t, root, "switch", "--quiet", "--orphan", "other")
	f.commit(t, root, "other root")
	f.gitCommand(t, root, "switch", "--quiet", "main")
	f.gitCommand(t, root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"merge", "--quiet", "--allow-unrelated-histories", "-m", "join", "other")
	requireAccepted(t, "a history with two roots", root, &first)
}

// A folder without a commit when it was attached is accepted while it has none.
func TestAnUnbornFolderMatchesAnAbsentFirstCommit(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	requireAccepted(t, "an unborn folder", root, nil)
	first := f.commit(t, root, "first")
	requireRefusal(t, "an unborn target for a folder with history", root, nil, ErrOtherRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	requireAccepted(t, "the stored first commit", root, &first)
}

func TestCheckTargetRefusesAMissingOrWrongTarget(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")

	for name, target := range map[string]*linkv1.FolderTarget{
		"no target":          nil,
		"an unset kind":      {},
		"the removed kind 2": {Kind: linkv1.FolderTargetKind(2), FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"},
		"a workspace":        {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE},
	} {
		if err := CheckTarget(t.Context(), root, target); !errors.Is(err, ErrNoTarget) {
			t.Errorf("%s gave %v, want ErrNoTarget", name, err)
		}
		if held, reason, err := OpenAttached(t.Context(), root, &first, target); held != nil || !errors.Is(err, ErrNoTarget) ||
			reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED {
			if held != nil {
				_ = held.Dir.Close()
			}
			t.Errorf("%s opened as %s with %v, want FOLDER_CHANGED and ErrNoTarget", name, reason, err)
		}
	}
	worktree := &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
	if err := CheckTarget(t.Context(), root, worktree); err != nil {
		t.Errorf("a worktree target gave %v", err)
	}
}

// An Add's inspection, a new repository and a clone write nothing into the Git folder: the file of
// the removed attachment mark never appears.
func TestInspectWritesNothingIntoTheGitFolder(t *testing.T) {
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	f.commit(t, root, "first")
	before := f.gitCommand(t, root, "status", "--porcelain", "--ignored")
	entries := func() []string {
		names, err := filepath.Glob(filepath.Join(root, ".git", "*"))
		if err != nil {
			t.Fatal(err)
		}
		return names
	}
	held := entries()
	if facts, refusal := Inspect(t.Context(), root, f.home); refusal != folderOK || facts == nil {
		t.Fatalf("the inspection gave %s", refusal)
	}
	if after := entries(); len(after) != len(held) {
		t.Errorf("the inspection changed the Git folder from %v to %v", held, after)
	}
	if after := f.gitCommand(t, root, "status", "--porcelain", "--ignored"); after != before {
		t.Errorf("git status changed from %q to %q", before, after)
	}
}
