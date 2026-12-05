package folders

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "folder-init" {
		os.Exit(InitRepositoryMain())
	}
	os.Exit(m.Run())
}

const (
	repositoryOK         = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_UNSPECIFIED
	repositoryBadPath    = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE
	repositoryExists     = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS
	repositoryUnreadable = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NOT_READABLE
	repositoryInitFailed = linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_INITIALIZATION_FAILED
)

var errRepositoryFixture = errors.New("repository fixture interrupted")

func TestSprint5MakeRepository(t *testing.T) {
	for _, tc := range []struct {
		label, name string
		alias       bool
	}{
		{label: "canonical direct child", name: "Repo-9._next", alias: true},
		{label: "one byte name", name: "r"},
		{label: "128 byte name", name: strings.Repeat("n", 128)},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f, root, opts := newMakeRepositoryFixture(t)
			configured := root
			if tc.alias {
				configured = filepath.Join(f.base, "root-alias")
				linkCheckoutPath(t, root, configured)
			}
			facts, refusal, err := makeRepositoryForTest(t, configured, root, tc.name, opts)
			if facts == nil || refusal != repositoryOK || err != nil {
				t.Fatalf("creation did not return verified facts (present %t, refusal %s, error %T)", facts != nil, refusal, err)
			}
			requireRepositoryEntries(t, root, tc.name)
			repo := filepath.Join(root, tc.name)
			requireUnbornRepository(t, f, repo)
			requireUnbornRepositoryFacts(t, facts, repo)
		})
	}

	t.Run("descriptor handoff survives a path replacement", func(t *testing.T) {
		f, root, _ := newMakeRepositoryFixture(t)
		dir, err := os.Open(root)
		if err != nil {
			t.Fatalf("open the fixture directory: %T", err)
		}
		defer dir.Close()
		moved := filepath.Join(f.base, "held")
		renameReservedTestDirectory(t, root, moved)
		makeCheckoutDir(t, root)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		if err := runRepositoryInitFixture(ctx, dir); err != nil {
			t.Fatalf("initialize through the held directory: %T", err)
		}
		requireRepositoryEntries(t, moved, ".git")
		requireUnbornRepository(t, f, moved)
		requireRepositoryEntries(t, root)
	})

	t.Run("invalid names", func(t *testing.T) {
		for _, tc := range []struct{ label, name string }{
			{"empty", ""},
			{"dot", "."},
			{"parent", ".."},
			{"escapes the root", "../escaped"},
			{"nested", "nested/child"},
			{"backslash", `nested\child`},
			{"space", "two words"},
			{"non ASCII", "café"},
			{"invalid byte", "\xff"},
			{"zero byte", "a\x00b"},
			{"129 byte name", strings.Repeat("n", 129)},
		} {
			t.Run(tc.label, func(t *testing.T) {
				f, root, opts := newMakeRepositoryFixture(t)
				guard := filepath.Join(f.base, "outside")
				writeCheckoutFile(t, guard, []byte("outside"), 0o600)
				requireRepositoryPreflightRefusal(t, root, root, tc.name, opts, repositoryBadPath)
				requireRepositoryEntries(t, root)
				requireCheckoutAbsent(t, filepath.Join(f.base, "escaped"))
				if string(readCheckoutFile(t, guard)) != "outside" {
					t.Error("validation changed the outside control")
				}
			})
		}
	})

	t.Run("occupied entries", func(t *testing.T) {
		for _, kind := range []string{"file", "directory", "symlink", "dangling symlink"} {
			t.Run(kind, func(t *testing.T) {
				f, root, opts := newMakeRepositoryFixture(t)
				const name = "occupied"
				entry := filepath.Join(root, name)
				outside := filepath.Join(f.base, "outside")
				writeCheckoutFile(t, outside, []byte("outside"), 0o600)
				var target string
				switch kind {
				case "file":
					writeCheckoutFile(t, entry, []byte("occupied"), 0o600)
				case "directory":
					makeCheckoutDir(t, entry)
					writeCheckoutFile(t, filepath.Join(entry, "marker"), []byte("occupied"), 0o600)
				case "symlink":
					target = outside
				case "dangling symlink":
					target = filepath.Join(f.base, "missing")
				}
				if target != "" {
					linkCheckoutPath(t, target, entry)
				}
				tree := checkoutTree(t, root)
				facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
				requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryExists)
				requireCheckoutTree(t, root, tree)
				if target != "" {
					got, err := os.Readlink(entry)
					if err != nil || got != target {
						t.Error("creation changed an occupied symbolic link")
					}
				}
				requireCheckoutAbsent(t, filepath.Join(f.base, "missing"))
				if string(readCheckoutFile(t, outside)) != "outside" {
					t.Error("creation changed the outside control")
				}
			})
		}
	})

	t.Run("different expected root", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		other := filepath.Join(f.base, "other")
		makeCheckoutDir(t, other)
		requireRepositoryPreflightRefusal(t, root, other, "repo", opts, repositoryBadPath)
		requireRepositoryEntries(t, root)
		requireRepositoryEntries(t, other)
	})

	t.Run("noncanonical expected root", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		alias := filepath.Join(f.base, "root-alias")
		linkCheckoutPath(t, root, alias)
		requireRepositoryPreflightRefusal(t, alias, alias, "repo", opts, repositoryBadPath)
		requireRepositoryEntries(t, root)
	})

	t.Run("unreadable root", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("an unprivileged account is needed to test an unreadable repository root")
		}
		_, root, opts := newMakeRepositoryFixture(t)
		if err := os.Chmod(root, 0); err != nil {
			t.Fatalf("make the fixture root unreadable: %T", err)
		}
		defer func() {
			if err := os.Chmod(root, 0o700); err != nil {
				t.Errorf("restore fixture root permissions: %T", err)
			}
		}()
		requireRepositoryPreflightRefusal(t, root, root, "repo", opts, repositoryUnreadable)
	})

	t.Run("screens name and final path before initialization", func(t *testing.T) {
		for _, field := range []string{"name", "joined path"} {
			t.Run(field, func(t *testing.T) {
				_, root, opts := newMakeRepositoryFixture(t)
				const name = "repo"
				blocked := name
				if field == "joined path" {
					blocked = filepath.Join(root, name)
				}
				opts.SafeKey = func(value string) bool { return value != blocked }
				requireRepositoryPreflightRefusal(t, root, root, name, opts, repositoryBadPath)
				requireRepositoryEntries(t, root)
			})
		}
	})

	t.Run("joined path byte limit", func(t *testing.T) {
		f, _, opts := newMakeRepositoryFixture(t)
		dir, err := os.OpenRoot(f.base)
		if err != nil {
			t.Fatalf("open the path limit fixture: %T", err)
		}
		defer dir.Close()
		relative := ""
		for remaining := testResolvedPathBytes - len(f.base) - len("/r"); remaining > 0; {
			step := min(remaining, 241)
			if remaining-step == 1 {
				step--
			}
			component := strings.Repeat("ø", (step-1)/2) + strings.Repeat("d", (step-1)%2)
			relative = filepath.Join(relative, component)
			remaining -= step
		}
		requireDeepCheckoutFixture(t, dir.MkdirAll(relative, 0o700))
		root := filepath.Join(f.base, relative)
		t.Run("at limit", func(t *testing.T) {
			child := filepath.Join(relative, "r")
			requireDeepCheckoutFixture(t, dir.Mkdir(child, 0o700))
			if err := dir.Remove(child); err != nil {
				t.Fatalf("remove the path limit probe: %T", err)
			}
			initialized := false
			initOpts := opts
			initOpts.InitGit = func(context.Context, *os.File) error {
				initialized = true
				return errRepositoryFixture
			}
			facts, refusal, err := makeRepositoryForTest(t, root, root, "r", initOpts)
			requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryInitFailed)
			if !initialized {
				t.Error("a path at the byte limit did not reach initialization")
			}
			if _, err := dir.Lstat(child); !errors.Is(err, fs.ErrNotExist) {
				t.Error("the boundary check left a final entry")
			}
		})
		t.Run("one byte over", func(t *testing.T) {
			requireRepositoryPreflightRefusal(t, root, root, "rr", opts, repositoryBadPath)
			if _, err := dir.Lstat(filepath.Join(relative, "rr")); !errors.Is(err, fs.ErrNotExist) {
				t.Error("the boundary check left a final entry")
			}
		})
	})
}

