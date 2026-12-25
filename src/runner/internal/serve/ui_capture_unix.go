//go:build !windows

package serve

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

func prepareCapture(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }

// endCapture ends Node and the browser that it started. Playwright starts Chromium in a process group
// of its own, so the end of Node's group does not reach it. On SIGTERM the script exits, and Playwright
// then kills the browser and removes its profile. A Node that hangs is stopped, so that it starts
// nothing more, and each process below it is killed with its group.
func endCapture(cmd *exec.Cmd, ended <-chan struct{}) {
	node := cmd.Process.Pid
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-ended:
		return
	case <-time.After(2 * time.Second):
	}
	_ = syscall.Kill(-node, syscall.SIGSTOP)
	for _, pid := range descendants(node) {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	_ = syscall.Kill(-node, syscall.SIGKILL)
	<-ended
}

func descendants(root int) []int {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=").Output()
	children := map[int][]int{}
	for line := range strings.Lines(string(out)) {
		var pid, parent int
		if _, err := fmt.Sscan(line, &pid, &parent); err == nil && pid > 1 {
			children[parent] = append(children[parent], pid)
		}
	}
	found := children[root]
	for i := 0; i < len(found); i++ {
		found = append(found, children[found[i]]...)
	}
	return found
}
