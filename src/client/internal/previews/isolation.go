package previews

import (
	"context"
	"os"
	"os/exec"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/sandbox"
)

// A preview runs code the agent can edit. Give it a private home, the checkout
// and its tools. Keep the host network so Studio can still reach its port.
func (r *Runner) isolatePreview(ctx context.Context, cmd *exec.Cmd, selected ...string) (string, error) {
	var program string
	if r.opts.SandboxProgram != nil {
		selected, err := r.opts.SandboxProgram(ctx)
		if err != nil {
			return "", err
		}
		program = selected
	} else {
		var ok bool
		if program, ok = sandbox.Choose(""); !ok {
			return "", sandbox.ErrMissing
		}
	}
	scratch, err := os.MkdirTemp(r.opts.StateDir, "preview-")
	if err != nil {
		return "", err
	}
	var path, home string
	env := []string{"HOME=" + scratch, "TMPDIR=" + scratch, "TMP=" + scratch, "TEMP=" + scratch}
	for _, pair := range cmd.Env {
		key, value, _ := strings.Cut(pair, "=")
		switch key {
		case "PATH":
			path = value
		case "HOME":
			home = value
			continue
		case "TMP", "TEMP", "TMPDIR", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "SSH_AUTH_SOCK":
			continue
		}
		env = append(env, pair)
	}
	tools := sandbox.JobToolFolders(path, home, r.opts.StateDir)
	tools = append(tools, selected...)
	argv, variables := sandbox.JobCommand(cmd.Dir, cmd.Args, env)
	wrapped, err := sandbox.WrapJobContext(ctx, program, r.opts.StateDir, []string{cmd.Dir, scratch}, tools, "", false, argv)
	if err != nil {
		_ = os.RemoveAll(scratch)
		return "", err
	}
	cmd.Path, cmd.Args, cmd.ExtraFiles = wrapped.Path, wrapped.Args, wrapped.ExtraFiles
	cmd.Dir, cmd.Env = "/", variables
	return scratch, nil
}