func TestSprint5MakeRepositoryAmbiguity(t *testing.T) {
	const name = "repo"
	t.Run("verified Git failure", func(t *testing.T) {
		_, root, opts := newMakeRepositoryFixture(t)
		wrotePartial := false
		opts.InitGit = func(_ context.Context, dir *os.File) error {
			err := unix.Mkdirat(int(dir.Fd()), "partial", 0o700)
			wrotePartial = err == nil
			return errors.Join(err, errRepositoryFixture)
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryInitFailed)
		if !wrotePartial {
			t.Error("the simulated Git failure did not leave partial staging contents")
		}
		requireRepositoryEntries(t, root)
	})

	t.Run("expiry at the final clock check", func(t *testing.T) {
		_, root, opts := newMakeRepositoryFixture(t)
		staged, expired, checkedAfterStaging := false, false, false
		opts.InitGit = func(ctx context.Context, dir *os.File) error {
			err := runRepositoryInitFixture(ctx, dir)
			staged = err == nil
			return err
		}
		opts.BeforeRootRecheck = func(context.Context) error {
			expired = true
			return nil
		}
		opts.CanPublish = func() bool {
			if expired && staged {
				_, err := os.Lstat(filepath.Join(root, name))
				checkedAfterStaging = errors.Is(err, fs.ErrNotExist)
			}
			return !expired
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		if facts != nil || refusal != repositoryOK || !errors.Is(err, ErrRepositoryExpired) {
			t.Fatalf("expected expiry without facts or a fixed refusal (present %t, refusal %s, error %T)", facts != nil, refusal, err)
		}
		if !checkedAfterStaging {
			t.Error("the final clock check did not run after initialization and before publication")
		}
		requireRepositoryEntries(t, root)
	})

	t.Run("aborts on prepublication callback error", func(t *testing.T) {
		_, root, opts := newMakeRepositoryFixture(t)
		called := false
		opts.BeforeRootRecheck = func(context.Context) error {
			called = true
			return errRepositoryFixture
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		if !called || facts != nil || (refusal == repositoryOK && err == nil) {
			t.Fatalf("creation did not abort at the checkpoint (called %t, facts present %t, refusal %s, error %T)", called, facts != nil, refusal, err)
		}
		requireRepositoryEntries(t, root)
	})

	t.Run("root moved before publication", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		moved := filepath.Join(f.base, "moved")
		opts.BeforeRootRecheck = func(context.Context) error { return moveRepositoryRoot(root, moved) }
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryBadPath)
		requireRepositoryEntries(t, root)
		requireRepositoryEntries(t, moved)
	})

	t.Run("staging entry replaced before publication", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		var staged fs.FileInfo
		var replacement string
		opts.InitGit = func(ctx context.Context, dir *os.File) error {
			var err error
			staged, err = dir.Stat()
			if err != nil {
				return err
			}
			return runRepositoryInitFixture(ctx, dir)
		}
		opts.BeforeRootRecheck = func(context.Context) error {
			entries, err := os.ReadDir(root)
			if err != nil {
				return err
			}
			for _, entry := range entries {
				info, err := entry.Info()
				if err != nil {
					return err
				}
				if staged != nil && os.SameFile(staged, info) {
					replacement = filepath.Join(root, entry.Name())
					if err := moveRepositoryRoot(replacement, filepath.Join(f.base, "moved-stage")); err != nil {
						return err
					}
					return os.WriteFile(filepath.Join(replacement, "marker"), []byte("replacement"), 0o600)
				}
			}
			return errRepositoryFixture
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryBadPath)
		if replacement == "" || string(readCheckoutFile(t, filepath.Join(replacement, "marker"))) != "replacement" {
			t.Fatal("creation did not preserve the replacement staging entry")
		}
		requireRepositoryEntries(t, root, filepath.Base(replacement))
	})

	t.Run("concurrent creator wins exclusive publication", func(t *testing.T) {
		_, root, opts := newMakeRepositoryFixture(t)
		final := filepath.Join(root, name)
		var competitor *os.File
		var competitorErr error
		ready := false
		t.Cleanup(func() {
			if competitor != nil {
				_ = competitor.Close()
			}
		})
		opts.BeforeRootRecheck = func(context.Context) error {
			ready = true
			return nil
		}
		opts.CanPublish = func() bool {
			if ready && competitor == nil {
				competitorErr = os.Mkdir(final, 0o700)
				if competitorErr == nil {
					competitor, competitorErr = os.Open(final)
				}
			}
			return competitorErr == nil
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		if competitorErr != nil {
			t.Fatalf("create the competing fixture directory: %T", competitorErr)
		}
		if competitor == nil {
			t.Fatal("creation did not reach the competing creator checkpoint")
		}
		old, oldErr := competitor.Stat()
		current, currentErr := os.Lstat(final)
		if oldErr != nil || currentErr != nil || !os.SameFile(old, current) {
			t.Error("publication replaced the competing directory")
		}
		requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryExists)
		requireRepositoryEntries(t, final)
		requireRepositoryEntries(t, root, name)
	})

	t.Run("published before observation was interrupted", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		final := filepath.Join(root, name)
		visible := false
		opts.AfterPublish = func(context.Context) error {
			info, err := os.Lstat(final)
			visible = err == nil && info.IsDir()
			return errRepositoryFixture
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireUnknownRepositoryOutcome(t, facts, refusal, err)
		if !visible {
			t.Error("the postpublication checkpoint did not observe the final directory")
		}
		requireRepositoryEntries(t, root, name)
		requireInspectableRepository(t, f, final)
	})

	t.Run("root moved after publication", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		moved := filepath.Join(f.base, "moved")
		opts.AfterPublish = func(context.Context) error { return moveRepositoryRoot(root, moved) }
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireUnknownRepositoryOutcome(t, facts, refusal, err)
		requireRepositoryEntries(t, root)
		requireRepositoryEntries(t, moved, name)
		requireInspectableRepository(t, f, filepath.Join(moved, name))
	})

	t.Run("published child replaced before verification", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		final := filepath.Join(root, name)
		moved := filepath.Join(f.base, "moved")
		replacement := f.repo(t, "replacement", "main")
		opts.AfterPublish = func(context.Context) error {
			if err := os.Rename(final, moved); err != nil {
				return err
			}
			return os.Rename(replacement, final)
		}
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireUnknownRepositoryOutcome(t, facts, refusal, err)
		requireRepositoryEntries(t, root, name)
		requireInspectableRepository(t, f, moved)
		requireInspectableRepository(t, f, final)
	})
}

