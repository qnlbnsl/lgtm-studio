//go:build !windows

package previews

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

func previewCommand(command string) (*exec.Cmd, error) {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}

func (p *preview) runningRecord() record {
	return record{ID: p.id, Group: p.group, Start: processStart(p.group)}
}

func (p *preview) startTree(cmd *exec.Cmd) (func(time.Duration), error) {
	if err := workload.Start(cmd); err != nil {
		return nil, err
	}
	group := cmd.Process.Pid
	p.memoryBytes = func() uint64 { return treeMemory(group) }
	return func(grace time.Duration) { stopGroup(group, grace) }, nil
}

// macOS and Linux without a delegated memory controller need no privileges
// to read resident sizes. Include reparented group members and descendants
// that created their own process groups. Count each process only once.
func treeMemory(group int) uint64 {
	var total uint64
	walkPreviewTree(group, func(_ int, bytes uint64) bool { total += bytes; return false })
	return total
}

func walkPreviewTree(group int, visit func(int, uint64) bool) bool {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/ps", "-A", "-o", "pid=,ppid=,pgid=,rss=")
	cmd.Env = []string{"LC_ALL=C"}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	children := make(map[int][]int)
	resident := make(map[int]uint64)
	var pending []int
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 4 {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		parent, _ := strconv.Atoi(fields[1])
		pgid, _ := strconv.Atoi(fields[2])
		kib, _ := strconv.ParseUint(fields[3], 10, 64)
		resident[pid] = kib << 10
		if pgid == group {
			pending = append(pending, pid)
		} else {
			children[parent] = append(children[parent], pid)
		}
	}
	for len(pending) != 0 {
		pid := pending[0]
		if visit(pid, resident[pid]) {
			return true
		}
		pending = append(pending[1:], children[pid]...)
	}
	return false
}

// stopGroup returns whether the group disappeared during the grace period.
func stopGroup(group int, grace time.Duration) bool {
	signalGroup(group, syscall.SIGTERM)
	if groupGone(group, grace) {
		return true
	}
	signalGroup(group, syscall.SIGKILL)
	return false
}

func recoverGroup(ctx context.Context, line record, grace time.Duration) {
	// Only stop a group that still belongs to this preview.
	if !ownGroup(line) || stopGroup(line.Group, grace) {
		return
	}
	// Sending SIGKILL can return before the last process releases its
	// port. The new runner cannot use Wait on the old runner's children.
	for ctx.Err() == nil {
		if groupGone(line.Group, readyPoll) {
			return
		}
	}
}

// signalGroup sends a signal to a process group. A group that is gone is not an error.
func signalGroup(group int, signal syscall.Signal) {
	if group > 1 {
		_ = syscall.Kill(-group, signal)
	}
}

// groupGone waits until no process of the group is left, for at most limit.
func groupGone(group int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		if err := syscall.Kill(-group, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ownGroup says whether the group of a line of the state file is still the preview's. A group whose
// leader runs is the preview's only when the leader's start time is the recorded one. A group
// whose leader is gone keeps its number until its last process ends, so it is still the preview's.
func ownGroup(line record) bool {
	if line.Group <= 1 {
		return false
	}
	if err := syscall.Kill(-line.Group, 0); err != nil {
		return false
	}
	if err := syscall.Kill(line.Group, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	start := processStart(line.Group)
	return start != 0 && start == line.Start
}
