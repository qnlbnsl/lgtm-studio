//go:build !windows

package testrun

import (
	"os/exec"
	"runtime"
	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

func startProcess(cmd *exec.Cmd, _ bool) (func(), func() uint64, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := workload.Start(cmd); err != nil {
		return nil, nil, err
	}
	group := cmd.Process.Pid
	return func() { killGroup(group) }, func() uint64 {
		if cmd.ProcessState == nil {
			return 0
		}
		usage, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage)
		if !ok || usage.Maxrss <= 0 {
			return 0
		}
		if runtime.GOOS == "darwin" {
			return uint64(usage.Maxrss)
		}
		return uint64(usage.Maxrss) * 1024
	}, nil
}

func killGroup(group int) {
	if group > 0 {
		_ = syscall.Kill(-group, syscall.SIGKILL)
	}
}