func newMakeRepositoryFixture(t *testing.T) (checkoutFixture, string, RepositoryOptions) {
	t.Helper()
	f := newCheckoutFixture(t)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatalf("clear an inherited Git setting: %T", err)
			}
		}
	}
	t.Setenv("PATH", filepath.Dir(f.git))
	template := filepath.Join(f.home, "template")
	makeCheckoutDir(t, template)
	writeCheckoutFile(t, filepath.Join(template, "fixture-template"), nil, 0o600)
	writeCheckoutFile(t, filepath.Join(f.home, ".gitconfig"),
		[]byte("[init]\n\tdefaultBranch = other\n\ttemplateDir = ~/template\n"), 0o600)
	root := filepath.Join(f.base, "repositories")
	makeCheckoutDir(t, root)
	return f, root, RepositoryOptions{
		SafeKey:    func(string) bool { return true },
		InitGit:    runRepositoryInitFixture,
		CanPublish: func() bool { return true },
	}
}

func runRepositoryInitFixture(ctx context.Context, dir *os.File) error {
	info, err := dir.Stat()
	if err != nil {
		return err
	}
	if info.Mode().Perm()&0o077 != 0 {
		return errors.New("the staging directory is not private")
	}
	helper, err := os.Executable()
	if err != nil {
		return err
	}
	return RunRepositoryInit(ctx, helper, dir)
}

