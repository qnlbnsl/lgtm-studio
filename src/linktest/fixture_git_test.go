package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fixtureGitEnv is the environment of every Git process that a fixture of the paired tests starts.
// It drops each inherited GIT_ variable, so a GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE or a configuration
// override of the caller cannot turn a fixture into a write to a real repository (issue 1720). It also
// ignores the system and the user's Git configuration.
func fixtureGitEnv() []string {
	inherited := os.Environ()
	env := make([]string, 0, len(inherited)+2)
	for _, entry := range inherited {
		if !strings.HasPrefix(entry, "GIT_") {
			env = append(env, entry)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
}

// TestFixtureGitIgnoresInheritedGitSettings runs each Git fixture of the paired tests with the Git
// variables of a decoy repository in the environment. On 2026-11-28 such a run wrote a commit and the
// setting core.worktree into the shared checkout. Each fixture must act on its own folder, and the decoy
// must stay without a commit, a staged file or a work tree setting.
func TestFixtureGitIgnoresInheritedGitSettings(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	decoy := filepath.Join(parent, "decoy")
	if err := os.MkdirAll(decoy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoy, "decoy-file"), []byte("decoy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	decoyGit := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = decoy
		cmd.Env = fixtureGitEnv()
		output, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(output)), err
	}
	if output, err := decoyGit("init", "--initial-branch=main"); err != nil {
		t.Fatalf("Could not make the decoy repository: %v. %s", err, output)
	}

	// Every variable stays set until the test ends, and t.Setenv restores the caller's values.
	t.Setenv("GIT_DIR", filepath.Join(decoy, ".git"))
	t.Setenv("GIT_WORK_TREE", decoy)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(decoy, ".git", "index"))
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "init.defaultBranch")
	t.Setenv("GIT_CONFIG_VALUE_0", "decoy")

	root, _, _ := gitCheckout(t)
	requireFixtureRepository(t, root)

	initialized := filepath.Join(parent, "initialized")
	sprintFiveGitInit(t, initialized)
	requireFixtureRepository(t, initialized)

	committed := filepath.Join(parent, "committed")
	if os.MkdirAll(committed, 0o700) != nil || os.WriteFile(filepath.Join(committed, "tracked"), []byte("fixture\n"), 0o600) != nil {
		t.Fatal("Could not prepare the folder of the commit fixture.")
	}
	sprintSevenGit(t, committed, "init", "--initial-branch=main")
	head := sprintNineCommit(t, committed, "Fixture")
	requireFixtureRepository(t, committed)

	if top, err := itemSevenGit(committed, "rev-parse", "--show-toplevel"); err != nil || top != committed {
		t.Fatalf("The repository check of item seven read %q, want the fixture's own folder.", top)
	}
	if branch := sprintNineBranchCommit(t, committed, "main"); branch != head {
		t.Fatalf("The branch check of sprint nine read %q, want the fixture's commit %s.", branch, head)
	}

	if output, err := decoyGit("rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		t.Fatalf("A fixture wrote the commit %s into the decoy repository.", output)
	}
	if output, _ := decoyGit("ls-files", "--cached"); output != "" {
		t.Fatalf("A fixture staged files in the decoy repository: %s.", output)
	}
	if output, err := decoyGit("config", "--local", "--get", "core.worktree"); err == nil {
		t.Fatalf("A fixture set core.worktree to %q in the decoy repository.", output)
	}
}

// requireFixtureRepository fails unless folder holds its own Git folder, with a commit on its branch main.
func requireFixtureRepository(t *testing.T, folder string) {
	t.Helper()
	if info, err := os.Stat(filepath.Join(folder, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("The fixture folder %s has no Git folder of its own.", filepath.Base(folder))
	}
	if branch, err := itemSevenGit(folder, "symbolic-ref", "--short", "HEAD"); err != nil || branch != "main" {
		t.Fatalf("The fixture folder %s is on the branch %q, want main.", filepath.Base(folder), branch)
	}
}
