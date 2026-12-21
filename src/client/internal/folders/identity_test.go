package folders

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// These tests hold issue 2033: an attached folder is identified by its resolved path and the set
// of root commits of the repository that it holds, and the client writes nothing into it.

// attachedTarget names the attached folder whose stored roots are roots.
func attachedTarget(roots ...string) *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED,
		FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3", RootCommits: roots}
}

// requireRefusal checks that CheckTarget and OpenAttached refuse the folder at root with want and
// reason.
func requireRefusal(t *testing.T, label, root string, roots []string, want error, reason linkv1.AgentReportReason) {
	t.Helper()
	if err := CheckTarget(t.Context(), root, attachedTarget(roots...)); !errors.Is(err, want) || err.Error() != want.Error() {
		t.Errorf("%s: the check gave %v, want %q", label, err, want)
	}
	held, got, err := OpenAttached(t.Context(), root, attachedTarget(roots...))
	if held != nil {
		_ = held.Dir.Close()
		t.Fatalf("%s: the folder was opened", label)
	}
	if got != reason || !errors.Is(err, want) {
		t.Errorf("%s: the start gave %s and %v, want %s and %q", label, got, err, reason, want)
	}
}

// requireAccepted checks that CheckTarget and OpenAttached accept the folder at root, and returns
// the roots that the opened folder holds.
func requireAccepted(t *testing.T, label, root string, roots []string) []string {
	t.Helper()
	if err := CheckTarget(t.Context(), root, attachedTarget(roots...)); err != nil {
		t.Errorf("%s: the check gave %v", label, err)
	}
	held, reason, err := OpenAttached(t.Context(), root, attachedTarget(roots...))
	if held == nil {
		t.Fatalf("%s: the folder was refused with %s and %v", label, reason, err)
	}
	_ = held.Dir.Close()
	return held.Roots
}

// TestTheRuleOfIdentity is the table of the rule's comparison (issue 2033, review round 1): the
// saved set and the folder's set are compared only when both are known and not empty, and then
// they must share a root.
func TestTheRuleOfIdentity(t *testing.T) {
	t.Parallel()
	const a, b, c = "aaaa", "bbbb", "cccc"
	for _, tc := range []struct {
		name          string
		saved, folder []string
		want          bool
	}{
		{"the same root", []string{a}, []string{a}, true},
		{"a history that gained a root", []string{a}, []string{a, b}, true},
		{"a history that lost a root", []string{a, b}, []string{b}, true},
		{"another repository", []string{a}, []string{c}, false},
		{"two sets that share none", []string{a, b}, []string{c}, false},
		{"no saved roots and a folder with roots", nil, []string{a}, true},
		{"saved roots and a folder without a commit or with unknown roots", []string{a}, nil, true},
		{"no roots on either side", nil, nil, true},
	} {
		if got := sharesRoot(tc.saved, tc.folder); got != tc.want {
			t.Errorf("%s: sharesRoot(%v, %v) = %v, want %v", tc.name, tc.saved, tc.folder, got, tc.want)
		}
	}
}

// TestTheRuleOfIdentityOnFolders applies the rule to real folders: a fresh clone, a history that
// gained a root, a folder that had no commit when it was attached, a shallow clone and another
// repository at the saved path.
func TestTheRuleOfIdentityOnFolders(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	first := f.commit(t, source, "first")
	root := filepath.Join(f.base, "checkout")
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	if got := requireAccepted(t, "the attached clone", root, []string{first}); !slices.Equal(got, []string{first}) {
		t.Errorf("the attached clone holds the roots %v, want %v", got, []string{first})
	}
	requireAccepted(t, "an attached folder whose roots the server does not know", root, nil)

	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, f.base, "clone", "--quiet", source, root)
	requireAccepted(t, "a fresh clone at the same path", root, []string{first})

	// Another history merged into the main branch adds a root commit, whose identifier may sort
	// before the stored one. The folder's set shares the stored root. A clone's roots are those of
	// its remote's main branch, so the merge lands in the source and the clone fetches it.
	f.gitCommand(t, source, "switch", "--quiet", "--orphan", "other")
	second := f.commit(t, source, "other root")
	f.gitCommand(t, source, "switch", "--quiet", "main")
	f.gitCommand(t, source, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"merge", "--quiet", "--allow-unrelated-histories", "-m", "join", "other")
	f.gitCommand(t, root, "fetch", "--quiet")
	both := []string{first, second}
	slices.Sort(both)
	if got := requireAccepted(t, "a history with two roots", root, []string{first}); !slices.Equal(got, both) {
		t.Errorf("the merged history holds the roots %v, want %v", got, both)
	}
	requireAccepted(t, "a saved set with the second root only", root, []string{second})

	// A shallow clone's roots are unknown: it is accepted, and its roots are known after it was
	// deepened.
	shallow := filepath.Join(f.base, "shallow")
	f.gitCommand(t, f.base, "clone", "--quiet", "--depth", "1", "file://"+source, shallow)
	if got := requireAccepted(t, "a shallow clone", shallow, []string{first}); len(got) != 0 {
		t.Errorf("the shallow clone holds the roots %v, want none", got)
	}
	f.gitCommand(t, shallow, "fetch", "--quiet", "--unshallow")
	if got := requireAccepted(t, "the deepened clone", shallow, nil); !slices.Equal(got, both) {
		t.Errorf("the deepened clone holds the roots %v, want %v", got, both)
	}

	// A folder without a commit is accepted for any saved set, and so is its first commit later.
	unborn := f.repo(t, "unborn", "main")
	requireAccepted(t, "an unborn folder without saved roots", unborn, nil)
	requireAccepted(t, "an unborn folder with saved roots", unborn, []string{first})
	own := f.commit(t, unborn, "own first")
	requireAccepted(t, "the first commit of a folder attached without one", unborn, nil)
	requireRefusal(t, "a saved set that the folder's history does not share", unborn, []string{first},
		ErrOtherRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	requireAccepted(t, "the folder's own root", unborn, []string{own})
}

