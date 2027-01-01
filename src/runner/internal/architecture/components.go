package architecture

import (
	"bytes"
	"context"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/evanw/esbuild/pkg/api"
	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/js"
	"google.golang.org/protobuf/proto"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importlimits"
)

const maxModuleBytes = 512 << 10

var moduleLoaders = map[string]api.Loader{
	".js": api.LoaderJSX, ".jsx": api.LoaderJSX, ".ts": api.LoaderTS, ".tsx": api.LoaderTSX, ".mjs": api.LoaderJS,
}

// CompareComponents partitions the names declared by one edited module.
// An active refresh requires full dependency evidence. A saved setup only
// projects its recorded links and remains stale for a new review.
func CompareComponents(ctx context.Context, root, since, head string, requested []*link.ImportComponent, touched map[string]bool, saved map[string]string) map[string]map[string]bool {
	changes, _ := compareComponentSources(ctx, root, since, head, requested, touched, saved)
	return changes
}

func compareComponentSources(ctx context.Context, root, since, head string, requested []*link.ImportComponent, touched map[string]bool, saved map[string]string) (map[string]map[string]bool, map[string]bool) {
	if !objectName.MatchString(since) || !objectName.MatchString(head) || len(requested) > importlimits.Components {
		return nil, nil
	}
	groups := map[string]map[string]bool{}
	for _, c := range requested {
		p := c.GetSourcePath()
		if !touched[p] || !fs.ValidPath(p) || len(p) > 240 || strings.ContainsAny(p, "\\\n\r\t") || IsPrivate(p) {
			continue
		}
		if _, ok := moduleLoaders[path.Ext(p)]; !ok {
			continue
		}
		if groups[p] == nil {
			groups[p] = map[string]bool{}
		}
		if c.Name == "" || len(c.Name) > 240 || groups[p][c.Name] {
			return nil, nil
		}
		groups[p][c.Name] = true
	}
	// A second edited module can change an otherwise identical consumer.
	// Local declaration references alone cannot rule that out.
	if len(groups) != 1 || ctx.Err() != nil {
		return nil, nil
	}
	for p := range groups {
		old, id := moduleSource(ctx, root, since, p)
		if old == nil || saved != nil && saved[p] != id {
			continue
		}
		current, _ := moduleSource(ctx, root, head, p)
		if current == nil {
			continue
		}
		changes := moduleChanges(p, old, current, groups[p], saved != nil)
		if changes == nil {
			return nil, nil
		}
		graph := sourceGraph{ctx: ctx, root: root, since: since, head: head, checked: map[string]bool{}, resolved: map[string]string{}, edited: p, projection: saved != nil}
		if graph.check(p, nil) {
			return map[string]map[string]bool{p: changes}, graph.checked
		}
	}
	return nil, nil
}

// Check the mode and size before reading a blob. A literal tree lookup also
// handles checkouts in a subdirectory, without following links or replacements.
func moduleSource(ctx context.Context, root, revision, file string) ([]byte, string) {
	id, size := moduleObject(ctx, root, revision, file)
	if id == "" {
		return nil, ""
	}
	data, err := gitOutput(ctx, root, "--no-replace-objects", "cat-file", "blob", id)
	if err != nil || len(data) != size || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return nil, ""
	}
	return data, id
}

func moduleObject(ctx context.Context, root, revision, file string) (string, int) {
	row, err := gitOutput(ctx, root, "--no-replace-objects", "--literal-pathspecs", "ls-tree", "-lz", revision, "--", file)
	meta, name, ok := strings.Cut(string(row), "\t")
	fields := strings.Fields(meta)
	if err != nil || !ok || name != file+"\x00" || len(fields) != 4 || fields[0] != "100644" && fields[0] != "100755" || fields[1] != "blob" || !objectName.MatchString(fields[2]) {
		return "", 0
	}
	size, err := strconv.Atoi(fields[3])
	if err != nil || size <= 0 || size > maxModuleBytes {
		return "", 0
	}
	return fields[2], size
}

func probeComponents(ctx context.Context, root string, req *link.ArchitectureProbe, reply *link.ArchitectureProbeReply) {
	analyzeImportComponents(ctx, root, req, reply)
	if proto.Size(reply) > probeReplyBytes {
		reply.IndependentSources = nil
		reply.AnalyzedPaths, reply.UnchangedComponents, reply.ChangedComponents = nil, nil, nil
	}
}

