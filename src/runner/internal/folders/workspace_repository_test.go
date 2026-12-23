package folders

import (
	"os"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestMakeRepositoryUsesSavedWorkspace(t *testing.T) {
	// Serial. This case changes the process environment.
	_, configured, opts := newMakeRepositoryFixture(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	workspace := filepath.Join(home, "selected")
	if err := os.Mkdir(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	command := &linkv1.MakeRepository{Name: "new-repo", ExpectedRoot: "~/selected", UseWorkspace: true}
	facts, refusal, err := MakeRepository(t.Context(), configured, command, opts)
	if err != nil || refusal != noRepositoryRefusal || facts.GetResolvedPath() != filepath.Join(workspace, command.Name) {
		t.Fatalf("Creation in the chosen workspace returned %v, %v, %v.", facts, refusal, err)
	}
	requireRepositoryEntries(t, configured)
	command.ExpectedRoot = "~/missing"
	facts, refusal, err = MakeRepository(t.Context(), configured, command, opts)
	requireMakeRepositoryRefusal(t, facts, refusal, err, repositoryPathRefusal)
	requireRepositoryEntries(t, configured)
}