func makeRepositoryForTest(t *testing.T, configured, expected, name string, opts RepositoryOptions) (*linkv1.FolderFacts, linkv1.RepositoryRefusal, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	command := &linkv1.MakeRepository{
		OperationId:  "00000000-0000-7000-8000-000000000001",
		ExpectedRoot: expected,
		Name:         name,
	}
	return MakeRepository(ctx, configured, command, opts)
}

func requireRepositoryPreflightRefusal(t *testing.T, configured, expected, name string, opts RepositoryOptions, want linkv1.RepositoryRefusal) {
	t.Helper()
	initialized := false
	opts.InitGit = func(context.Context, *os.File) error {
		initialized = true
		return errRepositoryFixture
	}
	facts, refusal, err := makeRepositoryForTest(t, configured, expected, name, opts)
	if initialized {
		t.Error("creation reached initialization before refusing the input")
	}
	requireMakeRepositoryRefusal(t, facts, refusal, err, want)
}

func requireMakeRepositoryRefusal(t *testing.T, facts *linkv1.FolderFacts, refusal linkv1.RepositoryRefusal, err error, want linkv1.RepositoryRefusal) {
	t.Helper()
	if facts != nil || refusal != want || err != nil {
		t.Fatalf("expected %s alone (facts present %t, refusal %s, error %T)", want, facts != nil, refusal, err)
	}
}

