package folders

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint5ReservedCheckout(t *testing.T) {
	t.Parallel()
	const (
		changed = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
		missing = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING
	)

	t.Run("committed branch", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "topic")
		first := f.commit(t, root, "first")
		f.commit(t, root, "later tip")
		held := requireReservedCheckout(t, root, &first)
		requireReservedBranch(t, held, "topic", false)
		if held.FirstCommitAtRelease(t.Context()) != nil {
			t.Fatal("release reported a commit for a checkout that opened with history")
		}
	})

	t.Run("detached head", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "topic")
		first := f.commit(t, root, "first")
		tip := f.commit(t, root, "detached tip")
		f.gitCommand(t, root, "checkout", "--quiet", "--detach", tip)
		requireReservedBranch(t, requireReservedCheckout(t, root, &first), "", false)
	})

	// The folder's roots are those of all its local references, so a saved root of any branch
	// matches it (review 2 of issue 2033).
	t.Run("takes the roots of all local references", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		first := f.commit(t, root, "default branch root")
		f.gitCommand(t, root, "update-ref", "refs/remotes/origin/main", first)
		f.gitCommand(t, root, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		f.gitCommand(t, root, "checkout", "--quiet", "--orphan", "topic")
		topicFirst := f.commit(t, root, "checked-out branch root")

		held := requireReservedCheckout(t, root, &first)
		requireReservedBranch(t, held, "topic", false)
		requireReservedCheckout(t, root, &topicFirst)
		other := strings.Repeat("0", 40)
		requireReservedRefusal(t, root, &other, changed)
	})

	t.Run("unborn branch", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		held := requireReservedCheckout(t, root, nil)
		requireReservedBranch(t, held, "main", true)
		if held.FirstCommitAtRelease(t.Context()) != nil {
			t.Fatal("release reported a commit before one existed")
		}
	})

	t.Run("first commit at release", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		held := requireReservedCheckout(t, root, nil)
		first := f.commit(t, root, "first after open")
		f.commit(t, root, "later tip")
		got := held.FirstCommitAtRelease(t.Context())
		if got == nil || *got != first {
			t.Fatal("release did not return the first commit of the held checkout")
		}
		requireReservedCheckout(t, root, got)
	})

	t.Run("no commit evidence from replacement", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		held := requireReservedCheckout(t, root, nil)
		renameReservedTestDirectory(t, root, filepath.Join(f.base, "moved"))
		f.repo(t, "checkout", "main")
		f.commit(t, root, "first commit of replacement")
		if held.FirstCommitAtRelease(t.Context()) != nil {
			t.Fatal("release reported a first commit from the replacement checkout")
		}
	})

	t.Run("Git metadata during verification", func(t *testing.T) {
		t.Parallel()
		for _, check := range []struct {
			name       string
			substitute bool
		}{
			{name: "unchanged"},
			{name: "substituted", substitute: true},
		} {
			t.Run(check.name, func(t *testing.T) {
				t.Parallel()
				t.Run("start", func(t *testing.T) {
					t.Parallel()
					f := newCheckoutFixture(t)
					root := newReservedSeparateGitCheckout(t, f, "checkout")
					first := f.commit(t, root, "original first commit")
					ctx := reservedCheckoutVerificationContext(t, f, root, first, check.substitute)
					held, reason := openWithFirst(ctx, root, &first)
					if held != nil && held.Dir != nil {
						t.Cleanup(func() { _ = held.Dir.Close() })
					}
					if check.substitute {
						if reason != changed || held != nil {
							t.Fatalf("changed Git metadata must refuse the start, got reason %d and checkout present %t", reason, held != nil)
						}
						return
					}
					if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED || held == nil || held.Dir == nil {
						t.Fatalf("unchanged Git metadata must allow the start, got reason %d", reason)
					}
					requireReservedDirectory(t, held.Dir, root)
					requireReservedBranch(t, held, "main", false)
				})

				t.Run("release", func(t *testing.T) {
					t.Parallel()
					f := newCheckoutFixture(t)
					root := newReservedSeparateGitCheckout(t, f, "checkout")
					held := requireReservedCheckout(t, root, nil)
					requireReservedBranch(t, held, "main", true)
					first := f.commit(t, root, "original first commit")
					ctx := reservedCheckoutVerificationContext(t, f, root, first, check.substitute)
					got := held.FirstCommitAtRelease(ctx)
					if check.substitute {
						if got != nil {
							t.Fatal("release reported a first commit after the Git metadata was substituted")
						}
						return
					}
					if got == nil || *got != first {
						t.Fatal("release did not report the first commit from the unchanged Git metadata")
					}
				})
			})
		}
	})

	t.Run("descriptor survives same commit replacement", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		first := f.commit(t, root, "first")
		held := requireReservedCheckout(t, root, &first)
		moved := filepath.Join(f.base, "moved")
		renameReservedTestDirectory(t, root, moved)
		f.gitCommand(t, f.base, "clone", "--quiet", "--template=", "--", moved, root)
		if f.gitCommand(t, root, "rev-parse", "HEAD") != first {
			t.Fatal("the replacement fixture must have the same commit")
		}
		requireReservedDirectory(t, held.Dir, moved)
		heldInfo, err := held.Dir.Stat()
		if err != nil {
			t.Fatal("the held descriptor closed after the rename")
		}
		replacementInfo, err := os.Stat(root)
		if err != nil {
			t.Fatal("stat the replacement fixture")
		}
		if os.SameFile(heldInfo, replacementInfo) {
			t.Fatal("the held descriptor points to the replacement")
		}
	})

	t.Run("same commit symlink redirect", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		first := f.commit(t, root, "first")
		moved := filepath.Join(f.base, "moved")
		moveCheckoutPath(t, root, moved)
		requireReservedRefusal(t, root, &first, changed)
	})

	t.Run("changed first commit in place", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		first := f.commit(t, root, "original root")
		f.gitCommand(t, root, "checkout", "--quiet", "--orphan", "other")
		f.commit(t, root, "different root")
		f.gitCommand(t, root, "branch", "--quiet", "-D", "main")
		requireReservedRefusal(t, root, &first, changed)
	})

	// Under the rule of identity of issue 2033, a saved set or a folder's set that is empty or
	// unknown accepts the other side, so these three checkouts open.
	t.Run("committed checkout saved without a commit", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		f.commit(t, root, "first")
		requireReservedCheckout(t, root, nil)
	})

	t.Run("unborn checkout saved with a commit", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		committed := f.repo(t, "committed", "main")
		first := f.commit(t, committed, "first")
		root := f.repo(t, "checkout", "main")
		requireReservedCheckout(t, root, &first)
	})

	t.Run("shallow history with saved roots", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		f.commit(t, root, "unavailable root")
		tip := f.commit(t, root, "shallow boundary")
		writeCheckoutFile(t, filepath.Join(root, ".git", "shallow"), []byte(tip+"\n"), 0o600)
		other := strings.Repeat("0", 40)
		requireReservedCheckout(t, root, &other)
	})

	t.Run("missing checkout", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		first := f.commit(t, root, "first")
		renameReservedTestDirectory(t, root, filepath.Join(f.base, "moved"))
		requireReservedRefusal(t, root, &first, missing)
	})

	t.Run("nested directory is not the checkout root", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := f.repo(t, "checkout", "main")
		first := f.commit(t, root, "first")
		nested := filepath.Join(root, "nested")
		makeCheckoutDir(t, nested)
		requireReservedRefusal(t, nested, &first, changed)
	})

	t.Run("unusable path", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "invalid\x00path")
		requireReservedRefusal(t, path, nil, changed)
	})

	t.Run("canonical creation root", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		configured := filepath.Join(f.base, "configured")
		root := filepath.Join(f.base, "root")
		makeCheckoutDir(t, root)
		linkCheckoutPath(t, root, configured)
		dir, canonical, err := OpenRepositoryRoot(t.Context(), configured)
		if dir != nil {
			t.Cleanup(func() { _ = dir.Close() })
		}
		if err != nil || dir == nil || canonical != root {
			t.Fatal("opening the configured root did not return its canonical path and descriptor")
		}
		moved := filepath.Join(f.base, "moved")
		renameReservedTestDirectory(t, root, moved)
		makeCheckoutDir(t, root)
		requireReservedDirectory(t, dir, moved)
	})

	t.Run("creation root must be a directory", func(t *testing.T) {
		t.Parallel()
		f := newCheckoutFixture(t)
		root := filepath.Join(f.base, "configured")
		writeCheckoutFile(t, root, nil, 0o600)
		dir, _, err := OpenRepositoryRoot(t.Context(), root)
		if dir != nil {
			t.Cleanup(func() { _ = dir.Close() })
		}
		if err == nil || dir != nil {
			t.Fatal("opening a file as the creation root must fail without a descriptor")
		}
	})
}

