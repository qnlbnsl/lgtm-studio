package checkout

import (
	"maps"
	"path"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previewpackages"
)

func packageDeclaration(base string) bool {
	return base == "package.json" || base == "pyproject.toml" || base == "pnpm-workspace.yaml"
}

func packageMarker(base string) bool {
	switch base {
	case "requirements.txt", "uv.lock", "go.mod", "go.sum", "Cargo.lock":
		return true
	}
	return slices.Contains(previewpackages.NodeLocks, base)
}

// Find the closest package for a source, never a sibling or an unrelated
// manifest at the workspace root. The selected manifest also limits the
// package manager when two languages share a directory.
func owningManifest(inputs previewpackages.Files, file string) string {
	dir := path.Dir(file)
	ext := strings.ToLower(path.Ext(file))
	for folder := dir; ; folder = path.Dir(folder) {
		has := func(name string) bool { return inputs.Has(path.Join(folder, name)) }
		switch {
		case ext == ".go" && has("go.mod") && has("go.sum"):
			return path.Join(folder, "go.mod")
		case ext == ".rs" && has("Cargo.lock"):
			return path.Join(folder, "Cargo.lock")
		case (screenExts[ext] || (folder == dir && (ext == ".html" || ext == ".css"))) && has("package.json"):
			return path.Join(folder, "package.json")
		case ext == ".py" && has("pyproject.toml") && (has("uv.lock") || inputs.SharedFor(path.Join(folder, "pyproject.toml")) != ""):
			return path.Join(folder, "pyproject.toml")
		case ext == ".py" && has("requirements.txt"):
			return path.Join(folder, "requirements.txt")
		}
		if folder == "." {
			return ""
		}
	}
}

const (
	plainSource = iota + 1
	interfaceSource
	screenSource
)

type cellPackages struct {
	priority  int
	manifests map[string]bool
}

func addPreviewPackages(inv *web.RepositoryInventory, inputs previewpackages.Files, files []string, sources map[string]string, screens map[string]bool, folders map[string]*web.ImportSubpath) {
	// Prefer actual screens. Component-only products may have views but no
	// routes. Plain sources are a fallback for a cell with neither.
	cells := map[string]*cellPackages{}
	for _, file := range files {
		priority := plainSource
		if screens[file] {
			priority = screenSource
		} else if hasInterfaceFile(file) {
			priority = interfaceSource
		}
		group := sources[file]
		manifest := owningManifest(inputs, file)
		record := func(cell string) {
			c := cells[cell]
			if c == nil || c.priority < priority {
				c = &cellPackages{priority: priority, manifests: map[string]bool{}}
				cells[cell] = c
			}
			if c.priority == priority && manifest != "" {
				c.manifests[manifest] = true
			}
		}
		record(group)
		for dir := path.Dir(file); dir != "." && dir != group; dir = path.Dir(dir) {
			if folders[dir] != nil {
				record(dir)
			}
		}
	}
	resolve := func(cell string) ([]string, []string) {
		c := cells[cell]
		if c == nil {
			return nil, nil
		}
		manifests := slices.Sorted(maps.Keys(c.manifests))
		if c.priority == plainSource && len(manifests) > 1 {
			return nil, nil
		}
		var locks []string
		for _, manifest := range manifests {
			if lock := inputs.SharedFor(manifest); lock != "" {
				locks = append(locks, lock)
			}
		}
		slices.Sort(locks)
		return manifests, slices.Compact(locks)
	}
	for _, g := range inv.Components {
		g.PackageManifests, g.WorkspaceLockfiles = resolve(g.Name)
	}
	// Retain package lists as a unit. Spend optional display examples before
	// dropping any package information. Never evict a component for metadata.
	for proto.Size(inv) > 58<<10 {
		inv.Partial = true
		changed := false
		for _, g := range inv.Components {
			if n := len(g.Examples); n > 0 {
				g.Examples = g.Examples[:n-1]
				changed = true
				if proto.Size(inv) <= 58<<10 {
					break
				}
			}
		}
		if !changed {
			break
		}
	}
	for i := len(inv.Components) - 1; i >= 0 && proto.Size(inv) > 58<<10; i-- {
		g := inv.Components[i]
		g.PackageManifests, g.WorkspaceLockfiles = nil, nil
	}
	for name, sub := range folders {
		sub.PackageManifests, sub.WorkspaceLockfiles = resolve(name)
	}
}
