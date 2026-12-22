package folders

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Tests of the clone, the merge and the log of a branch (s1-repo-C2). Each runs a real Git in its
// own scratch folders, with a home folder of its own.

const testOperation = "0190a0b0-0000-7000-8000-00000000c0de"

func safeEverything(string) bool { return true }

// writeFixtureFile writes a file of the checkout and commits it.
func (f checkoutFixture) commitFile(t *testing.T, root, name, content, message string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, root, "add", "--", name)
	f.gitCommand(t, root, "commit", "--quiet", "-m", message)
	return f.gitCommand(t, root, "rev-parse", "HEAD")
}

// mergeCheckout is a main checkout on main with one file, a branch work that changes another file,
// and a branch dev at the first commit.
func mergeCheckout(t *testing.T) (checkoutFixture, string, string) {
	t.Helper()
	f := newCheckoutFixture(t)
	useCheckoutHome(t, f)
	// The client's own Git settings name the author of a merge commit.
	if err := os.WriteFile(filepath.Join(f.home, ".gitconfig"), []byte("[user]\n\tname = Owner\n\temail = owner@example.invalid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := f.repo(t, "main-checkout", "main")
	first := f.commitFile(t, root, "base.txt", "base\n", "First")
	f.gitCommand(t, root, "branch", "dev")
	f.gitCommand(t, root, "switch", "--quiet", "-c", "work")
	f.commitFile(t, root, "work.txt", "work\n", "Work of the project")
	f.gitCommand(t, root, "switch", "--quiet", "main")
	return f, root, first
}

// mergeCommand names the attached folder at root by its first commit.
func mergeCommand(root, first, target, branch string) *linkv1.MergeBranch {
	return &linkv1.MergeBranch{OperationId: testOperation, ResolvedPath: root, FirstCommit: &first, Target: target, Branch: branch,
		FolderTarget: attachedTarget(first)}
}

func runMerge(t *testing.T, workspace string, command *linkv1.MergeBranch) MergeResult {
	t.Helper()
	result, err := MergeBranch(t.Context(), command, MergeOptions{Workspace: workspace, SafeKey: safeEverything})
	if err != nil {
		t.Fatalf("merge returned %v", err)
	}
	return result
}

func TestMergeBranch(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Run("a held full run pins the branch and its base", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := mergeCheckout(t)
		command := mergeCommand(root, first, "main", "work")
		command.ExpectedHead = first
		command.TestedBranch, command.Branch = command.Branch, ""
		if got := runMerge(t, f.base, command); got.Done != nil || f.gitCommand(t, root, "rev-parse", "HEAD") != first {
			t.Fatal("merged a project head that was not tested")
		}
		command.ExpectedHead = f.gitCommand(t, root, "rev-parse", "work")
		f.commitFile(t, root, "another.txt", "other\n", "A newer base")
		if got := runMerge(t, f.base, command); got.Done != nil {
			t.Fatal("merged into a divergent base")
		}
		command.Target = "dev"
		got := runMerge(t, f.base, command)
		if !got.Done.GetChangedPathsKnown() || !slices.Equal(got.Done.GetChangedPaths(), []string{"work.txt"}) {
			t.Fatalf("the tested merge should report the difference from its first parent, got %v", got.Done)
		}
	})
	t.Run("into a branch that no checkout holds, in a temporary worktree", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := mergeCheckout(t)
		workspace := filepath.Join(f.base, "workspace")
		makeCheckoutDir(t, workspace)
		// A hook of the repository would leave a mark. Git runs no hook during the merge.
		hooks := filepath.Join(root, ".git", "hooks")
		makeCheckoutDir(t, hooks)
		mark := filepath.Join(f.base, "hook-ran")
		for _, hook := range []string{"post-checkout", "pre-merge-commit", "post-merge", "commit-msg"} {
			writeCheckoutFile(t, filepath.Join(hooks, hook), []byte("#!/bin/sh\ntouch '"+mark+"'\n"), 0o700)
		}
		headBefore := f.gitCommand(t, root, "rev-parse", "HEAD")
		branchHead := f.gitCommand(t, root, "rev-parse", "work")

		result := runMerge(t, workspace, mergeCommand(root, first, "dev", "work"))
		if result.Done == nil || result.Done.GetAlreadyMerged() || result.Done.GetBranchHead() != branchHead {
			t.Fatalf("merge result = %+v, want a new merge of the branch's head", result)
		}
		dev := f.gitCommand(t, root, "rev-parse", "dev")
		if result.Done.GetMergeCommit() != dev {
			t.Fatal("the reported merge commit is not the head of the target")
		}
		parents := strings.Fields(f.gitCommand(t, root, "rev-list", "--parents", "-n", "1", "dev"))
		if len(parents) != 3 || parents[1] != first || parents[2] != branchHead {
			t.Fatal("the merge was not a merge commit of the target and the branch without fast-forward")
		}
		if subject := f.gitCommand(t, root, "log", "-1", "--format=%s", "dev"); subject != "Merge branch 'work' into dev" {
			t.Fatalf("merge subject = %q, want the fixed message that names the branch", subject)
		}
		if f.gitCommand(t, root, "rev-parse", "HEAD") != headBefore || f.gitCommand(t, root, "symbolic-ref", "HEAD") != "refs/heads/main" {
			t.Fatal("the main checkout's branch changed")
		}
		requireCheckoutAbsent(t, filepath.Join(workspace, "merges", testOperation))
		if listed := f.gitCommand(t, root, "worktree", "list", "--porcelain"); strings.Contains(listed, "merges") {
			t.Fatal("the temporary worktree is still registered")
		}
		if _, err := os.Lstat(mark); err == nil {
			t.Fatal("a hook of the repository ran during the merge")
		}
	})

	t.Run("into the branch of the main checkout, with the given message", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := mergeCheckout(t)
		command := mergeCommand(root, first, "main", "work")
		command.Message = "Merge the project"
		result := runMerge(t, f.base, command)
		if result.Done == nil || result.Done.GetMergeCommit() != f.gitCommand(t, root, "rev-parse", "HEAD") {
			t.Fatalf("merge result = %+v, want a merge in the main checkout", result)
		}
		if subject := f.gitCommand(t, root, "log", "-1", "--format=%s"); subject != "Merge the project" {
			t.Fatalf("merge subject = %q", subject)
		}
		again := runMerge(t, f.base, command)
		if again.Done == nil || !again.Done.GetAlreadyMerged() || again.Done.GetMergeCommit() != "" {
			t.Fatalf("second merge = %+v, want already merged", again)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := mergeCheckout(t)
		workspace := f.base
		missing := mergeCommand(filepath.Join(f.base, "absent"), first, "dev", "work")
		other := "0000000000000000000000000000000000000000"
		plain := filepath.Join(f.base, "plain")
		makeCheckoutDir(t, plain)
		untargeted := mergeCommand(root, first, "dev", "work")
		untargeted.FolderTarget = nil
		// The refusal says which of the three faults of the rule of identity the folder has
		// (issue 2033).
		for name, check := range map[string]struct {
			command *linkv1.MergeBranch
			want    linkv1.MergeRefusal
		}{
			"folder missing":     {missing, linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_MISSING},
			"not a repository":   {mergeCommand(plain, first, "dev", "work"), linkv1.MergeRefusal_MERGE_REFUSAL_NOT_A_GIT_REPOSITORY},
			"another repository": {mergeCommand(root, other, "dev", "work"), linkv1.MergeRefusal_MERGE_REFUSAL_OTHER_REPOSITORY},
			"no target":          {untargeted, linkv1.MergeRefusal_MERGE_REFUSAL_FOLDER_CHANGED},
			"target missing":     {mergeCommand(root, first, "absent", "work"), linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_MISSING},
			"branch missing":     {mergeCommand(root, first, "dev", "absent"), linkv1.MergeRefusal_MERGE_REFUSAL_BRANCH_MISSING},
			"option as a name":   {mergeCommand(root, first, "dev", "--help"), linkv1.MergeRefusal_MERGE_REFUSAL_BRANCH_MISSING},
		} {
			if got := runMerge(t, workspace, check.command); got.Done != nil || got.Refusal != check.want {
				t.Errorf("%s: result = %+v, want %s", name, got, check.want)
			}
		}

		// The main checkout holds the target and a change.
		writeCheckoutFile(t, filepath.Join(root, "loose.txt"), []byte("loose\n"), 0o600)
		if got := runMerge(t, workspace, mergeCommand(root, first, "main", "work")); got.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_NOT_CLEAN {
			t.Errorf("dirty main checkout: result = %+v, want NOT_CLEAN", got)
		}
		if err := os.Remove(filepath.Join(root, "loose.txt")); err != nil {
			t.Fatal(err)
		}

		// Another worktree holds the target.
		f.gitCommand(t, root, "worktree", "add", "--quiet", filepath.Join(f.base, "dev-tree"), "dev")
		if got := runMerge(t, workspace, mergeCommand(root, first, "dev", "work")); got.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_TARGET_BUSY {
			t.Errorf("target in another worktree: result = %+v, want TARGET_BUSY", got)
		}
	})

	t.Run("a conflict is undone and its files are listed", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := mergeCheckout(t)
		f.gitCommand(t, root, "switch", "--quiet", "dev")
		f.commitFile(t, root, "work.txt", "dev\n", "Dev changes the same file")
		f.commitFile(t, root, "secret-token.txt", "dev\n", "Dev adds a file")
		f.gitCommand(t, root, "switch", "--quiet", "work")
		f.commitFile(t, root, "secret-token.txt", "work\n", "Work adds the same file")
		f.gitCommand(t, root, "switch", "--quiet", "main")
		devBefore := f.gitCommand(t, root, "rev-parse", "dev")
		workspace := filepath.Join(f.base, "workspace")
		makeCheckoutDir(t, workspace)

		result, err := MergeBranch(t.Context(), mergeCommand(root, first, "dev", "work"), MergeOptions{
			Workspace: workspace, SafeKey: func(path string) bool { return !strings.Contains(path, "secret") },
		})
		if err != nil || result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT {
			t.Fatalf("result = %+v, %v; want CONFLICT", result, err)
		}
		if !slices.Equal(result.Conflicted, []string{"work.txt"}) || !result.ConflictedCut {
			t.Fatalf("conflicted = %q, cut %v; want the safe file and a cut list", result.Conflicted, result.ConflictedCut)
		}
		if f.gitCommand(t, root, "rev-parse", "dev") != devBefore {
			t.Fatal("the target moved after a refused merge")
		}
		requireCheckoutAbsent(t, filepath.Join(workspace, "merges", testOperation))

		// In the main checkout, the conflict leaves the checkout as it was.
		f.gitCommand(t, root, "switch", "--quiet", "dev")
		result = runMerge(t, workspace, mergeCommand(root, first, "dev", "work"))
		if result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_CONFLICT {
			t.Fatalf("result = %+v, want CONFLICT", result)
		}
		if f.gitCommand(t, root, "status", "--porcelain") != "" || f.gitCommand(t, root, "rev-parse", "HEAD") != devBefore {
			t.Fatal("the main checkout was not left as it was")
		}
	})

	t.Run("a merge over its limit is refused", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := mergeCheckout(t)
		devBefore := f.gitCommand(t, root, "rev-parse", "dev")
		result, err := MergeBranch(t.Context(), mergeCommand(root, first, "dev", "work"), MergeOptions{
			Workspace: f.base, SafeKey: safeEverything, Limit: time.Nanosecond,
		})
		if err != nil || result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_TIMED_OUT {
			t.Fatalf("result = %+v, %v; want TIMED_OUT", result, err)
		}
		if f.gitCommand(t, root, "rev-parse", "dev") != devBefore {
			t.Fatal("the target moved after a merge over its limit")
		}
	})
}

