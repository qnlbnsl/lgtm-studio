//go:build unix

package folders

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestReviewedRepository(t *testing.T) {
	_, root, opts := newMakeRepositoryFixture(t)
	seed := &linkv1.RepositorySeed{CommitTime: 1700000000, Files: map[string]string{"main.py": "print('ready')\n", ".gitignore": "__pycache__/\n"}, Probe: true}
	req := &linkv1.MakeRepository{OperationId: "op", Name: "example", ExpectedRoot: root, Seed: seed}
	path := filepath.Join(root, req.Name)
	check := func(want linkv1.RepositoryRefusal) {
		t.Helper()
		_, got, err := MakeRepository(t.Context(), root, req, opts)
		if got != want || err != nil {
			t.Fatalf("got %v, %v, want %v", got, err, want)
		}
	}
	check(repositoryOK)
	requireRepositoryEntries(t, root)
	seed.Probe = false
	init := opts.InitGit
	opts.InitGit = func(ctx context.Context, stage *os.File) error {
		for name, data := range seed.Files {
			got, err := os.ReadFile(filepath.Join(stage.Name(), name))
			if err != nil || string(got) != data {
				t.Fatal("starter missing at init", name)
			}
		}
		return init(ctx, stage)
	}
	check(repositoryOK)
	check(repositoryOK)
	requireRepositoryEntries(t, path, ".git", ".gitignore", "main.py")
	req.OperationId = "another"
	check(repositoryExists)
	req.OperationId = "op"
	if err := os.WriteFile(filepath.Join(path, "main.py"), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	check(repositoryExists)
	req.Name = "bad"
	seed.Files["../outside"] = "escape"
	check(repositoryBadPath)
}

func TestReviewedCreationLeftoverStage(t *testing.T) {
	root, err := os.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	parent := int(root.Fd())
	note := filepath.Join(t.TempDir(), "operation")
	stage, name, err := makeRepositoryStage(t.Context(), parent, 96, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rememberSeedStage(note, name, stage) != nil || writeSeedFile(stage, "partial", "content") != nil {
		t.Fatal("could not prepare the interrupted stage")
	}
	stage.Close()
	path := filepath.Join(root.Name(), name)
	if err := os.Rename(path, path+"-saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if recoverSeedStage(parent, note) == nil {
		t.Fatal("accepted a different directory at the recorded name")
	}
	if err := os.Rename(path, path+"-other"); err != nil {
		t.Fatal("the replacement was removed")
	}
	if err := os.Rename(path+"-saved", path); err != nil {
		t.Fatal(err)
	}
	if err := recoverSeedStage(parent, note); err != nil {
		t.Fatal(err)
	}
	requireRepositoryEntries(t, root.Name(), name+"-other")
}

func TestReviewedNestedFiles(t *testing.T) {
	_, root, opts := newMakeRepositoryFixture(t)
	files := map[string]string{".gitignore": "bin/", "src/deep/main.go": "package main", "src/util.go": "package util"}
	cmd := &linkv1.MakeRepository{OperationId: "abc", Name: "nested", ExpectedRoot: root, Seed: &linkv1.RepositorySeed{Files: files, CommitTime: 1700000000}}
	for i := 0; i < 2; i++ {
		facts, refusal, err := MakeRepository(t.Context(), root, cmd, opts)
		if err != nil || refusal != repositoryOK || facts.GetCurrentCommit() == "" || !facts.Clean {
			t.Fatalf("local commit %d: %v %v", i, refusal, err)
		}
	}
	path := filepath.Join(root, "nested")
	for name := range files {
		if st, err := os.Stat(filepath.Join(path, name)); err != nil || st.Mode().Perm() != 0644 {
			t.Fatal("mode", name, err)
		}
	}
	cmd.Name = "another"
	for _, name := range []string{"src/../outside", "src/.git/config", "SRC/file", "src/util.go/sub", "src//bad", "src/link\\escape"} {
		files[name] = "unsafe"
		if validSeed(cmd, opts.SafeKey) {
			t.Fatal("accepted", name)
		}
		delete(files, name)
	}
	for _, parent := range []string{path, filepath.Join(path, ".git"), filepath.Join(path, "src"), root} {
		cmd.ExpectedRoot = parent
		if parent == root {
			opts.StateDir = root
		}
		_, refusal, _ := MakeRepository(t.Context(), parent, cmd, opts)
		if refusal != repositoryBadPath {
			t.Fatal("accepted parent", parent)
		}
	}
}

// Git takes a .git folder without a HEAD for no repository, so it does not stand in the way of a new one.
func TestCreationParentBelowAnEmptyGitFolder(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	parent, git := filepath.Join(root, "projects"), filepath.Join(root, ".git")
	for _, dir := range []string{parent, git} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if !allowedCreationParent(t.Context(), parent, "") {
		t.Error("an empty .git folder refused the parent")
	}
	if err := os.WriteFile(filepath.Join(git, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if allowedCreationParent(t.Context(), parent, "") {
		t.Error("a parent inside a repository was accepted")
	}
	if err := os.RemoveAll(git); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(git, []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if allowedCreationParent(t.Context(), parent, "") {
		t.Error("a parent inside a linked worktree was accepted")
	}
}

func TestInspectionWaitsForWorktree(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		path := t.TempDir()
		unlock, err := LockWorktreeRepository(t.Context(), filepath.Join(path, ".git"))
		if err != nil {
			t.Fatal(err)
		}
		defer unlock()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		began := time.Now()
		if _, refusal := Inspect(ctx, path, ""); refusal != linkv1.FolderRefusal_FOLDER_REFUSAL_BUSY {
			t.Fatal(refusal)
		}
		if elapsed := time.Since(began); elapsed != 3*time.Second {
			t.Fatalf("Busy after %v", elapsed)
		}
	})
}
