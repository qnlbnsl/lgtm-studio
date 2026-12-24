package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// WrapJob constructs one sandbox around a test or an action. A job supplies
// only its own writable folders and installed tools. No agent mounts carry over.
func WrapJob(program, state string, writable, tools []string, socket string, loopback bool, argv []string) (Command, error) {
	return WrapJobContext(context.Background(), program, state, writable, tools, socket, loopback, argv)
}

// WrapJobContext lets a pending preview stop while inspecting project files.
func WrapJobContext(ctx context.Context, program, state string, writable, tools []string, socket string, loopback bool, argv []string) (Command, error) {
	if !cleanAbsolute(program) || !cleanAbsolute(state) || state == "/" || len(writable) == 0 || len(argv) == 0 {
		return Command{}, errors.New("sandbox: incomplete job command")
	}
	realState := resolvePath(state)
	for _, path := range tools {
		real, err := filepath.EvalSymlinks(path)
		if err != nil || !cleanAbsolute(path) || (overlaps(path, state) || overlaps(real, realState)) && !managedToolPath(path, real, state, realState) {
			return Command{}, errors.New("sandbox: invalid job tool path")
		}
	}
	for _, path := range writable {
		info, err := os.Lstat(path)
		if !cleanAbsolute(path) || err != nil || !info.IsDir() || within(state, path) || within(realState, resolvePath(path)) {
			return Command{}, errors.New("sandbox: invalid writable job folder")
		}
	}
	return wrapJob(ctx, program, state, writable, tools, socket, loopback, argv)
}

// JobToolFolders selects read-only tool installations under the owner's home.
// Go needs its compiler and sources beside bin, and Node keeps npm in lib.
func JobToolFolders(search, home, state string) []string {
	var folders []string
	home, err := filepath.EvalSymlinks(home)
	if err != nil || !cleanAbsolute(home) || home == "/" {
		return nil
	}
	state = resolvePath(state)
	for _, dir := range filepath.SplitList(search) {
		if !within(dir, home) || dir == home || filepath.Base(dir) != "bin" {
			continue
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil || real != dir || overlaps(real, state) {
			continue
		}
		parent := filepath.Dir(real)
		switch {
		case regularFile(filepath.Join(real, "go")) && regularFile(filepath.Join(parent, "src", "runtime", "runtime.go")),
			regularFile(filepath.Join(real, "node")) && filepath.Base(filepath.Dir(parent)) == "node":
			if parent != home && !overlaps(parent, state) {
				real = parent
			}
		case filepath.Base(parent) == "pnpm" && regularFile(filepath.Join(real, "pnpm")):
			// The pnpm shim runs its binary through a link into the package store.
			// Show that package, leaving the rest of the store private.
			matches, _ := filepath.Glob(filepath.Join(parent, "global", "v*", "*", "node_modules", "pnpm"))
			for _, path := range matches {
				target, err := filepath.EvalSymlinks(path)
				if err == nil && within(target, parent) && strings.HasSuffix(target, "/node_modules/pnpm") && !overlaps(target, state) {
					folders = append(folders, path)
				}
			}
		}
		folders = append(folders, real)
	}
	return folders
}

// JobCommand keeps job variables away from the outer launchers. Pass each entry
// under an inert name, then restore the environment and select the working
// directory inside the sandbox. The values stay out of the launcher's arguments.
func JobCommand(dir string, args, variables []string) (argv, env []string) {
	env = make([]string, 0, len(variables))
	var script strings.Builder
	script.WriteString(`cd "$1" || exit 1
shift
exec /usr/bin/env -i`)
	for i, entry := range variables {
		name := fmt.Sprintf("LGTM_TEST_ENV_%d", i)
		env = append(env, name+"="+entry)
		script.WriteString(` "$` + name + `"`)
	}
	script.WriteString(` "$@"`)
	argv = []string{"/bin/sh", "-c", script.String(), "lgtm-test", dir}
	return append(argv, args...), env
}