// Another worktree of the repository commits while a start reads the checkout. The folder is the same,
// so the start opens it. A folder whose references never rest is still refused (issue 2954).
func TestReservedCheckoutOutlivesAnotherWorktreesCommit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		commits int
		opens   bool
	}{
		{"one commit", 1, true},
		{"a commit in every read", reservedCheckoutReads, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newCheckoutFixture(t)
			root := f.repo(t, "checkout", "main")
			first := f.commit(t, root, "first")
			other := filepath.Join(f.base, "other")
			f.gitCommand(t, root, "worktree", "add", "--quiet", "-b", "other", other)
			reads := 0
			ctx := context.WithValue(t.Context(), reservedCheckoutBeforeVerifyKey{}, func() {
				reads++
				if reads <= test.commits {
					f.commit(t, other, "another agent's commit")
				}
			})
			held, reason := openWithFirst(ctx, root, &first)
			if held != nil {
				t.Cleanup(func() { _ = held.Dir.Close() })
			}
			if (held != nil) != test.opens {
				t.Fatalf("after %d reads the checkout opened: %t, reason %s", reads, held != nil, reason)
			}
		})
	}
}

func newReservedSeparateGitCheckout(t *testing.T, f checkoutFixture, name string) string {
	t.Helper()
	root := filepath.Join(f.base, name)
	makeCheckoutDir(t, root)
	f.gitCommand(t, root, "init", "--quiet", "--template=", "--initial-branch=main",
		"--separate-git-dir", filepath.Join(f.base, name+"-metadata"))
	return root
}

