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

// ConsentedSuites checks consent for every component the runner associated
// with a displayed suite. An empty owner set cannot grant permission.
func ConsentedSuites(suites []*web.ImportTestSuite, cells []*web.ImportExtraChoice) []string {
	now := map[string]bool{}
	for _, cell := range cells {
		if cell.Part == web.ImportPart_IMPORT_PART_TESTS {
			now[cell.Component] = cell.Timing == web.ImportExtraChoice_TIMING_NOW
		}
	}
	var keys []string
	for _, suite := range suites {
		if len(suite.Components) > 0 && !slices.ContainsFunc(suite.Components, func(name string) bool { return !now[name] }) {
			keys = append(keys, suite.Key)
		}
	}
	return keys
}

// The inventory can offer a group or its individual folders. Use only the
// ownership choices and dependencies of the exact settings the runner saw.
func offeredOwners(discovery *web.ImportDiscovery, digest string, components []string) map[string][]string {
	if digest == "" || discovery.GetTestDefinitionSha256() != digest {
		return nil
	}
	offered := map[string]bool{}
	for _, name := range components {
		offered[name] = true
	}
	owners := map[string][]string{}
	for _, scope := range discovery.SuiteScopes {
		if _, dup := owners[scope.Key]; dup {
			return nil
		}
		var required []string
		for _, p := range scope.Packages {
			i := slices.IndexFunc(p.Owners, func(name string) bool { return offered[name] })
			if i < 0 {
				required = nil
				break
			}
			required = append(required, p.Owners[i])
			for _, name := range p.Below {
				if offered[name] {
					required = append(required, name)
				}
			}
		}
		slices.Sort(required)
		owners[scope.Key] = slices.Compact(required)
	}
	return owners
}

// Only proposals for later ordinary work use the touched package paths.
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
