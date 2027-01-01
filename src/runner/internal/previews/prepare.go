package previews

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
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
func preparePreview(ctx context.Context, cmd *exec.Cmd, state string, manifests, approved []string, install *installation) ([]string, error) {
	if runtime.GOOS == "windows" {
		return nil, errors.New("Use an isolated Linux runner or prepare this preview manually on Windows.")
	}
	plan, err := packageSteps(cmd.Dir, manifests, approved, install != nil)
	if err != nil {
		return nil, err
	}
	var tools []string
	var dirs []string
	for _, file := range slices.Concat(manifests, approved) {
		if dir := path.Dir(file); !slices.Contains(dirs, dir) {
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
	if install != nil {
		folder := path.Dir(manifests[0])
		if len(approved) > 0 {
			folder = path.Dir(approved[0])
		}
		if !install.claim(ctx, cmd.Dir, folder, path.Dir(manifests[0])) {
			return tools, nil
		}
		// Recheck immediately before invoking a package manager that clears
		// its destinations. A concurrent installation belongs to the owner.
		var targets []string
		for name := range install.created {
			targets = append(targets, shellWord("./"+path.Join(folder, name)))
		}
		guard := `if ! existing=$(find ` + strings.Join(targets, " ") + ` \( ! -type d -o ! -empty \) -print -quit) || test -n "$existing"; then touch "$HOME/packages-ready"; exec "$@"; fi`
		plan = append([]string{guard}, plan...)
		plan = append(plan, `touch "$HOME/packages-ready"`)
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

func packageInputs(dir, app, manifest string) (previewpackages.Files, error) {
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
	var names []string
	switch manifest {
	case "package.json", "Cargo.lock":
		names = []string{manifest}
	case "pyproject.toml", "requirements.txt":
		names = []string{manifest, ".venv"}
	case "go.mod":
		names = []string{manifest, "go.sum"}
	default:
		return nil, errInputs
	}
	if err := inspect(app, names...); err != nil || !files.Has(path.Join(app, manifest)) {
		return nil, errInputs
	}
	node, python := manifest == "package.json", manifest == "pyproject.toml"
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

// Resolve every approved manifest before starting any installation. Group
// members of one workspace into a single invocation, since npm ci clears
// the previous installation.
// packageSteps installs only what the named apps need, or with whole the entire workspace of each lockfile.
func packageSteps(dir string, manifests, approved []string, whole bool) ([]string, error) {
	type install struct {
		folder, kind string
		files        previewpackages.Files
		apps         []string
	}
	var installs []*install
	groups := map[string]*install{}
	var locks []string
	for _, file := range manifests {
		if !importpaths.PreviewFolder(file) {
			return nil, errInputs
		}
		app, kind := path.Dir(file), path.Base(file)
		files, err := packageInputs(dir, app, kind)
		if err != nil {
			return nil, err
		}
		folder := app
		if shared := files.SharedFor(file); shared != "" {
			folder = path.Dir(shared)
			locks = append(locks, shared)
		}
		if kind == "package.json" && files.Has(path.Join(app, "node_modules")) {
			kind, folder = "node_modules", app
		}
		if (kind == "pyproject.toml" || kind == "requirements.txt") && files.Has(path.Join(app, ".venv")) {
			kind, folder = ".venv", app
		}
		if kind == "package.json" && folder == app && insideAnother(app, manifests) && nothingToInstall(files, app) {
			continue
		}
		key := path.Join(folder, kind)
		step := groups[key]
		if step == nil {
			step = &install{folder: folder, kind: kind, files: files}
			groups[key] = step
			installs = append(installs, step)
		} else {
			maps.Copy(step.files, files)
		}
		step.apps = append(step.apps, app)
	}
	slices.Sort(locks)
	if !slices.Equal(slices.Compact(locks), approved) {
		return nil, errors.New("The workspace lockfiles for the preview app differ from the approved selection.")
	}
	if len(installs) == 0 {
		return nil, errInputs
	}
	steps := []string{`checkout=$(pwd -P)`}
	stored := false
	cd := func(folder string) {
		target := `"$checkout"`
		if folder != "." {
			target += "/" + shellWord(folder)
		}
		steps = append(steps, `cd -P "$checkout"`, "cd -P "+shellWord("./"+folder), `test "$(pwd -P)" = `+target)
	}
	for _, step := range installs {
		for _, app := range step.apps {
			if app != step.folder {
				cd(app)
				steps = append(steps, `printf 'Preview package folder: %s\n' `+shellWord(app))
			}
		}
		cd(step.folder)
		steps = append(steps, `printf 'Preview package folder: %s\n' `+shellWord(step.folder))
		switch step.kind {
		case "node_modules":
			steps = append(steps, `test -d node_modules`, `test ! -L node_modules`, `printf '%s\n' 'Using existing packages in node_modules.'`)
		case "package.json":
			command, err := nodeInstall(step.files, step.folder, step.apps, whole)
			if err != nil {
				return nil, err
			}
			if strings.HasPrefix(command, "pnpm install ") {
				command += ` --store-dir "$HOME/package-store"`
				stored = true
			}
			steps = append(steps, command)
		case "go.mod":
			if !step.files.Has(path.Join(step.folder, "go.sum")) {
				return nil, errInputs
			}
			steps = append(steps, "GOTOOLCHAIN=local go mod download", "go mod verify")
		case "Cargo.lock":
			steps = append(steps, "cargo fetch --locked")
		case "pyproject.toml", "requirements.txt", ".venv":
			if step.kind == ".venv" {
				steps = append(steps, `export VIRTUAL_ENV="$PWD/.venv"`)
			} else {
				steps = append(steps, `export VIRTUAL_ENV="$HOME/venv"`)
				if step.kind == "requirements.txt" {
					steps = append(steps, `python3 -m venv "$VIRTUAL_ENV"`, `"$VIRTUAL_ENV/bin/python" -m pip install --only-binary=:all: -r requirements.txt`)
				} else {
					if !step.files.Has(path.Join(step.folder, "uv.lock")) {
						return nil, errInputs
					}
					for _, app := range step.apps {
						command := `UV_PROJECT_ENVIRONMENT="$VIRTUAL_ENV" uv sync --frozen --no-build --no-install-project`
						if app != step.folder {
							name, err := step.files.MemberName(app, true)
							if err != nil {
								return nil, err
							}
							command += " --package " + shellWord(name)
						}
						if len(step.apps) > 1 {
							command += " --inexact"
						}
						steps = append(steps, command)
					}
				}
			}
			steps = append(steps, `test -x "$VIRTUAL_ENV/bin/python"`, `export PATH="$VIRTUAL_ENV/bin:$PATH"`)
		}
	}
	if stored {
		// pnpm copies every package out of the preview's own store, because the checkout is another
		// mount. The store would stay as a second copy while the preview runs. Only a global virtual
		// store, which node_modules links to, keeps the folder "links" there and is still needed.
		steps = append(steps, `for links in "$HOME"/package-store/v*/links; do test -e "$links" || rm -rf "$HOME/package-store"; done`)
	}
	return append(steps, `cd -P "$checkout"`), nil
}

// insideAnother reports whether a folder lies inside the folder of another named JavaScript package.
func insideAnother(app string, manifests []string) bool {
	return slices.ContainsFunc(manifests, func(file string) bool {
		folder := path.Dir(file)
		return path.Base(file) == "package.json" && folder != app && (folder == "." || strings.HasPrefix(app, folder+"/"))
	})
}

// nothingToInstall reports whether the package of a folder names no other package and has no lockfile.
// A native module inside an app is such a package, and its app needs no second installation for it.
func nothingToInstall(files previewpackages.Files, dir string) bool {
	for _, lock := range previewpackages.NodeLocks {
		if files.Has(path.Join(dir, lock)) {
			return false
		}
	}
	var manifest struct {
		Dependencies, DevDependencies, OptionalDependencies, PeerDependencies map[string]any
		Workspaces                                                            any
	}
	return json.Unmarshal(files[path.Join(dir, "package.json")], &manifest) == nil && manifest.Workspaces == nil &&
		len(manifest.Dependencies)+len(manifest.DevDependencies)+len(manifest.OptionalDependencies)+len(manifest.PeerDependencies) == 0
}

func nodeInstall(files previewpackages.Files, dir string, apps []string, whole bool) (string, error) {
	var locks []string
	for _, name := range previewpackages.NodeLocks {
		if files.Has(path.Join(dir, name)) {
			locks = append(locks, name)
		}
	}
	if len(locks) != 1 {
		return "", errors.New("The preview app needs one package manager lockfile.")
	}
	for _, folder := range append(slices.Clone(apps), dir) {
		for _, file := range []string{".pnpmfile.cjs", ".yarnrc.yml", ".yarnrc"} {
			if files.Has(path.Join(folder, file)) {
				return "", errors.New("The preview has custom package manager configuration.")
			}
		}
	}
	if whole {
		// The owner's next product shares this installation, and Studio never installs over it.
		switch locks[0] {
		case "pnpm-lock.yaml":
			step := "pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile"
			if files.Has(path.Join(dir, "pnpm-workspace.yaml")) {
				return step + " --recursive", nil
			}
			return step + " --ignore-workspace", nil
		case "package-lock.json":
			return "npm ci --ignore-scripts --no-audit --no-fund --prefix .", nil
		case "yarn.lock":
			if strings.Contains(string(files[path.Join(dir, "yarn.lock")]), "__metadata:") {
				return "YARN_ENABLE_IMMUTABLE_INSTALLS=true yarn install", nil
			}
			return "yarn install --frozen-lockfile --ignore-scripts", nil
		default:
			return "bun install --frozen-lockfile --ignore-scripts", nil
		}
	}
	var filters []string
	for _, app := range apps {
		rel := "."
		if app != dir {
			rel = "./" + strings.TrimPrefix(app, dir+"/")
			if strings.ContainsAny(rel, "*?![]{}()^") {
				return "", errInputs
			}
		}
		filters = append(filters, rel)
	}
	switch locks[0] {
	case "pnpm-lock.yaml":
		step := "pnpm install --frozen-lockfile --ignore-scripts --ignore-pnpmfile"
		if !files.Has(path.Join(dir, "pnpm-workspace.yaml")) {
			return step + " --ignore-workspace", nil
		}
		for _, rel := range filters {
			step += " --filter " + shellWord("{"+rel+"}...")
		}
		return step + " --fail-if-no-match", nil
	case "package-lock.json":
		step := "npm ci --ignore-scripts --no-audit --no-fund"
		if len(filters) == 1 && filters[0] == "." {
			return step + " --prefix . --workspaces=false", nil
		}
		root := "false"
		for _, rel := range filters {
			if rel == "." {
				root = "true"
			} else {
				step += " --workspace=" + shellWord(rel)
			}
		}
		return step + " --include-workspace-root=" + root, nil
	case "yarn.lock":
		if !strings.Contains(string(files[path.Join(dir, "yarn.lock")]), "__metadata:") {
			// Yarn Classic has no frozen workspace subset installation.
			return "yarn install --frozen-lockfile --ignore-scripts", nil
		}
		step := "YARN_ENABLE_IMMUTABLE_INSTALLS=true yarn workspaces focus"
		for _, app := range apps {
			name, err := files.MemberName(app, false)
			if err != nil {
				return "", err
			}
			step += " " + shellWord(name)
		}
		return step, nil
	default:
		step := "bun install --frozen-lockfile --ignore-scripts"
		for _, rel := range filters {
			if rel == "." {
				rel = "./"
			}
			step += " --filter " + shellWord(rel)
		}
		return step, nil
	}
}
