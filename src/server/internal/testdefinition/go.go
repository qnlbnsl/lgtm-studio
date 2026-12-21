package testdefinition

import (
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var moduleLine = regexp.MustCompile(`(?m)^[ \t]*module[ \t]+([^ \t\r\n]+)`)
var localReplacement = regexp.MustCompile(`(?m)=>[ \t]+["\x60]?(?:\.|/)`)

// Mirror local package patterns in the runner's list. A draft can omit an
// unfamiliar pattern, since the owner can still supply an explicit entry.
func (s Suite) includesPackage(file, item string) bool {
	patterns := s.GoPackages
	if len(patterns) == 0 {
		patterns = []string{"./..."}
	}
	pkg, _, _ := strings.Cut(item, " ")
	for _, pattern := range patterns {
		candidate := pkg
		if pattern == "." || strings.HasPrefix(pattern, "./") {
			candidate = path.Dir(file)
			pattern = strings.TrimPrefix(pattern, "./")
		}
		if pattern == candidate {
			return true
		}
		prefix, recursive := strings.CutSuffix(pattern, "...")
		if !recursive || (candidate != strings.TrimSuffix(prefix, "/") && !strings.HasPrefix(candidate, prefix)) {
			continue
		}
		hidden := false
		for part := range strings.SplitSeq(strings.TrimPrefix(candidate, prefix), "/") {
			if part == "testdata" || part == "vendor" || strings.HasPrefix(part, "_") || (part != "." && strings.HasPrefix(part, ".")) {
				hidden = true
				break
			}
		}
		if !hidden {
			return true
		}
	}
	return false
}

// Use a node per package to fan out to each importing file. A change to one
// source file does not implicitly select every entry in its own package.
func goGraph(files map[string][]byte) *graph {
	g := newGraph()
	modules := make(map[string]string)
	for name, data := range files {
		if (path.Base(name) == "go.mod" || path.Base(name) == "go.work") && localReplacement.Match(data) {
			// Local replacements may expose a second import path for a package.
			g.uncertain = true
		}
		if path.Base(name) != "go.mod" {
			continue
		}
		match := moduleLine.FindSubmatch(data)
		if match == nil {
			g.uncertain = true
			continue
		}
		modules[path.Dir(name)] = strings.Trim(string(match[1]), "\"`")
	}
	for name, data := range files {
		if !strings.HasSuffix(name, ".go") {
			continue
		}
		dir := path.Dir(name)
		for modules[dir] == "" && dir != "." && dir != "/" {
			dir = path.Dir(dir)
		}
		module := modules[dir]
		if module == "" {
			g.uncertain = true
			continue
		}
		pkg := path.Join(module, strings.TrimPrefix(path.Dir(name)+"/", dir+"/"))
		test := strings.HasSuffix(name, "_test.go")
		mode := parser.ImportsOnly | parser.SkipObjectResolution
		if test {
			mode = parser.ParseComments | parser.SkipObjectResolution
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, data, mode)
		if err != nil {
			g.uncertain = true
			continue
		}
		for _, imp := range file.Imports {
			target, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				g.uncertain = true
				continue
			}
			if !test || target != pkg {
				g.dependsOn(name, "\x00"+target)
			}
		}
		if test {
			// Drafts start with the package. In an approved index, its
			// per-file entries decide which of the package's tests to run.
			g.imports[name] = append(g.imports[name], "\x00"+pkg)
			for _, testName := range goTests(file) {
				item := pkg + " " + testName
				g.testFiles[item] = append(g.testFiles[item], name)
			}
		} else {
			g.dependsOn("\x00"+pkg, name)
		}
	}
	return g
}

// Match the top-level tests and executable examples listed by the Go runner.
// The runner still checks the exact names for the target platform and tags.
func goTests(file *ast.File) []string {
	var names []string
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || fn.Type.Params.NumFields() != 1 || fn.Type.Results != nil {
			continue
		}
		suffix, test := strings.CutPrefix(fn.Name.Name, "Test")
		first, _ := utf8.DecodeRuneInString(suffix)
		if !test || unicode.IsLower(first) {
			continue
		}
		pointer, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		typ := pointer.X
		if q, ok := typ.(*ast.SelectorExpr); ok {
			typ = q.Sel
		}
		if id, ok := typ.(*ast.Ident); ok && id.Name == "T" {
			names = append(names, fn.Name.Name)
		}
	}
	for _, example := range doc.Examples(file) {
		if example.Output != "" || example.EmptyOutput {
			names = append(names, "Example"+example.Name)
		}
	}
	return names
}
