package testrun

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// buildFailed ends the item of a package that does not compile (rule 42).
const buildFailed = "[build failed]"

// goListLimit bounds go list and the build of one package's test program.
const goListLimit = 30 * time.Minute

// goTestName matches the top-level tests and examples that -test.list prints.
var goTestName = regexp.MustCompile(`^(Test|Example)[^\s]*$`)

// goPackage is one package of a suite of the kind go: its folder, its test program, or the output
// of its failed build.
type goPackage struct {
	dir     string
	program string
	failure string
	// tests are the tests and examples that the program lists, once a part asked for them.
	tests []string
}

// goKind is the kind go. An item is the import path and a test's name, separated by one space.
type goKind struct {
	imported bool
	suite    *Suite
	mu       sync.Mutex
	packages map[string]goPackage
}

func (k *goKind) settings() *GoSuite {
	if k.suite.Go != nil {
		return k.suite.Go
	}
	return &GoSuite{}
}

func (k *goKind) list(ctx context.Context, w *workspace) ([]string, string, error) {
	packages := k.settings().Packages
	if len(packages) == 0 {
		packages = []string{"./..."}
	}
	paths, output, err := k.findPackages(ctx, w, packages, true)
	if err != nil {
		return nil, output, err
	}
	if w.changes != nil {
		if paths, output, err = k.selectChanged(ctx, w, paths, w.changes.matching(k.suite)); err != nil {
			return nil, output, err
		}
	}
	if output, err := k.build(ctx, w, paths); err != nil {
		return nil, output, err
	}
	var items []string
	for _, importPath := range paths {
		pkg := k.pkg(importPath)
		if pkg.failure != "" {
			items = append(items, importPath+" "+buildFailed)
			continue
		}
		if pkg.program == "" {
			continue
		}
		tests, ok := k.listTests(ctx, w, importPath)
		if !ok {
			items = append(items, importPath+" "+buildFailed)
			continue
		}
		for _, name := range tests {
			items = append(items, importPath+" "+name)
		}
	}
	slices.Sort(items)
	return slices.Compact(items), "", nil
}

// listTests lists the tests and examples of a package's test program, once. A program that cannot
// list fails as its package.
func (k *goKind) listTests(ctx context.Context, w *workspace, importPath string) ([]string, bool) {
	pkg := k.pkg(importPath)
	if pkg.tests != nil {
		return pkg.tests, true
	}
	result := w.launch.run(ctx, process{
		argv: []string{pkg.program, "-test.list", "^(Test|Example)"}, dir: pkg.dir, env: w.env,
		limit: goListLimit, keep: listOutputLimit,
	})
	if result.failed() {
		k.setFailure(importPath, result.failureOutput())
		return nil, false
	}
	tests := []string{}
	for line := range strings.SplitSeq(result.output, "\n") {
		if name := strings.TrimSpace(line); goTestName.MatchString(name) {
			tests = append(tests, name)
		}
	}
	slices.Sort(tests)
	k.mu.Lock()
	pkg = k.packages[importPath]
	pkg.tests = tests
	k.packages[importPath] = pkg
	k.mu.Unlock()
	return tests, true
}

// missing returns the named items whose package the source does not hold, or whose test program
// lists no such test (rule 52). A package that does not compile is not missing: its items fail
// with the compiler's output. The item of a failed build is missing where the package compiles.
func (k *goKind) missing(ctx context.Context, w *workspace, items []string) []string {
	var missing []string
	for _, item := range items {
		importPath, name, ok := strings.Cut(item, " ")
		pkg := k.pkg(importPath)
		switch {
		case !ok || pkg.dir == "":
			missing = append(missing, item)
		case pkg.failure != "":
		case pkg.program == "":
			missing = append(missing, item)
		case name == buildFailed:
			missing = append(missing, item)
		default:
			tests, listed := k.listTests(ctx, w, importPath)
			if _, found := slices.BinarySearch(tests, name); listed && !found {
				missing = append(missing, item)
			}
		}
	}
	return missing
}

// ready builds the test programs of the packages that the items name.
func (k *goKind) ready(ctx context.Context, w *workspace, items []string) (string, error) {
	var paths []string
	for _, item := range items {
		importPath, _, ok := strings.Cut(item, " ")
		if ok && !slices.Contains(paths, importPath) && k.pkg(importPath).dir == "" {
			paths = append(paths, importPath)
		}
	}
	if len(paths) == 0 {
		return "", nil
	}
	// A detached part must not extend the approved package list through
	// the names of its test items. A kept list already knows its packages.
	if k.imported {
		allowed, output, err := k.findPackages(ctx, w, k.settings().Packages, true)
		if err != nil {
			return output, err
		}
		set := map[string]bool{}
		for _, name := range allowed {
			set[name] = true
		}
		for _, name := range paths {
			if !set[name] {
				return "The test package was not approved for this import.", errDefinitionBad
			}
		}
		return k.build(ctx, w, paths)
	}
	if output, err := k.locate(ctx, w, paths); err != nil {
		return output, err
	}
	return k.build(ctx, w, paths)
}

