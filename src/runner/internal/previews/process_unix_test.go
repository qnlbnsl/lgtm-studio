//go:build !windows

package previews

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testgit"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func watchParent() {
	// The test runner owns the only reader of this pipe. Its exit closes the pipe even when
	// it cannot run cleanup, such as when the test binary times out.
	go func() {
		pipe := []unix.PollFd{{Fd: int32(os.Stderr.Fd())}}
		for {
			if _, err := unix.Poll(pipe, -1); !errors.Is(err, unix.EINTR) {
				os.Exit(0)
			}
		}
	}()
}

// groupAlive says whether a process of the group remains.
func groupAlive(group int) bool { return !errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) }

// G2, the runner's half: a runner restart stops its previews, and the next runner reports each one
// as stopped, also when the earlier runner ended without its stop.
func TestRestartStopsPreviewsAndReportsThem(t *testing.T) {
	// Serial. Crash cleanup signals the saved preview process group.
	stateDir := t.TempDir()
	first := newRunner(t, stateDir)
	got := newReports()
	const previewTwo = "0190a1b2-c3d4-7e5f-8a9b-000000000002"
	for _, id := range []string{previewOne, previewTwo} {
		port := freePort(t)
		if outcome := first.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: id, CheckoutPath: t.TempDir(), Command: "sleep 300", Port: port}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
			t.Fatalf("outcome %v", outcome)
		}
	}
	first.mu.Lock()
	groupOne, groupTwo := first.previews[previewOne].group, first.previews[previewTwo].group
	first.mu.Unlock()

	// Both previews end with the runner's end.
	first.Shutdown()
	if groupAlive(groupOne) || groupAlive(groupTwo) {
		t.Fatal("the runner's end left a preview running")
	}

	// A crashed runner: its preview's group is recorded and still running.
	crashedDir := t.TempDir()
	crashed := newRunner(t, crashedDir)
	if outcome := crashed.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "sleep 300", Port: freePort(t)}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome %v", outcome)
	}
	crashed.mu.Lock()
	crashedGroup := crashed.previews[previewOne].group
	crashed.mu.Unlock()
	t.Cleanup(func() { signalGroup(crashedGroup, syscall.SIGKILL); crashed.Shutdown() })

	for _, dir := range []string{stateDir, crashedDir} {
		next := newRunner(t, dir)
		after := newReports()
		next.Bind(context.Background(), after.emit)
		after.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
		if dir == stateDir {
			after.wait(t, previewTwo, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
		}
		next.Shutdown()
		if _, err := os.Stat(filepath.Join(dir, stateFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the reported previews stay in the state file: %v", err)
		}
	}
	if groupAlive(crashedGroup) {
		t.Fatal("the next runner left the group of a crashed runner's preview running")
	}
}

func sandboxedPreviewRunner(t *testing.T) *Runner {
	t.Helper()
	program, ok := sandbox.Choose(os.Getenv("LGTM_TEST_BUBBLEWRAP"))
	if !ok {
		t.Skip("No system sandbox or pinned test program is available.")
	}
	r, err := New(Options{StateDir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}, SandboxProgram: func(context.Context) (string, error) { return program, nil }})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Shutdown)
	return r
}

func TestDotenvPreview(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	r := sandboxedPreviewRunner(t)
	got := newReports()
	command := `if cat .env 2>/dev/null; then echo exposed; else echo protected; fi; exit 1`
	if outcome := r.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: dir, Command: command, Port: freePort(t)}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(outcome)
	}
	events := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	if got := events[len(events)-1].GetError(); !strings.Contains(got, "protected") || strings.Contains(got, "private") {
		t.Fatalf("preview returned %q", got)
	}
}

func TestPreviewRequiresVerifiedSandbox(t *testing.T) {
	t.Parallel()
	r, err := New(Options{StateDir: t.TempDir(), SandboxProgram: func(context.Context) (string, error) { return "", errors.New("missing") }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	got := newReports()
	if outcome := r.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "exit 0", Port: freePort(t)}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatal("started without the sandbox")
	}
}

