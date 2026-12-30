// Package previewpackages resolves workspace membership from the same files
// in the committed inventory and in the worktree at launch.
package previewpackages

import (
	"encoding/json"
	"errors"
	"path"
	"strings"

	"github.com/BurntSushi/toml"
	"gopkg.in/yaml.v3"
)

// Files contains bounded manifest contents and the names of lockfiles.
// A lockfile is input to the package manager, never a workspace declaration.
type Files map[string][]byte

var NodeLocks = []string{"pnpm-lock.yaml", "package-lock.json", "yarn.lock", "bun.lock", "bun.lockb"}

func (f Files) Has(name string) bool {
	_, ok := f[name]
	return ok
}

// SharedFor returns the nearest shared lockfile of one manifest.
func (f Files) SharedFor(manifest string) string {
	switch path.Base(manifest) {
	case "package.json":
		return f.owner(path.Dir(manifest), NodeLocks)
	case "pyproject.toml":
		return f.owner(path.Dir(manifest), []string{"uv.lock"})
	default:
		return ""
	}
}

func (f Files) owner(app string, locks []string) string {
	for dir := app; ; dir = path.Dir(dir) {
		var lock string
		for _, name := range locks {
			file := path.Join(dir, name)
			if f.Has(file) {
				if lock != "" {
					return ""
				}
				lock = file
			}
		}
		if lock != "" {
			if dir != app && f.member(lock, app) {
				return lock
			}
			return ""
		}
		if dir == "." {
			return ""
		}
	}
}

func (f Files) member(lock, app string) bool {
	dir := path.Dir(lock)
	rel := strings.TrimPrefix(app, dir+"/")
	if path.Base(lock) != "uv.lock" {
		return Matches(f.NodeWorkspace(dir, path.Base(lock) == "pnpm-lock.yaml"), rel)
	}

	var doc struct {
		Tool struct {
			UV struct {
				Workspace struct{ Members, Exclude []string }
			}
		}
	}
	if toml.Unmarshal(f[path.Join(dir, "pyproject.toml")], &doc) != nil {
		return false
	}
	ws := doc.Tool.UV.Workspace
	return Matches(ws.Members, rel) && !Matches(ws.Exclude, rel)
}

// NodeWorkspace reads the workspace selectors used by the package manager.
func (f Files) NodeWorkspace(dir string, pnpm bool) []string {
	if pnpm {
		var doc struct {
			Packages []string `yaml:"packages"`
		}
		if yaml.Unmarshal(f[path.Join(dir, "pnpm-workspace.yaml")], &doc) != nil {
			return nil
		}
		return doc.Packages
	}
	var doc struct{ Workspaces json.RawMessage }
	if json.Unmarshal(f[path.Join(dir, "package.json")], &doc) != nil {
		return nil
	}
	var ws struct{ Packages []string }
	if json.Unmarshal(doc.Workspaces, &ws.Packages) != nil && json.Unmarshal(doc.Workspaces, &ws) != nil {
		return nil
	}
	return ws.Packages
}

// An exclusion always wins. Match ** without recursive backtracking.
func Matches(patterns []string, rel string) bool {
	included := false
	for _, pattern := range patterns {
		pattern, exclude := strings.CutPrefix(pattern, "!")
		pattern = strings.TrimSuffix(strings.TrimPrefix(pattern, "./"), "/")
		if glob(pattern, rel) {
			if exclude {
				return false
			}
			included = true
		}
	}
	return included
}

func glob(pattern, rel string) bool {
	parts, dirs := strings.Split(pattern, "/"), strings.Split(rel, "/")
	i, j, star, next := 0, 0, -1, 0
	for j < len(dirs) {
		if i < len(parts) {
			if parts[i] == "**" {
				star, next = i, j
				i++
				continue
			}
			if ok, _ := path.Match(parts[i], dirs[j]); ok {
				i++
				j++
				continue
			}
		}
		if star < 0 {
			return false
		}
		next++
		i, j = star+1, next
	}
	for i < len(parts) && parts[i] == "**" {
		i++
	}
	return i == len(parts)
}

func (f Files) MemberName(app string, python bool) (string, error) {
	var name string
	if python {
		var doc struct{ Project struct{ Name string } }
		if toml.Unmarshal(f[path.Join(app, "pyproject.toml")], &doc) == nil {
			name = doc.Project.Name
		}
	} else {
		var doc struct{ Name string }
		if json.Unmarshal(f[path.Join(app, "package.json")], &doc) == nil {
			name = doc.Name
		}
	}
	if name == "" || strings.HasPrefix(name, "-") || strings.ContainsAny(name, " \t\r\n\x00*?![]{}") {
		return "", errors.New("The preview workspace member has no usable package name.")
	}
	return name, nil
}
