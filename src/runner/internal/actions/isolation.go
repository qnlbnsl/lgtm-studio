package actions

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

func (r *Runner) sandboxProgram() (string, error) {
	if r.opts.SandboxProgram != nil {
		return r.opts.SandboxProgram(r.ctx)
	}
	if program, ok := sandbox.Choose(""); ok {
		return program, nil
	}
	return "", sandbox.ErrMissing
}

// A linked worktree would need the owner's Git directory to resolve HEAD.
// Give act its own repository with just the requested commit and no remote.
// Fetching over the local file transport avoids shared or hard-linked objects.
func (c *run) checkoutCommit() error {
	format := "sha1"
	if len(c.commit) == 64 {
		format = "sha256"
	}
	for _, args := range [][]string{
		{"init", "--quiet", "--template=", "--object-format=" + format},
		{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "fetch", "--quiet", "--depth=1", "--no-tags", "--no-write-fetch-head", "--", c.main, c.commit},
		{"checkout", "--quiet", "--detach", c.commit},
		// act omits empty directories when copying the checkout. Git needs
		// refs/ even with a detached HEAD, so retain a private ref there.
		{"update-ref", "refs/lgtm/checked", c.commit},
	} {
		if _, err := c.runner.gitIn(c.runner.ctx, c.worktree, args...); err != nil {
			return err
		}
	}
	return nil
}

// Make version probes interruptible by the same cancellation as act.
func (c *run) resolveTools() (devenv.Selection, error) {
	ctx, cancel := context.WithCancel(c.runner.ctx)
	defer cancel()
	c.mu.Lock()
	if c.cancelled {
		c.mu.Unlock()
		return devenv.Selection{}, context.Canceled
	}
	c.cmdCancel = cancel
	c.mu.Unlock()
	opts := c.runner.opts
	return devenv.Resolve(ctx, c.worktree, opts.Env, devenv.Options{StateDir: opts.StateDir, DisableInstall: opts.DisableToolInstall || c.request.GetEventName() == "repository_dispatch"})
}

// The artifact server, the action cache and the reports all live in scratch.
// The runner keeps its logs and the shared action cache outside this sandbox.
func (c *run) isolatedCommand(ctx context.Context, program string, args []string, selection devenv.Selection) (*exec.Cmd, error) {
	opts := c.runner.opts
	var path, home string
	for _, entry := range opts.Env {
		switch key, value, _ := strings.Cut(entry, "="); key {
		case "PATH":
			path = value
		case "HOME":
			home = value
		}
	}
	act, err := filepath.EvalSymlinks(c.program)
	if err != nil || !filepath.IsAbs(act) {
		return nil, sandbox.ErrMissing
	}
	tools := append(sandbox.JobToolFolders(path, home, opts.StateDir), act)
	tools = append(tools, selection.ReadOnly...)
	// act reads .actrc from its start directory before parsing the supplied
	// flags. Its -C flag selects the checkout after this configuration step.
	argv, env := sandbox.JobCommand(c.scratch, append([]string{act}, args...), selection.Apply(c.environment()))
	writable := []string{c.worktree, c.scratch}
	command, err := sandbox.WrapJob(program, opts.StateDir, writable, tools, "", c.request.GetEventName() == "repository_dispatch", argv)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, command.Path, command.Args[1:]...)
	cmd.Env, cmd.Dir, cmd.ExtraFiles = env, filepath.VolumeName(opts.StateDir)+string(filepath.Separator), command.ExtraFiles
	return cmd, nil
}
