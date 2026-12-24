package folders

import (
	"os"
	"path/filepath"
	"testing"
)

// Issue 1783: the release of a reserved checkout requires the .git entry, the Git folder and the
// common folder that the start saw, and still allows new commits.
func TestReservedCheckoutGitIdentityFromStartToRelease(t *testing.T) {
	t.Parallel()
	swap := func(t *testing.T, a, b string) {
		t.Helper()
		parked := a + "-parked"
		renameReservedTestDirectory(t, a, parked)
		renameReservedTestDirectory(t, b, a)
		renameReservedTestDirectory(t, parked, b)
	}

	t.Run("another metadata folder at the same path", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := newReservedSeparateGitCheckout(t, f, "checkout")
		held := requireReservedCheckout(t, root, nil)
		other := newReservedSeparateGitCheckout(t, f, "other")
		otherFirst := f.commit(t, other, "first commit of another repository")
		swap(t, filepath.Join(f.base, "checkout-metadata"), filepath.Join(f.base, "other-metadata"))
		if f.gitCommand(t, root, "rev-parse", "HEAD") != otherFirst {
			t.Fatal("the checkout does not read the moved metadata folder")
		}
		if held.FirstCommitAtRelease(t.Context()) != nil {
			t.Fatal("release reported the first commit of another metadata folder")
		}
	})

	t.Run("an in-tree Git folder swapped", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		held := requireReservedCheckout(t, root, nil)
		other := f.repo(t, "other", "main")
		otherFirst := f.commit(t, other, "first commit of another repository")
		swap(t, filepath.Join(root, ".git"), filepath.Join(other, ".git"))
		if f.gitCommand(t, root, "rev-parse", "HEAD") != otherFirst {
			t.Fatal("the checkout does not read the swapped Git folder")
		}
		if held.FirstCommitAtRelease(t.Context()) != nil {
			t.Fatal("release reported the first commit of a swapped Git folder")
		}
	})

	linkedPair := func(t *testing.T, f checkoutFixture) (main, a, b string) {
		t.Helper()
		main = f.repo(t, "main", "main")
		f.commit(t, main, "main root")
		a, b = filepath.Join(f.base, "wa"), filepath.Join(f.base, "wb")
		f.gitCommand(t, main, "worktree", "add", "--quiet", "--detach", a)
		f.gitCommand(t, a, "checkout", "--quiet", "--orphan", "a")
		f.gitCommand(t, main, "worktree", "add", "--quiet", "--detach", b)
		f.gitCommand(t, b, "checkout", "--quiet", "--orphan", "b")
		return main, a, b
	}

	t.Run("two linked worktrees swapped", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		main, a, b := linkedPair(t, f)
		held := requireReservedCheckout(t, a, nil)
		bFirst := f.commit(t, b, "first commit of the other worktree")
		worktrees := filepath.Join(main, ".git", "worktrees")
		swap(t, filepath.Join(worktrees, "wa"), filepath.Join(worktrees, "wb"))
		// Each metadata folder names its new worktree again, so Git's own relationship holds.
		writeCheckoutFile(t, filepath.Join(worktrees, "wa", "gitdir"), []byte(filepath.Join(a, ".git")+"\n"), 0o600)
		writeCheckoutFile(t, filepath.Join(worktrees, "wb", "gitdir"), []byte(filepath.Join(b, ".git")+"\n"), 0o600)
		if f.gitCommand(t, a, "rev-parse", "HEAD") != bFirst {
			t.Fatal("the worktree does not read the swapped metadata folder")
		}
		if held.FirstCommitAtRelease(t.Context()) != nil {
			t.Fatal("release reported the first commit of another linked worktree")
		}
	})

	t.Run("new commits in a linked worktree are allowed", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		_, a, _ := linkedPair(t, f)
		held := requireReservedCheckout(t, a, nil)
		f.commit(t, a, "first commit after the start")
		f.commit(t, a, "later tip")
		// The first commit is the least root of the repository's local references.
		if got := held.FirstCommitAtRelease(t.Context()); got == nil || *got != f.leastRoot(t, a) {
			t.Fatal("release did not report the first commit of the unchanged linked worktree")
		}
	})

	t.Run("a record without the start's identity still reads the checkout", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		opened := requireReservedCheckout(t, root, nil)
		first := f.commit(t, root, "first commit after the start")
		dir, err := os.Open(root)
		if err != nil {
			t.Fatal("open the checkout again")
		}
		t.Cleanup(func() { _ = dir.Close() })
		rebuilt := &Reserved{Dir: dir, Path: opened.Path, Unborn: true}
		if got := rebuilt.FirstCommitAtRelease(t.Context()); got == nil || *got != first {
			t.Fatal("a checkout rebuilt from a record lost its first commit at release")
		}
	})
}
