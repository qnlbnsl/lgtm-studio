// Package importpaths defines how scanner groups and their subpaths own files.
package importpaths

import (
	_ "embed"
	"encoding/json"
	"slices"
	"strings"
)

// The live Products preview reads the same list before the saved map exists.
//
//go:embed direct-only.json
var directJSON []byte

var direct []string

func init() {
	if err := json.Unmarshal(directJSON, &direct); err != nil {
		panic(err)
	}
}

// DirectOnly reports whether each child directory starts a separate group.
func DirectOnly(component string) bool {
	return slices.Contains(direct, component)
}

// Group returns the scanner group for a repository-relative file.
func Group(file string) string {
	top, rest, nested := strings.Cut(file, "/")
	if !nested {
		return "Root"
	}
	if DirectOnly(top) {
		if child, _, ok := strings.Cut(rest, "/"); ok {
			return top + "/" + child
		}
	}
	return top
}

// OwnsDirectory checks files directly in dir. Root denotes top-level files.
// A subpath inside a group covers its whole subtree.
func OwnsDirectory(component, dir string) bool {
	if component == "Root" {
		return dir == "."
	}
	return component == dir || !DirectOnly(component) && strings.HasPrefix(dir, component+"/")
}
