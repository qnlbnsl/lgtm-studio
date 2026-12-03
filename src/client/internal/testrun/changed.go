package testrun

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// changes holds the paths that changed between a source and its base, for a list of the scope
// changed (rule 54). A nil changes means that the paths are unknown or that the scope is all, and
// the leg runs in full.
type changes struct {
	paths []string
}

// changesOf returns the changes that a list job selects by, or nil when it runs every item.
func changesOf(spec jobSpec) *changes {
	if !spec.list || spec.scope != linkv1.TestScope_TEST_SCOPE_CHANGED || !spec.changedKnown {
		return nil
	}
	return &changes{paths: spec.changedPaths}
}

// matching returns the changed paths that the suite's paths match. A suite without paths cares
// about every path (rule 55).
func (c *changes) matching(suite *Suite) []string {
	var out []string
	for _, changed := range c.paths {
		if matchPaths(suite.Paths, changed) {
			out = append(out, changed)
		}
	}
	return out
}

// goWholeLeg are the files whose change affects every package of a module.
var goWholeLeg = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}

// selectChanged keeps the test packages that a change can affect: a package whose test program
// includes a changed package. A changed path belongs to the package whose folder is its nearest
// ancestor, so a folder testdata belongs to the package above it. A changed path that belongs to
// no package, and a change of go.mod, go.sum or go.work, keep every package (rule 55).
func (k *goKind) selectChanged(ctx context.Context, w *workspace, testPackages, changed []string) ([]string, string, error) {
	for _, p := range changed {
		if slices.Contains(goWholeLeg, path.Base(p)) {
			return testPackages, "", nil
		}
	}
	graph, output, err := k.packageGraph(ctx, w)
	if err != nil {
		return nil, output, err
	}
	touched := map[string]bool{}
	for _, p := range changed {
		owner := graph.owner(p)
		if owner == "" {
			return testPackages, "", nil
		}
		touched[owner] = true
	}
	var selected []string
	for _, importPath := range testPackages {
		if touched[importPath] || slices.ContainsFunc(graph.testDeps[importPath], func(dep string) bool { return touched[dep] }) {
			selected = append(selected, importPath)
		}
	}
	return selected, "", nil
}

// goGraph is what go list tells about the packages of a suite: the folder of each package inside
// the source, by its path relative to the source, and the packages that each test program links.
type goGraph struct {
	dirs     map[string]string
	testDeps map[string][]string
}

// owner returns the package whose folder is the nearest ancestor of a changed path, or an empty
// string when no package holds it.
func (g goGraph) owner(changed string) string {
	dir := path.Dir(changed)
	for {
		if importPath, ok := g.dirs[dir]; ok {
			return importPath
		}
		if dir == "." || dir == "/" {
			return ""
		}
		dir = path.Dir(dir)
	}
}

// packageGraph lists the suite's packages with their dependencies and those of their test
// programs, without building them.
func (k *goKind) packageGraph(ctx context.Context, w *workspace) (goGraph, string, error) {
	patterns := k.settings().Packages
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	format := `{{if not .Standard}}{{.ImportPath}}{{"\t"}}{{.Dir}}{{"\t"}}{{join .Deps " "}}{{end}}`
	args := []string{"go", "list", "-e", "-deps", "-test", "-f", format}
	if tags := k.settings().Tags; len(tags) > 0 {
		args = append(args, "-tags="+strings.Join(tags, ","))
	}
	args = append(args, "--")
	args = append(args, patterns...)
	result := w.launch.run(ctx, process{argv: args, dir: w.folders.source, env: w.env, limit: goListLimit, keep: listOutputLimit})
	if result.err != nil || result.exitCode != 0 {
		return goGraph{}, "$ go list -deps -test\n" + tailText(result.output, outputLimit), fmt.Errorf("testrun: go list failed")
	}
	graph := goGraph{dirs: map[string]string{}, testDeps: map[string][]string{}}
	// go list reports each folder with its symbolic links resolved, as /private/var for /var on
	// macOS, so the source is compared in both forms.
	resolved := w.folders.source
	if real, err := filepath.EvalSymlinks(resolved); err == nil {
		resolved = real
	}
	for line := range strings.SplitSeq(result.output, "\n") {
		fields := strings.SplitN(strings.TrimSpace(line), "\t", 3)
		if len(fields) < 2 || fields[0] == "" {
			continue
		}
		importPath, dir := fields[0], fields[1]
		var deps []string
		if len(fields) == 3 {
			for dep := range strings.FieldsSeq(fields[2]) {
				// A package compiled for a test is named "path [test]".
				if !strings.HasPrefix(dep, "[") {
					deps = append(deps, dep)
				}
			}
		}
		switch {
		case strings.Contains(importPath, " "):
			// A package compiled for a test; its test program lists it.
		case strings.HasSuffix(importPath, ".test"):
			graph.testDeps[strings.TrimSuffix(importPath, ".test")] = deps
		default:
			if rel, ok := relativeInside(w.folders.source, dir); ok {
				graph.dirs[rel] = importPath
			} else if rel, ok := relativeInside(resolved, dir); ok {
				graph.dirs[rel] = importPath
			}
		}
	}
	return graph, "", nil
}

