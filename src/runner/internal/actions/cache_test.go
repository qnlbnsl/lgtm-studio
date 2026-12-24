package actions

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestActionCacheCopiesArePrivateAndShareOneFetch(t *testing.T) {
	t.Parallel()
	cache := actionCache{root: t.TempDir(), limit: actionCacheLimit}
	ref := actionRef{"fixture/remote", "v1"}
	first, second := t.TempDir(), t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered, proceed := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	fetch := func(_ context.Context, dir string, _ actionRef) error {
		if calls.Add(1) == 1 {
			close(entered)
			<-proceed
		}
		if err := os.WriteFile(filepath.Join(dir, "script.sh"), []byte("original"), 0o700); err != nil {
			return err
		}
		return os.Symlink("script.sh", filepath.Join(dir, "script-link"))
	}
	done := make(chan error, 2)
	go func() { done <- cache.copy(ctx, ref, first, filepath.Join(first, "clone"), fetch) }()
	select {
	case <-entered:
	case <-ctx.Done():
		close(proceed)
		t.Fatal("The first fetch did not start.")
	}
	go func() { done <- cache.copy(ctx, ref, second, filepath.Join(second, "clone"), fetch) }()
	close(proceed)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("The fixture fetched %d times, want one fetch.", n)
	}
	if err := os.WriteFile(filepath.Join(first, "clone", "script.sh"), []byte("changed"), 0o700); err != nil {
		t.Fatal(err)
	}
	third := t.TempDir()
	if err := (actionCache{root: cache.root, limit: cache.limit}).copy(ctx, ref, third, filepath.Join(third, "clone"), fetch); err != nil {
		t.Fatal(err)
	}
	for _, scratch := range []string{second, third} {
		data, err := os.ReadFile(filepath.Join(scratch, "clone", "script-link"))
		if err != nil || string(data) != "original" {
			t.Fatalf("The private copy has %q, with error %v.", data, err)
		}
		info, err := os.Stat(filepath.Join(scratch, "clone", "script-link"))
		if err != nil || info.Mode().Perm()&0o100 == 0 {
			t.Fatalf("The copy did not preserve the executable bit: %v.", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("A new cache reader caused a fetch. Total fetches: %d.", n)
	}
}

func TestActionCacheEvictsTheLeastRecentlyUsedVersion(t *testing.T) {
	t.Parallel()
	scratch := t.TempDir()
	example := t.TempDir()
	payload := make([]byte, 64<<10)
	if err := os.WriteFile(filepath.Join(example, "action"), payload, 0o600); err != nil {
		t.Fatal(err)
	}
	size, err := actionTreeSize(example)
	if err != nil {
		t.Fatal(err)
	}
	cache := actionCache{root: t.TempDir(), limit: 2 * size}
	fetches := make(map[actionRef]int)
	fetch := func(_ context.Context, dir string, ref actionRef) error {
		fetches[ref]++
		return os.WriteFile(filepath.Join(dir, "action"), payload, 0o600)
	}
	use := func(ref actionRef, name string) {
		t.Helper()
		if err := cache.copy(t.Context(), ref, scratch, filepath.Join(scratch, name), fetch); err != nil {
			t.Fatal(err)
		}
	}
	first := actionRef{"fixture/remote", "v1"}
	second := actionRef{"fixture/remote", "v2"}
	third := actionRef{"fixture/other", "v1"}
	use(first, "first")
	use(second, "second")
	entries, err := os.ReadDir(cache.root)
	if err != nil {
		t.Fatal(err)
	}
	// Make the order independent of the filesystem's timestamp resolution.
	old := time.Now().Add(-time.Hour)
	for _, entry := range entries {
		if entry.IsDir() {
			if err := os.Chtimes(filepath.Join(cache.root, entry.Name()), old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	use(first, "reuse-first")
	use(third, "third")
	use(first, "still-first")
	use(second, "fetch-second-again")
	if fetches[first] != 1 || fetches[second] != 2 || fetches[third] != 1 {
		t.Fatalf("Unexpected fetch counts: %v.", fetches)
	}
}

func TestActionCacheLeavesFailedAndOversizedDownloadsOut(t *testing.T) {
	t.Parallel()
	cache := actionCache{root: t.TempDir(), limit: 1}
	scratch := t.TempDir()
	ref := actionRef{"fixture/remote", "v1"}
	failed := errors.New("fixture download stopped")
	download := func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "action"), []byte("fixture"), 0o600)
	}
	err := cache.copy(t.Context(), ref, scratch, filepath.Join(scratch, "bad"), func(_ context.Context, dir string, _ actionRef) error {
		return errors.Join(download(dir), failed)
	})
	if !errors.Is(err, failed) || fileExists(filepath.Join(scratch, "bad")) {
		t.Fatalf("An incomplete download entered the run's cache: %v.", err)
	}
	for _, name := range []string{"large", "large-again"} {
		dest := filepath.Join(scratch, name)
		fetched := false
		if err := cache.copy(t.Context(), ref, scratch, dest, func(_ context.Context, dir string, _ actionRef) error {
			fetched = true
			return download(dir)
		}); err != nil || !fetched || !fileExists(filepath.Join(dest, "action")) {
			t.Fatalf("The run could not use its own oversized clone: fetched %t, error %v.", fetched, err)
		}
	}
	entries, err := os.ReadDir(cache.root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "index.lock" {
		t.Fatalf("The cache retained files from an unsuccessful fill: %v, %v.", entries, err)
	}
}

func TestParseActionRefSelectsLiteralRepositoriesAndVersions(t *testing.T) {
	t.Parallel()
	ref, subpath, ok := parseActionRef("fixture/tool/check/linux@release/v1")
	if !ok || ref != (actionRef{"fixture/tool", "release/v1"}) || subpath != "check/linux" {
		t.Fatalf("The reference parsed as %v, %q, %t.", ref, subpath, ok)
	}
	for _, uses := range []string{
		"./fixture/tool", "docker://fixture/tool:v1", "fixture/tool", "fixture/tool@",
		"fixture/../tool@v1", "fixture/tool@v1:refs/heads/local", "fixture/tool@refs/heads/main",
		"fixture/tool@v*", "fixture/tool@v1\n", "fixture/tool@${{ inputs.version }}",
	} {
		if _, _, ok := parseActionRef(uses); ok {
			t.Errorf("Accepted an unsupported action reference: %q.", uses)
		}
	}
}

// The pinned runner consumes the private, shallow clones on a cold and a warm run. Both runs use
// one tag in two subdirectories and the same commit by its full identifier.
func TestActionCacheFeedsThePinnedRunner(t *testing.T) {
	// Serial. This case changes the process environment.
	program := pinnedAct(t)
	remote := t.TempDir()
	gitCommand(t, remote, "init", "--quiet")
	for _, folder := range []string{remote, filepath.Join(remote, "one"), filepath.Join(remote, "two")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "action.yml"), []byte(`name: Fixture
runs:
  using: composite
  steps:
    - shell: bash
      run: echo "The pinned fixture ran."
`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	gitCommand(t, remote, "add", "-A")
	gitCommand(t, remote, "commit", "--quiet", "-m", "fixture")
	gitCommand(t, remote, "tag", "-a", "-m", "fixture", "v1")
	sha := gitCommand(t, remote, "rev-parse", "HEAD")

	bin := t.TempDir()
	fetchLog := filepath.Join(bin, "fetches")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	proxy := filepath.Join(bin, "git")
	if err := os.WriteFile(proxy, []byte(`#!/bin/sh
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
case " $* " in
  *" fetch "*" https://github.com/cache-fixture/remote-action "*)
    for last do :; done
    echo "$last" >> "$CACHE_FIXTURE_FETCH_LOG"
    exec "$CACHE_FIXTURE_GIT" fetch --quiet --depth=1 --no-tags -- "file://$CACHE_FIXTURE_REMOTE" "$last"
    ;;
esac
exec "$CACHE_FIXTURE_GIT" "$@"
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CACHE_FIXTURE_FETCH_LOG", fetchLog)
	t.Setenv("CACHE_FIXTURE_GIT", git)
	t.Setenv("CACHE_FIXTURE_REMOTE", remote)

	workspace, repo, _ := fixture(t)
	const file = ".github/workflows/cache.yml"
	workflow := `name: Test the cache
on: workflow_dispatch
jobs:
  check:
    runs-on: self-hosted
    steps:
      - uses: cache-fixture/remote-action/one@v1
      - uses: cache-fixture/remote-action/two@v1
      - uses: cache-fixture/remote-action@` + sha + `
      - run: echo "The first shell step ran."
`
	if err := os.WriteFile(filepath.Join(repo, file), []byte(workflow), 0o600); err != nil {
		t.Fatal(err)
	}
	gitCommand(t, repo, "add", "-A")
	gitCommand(t, repo, "commit", "--quiet", "-m", "cache check")
	commit := gitCommand(t, repo, "rev-parse", "HEAD")
	runner := newTestRunner(t, program, workspace, time.Minute)
	runner.opts.ExtraArgs = nil
	runner.opts.Git = proxy

	var starts []time.Duration
	for i, id := range []string{"018f0c11-1111-7111-8111-111111111112", "018f0c11-1111-7111-8111-111111111113"} {
		recorded := newRecorder()
		request := approvedRun(t, id, repo, commit, file)
		if i == 0 {
			bindStudioSetup(t, repo, request)
			request.EventPayload = []byte(`{"action":"studio:task_completed"}`)
		}
		start := time.Now()
		if got := runner.Run(request, recorded.emit); got != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
			t.Fatalf("The runner returned %s.", got)
		}
		if ended := recorded.wait(t, 15*time.Second); ended.GetOutcome() != linkv1.RunState_RUN_STATE_PASSED {
			t.Fatalf("The run ended as %v. The first step logged %q.", ended, readStepLog(t, runner, id, 0, 0))
		}
		for _, event := range recorded.snapshot() {
			step := event.GetActionStepChanged()
			if step.GetStep() == 3 && step.GetState() == linkv1.RunState_RUN_STATE_RUNNING {
				starts = append(starts, event.GetHappenedAt().AsTime().Sub(start))
				break
			}
		}
	}
	if len(starts) != 2 {
		t.Fatal("The runner did not report the first shell step on both runs.")
	}
	t.Logf("Time to the first shell step: first run %s, second run %s.", starts[0], starts[1])
	fetches, err := os.ReadFile(fetchLog)
	if err != nil || string(fetches) != "refs/tags/v1:refs/tags/v1\n"+sha+"\n" {
		t.Fatalf("The runs should share one fetch for each version, got %q with error %v.", fetches, err)
	}
}
