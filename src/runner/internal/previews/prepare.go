package previews

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
)

var errTools = errors.New("Install the selected tool versions in Development tools before launching this preview.")

// Only fixed package-manager invocations are added. The application command
// remains a separate argument and runs only after setup succeeds in the sandbox.
func preparePreview(ctx context.Context, cmd *exec.Cmd, state string) ([]string, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("Use an isolated Linux runner or prepare this preview manually on Windows.")
	}
	plan, err := packageSteps(cmd.Dir)
	if err != nil {
		return nil, err
	}
	if len(plan) == 0 {
		return nil, nil
	}
	selection, err := devenv.Resolve(ctx, cmd.Dir, cmd.Env, devenv.Options{StateDir: state, DisableInstall: true})
	if err != nil {
		return nil, errTools
	}
	cmd.Env = selection.Apply(cmd.Env)
	prelude := "set -eu\nexport npm_config_ignore_scripts=true YARN_ENABLE_SCRIPTS=false YARN_IGNORE_PATH=1 PIP_DISABLE_PIP_VERSION_CHECK=1\n" + strings.Join(plan, "\n") + "\nexec \"$@\""
	cmd.Args = append([]string{"/bin/sh", "-c", prelude, "studio-prepare"}, cmd.Args...)
	return selection.ReadOnly, nil
}

func packageSteps(dir string) ([]string, error) {
	has := map[string]bool{}
	for _, name := range []string{"package.json", "pnpm-lock.yaml", "package-lock.json", "yarn.lock", "requirements.txt", "uv.lock", "go.mod", "go.sum", "Cargo.lock", "node_modules", ".venv", ".npmrc", ".pnpmfile.cjs", ".yarnrc.yml", ".yarnrc"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 || (!info.Mode().IsRegular() && !info.IsDir()) {
			return nil, errors.New("Check the package inputs before preparing the preview.")
		}
		has[name] = true
	}
	var steps []string
	if has["package.json"] && !has["node_modules"] {
		locks := 0
		for _, key := range []string{"pnpm-lock.yaml", "package-lock.json", "yarn.lock"} {
			if has[key] {
				locks++
			}
		}
		if locks != 1 {
			return nil, errors.New("Select one package manager and commit its lockfile, or prepare the web dependencies manually.")
		}
		if has[".pnpmfile.cjs"] || has[".yarnrc.yml"] || has[".yarnrc"] {
			return nil, errors.New("Review the custom package manager configuration and prepare this checkout manually.")
		}
		switch {
		case has["pnpm-lock.yaml"]:
			steps = append(steps, "pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile")
		case has["package-lock.json"]:
			steps = append(steps, "npm ci --ignore-scripts --no-audit --no-fund")
		case has["yarn.lock"]:
			steps = append(steps, "yarn install --frozen-lockfile --ignore-scripts")
		}
		// A lockfile with zero installed packages need not create node_modules.
	}
	if has["requirements.txt"] || has["uv.lock"] {
		if !has[".venv"] {
			steps = append(steps, `export VIRTUAL_ENV="$HOME/venv"`)
			if has["uv.lock"] {
				steps = append(steps, `UV_PROJECT_ENVIRONMENT="$VIRTUAL_ENV" uv sync --frozen --no-build --no-install-project`)
			} else {
				steps = append(steps, `python3 -m venv "$VIRTUAL_ENV"`, `"$VIRTUAL_ENV/bin/python" -m pip install --only-binary=:all: -r requirements.txt`)
			}
		} else {
			steps = append(steps, `export VIRTUAL_ENV="$PWD/.venv"`)
		}
		steps = append(steps, `test -x "$VIRTUAL_ENV/bin/python"`, `export PATH="$VIRTUAL_ENV/bin:$PATH"`)
	}
	if has["go.mod"] && has["go.sum"] {
		steps = append(steps, "GOTOOLCHAIN=local go mod download", "go mod verify")
	}
	if has["Cargo.lock"] {
		steps = append(steps, "cargo fetch --locked")
	}
	return steps, nil
}