func requireUnknownRepositoryOutcome(t *testing.T, facts *linkv1.FolderFacts, refusal linkv1.RepositoryRefusal, err error) {
	t.Helper()
	if facts != nil || refusal != repositoryOK || err == nil || errors.Is(err, ErrRepositoryExpired) {
		t.Fatalf("expected unknown without facts or a fixed refusal (present %t, refusal %s, error %T)", facts != nil, refusal, err)
	}
}

func requireRepositoryEntries(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(names) {
		t.Fatalf("unexpected number of entries in the fixture directory (got %d, want %d, error %T)", len(entries), len(names), err)
	}
	for i, entry := range entries {
		if entry.Name() != names[i] {
			t.Fatal("the fixture directory contains an unexpected name")
		}
	}
}

func requireUnbornRepository(t *testing.T, f checkoutFixture, path string) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		t.Fatalf("the new repository is not a direct child directory (error %T)", err)
	}
	if head := readCheckoutFile(t, filepath.Join(path, ".git", "HEAD")); string(head) != "ref: refs/heads/main\n" {
		t.Error("the new repository does not point HEAD to main")
	}
	requireCheckoutAbsent(t, filepath.Join(path, ".git", "fixture-template"))
	if f.gitCommand(t, path, "for-each-ref", "--format=%(refname)") != "" {
		t.Error("the new repository already has references")
	}
	if f.gitCommand(t, path, "remote") != "" {
		t.Error("the new repository has a configured remote")
	}
	if f.gitCommand(t, path, "status", "--porcelain=v1", "--untracked-files=all") != "" {
		t.Error("the new repository worktree is not clean")
	}
}

func requireUnbornRepositoryFacts(t *testing.T, facts *linkv1.FolderFacts, path string) {
	t.Helper()
	if facts.GetResolvedPath() != path || facts.GetName() != filepath.Base(path) {
		t.Error("creation facts do not identify the canonical direct child")
	}
	checkoutBranches(t, facts, "main", "main", "")
	if !facts.GetClean() || facts.Remote != nil || facts.GetRemoteOmitted() {
		t.Error("creation facts do not describe a clean repository without an origin")
	}
}

