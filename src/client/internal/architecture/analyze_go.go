package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// goAnalyzer reads Go files with the parser of the standard library. It also resolves the imports
// of Go files, see resolve_go.go.
type goAnalyzer struct {
	modules *goModules
}

func init() { Register(&goAnalyzer{}) }

// Languages implements Analyzer.
func (*goAnalyzer) Languages() []string { return []string{LangGo} }

var goUniverse = func() map[string]bool {
	names := map[string]bool{}
	for _, name := range types.Universe.Names() {
		names[name] = true
	}
	return names
}()

// goCommonMethods are method names that so many types have that a match by spelling says nothing.
var goCommonMethods = map[string]bool{
	"Lock": true, "Unlock": true, "RLock": true, "RUnlock": true, "Close": true, "Error": true, "String": true,
	"Wait": true, "Done": true, "Write": true, "Read": true, "Reset": true, "Flush": true, "Next": true,
	"Scan": true, "Value": true, "Name": true, "Stop": true, "Start": true, "Seek": true, "Sync": true,
	"Unwrap": true, "Bytes": true, "Format": true, "Parse": true, "Open": true, "Stat": true, "Exec": true,
	"Query": true, "QueryRow": true, "Begin": true, "Commit": true, "Rollback": true, "Fatal": true,
	"Fatalf": true, "Errorf": true, "Logf": true, "Helper": true, "Cleanup": true, "TempDir": true,
	"Store": true, "Load": true, "Swap": true, "Marshal": true, "Unmarshal": true, "Equal": true,
	"Before": true, "After": true, "Unix": true, "Sprintf": true, "Printf": true, "Println": true,
	"WriteString": true, "Info": true, "Warn": true, "Debug": true, "With": true, "Sub": true, "Since": true,
}

var goHTTPVerbs = map[string]string{
	"Get": "GET", "Post": "POST", "Put": "PUT", "Delete": "DELETE", "Patch": "PATCH", "Head": "HEAD", "Options": "OPTIONS",
	"GET": "GET", "POST": "POST", "PUT": "PUT", "DELETE": "DELETE", "PATCH": "PATCH", "HEAD": "HEAD", "OPTIONS": "OPTIONS",
}