// findPackages lists the packages of patterns that hold tests, and records their folders.
func (k *goKind) findPackages(ctx context.Context, w *workspace, patterns []string, withTests bool) ([]string, string, error) {
	format := `{{.ImportPath}}{{"\t"}}{{.Dir}}`
	if withTests {
		format = `{{if or .TestGoFiles .XTestGoFiles}}` + format + `{{end}}`
	}
	args := []string{"go", "list", "-e", "-f", format}
	if tags := k.settings().Tags; len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	args = append(args, "--")
	args = append(args, patterns...)
	result := w.launch.run(ctx, process{argv: args, dir: w.folders.source, env: w.env, limit: goListLimit, keep: listOutputLimit})
	if result.failed() {
		return nil, "$ go list\n" + tailText(result.failureOutput(), outputLimit), fmt.Errorf("testrun: go list failed")
	}
	var paths []string
	for line := range strings.SplitSeq(result.output, "\n") {
		importPath, dir, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || importPath == "" || !filepath.IsAbs(dir) {
			continue
		}
		k.mu.Lock()
		k.packages[importPath] = goPackage{dir: dir}
		k.mu.Unlock()
		paths = append(paths, importPath)
	}
	slices.Sort(paths)
	return slices.Compact(paths), "", nil
}

func (k *goKind) locate(ctx context.Context, w *workspace, paths []string) (string, error) {
	_, output, err := k.findPackages(ctx, w, paths, false)
	return output, err
}

// Each Go build starts its own compiler pool. Divide the available slots
// between a few concurrent packages, including on a cold cache.
func (k *goKind) build(ctx context.Context, w *workspace, paths []string) (string, error) {
	settings := k.settings()
	builds := min(4, max(1, w.slots), max(1, len(paths)))
	gate := make(chan struct{}, builds)
	var wg sync.WaitGroup
	for i, importPath := range paths {
		if k.pkg(importPath).dir == "" {
			continue
		}
		gate <- struct{}{}
		wg.Go(func() {
			defer func() { <-gate }()
			program := filepath.Join(w.folders.bin, strconv.Itoa(i)+".test")
			args := []string{"go", "test", "-c", "-o", program, "-p", strconv.Itoa(max(1, w.slots/builds))}
			if settings.Race {
				args = append(args, "-race")
			}
			if len(settings.Tags) > 0 {
				args = append(args, "-tags="+strings.Join(settings.Tags, ","))
			}
			args = append(args, importPath)
			result := w.launch.run(ctx, process{argv: args, dir: w.folders.source, env: w.env, limit: goListLimit})
			k.mu.Lock()
			defer k.mu.Unlock()
			pkg := k.packages[importPath]
			switch {
			case result.failed():
				pkg.failure = result.failureOutput()
				if pkg.failure == "" {
					pkg.failure = "The test program did not compile."
				}
			case fileExists(program):
				pkg.program = program
			}
			k.packages[importPath] = pkg
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", nil
}

func (k *goKind) pkg(importPath string) goPackage {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.packages[importPath]
}

func (k *goKind) setFailure(importPath, output string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	pkg := k.packages[importPath]
	pkg.failure = output
	k.packages[importPath] = pkg
}

func (k *goKind) run(ctx context.Context, w *workspace, item string, limit time.Duration) itemResult {
	importPath, name, ok := strings.Cut(item, " ")
	pkg := k.pkg(importPath)
	switch {
	case !ok:
		return itemResult{item: item, outcome: outcomeFailed, output: "The item does not name a package and a test."}
	case name == buildFailed || pkg.failure != "":
		failure := pkg.failure
		if failure == "" {
			failure = "The test program did not compile."
		}
		return itemResult{item: item, outcome: outcomeFailed, output: tailText(failure, outputLimit)}
	case pkg.program == "":
		return itemResult{item: item, outcome: outcomeFailed, output: "The package has no test program."}
	}
	args := []string{pkg.program, "-test.run", "^" + regexp.QuoteMeta(name) + "$", "-test.v", "-test.count=1"}
	args = append(args, k.settings().Flags...)
	result := w.launch.run(ctx, process{argv: args, dir: pkg.dir, env: w.env, limit: limit, loopback: w.suite.loopback()})
	passed := result.err == nil && result.exitCode == 0 && !result.signaled
	skipped := passed && strings.Contains(result.output, "--- SKIP: "+name+" (") &&
		!strings.Contains(result.output, "--- PASS: "+name+" (")
	return judge(item, result, passed, skipped)
}
