package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestSurvivalFirstCommitAcrossRestart is the paired restart check of issue 1783. The agent of a
// repository starts in an unborn checkout, and the runner restarts while the agent's keeper holds
// it. The release after the restart records the first commit of the checkout when its Git identity
// is the one that the start saw, and no first commit when another Git folder took the place of the
// checkout's own while the runner was away.
//
// Each case runs the real runner as a subprocess, so that the check can end it, and waits for no
// limit of the product.
func TestSurvivalFirstCommitAcrossRestart(t *testing.T) {
	t.Parallel()
	t.Run("SameGitFolder", parallel(func(t *testing.T) { testSurvivalFirstCommit(t, false) }))
	t.Run("GitFolderSwapped", parallel(func(t *testing.T) { testSurvivalFirstCommit(t, true) }))
}

func testSurvivalFirstCommit(t *testing.T, swap bool) {
	const goal = "survival first commit goal"
	f := newSprintNineFixture(t, lifecycleOptions{process: true})
	f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
		config := f.base(id, start)
		if !again && strings.HasSuffix(openingGoal(start), goal) {
			config.Turns = [][]sprintNineAction{{nineMark("working"), nineWait("go"), nineText("The first commit is made.")}}
		}
		return config
	}
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	git := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Fixture",
			"-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = fixtureGitEnv()
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("Git %s failed: %v. %s", args[0], err, output)
		}
		return strings.TrimSpace(string(output))
	}
	repository := func(name string) string {
		t.Helper()
		dir := filepath.Join(parent, name)
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not make the checkout folder.")
		}
		git(dir, "init", "--quiet", "--initial-branch=main")
		return dir
	}
	checkout := repository("unborn")
	added := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), checkout), f.id, checkout)
	folderID := added.GetFolder().GetId()

	f.waitChoice(t)
	var lead string
	waitFor(t, sprintSixWait, "the machine to accept the repository's project", func() bool {
		req := connect.NewRequest(&webv1.CreateProjectRequest{RunnerId: f.id, RepositoryId: added.GetRepository().GetId(),
			Goal: goal, Harness: "claude", Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
		req.Header().Set("Lgtm-Request-Key", newPairedID())
		reply, err := f.projects.CreateProject(t.Context(), req)
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused the agent of the unborn repository (%s).", connect.CodeOf(err))
		}
		lead = reply.Msg.GetLeadAgentId()
		return true
	})
	leadStart, start := f.startAgentOf(t, lead)
	if start.GetResolvedPath() != checkout || start.FirstCommit != nil || start.WorktreeBranch != nil {
		t.Fatal("The repository's agent did not start in the unborn checkout.")
	}
	f.waitMarker(t, leadStart, "working")
	survivalKeeperOf(t, f.opts.StateDir, leadStart)

	// The runner ends while the keeper holds the agent. The first commit lands in the checkout, or
	// another repository's Git folder with a first commit takes the place of the checkout's own.
	oldRun := f.leg.observe().hello.runID
	if code := f.proc.terminate(t); code != 0 {
		t.Fatalf("The runner exited with status %d when asked to stop, want 0.", code)
	}
	receive(t, f.leg.done, "the ended runner's stream to close")
	want := ""
	if swap {
		other := repository("other")
		git(other, "commit", "--quiet", "--allow-empty", "-m", "First commit of another repository")
		parked := filepath.Join(parent, "parked")
		for _, move := range [][2]string{
			{filepath.Join(checkout, ".git"), parked},
			{filepath.Join(other, ".git"), filepath.Join(checkout, ".git")},
			{parked, filepath.Join(other, ".git")},
		} {
			if os.Rename(move[0], move[1]) != nil {
				t.Fatal("Could not swap the Git folders.")
			}
		}
		if git(checkout, "rev-parse", "HEAD") == "" {
			t.Fatal("The checkout does not read the swapped Git folder.")
		}
	} else {
		git(checkout, "commit", "--quiet", "--allow-empty", "-m", "First commit")
		want = git(checkout, "rev-parse", "HEAD")
	}

	f.proc = f.startProcess(t, nil)
	f.leg = f.nextWelcomed(t, "the restarted runner's stream")
	newRun := f.leg.observe().hello.runID
	if newRun == "" || newRun == oldRun {
		t.Fatal("The restarted runner did not open the link with a new run.")
	}
	waitFor(t, sprintSixWait, "the inventory to adopt the kept start into the new run", func() bool {
		return f.survivalRun(t, lead) == newRun
	})
	f.release(t, leadStart, "go")
	f.idle(t, lead)
	f.stopAgent(t, lead)
	waitFor(t, sprintSixWait, "the release of the checkout", func() bool {
		return itemSevenCount(t, f.db, "SELECT count(*) FROM repository_folders WHERE id=$1 AND held_by_agent_id IS NULL",
			folderID) == 1
	})
	got := scalar[string](t, f.db, "SELECT coalesce(first_commit, '') FROM repository_folders WHERE id=$1", folderID)
	switch {
	case swap && got != "":
		t.Fatalf("The release after the restart recorded the first commit %s of another Git folder.", got)
	case !swap && got != want:
		t.Fatalf("The release after the restart recorded the first commit %q, want %s.", got, want)
	}
}
