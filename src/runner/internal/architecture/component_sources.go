package architecture

import (
	"context"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/tdewolff/parse/v2/js"
)

const maxGraphModules = 256

// Independent sources are stronger evidence than recorded screen links.
// Follow only unambiguous relative script imports and known framework imports.
// A cycle, re-export, missing module or exhausted budget gives no exemption.
func independentSources(ctx context.Context, root string, req *link.ArchitectureProbe, head string, changes map[string]map[string]bool, touched, dependencies map[string]bool) []string {
	if len(req.ImportDependencySources) == 0 || len(req.ImportDependencySources) > maxGraphModules {
		return nil
	}
	graph := sourceGraph{ctx: ctx, root: root, since: req.ImportSince, head: head, changes: changes, touched: touched, parsed: map[string]bool{}, checked: map[string]bool{}, resolved: map[string]string{}}
	var dependent []string
	var independent []string
	seen := map[string]bool{}
	for _, file := range req.ImportDependencySources {
		graph.visited = 0
		if seen[file] {
			continue
		}
		seen[file] = true
		// A file imported by the edited module can be a child route.
		if !dependencies[file] && !touched[file] && graph.check(file, nil) {
			independent = append(independent, file)
			continue
		}
		// An uninspected parent could render both the changed component
		// and a route already admitted above. Discard that partial answer.
		if !dependencies[file] && !graph.parsed[file] {
			return nil
		}
		// A framework can compose a route and its ancestor without an
		// explicit import in the route. The parent may itself be recorded.
		stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
		switch strings.ToLower(stem) {
		case "layout", "+layout", "_layout", "template", "_app", "app", "root":
			return nil
		}
		if !touched[file] {
			dependent = append(dependent, stem)
		}
	}
	// A dependent source can compose a changed component around a
	// second imported route, even if its name is not a framework convention.
	for _, file := range graph.branches {
		if !graph.checked[file] {
			return nil
		}
	}
	if len(independent) > 0 && !knownImporters(ctx, root, req, head, changes, dependent) {
		return nil
	}
	return independent
}

type sourceGraph struct {
	ctx               context.Context
	root, since, head string
	edited            string
	// Setup projects saved links only. It leaves interface work outstanding
	// and can never authorize evidence reuse. Still reject known cycles.
	projection               bool
	visited                  int
	changes                  map[string]map[string]bool
	touched, checked, parsed map[string]bool
	resolved                 map[string]string
	branches                 []string
}

func (g *sourceGraph) check(file string, names *js.ImportStmt) bool {
	if names != nil && file == g.edited {
		return false
	}
	if !fs.ValidPath(file) || len(file) > 240 || strings.ContainsAny(file, "\\\n\r\t") || IsPrivate(file) || g.ctx.Err() != nil {
		return false
	}
	style := path.Ext(file) == ".css" && names != nil
	if _, ok := moduleLoaders[path.Ext(file)]; !ok && !style {
		return g.projection
	}
	if g.touched[file] {
		exports := g.changes[file]
		if names == nil || len(names.Default) != 0 || len(names.List) == 0 {
			return false
		}
		for _, a := range names.List {
			name := a.Name
			if name == nil {
				name = a.Binding
			}
			if affected, known := exports[string(name)]; !known || affected {
				return false
			}
		}
	}
	if independent, seen := g.checked[file]; seen {
		return independent || g.projection
	}
	if g.visited >= 64 || len(g.checked) >= maxGraphModules {
		return false
	}
	g.visited++
	g.checked[file] = false
	data, id := moduleSource(g.ctx, g.root, g.head, file)
	if data == nil {
		return g.projection
	}
	if !g.touched[file] && file != g.edited && !g.projection {
		if old, _ := moduleObject(g.ctx, g.root, g.since, file); old != id {
			return false
		}
	}
	if style {
		// A relative stylesheet must be the same committed blob above.
		g.checked[file] = true
		return true
	}
	tree := moduleTree(file, data)
	if tree == nil {
		return g.projection
	}
	var refs sourceImports
	js.Walk(&refs, tree)
	scripts := 0
	for _, imp := range refs.imports {
		spec := strings.Trim(string(imp.Module), `"'`)
		if !frameworkImport(spec) && path.Ext(spec) != ".css" {
			scripts++
		}
	}
	if g.parsed != nil {
		g.parsed[file] = true
	}
	if scripts > 1 || refs.unknown {
		g.branches = append(g.branches, file)
	}
	if refs.unknown && !g.projection {
		return false
	}
	for _, imp := range refs.imports {
		spec := strings.Trim(string(imp.Module), "\"'")
		if frameworkImport(spec) {
			continue
		}
		if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") || strings.ContainsAny(spec, "\\?#") {
			if g.projection {
				continue
			}
			return false
		}
		dep := path.Join(path.Dir(file), spec)
		if path.Ext(dep) == "" {
			dep = g.resolve(dep)
		}
		if g.projection && (dep == "" || !fs.ValidPath(dep) || IsPrivate(dep) || len(g.checked) >= 64 && dep != g.edited) {
			continue
		}
		if !g.check(dep, imp) {
			return false
		}
	}
	g.checked[file] = true
	return true
}

