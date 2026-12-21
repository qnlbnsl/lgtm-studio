package testruns

import (
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
)

// SelectedSuites resolves the definition's repository-relative path patterns
// against component boundaries. A suite spanning unselected components, or one
// without a provable owner, stays out of the baseline.
func SelectedSuites(suites []Suite, cells []*web.ImportExtraChoice) []string {
	paths := map[string]bool{}
	for _, cell := range cells {
		if cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			component := cell.Component
			// groupName calls repository-root files Root in the inventory.
			if component == "Root" {
				component = "."
			}
			paths[component] = cell.Selected
		}
	}
	var keys []string
	for _, suite := range suites {
		include := len(suite.Paths) > 0 || len(paths) == 1 && paths["."]
		for _, pattern := range suite.Paths {
			pattern = strings.TrimPrefix(pattern, "./")
			owner := ""
			for path := range paths {
				if (pattern == path || strings.HasPrefix(pattern, path+"/")) && len(path) > len(owner) {
					owner = path
				}
			}
			if owner == "" && len(paths) == 1 && paths["."] {
				owner = "."
			}
			if !paths[owner] || strings.Contains("/"+pattern+"/", "/../") {
				include = false
				break
			}
			// A broad glob of a parent cannot exclude a nested, unchecked component.
			for path, on := range paths {
				if !on && strings.HasPrefix(path, owner+"/") {
					include = false
					break
				}
			}
		}
		if include {
			keys = append(keys, suite.Key)
		}
	}
	return keys
}

func matchingBaseline(raw string, suites []string) bool {
	if raw == "" {
		return len(suites) == 0
	}
	e, err := importscope.DecodeExtras(raw)
	if err != nil || len(e.Suites) == 0 || len(suites) != len(e.Suites) {
		return false
	}
	return slices.Equal(slices.Sorted(slices.Values(e.Suites)), slices.Sorted(slices.Values(suites)))
}
