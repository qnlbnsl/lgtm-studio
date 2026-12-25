package previews

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
)

var errTools = errors.New("Install the selected tool versions in Development tools before launching this preview.")
var errInputs = errors.New("The preview package folder or its inputs are missing or unsafe.")

// Keep the checkout as the sandbox boundary and restore it before starting
// the original command. Only the package managers change working directory.
func preparePreview(ctx context.Context, cmd *exec.Cmd, state, app string, approved []string) ([]string, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("Use an isolated Linux runner or prepare this preview manually on Windows.")
	}
	plan, err := packageSteps(cmd.Dir, app, approved)
	if err != nil {
		return nil, err
	}
	var tools []string
	dirs := []string{app}
	for _, lock := range approved {
		if dir := path.Dir(lock); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	for _, dir := range dirs {
		selection, err := devenv.Resolve(ctx, filepath.Join(cmd.Dir, filepath.FromSlash(dir)), cmd.Env, devenv.Options{StateDir: state, DisableInstall: true})
		if err != nil {
			return nil, errTools
		}
		cmd.Env = selection.Apply(cmd.Env)
		tools = append(tools, selection.ReadOnly...)
	}
	prelude := "set -eu\nexport npm_config_ignore_scripts=true YARN_ENABLE_SCRIPTS=false YARN_IGNORE_PATH=1 PIP_DISABLE_PIP_VERSION_CHECK=1\n" + strings.Join(plan, "\n") + "\nexec \"$@\""
	cmd.Args = append([]string{"/bin/sh", "-c", prelude, "studio-prepare"}, cmd.Args...)
	return tools, nil
}

// A link to another app inside the checkout would change which app was
// approved, too. Reject links in every directory component on every start.
func checkApp(dir, app string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return errInputs
	}
	defer root.Close()
	return checkAppFolder(root, app)
}

func checkAppFolder(root *os.Root, app string) error {
	if !importpaths.PreviewFolder(app) {
		return errInputs
	}
	for dir := app; dir != "."; dir = path.Dir(dir) {
		info, err := root.Lstat(filepath.FromSlash(dir))
		if err != nil || !info.IsDir() {
			return errInputs
		}
	}
	return nil
}

func packageInputs(dir, app string) (previewpackages.Files, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errInputs
	}
	defer root.Close()
	if err := checkAppFolder(root, app); err != nil {
		return nil, err
	}
	files := previewpackages.Files{}
	inspect := func(folder string, names ...string) error {
		for _, name := range names {
			key := path.Join(folder, name)
			if files.Has(key) {
				continue
			}
			file := filepath.FromSlash(key)
			info, err := root.Lstat(file)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return errInputs
			}
			if name == "node_modules" || name == ".venv" {
				if !info.IsDir() {
					return errInputs
				}
			} else if !info.Mode().IsRegular() {
				return errInputs
			}
			files[key] = nil
			switch name {
			case "node_modules":
				if folder != app {
					continue
				}
				modules, err := root.Open(file)
				if err != nil {
					return errInputs
				}
				_, err = modules.Readdirnames(1)
				modules.Close()
				if err == io.EOF {
					delete(files, key)
				} else if err != nil {
					return errInputs
				}
			case "package.json", "pnpm-workspace.yaml", "pyproject.toml", "yarn.lock":
				in, err := root.Open(file)
				if err != nil {
					return errInputs
				}
				limit := int64(256 << 10)
				if name == "yarn.lock" {
					limit = 1024
				}
				body, err := io.ReadAll(io.LimitReader(in, limit+1))
				in.Close()
				if err != nil || name != "yarn.lock" && int64(len(body)) > limit {
					return errInputs
				}
				files[key] = body
			}
		}
		return nil
	}
	if err := inspect(app, "package.json", "pyproject.toml", "requirements.txt", "uv.lock", ".venv", "go.mod", "go.sum", "Cargo.lock"); err != nil {
		return nil, err
	}
	node, python := files.Has(path.Join(app, "package.json")), files.Has(path.Join(app, "pyproject.toml"))
	for folder := app; ; folder = path.Dir(folder) {
		if node {
			if err := inspect(folder, "package.json", "pnpm-workspace.yaml", "node_modules", ".npmrc", ".pnpmfile.cjs", ".yarnrc.yml", ".yarnrc"); err != nil {
				return nil, err
			}
			if err := inspect(folder, previewpackages.NodeLocks...); err != nil {
				return nil, err
			}
			for _, lock := range previewpackages.NodeLocks {
				if files.Has(path.Join(folder, lock)) {
					node = false
				}
			}
		}
		if python {
			if err := inspect(folder, "pyproject.toml", "uv.lock"); err != nil {
				return nil, err
			}
			python = !files.Has(path.Join(folder, "uv.lock"))
		}
		if folder == "." || !node && !python {
			break
		}
	}
	return files, nil
}