func requireInspectableRepository(t *testing.T, f checkoutFixture, path string) {
	t.Helper()
	facts, refusal := Inspect(t.Context(), path, f.home, Look{})
	if facts == nil || refusal != folderOK {
		t.Fatalf("ordinary folder inspection could not attach the published repository (refusal %s)", refusal)
	}
	requireUnbornRepositoryFacts(t, facts, path)
}

func moveRepositoryRoot(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	return os.Mkdir(from, 0o700)
}

func TestSprint5MakeRepositoryLongPath(t *testing.T) {
	_, base, opts := newMakeRepositoryFixture(t)
	const name = "repo"
	const length = 6005
	dir, err := os.OpenRoot(base)
	if err != nil {
		t.Fatalf("open the long path fixture: %T", err)
	}
	defer dir.Close()

	var relative string
	for remaining := length - len(base) - len("/"+name); remaining > 0; {
		step := min(remaining, 241)
		if remaining-step == 1 {
			step--
		}
		relative = filepath.Join(relative, strings.Repeat("d", step-1))
		remaining -= step
	}
	if err := dir.MkdirAll(relative, 0o700); errors.Is(err, unix.ENAMETOOLONG) {
		t.Skip("the filesystem cannot create the long repository root")
	} else if err != nil {
		t.Fatalf("create the long repository root: %T", err)
	}
	root := filepath.Join(base, relative)
	path := filepath.Join(root, name)
	if len(path) != length {
		t.Fatal("the long repository fixture has the wrong path length")
	}
	held, err := dir.OpenRoot(relative)
	if err != nil {
		t.Fatalf("open the long repository root: %T", err)
	}
	defer held.Close()
	if err := held.Mkdir(name, 0o700); err != nil {
		t.Fatalf("create a child through the held long root: %T", err)
	}
	if err := held.Remove(name); err != nil {
		t.Fatalf("remove the long path probe: %T", err)
	}

	facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
	if facts == nil || refusal != repositoryOK || err != nil {
		t.Fatalf("real initialization did not publish at the long path (facts present %t, refusal %s, error %T)", facts != nil, refusal, err)
	}
	requireUnbornRepositoryFacts(t, facts, path)
	tree := held.FS()
	entries, err := fs.ReadDir(tree, ".")
	if err != nil || len(entries) != 1 || entries[0].Name() != name || !entries[0].IsDir() {
		t.Fatalf("the long root does not contain exactly the published directory (entries %d, error %T)", len(entries), err)
	}
	// The metadata reader can resolve a home-relative path within the typed input limit.
	_, inspected, inspectRefusal := readCheckout(t.Context(), "~/"+name, root)
	if inspected == nil || inspectRefusal != folderOK {
		t.Fatalf("inspection could not read the published long repository (refusal %s)", inspectRefusal)
	}
	if inspected.GetResolvedPath() != path || inspected.GetName() != name {
		t.Error("inspection did not identify the published long repository")
	}
	checkoutBranches(t, inspected, "main", "main", "")
	if inspected.Remote != nil || inspected.GetRemoteOmitted() {
		t.Error("inspection did not find a repository without an origin")
	}
	entries, err = fs.ReadDir(tree, name)
	if err != nil || len(entries) != 1 || entries[0].Name() != ".git" || !entries[0].IsDir() {
		t.Fatalf("the long repository worktree is not empty (entries %d, error %T)", len(entries), err)
	}
	if _, err := fs.Stat(tree, name+"/.git/index"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the new long repository has an index or cannot be inspected (error %T)", err)
	}
}

