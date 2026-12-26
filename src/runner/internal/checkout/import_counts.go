package checkout

import (
	"context"
	"path"
	"regexp"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
	_ "github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture/langs" // registers the analyzers that find screens
)

// The counts of tests and screens feed the time estimate of an import. They are read by their own
// pass, with their own budget, so that the sampling of dependencies cannot starve them. The pass
// takes one file of each component in turn, so that a large component cannot use the whole budget.
const (
	countFileLimit  = 4000
	countByteBudget = 16 << 20
	countFileBytes  = 256 << 10
	// A file that holds more test declarations than this makes its component partial.
	countPerFile = 5000
)

// Each pattern matches the start of one declaration, so a declaration is counted once.
var (
	goTest     = regexp.MustCompile(`(?m)^func\s+Test\w`)
	pyTest     = regexp.MustCompile(`(?m)^\s*(?:async\s+)?def\s+test_`)
	jsTest     = regexp.MustCompile(`(?m)^\s*(?:it|test|Deno\.test|QUnit\.test)(?:\.(?:only|skip|todo|fails|failing|concurrent|sequential|fixme|fail|slow|each))*\s*[(` + "`" + `]`)
	rustTest   = regexp.MustCompile(`(?m)^\s*#\[(?:\w+::)*test\b`)
	javaTest   = regexp.MustCompile(`(?m)^\s*@(?:Test|ParameterizedTest)\b`)
	csTest     = regexp.MustCompile(`(?m)^\s*\[(?:Fact|Theory|Test|TestMethod)\b`)
	rubyTest   = regexp.MustCompile(`(?m)^\s*(?:it|test)\s+['"]`)
	swiftTest  = regexp.MustCompile(`(?m)^\s*func\s+test\w`)
	dartTest   = regexp.MustCompile(`(?m)^\s*(?:test|testWidgets)\s*\(`)
	phpTest    = regexp.MustCompile(`(?m)^\s*(?:public\s+)?function\s+test[A-Z_]`)
	screenExts = map[string]bool{".tsx": true, ".jsx": true, ".vue": true, ".svelte": true, ".js": true, ".ts": true, ".mjs": true}
)

// testPattern returns the pattern of the test declarations of a file, or nil. A file of Rust holds
// its unit tests next to the code, so every Rust file is read.
func testPattern(file string, isTest bool) *regexp.Regexp {
	switch strings.ToLower(path.Ext(file)) {
	case ".rs":
		return rustTest
	case ".go":
		if isTest {
			return goTest
		}
	case ".py":
		if isTest {
			return pyTest
		}
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".vue", ".svelte":
		if isTest {
			return jsTest
		}
	case ".java", ".kt":
		if isTest {
			return javaTest
		}
	case ".cs":
		if isTest {
			return csTest
		}
	case ".rb":
		if isTest {
			return rubyTest
		}
	case ".swift":
		if isTest {
			return swiftTest
		}
	case ".dart":
		if isTest {
			return dartTest
		}
	case ".php":
		if isTest {
			return phpTest
		}
	}
	return nil
}

// isTestFile asks the architecture scanner, so that the import and the Architecture page agree.
func isTestFile(file string, content []byte) bool {
	category, _ := architecture.Classify(file, content)
	return category == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST
}

// screenCandidate says whether the architecture scanner can find a screen in the file.
func screenCandidate(file string, isTest bool) bool {
	return !isTest && screenExts[strings.ToLower(path.Ext(file))] && architecture.AnalyzerFor(architecture.LanguageOf(file)) != nil
}