// A command is refused with one sentence that says whether the folder at the saved path is gone,
// is not a Git repository or holds another repository.
func TestAnAttachedFolderIsRefusedWithTheSentenceOfItsFault(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	first := f.commit(t, root, "first")
	saved := []string{first}
	requireAccepted(t, "the attached folder", root, saved)

	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	requireRefusal(t, "a removed folder", root, saved, ErrFolderGone, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING)

	makeCheckoutDir(t, root)
	requireRefusal(t, "a plain folder", root, saved, ErrNotGitRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}

	other := f.repo(t, "checkout", "main")
	f.commit(t, other, "another history")
	requireRefusal(t, "another repository", root, saved, ErrOtherRepository, linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED)
}

// Inspect reports the sorted set of roots, and a shallow history as roots that are unknown.
func TestInspectReportsTheRootsOfTheHistory(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	first := f.commit(t, source, "first")
	facts, refusal := Inspect(t.Context(), source, f.home)
	if refusal != folderOK || !slices.Equal(facts.GetRootCommits(), []string{first}) || facts.GetRootsUnknown() ||
		facts.GetFirstCommit() != first {
		t.Fatalf("the inspection gave %s with roots %v, unknown %v and first commit %q", refusal,
			facts.GetRootCommits(), facts.GetRootsUnknown(), facts.GetFirstCommit())
	}
	shallow := filepath.Join(f.base, "shallow")
	f.commit(t, source, "second")
	f.gitCommand(t, f.base, "clone", "--quiet", "--depth", "1", "file://"+source, shallow)
	facts, refusal = Inspect(t.Context(), shallow, f.home)
	if refusal != folderOK || len(facts.GetRootCommits()) != 0 || !facts.GetRootsUnknown() || facts.FirstCommit != nil {
		t.Fatalf("the shallow inspection gave %s with roots %v, unknown %v and first commit %v", refusal,
			facts.GetRootCommits(), facts.GetRootsUnknown(), facts.FirstCommit)
	}
	unborn := f.repo(t, "unborn", "main")
	facts, refusal = Inspect(t.Context(), unborn, f.home)
	if refusal != folderOK || len(facts.GetRootCommits()) != 0 || facts.GetRootsUnknown() {
		t.Fatalf("the unborn inspection gave %s with roots %v and unknown %v", refusal, facts.GetRootCommits(), facts.GetRootsUnknown())
	}
}

// Look and every folder command compute the roots from the same local evidence: the root commits that
// all local references and HEAD reach, whatever branch is checked out or counts as the main one
// (review 2 of issue 2033).
func TestEveryReaderTakesTheRootsOfAllLocalReferences(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	first := f.commit(t, source, "first")
	f.gitCommand(t, source, "checkout", "--quiet", "--orphan", "other")
	other := f.commit(t, source, "another first")
	f.gitCommand(t, source, "checkout", "--quiet", "main")
	want := []string{first, other}
	slices.Sort(want)

	facts, refusal := Inspect(t.Context(), source, f.home)
	if refusal != folderOK || !slices.Equal(facts.GetRootCommits(), want) {
		t.Fatalf("the inspection gave %s with roots %v, want %v", refusal, facts.GetRootCommits(), want)
	}
	if held := requireAccepted(t, "the folder", source, []string{other}); !slices.Equal(held, want) {
		t.Fatalf("the opened folder holds roots %v, want %v", held, want)
	}
}

// A history with more roots than a message carries reports its roots as unknown, never a part of
// them as known (review 2 of issue 2033).
func TestInspectReportsTooManyRootsAsUnknown(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	source := f.repo(t, "source", "main")
	f.commit(t, source, "first")
	tree := strings.TrimSpace(f.gitCommand(t, source, "rev-parse", "HEAD^{tree}"))
	for i := range maxRootCommits {
		root := strings.TrimSpace(f.gitCommand(t, source, "commit-tree", tree, "-m", "root "+strconv.Itoa(i)))
		f.gitCommand(t, source, "update-ref", "refs/heads/root-"+strconv.Itoa(i), root)
	}
	facts, refusal := Inspect(t.Context(), source, f.home)
	if refusal != folderOK || len(facts.GetRootCommits()) != 0 || !facts.GetRootsUnknown() || facts.FirstCommit != nil {
		t.Fatalf("the inspection of %d roots gave %s with %d roots, unknown %v and first commit %v", maxRootCommits+1,
			refusal, len(facts.GetRootCommits()), facts.GetRootsUnknown(), facts.FirstCommit)
	}
	if held := requireAccepted(t, "the folder", source, nil); len(held) != 0 {
		t.Fatalf("the opened folder holds %d roots, want them unknown", len(held))
	}
}

func TestCheckTargetRefusesAMissingOrWrongTarget(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	root := f.repo(t, "checkout", "main")
	f.commit(t, root, "first")

	for name, target := range map[string]*linkv1.FolderTarget{
		"no target":          nil,
		"an unset kind":      {},
		"the removed kind 2": {Kind: linkv1.FolderTargetKind(2), FolderId: "0b6a9b4e-3f1c-4d2a-9c11-5e7f00a1b2c3"},
		"a workspace":        {Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKSPACE},
	} {
		if err := CheckTarget(t.Context(), root, target); !errors.Is(err, ErrNoTarget) {
			t.Errorf("%s gave %v, want ErrNoTarget", name, err)
		}
		if held, reason, err := OpenAttached(t.Context(), root, target); held != nil || !errors.Is(err, ErrNoTarget) ||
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
	t.Parallel()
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
