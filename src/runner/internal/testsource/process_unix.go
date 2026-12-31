//go:build !windows

package testsource

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/workload"
)

func startGit(cmd *exec.Cmd) (func(), error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
			return os.ErrProcessDone
		}
		return nil
	}
	return func() {}, workload.Start(cmd)
}
