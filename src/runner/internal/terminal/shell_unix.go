//go:build !windows

package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// shellPath is the shell named by SHELL, or /bin/sh.
func shellPath(env []string) string {
	for i := len(env) - 1; i >= 0; i-- {
		if value, ok := strings.CutPrefix(env[i], "SHELL="); ok && filepath.IsAbs(value) {
			return value
		}
	}
	return "/bin/sh"
}

// alive says whether a process runs.
func alive(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || errors.Is(err, unix.EPERM)
}

func detachKeeper(cmd *exec.Cmd) {
	cmd.Dir = "/"
	// The keeper leads a session of its own, so that neither the runner's end nor a signal to the
	// runner's process group reaches it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func releaseHandoff() {
	if null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		for _, fd := range []int{0, 1, 2} {
			_ = unix.Dup2(int(null.Fd()), fd)
		}
		_ = null.Close()
	}
}

type shellProcess struct {
	*os.File
	cmd *exec.Cmd
}

func startShell(h handoff, dir string) (*shellProcess, *os.File, error) {
	cmd := exec.Command(h.Shell)
	// A login shell, as a terminal program starts one.
	cmd.Args = []string{"-" + filepath.Base(h.Shell)}
	cmd.Env = h.Env
	cmd.Dir = h.Cwd
	metadata, writer, err := configureMetadata(cmd, dir)
	if err != nil {
		return nil, nil, ErrStart
	}
	if writer != nil {
		defer writer.Close()
	}
	master, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: h.Cols, Rows: h.Rows})
	if err != nil {
		if metadata != nil {
			_ = metadata.Close()
		}
		return nil, nil, err
	}
	return &shellProcess{File: master, cmd: cmd}, metadata, nil
}

func (s *shellProcess) kill() { _ = unix.Kill(-s.cmd.Process.Pid, unix.SIGKILL) }
func (s *shellProcess) wait() int32 {
	_ = s.cmd.Wait()
	code := int32(s.cmd.ProcessState.ExitCode())
	if status, ok := s.cmd.ProcessState.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		code = 128 + int32(status.Signal())
	}
	return code
}

func (s *shellProcess) resize(cols, rows uint16) error {
	return pty.Setsize(s.File, &pty.Winsize{Cols: cols, Rows: rows})
}

func (k *keeper) hangupShell() {
	pid := k.shell.cmd.Process.Pid
	_ = unix.Kill(-pid, unix.SIGHUP)
	_ = unix.Kill(pid, unix.SIGHUP)
	time.AfterFunc(hangupGrace, func() {
		k.mu.Lock()
		ended := k.ended
		k.mu.Unlock()
		if !ended {
			_ = unix.Kill(-pid, unix.SIGKILL)
		}
	})
}

func agentSize(terminal io.ReadWriteCloser) (int, int, error) {
	master, ok := terminal.(*os.File)
	if !ok || master == nil {
		return 0, 0, ErrAgentTerminal
	}
	cols, rows := 80, 24
	if fd, err := master.SyscallConn(); err == nil {
		_ = fd.Control(func(raw uintptr) {
			size, err := unix.IoctlGetWinsize(int(raw), unix.TIOCGWINSZ)
			if err == nil && ValidSize(uint32(size.Col), uint32(size.Row)) {
				cols, rows = int(size.Col), int(size.Row)
			}
		})
	}
	return cols, rows, nil
}

func resizeAgentMaster(terminal io.ReadWriteCloser, cols, rows uint16) error {
	master, ok := terminal.(*os.File)
	if !ok {
		return ErrDetached
	}
	fd, err := master.SyscallConn()
	if err != nil {
		return ErrDetached
	}
	var resizeErr error
	if err := fd.Control(func(raw uintptr) {
		resizeErr = unix.IoctlSetWinsize(int(raw), unix.TIOCSWINSZ, &unix.Winsize{Col: cols, Row: rows})
	}); err != nil {
		return err
	}
	return resizeErr
}
