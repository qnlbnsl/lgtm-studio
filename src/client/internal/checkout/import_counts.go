package checkout

import (
	"context"
	"path"
	"regexp"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
	_ "github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture/langs" // registers the analyzers that find screens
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
	jsTest     = regexp.MustCompile(`(?m)^\s*(?:it|test)(?:\.\w+)*\s*[(` + "`" + `]`)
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
func isTestFile(file string) bool {
	category, _ := architecture.Classify(file, nil)
	return category == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST
}

// screenCandidate says whether the architecture scanner can find a screen in the file.
func screenCandidate(file string, isTest bool) bool {
	return !isTest && screenExts[strings.ToLower(path.Ext(file))] && architecture.AnalyzerFor(architecture.LanguageOf(file)) != nil
}

// countTestsAndScreens fills the counts of every component. A component whose candidate files were
// not all read has partial counts, and it gets no estimate for tests or screens.
func (c *Checkout) countTestsAndScreens(ctx context.Context, inv *web.RepositoryInventory, groups map[string]*web.ArchitectureComponent, files []string, sources map[string]string) {
	queues := map[string][]string{}
	var order []string
	for _, file := range files {
		isTest := isTestFile(file)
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
			g := groups[group]
			if ctx.Err() != nil || read >= countFileLimit || budget <= 0 {
				g.CountsPartial = true
				continue
			}
			file := queue[round]
			b := c.sampleSource(file, countFileBytes)
			if b == nil {
				g.CountsPartial = true
				continue
			}
			read++
			budget -= len(b)
			isTest := isTestFile(file)
			if re := testPattern(file, isTest); re != nil {
				n := len(re.FindAllIndex(b, countPerFile+1))
				if n > countPerFile {
					n = countPerFile
					g.CountsPartial = true
				}
				g.Tests += uint32(n)
			}
			if screenCandidate(file, isTest) {
				g.Screens += uint32(screensOf(file, b))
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
}

// screensOf is the number of screens that the architecture analyzer finds in a file. A failing analyzer finds none.
func screensOf(file string, content []byte) (n int) {
	defer func() {
		if recover() != nil {
			n = 0
		}
	}()
	language := architecture.LanguageOf(file)
	if a := architecture.AnalyzerFor(language); a != nil {
		if f := a.Analyze(file, language, content); f != nil {
			return len(f.Screens)
		}
	}
	return 0
}
