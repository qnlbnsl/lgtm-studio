//go:build !windows

package signing

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}
func secureKeyFolder(path string, info os.FileInfo) bool {
	return info.Mode().Perm() == 0700 || os.Chmod(path, 0700) == nil
}

func runDetached(cmd *exec.Cmd) error { return cmd.Run() }
func keygenPath() (string, error)     { return exec.LookPath("ssh-keygen") }