func reservedCheckoutVerificationContext(t *testing.T, f checkoutFixture, root, first string, substitute bool) context.Context {
	t.Helper()
	var replacement, replacementFirst string
	if substitute {
		replacement = newReservedSeparateGitCheckout(t, f, "replacement")
		replacementFirst = f.commit(t, replacement, "different first commit")
		if replacementFirst == first {
			t.Fatal("the fixture needs repositories with distinct first commits")
		}
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		t.Fatal("stat the original fixture working directory")
	}
	called := false
	t.Cleanup(func() {
		if !called {
			t.Error("the reserved checkout did not reach the final verification checkpoint")
		}
	})
	return context.WithValue(t.Context(), reservedCheckoutBeforeVerifyKey{}, func() {
		if called {
			t.Fatal("the final verification checkpoint ran more than once")
		}
		called = true
		if f.gitCommand(t, root, "rev-parse", "HEAD") != first {
			t.Fatal("the checkout did not point to the original commit at the checkpoint")
		}
		if !substitute {
			return
		}
		if err := os.Rename(filepath.Join(replacement, ".git"), filepath.Join(root, ".git")); err != nil {
			t.Fatal("substitute the fixture Git directory pointer")
		}
		current, err := os.Stat(root)
		if err != nil || !os.SameFile(rootInfo, current) {
			t.Fatal("the substitution must keep the original working directory in place")
		}
		if f.gitCommand(t, root, "rev-parse", "HEAD") != replacementFirst {
			t.Fatal("the checkout did not point to the replacement commit after substitution")
		}
	})
}

func renameReservedTestDirectory(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal("rename the reserved fixture directory")
	}
}

func requireReservedCheckout(t *testing.T, path string, firstCommit *string) *Reserved {
	t.Helper()
	held, reason := openWithFirst(t.Context(), path, firstCommit)
	if held != nil && held.Dir != nil {
		t.Cleanup(func() { _ = held.Dir.Close() })
	}
	if reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED || held == nil || held.Dir == nil {
		t.Fatalf("opening the checkout did not return a held directory, reason %d", reason)
	}
	if held.Path != path {
		t.Fatal("the held checkout path differs from the saved path")
	}
	requireReservedDirectory(t, held.Dir, path)
	return held
}

func requireReservedDirectory(t *testing.T, dir *os.File, path string) {
	t.Helper()
	opened, err := dir.Stat()
	if err != nil {
		t.Fatal("stat the held directory descriptor")
	}
	named, err := os.Stat(path)
	if err != nil {
		t.Fatal("stat the named fixture directory")
	}
	if !opened.IsDir() || !os.SameFile(opened, named) {
		t.Fatal("the descriptor does not hold the expected physical directory")
	}
}

func requireReservedBranch(t *testing.T, held *Reserved, branch string, unborn bool) {
	t.Helper()
	if held.Unborn != unborn {
		t.Errorf("unborn is %t, want %t", held.Unborn, unborn)
	}
	if branch == "" {
		if held.Branch != nil {
			t.Fatal("a detached checkout reported a branch")
		}
	} else if held.Branch == nil || *held.Branch != branch {
		t.Fatal("the checkout did not report its checked-out branch")
	}
}

func requireReservedRefusal(t *testing.T, path string, firstCommit *string, want linkv1.AgentReportReason) {
	t.Helper()
	held, reason := openWithFirst(t.Context(), path, firstCommit)
	if held != nil && held.Dir != nil {
		t.Cleanup(func() { _ = held.Dir.Close() })
	}
	if held != nil || reason != want {
		t.Fatalf("refused with reason %d and checkout present %t, want reason %d without a checkout", reason, held != nil, want)
	}
}

// openWithFirst opens the checkout at path for an attached target whose saved set is the one root
// firstCommit, or no root.
func openWithFirst(ctx context.Context, path string, firstCommit *string) (*Reserved, linkv1.AgentReportReason) {
	var roots []string
	if firstCommit != nil {
		roots = []string{*firstCommit}
	}
	held, reason, _ := OpenAttached(ctx, path, &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, RootCommits: roots})
	return held, reason
}