// relativeInside returns dir relative to root, with forward slashes, when dir is inside root.
func relativeInside(root, dir string) (string, bool) {
	if !filepath.IsAbs(dir) {
		return "", false
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

// matchPaths says whether a path matches the path patterns of a suite, in the syntax of Git's
// path patterns: a plain pattern matches the path, a folder above it, or the path with wildcards
// that cross folders; the magic words glob, literal, icase, exclude and top, and the short forms
// ":!", ":^" and ":/", change that. A path matches when an included pattern matches it, or when
// every pattern excludes, and no excluding pattern matches it. A suite without patterns matches
// every path. A pattern whose magic this runner does not know matches every path, so that a leg
// runs rather than being skipped.
func matchPaths(patterns []string, p string) bool {
	if len(patterns) == 0 {
		return true
	}
	included, includes := false, 0
	for _, text := range patterns {
		spec, ok := parsePathspec(text)
		switch {
		case !ok:
			includes++
			included = true
		case spec.exclude:
			if spec.matches(p) {
				return false
			}
		default:
			includes++
			if !included && spec.matches(p) {
				included = true
			}
		}
	}
	return included || includes == 0
}

// pathspec is one parsed path pattern.
type pathspec struct {
	pattern                       string
	glob, literal, icase, exclude bool
}

// parsePathspec reads the magic of a path pattern. It reports false for a magic word that it does
// not know.
func parsePathspec(text string) (pathspec, bool) {
	var spec pathspec
	if !strings.HasPrefix(text, ":") {
		spec.pattern = text
		return spec, true
	}
	rest := text[1:]
	if strings.HasPrefix(rest, "(") {
		end := strings.IndexByte(rest, ')')
		if end < 0 {
			return spec, false
		}
		for word := range strings.SplitSeq(rest[1:end], ",") {
			switch strings.TrimSpace(word) {
			case "glob":
				spec.glob = true
			case "literal":
				spec.literal = true
			case "icase":
				spec.icase = true
			case "exclude":
				spec.exclude = true
			case "top", "":
			default:
				return spec, false
			}
		}
		spec.pattern = rest[end+1:]
	} else {
		i := 0
	short:
		for ; i < len(rest); i++ {
			switch rest[i] {
			case '!', '^':
				spec.exclude = true
			case '/':
			case ':':
				i++
				break short
			default:
				break short
			}
		}
		spec.pattern = rest[i:]
	}
	if spec.glob && spec.literal {
		return spec, false
	}
	spec.pattern = strings.TrimPrefix(spec.pattern, "./")
	return spec, true
}

// matches says whether the pattern matches the path or a folder above it.
func (s pathspec) matches(p string) bool {
	pattern := strings.TrimSuffix(s.pattern, "/")
	if pattern == "" || pattern == "." {
		return true
	}
	if s.icase {
		pattern, p = strings.ToLower(pattern), strings.ToLower(p)
	}
	match := func(candidate string) bool {
		if s.literal {
			return candidate == pattern
		}
		return wildmatch(pattern, candidate, s.glob)
	}
	if match(p) {
		return true
	}
	for dir := path.Dir(p); dir != "." && dir != "/"; dir = path.Dir(dir) {
		if match(dir) {
			return true
		}
	}
	return false
}

// wildmatch matches text against a pattern with *, ?, classes in brackets and escapes. With
// pathname, * and ? do not match a slash, and ** between slashes matches any number of folders;
// without it, * matches across folders, as in a plain path pattern of Git.
func wildmatch(pattern, text string, pathname bool) bool {
	for len(pattern) > 0 {
		c := pattern[0]
		switch c {
		case '*':
			double := len(pattern) > 1 && pattern[1] == '*'
			if pathname && double {
				rest := pattern[2:]
				if rest == "" {
					return true
				}
				if rest[0] == '/' {
					// "**/" matches no folder, or any number of whole folders.
					if wildmatch(rest[1:], text, true) {
						return true
					}
					for i := 0; i < len(text); i++ {
						if text[i] == '/' && wildmatch(rest[1:], text[i+1:], true) {
							return true
						}
					}
					return false
				}
				pattern = pattern[1:]
			}
			rest := strings.TrimLeft(pattern, "*")
			for i := 0; i <= len(text); i++ {
				if wildmatch(rest, text[i:], pathname) {
					return true
				}
				if i < len(text) && pathname && text[i] == '/' {
					return false
				}
			}
			return false
		case '?':
			if text == "" || (pathname && text[0] == '/') {
				return false
			}
			pattern, text = pattern[1:], text[1:]
		case '[':
			if text == "" || (pathname && text[0] == '/') {
				return false
			}
			matched, width, ok := matchClass(pattern, text[0])
			if !ok {
				// An unclosed bracket is a plain character.
				if text[0] != '[' {
					return false
				}
				pattern, text = pattern[1:], text[1:]
				continue
			}
			if !matched {
				return false
			}
			pattern, text = pattern[width:], text[1:]
		case '\\':
			if len(pattern) > 1 {
				pattern = pattern[1:]
			}
			fallthrough
		default:
			if text == "" || text[0] != pattern[0] {
				return false
			}
			pattern, text = pattern[1:], text[1:]
		}
	}
	return text == ""
}

// matchClass matches one byte against the class at the start of pattern. It returns whether the
// byte is in the class, the width of the class in the pattern, and false when the class is not
// closed.
func matchClass(pattern string, b byte) (bool, int, bool) {
	i := 1
	negate := i < len(pattern) && (pattern[i] == '!' || pattern[i] == '^')
	if negate {
		i++
	}
	matched := false
	for first := true; i < len(pattern); first = false {
		c := pattern[i]
		if c == ']' && !first {
			return matched != negate, i + 1, true
		}
		if c == '\\' && i+1 < len(pattern) {
			i++
			c = pattern[i]
		}
		if i+2 < len(pattern) && pattern[i+1] == '-' && pattern[i+2] != ']' {
			high := pattern[i+2]
			if c <= b && b <= high {
				matched = true
			}
			i += 3
			continue
		}
		if c == b {
			matched = true
		}
		i++
	}
	return false, 0, false
}