func TestSprint5MakeRepositoryRootRecheck(t *testing.T) {
	const name = "repo"
	t.Run("root no longer readable", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("an unprivileged account is needed to test an unreadable repository root")
		}
		_, root, opts := newMakeRepositoryFixture(t)
		var chmodErr error
		changed := false
		opts.BeforeRootRecheck = func(context.Context) error {
			chmodErr = os.Chmod(root, 0o300)
			changed = chmodErr == nil
			return chmodErr
		}
		t.Cleanup(func() {
			if err := os.Chmod(root, 0o700); err != nil {
				t.Errorf("restore fixture root permissions: %T", err)
			}
		})
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		if !changed {
			t.Fatalf("the root did not lose read access at the checkpoint (error %T)", chmodErr)
		}
		if err := os.Chmod(root, 0o700); err != nil {
			t.Fatalf("restore fixture root permissions: %T", err)
		}
		requireRepositoryEntries(t, root)
		requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryUnreadable)
	})

	t.Run("root identity changed", func(t *testing.T) {
		f, root, opts := newMakeRepositoryFixture(t)
		moved := filepath.Join(f.base, "moved")
		opts.BeforeRootRecheck = func(context.Context) error { return moveRepositoryRoot(root, moved) }
		facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
		requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryBadPath)
		requireRepositoryEntries(t, root)
		requireRepositoryEntries(t, moved)
	})

	t.Run("context cancelled", func(t *testing.T) {
		_, root, opts := newMakeRepositoryFixture(t)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		reached := false
		opts.BeforeRootRecheck = func(context.Context) error {
			reached = true
			cancel()
			return nil
		}
		command := &linkv1.MakeRepository{
			OperationId:  "00000000-0000-7000-8000-000000000001",
			ExpectedRoot: root,
			Name:         name,
		}
		facts, refusal, err := MakeRepository(ctx, root, command, opts)
		if !reached {
			t.Fatal("creation did not reach the root recheck checkpoint")
		}
		requireRepositoryEntries(t, root)
		requireUnknownRepositoryOutcome(t, facts, refusal, err)
	})
}

func TestSprint5MakeRepositoryStageSetup(t *testing.T) {
	for _, label := range []string{"open failed", "validation failed", "ownership unproved"} {
		t.Run(label, func(t *testing.T) {
			f, root, opts := newMakeRepositoryFixture(t)
			var reached, initialized bool
			var setupErr error
			var replacement fs.FileInfo
			var stageName string
			opts.BeforeStageOpen = func(parent int, name string) error {
				var info unix.Stat_t
				setupErr = unix.Fstatat(parent, name, &info, unix.AT_SYMLINK_NOFOLLOW)
				if setupErr != nil {
					return setupErr
				}
				reached = info.Mode&unix.S_IFMT == unix.S_IFDIR
				stageName = name
				switch label {
				case "open failed":
					return unix.EACCES
				case "validation failed":
					setupErr = unix.Fchmodat(parent, name, 0o755, 0)
					return setupErr
				default:
					path := filepath.Join(root, name)
					setupErr = moveRepositoryRoot(path, filepath.Join(f.base, "moved-stage"))
					if setupErr == nil {
						replacement, setupErr = os.Lstat(path)
					}
					return errors.Join(unix.EACCES, setupErr)
				}
			}
			opts.InitGit = func(context.Context, *os.File) error {
				initialized = true
				return errRepositoryFixture
			}
			facts, refusal, err := makeRepositoryForTest(t, root, root, "repo", opts)
			if !reached || setupErr != nil {
				t.Fatalf("the stage setup fault did not reach a newly created directory (error %T)", setupErr)
			}
			if initialized || facts != nil || (refusal == repositoryOK && err == nil) || errors.Is(err, ErrRepositoryExpired) {
				t.Fatalf("creation did not stop during stage setup (initialized %t, facts present %t, refusal %s, error %T)", initialized, facts != nil, refusal, err)
			}
			if label == "ownership unproved" {
				current, err := os.Lstat(filepath.Join(root, stageName))
				if err != nil || !os.SameFile(replacement, current) {
					t.Fatalf("cleanup did not preserve the unowned directory (error %T)", err)
				}
				requireRepositoryEntries(t, root, stageName)
			} else {
				requireRepositoryEntries(t, root)
			}
		})
	}
}

