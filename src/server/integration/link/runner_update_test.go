package linktest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// TestManagedRunnerFollowsTheLinkRevision runs a real runner program that speaks the preceding
// revision of the link. The server refuses the link to it and gives it the program of this release.
// The runner ends with the status of a restart, and the new program connects with the same state.
//
// The first program is the source of today with the number of the preceding revision. The test does
// not build a runner of revision 7 as it was released. It therefore does not prove that such a runner
// finishes its download within its own limit of 14 seconds, or that it reads this server's answers.
func TestManagedRunnerFollowsTheLinkRevision(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	root, downloads, release := runnerDownloads(t)
	bin := filepath.Join(t.TempDir(), "lgtm-runner")
	buildRunnerOfRevision(t, root, release, linkrevision.Current)
	buildRunnerOfRevision(t, root, bin, linkrevision.Current-1)

	server := startPairedServer(t, servertest.Options{Password: fixturePassword, RunnerDownloads: downloads})
	clients := server.Clients(t)
	opts := newClient(t, new(diagnostics))
	id := join(t, clients, opts, server.URL)
	run := func(ctx context.Context, log *bytes.Buffer) *exec.Cmd { return managedRunner(t, ctx, opts, bin, log) }
	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()

	var log bytes.Buffer
	approve(t, clients, id, "station")
	first := run(ctx, &log)
	_ = first.Run()
	if code := first.ProcessState.ExitCode(); code != 75 {
		t.Fatalf("The runner of the preceding revision exited with status %d, want 75 for a restart. Its log: %s", code, log.String())
	}
	installed, err := os.ReadFile(bin)
	wanted, wantedErr := os.ReadFile(release)
	if err != nil || wantedErr != nil || !bytes.Equal(installed, wanted) {
		t.Fatal("The runner did not install the program of the server.")
	}
	db := openObserver(t, server)
	if scalar[bool](t, db, "SELECT EXISTS (SELECT FROM link_runs WHERE machine_id=$1)", id) {
		t.Fatal("The server admitted the runner of the preceding revision.")
	}

	log.Reset()
	second := run(ctx, &log)
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	waitForClient(t, clients, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	cancel()
	_ = second.Wait()
}

// TestFirstStartWaitsForTheRunnersUpdate approves a real managed runner on its live connection, while
// the server hands out another build of the same revision. The server ends that connection, and the
// runner connects again, installs that build and ends for a restart. The machine is ready only when the new program reported.
func TestFirstStartWaitsForTheRunnersUpdate(t *testing.T) {
	t.Parallel()
	requirePostgres(t)
	if runtime.GOOS == "darwin" {
		t.Skip("A program with bytes after its signature does not start on macOS.")
	}
	root, downloads, release := runnerDownloads(t)
	bin := filepath.Join(t.TempDir(), "lgtm-runner")
	buildRunnerOfRevision(t, root, release, linkrevision.Current)
	program, err := os.ReadFile(release)
	if err != nil || os.WriteFile(bin, append(program, 0), 0o700) != nil {
		t.Fatal("Could not write the other build of the runner.")
	}
	server := startPairedServer(t, servertest.Options{Password: fixturePassword, RunnerDownloads: downloads})
	clients := server.Clients(t)
	opts := newClient(t, new(diagnostics))
	id := join(t, clients, opts, server.URL)
	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()

	var log bytes.Buffer
	first := managedRunner(t, ctx, opts, bin, &log)
	if err := first.Start(); err != nil {
		t.Fatal(err)
	}
	for {
		row := waitForClient(t, clients, id, webv1.RunnerState_RUNNER_STATE_WAITING_FOR_APPROVAL)
		if row.GetConnectedAt() != nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	approve(t, clients, id, "station")
	_ = first.Wait()
	if code := first.ProcessState.ExitCode(); code != 75 {
		t.Fatalf("The approved runner exited with status %d, want 75 for a restart. Its log: %s", code, log.String())
	}
	rows, _ := snapshot(t, clients)
	if len(rows) != 1 || rows[0].GetState() == webv1.RunnerState_RUNNER_STATE_ONLINE || rows[0].GetStart().GetHostName() == "" {
		t.Fatalf("The machine did not stay in its first start while the runner restarts: %v.", rows)
	}

	log.Reset()
	second := managedRunner(t, ctx, opts, bin, &log)
	if err := second.Start(); err != nil {
		t.Fatal(err)
	}
	if row := waitForClient(t, clients, id, webv1.RunnerState_RUNNER_STATE_ONLINE); row.GetStart() != nil {
		t.Fatal("The first start did not end when the new program was online.")
	}
	cancel()
	_ = second.Wait()
}

// runnerDownloads returns the root of the repository, a folder of downloads and the path in it
// of the runner for this system, which the test builds.
func runnerDownloads(t *testing.T) (_, downloads, release string) {
	t.Helper()
	artifact := "lgtm-runner-" + runtime.GOOS + "-" + runtime.GOARCH
	root, err := filepath.Abs("../../../..")
	if err != nil {
		t.Fatal(err)
	}
	downloads = t.TempDir()
	for _, name := range []string{"lgtm-runner-darwin-arm64", "lgtm-runner-linux-amd64", "lgtm-runner-linux-arm64",
		"lgtm-act-darwin-arm64", "lgtm-act-linux-amd64", "lgtm-act-linux-arm64"} {
		if err := os.WriteFile(filepath.Join(downloads, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"install-runner.sh", "dev.lgtmstudio.runner.plist", "lgtm-runner.service"} {
		body, err := os.ReadFile(filepath.Join(root, "deploy", name))
		if err != nil || os.WriteFile(filepath.Join(downloads, name), body, 0o600) != nil {
			t.Fatalf("Could not copy deploy/%s.", name)
		}
	}
	// The Go tool replaces no file that is not a program.
	release = filepath.Join(downloads, artifact)
	if err := os.Remove(release); err != nil {
		t.Fatalf("The server hands out no runner for this system: %v", err)
	}
	return root, downloads, release
}

// managedRunner returns the command of the installed runner program, which the server can replace.
func managedRunner(t *testing.T, ctx context.Context, opts runnertest.Options, bin string, log *bytes.Buffer) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, "run")
	cmd.Env = []string{"HOME=" + opts.Getenv("HOME"), "PATH=/usr/bin:/bin", "TMPDIR=" + t.TempDir(),
		"LGTM_RUNNER_STATE_DIR=" + opts.StateDir, "LGTM_MANAGED_RUNNER=" + bin}
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	return cmd
}

// buildRunnerOfRevision builds the runner of this checkout with another number for its revision.
func buildRunnerOfRevision(t *testing.T, root, output string, revision int) {
	t.Helper()
	dir := t.TempDir()
	source, overlay := filepath.Join(dir, "revision.go"), filepath.Join(dir, "overlay.json")
	replaced, err := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(root, "src/contracts/linkrevision/revision.go"): source}})
	if err != nil || os.WriteFile(source, fmt.Appendf(nil, "package linkrevision\n\nconst Current = %d\n", revision), 0o600) != nil ||
		os.WriteFile(overlay, replaced, 0o600) != nil {
		t.Fatal("Could not write the overlay of the revision.")
	}
	ctx, cancel := fixtureContext(t, 3*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-overlay", overlay, "-o", output, "./src/runner/cmd/lgtm-runner")
	build.Dir = root
	build.Env = append(os.Environ(), "GOPROXY=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the runner of revision %d: %s", revision, out)
	}
}
