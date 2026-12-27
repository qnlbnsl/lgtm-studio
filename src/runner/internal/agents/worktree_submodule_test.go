package agents

import (
	"os"
	"path/filepath"
	"testing"
)

// Issue 1514: Git refuses to remove a worktree that holds a submodule without its force option.
// The runner removes such a worktree when the removal loses no work, and keeps it otherwise.
func TestWorktreeWithSubmoduleRemoval(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	origin := filepath.Join(filepath.Dir(f.lead), "library")
	if err := os.Mkdir(origin, 0o700); err != nil {
		t.Fatal("make the submodule's origin")
	}
	f.run(t, origin, "init", "--quiet", "--initial-branch=main")
	f.run(t, origin, "commit", "--quiet", "--allow-empty", "-m", "library root")
	f.run(t, f.lead, "-c", "protocol.file.allow=always", "submodule", "add", "--quiet", origin, "library")
	f.run(t, f.lead, "commit", "--quiet", "-m", "add the library")

	withSubmodule := func(t *testing.T, agent, branch string) string {
		t.Helper()
		path := f.worktreeOf(t, agent, branch)
		f.run(t, path, "-c", "protocol.file.allow=always", "submodule", "update", "--quiet", "--init")
		if _, err := os.Lstat(filepath.Join(path, "library", ".git")); err != nil {
			t.Fatal("the worktree's submodule is not populated")
		}
		return path
	}

	t.Run("a clean submodule on its origin is removed", func(t *testing.T) {
		// Serial. Each worktree registers a submodule in the same repository.
		path := withSubmodule(t, "worker-clean", "lgtm/builder-1-aaaaaa")
		if !removeWorktree(nil, f.workspace, "worker-clean", path) {
			t.Fatal("a worktree whose submodule holds no work of its own must be removed")
		}
		requireFolder(t, path, false)
	})

	t.Run("a commit only in the submodule keeps the worktree", func(t *testing.T) {
		// Serial. Each worktree registers a submodule in the same repository.
		path := withSubmodule(t, "worker-commit", "lgtm/builder-2-bbbbbb")
		library := filepath.Join(path, "library")
		recorded := f.run(t, library, "rev-parse", "HEAD")
		f.run(t, library, "checkout", "--quiet", "-b", "local-work")
		f.run(t, library, "commit", "--quiet", "--allow-empty", "-m", "work only here")
		f.run(t, library, "checkout", "--quiet", "--detach", recorded)
		if f.run(t, path, "status", "--porcelain", "--ignore-submodules=none") != "" {
			t.Fatal("the fixture must look clean to Git's status")
		}
		if removeWorktree(nil, f.workspace, "worker-commit", path) {
			t.Fatal("a worktree whose submodule holds a commit on no remote branch must be kept")
		}
		requireFolder(t, library, true)
	})

	t.Run("an untracked file in the submodule keeps the worktree", func(t *testing.T) {
		// Serial. Each worktree registers a submodule in the same repository.
		path := withSubmodule(t, "worker-untracked", "lgtm/builder-3-cccccc")
		if os.WriteFile(filepath.Join(path, "library", "notes.txt"), []byte("draft"), 0o600) != nil {
			t.Fatal("write an untracked file")
		}
		if removeWorktree(nil, f.workspace, "worker-untracked", path) {
			t.Fatal("a worktree whose submodule holds an untracked file must be kept")
		}
		requireFolder(t, filepath.Join(path, "library", "notes.txt"), true)
	})

	t.Run("a repository left in the worktree's submodule folder keeps the worktree", func(t *testing.T) {
		// Serial. Each worktree registers a submodule in the same repository.
		path := withSubmodule(t, "worker-deinit", "lgtm/builder-4-dddddd")
		f.run(t, path, "submodule", "deinit", "--quiet", "--force", "library")
		if removeWorktree(nil, f.workspace, "worker-deinit", path) {
			t.Fatal("a worktree whose Git folder keeps an unchecked submodule repository must be kept")
		}
		requireFolder(t, path, true)
	})
}