func TestSprint5MakeRepositoryFlushesPublication(t *testing.T) {
	for _, tc := range []struct{ label, fail string }{
		{label: "both directory flushes"},
		{label: "child flush failed", fail: "child"},
		{label: "root flush failed", fail: "root"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			f, root, opts := newMakeRepositoryFixture(t)
			const name = "repo"
			final := filepath.Join(root, name)
			var rootFlushed, childFlushed, failed bool
			opts.SyncDirectory = func(dir *os.File) error {
				info, err := dir.Stat()
				rootInfo, rootErr := os.Lstat(root)
				childInfo, childErr := os.Lstat(final)
				if err != nil || rootErr != nil || childErr != nil {
					t.Error("the flush did not use a published directory or its root")
					return errRepositoryFixture
				}
				var target string
				switch {
				case os.SameFile(info, childInfo):
					target = "child"
				case os.SameFile(info, rootInfo):
					target = "root"
				default:
					t.Error("the flush used an unrelated directory")
					return errRepositoryFixture
				}
				if target == tc.fail {
					failed = true
					return errRepositoryFixture
				}
				if err := dir.Sync(); err != nil {
					t.Errorf("flush the fixture directory: %T", err)
					return err
				}
				if target == "child" {
					childFlushed = true
				} else {
					rootFlushed = true
				}
				return nil
			}
			facts, refusal, err := makeRepositoryForTest(t, root, root, name, opts)
			if tc.fail == "" {
				if !rootFlushed || !childFlushed {
					t.Error("creation returned before flushing both published directories")
				}
				if facts == nil || refusal != repositoryOK || err != nil {
					t.Fatalf("creation did not return verified facts (present %t, refusal %s, error %T)", facts != nil, refusal, err)
				}
				requireUnbornRepositoryFacts(t, facts, final)
			} else {
				if !failed {
					t.Error("creation did not reach the injected flush failure")
				}
				requireUnknownRepositoryOutcome(t, facts, refusal, err)
			}
			requireRepositoryEntries(t, root, name)
			requireInspectableRepository(t, f, final)
		})
	}
}

// Issue 1738: the caller of the folder-init helper owns the helper's scratch folder, so a helper
// that is stopped after a timeout leaves no folder behind.
func TestRepositoryInitScratchRemovedAfterStop(t *testing.T) {
	base := t.TempDir()
	record := filepath.Join(base, "scratch-path")
	helper := filepath.Join(base, "helper.sh")
	script := "#!/bin/sh\n" +
		"[ -n \"$" + repositoryInitScratchVariable + "\" ] && mkdir \"$" + repositoryInitScratchVariable + "/.git\"\n" +
		"printf '%s' \"$" + repositoryInitScratchVariable + "\" > '" + record + ".partial'\n" +
		"mv '" + record + ".partial' '" + record + "'\n" +
		"exec sleep 60\n"
	if err := os.WriteFile(helper, []byte(script), 0o700); err != nil {
		t.Fatal("write the stand-in helper")
	}
	staging := filepath.Join(base, "staging")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal("make the staging folder")
	}
	dir, err := os.Open(staging)
	if err != nil {
		t.Fatal("open the staging folder")
	}
	defer dir.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunRepositoryInit(ctx, helper, dir) }()
	var scratch []byte
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if scratch, err = os.ReadFile(record); err == nil || time.Now().After(deadline) {
			break
		}
	}
	cancel()
	if runErr := <-done; runErr == nil {
		t.Fatal("a stopped helper must fail the initialization")
	}
	if err != nil {
		t.Fatal("the stand-in helper did not start")
	}
	if len(scratch) == 0 {
		t.Fatal("the caller gave the helper no scratch folder")
	}
	if _, err := os.Lstat(string(scratch)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the scratch folder of a stopped helper stays behind (error %v)", err)
	}
}