func TestSandboxedPreviewServes(t *testing.T) {
	// Serial. Shutdown signals the sandboxed preview process group.
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "product"), binary, 0700); err != nil {
		t.Fatal(err)
	}
	r := sandboxedPreviewRunner(t)
	got := newReports()
	command := productVariable + "=serve exec ./product"
	if err := os.Mkdir(filepath.Join(dir, "static"), 0700); err != nil {
		t.Fatal(err)
	}
	port := freePort(t)
	if outcome := r.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: dir, Command: command, ComponentPath: "static", Port: port}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(outcome)
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	// The sandbox must pass the replacement port to the shell and the
	// process that actually listens must belong to this new launch.
	second := importProduct(t, 1, port)
	second.CheckoutPath = dir
	// With existing packages only, pnpm must not start an implicit install.
	second.Command = `test "$PNPM_CONFIG_VERIFY_DEPS_BEFORE_RUN" = false && test "$npm_config_verify_deps_before_run" = false && PREVIEW_LABEL=1 ` + command + ` --port "$PORT"`
	if r.Run(second, got.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("could not start the second sandbox")
	}
	got.wait(t, second.PreviewId, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	if readImportProduct(t, r, second.PreviewId, 1) == port {
		t.Fatal("sandbox reached the first preview")
	}
}

func TestStopDuringPreviewSandboxCheck(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	release := make(chan struct{})
	r, err := New(Options{StateDir: t.TempDir(), SandboxProgram: func(ctx context.Context) (string, error) {
		close(entered)
		select {
		case <-ctx.Done():
		case <-release:
		}
		return "", errors.New("cancelled")
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	defer close(release)
	got := newReports()
	request := &linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "exit 0", Port: freePort(t)}
	done := make(chan linkv1.CommandOutcome, 1)
	go func() { done <- r.Run(request, got.emit) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("sandbox was never checked")
	}
	go r.Stop(&linkv1.StopPreviewCommand{PreviewId: previewOne}, got.emit)
	select {
	case result := <-done:
		if result != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
			t.Fatal(result)
		}
	case <-time.After(testtime.Prompt(t, time.Second)):
		t.Fatal("a stop was blocked by the sandbox check")
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
}

// The package source is a local fixture. npm must never fetch or run the
// install script, and the original command runs only after the module resolves.
func TestImportOfflinePreviewPreparation(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm unavailable")
	}
	dir := packageFixture(t, map[string]string{
		"web/package.json":        `{"name":"example","version":"1.0.0","dependencies":{"sample":"file:./sample"},"scripts":{"postinstall":"touch unexpected"}}`,
		"web/sample/package.json": `{"name":"sample","version":"1.0.0"}`,
		"requirements.txt":        "unrelated-root-package==1.0.0",
		"web/package-lock.json":   `{"name":"example","version":"1.0.0","lockfileVersion":3,"packages":{"":{"name":"example","version":"1.0.0","dependencies":{"sample":"file:./sample"}},"node_modules/sample":{"resolved":"sample","link":true},"sample":{"name":"sample","version":"1.0.0"}}}`,
	})
	runOfflinePreview(t, dir, "web", nil, "test -f web/node_modules/sample/package.json && test ! -e web/unexpected")
}

func runOfflinePreview(t *testing.T, dir, app string, locks []string, check string) {
	t.Helper()
	cmd, err := previewCommand(check + " && echo preview-ready")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "npm_config_offline=true", "PNPM_CONFIG_OFFLINE=true", "COREPACK_ENABLE_NETWORK=0"}
	if _, err := preparePreview(t.Context(), cmd, t.TempDir(), []string{app + "/package.json"}, locks, nil); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "preview-ready") {
		t.Fatalf("preview preparation: %s (%v)", out, err)
	}
}

