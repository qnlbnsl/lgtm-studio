//go:build !windows

package actions

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

type actionTree struct{}

func (c *run) startRunner(cmd *exec.Cmd) error {
	// The agent supervisor and its children share a process group. Each step runs in its
	// own session, which the runner finds by the run's LGTM_RUN_ID.
	cmd.Cancel = func() error { return signalGroup(cmd.Process.Pid, syscall.SIGTERM) }
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return workload.Start(cmd)
}

func (c *run) waitRunner(cmd *exec.Cmd, reader *os.File) error {
	c.read(reader)
	_ = reader.Close()
	return cmd.Wait()
}

// reap ends a job and its process groups, or the entire run for an empty job.
func (r *Runner) reap(runID string, runnerPID int, job string) {
	targets := r.runProcesses(runID, job)
	withRunner := job == ""
	if withRunner && runnerPID > 0 {
		targets = append(targets, runnerPID)
	}
	own := os.Getpid()
	ownGroup := syscall.Getpgrp()
	var pids, groups []int
	seen := make(map[int]bool)
	for _, pid := range targets {
		if pid <= 1 || pid == own || (!withRunner && pid == runnerPID) || seen[pid] {
			continue
		}
		seen[pid] = true
		pids = append(pids, pid)
		group, err := syscall.Getpgid(pid)
		if err != nil || group <= 1 || group == ownGroup || seen[-group] {
			continue
		}
		if !withRunner && group == runnerPID {
			continue
		}
		seen[-group] = true
		groups = append(groups, group)
	}
	if len(pids) == 0 && len(groups) == 0 {
		return
	}
	signalAll := func(sig syscall.Signal) {
		for _, group := range groups {
			_ = syscall.Kill(-group, sig)
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, sig)
		}
	}
	signalAll(syscall.SIGTERM)
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		timer := time.NewTimer(r.opts.StopGrace)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.ctx.Done():
		}
		signalAll(syscall.SIGKILL)
	}()
}

// signalGroup signals a process group.
func signalGroup(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return nil
	}
	return syscall.Kill(-pid, sig)
}

// runProcesses lists the processes whose environment holds LGTM_RUN_ID of the run. Linux reads
// /proc, and macOS asks ps for the environments of the user's processes.
func (r *Runner) runProcesses(runID, job string) []int {
	if !validRunID(runID) {
		return nil
	}
	marker := "LGTM_RUN_ID=" + runID
	if runtime.GOOS != "linux" {
		return psProcesses(marker, job)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		if err != nil {
			continue
		}
		found, matches := false, job == ""
		for field := range bytes.SplitSeq(data, []byte{0}) {
			found = found || string(field) == marker
			matches = matches || string(field) == "GITHUB_JOB="+job
			if found && matches {
				out = append(out, pid)
				break
			}
		}
	}
	return out
}

// psProcesses lists the processes whose environment, as ps shows it after the command, holds the
// marker.
func psProcesses(marker, job string) []int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-A", "-E", "-ww", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		found, matches := false, job == ""
		for _, field := range fields[1:] {
			found = found || field == marker
			matches = matches || field == "GITHUB_JOB="+job
		}
		if !found || !matches {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}
