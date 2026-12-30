package previews

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
)

// Only an owner's automatic installation reserves destinations. The sandbox
// marks completion in its private home before it starts the product.
type installation struct {
	root    *os.Root
	created map[string]os.FileInfo
	done    string
}

func (i *installation) ready() bool {
	_, err := os.Stat(i.done)
	return err == nil
}

func (i *installation) finish() {
	if i == nil || i.root == nil {
		return
	}
	success := i.done == "" || i.ready()
	for name, original := range i.created {
		current, err := i.root.Lstat(name)
		if err != nil || !os.SameFile(original, current) {
			continue
		}
		if success {
			_ = i.root.Remove(name) // Drop unused, empty reservations only.
		} else {
			_ = i.root.RemoveAll(name)
		}
	}
	i.root.Close()
	i.root = nil
}

// npm ci clears sibling workspaces even for a root-only start. Inspect the
// lockfile's entire tree and claim each possible destination exclusively.
func (i *installation) claim(ctx context.Context, dir, folder, app string) bool {
	files, err := packageInputs(dir, app, "package.json")
	if err != nil {
		return false
	}
	patterns := files.NodeWorkspace(folder, files.Has(path.Join(folder, "pnpm-lock.yaml")))
	base := filepath.Join(dir, filepath.FromSlash(folder))
	checkout, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer checkout.Close()
	root, err := checkout.OpenRoot(filepath.FromSlash(folder))
	if err != nil {
		return false
	}
	targets := []string{"node_modules"}
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		switch entry.Name() {
		case ".git":
			if entry.IsDir() {
				return fs.SkipDir
			}
		case "node_modules":
			// A tracked test fixture outside the package destinations is
			// neither evidence of an installation nor a cleanup target.
			if entry.IsDir() && trackedModules(ctx, base, name) {
				return fs.SkipDir
			}
			return fs.ErrExist
		case "package.json":
			if parent := path.Dir(name); parent != "." && previewpackages.Matches(patterns, parent) {
				targets = append(targets, path.Join(parent, "node_modules"))
			}
		}
		return ctx.Err()
	})
	if err != nil {
		root.Close()
		return false
	}
	i.root, i.created = root, make(map[string]os.FileInfo)
	for _, name := range targets {
		if ctx.Err() != nil || root.Mkdir(name, 0755) != nil {
			i.finish()
			return false
		}
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			i.finish()
			return false
		}
		i.created[name] = info
	}
	return true
}

// installedModules reports whether any part of the checkout has installed packages.
func installedModules(ctx context.Context, dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(name string, entry fs.DirEntry, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			return fs.SkipDir
		case entry.Name() == ".git" && entry.IsDir():
			return fs.SkipDir
		case entry.Name() != "node_modules":
			return nil
		}
		if rel, err := filepath.Rel(dir, name); err == nil && entry.IsDir() && !packageManagerWrote(name) && trackedModules(ctx, dir, rel) {
			return fs.SkipDir
		}
		found = true
		return fs.SkipAll
	})
	return found
}

// packageManagerWrote tells an installation from a tracked fixture. A folder with one tracked file,
// such as .gitkeep, can hold an installation too.
func packageManagerWrote(modules string) bool {
	return slices.ContainsFunc([]string{".bin", ".package-lock.json", ".modules.yaml", ".yarn-integrity", ".yarn-state.yml"}, func(name string) bool {
		_, err := os.Lstat(filepath.Join(modules, name))
		return err == nil
	})
}

func trackedModules(ctx context.Context, dir, name string) bool {
	cmd := exec.CommandContext(ctx, folders.FindGit(), "-c", "core.fsmonitor=false", "--literal-pathspecs", "ls-files", "--error-unmatch", "--", name)
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "GIT_") })
	return cmd.Run() == nil
}
