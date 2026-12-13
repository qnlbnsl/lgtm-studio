package testdefinition

import (
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
)

// Selection names each required suite. A nil item list requires the whole suite.
type Selection struct {
	Suites                  map[string][]string
	Uncovered, Tests, Logic []string
}

// A Selector reuses a single source snapshot across the run and its mutation checks.
type Selector struct {
	definition Definition
	files      map[string][]byte
	graphs     map[string]*graph
	tests      map[string]bool
	err        error
}

// Prepare builds each required import graph once for the held tree.
func (d Definition) Prepare(files map[string][]byte) *Selector {
	sel := &Selector{definition: d, files: files, graphs: make(map[string]*graph), tests: make(map[string]bool)}
	// A bare path such as "api" can name a file or a folder. The approved
	// text alone cannot distinguish those cases. Check the held tree too.
	for _, waiver := range d.Waivers {
		if _, ok := files[waiver]; ok {
			continue
		}
		for name := range files {
			if strings.HasPrefix(name, waiver+"/") {
				sel.err = fmt.Errorf("The waiver %q names a folder. A waiver must name one file.", waiver)
				break
			}
		}
	}
	for _, suite := range d.Suites {
		if len(suite.Index) == 0 {
			continue
		}
		if plugin, ok := plugins[suite.Plugin]; ok && sel.graphs[suite.Plugin] == nil {
			sel.graphs[suite.Plugin] = plugin.build(files)
		}
		for _, entry := range suite.Index {
			for _, name := range sel.TestFiles(suite, entry) {
				sel.tests[name] = true
			}
		}
	}
	return sel
}

// Select resolves changed repository paths against the owner's approved index.
func (d Definition) Select(changed []string, files map[string][]byte) (Selection, error) {
	return d.Prepare(files).Select(changed)
}

// Tests includes all declared and inferred test files, even in unselected entries.
func (sel *Selector) Tests() []string {
	return slices.Sorted(maps.Keys(sel.tests))
}

// TestFiles returns the declared and inferred test files for an approved entry.
func (sel *Selector) TestFiles(suite Suite, entry Entry) []string {
	tests := slices.Clone(entry.Tests)
	for _, item := range entry.Items {
		switch {
		case suite.Plugin == "go":
			tests = append(tests, sel.graphs[suite.Plugin].testFiles[item]...)
		case suite.Kind == "playwright" || suite.Kind == "pytest":
			tests = append(tests, item)
		case suite.Plugin == "typescript" && exactFile(item) && scriptFile(item):
			tests = append(tests, item)
		}
	}
	return sortedUnique(tests)
}

func (sel *Selector) classify(name string) (test, ignore bool) {
	if sel.tests[name] {
		return true, false
	}
	for _, suite := range sel.definition.Suites {
		if plugin, ok := plugins[suite.Plugin]; ok {
			if plugin.isTest(name) {
				return true, false
			}
			switch strings.ToLower(path.Ext(name)) {
			case ".md", ".rst":
				ignore = true
			}
		}
	}
	return false, ignore
}

func (sel *Selector) Select(changed []string) (Selection, error) {
	if sel.err != nil {
		return Selection{}, sel.err
	}
	result := Selection{Suites: make(map[string][]string)}
	d := sel.definition
	ignored := make(map[string]bool)
	for _, name := range d.Waivers {
		ignored[name] = true
	}
	if len(d.NonLogic) != 0 {
		for _, name := range (Suite{Paths: d.NonLogic}).MatchingPaths(changed) {
			ignored[name] = true
		}
	}
	// Waivers compare by equality only. A directory cannot exempt descendants,
	// even if the file that used to occupy its path has since been deleted.
	var tracked []string
	for _, name := range sortedUnique(slices.Clone(changed)) {
		if name == "." || !fs.ValidPath(name) || strings.ContainsAny(name, "\x00\r\n\\") {
			return Selection{}, fmt.Errorf("The change contains an invalid repository path %q.", name)
		}
		test, skip := sel.classify(name)
		if skip || ignored[name] {
			continue
		}
		tracked = append(tracked, name)
		if !test {
			result.Logic = append(result.Logic, name)
		}
	}

	covered := make(map[string]bool)
	expanded := make(map[string][]string)
	fallback := make(map[string]bool)
	for name, g := range sel.graphs {
		plugin := plugins[name]
		for _, filename := range tracked {
			if plugin.config(filename) || (plugin.source(filename) && (g.uncertain || sel.files[filename] == nil)) {
				fallback[name] = true
				break
			}
		}
		expanded[name] = reachable(g.users, tracked)
	}
	for _, suite := range d.Suites {
		if len(suite.Index) == 0 {
			for _, filename := range suite.MatchingPaths(tracked) {
				covered[filename] = true
				result.Suites[suite.Key] = nil
			}
			continue
		}
		var items []string
		for _, entry := range suite.Index {
			tests := sel.TestFiles(suite, entry)
			matcher := Suite{Paths: entry.Paths}
			// A dependent can require more tests. It cannot supply direct
			// coverage for a changed file absent from the approved index.
			selected := fallback[suite.Plugin]
			for _, filename := range matcher.MatchingPaths(tracked) {
				selected, covered[filename] = true, true
			}
			deps := expanded[suite.Plugin]
			for _, test := range tests {
				if slices.Contains(tracked, test) {
					selected, covered[test] = true, true
				}
				selected = selected || slices.Contains(deps, test)
			}
			if selected || len(matcher.MatchingPaths(deps)) != 0 {
				items = append(items, entry.Items...)
				result.Tests = append(result.Tests, tests...)
			}
		}
		if len(items) != 0 {
			result.Suites[suite.Key] = sortedUnique(items)
		}
	}
	for _, name := range tracked {
		if !covered[name] {
			result.Uncovered = append(result.Uncovered, name)
		}
	}
	result.Tests = sortedUnique(result.Tests)
	return result, nil
}

func sortedUnique(names []string) []string {
	slices.Sort(names)
	return slices.Compact(names)
}

// Both plugins read only the server's files. No language tools or repository code
// execute on the server. Package nodes are internal and never match path patterns.
type plugin struct {
	source, isTest, config func(string) bool
	build                  func(map[string][]byte) *graph
}

var plugins = map[string]plugin{
	"go": {
		source: func(name string) bool { return strings.HasSuffix(name, ".go") },
		isTest: func(name string) bool { return strings.HasSuffix(name, "_test.go") },
		config: func(name string) bool {
			switch path.Base(name) {
			case "go.mod", "go.sum", "go.work", "go.work.sum":
				return true
			}
			return false
		},
		build: goGraph,
	},
	"typescript": {source: scriptFile, isTest: scriptTest, config: scriptConfig, build: scriptGraph},
}

type graph struct {
	users, imports map[string][]string
	testFiles      map[string][]string
	uncertain      bool
}

func newGraph() *graph {
	return &graph{users: make(map[string][]string), imports: make(map[string][]string), testFiles: make(map[string][]string)}
}

func (g *graph) dependsOn(user, dependency string) {
	g.users[dependency] = append(g.users[dependency], user)
	g.imports[user] = append(g.imports[user], dependency)
}

func reachable(edges map[string][]string, roots []string) []string {
	seen := make(map[string]bool)
	queue := slices.Clone(roots)
	var paths []string
	for len(queue) != 0 {
		node := queue[0]
		queue = queue[1:]
		if seen[node] {
			continue
		}
		seen[node] = true
		if !strings.HasPrefix(node, "\x00") {
			paths = append(paths, node)
		}
		queue = append(queue, edges[node]...)
	}
	return paths
}
