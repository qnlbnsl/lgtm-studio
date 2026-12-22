//go:build !windows

package terminal

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The keeper starts the shell as the leader of a separate session and group.
// Only the keeper's direct child identifies that group.
func shellGroup(t *testing.T, keeperPID int) int {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "ps", "-A", "-o", "pid=,ppid=,pgid=").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		var pid, parent, group int
		if _, err := fmt.Sscan(line, &pid, &parent, &group); err == nil && parent == keeperPID && pid == group && group > 1 {
			return group
		}
	}
	t.Fatalf("keeper %d has no shell process group", keeperPID)
	return 0
}

// Bash saves its history on hangup. The subtest must leave no writer behind
// for the parent's temporary home cleanup.
func TestShellCleanupWaitsForBash(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is unavailable")
	}
	home := t.TempDir()
	var group int
	t.Run("login shell", func(t *testing.T) {
		manager := newTestManager(t, t.TempDir())
		manager.opts.Env = []string{"HOME=" + home, "SHELL=" + bash, "PATH=" + os.Getenv("PATH")}
		a := openTestShell(t, manager, "history", home)
		defer a.Close()
		rec, err := manager.find("history")
		if err != nil {
			t.Fatal(err)
		}
		group = shellGroup(t, rec.PID)
		if err := a.Write([]byte("echo history-$((20+22))\n")); err != nil {
			t.Fatal(err)
		}
		read(a).until(t, "history-42")
	})
	if group > 1 && alive(-group) {
		t.Fatalf("bash group %d can still write to the home folder", group)
	}
}