// Quote a single shell word. Workspace filters also have their own glob
// language, so a shell-quoted wildcard is still unsafe as a selector.
func shellWord(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func packageSteps(dir, app string, approved []string) ([]string, error) {
	files, err := packageInputs(dir, app)
	if err != nil {
		return nil, err
	}
	shared := files.Shared(app)
	if !slices.Equal(shared, approved) {
		return nil, errors.New("The workspace lockfiles for the preview app differ from the approved selection.")
	}
	nodeDir, pythonDir := app, app
	for _, lock := range shared {
		if path.Base(lock) == "uv.lock" {
			pythonDir = path.Dir(lock)
		} else {
			nodeDir = path.Dir(lock)
		}
	}
	has := func(name string) bool { return files.Has(path.Join(app, name)) }
	var steps []string
	current := ""
	cd := func(folder string) {
		if current == folder {
			return
		}
		current = folder
		target := `"$checkout"`
		if folder != "." {
			target += "/" + shellWord(folder)
		}
		steps = append(steps, `cd -P "$checkout"`, "cd -P "+shellWord("./"+folder), `test "$(pwd -P)" = `+target)
		steps = append(steps, `printf 'Preview folder: %s\n' `+shellWord(folder))
	}
	// Check the app itself inside the sandbox even for a shared install.
	if len(shared) > 0 {
		cd(app)
	}
	if has("package.json") && has("node_modules") {
		// A previous start may have prepared this checkout already.
		cd(app)
		steps = append(steps, `test -d node_modules`, `test ! -L node_modules`, `printf '%s\n' 'Using existing packages in node_modules.'`)
	} else if has("package.json") {
		step, err := nodeInstall(files, nodeDir, app)
		if err != nil {
			return nil, err
		}
		cd(nodeDir)
		steps = append(steps, step)
	}
	if has("requirements.txt") || files.Has(path.Join(pythonDir, "uv.lock")) {
		if has(".venv") {
			cd(app)
			steps = append(steps, `export VIRTUAL_ENV="$PWD/.venv"`)
		} else {
			cd(pythonDir)
			steps = append(steps, `export VIRTUAL_ENV="$HOME/venv"`)
			if files.Has(path.Join(pythonDir, "uv.lock")) {
				step := `UV_PROJECT_ENVIRONMENT="$VIRTUAL_ENV" uv sync --frozen --no-build --no-install-project`
				if pythonDir != app {
					name, err := files.MemberName(app, true)
					if err != nil {
						return nil, err
					}
					step += " --package " + shellWord(name)
				}
				steps = append(steps, step)
			} else {
				steps = append(steps, `python3 -m venv "$VIRTUAL_ENV"`, `"$VIRTUAL_ENV/bin/python" -m pip install --only-binary=:all: -r requirements.txt`)
			}
		}
		steps = append(steps, `test -x "$VIRTUAL_ENV/bin/python"`, `export PATH="$VIRTUAL_ENV/bin:$PATH"`)
	}
	if has("go.mod") && has("go.sum") {
		cd(app)
		steps = append(steps, "GOTOOLCHAIN=local go mod download", "go mod verify")
	}
	if has("Cargo.lock") {
		cd(app)
		steps = append(steps, "cargo fetch --locked")
	}
	if len(steps) == 0 {
		return nil, fmt.Errorf("There are no packages to prepare for %q.", app)
	}
	steps = append(steps, `cd -P "$checkout"`)
	return append([]string{`checkout=$(pwd -P)`}, steps...), nil
}

func nodeInstall(files previewpackages.Files, dir, app string) (string, error) {
	var locks []string
	for _, name := range previewpackages.NodeLocks {
		if files.Has(path.Join(dir, name)) {
			locks = append(locks, name)
		}
	}
	if len(locks) != 1 {
		return "", errors.New("The preview app needs one package manager lockfile.")
	}
	for _, folder := range []string{app, dir} {
		for _, file := range []string{".pnpmfile.cjs", ".yarnrc.yml", ".yarnrc"} {
			if files.Has(path.Join(folder, file)) {
				return "", errors.New("The preview has custom package manager configuration.")
			}
		}
	}
	member := app != dir
	rel := "./" + strings.TrimPrefix(app, dir+"/")
	if member && strings.ContainsAny(rel, "*?![]{}()^") {
		return "", errInputs
	}
	switch locks[0] {
	case "pnpm-lock.yaml":
		step := "pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile"
		if member {
			return step + " --filter " + shellWord("{"+rel+"}...") + " --fail-if-no-match", nil
		}
		if files.Has(path.Join(dir, "pnpm-workspace.yaml")) {
			return step + " --filter '{.}...' --fail-if-no-match", nil
		}
		return step + " --ignore-workspace", nil
	case "package-lock.json":
		step := "npm ci --ignore-scripts --no-audit --no-fund"
		if member {
			return step + " --workspace=" + shellWord(rel) + " --include-workspace-root=false", nil
		}
		return step + " --prefix . --workspaces=false", nil
	case "yarn.lock":
		if strings.Contains(string(files[path.Join(dir, "yarn.lock")]), "__metadata:") {
			name, err := files.MemberName(app, false)
			if err != nil {
				return "", err
			}
			return "YARN_ENABLE_IMMUTABLE_INSTALLS=true yarn workspaces focus " + shellWord(name), nil
		}
		// Yarn Classic has no frozen workspace subset installation.
		return "yarn install --frozen-lockfile --ignore-scripts", nil
	default:
		if !member {
			rel = "./"
		}
		return "bun install --frozen-lockfile --ignore-scripts --filter " + shellWord(rel), nil
	}
}