// The Products map accepts 256 distinct paths. Preserve the scanner groups
// for a single product and keep separate counts for nested product folders.
func productFolders(inv *web.RepositoryInventory, files []string, sources map[string]string) map[string]*web.ImportSubpath {
	folders := map[string]*web.ImportSubpath{}
	for _, file := range files {
		group := sources[file]
		if group == "Root" {
			continue
		}
		view := hasInterfaceFile(file)
		for i := len(group) + 1; i < len(file); i++ {
			if file[i] != '/' {
				continue
			}
			name := file[:i]
			if folders[name] == nil {
				if len(folders)+len(inv.Components) >= 256 {
					inv.Partial = true
					break
				}
				folders[name] = &web.ImportSubpath{Name: name}
			}
			if view {
				folders[name].HasInterfaceComponents = true
			}
		}
	}
	return folders
}

func hasInterfaceFile(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".tsx", ".jsx", ".svelte", ".vue":
		return !isTestFile(file, nil)
	}
	return false
}

// countTestsAndScreens fills the counts of every component. A component whose candidate files were
// not all read has partial counts, and it gets no estimate for tests or screens.
func (source scanSource) countTestsAndScreens(ctx context.Context, inv *web.RepositoryInventory, groups map[string]*web.ArchitectureComponent, files []string, sources map[string]string, folders map[string]*web.ImportSubpath) map[string]bool {
	screens := map[string]bool{}
	record := func(file string, tests, screens uint32, partial bool) {
		g := groups[sources[file]]
		g.Tests += tests
		g.Screens += screens
		g.CountsPartial = g.CountsPartial || partial
		for dir := path.Dir(file); dir != "." && dir != g.Name; dir = path.Dir(dir) {
			if sub := folders[dir]; sub != nil {
				sub.Tests += tests
				sub.Screens += screens
				sub.CountsPartial = sub.CountsPartial || partial
			}
		}
	}
	queues := map[string][]string{}
	var order []string
	for _, file := range files {
		isTest := isTestFile(file, nil)
		if testPattern(file, isTest) == nil && !screenCandidate(file, isTest) {
			continue
		}
		group := sources[file]
		if len(queues[group]) == 0 {
			order = append(order, group)
		}
		queues[group] = append(queues[group], file)
	}
	budget, read := countByteBudget, 0
	for round := 0; ; round++ {
		any := false
		for _, group := range order {
			queue := queues[group]
			if round >= len(queue) {
				continue
			}
			any = true
			file := queue[round]
			if ctx.Err() != nil || read >= countFileLimit || budget <= 0 {
				record(file, 0, 0, true)
				continue
			}
			// Every attempt counts against both limits, and a read never goes past what is left of the budget.
			read++
			cost := min(source.size(file), int64(countFileBytes))
			if cost > int64(budget) {
				record(file, 0, 0, true)
				budget = 0
				continue
			}
			budget -= int(cost)
			b := source.sample(file, min(countFileBytes, cost))
			if b == nil {
				record(file, 0, 0, true)
				continue
			}
			isTest := isTestFile(file, b)
			if re := testPattern(file, isTest); re != nil {
				n := len(re.FindAllIndex(b, countPerFile+1))
				record(file, uint32(min(n, countPerFile)), 0, n > countPerFile)
			}
			if screenCandidate(file, isTest) {
				n, ok := screensOf(file, b)
				if n > 0 {
					screens[file] = true
				}
				record(file, 0, uint32(n), !ok)
			}
		}
		if !any {
			break
		}
	}
	for _, g := range groups {
		if g.CountsPartial {
			inv.Partial = true
		}
	}
	return screens
}

// screenCap is the number of screens at which the analyzer stops collecting them in one file.
const screenCap = 200

// screensOf is the number of screens that the architecture analyzer finds in a file. It says false
// when the count may be too low: the analyzer failed, or it stopped at its limit.
func screensOf(file string, content []byte) (n int, ok bool) {
	defer func() {
		if recover() != nil {
			n, ok = 0, false
		}
	}()
	language := architecture.LanguageOf(file)
	a := architecture.AnalyzerFor(language)
	if a == nil {
		return 0, false
	}
	f := a.Analyze(file, language, content)
	if f == nil {
		return 0, false
	}
	return len(f.Screens), len(f.Screens) < screenCap
}
