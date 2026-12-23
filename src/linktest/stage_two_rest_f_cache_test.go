package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The check starts a server and runner and runs the pinned agent runner twice. The disposable Git
// repository supplies a tagged action without network traffic. A loaded host can take over 20 seconds.
func TestStageTwoRestFActionCacheReusesAPinnedRepository(t *testing.T) {
	// Serial. This case changes the process environment.
	restFRequireRunner(t)
	f := newRestFFixture(t, false)
	remote, _, _ := gitCheckout(t)
	action := `name: Cache fixture
runs:
  using: composite
  steps:
    - shell: bash
      run: echo "The pinned action ran."
`
	if err := os.WriteFile(filepath.Join(remote, "action.yml"), []byte(action), 0o600); err != nil {
		t.Fatal(err)
	}
	sprintNineCommit(t, remote, "Add the cache fixture action")
	sprintSevenGit(t, remote, "tag", "v1")

	bin := t.TempDir()
	fetchLog := filepath.Join(bin, "fetches")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	proxy := `#!/bin/sh
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
case " $* " in
  *" fetch "*" https://github.com/cache-fixture/remote-action "*)
    echo fetch >> "$CACHE_FIXTURE_FETCH_LOG"
    for last do :; done
    exec "$CACHE_FIXTURE_GIT" fetch --quiet --depth=1 --no-tags -- "file://$CACHE_FIXTURE_REMOTE" "$last"
    ;;
esac
exec "$CACHE_FIXTURE_GIT" "$@"
`
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(proxy), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CACHE_FIXTURE_FETCH_LOG", fetchLog)
	t.Setenv("CACHE_FIXTURE_GIT", git)
	t.Setenv("CACHE_FIXTURE_REMOTE", remote)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	const path = ".github/workflows/cache.yml"
	workflow := `name: Check the cache
on: workflow_dispatch
jobs:
  check:
    runs-on: self-hosted
    steps:
      - name: Use the pinned action
        uses: cache-fixture/remote-action@v1
      - name: First shell step
        run: echo "The job reached its shell step."
`
	if err := os.WriteFile(filepath.Join(f.checkout, path), []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	sprintNineCommit(t, f.checkout, "Add the cache workflow")
	runs := f.watchRuns(t, &webv1.WatchActionRunsRequest{RepositoryId: f.repositoryID})
	start := func() time.Duration {
		t.Helper()
		asked := f.run(t, &webv1.RunActionRequest{RepositoryId: f.repositoryID, Path: path})
		ended := runs.ended(t, asked.GetId())
		if ended.GetState() != webv1.RunState_RUN_STATE_PASSED {
			t.Fatalf("The cache workflow ended as %v. The pinned step logged %q.", ended, f.stepLog(t, asked.GetId(), 0, 0))
		}
		if log := f.stepLog(t, asked.GetId(), 0, 0); !strings.Contains(log, "The pinned action ran.") {
			t.Fatalf("The pinned step logged %q.", log)
		}
		step := ended.GetJobs()[0].GetSteps()[restFStep(t, ended, 0, "First shell step")]
		if step.GetStartedAt() == nil || ended.GetCreatedAt() == nil {
			t.Fatal("The run omitted the timestamps for the first shell step.")
		}
		return step.GetStartedAt().AsTime().Sub(ended.GetCreatedAt().AsTime())
	}
	cold, warm := start(), start()
	t.Logf("Time from run creation to the first shell step: first run %s, second run %s.", cold, warm)
	fetches, err := os.ReadFile(fetchLog)
	if err != nil || string(fetches) != "fetch\n" {
		t.Fatalf("The two runs should share one fetch, got %q with error %v.", fetches, err)
	}
}