// slowMergeCheckout is a main checkout whose branches dev and slow both change shared.txt, which a
// merge driver of the repository's own settings merges by sleeping, so that the merge's limit kills
// Git in the middle of the merge. Git then holds the index lock, and the driver's temporary files
// are in the checkout.
func slowMergeCheckout(t *testing.T) (checkoutFixture, string, string) {
	t.Helper()
	f, root, first := mergeCheckout(t)
	f.gitCommand(t, root, "config", "--local", "merge.slow.driver", "sleep 30")
	f.gitCommand(t, root, "switch", "--quiet", "dev")
	if err := os.WriteFile(filepath.Join(root, ".gitattributes"), []byte("shared.txt merge=slow\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.gitCommand(t, root, "add", "--", ".gitattributes")
	f.commitFile(t, root, "shared.txt", "base\n", "Shared file")
	f.gitCommand(t, root, "switch", "--quiet", "-c", "slow")
	f.commitFile(t, root, "shared.txt", "slow\n", "Slow changes the shared file")
	f.gitCommand(t, root, "switch", "--quiet", "dev")
	f.commitFile(t, root, "shared.txt", "dev\n", "Dev changes the shared file")
	f.gitCommand(t, root, "switch", "--quiet", "main")
	return f, root, first
}

// TestMergeCutOffInsideGit: a merge that its limit cuts off in the middle of Git's merge is undone
// in a temporary worktree, which is removed without force, and is reported unknown in the main
// checkout, where its index lock stays (M3 of the conformance review of repositories in full).
func TestMergeCutOffInsideGit(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Run("in a temporary worktree", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := slowMergeCheckout(t)
		workspace := filepath.Join(f.base, "workspace")
		makeCheckoutDir(t, workspace)
		devBefore := f.gitCommand(t, root, "rev-parse", "dev")
		result, err := MergeBranch(t.Context(), mergeCommand(root, first, "dev", "slow"), MergeOptions{
			Workspace: workspace, SafeKey: safeEverything, Limit: time.Second,
		})
		if err != nil || result.Refusal != linkv1.MergeRefusal_MERGE_REFUSAL_TIMED_OUT {
			t.Fatalf("result = %+v, %v; want TIMED_OUT", result, err)
		}
		if f.gitCommand(t, root, "rev-parse", "dev") != devBefore {
			t.Fatal("the target moved after a merge over its limit")
		}
		requireCheckoutAbsent(t, filepath.Join(workspace, "merges", testOperation))
		if listed := f.gitCommand(t, root, "worktree", "list", "--porcelain"); strings.Contains(listed, "merges") {
			t.Fatal("the temporary worktree of the cut-off merge is still registered")
		}
		// A later merge into the target is not refused as busy.
		f.gitCommand(t, root, "config", "--local", "--unset", "merge.slow.driver")
		later := mergeCommand(root, first, "dev", "work")
		later.OperationId = "0190a0b0-0000-7000-8000-00000000c0df"
		if result := runMerge(t, workspace, later); result.Done == nil {
			t.Fatalf("a later merge into the target = %+v, want it merged", result)
		}
	})

	t.Run("in the main checkout", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, first := slowMergeCheckout(t)
		f.gitCommand(t, root, "switch", "--quiet", "dev")
		result, err := MergeBranch(t.Context(), mergeCommand(root, first, "dev", "slow"), MergeOptions{
			Workspace: f.base, SafeKey: safeEverything, Limit: time.Second,
		})
		if !errors.Is(err, ErrMergeUnknown) {
			t.Fatalf("result = %+v, %v; want the merge reported unknown, because the index lock stays", result, err)
		}
	})

	t.Run("the next start removes the temporary worktree of a merge that was cut off", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, root, _ := slowMergeCheckout(t)
		workspace := filepath.Join(f.base, "workspace")
		makeCheckoutDir(t, workspace)
		left := filepath.Join(workspace, "merges", testOperation)
		f.gitCommand(t, root, "worktree", "add", "--quiet", left, "dev")
		devBefore := f.gitCommand(t, root, "rev-parse", "dev")
		// A merge that a stop cut off: a lock, a temporary file of a driver, an ignored file and a
		// change of a tracked file.
		lock := f.gitCommand(t, left, "rev-parse", "--path-format=absolute", "--git-path", "index.lock")
		writeCheckoutFile(t, lock, nil, 0o600)
		writeCheckoutFile(t, filepath.Join(left, ".merge_file_a1b2c3"), []byte("slow\n"), 0o600)
		writeCheckoutFile(t, filepath.Join(left, "shared.txt"), []byte("half\n"), 0o600)
		// A folder that is no worktree is left alone.
		other := filepath.Join(workspace, "merges", "0190a0b0-0000-7000-8000-0000000000aa")
		makeCheckoutDir(t, other)

		if err := RemoveCutMerges(t.Context(), workspace); err != nil {
			t.Fatalf("RemoveCutMerges = %v", err)
		}
		requireCheckoutAbsent(t, left)
		if listed := f.gitCommand(t, root, "worktree", "list", "--porcelain"); strings.Contains(listed, "merges") {
			t.Fatal("the temporary worktree of the cut-off merge is still registered")
		}
		if f.gitCommand(t, root, "rev-parse", "dev") != devBefore {
			t.Fatal("the cleanup moved the target")
		}
		if _, err := os.Lstat(other); err != nil {
			t.Fatal("the cleanup removed a folder that is no temporary worktree")
		}
	})
}

