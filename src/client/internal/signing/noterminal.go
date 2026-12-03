// Package signing runs Git's configured signing tools without an interactive terminal.
package signing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

const Limit = 30 * time.Second

var ErrUnlock = errors.New("Git could not obtain a signature")

// Command starts a new session so that Git and its children have no controlling terminal.
// The caller supplies a context with a deadline for operations that may sign.
func Command(ctx context.Context, git string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = time.Second
	return cmd
}

// Run executes Git with its existing signing configuration. A nil standard input is connected
// by os/exec to the null device. The Git diagnostic is used only to recognize a signing error.
func Run(ctx context.Context, git, dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, git, args...)
	cmd.Dir, cmd.Env = dir, env
	out, _, err := run(ctx, Limit, cmd)
	return out, err
}

func run(ctx context.Context, limit time.Duration, original *exec.Cmd) ([]byte, []byte, error) {
	bounded, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := Command(bounded, original.Path, original.Args[1:]...)
	cmd.Dir = original.Dir
	cmd.Env = append(append([]string(nil), original.Env...), "GIT_TERMINAL_PROMPT=0")
	if original.Env == nil {
		cmd.Env = append(os.Environ(), cmd.Env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case bounded.Err() != nil, err != nil && Failed(stderr.String()):
		err = ErrUnlock
	}
	return stdout.Bytes(), stderr.Bytes(), err
}

// Failed recognizes Git's own failure lines and keeps signing program diagnostics private.
func Failed(stderr string) bool {
	return strings.Contains(stderr, "failed to sign the data") ||
		strings.Contains(stderr, "failed to sign the push certificate") ||
		strings.Contains(stderr, "fatal: failed to write commit object") &&
			strings.Contains(stderr, "user.signingkey")
}

// Message names the machine that owns the configured signing key.
func Message(machine string) string {
	if machine == "" {
		machine, _ = os.Hostname()
	}
	if machine == "" {
		machine = "this machine"
	}
	return fmt.Sprintf("Signing needs the key unlocked on %s.", machine)
}

// MessageFile supplies a commit message without giving Git a pipe on standard input.
func MessageFile(message []byte) (string, func(), error) {
	file, err := os.CreateTemp("", "lgtm-commit-message-")
	if err != nil {
		return "", nil, err
	}
	remove := func() { _ = os.Remove(file.Name()) }
	_, err = file.Write(message)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		remove()
		return "", nil, err
	}
	return file.Name(), remove, nil
}
