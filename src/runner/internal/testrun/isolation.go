package testrun

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// A part owns one filesystem policy, including the commands that discover its tests.
// The memory scope runs outside it. Only the client starts the database and scans tools.
type wrapProcess func(process) (process, error)

func jobSandbox(ctx context.Context, opts Options, folders partFolders, db *database, readOnly []string) (wrapProcess, error) {
	program, err := opts.SandboxProgram(ctx)
	if err != nil {
		return nil, fmt.Errorf("testrun: cannot isolate this job: %w", err)
	}
	state, err := filepath.EvalSymlinks(opts.StateDir)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(folders.root)
	if err != nil || root != filepath.Join(state, "tests", "parts", filepath.Base(folders.root)) {
		return nil, errors.New("testrun: invalid job folder")
	}
	var socket string
	if db != nil {
		socket = db.socket
	}
	tools := sandbox.JobToolFolders(envValue(opts.Env, "PATH"), envValue(opts.SystemEnv, "HOME"), state)
	for _, path := range readOnly {
		if !slices.Contains(tools, path) {
			tools = append(tools, path)
		}
	}
	return func(p process) (process, error) {
		// Socket paths in a nested client can exceed Linux's 107-byte limit under
		// the part's temporary folder. Give each invocation a private runtime
		// folder without exposing the host session or sharing sockets between items.
		const runtimeDir = "/lgtm-runtime"
		privateRuntime := runtime.GOOS == "linux" && envValue(p.env, "XDG_RUNTIME_DIR") == ""
		if privateRuntime {
			p.env = append(slices.Clip(p.env), "XDG_RUNTIME_DIR="+runtimeDir)
		}
		argv, env := sandbox.JobCommand(p.dir, p.argv, p.env)
		cmd, err := sandbox.WrapJob(program, opts.StateDir, []string{folders.root}, tools, socket, p.loopback, argv)
		if err != nil {
			return process{}, err
		}
		if privateRuntime {
			cmd.Args = slices.Insert(cmd.Args, 1, "--perms", "0700", "--tmpfs", runtimeDir)
		}
		p.argv, p.env, p.dir = cmd.Args, env, filepath.VolumeName(state)+string(filepath.Separator)
		return p, nil
	}, nil
}

func systemSandbox(context.Context) (string, error) {
	program, ok := sandbox.Choose("")
	if !ok {
		return "", sandbox.ErrMissing
	}
	return program, nil
}
