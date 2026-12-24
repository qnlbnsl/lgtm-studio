//go:build unix

package folders

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestReviewedRepository(t *testing.T) {
	_, root, opts := newMakeRepositoryFixture(t)
	seed := &linkv1.RepositorySeed{Files: map[string]string{"main.py": "print('ready')\n", ".gitignore": "__pycache__/\n"}, Probe: true}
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
			got, err := os.ReadFile(filepath.Join(root, stage.Name(), name))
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
