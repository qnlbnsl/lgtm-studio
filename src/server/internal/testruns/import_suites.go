package testruns

import (
	"io/fs"
	"maps"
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
			paths[cell.Component] = cell.Timing == web.ImportExtraChoice_TIMING_NOW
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

// suiteComponents names the components whose tests a suite runs. It is empty when Studio cannot
// limit the suite to components with tests, so the suite never belongs to a selection.
func suiteComponents(suite Suite, components []string) []string {
	if suite.Kind != "go" {
		return nil
	}
	return packageComponents(suite.GoPackages, components)
}

func packageComponents(patterns, components []string) []string {
	var owners []string
	for _, pattern := range patterns {
		found := patternComponents(pattern, components)
		if len(found) == 0 {
			return nil
		}
		owners = append(owners, found...)
	}
	slices.Sort(owners)
	return slices.Compact(owners)
}

// patternComponents names the owner of a package pattern and every component below a recursive one.
func patternComponents(pattern string, components []string) []string {
	if pattern == "." {
		if slices.Contains(components, "Root") {
			return []string{"Root"}
		}
		return nil
	}
	dir, local := strings.CutPrefix(pattern, "./")
	dir, recursive := strings.CutSuffix(dir, "/...")
	if !local || !fs.ValidPath(dir) || dir == "." || strings.Contains(dir, "...") || strings.ContainsAny(dir, `\:*?[]`) {
		return nil
	}
	// A recursive pattern crosses group boundaries even if other products have no cells.
	if recursive && importpaths.DirectOnly(dir) {
		return nil
	}
	owner := ""
	var found []string
	for _, component := range components {
		if recursive && strings.HasPrefix(component, dir+"/") {
			found = append(found, component)
		}
		if importpaths.OwnsDirectory(component, dir) && len(component) > len(owner) {
			owner = component
		}
	}
	if owner == "" {
		return nil
	}
	return append(found, owner)
}

func selectedPackages(patterns []string, paths map[string]bool) bool {
	owners := packageComponents(patterns, slices.Collect(maps.Keys(paths)))
	return len(owners) > 0 && !slices.ContainsFunc(owners, func(c string) bool { return !paths[c] })
}

// matchingBaseline reports whether the owner confirmed these suites of this exact definition.
func matchingBaseline(raw string, suites []string, definition string) bool {
	e, err := importscope.DecodeExtras(raw)
	if err != nil || e == nil || len(e.Suites) == 0 || len(suites) != len(e.Suites) || !confirmedDefinition(e, definition) {
		return false
	}
	return slices.Equal(slices.Sorted(slices.Values(e.Suites)), slices.Sorted(slices.Values(suites)))
}

func confirmedDefinition(e *web.ImportExtras, definition string) bool {
	return definition != "" && e.GetTestDefinitionSha256() == DefinitionDigest(definition)
}