// Both lockfiles resolve the app's dependency entirely inside the checkout.
// Installing the other workspace would leave an extra link.
func TestOfflineWorkspacePreview(t *testing.T) {
	t.Parallel()
	for _, manager := range []string{"pnpm", "npm"} {
		t.Run(manager, func(t *testing.T) {
			if _, err := exec.LookPath(manager); err != nil {
				t.Skip(err)
			}
			files := map[string]string{
				"requirements.txt":         "unrelated==1.0",
				"package.json":             `{"name":"root","private":true,"workspaces":["apps/*","libs/*"]}`,
				"apps/other/package.json":  `{"name":"other","version":"1.0.0"}`,
				"libs/shared/package.json": `{"name":"shared","version":"1.0.0"}`,
			}
			lock, check := "package-lock.json", "test -f node_modules/shared/package.json && test ! -e node_modules/other"
			if manager == "npm" {
				files["apps/site/package.json"] = `{"name":"site","version":"1.0.0","dependencies":{"shared":"*"}}`
				files[lock] = `{"name":"root","lockfileVersion":3,"requires":true,"packages":{
					"":{"name":"root","workspaces":["apps/*","libs/*"]},
					"apps/other":{"version":"1.0.0"},
					"apps/site":{"version":"1.0.0","dependencies":{"shared":"*"}},
					"libs/shared":{"version":"1.0.0"},
					"node_modules/other":{"resolved":"apps/other","link":true},
					"node_modules/shared":{"resolved":"libs/shared","link":true},
					"node_modules/site":{"resolved":"apps/site","link":true}}}`
			} else {
				lock, check = "pnpm-lock.yaml", "test -f apps/site/node_modules/shared/package.json && test ! -e apps/other/node_modules/shared"
				files["pnpm-workspace.yaml"] = "packages: ['apps/*', 'libs/*']\noffline: true\n"
				files["apps/site/package.json"] = `{"name":"site","version":"1.0.0","dependencies":{"shared":"workspace:*"}}`
				files["apps/other/package.json"] = `{"name":"other","version":"1.0.0","dependencies":{"shared":"workspace:*"}}`
				files[lock] = `lockfileVersion: '9.0'
settings:
  autoInstallPeers: true
  excludeLinksFromLockfile: false
importers:
  .: {}
  apps/other:
    dependencies:
      shared:
        specifier: workspace:*
        version: link:../../libs/shared
  apps/site:
    dependencies:
      shared:
        specifier: workspace:*
        version: link:../../libs/shared
  libs/shared: {}
`
			}
			runOfflinePreview(t, packageFixture(t, files), "apps/site", []string{lock}, check)
		})
	}
}

// The server's TestManagedImportPreview checks the same wire fixture.
func TestSnapshotToRunningNestedPreview(t *testing.T) {
	pnpm, err := exec.LookPath("pnpm")
	if err != nil {
		t.Skip(err)
	}
	r := sandboxedPreviewRunner(t)
	r.opts.Env = []string{"PATH=" + filepath.Dir(pnpm) + ":/usr/bin:/bin", "HOME=" + os.Getenv("HOME"), "PNPM_CONFIG_OFFLINE=true", "COREPACK_ENABLE_NETWORK=0", "npm_config_offline=true"}
	dir := packageFixture(t, map[string]string{
		"package.json":                  `{"name":"root","private":true}`,
		"requirements.txt":              "not-a-dependency==1",
		"pnpm-workspace.yaml":           "packages: ['src/client/*', 'src/contracts']\noffline: true\n",
		"src/client/ui/package.json":    `{"name":"site","dependencies":{"shared":"workspace:*"}}`,
		"src/client/ui/app/page.tsx":    "export default function Page(){return <main/>}",
		"src/client/tools/package.json": `{"name":"tools","dependencies":{"shared":"workspace:*"}}`,
		"src/client/tools/build.ts":     "export const version=1",
		"src/contracts/package.json":    `{"name":"shared","version":"1.0.0"}`,
		"pnpm-lock.yaml": `lockfileVersion: '9.0'
settings:
  autoInstallPeers: true
  excludeLinksFromLockfile: false
importers:
  .: {}
  src/contracts: {}
  src/client/ui:
    dependencies:
      shared:
        specifier: workspace:*
        version: link:../../contracts
  src/client/tools:
    dependencies:
      shared:
        specifier: workspace:*
        version: link:../../contracts
`,
	})
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-qm", "site"}} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = dir, testgit.Env()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s %v", out, err)
		}
	}
	c, err := (checkout.Locator{Workspace: filepath.Dir(dir)}).Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	inv, err := c.ImportSnapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../../contracts/testdata/preview-package.json")
	if err != nil {
		t.Fatal(err)
	}
	expected := new(linkv1.RunPreview)
	if err := protojson.Unmarshal(raw, expected); err != nil {
		t.Fatal(err)
	}
	req := new(linkv1.RunPreview)
	for _, g := range inv.Components {
		if g.Name == "src/client" {
			req.ComponentPath, req.PackageManifests, req.WorkspaceLockfiles = g.Name, g.PackageManifests, g.WorkspaceLockfiles
			req.PreparePackages = len(g.PackageManifests) > 0
		}
	}
	if !proto.Equal(req, expected) {
		t.Fatalf("scanned scope %v, want %v", req, expected)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "product"), binary, 0700); err != nil {
		t.Fatal(err)
	}
	req.PreviewId, req.Port, req.FolderTarget, req.CheckoutPath, req.SourceCommit = previewOne, freePort(t), inWorktree(), dir, inv.Head
	req.Command = "test -f src/client/ui/node_modules/shared/package.json && test ! -e src/client/tools/node_modules/shared && " + productVariable + "=serve exec ./product"
	got := newReports()
	if outcome := r.Run(req, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(outcome, got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED))
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
}

