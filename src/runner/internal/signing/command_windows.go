package signing

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/winjob"
	"golang.org/x/sys/windows"
)

func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
func secureKeyFolder(path string, info os.FileInfo) bool { return platform.PrivatePath(path, info) }

func runDetached(cmd *exec.Cmd) error {
	job, err := winjob.Start(cmd)
	if err != nil {
		return err
	}
	defer job.Close()
	return cmd.Wait()
}

func keygenPath() (string, error) {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	path := filepath.Join(system, "OpenSSH", "ssh-keygen.exe")
	if !platform.TrustedPath(path) {
		return "", os.ErrPermission
	}
	return path, nil
}
