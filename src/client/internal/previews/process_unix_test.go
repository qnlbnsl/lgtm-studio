//go:build !windows

package previews

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"golang.org/x/sys/unix"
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

// G2, the client's half: a client restart stops its previews, and the next client reports each one
// as stopped, also when the earlier client ended without its stop.
func TestRestartStopsPreviewsAndReportsThem(t *testing.T) {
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

	// Both previews end with the client's end.
	first.Shutdown()
	if groupAlive(groupOne) || groupAlive(groupTwo) {
		t.Fatal("the client's end left a preview running")
	}

	// A crashed client: its preview's group is recorded and still running.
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
		t.Fatal("the next client left the group of a crashed client's preview running")
	}
}

func TestDotenvPreview(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := New(Options{StateDir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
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
	r, err := New(Options{StateDir: t.TempDir(), Env: []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	got := newReports()
	command := productVariable + "=serve exec ./product"
	if outcome := r.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: dir, Command: command, Port: freePort(t)}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal(outcome)
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
}