// cloneFixture is a bare remote that an HTTPS link reaches through a rewrite in the client's own
// Git settings, and a repository folder.
func cloneFixture(t *testing.T) (checkoutFixture, string, string, string) {
	t.Helper()
	f := newCheckoutFixture(t)
	useCheckoutHome(t, f)
	source := f.repo(t, "source", "trunk")
	f.commitFile(t, source, "readme.txt", "hello\n", "First")
	remote := filepath.Join(f.base, "remote.git")
	f.gitCommand(t, f.base, "clone", "--quiet", "--bare", source, remote)
	config := "[url \"" + remote + "\"]\n\tinsteadOf = https://git.example.invalid/team/demo.git\n"
	if err := os.WriteFile(filepath.Join(f.home, ".gitconfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	repositories := filepath.Join(f.base, "repositories")
	makeCheckoutDir(t, repositories)
	state := filepath.Join(f.base, "state")
	makeCheckoutDir(t, state)
	return f, repositories, state, source
}

func cloneEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestCloneRepository(t *testing.T) {
	// Serial. This case changes the process environment.
	t.Run("a clone is renamed into place and leaves no note", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, repositories, state, source := cloneFixture(t)
		command := &linkv1.CloneRepository{
			OperationId: testOperation, CloneLink: "https://git.example.invalid/team/demo.git",
			Name: "demo", ExpectedRoot: repositories,
		}
		opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state}
		facts, refusal, err := CloneRepository(t.Context(), repositories, command, opts)
		if err != nil || refusal != linkv1.CloneRefusal_CLONE_REFUSAL_UNSPECIFIED || facts == nil {
			t.Fatalf("clone = %v, %s, %v; want facts", facts, refusal, err)
		}
		path := filepath.Join(repositories, "demo")
		if facts.GetResolvedPath() != path || facts.GetName() != "demo" || facts.GetMainBranch() != "trunk" ||
			facts.GetRemote() != "https://git.example.invalid/team/demo.git" || !facts.GetClean() {
			t.Fatalf("facts = %v", facts)
		}
		if f.gitCommand(t, path, "rev-parse", "HEAD") != f.gitCommand(t, source, "rev-parse", "HEAD") {
			t.Fatal("the clone does not hold the remote's commit")
		}
		if names := cloneEntries(t, repositories); !slices.Equal(names, []string{"demo"}) {
			t.Fatalf("repository folder holds %q, want only the clone", names)
		}
		if names := cloneEntries(t, CloneNoteFolder(state)); len(names) != 0 {
			t.Fatalf("notes left after the clone: %q", names)
		}

		// A second clone into the same name is refused, and leaves nothing behind.
		command.OperationId = "0190a0b0-0000-7000-8000-00000000c0df"
		if _, refusal, err := CloneRepository(t.Context(), repositories, command, opts); err != nil ||
			refusal != linkv1.CloneRefusal_CLONE_REFUSAL_NAME_EXISTS {
			t.Fatalf("second clone = %s, %v; want NAME_EXISTS", refusal, err)
		}
	})

	t.Run("refusals remove the temporary folder and its note", func(t *testing.T) {
		// Serial. This case changes the process environment.
		f, repositories, state, _ := cloneFixture(t)
		opts := CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state}
		for name, check := range map[string]struct {
			link string
			opts CloneOptions
			want linkv1.CloneRefusal
		}{
			"unknown remote":     {"https://git.example.invalid/team/absent.git", opts, linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED},
			"link with password": {"https://user:pass@git.example.invalid/team/demo.git", opts, linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED},
			"local path":         {"/tmp/remote.git", opts, linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED},
			"another transport":  {"ext::sh -c touch% /tmp/mark", opts, linkv1.CloneRefusal_CLONE_REFUSAL_CLONE_FAILED},
			"over its limit": {"https://git.example.invalid/team/demo.git",
				CloneOptions{SafeKey: safeEverything, Home: f.home, StateDir: state, Limit: time.Nanosecond},
				linkv1.CloneRefusal_CLONE_REFUSAL_TIMED_OUT},
			// The clone's main branch holds a known secret, so the link could not send its facts. The
			// published folder is removed again, so that a new set-up can clone (m5 of the
			// conformance review of repositories in full).
			"facts with a known secret": {"https://git.example.invalid/team/demo.git",
				CloneOptions{SafeKey: func(value string) bool { return value != "trunk" }, Home: f.home, StateDir: state},
				linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE},
		} {
			command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: check.link, Name: "demo", ExpectedRoot: repositories}
			facts, refusal, err := CloneRepository(t.Context(), repositories, command, check.opts)
			if err != nil || facts != nil || refusal != check.want {
				t.Errorf("%s: clone = %v, %s, %v; want %s", name, facts, refusal, err, check.want)
			}
			if names := cloneEntries(t, repositories); len(names) != 0 {
				t.Errorf("%s: repository folder holds %q", name, names)
			}
			if _, err := os.Stat(CloneNoteFolder(state)); err == nil {
				if names := cloneEntries(t, CloneNoteFolder(state)); len(names) != 0 {
					t.Errorf("%s: notes left: %q", name, names)
				}
			}
		}
		command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: "https://git.example.invalid/team/demo.git",
			Name: "demo", ExpectedRoot: filepath.Join(repositories, "elsewhere")}
		if _, refusal, _ := CloneRepository(t.Context(), repositories, command, opts); refusal != linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE {
			t.Errorf("another expected root: refusal = %s, want PATH_NOT_USABLE", refusal)
		}
		// The client keeps the temporary worktrees of merges and the worktrees of agents in these
		// folders of its repositories folder, so a clone never takes their names (m3 of the second
		// conformance review of repositories in full).
		for _, name := range []string{"merges", "worktrees", "Merges", "WORKTREES"} {
			command := &linkv1.CloneRepository{OperationId: testOperation, CloneLink: "https://git.example.invalid/team/demo.git",
				Name: name, ExpectedRoot: repositories}
			if _, refusal, _ := CloneRepository(t.Context(), repositories, command, opts); refusal != linkv1.CloneRefusal_CLONE_REFUSAL_PATH_NOT_USABLE {
				t.Errorf("reserved name %q: refusal = %s, want PATH_NOT_USABLE", name, refusal)
			}
			if names := cloneEntries(t, repositories); len(names) != 0 {
				t.Errorf("reserved name %q: repository folder holds %q", name, names)
			}
		}
	})

	t.Run("the next start removes the temporary folder of a clone that was cut off", func(t *testing.T) {
		// Serial. This case changes the process environment.
		_, repositories, state, _ := cloneFixture(t)

		// A stop of the client between the note and the end of the clone leaves both behind.
		stage := filepath.Join(repositories, cloneStagePrefix+"left")
		makeCheckoutDir(t, stage)
		makeCheckoutDir(t, filepath.Join(stage, ".git"))
		if err := writeCloneNote(filepath.Join(CloneNoteFolder(state), testOperation), stage); err != nil {
			t.Fatal(err)
		}
		// A note that names any other folder is not followed.
		keep := filepath.Join(repositories, "kept")
		makeCheckoutDir(t, keep)
		if err := writeCloneNote(filepath.Join(CloneNoteFolder(state), "0190a0b0-0000-7000-8000-0000000000aa"), keep); err != nil {
			t.Fatal(err)
		}
		if err := RemoveCutClones(state); err != nil {
			t.Fatalf("cleanup = %v", err)
		}
		if names := cloneEntries(t, repositories); !slices.Equal(names, []string{"kept"}) {
			t.Fatalf("repository folder holds %q, want only the other folder", names)
		}
		if names := cloneEntries(t, CloneNoteFolder(state)); len(names) != 0 {
			t.Fatalf("notes left after the cleanup: %q", names)
		}
	})
}

