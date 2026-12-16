package architecture

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// gitTimeout bounds one Git command of a scan.
const gitTimeout = 50 * time.Second

// maxGitOutput bounds what one Git command may print. The list of a very large repository fits.
const maxGitOutput = 256 << 20

// gitSafety turns off every program that a repository's settings could start: hooks, the file
// system monitor and a pager. The scan runs only commands that read the index and the references.
var gitSafety = []string{"--no-pager", "--no-optional-locks", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.quotePath=false"}

// findGit finds Git on the search path. Tests replace it.
var findGit = func() string {
	path, err := exec.LookPath("git")
	if err != nil {
		return ""
	}
	return path
}

// errNoGit says that the machine has no Git program.
var errNoGit = errors.New("architecture: Git is not available on this machine")

// gitEnvironment is the environment of every Git command: the client's own without Git's
// variables, so that no setting of the process points Git at another repository, and without
// prompts and without a pager.
func gitEnvironment() []string {
	inherited := os.Environ()
	env := make([]string, 0, len(inherited)+6)
	for _, entry := range inherited {
		if strings.HasPrefix(entry, "GIT_") {
			continue
		}
		env = append(env, entry)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_PAGER=cat", "PAGER=cat", "LC_ALL=C")
}

// gitOutput runs Git in dir and returns its standard output. A non-zero exit is an error.
func gitOutput(ctx context.Context, dir string, args ...string) ([]byte, error) {
	git := findGit()
	if git == "" {
		return nil, errNoGit
	}
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, git, append(append([]string{}, gitSafety...), args...)...)
	cmd.Dir, cmd.Env = dir, gitEnvironment()
	cmd.Stderr = io.Discard
	cmd.Stdin = bytes.NewReader(nil)
	cmd.WaitDelay = 5 * time.Second
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	out, readErr := io.ReadAll(io.LimitReader(stdout, maxGitOutput+1))
	if len(out) > maxGitOutput {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("architecture: Git printed more than the scan reads")
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if readErr != nil {
		return nil, readErr
	}
	if waitErr != nil {
		return out, waitErr
	}
	return out, nil
}
