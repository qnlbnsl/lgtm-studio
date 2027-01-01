package checkout

import (
	"bytes"
	"context"
	"iter"
	"path"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/sync/errgroup"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
	_ "github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture/langs" // registers the analyzers that find screens
)

// The counts of tests and screens feed the time estimate of an import. They are read by their own
// pass, with their own budget, so that the sampling of dependencies cannot starve them. The pass
// takes one file of each component in turn, so that a large component cannot use the whole budget.

// A file that holds more test declarations than this makes its component partial.
const countPerFile = 5000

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
		}
	}
	return folders
}

// interfaceFile says whether the extension of the file is one of a view, for a file that is no test.
func interfaceFile(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".tsx", ".jsx", ".svelte", ".vue":
		return true
	}
	return false
}

// componentCode matches the start of an import, an export or a declaration. A file that starts with an element of JSX
// and has none of them only holds a drawing, such as the output of a tool. A program without any still draws its page.
var componentCode = regexp.MustCompile(`(?m)(?:^|;)\s*(?:import|export|module|function|async|class|const|let|var)\b`)

func drawingOnly(file string, content []byte) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".tsx", ".jsx":
		return bytes.HasPrefix(bytes.TrimSpace(content), []byte("<")) && !componentCode.Match(content)
	}
	return false
}

// fileCounts is what one file adds to its component and to the folders around it.
type fileCounts struct {
	tests, screens               uint32
	testsPartial, screensPartial bool
	drawing                      bool
	view                         bool // Known from the path alone, so only unreadCounts sets it.
}

// unreadCounts says what is unknown about a file that was not read. A file that can hold no screen says nothing
// about screens, and the same holds for tests. A script with a bare test name can hold either.
func unreadCounts(file string) fileCounts {
	isTest := isTestFile(file, nil)
	return fileCounts{
		testsPartial:   testPattern(file, isTest) != nil || architecture.BareTestScript(file),
		screensPartial: screenCandidate(file, isTest),
		view:           interfaceFile(file) && !isTest,
	}
}

func readCounts(file string, content []byte) fileCounts {
	var c fileCounts
	isTest := isTestFile(file, content)
	if re := testPattern(file, isTest); re != nil {
		n := len(re.FindAllIndex(content, countPerFile+1))
		c.tests, c.testsPartial = uint32(min(n, countPerFile)), n > countPerFile
	}
	if screenCandidate(file, isTest) {
		n, ok := screensOf(file, content)
		c.screens, c.screensPartial = uint32(n), !ok
		c.drawing = drawingOnly(file, content)
	}
	return c
}

// sideBySide calls work once for each index below n, several at a time. The server waits 20 seconds for a scan.
func sideBySide(n int, work func(int)) {
	var group errgroup.Group
	group.SetLimit(min(8, runtime.GOMAXPROCS(0)))
	for i := range n {
		group.Go(func() error {
			work(i)
			return nil
		})
	}
	_ = group.Wait()
}

// countTestsAndScreens fills the counts of every component. A component whose files with possible tests were not all
// read has a partial count of tests, and it gets no estimate for them. The same holds for its screens. It returns
// interfaceSource or screenSource for each file that supplies a part of an interface.
func (source scanSource) countTestsAndScreens(ctx context.Context, inv *web.RepositoryInventory, groups map[string]*web.ArchitectureComponent, files []string, sources map[string]string, folders map[string]*web.ImportSubpath) map[string]int {
	views := map[string]int{}
	queues := map[string][]string{}
	var order []string
	// To classify a path is the slow part of the scan of a large repository, so this is done once for each path. Only a
	// file that is read is classified again, with its contents.
	unreads := make(map[string]fileCounts, len(files))
	for _, file := range files {
		unread := unreadCounts(file)
		unreads[file] = unread
		if unread.view {
			views[file] = interfaceSource
		}
		if !unread.testsPartial && !unread.screensPartial {
			continue
		}
		group := sources[file]
		if len(queues[group]) == 0 {
			order = append(order, group)
		}
		queues[group] = append(queues[group], file)
	}
	type candidate struct {
		file  string
		limit int64
	}
	var candidates []candidate
	budget, read := scanByteBudget, 0
	for round := 0; ; round++ {
		any := false
		for _, group := range order {
			queue := queues[group]
			if round >= len(queue) {
				continue
			}
			any = true
			file := queue[round]
			if read >= scanFileLimit || budget <= 0 {
				candidates = append(candidates, candidate{file, -1})
				continue
			}
			// Every attempt counts against both limits, and a read never goes past what is left of the budget.
			read++
			cost := min(source.size(file), int64(scanFileBytes))
			if cost > int64(budget) {
				candidates = append(candidates, candidate{file, -1})
				budget = 0
				continue
			}
			budget -= int(cost)
			candidates = append(candidates, candidate{file, cost})
		}
		if !any {
			break
		}
	}
	found := make([]fileCounts, len(candidates))
	sideBySide(len(candidates), func(i int) {
		c := candidates[i]
		found[i] = unreads[c.file]
		if c.limit < 0 || ctx.Err() != nil {
			return
		}
		if b := source.sample(c.file, c.limit); b != nil {
			found[i] = readCounts(c.file, b)
		}
	})
	for i, c := range found {
		file := candidates[i].file
		if source.testFiles != nil && c.tests > 0 {
			source.testFiles[file] = true
		}
		if c.screens > 0 {
			views[file] = screenSource
		} else if c.drawing {
			delete(views, file)
		}
		g := groups[sources[file]]
		g.Tests += c.tests
		g.Screens += c.screens
		g.TestsPartial = g.TestsPartial || c.testsPartial
		g.ScreensPartial = g.ScreensPartial || c.screensPartial
		for sub := range foldersAbove(folders, g.Name, file) {
			sub.Tests += c.tests
			sub.Screens += c.screens
			sub.TestsPartial = sub.TestsPartial || c.testsPartial
			sub.ScreensPartial = sub.ScreensPartial || c.screensPartial
		}
	}
	// Eligibility follows every tracked view file, independently of the four display examples.
	for file := range views {
		if !unreads[file].view {
			continue
		}
		g := groups[sources[file]]
		g.HasInterfaceComponents = true
		for sub := range foldersAbove(folders, g.Name, file) {
			sub.HasInterfaceComponents = true
		}
	}
	for _, g := range groups {
		if g.TestsPartial || g.ScreensPartial {
			inv.Partial = true
		}
	}
	return views
}

// foldersAbove yields the product folders of a scanner group that hold the file.
func foldersAbove(folders map[string]*web.ImportSubpath, group, file string) iter.Seq[*web.ImportSubpath] {
	return func(yield func(*web.ImportSubpath) bool) {
		for dir := path.Dir(file); dir != "." && dir != group; dir = path.Dir(dir) {
			if sub := folders[dir]; sub != nil && !yield(sub) {
				return
			}
		}
	}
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
