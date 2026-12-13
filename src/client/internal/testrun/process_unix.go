//go:build !windows

package testrun

import (
	"os/exec"
	"syscall"
)

func startProcess(cmd *exec.Cmd, _ bool) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	group := cmd.Process.Pid
	return func() { killGroup(group) }, nil
}

func killGroup(group int) {
	if group > 0 {
		_ = syscall.Kill(-group, syscall.SIGKILL)
	}
}