// startedGroup runs a stand-in product in dir and returns its process group once it answers.
func startedGroup(t *testing.T, runner *Runner, got *reports, id, dir string) int {
	t.Helper()
	request := &linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: id, CheckoutPath: dir, Command: productCommand(t), Port: freePort(t)}
	if outcome := runner.Run(request, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("The start of %s returned %v.", id, outcome)
	}
	got.wait(t, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	runner.mu.Lock()
	defer runner.mu.Unlock()
	return runner.previews[id].group
}

// Issue 2724: a preview whose folder was removed or replaced ends without a command of the server.
func TestPreviewEndsWithItsFolder(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	const replaced, kept = "0190a1b2-c3d4-7e5f-8a9b-000000000002", "0190a1b2-c3d4-7e5f-8a9b-000000000003"
	root := t.TempDir()
	folder := func(name string) string {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	removedDir, replacedDir := folder("removed"), folder("replaced")
	removedGroup := startedGroup(t, runner, got, previewOne, removedDir)
	replacedGroup := startedGroup(t, runner, got, replaced, replacedDir)
	keptGroup := startedGroup(t, runner, got, kept, folder("kept"))

	if err := os.RemoveAll(removedDir); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Rename(replacedDir, filepath.Join(root, "old")), os.Mkdir(replacedDir, 0o700)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{previewOne, replaced} {
		events := got.wait(t, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
		if last := events[len(events)-1]; last.GetError() != "" {
			t.Fatalf("The preview without its folder reported %v.", last)
		}
	}
	if groupAlive(removedGroup) || groupAlive(replacedGroup) {
		t.Fatal("A preview without its folder kept its processes.")
	}
	if !groupAlive(keptGroup) || !runner.Managed(kept) {
		t.Fatal("The preview of another folder ended too.")
	}
}

// Issue 2724: the runner stops the previews of a folder before it removes the folder.
func TestLeaveStopsThePreviewsOfOneFolder(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	const other = "0190a1b2-c3d4-7e5f-8a9b-000000000002"
	root := t.TempDir()
	leaving, staying := filepath.Join(root, "team"), filepath.Join(root, "team-2")
	if err := errors.Join(os.Mkdir(leaving, 0o700), os.Mkdir(staying, 0o700)); err != nil {
		t.Fatal(err)
	}
	group, otherGroup := startedGroup(t, runner, got, previewOne, leaving), startedGroup(t, runner, got, other, staying)
	if !runner.Runs(leaving) || runner.Runs(filepath.Join(root, "absent")) {
		t.Fatal("Runs does not name the folder of the preview.")
	}
	done, err := runner.Leave(t.Context(), leaving)
	if err != nil {
		t.Fatal(err)
	}
	if groupAlive(group) || runner.Runs(leaving) {
		t.Fatal("The preview still runs in the folder that is about to go.")
	}
	if !groupAlive(otherGroup) || !runner.Runs(staying) {
		t.Fatal("The preview of another team ended.")
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)

	again := &linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: leaving, Command: productCommand(t), Port: freePort(t)}
	if outcome := runner.Run(again, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatalf("A start during the removal returned %v.", outcome)
	}
	done()
	if outcome := runner.Run(again, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("A start in the folder that stayed returned %v.", outcome)
	}
}

// A preview that an earlier runner left ends before its folder goes, also when its stop is not reported yet.
func TestLeaveWaitsForThePreviewsOfAnEarlierRunner(t *testing.T) {
	t.Parallel()
	stateDir, dir := t.TempDir(), t.TempDir()
	crashed := newRunner(t, stateDir)
	got := newReports()
	group := startedGroup(t, crashed, got, previewOne, dir)
	t.Cleanup(func() { signalGroup(group, syscall.SIGKILL); crashed.Shutdown() })
	next := newRunner(t, stateDir)
	t.Cleanup(next.Shutdown)
	done, err := next.Leave(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer done()
	if groupAlive(group) {
		t.Fatal("The preview of the earlier runner still runs in the folder.")
	}
}
