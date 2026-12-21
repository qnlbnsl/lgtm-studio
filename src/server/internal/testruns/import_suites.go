package testruns

import (
	"io/fs"
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
)

// SelectedSuites checks every package passed to go list. Suite.Paths only
// triggers changed runs. It says nothing about what a full run executes.
// Command and auto-discovered runners have no bounded executable item list.
func SelectedSuites(suites []Suite, cells []*web.ImportExtraChoice) []string {
	paths := map[string]bool{}
	for _, cell := range cells {
		if cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			paths[cell.Component] = cell.Selected
		}
	}
	var keys []string
	for _, suite := range suites {
		if suite.Kind == "go" && selectedPackages(suite.GoPackages, paths) {
			keys = append(keys, suite.Key)
		}
	}
	return keys
}

func selectedPackages(patterns []string, paths map[string]bool) bool {
	for _, pattern := range patterns {
		if !selectedPackage(pattern, paths) {
			return false
		}
	}
	return len(patterns) > 0
}

func selectedPackage(pattern string, paths map[string]bool) bool {
	if pattern == "." {
		return paths["Root"]
	}
	dir, local := strings.CutPrefix(pattern, "./")
	dir, recursive := strings.CutSuffix(dir, "/...")
	if !local || !fs.ValidPath(dir) || dir == "." || strings.Contains(dir, "...") || strings.ContainsAny(dir, `\:*?[]`) {
		return false
	}
	// A recursive pattern crosses group boundaries even if other products have no cells.
	if recursive && importpaths.DirectOnly(dir) {
		return false
	}
	owner := ""
	for component, selected := range paths {
		if recursive && !selected && strings.HasPrefix(component, dir+"/") {
			return false
		}
		if importpaths.OwnsDirectory(component, dir) && len(component) > len(owner) {
			owner = component
		}
	}
	return paths[owner]
}

func matchingBaseline(raw string, suites []string) bool {
	e, err := importscope.DecodeExtras(raw)
	if err != nil || e == nil || e.Path != web.ImportExtras_PATH_CHOOSE_NOW || len(e.Suites) == 0 || len(suites) != len(e.Suites) {
		return false
	}
	return slices.Equal(slices.Sorted(slices.Values(e.Suites)), slices.Sorted(slices.Values(suites)))
}
