package actions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// inWorktree names the fixture's folder as a worktree that the client made.
func inWorktree() *linkv1.FolderTarget {
	return &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE}
}

// TestRunUsesOnlyTheFolderThatItNames holds issues 1718 and 2033 for an action run: a run without a
// folder target, or whose attached folder holds another repository, ends errored with the client's
// sentence, makes no worktree from the folder and runs no Git there, also not to clean up.
func TestRunUsesOnlyTheFolderThatItNames(t *testing.T) {
	t.Parallel()
	program := pinnedAct(t)
	workspace, repo, commit := fixture(t)
	r := newTestRunner(t, program, workspace, time.Minute)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("Git is not installed")
	}
	// The runner's Git notes the folder of each of its commands before it runs.
	gitLog := filepath.Join(t.TempDir(), "git.log")
	wrapper := filepath.Join(t.TempDir(), "git")
	script := "#!/bin/sh\nexport GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null\n" +
		"printf '%s\\n' \"$PWD\" >> '" + gitLog + "'\nexec '" + realGit + "' \"$@\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	r.opts.Git = wrapper
	other := strings.Repeat("0", 40)
	for name, c := range map[string]struct {
		target   *linkv1.FolderTarget
		sentence string
	}{
		"no target":          {nil, folders.ErrNoTarget.Error()},
		"another repository": {&linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED, RootCommits: []string{other}}, folders.OtherRepositorySentence},
	} {
		rec := newRecorder()
		r.Run(&linkv1.RunAction{FolderTarget: c.target, RunId: "31111111-2222-4333-8444-555555555555", CheckoutPath: repo,
			Commit: commit, File: ".github/workflows/check.yml"}, rec.emit)
		ended := rec.wait(t, 30*time.Second)
		if ended.GetOutcome() != linkv1.RunState_RUN_STATE_ERRORED || ended.GetReason() != c.sentence {
			t.Errorf("%s: the run ended %v, want errored with %q", name, ended, c.sentence)
		}
		if entries, _ := os.ReadDir(filepath.Join(workspace, worktreesFolder)); len(entries) != 0 {
			t.Errorf("%s: the refused run made a worktree", name)
		}
		if data, err := os.ReadFile(gitLog); err == nil && len(data) > 0 {
			t.Errorf("%s: the refused run ran Git in %q", name, strings.TrimSpace(string(data)))
		}
	}
}
