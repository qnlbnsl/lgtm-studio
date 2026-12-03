package sandbox

import (
	"context"
	"errors"
	"os"
	"syscall"
)

// Choose returns the sandbox program of macOS, sandbox-exec, and reports false when it is missing.
// The pinned bubblewrap of Linux has no meaning here.
func Choose(string) (string, bool) {
	return chooseProgram(ProbeOptions{})
}

// chooseProgram is the platform's choice of the sandbox program: sandbox-exec of the system.
func chooseProgram(ProbeOptions) (string, bool) {
	info, err := os.Stat(seatbeltProgram)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return "", false
	}
	return seatbeltProgram, true
}

// programVersion is the platform's version of the sandbox program. Seatbelt has none to report.
func programVersion(context.Context, string) (string, error) { return "", nil }

// checkProcesses is the last check of the probe on macOS. Other processes stay visible there
// (rule 45), so the probe checks instead that a signal does not reach its parent, the client
// outside the sandbox. The signal is SIGCONT, which does nothing to a running process.
func checkProcesses() error {
	parent := os.Getppid()
	if parent <= 1 {
		return errors.New("the probe has no parent outside the sandbox")
	}
	err := syscall.Kill(parent, syscall.SIGCONT)
	if err == nil {
		return errors.New("a signal reached a process outside the sandbox")
	}
	if errors.Is(err, syscall.ESRCH) {
		return errors.New("the probe's parent is gone")
	}
	return nil
}