func analyzeImportComponents(ctx context.Context, root string, req *link.ArchitectureProbe, reply *link.ArchitectureProbeReply) {
	if len(req.ImportComponents) == 0 || !reply.ImportCompared || reply.ImportCommitsTruncated {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	touched := map[string]bool{}
	for _, commit := range reply.ImportCommits {
		for _, p := range commit.Paths {
			touched[p] = true
		}
	}
	changes, dependencies := compareComponentSources(ctx, root, req.ImportSince, reply.Revision, req.ImportComponents, touched, nil)
	reply.AnalyzedPaths = slices.Sorted(maps.Keys(changes))
	for _, c := range req.ImportComponents {
		if changed, ok := changes[c.GetSourcePath()][c.GetName()]; ok {
			item := &link.ImportComponent{SourcePath: c.SourcePath, Name: c.Name}
			if changed {
				reply.ChangedComponents = append(reply.ChangedComponents, item)
			} else {
				reply.UnchangedComponents = append(reply.UnchangedComponents, item)
			}
		}
	}
	if len(changes) > 0 {
		reply.IndependentSources = independentSources(ctx, root, req, reply.Revision, changes, touched, dependencies)
	}

}

// A module can be narrowed only when the entire edit is in named
// functions. Compare all other statements in order, including imports,
// initializers, and statements with side effects. Transform only lowers
// TypeScript and JSX in memory. It never resolves or runs repository code.
type declaration struct {
	name          string
	exported      bool
	code          string
	mutable       []string
	imported      []string
	refs, escapes references
}

func declarations(file string, data []byte) []declaration {
	tree := moduleTree(file, data)
	if tree == nil {
		return nil
	}
	var imports sourceImports
	js.Walk(&imports, tree)
	if imports.unknown {
		return nil
	}
	for _, imp := range imports.imports {
		spec := string(imp.Module[1 : len(imp.Module)-1])
		if strings.HasPrefix(spec, ".") {
			target := path.Join(path.Dir(file), spec)
			if target == file || target == strings.TrimSuffix(file, path.Ext(file)) {
				return nil
			}
		}
	}
	return describeModule(tree)
}

func moduleTree(file string, data []byte) *js.AST {
	result := api.Transform(string(data), api.TransformOptions{Loader: moduleLoaders[path.Ext(file)], LogLevel: api.LogLevelSilent, TsconfigRaw: `{"compilerOptions":{"verbatimModuleSyntax":true}}`})
	if len(result.Errors)+len(result.Warnings) > 0 || len(result.Code) > 4*maxModuleBytes {
		return nil
	}
	tree, err := js.Parse(parse.NewInputBytes(result.Code), js.Options{})
	if err != nil {
		return nil
	}
	return tree
}

func describeModule(tree *js.AST) []declaration {
	var out []declaration
	seen := map[string]bool{}
	for _, stmt := range tree.List {
		d := declaration{refs: references{}, escapes: references{}}
		var text strings.Builder
		stmt.JS(&text)
		d.code = text.String()
		js.Walk(referenceVisitor{refs: d.refs, escapes: d.escapes}, stmt)
		var node js.INode = stmt
		if export, ok := stmt.(*js.ExportStmt); ok {
			if export.Default {
				return nil
			}
			node = export.Decl
			d.exported = true
			if len(export.Module) == 0 {
				for _, a := range export.List {
					name := a.Name
					if name == nil {
						name = a.Binding
					}
					d.refs[string(name)] = true
				}
			}
		}
		switch n := node.(type) {
		case *js.ImportStmt:
			if !frameworkImport(string(n.Module[1 : len(n.Module)-1])) {
				if len(n.Default) != 0 {
					d.imported = append(d.imported, string(n.Default))
				}
				for _, a := range n.List {
					d.imported = append(d.imported, string(a.Binding))
				}
			}
		case *js.ClassDecl:
			// Static fields and methods can expose shared mutable state.
			return nil
		case *js.FuncDecl:
			if n.Name != nil {
				d.name = string(n.Name.Name())
			}
		case *js.VarDecl:
			// A declaration with several bindings has no single identity.
			if len(n.List) != 1 {
				return nil
			}
			value := n.List[0]
			v, ok := value.Binding.(*js.Var)
			if !ok {
				return nil
			}
			name := string(v.Name())
			if n.TokenType == js.ConstToken {
				switch value.Default.(type) {
				case *js.ArrowFunc, *js.FuncDecl:
					d.name = name
				default:
					if !constantExpression(value.Default) {
						d.mutable = append(d.mutable, name)
					}
				}
			} else {
				d.mutable = append(d.mutable, name)
			}
		}
		if d.name != "" {
			if seen[d.name] {
				return nil
			}
			seen[d.name] = true
		}
		out = append(out, d)
	}
	return out
}

func constantExpression(value js.IExpr) bool {
	switch n := value.(type) {
	case *js.LiteralExpr:
		return true
	case *js.BinaryExpr:
		return constantExpression(n.X) && constantExpression(n.Y)
	}
	return false
}

// Conservatively include shadowed references. Strings and comments never
// create an edge. JSX tags and template expressions are ordinary variables.
type references map[string]bool

// Calls depend on the function body. Reading properties or passing the
// function as a value can also share mutable state between components.
type referenceVisitor struct {
	refs, escapes references
	parent        js.INode
	tag           *js.Arg
}

func (r referenceVisitor) Exit(js.INode) {}
func (r referenceVisitor) Enter(n js.INode) js.IVisitor {
	switch node := n.(type) {
	case *js.CallExpr:
		// The JSX transform passes a component tag as the first argument.
		if method, ok := node.X.(*js.DotExpr); ok && method.Y.String() == "createElement" && len(node.Args.List) > 0 {
			if global, ok := method.X.(*js.Var); ok && string(global.Name()) == "React" {
				r.tag = &node.Args.List[0]
			}
		}
	case *js.Var:
		if node == nil {
			return nil
		}
		name := string(node.Name())
		r.refs[name] = true
		switch parent := r.parent.(type) {
		case *js.FuncDecl, *js.CallExpr:
			// Declaration or callee.
		case *js.BindingElement:
			if parent.Binding != node {
				r.escapes[name] = true
			}
		case *js.Arg:
			if parent != r.tag {
				r.escapes[name] = true
			}
		default:
			r.escapes[name] = true
		}
	}
	r.parent = n
	return r
}

func moduleChanges(file string, old, current []byte, requested map[string]bool, projection bool) map[string]bool {
	before, after := declarations(file, old), declarations(file, current)
	if len(before) == 0 || len(before) != len(after) {
		return nil
	}
	exported := map[string]bool{}
	consumers := map[string][]string{}
	dependencies := map[string]references{}
	changed := map[string]bool{}
	for i, a := range before {
		b := after[i]
		if a.name != b.name || a.exported != b.exported {
			return nil
		}
		if a.name != "" && a.exported {
			exported[a.name] = true
		}
		if a.code != b.code {
			if a.name == "" {
				return nil
			}
			changed[a.name] = true
		}
		maps.Copy(a.escapes, b.escapes)
		maps.Copy(a.refs, b.refs)
		if a.name != "" {
			dependencies[a.name] = a.refs
		}
		for name := range a.refs {
			consumers[name] = append(consumers[name], a.name)
		}
	}
	// A changed helper must lead to a known component. An affected
	// initializer or unrecorded export can affect any consumer.
	affected := maps.Clone(changed)
	queue := slices.Collect(maps.Keys(affected))
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if name == "" || exported[name] && !requested[name] {
			return nil
		}
		for _, consumer := range consumers[name] {
			if !affected[consumer] {
				affected[consumer] = true
				queue = append(queue, consumer)
			}
		}
	}
	// A changed caller can pass new arguments to an unchanged setter.
	// Include its local helpers. Imported values may also hide a setter.
	stateful := map[string]bool{}
	for _, d := range before {
		// Active proof rejects every function escape. In the saved link
		// projection, consider escapes in the affected declarations only.
		if !projection || affected[d.name] {
			for name := range d.escapes {
				if dependencies[name] != nil {
					stateful[name] = true
				}
			}
		}
		for _, name := range d.mutable {
			stateful[name] = true
		}
		if !projection {
			for _, name := range d.imported {
				stateful[name] = true
			}
		}
	}
	for queue := slices.Collect(maps.Keys(stateful)); len(queue) > 0; queue = queue[1:] {
		for _, consumer := range consumers[queue[0]] {
			if affected[consumer] {
				return nil
			}
			if consumer != "" && !stateful[consumer] {
				stateful[consumer] = true
				queue = append(queue, consumer)
			}
		}
	}
	known := maps.Clone(requested)
	result := map[string]bool{}
	for name := range requested {
		if !exported[name] {
			return nil
		}
		result[name] = affected[name]
	}
	for queue := slices.Collect(maps.Keys(known)); len(queue) > 0; queue = queue[1:] {
		for name := range dependencies[queue[0]] {
			if affected[name] && !known[name] {
				known[name] = true
				queue = append(queue, name)
			}
		}
	}
	for name := range changed {
		if !known[name] {
			return nil
		}
	}
	return result
}
