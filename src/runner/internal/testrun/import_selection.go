package testrun

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
	"google.golang.org/protobuf/proto"
)

// ImportSelection describes executable suites in committed settings. Discovery
// may propose the keys. The job still needs approval of both the keys and bytes.
type ImportSelection struct {
	Defined    []string
	Digest     string
	Suites     []string
	Approved   bool
	selected   []*Suite
	definition *Definition
}

// Paths in a definition trigger changed runs, but do not restrict a full
// baseline. Only explicit Go package arguments bound the files it can run.
func packageScope(pattern string, components []string) *web.ImportPackageScope {
	if pattern == "." {
		if slices.Contains(components, "Root") {
			return &web.ImportPackageScope{Owners: []string{"Root"}}
		}
		return nil
	}
	dir, local := strings.CutPrefix(pattern, "./")
	dir, recursive := strings.CutSuffix(dir, "/...")
	if !local || !fs.ValidPath(dir) || dir == "." || strings.Contains(dir, "...") || strings.ContainsAny(dir, "\\:*?[]") || recursive && importpaths.DirectOnly(dir) {
		return nil
	}
	result := new(web.ImportPackageScope)
	for _, component := range components {
		if recursive && strings.HasPrefix(component, dir+"/") {
			result.Below = append(result.Below, component)
		}
		if importpaths.OwnsDirectory(component, dir) {
			result.Owners = append(result.Owners, component)
		}
	}
	if len(result.Owners) == 0 {
		return nil
	}
	slices.SortFunc(result.Owners, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return result
}

// Scopes records possible owner choices before the owner has chosen whether
// to split a product. An unbounded argument disqualifies the entire suite.
func (s ImportSelection) Scopes(components []string) []*web.ImportSuiteScope {
	components = slices.Clone(components)
	slices.Sort(components)
	components = slices.Compact(components)
	var scopes []*web.ImportSuiteScope
	for _, suite := range s.definition.Suites {
		if suite.Kind != kindGo || suite.Go == nil || len(suite.Go.Packages) == 0 {
			continue
		}
		scope := &web.ImportSuiteScope{Key: suite.Key}
		for _, pattern := range suite.Go.Packages {
			arg := packageScope(pattern, components)
			if arg == nil {
				scope = nil
				break
			}
			scope.Packages = append(scope.Packages, arg)
		}
		if scope != nil {
			scopes = append(scopes, scope)
		}
	}
	return scopes
}

func ImportTests(definition string, selection *web.ImportExtras) (ImportSelection, error) {
	d, err := parseImportDefinition(definition)
	if err != nil {
		return ImportSelection{}, err
	}
	result := ImportSelection{definition: d, Digest: fmt.Sprintf("%x", sha256.Sum256([]byte(definition)))}
	now := map[string]bool{}
	for _, cell := range selection.GetCells() {
		if cell.GetPart() != web.ImportPart_IMPORT_PART_TESTS {
			continue
		}
		if _, dup := now[cell.Component]; dup || cell.Component == "" || !fs.ValidPath(cell.Component) || cell.Component == "." {
			return ImportSelection{}, errDefinitionBad
		}
		now[cell.Component] = cell.Timing == web.ImportExtraChoice_TIMING_NOW
	}
	for _, suite := range d.Suites {
		result.Defined = append(result.Defined, suite.Key)
	}
	for _, scope := range result.Scopes(slices.Collect(maps.Keys(now))) {
		if slices.ContainsFunc(scope.Packages, func(p *web.ImportPackageScope) bool {
			return !now[p.Owners[0]] || slices.ContainsFunc(p.Below, func(name string) bool { return !now[name] })
		}) {
			continue
		}
		suite, _ := d.suite(scope.Key)
		result.Suites = append(result.Suites, scope.Key)
		result.selected = append(result.selected, suite)
	}
	slices.Sort(result.Defined)
	slices.Sort(result.Suites)
	approved := slices.Clone(selection.GetSuites())
	slices.Sort(approved)
	result.Approved = len(approved) > 0 && slices.Equal(result.Suites, approved) && selection.TestDefinitionSha256 == result.Digest
	return result, nil
}

// Missing reports unavailable tools for an approved leg without preparing it.
func (s ImportSelection) Missing(tools []Tool) []string {
	if !s.Approved {
		return nil
	}
	found := map[string]string{}
	for _, tool := range tools {
		found[tool.Name] = tool.Version
	}
	var missing []string
	for _, suite := range s.selected {
		missing = append(missing, missingTools(suite, found, nil)...)
		if suite.Services != nil && suite.Services.Postgres != nil {
			_, db := found["postgres"]
			_, docker := found["docker"]
			if !db && !docker {
				missing = append(missing, "postgres")
			}
		}
	}
	slices.Sort(missing)
	return slices.Compact(missing)
}

// Check before the job enters the queue, including every page of a part.
// The approval also follows a prepared list workspace into its part.
func importApproval(selection *web.ImportExtras, definition, key string) (string, bool) {
	if selection == nil {
		return "", true
	}
	selected, err := ImportTests(definition, selection)
	if err != nil || !selected.Approved || !slices.Contains(selected.Suites, key) {
		return "", false
	}
	b, err := (proto.MarshalOptions{Deterministic: true}).Marshal(selection)
	return fmt.Sprintf("%x", sha256.Sum256(b)), err == nil
}