// An extensionless reference must identify one file in both trees.
// Ambiguous extensions and directory entry points need a full check.
func (g *sourceGraph) resolve(base string) string {
	if file, ok := g.resolved[base]; ok {
		return file
	}
	if !fs.ValidPath(base) || len(base) > 240 || len(g.resolved) >= 256 {
		return ""
	}
	g.resolved[base] = ""
	var match string
	revisions := []string{g.head}
	if !g.projection {
		revisions = append(revisions, g.since)
	}
	for _, revision := range revisions {
		args := []string{"--no-replace-objects", "--literal-pathspecs", "ls-tree", "-z", "--name-only", revision, "--", base}
		for ext := range moduleLoaders {
			args = append(args, base+ext)
		}
		raw, err := gitOutput(g.ctx, g.root, args...)
		name := strings.TrimSuffix(string(raw), "\x00")
		if err != nil || name == "" || strings.ContainsRune(name, 0) || match != "" && match != name {
			return ""
		}
		match = name
	}
	g.resolved[base] = match
	return match
}

func frameworkImport(spec string) bool {
	switch spec {
	case "preact", "preact/hooks", "react", "react/jsx-runtime", "react-dom":
		return true
	}
	return false
}

// An unrecorded layout can render a component around every route. A
// spelling match only vetoes reuse. The positive check still parses the
// complete dependency graph. Inspect bounded public script paths only.
func knownImporters(ctx context.Context, root string, req *link.ArchitectureProbe, head string, changes map[string]map[string]bool, dependent []string) bool {
	known := map[string]bool{}
	for _, p := range req.ImportDependencySources {
		known[p] = true
	}
	args := []string{"--no-replace-objects", "--literal-pathspecs", "grep", "--no-textconv", "--threads=1", "-l", "-F", "-z"}
	var edited string
	for file, names := range changes {
		edited = file
		known[file] = true
		stem := strings.TrimSuffix(path.Base(file), path.Ext(file))
		if strings.EqualFold(stem, "index") {
			return false
		}
		args = append(args, "-e", "/"+stem)
		for name, changed := range names {
			if changed {
				args = append(args, "-e", name)
			}
		}
	}
	// graph.check already followed indirect imports between recorded
	// modules. Search for unrecorded parents of every dependent source.
	for _, stem := range dependent {
		// A directory index can also be imported by its parent name.
		if strings.EqualFold(stem, "index") {
			return false
		}
		args = append(args, "-e", "/"+stem)
	}
	if len(args) > 256 {
		return false
	}
	for _, revision := range []string{req.ImportSince, head} {
		raw, err := gitOutput(ctx, root, "--no-replace-objects", "ls-tree", "-rlz", revision, "--", ".")
		if err != nil || len(raw) > 4<<20 {
			return false
		}
		var sources []string
		budget := 16 << 20
		for row := range strings.SplitSeq(string(raw), "\x00") {
			if row == "" {
				continue
			}
			meta, file, ok := strings.Cut(row, "\t")
			if !ok {
				return false
			}
			if known[file] {
				continue
			}
			switch LanguageOf(file) {
			case LangJSX, LangTSX, LangJavaScript, LangTypeScript, LangVue, LangSvelte:
				fields := strings.Fields(meta)
				if len(fields) != 4 || fields[0] != "100644" && fields[0] != "100755" {
					return false
				}
				size, err := strconv.Atoi(fields[3])
				if err != nil || size < 0 || size > budget {
					return false
				}
				budget -= size
				if IsPrivate(file) || len(file) > 240 || len(sources) >= 1024 {
					return false
				}
				sources = append(sources, file)
			}
		}
		for batch := range slices.Chunk(sources, 128) {
			// Include the edited module so a successful search returns
			// its name even when no other script mentions the export.
			query := append(slices.Clone(args), revision, "--", edited)
			matches, err := gitOutput(ctx, root, append(query, batch...)...)
			if err != nil || string(matches) != revision+":"+edited+"\x00" {
				return false
			}
		}
	}
	return true
}

type sourceImports struct {
	imports []*js.ImportStmt
	unknown bool
}

func (r *sourceImports) Exit(js.INode) {}
func (r *sourceImports) Enter(node js.INode) js.IVisitor {
	switch n := node.(type) {
	case *js.ImportStmt:
		r.imports = append(r.imports, n)
	case *js.ExportStmt:
		if len(n.Module) > 0 {
			r.unknown = true
		}
	case *js.LiteralExpr:
		if n.TokenType == js.ImportToken {
			r.unknown = true
		}
	case *js.ImportMetaExpr:
		r.unknown = true
	case *js.Var:
		if n != nil {
			switch string(n.Name()) {
			case "eval", "require", "Function", "module", "exports":
				r.unknown = true
			}
		}
	}
	return r
}