func TestValidCloneLink(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]bool{
		"https://github.com/team/demo.git":       true,
		"ssh://git@github.com/team/demo.git":     true,
		"ssh://git@github.com:2222/team/demo":    true,
		"git@github.com:team/demo.git":           true,
		"https://token@github.com/team/demo.git": true,
		"https://user:pass@github.com/team/demo": false,
		"http://github.com/team/demo.git":        false,
		"file:///srv/demo.git":                   false,
		"/srv/demo.git":                          false,
		"./demo":                                 false,
		"-uhttps://github.com/team/demo":         false,
		"ext::sh -c id":                          false,
		"https://github.com/":                    false,
		"https://github.com/team/demo?x=1":       false,
		"git@github.com:":                        false,
	} {
		if got := validCloneLink(link); got != want {
			t.Errorf("validCloneLink(%q) = %v, want %v", link, got, want)
		}
	}
}

func TestReadBranchLog(t *testing.T) {
	t.Parallel()
	f := newCheckoutFixture(t)
	root := f.repo(t, "log-checkout", "main")
	first := f.commitFile(t, root, "a.txt", "a\n", "First commit")
	f.commitFile(t, root, "b.txt", "b\n", "Second with secret-value")
	third := f.commitFile(t, root, "c.txt", "c\n", "Third commit")
	f.gitCommand(t, root, "switch", "--quiet", "-c", "side")
	mask := func(text string, limit int) string {
		text = strings.ReplaceAll(text, "secret-value", "********")
		if len(text) > limit {
			text = text[:limit]
		}
		return text
	}
	// The saved set names a root that the checkout does not hold first, and the checkout's root
	// second: the log takes the whole set (review 2 of issue 2033).
	command := &linkv1.ReadBranchLog{OperationId: testOperation, ResolvedPath: root, Branch: "main", Limit: 2,
		FolderTarget: attachedTarget(strings.Repeat("0", 40), first)}
	log, refusal := ReadBranchLog(t.Context(), command, BranchLogOptions{Display: mask})
	if refusal != folderOK || log == nil || log.GetBranchMissing() || len(log.GetCommits()) != 2 {
		t.Fatalf("log = %v, %s; want two commits", log, refusal)
	}
	newest, older := log.GetCommits()[0], log.GetCommits()[1]
	if newest.GetCommit() != third || newest.GetSubject() != "Third commit" || newest.GetAuthor() != "Fixture" || newest.GetCommittedUnix() == 0 {
		t.Fatalf("newest commit = %v", newest)
	}
	if older.GetSubject() != "Second with ********" {
		t.Fatalf("older subject = %q, want the masked subject", older.GetSubject())
	}

	command.Branch = "absent"
	if log, refusal := ReadBranchLog(t.Context(), command, BranchLogOptions{Display: mask}); refusal != folderOK || !log.GetBranchMissing() {
		t.Fatalf("absent branch = %v, %s; want branch_missing", log, refusal)
	}
	command.ResolvedPath = filepath.Join(f.base, "gone")
	if _, refusal := ReadBranchLog(t.Context(), command, BranchLogOptions{Display: mask}); refusal != folderNotDirectory {
		t.Fatalf("gone checkout refusal = %s, want NOT_A_FOLDER", refusal)
	}
	// The refusal says which fault of the rule of identity the folder has (issue 2033).
	command.ResolvedPath = filepath.Join(f.base, "plain")
	makeCheckoutDir(t, command.ResolvedPath)
	if _, refusal := ReadBranchLog(t.Context(), command, BranchLogOptions{Display: mask}); refusal != folderNotRepository {
		t.Fatalf("plain folder refusal = %s, want NOT_A_GIT_REPOSITORY", refusal)
	}
	command.ResolvedPath, command.FolderTarget = root, attachedTarget(strings.Repeat("0", 40), strings.Repeat("1", 40))
	if _, refusal := ReadBranchLog(t.Context(), command, BranchLogOptions{Display: mask}); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_OTHER_REPOSITORY {
		t.Fatalf("another repository's refusal = %s, want OTHER_REPOSITORY", refusal)
	}
}
