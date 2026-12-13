//go:build !windows

package previews

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

func previewCommand(command string) (*exec.Cmd, error) {
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}

func (p *preview) runningRecord() record {
	return record{ID: p.id, Group: p.group, Start: processStart(p.group)}
}

func startTree(cmd *exec.Cmd) (func(time.Duration), error) {
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	group := cmd.Process.Pid
	return func(grace time.Duration) { stopGroup(group, grace) }, nil
}

func stopGroup(group int, grace time.Duration) {
	signalGroup(group, syscall.SIGTERM)
	if !groupGone(group, grace) {
		signalGroup(group, syscall.SIGKILL)
	}
}

func (r *Runner) recoverGroups(earlier []record) {
	for _, line := range earlier {
		// A client that ended without its stop left the group running. Only a group that is still
		// the preview's is stopped.
		if ownGroup(line) {
			r.wait.Add(1)
			go func() {
				defer r.wait.Done()
				stopGroup(line.Group, r.opts.StopGrace)
			}()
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