var (
	goGenerated   = regexp.MustCompile(`^// Code generated .* DO NOT EDIT\.$`)
	goMuxPattern  = regexp.MustCompile(`^(?:([A-Z]+) +)?([^/ ]*)(/.*)$`)
	goSubject     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.>*-]{2,80}$`)
	goProgramName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.+-]{0,39}$`)
	goStoreFile   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,60}\.(json|yaml|yml|toml|db|sqlite|sqlite3|bolt|lock|pid|sock|log|ndjson|jsonl|gob)$`)
	goNotify      = regexp.MustCompile(`(?i)\b(listen|notify|unlisten)\s+"?([a-z_][a-z0-9_]{1,62})"?\s*;?\s*$|pg_notify\(\s*'([a-z_][a-z0-9_]{1,62})'`)
)

// goWalk holds what the analysis of one Go file knows.
type goWalk struct {
	fset      *token.FileSet
	facts     *FileFacts
	imports   map[string]int
	paths     map[string]string
	consts    map[string]string
	byteVars  map[string]string
	methods   map[string]bool
	generated bool
	test      bool
	main      bool
	seenUse   map[goUseKey]bool
	messages  map[string]int
	seenHost  map[string]bool
	seenEntry map[string]bool
	methodOf  map[*ast.CallExpr]string
}

type goUseKey struct {
	symbol, imp int
	name        string
}

// goFn is the function that a statement belongs to.
type goFn struct {
	name   string
	symbol int
}

// Analyze implements Analyzer.
func (*goAnalyzer) Analyze(name, _ string, content []byte) *FileFacts {
	facts := &FileFacts{}
	fset := token.NewFileSet()
	file, _ := parser.ParseFile(fset, name, content, parser.ParseComments)
	if file == nil || file.Name == nil {
		return facts
	}
	w := &goWalk{
		fset: fset, facts: facts, imports: map[string]int{}, paths: map[string]string{}, consts: map[string]string{},
		byteVars: map[string]string{}, methods: map[string]bool{}, seenUse: map[goUseKey]bool{}, messages: map[string]int{},
		seenHost: map[string]bool{}, seenEntry: map[string]bool{}, methodOf: map[*ast.CallExpr]string{},
		test: strings.HasSuffix(name, "_test.go"), main: file.Name.Name == "main",
	}
	facts.Package = file.Name.Name
	for _, group := range file.Comments {
		if group.Pos() > file.Package {
			break
		}
		for _, comment := range group.List {
			if goGenerated.MatchString(comment.Text) {
				w.generated = true
			}
		}
	}
	if w.generated {
		facts.Hints = append(facts.Hints, hintGenerated)
	}
	if file.Doc != nil {
		text := file.Doc.Text()
		facts.Doc = FirstSentence(text)
		if strings.Contains(text, "Deprecated:") {
			facts.Hints = append(facts.Hints, hintDeprecated)
		}
	}

	for _, spec := range file.Imports {
		if len(facts.Imports) >= MaxImports {
			break
		}
		spelled, err := strconv.Unquote(spec.Path.Value)
		if err != nil || spelled == "" {
			continue
		}
		alias := goPackageName(spelled)
		if spec.Name != nil {
			alias = spec.Name.Name
		}
		if alias != "_" && alias != "." {
			w.imports[alias] = len(facts.Imports)
			w.paths[alias] = spelled
		}
		facts.Imports = append(facts.Imports, Import{Spec: spelled, Line: w.line(spec.Pos()), Alias: alias})
	}

	symbolOf := w.symbols(file)
	for _, decl := range file.Decls {
		w.constants(decl)
	}
	for _, decl := range file.Decls {
		index, known := symbolOf[decl]
		if !known {
			index = -1
		}
		w.uses(decl, index)
		fn := &goFn{symbol: index}
		switch d := decl.(type) {
		case *ast.FuncDecl:
			fn.name = d.Name.Name
			if !w.generated {
				w.connectHandler(d)
				if w.main && d.Recv == nil && d.Name.Name == "main" {
					facts.Entries = append(facts.Entries, Entry{Kind: "program", Line: w.line(d.Pos()), Symbol: "main"})
				}
			}
			if d.Body != nil {
				w.body(d.Body, fn, map[string]string{})
			}
		case *ast.GenDecl:
			if index >= 0 && index < len(facts.Symbols) && d.Tok != token.IMPORT {
				fn.name = facts.Symbols[index].Name
			}
			if d.Tok != token.IMPORT {
				w.body(d, fn, map[string]string{})
			}
		}
	}
	w.finishMessages()
	return facts
}

func (w *goWalk) line(pos token.Pos) int { return w.fset.Position(pos).Line }

// goPackageName guesses the name of the package that an import path names.
func goPackageName(spelled string) string {
	base := path.Base(spelled)
	if len(base) > 1 && base[0] == 'v' && strings.Trim(base[1:], "0123456789") == "" && strings.Contains(spelled, "/") {
		base = path.Base(path.Dir(spelled))
	}
	base = strings.TrimSuffix(base, ".go")
	base = strings.TrimPrefix(base, "go-")
	if i := strings.LastIndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return strings.ReplaceAll(base, "-", "_")
}

// goReceiver returns the name of the type that a method belongs to.
func goReceiver(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	return goTypeName(fn.Recv.List[0].Type)
}

// goTypeName returns the name of a type expression without its pointer, its package and its
// type arguments.
func goTypeName(expr ast.Expr) string {
	switch t := expr.(type) {
	case *ast.StarExpr:
		return goTypeName(t.X)
	case *ast.ParenExpr:
		return goTypeName(t.X)
	case *ast.IndexExpr:
		return goTypeName(t.X)
	case *ast.IndexListExpr:
		return goTypeName(t.X)
	case *ast.SelectorExpr:
		return t.Sel.Name
	case *ast.Ident:
		return t.Name
	}
	return ""
}

// symbols lists the named definitions of the file. It returns the index of each declaration's
// first symbol.
func (w *goWalk) symbols(file *ast.File) map[ast.Decl]int {
	type entry struct {
		symbol Symbol
		decl   ast.Decl
		first  bool
	}
	var all []entry
	doc := func(groups ...*ast.CommentGroup) string {
		for _, group := range groups {
			if group != nil {
				return cutDoc(FirstSentence(group.Text()), 200)
			}
		}
		return ""
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			symbol := Symbol{Name: d.Name.Name, Kind: "function", Line: w.line(d.Pos()), EndLine: w.line(d.End()), Exported: d.Name.IsExported(), Doc: doc(d.Doc)}
			if receiver := goReceiver(d); receiver != "" {
				symbol.Kind, symbol.Receiver = "method", receiver
				symbol.Exported = symbol.Exported && ast.IsExported(receiver)
				w.methods[d.Name.Name] = true
			}
			if d.Name.Name == "_" {
				continue
			}
			all = append(all, entry{symbol, decl, true})
		case *ast.GenDecl:
			first := true
			for _, spec := range d.Specs {
				var group *ast.CommentGroup
				if len(d.Specs) == 1 {
					group = d.Doc
				}
				switch s := spec.(type) {
				case *ast.TypeSpec:
					kind := "type"
					if _, ok := s.Type.(*ast.InterfaceType); ok {
						kind = "interface"
					}
					all = append(all, entry{Symbol{Name: s.Name.Name, Kind: kind, Line: w.line(s.Pos()), EndLine: w.line(s.End()), Exported: s.Name.IsExported(), Doc: doc(s.Doc, group)}, decl, first})
					first = false
				case *ast.ValueSpec:
					kind := "variable"
					if d.Tok == token.CONST {
						kind = "constant"
					}
					for _, ident := range s.Names {
						if ident.Name == "_" {
							continue
						}
						all = append(all, entry{Symbol{Name: ident.Name, Kind: kind, Line: w.line(ident.Pos()), EndLine: w.line(s.End()), Exported: ident.IsExported(), Doc: doc(s.Doc, group)}, decl, first})
						first = false
					}
				}
			}
		}
	}
	// A file with more definitions than the limit keeps the ones that other files can name, and
	// functions and types before values.
	if len(all) > MaxSymbols {
		rank := func(e entry) int {
			value := e.symbol.Kind == "constant" || e.symbol.Kind == "variable"
			switch {
			case e.symbol.Exported && !value:
				return 0
			case !value:
				return 1
			case e.symbol.Exported:
				return 2
			}
			return 3
		}
		for drop := 3; drop >= 0 && len(all) > MaxSymbols; drop-- {
			excess := len(all) - MaxSymbols
			kept := all[:0]
			for i := len(all) - 1; i >= 0; i-- {
				if excess > 0 && rank(all[i]) == drop {
					excess--
					all[i].decl = nil
				}
			}
			for _, e := range all {
				if e.decl != nil {
					kept = append(kept, e)
				}
			}
			all = kept
		}
	}
	symbolOf := map[ast.Decl]int{}
	for _, e := range all {
		if _, known := symbolOf[e.decl]; !known {
			symbolOf[e.decl] = len(w.facts.Symbols)
		}
		w.facts.Symbols = append(w.facts.Symbols, e.symbol)
	}
	return symbolOf
}

// cutDoc cuts a sentence to a number of bytes at a character boundary.
func cutDoc(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit - 3
	for cut > 0 && text[cut]&0xC0 == 0x80 {
		cut--
	}
	return strings.TrimSpace(text[:cut]) + "…"
}

// constants remembers the text constants of the file, so that an address that is built from a
// constant can be read.
func (w *goWalk) constants(decl ast.Decl) {
	gen, ok := decl.(*ast.GenDecl)
	if !ok || (gen.Tok != token.CONST && gen.Tok != token.VAR) {
		return
	}
	for _, spec := range gen.Specs {
		value, ok := spec.(*ast.ValueSpec)
		if !ok || len(value.Names) != len(value.Values) {
			continue
		}
		for i, ident := range value.Names {
			if text, ok := w.text(value.Values[i]); ok {
				if gen.Tok == token.CONST {
					w.consts[ident.Name] = text
				}
				continue
			}
			if text, ok := w.byteText(value.Values[i]); ok {
				w.byteVars[ident.Name] = text
			}
		}
	}
}

// text reads an expression that is a text known in this file: a literal, a constant of the file,
// or such texts joined with a plus sign.
func (w *goWalk) text(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		text, err := strconv.Unquote(e.Value)
		return text, err == nil
	case *ast.Ident:
		text, ok := w.consts[e.Name]
		return text, ok
	case *ast.ParenExpr:
		return w.text(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		left, ok := w.text(e.X)
		if !ok {
			return "", false
		}
		right, ok := w.text(e.Y)
		return left + right, ok
	}
	return "", false
}

// byteText reads `[]byte("text")` and a variable of the file that holds one.
func (w *goWalk) byteText(expr ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.Ident:
		text, ok := w.byteVars[e.Name]
		return text, ok
	case *ast.CallExpr:
		if array, ok := e.Fun.(*ast.ArrayType); ok && len(e.Args) == 1 {
			if ident, ok := array.Elt.(*ast.Ident); ok && ident.Name == "byte" {
				return w.text(e.Args[0])
			}
		}
	}
	return "", false
}

// addressText reads an expression that builds a web address. Each part that the file does not
// know becomes a hole, written "{}".
func (w *goWalk) addressText(expr ast.Expr) string {
	if text, ok := w.text(expr); ok {
		return text
	}
	switch e := expr.(type) {
	case *ast.ParenExpr:
		return w.addressText(e.X)
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return w.addressText(e.X) + w.addressText(e.Y)
		}
	case *ast.CallExpr:
		if selector, ok := e.Fun.(*ast.SelectorExpr); ok && len(e.Args) > 0 {
			if pkg, ok := selector.X.(*ast.Ident); ok && w.paths[pkg.Name] == "fmt" && selector.Sel.Name == "Sprintf" {
				if format, ok := w.text(e.Args[0]); ok {
					return format
				}
			}
			if selector.Sel.Name == "String" || selector.Sel.Name == "JoinPath" {
				return w.addressText(selector.X)
			}
		}
	}
	return "{}"
}

// isPackage reports whether an identifier names an import of the file, and returns its path.
func (w *goWalk) isPackage(expr ast.Expr) (string, bool) {
	ident, ok := expr.(*ast.Ident)
	if !ok || ident.Obj != nil {
		return "", false
	}
	spelled, ok := w.paths[ident.Name]
	return spelled, ok
}

// uses records the uses of imported names, of names of other files of the package and of methods
// inside one declaration.
func (w *goWalk) uses(decl ast.Decl, symbol int) {
	add := func(imp int, name string, pos token.Pos) {
		if len(w.facts.Uses) >= MaxUses {
			return
		}
		key := goUseKey{symbol, imp, name}
		if w.seenUse[key] {
			return
		}
		w.seenUse[key] = true
		w.facts.Uses = append(w.facts.Uses, Use{Symbol: symbol, Line: w.line(pos), Import: imp, Name: name})
	}
	var visit func(node ast.Node) bool
	visit = func(node ast.Node) bool {
		switch n := node.(type) {
		case nil:
			return false
		case *ast.ImportSpec:
			return false
		case *ast.FuncDecl:
			if n.Recv != nil {
				ast.Inspect(n.Recv, visit)
			}
			ast.Inspect(n.Type, visit)
			if n.Body != nil {
				ast.Inspect(n.Body, visit)
			}
			return false
		case *ast.Field:
			if n.Type != nil {
				ast.Inspect(n.Type, visit)
			}
			return false
		case *ast.ValueSpec:
			if n.Type != nil {
				ast.Inspect(n.Type, visit)
			}
			for _, value := range n.Values {
				ast.Inspect(value, visit)
			}
			return false
		case *ast.TypeSpec:
			if n.TypeParams != nil {
				ast.Inspect(n.TypeParams, visit)
			}
			ast.Inspect(n.Type, visit)
			return false
		case *ast.LabeledStmt:
			ast.Inspect(n.Stmt, visit)
			return false
		case *ast.BranchStmt:
			return false
		case *ast.KeyValueExpr:
			if _, plain := n.Key.(*ast.Ident); !plain {
				ast.Inspect(n.Key, visit)
			}
			ast.Inspect(n.Value, visit)
			return false
		case *ast.CallExpr:
			if selector, ok := n.Fun.(*ast.SelectorExpr); ok {
				if _, pkg := w.isPackage(selector.X); !pkg {
					name := selector.Sel.Name
					if len(name) >= 4 && !goCommonMethods[name] && !w.methods[name] {
						add(UseMethodByName, name, selector.Sel.Pos())
					}
				}
			}
			return true
		case *ast.SelectorExpr:
			if ident, ok := n.X.(*ast.Ident); ok && ident.Obj == nil {
				if index, ok := w.imports[ident.Name]; ok {
					add(index, n.Sel.Name, n.Pos())
					return false
				}
			}
			ast.Inspect(n.X, visit)
			return false
		case *ast.Ident:
			if n.Obj == nil && n.Name != "_" && !goUniverse[n.Name] {
				if _, pkg := w.imports[n.Name]; !pkg {
					add(UseSamePackage, n.Name, n.Pos())
				}
			}
			return false
		}
		return true
	}
	ast.Inspect(decl, visit)
}

// connectHandler records a function that answers a remote call of Connect: one of its parameters
// is a request or a stream of the Connect library.
func (w *goWalk) connectHandler(fn *ast.FuncDecl) {
	if fn.Recv == nil || fn.Type.Params == nil || fn.Body == nil || !fn.Name.IsExported() {
		return
	}
	input := ""
	for _, field := range fn.Type.Params.List {
		star, ok := field.Type.(*ast.StarExpr)
		if !ok {
			continue
		}
		var generic ast.Expr
		var arguments []ast.Expr
		switch t := star.X.(type) {
		case *ast.IndexExpr:
			generic, arguments = t.X, []ast.Expr{t.Index}
		case *ast.IndexListExpr:
			generic, arguments = t.X, t.Indices
		default:
			continue
		}
		selector, ok := generic.(*ast.SelectorExpr)
		if !ok || len(arguments) == 0 {
			continue
		}
		spelled, pkg := w.isPackage(selector.X)
		if !pkg || !strings.HasSuffix(spelled, "/connect") && !strings.HasSuffix(spelled, "/connect-go") {
			continue
		}
		switch selector.Sel.Name {
		case "Request", "ClientStream", "BidiStream":
			input = goTypeName(arguments[0])
		}
		if input != "" {
			break
		}
	}
	if input == "" {
		return
	}
	receiver := goReceiver(fn)
	weight := min(w.line(fn.Body.End())-w.line(fn.Body.Pos()), 200) + 1
	w.endpoint(Endpoint{
		Kind: KindRPC, Address: fn.Name.Name, Line: w.line(fn.Pos()), Symbol: fn.Name.Name, Weight: weight,
		Keys: []string{RPCInputKey(input), RPCMethodKey(fn.Name.Name), RPCServiceKey(receiver, fn.Name.Name), RPCStemKey(receiver, fn.Name.Name)},
	})
}

func (w *goWalk) endpoint(endpoint Endpoint) {
	if len(w.facts.Endpoints) < MaxEndpoints {
		w.facts.Endpoints = append(w.facts.Endpoints, endpoint)
	}
}

func (w *goWalk) remoteCall(call RemoteCall) {
	if len(w.facts.RemoteCalls) < MaxRemoteCalls {
		w.facts.RemoteCalls = append(w.facts.RemoteCalls, call)
	}
}

func (w *goWalk) store(use StoreUse) {
	if len(w.facts.StoreUses) < MaxStoreUses {
		w.facts.StoreUses = append(w.facts.StoreUses, use)
	}
}

// wrapperName returns the name of a type that the Protocol Buffers compiler writes for one arm of
// a oneof, such as MachineCall_CommitSetup, and the name of the arm.
func wrapperName(expr ast.Expr) (string, string, bool) {
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	name := ""
	switch t := expr.(type) {
	case *ast.SelectorExpr:
		if _, ok := t.X.(*ast.Ident); ok {
			name = t.Sel.Name
		}
	case *ast.Ident:
		name = t.Name
	}
	cut := strings.LastIndexByte(name, '_')
	if cut <= 0 || cut == len(name)-1 {
		return "", "", false
	}
	arm := name[cut+1:]
	if name[0] < 'A' || name[0] > 'Z' || arm[0] < 'A' || arm[0] > 'Z' || strings.ToUpper(arm) == arm && len(arm) > 1 {
		return "", "", false
	}
	return name, arm, true
}

// messageKeys returns the keys of the wrapper type of one arm of a oneof. The first is the name of
// the type. The others name the package that the type comes from, by the last parts of its import
// path, so that two messages of one name in two packages of a contract stay apart.
func (w *goWalk) messageKeys(expr ast.Expr, name string) []string {
	keys := []string{MessageKey(name)}
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	selector, ok := expr.(*ast.SelectorExpr)
	if !ok {
		return keys
	}
	ident, ok := selector.X.(*ast.Ident)
	if !ok {
		return keys
	}
	spec, ok := w.paths[ident.Name]
	if !ok {
		return keys
	}
	parts := strings.Split(spec, "/")
	for count := min(len(parts), 4); count >= 2; count-- {
		keys = append(keys, PackageKey(strings.Join(parts[len(parts)-count:], ".")))
	}
	return keys
}

// message records a place that handles one arm of a oneof. The heaviest place of a file stays.
func (w *goWalk) message(endpoint Endpoint) {
	key := endpoint.Keys[0]
	if at, seen := w.messages[key]; seen {
		if w.facts.Endpoints[at].Weight < endpoint.Weight {
			w.facts.Endpoints[at] = endpoint
		}
		return
	}
	if len(w.facts.Endpoints) < MaxEndpoints {
		w.messages[key] = len(w.facts.Endpoints)
		w.facts.Endpoints = append(w.facts.Endpoints, endpoint)
	}
}

// finishMessages moves nothing: the handlers of messages are already in place. It exists so that
// the weak handlers, which have no address, come after the strong ones for a reader of the facts.
func (w *goWalk) finishMessages() {
	strong, weak := w.facts.Endpoints[:0:0], []Endpoint(nil)
	for _, endpoint := range w.facts.Endpoints {
		if endpoint.Address == "" && !endpoint.Declared {
			weak = append(weak, endpoint)
		} else {
			strong = append(strong, endpoint)
		}
	}
	w.facts.Endpoints = append(strong, weak...)
	if len(w.facts.Endpoints) == 0 {
		w.facts.Endpoints = nil
	}
}

// handlerName names the definition that an expression passes as a handler.
func handlerName(expr ast.Expr, fallback string) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.CallExpr:
		for i := len(e.Args) - 1; i >= 0; i-- {
			if name := handlerName(e.Args[i], ""); name != "" {
				return name
			}
		}
		if name := handlerName(e.Fun, ""); name != "" && len(e.Args) == 0 {
			return name
		}
	case *ast.UnaryExpr:
		return handlerName(e.X, fallback)
	case *ast.CompositeLit:
		if name := goTypeName(e.Type); name != "" {
			return name
		}
	}
	return fallback
}

// body reads the statements of one function, or the values of one declaration. The prefixes are
// the paths under which the routers of this place are known to be mounted.
func (w *goWalk) body(root ast.Node, fn *goFn, prefixes map[string]string) {
	// The variables of this place that hold the path of a request.
	paths := map[string]bool{}
	ast.Inspect(root, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				w.literal(n, fn)
			}
		case *ast.AssignStmt:
			w.assignment(n, prefixes)
			if len(n.Lhs) == 1 && len(n.Rhs) == 1 && isRequestPath(n.Rhs[0], nil) {
				if target, ok := n.Lhs[0].(*ast.Ident); ok {
					paths[target.Name] = true
				}
			}
		case *ast.TypeSwitchStmt:
			w.typeSwitch(n, fn)
		case *ast.TypeAssertExpr:
			if n.Type != nil && !w.generated {
				if name, _, ok := wrapperName(n.Type); ok {
					w.message(Endpoint{Kind: KindMessage, Address: name, Line: w.line(n.Pos()), Symbol: fn.name, Keys: w.messageKeys(n.Type, name), Weight: 2})
				}
			}
		case *ast.IfStmt:
			if !w.generated {
				w.getterCheck(n, fn)
			}
		case *ast.SwitchStmt:
			if !w.generated {
				w.commandSwitch(n, fn)
				w.pathSwitch(n, fn, paths)
			}
		case *ast.BinaryExpr:
			if !w.generated && w.main && n.Op == token.EQL {
				if isArgument(n.X) {
					if text, ok := w.text(n.Y); ok && goProgramName.MatchString(text) {
						w.command(text, n.Pos(), fn)
					}
				}
			}
			if !w.generated && n.Op == token.EQL {
				side := n.Y
				if isRequestPath(n.Y, paths) {
					side = n.X
				}
				if isRequestPath(n.X, paths) || isRequestPath(n.Y, paths) {
					w.pathEndpoint(side, fn)
				}
			}
		case *ast.CompositeLit:
			if !w.generated {
				w.composite(n, fn)
			}
		case *ast.CallExpr:
			if w.generated {
				return true
			}
			return w.call(n, fn, prefixes)
		}
		return true
	})
}

// isRequestPath reports whether an expression is the path of a web request: the field Path of a
// field URL, or a variable of the function that holds it.
func isRequestPath(expr ast.Expr, paths map[string]bool) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return paths[e.Name]
	case *ast.SelectorExpr:
		if e.Sel.Name != "Path" {
			return false
		}
		inner, ok := e.X.(*ast.SelectorExpr)
		return ok && inner.Sel.Name == "URL"
	}
	return false
}

// pathEndpoint records a web address that a handler compares the path of its request with. A
// server that routes by hand has its addresses in such comparisons.
func (w *goWalk) pathEndpoint(expr ast.Expr, fn *goFn) {
	text, ok := w.text(expr)
	if !ok || len(text) < 2 || !strings.HasPrefix(text, "/") || strings.ContainsAny(text, " \t\n") {
		return
	}
	key := "path\x00" + text
	if w.seenEntry[key] {
		return
	}
	w.seenEntry[key] = true
	w.endpoint(Endpoint{Kind: KindHTTP, Address: text, Line: w.line(expr.Pos()), Symbol: fn.name, Mount: fn.name})
}

// pathSwitch records the web addresses of a switch over the path of a request.
func (w *goWalk) pathSwitch(stmt *ast.SwitchStmt, fn *goFn, paths map[string]bool) {
	if stmt.Tag == nil || stmt.Body == nil || !isRequestPath(stmt.Tag, paths) {
		return
	}
	for _, clause := range stmt.Body.List {
		if caseClause, ok := clause.(*ast.CaseClause); ok {
			for _, expr := range caseClause.List {
				w.pathEndpoint(expr, fn)
			}
		}
	}
}

// literal reads one text of the source for the tables and the hosts that it names.
func (w *goWalk) literal(lit *ast.BasicLit, fn *goFn) {
	text, err := strconv.Unquote(lit.Value)
	if err != nil || len(text) < 8 {
		return
	}
	line := w.line(lit.Pos())
	for _, use := range sqlUses(text, line, fn.name) {
		w.store(use)
	}
	if looksLikeTopic := goNotify.FindStringSubmatch(text); looksLikeTopic != nil && len(text) < 200 {
		name := looksLikeTopic[2]
		if name == "" {
			name = looksLikeTopic[3]
		}
		write := !strings.EqualFold(looksLikeTopic[1], "listen") && !strings.EqualFold(looksLikeTopic[1], "unlisten")
		w.store(StoreUse{Kind: "topic", Name: strings.ToLower(name), Line: line, Symbol: fn.name, Write: write})
	}
	if w.generated {
		return
	}
	if host := ExternalHost(text); host != "" && !w.seenHost[host+"\x00"+fn.name] && len(w.facts.Externals) < 200 {
		w.seenHost[host+"\x00"+fn.name] = true
		w.facts.Externals = append(w.facts.Externals, ExternalUse{Kind: "host", Name: host, Line: line, Symbol: fn.name})
	}
}

// assignment remembers the prefix of a router that is made from another one, as in
// `api := router.Group("/api")`.
func (w *goWalk) assignment(assign *ast.AssignStmt, prefixes map[string]string) {
	if len(assign.Lhs) != 1 || len(assign.Rhs) != 1 {
		return
	}
	target, ok := assign.Lhs[0].(*ast.Ident)
	if !ok {
		return
	}
	call, ok := assign.Rhs[0].(*ast.CallExpr)
	if !ok {
		return
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	switch selector.Sel.Name {
	case "Group", "Route", "PathPrefix":
		if len(call.Args) >= 1 {
			if prefix, ok := w.text(call.Args[0]); ok && strings.HasPrefix(prefix, "/") {
				prefixes[target.Name] = prefixes[exprName(selector.X)] + strings.TrimSuffix(prefix, "/")
			}
		}
	case "Subrouter":
		if inner, ok := selector.X.(*ast.CallExpr); ok {
			if innerSelector, ok := inner.Fun.(*ast.SelectorExpr); ok && innerSelector.Sel.Name == "PathPrefix" && len(inner.Args) == 1 {
				if prefix, ok := w.text(inner.Args[0]); ok && strings.HasPrefix(prefix, "/") {
					prefixes[target.Name] = prefixes[exprName(innerSelector.X)] + strings.TrimSuffix(prefix, "/")
				}
			}
		}
	}
}

// exprName names the value that a method is called on: the last name of `a.b.c`.
func exprName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.ParenExpr:
		return exprName(e.X)
	case *ast.StarExpr:
		return exprName(e.X)
	}
	return ""
}

// typeSwitch records the arms of a oneof that a type switch tells apart.
func (w *goWalk) typeSwitch(stmt *ast.TypeSwitchStmt, fn *goFn) {
	if w.generated || stmt.Body == nil {
		return
	}
	for _, clause := range stmt.Body.List {
		caseClause, ok := clause.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, expr := range caseClause.List {
			name, _, ok := wrapperName(expr)
			if !ok {
				continue
			}
			weight := 1
			if len(caseClause.List) == 1 {
				weight = 3 + min(len(caseClause.Body), 5)
			}
			w.message(Endpoint{Kind: KindMessage, Address: name, Line: w.line(expr.Pos()), Symbol: fn.name, Keys: w.messageKeys(expr, name), Weight: weight})
		}
	}
}

// getterCheck records `if x := call.GetArm(); x != nil`, which is how code asks for one arm of a
// oneof without a type switch. The value's name and the arm make the key, so the place joins a
// declared arm only when the value is named after its message.
func (w *goWalk) getterCheck(stmt *ast.IfStmt, fn *goFn) {
	var call *ast.CallExpr
	if assign, ok := stmt.Init.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 {
		call, _ = assign.Rhs[0].(*ast.CallExpr)
	}
	if call == nil {
		if binary, ok := stmt.Cond.(*ast.BinaryExpr); ok && binary.Op == token.NEQ {
			call, _ = binary.X.(*ast.CallExpr)
		}
	}
	if call == nil || len(call.Args) != 0 {
		return
	}
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || !strings.HasPrefix(selector.Sel.Name, "Get") || len(selector.Sel.Name) < 5 {
		return
	}
	receiver, ok := selector.X.(*ast.Ident)
	if !ok || receiver.Obj == nil {
		return
	}
	key := MessageKey(receiver.Name + selector.Sel.Name[3:])
	w.message(Endpoint{Kind: KindMessage, Line: w.line(call.Pos()), Symbol: fn.name, Keys: []string{key}, Weight: 2})
}

// isArgument reports whether an expression reads one argument of the command line, as
// `os.Args[1]` and `args[0]` do.
func isArgument(expr ast.Expr) bool {
	index, ok := expr.(*ast.IndexExpr)
	if !ok {
		return false
	}
	switch strings.ToLower(exprName(index.X)) {
	case "args", "argv", "arguments":
		return true
	}
	return false
}

func (w *goWalk) command(name string, pos token.Pos, fn *goFn) {
	if strings.HasPrefix(name, "-") {
		return
	}
	key := "command " + name
	if w.seenEntry[key] {
		return
	}
	w.seenEntry[key] = true
	w.endpoint(Endpoint{Kind: KindCommand, Address: name, Line: w.line(pos), Symbol: fn.name})
}

// commandSwitch records the commands of a program that switches on its first argument.
func (w *goWalk) commandSwitch(stmt *ast.SwitchStmt, fn *goFn) {
	if !w.main || stmt.Tag == nil || !isArgument(stmt.Tag) || stmt.Body == nil {
		return
	}
	for _, clause := range stmt.Body.List {
		caseClause, ok := clause.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, expr := range caseClause.List {
			if text, ok := w.text(expr); ok && goProgramName.MatchString(text) {
				w.command(text, expr.Pos(), fn)
			}
		}
	}
}

// composite reads a composite literal: the wrapper of one arm of a oneof, a web server and a
// command of a command-line library.
func (w *goWalk) composite(lit *ast.CompositeLit, fn *goFn) {
	if lit.Type == nil {
		return
	}
	if name, arm, ok := wrapperName(lit.Type); ok && len(lit.Elts) == 1 {
		if pair, ok := lit.Elts[0].(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok && key.Name == arm {
				w.remoteCall(RemoteCall{Kind: KindMessage, Address: name, Line: w.line(lit.Pos()), Symbol: fn.name, Keys: w.messageKeys(lit.Type, name)})
			}
		}
		return
	}
	selector, ok := lit.Type.(*ast.SelectorExpr)
	if !ok {
		return
	}
	spelled, pkg := w.isPackage(selector.X)
	if !pkg {
		return
	}
	switch {
	case spelled == "net/http" && selector.Sel.Name == "Server":
		w.entry("server", lit.Pos(), fn)
	case strings.HasSuffix(spelled, "/cobra") && selector.Sel.Name == "Command":
		for _, element := range lit.Elts {
			pair, ok := element.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := pair.Key.(*ast.Ident); ok && key.Name == "Use" {
				if text, ok := w.text(pair.Value); ok {
					if fields := strings.Fields(text); len(fields) > 0 && goProgramName.MatchString(fields[0]) {
						w.command(fields[0], pair.Pos(), fn)
					}
				}
			}
		}
	}
}

func (w *goWalk) entry(kind string, pos token.Pos, fn *goFn) {
	key := kind + " " + fn.name
	if w.seenEntry[key] || w.test {
		return
	}
	w.seenEntry[key] = true
	w.facts.Entries = append(w.facts.Entries, Entry{Kind: kind, Line: w.line(pos), Symbol: fn.name})
}

// call reads one call. It returns false when it read the call's arguments itself.
func (w *goWalk) call(call *ast.CallExpr, fn *goFn, prefixes map[string]string) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return true
	}
	name := selector.Sel.Name
	spelled, pkg := w.isPackage(selector.X)
	receiver := exprName(selector.X)
	line := w.line(call.Pos())

	// A remote call of Connect carries its request in connect.NewRequest.
	if !pkg {
		for _, argument := range call.Args {
			inner, ok := argument.(*ast.CallExpr)
			if !ok {
				continue
			}
			innerSelector, ok := inner.Fun.(*ast.SelectorExpr)
			if !ok || innerSelector.Sel.Name != "NewRequest" || len(inner.Args) != 1 {
				continue
			}
			innerPath, innerPkg := w.isPackage(innerSelector.X)
			if !innerPkg || !strings.HasSuffix(innerPath, "/connect") && !strings.HasSuffix(innerPath, "/connect-go") {
				continue
			}
			keys := []string{}
			request := inner.Args[0]
			if unary, ok := request.(*ast.UnaryExpr); ok && unary.Op == token.AND {
				request = unary.X
			}
			if lit, ok := request.(*ast.CompositeLit); ok && lit.Type != nil {
				if input := goTypeName(lit.Type); input != "" {
					keys = append(keys, RPCInputKey(input))
				}
			}
			keys = append(keys, RPCMethodKey(name), RPCStemKey(receiver, name))
			w.remoteCall(RemoteCall{Kind: KindRPC, Address: name, Line: line, Symbol: fn.name, Keys: keys})
			break
		}
	}

	switch {
	case pkg && spelled == "os/exec" && (name == "Command" || name == "CommandContext" || name == "LookPath"):
		at := 0
		if name == "CommandContext" {
			at = 1
		}
		if len(call.Args) > at {
			if program, ok := w.text(call.Args[at]); ok {
				program = path.Base(strings.ReplaceAll(program, "\\", "/"))
				if goProgramName.MatchString(program) && len(w.facts.Externals) < 200 && !w.seenHost["program "+program+"\x00"+fn.name] {
					w.seenHost["program "+program+"\x00"+fn.name] = true
					w.facts.Externals = append(w.facts.Externals, ExternalUse{Kind: "program", Name: program, Line: line, Symbol: fn.name})
				}
			}
		}
	case pkg && spelled == "net/http" && (name == "ListenAndServe" || name == "ListenAndServeTLS" || name == "Serve" || name == "ServeTLS"):
		w.entry("server", call.Pos(), fn)
	case !pkg && (name == "ListenAndServe" || name == "ListenAndServeTLS"):
		w.entry("server", call.Pos(), fn)
	case pkg && strings.HasSuffix(spelled, "/grpc") && name == "NewServer":
		w.entry("server", call.Pos(), fn)
	case pkg && spelled == "flag" && name == "NewFlagSet" && len(call.Args) >= 1 && w.main:
		if text, ok := w.text(call.Args[0]); ok && goProgramName.MatchString(text) {
			w.command(text, call.Pos(), fn)
		}
	case pkg && spelled == "net/http" && (name == "NewRequest" || name == "NewRequestWithContext"):
		at := 0
		if name == "NewRequestWithContext" {
			at = 1
		}
		if len(call.Args) > at+1 {
			w.webCall(w.methodText(call.Args[at]), call.Args[at+1], line, fn)
		}
	case pkg && spelled == "net/http" && (name == "Get" || name == "Post" || name == "Head" || name == "PostForm"):
		if len(call.Args) >= 1 {
			w.webCall(strings.ToUpper(strings.TrimSuffix(name, "Form")), call.Args[0], line, fn)
		}
	case pkg && spelled == "os" && !w.test:
		w.fileStore(name, call, line, fn)
	case !pkg && (name == "Bucket" || name == "CreateBucket" || name == "CreateBucketIfNotExists" || name == "DeleteBucket") && len(call.Args) == 1:
		if text, ok := w.byteText(call.Args[0]); ok && goSubject.MatchString(text) {
			w.store(StoreUse{Kind: "bucket", Name: text, Line: line, Symbol: fn.name, Write: name != "Bucket"})
		}
	case !pkg && (name == "Publish" || name == "Subscribe" || name == "QueueSubscribe") && len(call.Args) >= 2:
		if text, ok := w.text(call.Args[0]); ok && goSubject.MatchString(text) && strings.ContainsAny(text, "._-") {
			w.store(StoreUse{Kind: "topic", Name: text, Line: line, Symbol: fn.name, Write: name == "Publish"})
		}
	}

	// The registrations of web addresses.
	switch {
	case name == "Handle" || name == "HandleFunc":
		if len(call.Args) >= 2 {
			if pattern, ok := w.text(call.Args[0]); ok {
				if match := goMuxPattern.FindStringSubmatch(pattern); match != nil {
					method := match[1]
					if method == "" {
						method = w.methodOf[call]
					}
					w.webEndpoint(method, prefixes[receiver]+match[3], call.Args[1], line, fn)
				}
			}
		}
	case name == "Methods":
		if inner, ok := selector.X.(*ast.CallExpr); ok && len(call.Args) >= 1 {
			w.methodOf[inner] = w.methodText(call.Args[0])
		}
	case goHTTPVerbs[name] != "" && !pkg:
		if len(call.Args) >= 2 {
			if pattern, ok := w.text(call.Args[0]); ok && strings.HasPrefix(pattern, "/") {
				if _, literal := call.Args[1].(*ast.BasicLit); !literal {
					w.webEndpoint(goHTTPVerbs[name], prefixes[receiver]+pattern, call.Args[len(call.Args)-1], line, fn)
					return true
				}
			}
		}
		if len(call.Args) >= 1 && (name == "Get" || name == "Post" || name == "Head" || name == "Put" || name == "Delete" || name == "Patch") {
			if text := w.addressText(call.Args[0]); looksLikeAddress(text) {
				w.webCall(goHTTPVerbs[name], call.Args[0], line, fn)
			}
		}
	case (name == "Method" || name == "MethodFunc") && len(call.Args) >= 3:
		if pattern, ok := w.text(call.Args[1]); ok && strings.HasPrefix(pattern, "/") {
			w.webEndpoint(w.methodText(call.Args[0]), prefixes[receiver]+pattern, call.Args[2], line, fn)
		}
	case (name == "Route" || name == "Group") && !pkg:
		prefix, rest := "", call.Args
		if len(rest) >= 1 {
			if text, ok := w.text(rest[0]); ok && strings.HasPrefix(text, "/") {
				prefix, rest = strings.TrimSuffix(text, "/"), rest[1:]
			}
		}
		if len(rest) != 1 || name == "Route" && prefix == "" {
			return true
		}
		if literal, ok := rest[0].(*ast.FuncLit); ok {
			inner := map[string]string{}
			for key, value := range prefixes {
				inner[key] = value
			}
			if literal.Type.Params != nil && len(literal.Type.Params.List) == 1 && len(literal.Type.Params.List[0].Names) == 1 {
				inner[literal.Type.Params.List[0].Names[0].Name] = prefixes[receiver] + prefix
			}
			w.body(literal.Body, fn, inner)
			return false
		}
		if prefix != "" {
			if mounted := handlerName(rest[0], ""); mounted != "" {
				w.facts.Mounts = append(w.facts.Mounts, Mount{Name: mounted, Prefix: prefixes[receiver] + prefix, Line: line, Import: w.importOf(rest[0]), On: fn.name})
			}
		}
	case name == "Mount" && !pkg && len(call.Args) == 2:
		if prefix, ok := w.text(call.Args[0]); ok && strings.HasPrefix(prefix, "/") {
			if mounted := handlerName(call.Args[1], ""); mounted != "" && len(w.facts.Mounts) < 200 {
				w.facts.Mounts = append(w.facts.Mounts, Mount{Name: mounted, Prefix: prefixes[receiver] + strings.TrimSuffix(prefix, "/"), Line: line, Import: w.importOf(call.Args[1]), On: fn.name})
			}
		}
	}
	return true
}

// importOf returns the index of the import that an expression names its value through, or -1.
func (w *goWalk) importOf(expr ast.Expr) int {
	found := -1
	ast.Inspect(expr, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok && found < 0 {
			if ident, ok := selector.X.(*ast.Ident); ok && ident.Obj == nil {
				if index, ok := w.imports[ident.Name]; ok {
					found = index
				}
			}
		}
		return found < 0
	})
	return found
}

// methodText reads the method of a web request: a text, or a constant such as http.MethodPost.
func (w *goWalk) methodText(expr ast.Expr) string {
	if text, ok := w.text(expr); ok {
		return strings.ToUpper(text)
	}
	if selector, ok := expr.(*ast.SelectorExpr); ok && strings.HasPrefix(selector.Sel.Name, "Method") {
		return strings.ToUpper(strings.TrimPrefix(selector.Sel.Name, "Method"))
	}
	return ""
}

// webEndpoint records one web address that the file answers. The address is registered inside
// the function, so a place that mounts the function under a prefix moves it.
func (w *goWalk) webEndpoint(method, address string, handler ast.Expr, line int, fn *goFn) {
	if address == "" || len(address) > 300 {
		return
	}
	w.endpoint(Endpoint{Kind: KindHTTP, Method: method, Address: address, Line: line, Symbol: handlerName(handler, fn.name), Mount: fn.name})
}

// looksLikeAddress reports whether a text with holes is a web address and not a key or a name.
func looksLikeAddress(text string) bool {
	if strings.HasPrefix(text, "http://") || strings.HasPrefix(text, "https://") {
		return true
	}
	for _, start := range []string{"{}/", "%s/", "%v/"} {
		if strings.HasPrefix(text, start) && len(text) > len(start) {
			return true
		}
	}
	return false
}

var (
	goAddressHole = regexp.MustCompile(`^(\{\}|%[svdq])`)
	secretSegment = regexp.MustCompile(`^[A-Za-z0-9_-]{24,}$|^[0-9a-fA-F]{16,}$`)
)

// maskAddress replaces each part of a path that looks like a token with a hole, so that no secret
// of a web address reaches the scan.
func maskAddress(address string) string {
	parts := strings.Split(address, "/")
	for i, part := range parts {
		if secretSegment.MatchString(part) && strings.ContainsAny(part, "0123456789") {
			parts[i] = ":x"
		}
	}
	return strings.Join(parts, "/")
}

// webCall records one request that the file sends to a web address.
func (w *goWalk) webCall(method string, target ast.Expr, line int, fn *goFn) {
	text := w.addressText(target)
	if text == "" || text == "{}" || len(text) > 400 {
		return
	}
	host := ""
	if _, rest, ok := strings.Cut(text, "://"); ok {
		authority, _, _ := strings.Cut(rest, "/")
		if !strings.ContainsAny(authority, "{}%") {
			host = ExternalHost(strings.ReplaceAll(text, "{}", "x"))
		}
	}
	address := text
	if !strings.Contains(text, "://") {
		address = goAddressHole.ReplaceAllString(text, "")
	}
	address = maskAddress(NormalAddress(strings.ReplaceAll(address, "{}", "{x}")))
	if address == "/" && host == "" {
		return
	}
	w.remoteCall(RemoteCall{Kind: KindHTTP, Method: method, Address: address, Line: line, Symbol: fn.name, Host: host})
}

// fileStore records a file of fixed name that the code reads or writes through the os package.
func (w *goWalk) fileStore(name string, call *ast.CallExpr, line int, fn *goFn) {
	write := false
	switch name {
	case "WriteFile", "Create", "OpenFile", "Remove", "Rename":
		write = true
	case "ReadFile", "Open", "Stat":
	default:
		return
	}
	if len(call.Args) == 0 {
		return
	}
	target := call.Args[0]
	if join, ok := target.(*ast.CallExpr); ok && len(join.Args) > 0 {
		if selector, ok := join.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "Join" {
			target = join.Args[len(join.Args)-1]
		}
	}
	text, ok := w.text(target)
	if !ok {
		return
	}
	base := path.Base(text)
	if goStoreFile.MatchString(base) {
		w.store(StoreUse{Kind: "file", Name: base, Line: line, Symbol: fn.name, Write: write})
	}
}
