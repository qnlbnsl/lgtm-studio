package langs

import (
	"bytes"
	"path"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// scriptAnalyzer reads TypeScript, JavaScript and the script blocks of Vue and Svelte files.
type scriptAnalyzer struct{}

func (scriptAnalyzer) Languages() []string {
	return []string{
		architecture.LangTypeScript, architecture.LangTSX, architecture.LangJavaScript,
		architecture.LangJSX, architecture.LangVue, architecture.LangSvelte,
	}
}

func (scriptAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{}
	if len(content) > maxContent {
		return facts
	}
	guard(facts, func() { analyzeScript(facts, file, language, content) })
	return facts
}

func (scriptAnalyzer) Prepare(repo architecture.Repository) []architecture.PackageFact {
	return npm.Prepare(repo)
}

func (scriptAnalyzer) Resolve(repo architecture.Repository, file string, imp architecture.Import) architecture.Resolution {
	return npm.Resolve(repo, file, imp)
}

// The kinds of a name that an import binds.
const (
	bindNamed uint8 = iota + 1
	bindDefault
	bindNamespace
)

type jsBinding struct {
	imp  int32
	kind uint8
	orig string
}

// jsSym is a definition with the range of its tokens.
type jsSym struct {
	architecture.Symbol
	start, end int32
	keep       bool
	fn         bool
	hasJSX     bool
}

// routeFrame is an open element of a route table whose children are routes below its address.
type routeFrame struct {
	depth  int
	prefix string
}

type jsScan struct {
	src   []byte
	file  string
	lang  string
	toks  []tok
	match []int32
	lines lineIndex
	docs  map[int32]span
	f     factSet
	// closes holds the places of the closing tags of elements, as the lexer counted them.
	closes []int32
	// depth is the number of elements that are open at the current token, and routes holds the
	// open elements that declare a route with the address that their children continue.
	depth  int
	routes []routeFrame
	// opening is the route element whose tag is being read: its depth field holds the token that
	// ends the tag.
	opening routeFrame

	syms        []jsSym
	exported    map[string]bool
	defaultName string
	// verbExports are the methods of web requests that the file exports under their own names
	// without a definition of that name: a renamed export, an export from another module, or a
	// name of a destructuring. Each has the line and the name of the value that answers.
	verbExports map[string]jsVerbExport
	locals      map[string]jsBinding
	consts      map[string]string
	importSpans []span
	// prologue is the index of the first token after the leading imports.
	prologue  int
	testCalls bool
	isTest    bool
	single    bool // a Vue or Svelte file, which is one component

	// What the calls of the file showed about its variables.
	apps    map[string]bool
	routers map[string]string
	// routerScope is the outermost definition that creates each router, and returnedBy the
	// definition that creates and returns a router, such as a factory of routes.
	routerScope map[string]string
	returnedBy  map[string]string
	httpClients map[string]string
	rpcClients  map[string]string
	queues      map[string]string
	jsxUsed     map[string]bool
	libs        map[string]bool
	cpImport    int

	// The state of the pass over every token.
	stack      []int
	nextSym    int
	braces     []int32
	routeStack []jsRoute

	// The routes that no call of a router declares: the controllers of NestJS, the entries of
	// tables of routes that count only together, and the applications that Firebase serves.
	nestCtrls []nestController
	keyed     []architecture.Endpoint
	tables    []tableRoute
	served    map[string]bool
	// callableHelpers are the functions of the file that call a callable function of Firebase by a
	// name that they take.
	callableHelpers map[string]bool
}

type jsRoute struct {
	open int32
	full string
}

func analyzeScript(facts *architecture.FileFacts, file, language string, content []byte) {
	s := &jsScan{
		file: file, lang: language, f: newFactSet(facts),
		exported: map[string]bool{}, locals: map[string]jsBinding{}, consts: map[string]string{},
		apps: map[string]bool{}, routers: map[string]string{}, routerScope: map[string]string{}, returnedBy: map[string]string{}, httpClients: map[string]string{},
		rpcClients: map[string]string{}, queues: map[string]string{}, jsxUsed: map[string]bool{},
		libs: map[string]bool{}, cpImport: -1,
	}
	lower := strings.ToLower(file)
	jsx := language == architecture.LangTSX || language == architecture.LangJSX ||
		language == architecture.LangJavaScript && !strings.HasSuffix(lower, ".mjs") && !strings.HasSuffix(lower, ".cjs")
	ts := language == architecture.LangTypeScript || language == architecture.LangTSX
	if language == architecture.LangVue || language == architecture.LangSvelte {
		if doc := leadingMarkupComment(content); doc != "" {
			facts.Doc = doc
		}
		content = scriptBlocks(content)
		jsx, ts, s.single = false, true, true
	}
	s.src = content
	s.lines = newLineIndex(content)
	lx := lexScript(content, jsx, ts)
	s.toks, s.docs, s.closes = lx.toks, lx.docs, lx.closes
	s.match = matchBrackets(s.toks)
	s.isTest = testPath(file)
	pathHints(&s.f, file)

	if s.single {
		name := componentName(file)
		s.syms = append(s.syms, jsSym{
			Symbol: architecture.Symbol{Name: name, Kind: "component", Line: 1, Exported: true},
			start:  0, end: int32(len(s.toks)), keep: true,
		})
	}
	s.declarations()
	s.settleSymbols()
	s.fileDoc(lx)
	s.servedApps()
	s.walk()
	s.finish(lx)
}

// leadingMarkupComment returns the first sentence of a comment of HTML (HyperText Markup Language) at the top of a file.
func leadingMarkupComment(content []byte) string {
	trimmed := bytes.TrimLeft(content, " \t\r\n")
	if !bytes.HasPrefix(trimmed, []byte("<!--")) {
		return ""
	}
	end := bytes.Index(trimmed, []byte("-->"))
	if end < 0 || end > 4096 {
		return ""
	}
	return docSentence(string(trimmed[:end+3]))
}

// scriptBlocks returns the content with everything outside its script blocks made blank. The
// lines keep their numbers.
func scriptBlocks(content []byte) []byte {
	out := make([]byte, len(content))
	for i, c := range content {
		if c == '\n' {
			out[i] = '\n'
		} else {
			out[i] = ' '
		}
	}
	for at := 0; at < len(content); {
		open := bytes.Index(content[at:], []byte("<script"))
		if open < 0 {
			break
		}
		open += at
		after := open + len("<script")
		if after >= len(content) || !(isSpace(content[after]) || content[after] == '>') {
			at = after
			continue
		}
		tagEnd := bytes.IndexByte(content[after:], '>')
		if tagEnd < 0 {
			break
		}
		body := after + tagEnd + 1
		closing := bytes.Index(content[body:], []byte("</script"))
		if closing < 0 {
			copy(out[body:], content[body:])
			break
		}
		copy(out[body:body+closing], content[body:body+closing])
		at = body + closing + len("</script")
	}
	return out
}

// componentName makes the name of the component of a Vue or Svelte file from its path.
func componentName(file string) string {
	base := path.Base(file)
	base = strings.TrimSuffix(base, path.Ext(base))
	if strings.HasPrefix(base, "+") || base == "index" || base == "Index" {
		if folder := path.Base(path.Dir(file)); folder != "." && folder != "/" {
			base = folder + "-" + strings.TrimPrefix(base, "+")
		}
	}
	var out []byte
	upper := true
	for i := 0; i < len(base); i++ {
		c := base[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			upper = true
			continue
		}
		if upper && c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		upper = false
		out = append(out, c)
	}
	if len(out) == 0 {
		return "Component"
	}
	return string(out)
}

// ---- token helpers ---------------------------------------------------------------------

func (s *jsScan) kind(i int) uint8 {
	if i < 0 || i >= len(s.toks) {
		return 0
	}
	return s.toks[i].kind
}

// p returns the ch of a punctuation, or zero for any other token.
func (s *jsScan) p(i int) byte {
	if i < 0 || i >= len(s.toks) || s.toks[i].kind != tkPunct {
		return 0
	}
	return s.toks[i].ch
}

// raw returns the bytes of a token.
func (s *jsScan) raw(i int) []byte {
	if i < 0 || i >= len(s.toks) {
		return nil
	}
	return s.src[s.toks[i].start:s.toks[i].end]
}

// word returns the bytes of an identifier, or nothing for any other token.
func (s *jsScan) word(i int) []byte {
	if s.kind(i) != tkIdent {
		return nil
	}
	return s.src[s.toks[i].start:s.toks[i].end]
}

func (s *jsScan) is(i int, word string) bool {
	return s.kind(i) == tkIdent && string(s.word(i)) == word
}

func (s *jsScan) text(i int) string {
	raw := s.raw(i)
	if len(raw) > maxName {
		raw = raw[:maxName]
	}
	return string(raw)
}

func (s *jsScan) line(i int) int {
	if i < 0 || i >= len(s.toks) {
		return 1
	}
	return s.lines.line(int(s.toks[i].start))
}

func (s *jsScan) endLine(i int) int {
	if i < 0 || i >= len(s.toks) {
		return 0
	}
	end := int(s.toks[i].end) - 1
	if end < int(s.toks[i].start) {
		end = int(s.toks[i].start)
	}
	return s.lines.line(end)
}

// skip returns the index after a token. It jumps over a bracketed group and over the variable
// parts of a template literal.
func (s *jsScan) skip(i int) int {
	if i < 0 || i >= len(s.toks) {
		return i + 1
	}
	t := s.toks[i]
	switch t.kind {
	case tkPunct:
		if m := int(s.match[i]); m > i {
			return m + 1
		}
	case tkTemplate:
		j := i + 1
		for j < len(s.toks) && s.toks[j].start < t.end {
			if m := int(s.match[j]); m > j {
				j = m + 1
			} else {
				j++
			}
		}
		return j
	}
	return i + 1
}

// maxLiteral is the longest string literal whose text is read.
const maxLiteral = 70000

// str returns the text of a string literal or of a template literal. A variable part of a
// template literal is written as "${}", or as the value of the constant that it names.
func (s *jsScan) str(i int) (string, bool) {
	if i < 0 || i >= len(s.toks) {
		return "", false
	}
	t := s.toks[i]
	if t.end-t.start > maxLiteral {
		return "", false
	}
	switch t.kind {
	case tkString:
		return unquoteScript(s.src[t.start:t.end]), true
	case tkTemplate:
		var out []byte
		at := int(t.start) + 1
		end := int(t.end)
		if end > at && s.src[end-1] == '`' {
			end--
		}
		for j := i + 1; j < len(s.toks) && int(s.toks[j].start) < end; {
			hole := s.toks[j]
			if int(hole.start)-1 > at {
				out = append(out, s.src[at:hole.start-1]...)
			}
			m := int(s.match[j])
			if m <= j {
				at = end
				break
			}
			if value, ok := s.consts[string(s.word(j+1))]; ok && m == j+2 {
				out = append(out, value...)
			} else {
				out = append(out, "${}"...)
			}
			at = int(s.toks[m].end)
			j = m + 1
		}
		if at < end {
			out = append(out, s.src[at:end]...)
		}
		return string(out), true
	}
	return "", false
}

// unquoteScript returns the text of a string literal with its quotes.
func unquoteScript(raw []byte) string {
	if len(raw) < 2 {
		return ""
	}
	quote := raw[0]
	raw = raw[1:]
	if raw[len(raw)-1] == quote {
		raw = raw[:len(raw)-1]
	}
	if bytes.IndexByte(raw, '\\') < 0 {
		return string(raw)
	}
	out := make([]byte, 0, len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c != '\\' || i+1 >= len(raw) {
			out = append(out, c)
			continue
		}
		i++
		switch raw[i] {
		case 'n':
			out = append(out, '\n')
		case 't':
			out = append(out, '\t')
		case 'r':
			out = append(out, '\r')
		case '\n':
		default:
			out = append(out, raw[i])
		}
	}
	return string(out)
}

// ---- declarations ----------------------------------------------------------------------

// jsContinueWords are words that continue the statement before them.
var jsContinueWords = map[string]bool{
	"as": true, "satisfies": true, "instanceof": true, "in": true, "of": true, "extends": true,
	"implements": true, "from": true, "else": true, "catch": true, "finally": true,
}

// jsPrefixWords are words that the next line continues.
var jsPrefixWords = map[string]bool{
	"return": true, "typeof": true, "new": true, "extends": true, "implements": true, "as": true, "in": true,
	"of": true, "instanceof": true, "export": true, "default": true, "import": true, "from": true, "const": true,
	"let": true, "var": true, "function": true, "class": true, "async": true, "await": true, "yield": true,
	"declare": true, "abstract": true, "type": true, "interface": true, "enum": true, "satisfies": true,
	"keyof": true, "readonly": true, "static": true, "is": true, "throw": true, "delete": true, "void": true,
	"case": true, "else": true, "public": true, "private": true, "protected": true, "namespace": true,
}

// statementStart reports whether the token at i starts a statement, given the token before it.
func (s *jsScan) statementStart(prev, i int) bool {
	if prev < 0 {
		return true
	}
	cur := s.toks[i]
	switch {
	case cur.kind == tkIdent:
		if jsContinueWords[string(s.src[cur.start:cur.end])] {
			return false
		}
	case cur.kind == tkPunct && cur.ch == '@':
	default:
		return false
	}
	before := s.toks[prev]
	if before.kind == tkPunct && (before.ch == ';' || before.ch == '}') {
		return true
	}
	if bytes.IndexByte(s.src[before.end:cur.start], '\n') < 0 {
		return false
	}
	switch before.kind {
	case tkPunct:
		return before.ch == ')' || before.ch == ']'
	case tkIdent:
		return !jsPrefixWords[string(s.src[before.start:before.end])]
	}
	return true
}

// declarations reads the statements of the top level: the imports, the exports and the definitions.
func (s *jsScan) declarations() {
	n := len(s.toks)
	open, prev := -1, -1
	prologue := true
	for i := 0; i < n; {
		t := s.toks[i]
		start := s.statementStart(prev, i)
		if open >= 0 {
			switch {
			case t.kind == tkPunct && t.ch == ';':
				s.syms[open].end = int32(i)
				open = -1
			case start:
				s.syms[open].end = int32(prev)
				open = -1
			}
		}
		next := -1
		if start {
			imports := len(s.f.Imports)
			var opened int
			next, opened = s.statement(i)
			if opened >= 0 {
				open = opened
			}
			if prologue && len(s.f.Imports) == imports && !(t.kind == tkString && i == 0) {
				prologue = false
				s.prologue = i
			}
		} else if prologue && !(t.kind == tkPunct && t.ch == ';') && !(t.kind == tkString && prev < 0) {
			prologue = false
			s.prologue = i
		}
		if next <= i {
			next = s.skip(i)
		}
		prev = next - 1
		i = next
	}
	if open >= 0 {
		s.syms[open].end = int32(n - 1)
	}
	if prologue {
		s.prologue = n
	}
}

// statement reads the statement that starts at i. It returns the index after what it read, or -1,
// and the index of a definition whose end is the end of the statement, or -1.
func (s *jsScan) statement(i int) (next, open int) {
	first := i
	for s.p(i) == '@' {
		i++
		for s.kind(i) == tkIdent {
			i++
			if s.p(i) != '.' {
				break
			}
			i++
		}
		if s.p(i) == '(' {
			i = s.skip(i)
		}
	}
	switch string(s.word(i)) {
	case "":
		return -1, -1
	case "import":
		return s.importStatement(i), -1
	case "export":
		return s.exportStatement(i, first)
	case "module", "exports":
		if next, open = s.commonExport(i, first); next > 0 {
			return next, open
		}
	case "describe", "it", "test", "suite":
		if c := s.p(i + 1); c == '(' || c == '.' {
			s.testCalls = true
		}
		return -1, -1
	}
	return s.declaration(i, first, false, false)
}

func (s *jsScan) addSym(name, kind string, first, end int, exported, keep, fn bool) int {
	if len(s.syms) >= 4*architecture.MaxSymbols {
		return -1
	}
	sym := jsSym{
		Symbol: architecture.Symbol{Name: name, Kind: kind, Line: s.line(first), Exported: exported},
		start:  int32(first), end: int32(end), keep: keep, fn: fn,
	}
	if doc, ok := s.docs[int32(first)]; ok {
		sym.Doc = docSentence(string(s.src[doc.start:doc.end]))
	}
	s.syms = append(s.syms, sym)
	return len(s.syms) - 1
}

// declaration reads a definition whose keyword is at i. The token at first starts the statement.
func (s *jsScan) declaration(i, first int, exported, isDefault bool) (next, open int) {
	n := len(s.toks)
	for s.is(i, "declare") || s.is(i, "abstract") || s.is(i, "async") {
		i++
	}
	switch string(s.word(i)) {
	case "function":
		j := i + 1
		if s.p(j) == '*' {
			j++
		}
		name := "default"
		if s.kind(j) == tkIdent {
			name = s.text(j)
			j++
		} else if !isDefault {
			return -1, -1
		}
		for steps := 0; j < n && steps < 64 && s.p(j) != '(' && s.p(j) != ';' && s.p(j) != '{'; steps++ {
			j++
		}
		if s.p(j) != '(' || s.match[j] < 0 {
			return -1, -1
		}
		_, end := s.findBody(int(s.match[j]) + 1)
		s.addSym(name, "function", first, end, exported, true, true)
		if isDefault {
			s.defaultName = name
		}
		return end + 1, -1
	case "class":
		j := i + 1
		name := "default"
		if s.kind(j) == tkIdent && !s.is(j, "extends") && !s.is(j, "implements") {
			name = s.text(j)
			j++
		} else if !isDefault {
			return -1, -1
		}
		body, end := s.findBody(j)
		s.addSym(name, "class", first, end, exported, true, false)
		if isDefault {
			s.defaultName = name
		}
		if body >= 0 {
			s.classMembers(body, end, name, exported)
		}
		return end + 1, -1
	case "interface":
		if s.kind(i+1) != tkIdent || s.kind(i+2) == 0 {
			return -1, -1
		}
		if c := s.p(i + 2); c != '{' && c != '<' && !s.is(i+2, "extends") {
			return -1, -1
		}
		_, end := s.findBody(i + 2)
		s.addSym(s.text(i+1), "interface", first, end, exported, true, false)
		return end + 1, -1
	case "enum":
		return s.enum(i, first, exported), -1
	case "namespace", "module", "global":
		j := i + 1
		for steps := 0; steps < 8 && (s.kind(j) == tkIdent || s.kind(j) == tkString || s.p(j) == '.'); steps++ {
			j++
		}
		if s.p(j) == '{' && j > i {
			return s.skip(j), -1
		}
		return -1, -1
	case "type":
		if s.kind(i+1) != tkIdent || s.p(i+2) != '=' && s.p(i+2) != '<' {
			return -1, -1
		}
		return i + 3, s.addSym(s.text(i+1), "type", first, i+2, exported, true, false)
	case "const", "let", "var":
		if s.is(i+1, "enum") {
			return s.enum(i+1, first, exported), -1
		}
		j := i + 1
		if c := s.p(j); c == '{' || c == '[' {
			return s.skip(j), -1
		}
		if s.kind(j) != tkIdent {
			return -1, -1
		}
		name := s.text(j)
		eq := -1
		for k, steps := j+1, 0; k < n && steps < 64; steps++ {
			c := s.p(k)
			if c == '=' {
				eq = k
				break
			}
			if c == ';' || c == ')' || c == '}' || c == ']' {
				break
			}
			k = s.skip(k)
		}
		kind := "constant"
		if !s.is(i, "const") {
			kind = "variable"
		}
		fn := false
		if eq >= 0 {
			fn = s.funcLike(eq+1, 0)
			if !fn && len(s.consts) < 400 {
				if k := s.kind(eq + 1); (k == tkString || k == tkTemplate) && s.toks[eq+1].end-s.toks[eq+1].start <= 512 {
					if after := s.skip(eq + 1); after >= n || s.p(after) == ';' || s.statementStart(after-1, after) {
						if value, ok := s.str(eq + 1); ok {
							s.consts[name] = value
						}
					}
				}
			}
		}
		if fn {
			kind = "function"
		}
		at := j + 1
		if eq >= 0 {
			at = eq + 1
		}
		return at, s.addSym(name, kind, first, at-1, exported, exported || fn, fn)
	}
	return -1, -1
}

func (s *jsScan) enum(i, first int, exported bool) int {
	if s.kind(i+1) != tkIdent || s.p(i+2) != '{' || s.match[i+2] < 0 {
		return -1
	}
	end := int(s.match[i+2])
	s.addSym(s.text(i+1), "type", first, end, exported, true, false)
	return end + 1
}

// jsWrappers are functions that take a function and return a function of the same meaning.
var jsWrappers = map[string]bool{
	"memo": true, "forwardRef": true, "observer": true, "lazy": true, "debounce": true, "throttle": true,
	"cache": true, "asyncHandler": true, "catchAsync": true, "defineEventHandler": true, "eventHandler": true,
	"useCallback": true, "component$": true, "createServerFn": true, "withRouter": true,
}

// funcLike reports whether the expression at i is a function.
func (s *jsScan) funcLike(i, depth int) bool {
	n := len(s.toks)
	if s.is(i, "async") {
		i++
	}
	switch {
	case s.is(i, "function"):
		return true
	case s.p(i) == '<':
		for steps := 0; i < n && steps < 32 && s.p(i) != '(' && s.p(i) != ';'; steps++ {
			i++
		}
		if s.p(i) != '(' {
			return false
		}
		fallthrough
	case s.p(i) == '(':
		m := int(s.match[i])
		if m < 0 {
			return false
		}
		if s.p(m+1) == chArrow {
			return true
		}
		if s.p(m+1) != ':' {
			return false
		}
		for k, steps := m+2, 0; k < n && steps < 48; steps++ {
			switch s.p(k) {
			case chArrow:
				return true
			case ';', ',', ')', '}', ']':
				return false
			}
			k = s.skip(k)
		}
	case s.kind(i) == tkIdent:
		if s.p(i+1) == chArrow {
			return true
		}
		if depth >= 2 {
			return false
		}
		k := i
		for steps := 0; steps < 4 && s.p(k+1) == '.' && s.kind(k+2) == tkIdent; steps++ {
			k += 2
		}
		if !jsWrappers[string(s.word(k))] {
			return false
		}
		k++
		if s.p(k) == '<' {
			for steps := 0; k < n && steps < 24 && s.p(k) != '(' && s.p(k) != ';'; steps++ {
				k++
			}
		}
		if s.p(k) == '(' {
			return s.funcLike(k+1, depth+1)
		}
	}
	return false
}

// typeBrace reports whether the brace at j opens a type and not a body.
func (s *jsScan) typeBrace(j int) bool {
	if j == 0 {
		return false
	}
	before := s.toks[j-1]
	switch before.kind {
	case tkPunct:
		switch before.ch {
		case ':', '|', '&', '<', ',', '(', chArrow, '=', '[', '?':
			return true
		}
	case tkIdent:
		switch string(s.src[before.start:before.end]) {
		case "is", "extends", "keyof", "typeof", "infer", "readonly", "asserts", "in":
			return true
		}
	}
	return false
}

// jsDeclWords start a definition.
var jsDeclWords = map[string]bool{
	"import": true, "export": true, "function": true, "class": true, "interface": true, "type": true,
	"enum": true, "const": true, "let": true, "var": true, "declare": true, "abstract": true, "async": true,
}

// findBody looks from j for the body of a function, a class or an interface. It returns the
// opening brace, or -1, and the last token of the definition.
func (s *jsScan) findBody(j int) (body, end int) {
	n := len(s.toks)
	from := j
	last := j - 1
	for steps := 0; j < n && steps < 256; steps++ {
		t := s.toks[j]
		switch {
		case t.kind == tkPunct:
			switch t.ch {
			case ';':
				return -1, j
			case '{':
				m := int(s.match[j])
				if m < 0 {
					return -1, last
				}
				if j > from && s.typeBrace(j) || j == from && s.p(j-1) == ':' {
					last = m
					j = m + 1
					continue
				}
				return j, m
			case '}', ')', ']', '=':
				return -1, last
			}
		case t.kind == tkIdent && j > from && jsDeclWords[string(s.src[t.start:t.end])] && s.statementStart(j-1, j):
			return -1, last
		}
		next := s.skip(j)
		last = next - 1
		j = next
	}
	if last >= n {
		last = n - 1
	}
	return -1, last
}

// jsModifiers are the words before the name of a member of a class.
var jsModifiers = map[string]bool{
	"public": true, "private": true, "protected": true, "static": true, "readonly": true, "async": true,
	"abstract": true, "override": true, "get": true, "set": true, "declare": true, "accessor": true,
}

// classMembers reads the methods of a class whose body is between open and end.
func (s *jsScan) classMembers(open, end int, class string, exported bool) {
	first := -1
	private := false
	for k := open + 1; k < end; {
		t := s.toks[k]
		if first < 0 {
			first = k
			private = false
		}
		switch {
		case t.kind == tkPunct && t.ch == '@':
			k++
			for s.kind(k) == tkIdent {
				k++
				if s.p(k) != '.' {
					break
				}
				k++
			}
			if s.p(k) == '(' {
				k = s.skip(k)
			}
			continue
		case t.kind == tkPunct && t.ch == ';':
			first = -1
			k++
			continue
		case t.kind == tkPunct && t.ch == '#':
			private = true
			k++
			continue
		case t.kind == tkIdent:
			word := string(s.src[t.start:t.end])
			after := s.p(k + 1)
			if jsModifiers[word] && after != '(' && after != '=' && after != ':' && after != ';' && after != '?' && after != '!' && after != '<' {
				if word == "private" || word == "protected" {
					private = true
				}
				k++
				continue
			}
			if !s.memberPosition(k) {
				break
			}
			paren := k + 1
			if after == '<' {
				for steps := 0; paren < end && steps < 32 && s.p(paren) != '(' && s.p(paren) != ';' && s.p(paren) != '='; steps++ {
					paren++
				}
			}
			var bodyEnd int
			switch {
			case s.p(paren) == '(' && s.match[paren] > 0:
				body, last := s.findBody(int(s.match[paren]) + 1)
				if body < 0 {
					k = last + 1
					first = -1
					continue
				}
				bodyEnd = last
			case after == '=' && s.funcLike(k+2, 0):
				bodyEnd = s.memberEnd(k+2, end)
			default:
				bodyEnd = -1
			}
			if bodyEnd >= 0 {
				if at := s.addSym(s.text(k), "method", first, bodyEnd, exported && !private && t.end-t.start > 0 && s.src[t.start] != '_', true, true); at >= 0 {
					s.syms[at].Receiver = class
				}
				k = bodyEnd + 1
				first = -1
				continue
			}
		}
		next := s.skip(k)
		if t.kind == tkPunct && t.ch == '{' {
			first = -1
		}
		k = next
	}
}

// memberPosition reports whether the name at k can be the name of a member and not a part of an expression.
func (s *jsScan) memberPosition(k int) bool {
	before := s.toks[k-1]
	switch before.kind {
	case tkPunct:
		switch before.ch {
		case '{', '}', ';', ')', ']', '*', '#':
			return true
		}
		return false
	case tkIdent:
		switch string(s.src[before.start:before.end]) {
		case "new", "typeof", "return", "await", "in", "of", "instanceof", "extends", "as":
			return false
		}
	}
	return true
}

// memberEnd returns the last token of the member whose value starts at j.
func (s *jsScan) memberEnd(j, end int) int {
	for j < end {
		if s.p(j) == ';' {
			return j
		}
		next := s.skip(j)
		if next < end && s.statementStart(next-1, next) {
			return next - 1
		}
		if s.p(j) == '{' && s.p(j-1) == chArrow {
			return next - 1
		}
		j = next
	}
	return end - 1
}

func (s *jsScan) bind(local string, imp int, kind uint8, orig string) {
	if imp < 0 || local == "" || len(s.locals) >= 4000 {
		return
	}
	s.locals[local] = jsBinding{int32(imp), kind, orig}
}

// addImport records an import and what the file can learn from the name of its package.
func (s *jsScan) addImport(spec string, tokIndex int, alias string, names []string) int {
	if spec == "" || len(spec) > 400 || !validText(spec) || len(s.f.Imports) >= architecture.MaxImports {
		return -1
	}
	if len(names) > 200 {
		names = names[:200]
	}
	s.f.Imports = append(s.f.Imports, architecture.Import{Spec: spec, Line: s.line(tokIndex), Alias: alias, Names: names})
	at := len(s.f.Imports) - 1
	s.libs[spec] = true
	switch spec {
	case "child_process", "node:child_process", "execa":
		s.cpImport = at
	case "vitest", "jest", "@jest/globals", "mocha", "node:test", "@playwright/test", "ava", "tap", "chai",
		"@testing-library/react", "@testing-library/preact", "@testing-library/vue", "@testing-library/svelte", "bun:test":
		s.isTest = true
	case "assert", "assert/strict", "node:assert", "node:assert/strict", "tape", "uvu", "uvu/assert", "supertest", "tsd", "@angular/core/testing":
		if architecture.BareTestScript(s.file) {
			s.isTest = true
		}
	case "msw", "msw/node", "msw/browser":
		s.f.hint("mock")
	}
	return at
}

// importStatement reads a static import. It returns the index after it, or -1.
func (s *jsScan) importStatement(i int) int {
	n := len(s.toks)
	j := i + 1
	if c := s.p(j); c == '(' || c == '.' {
		return -1
	}
	if s.kind(j) == tkString {
		spec, _ := s.str(j)
		s.addImport(spec, i, "", nil)
		return s.importEnd(i, j+1)
	}
	if s.is(j, "type") && !(s.is(j+1, "from") && s.kind(j+2) == tkString) && s.p(j+1) != ',' && s.p(j+1) != '=' {
		j++
	}
	type bound struct {
		local, orig string
		kind        uint8
	}
	var bounds []bound
	alias := ""
	for steps := 0; j < n && steps < 8; steps++ {
		switch {
		case s.p(j) == '*' && s.is(j+1, "as") && s.kind(j+2) == tkIdent:
			alias = s.text(j + 2)
			bounds = append(bounds, bound{alias, "", bindNamespace})
			j += 3
		case s.p(j) == '{':
			m := int(s.match[j])
			if m < 0 {
				return -1
			}
			for k := j + 1; k < m; k++ {
				if s.is(k, "type") && (s.kind(k+1) == tkIdent || s.kind(k+1) == tkString) && !s.is(k+1, "as") {
					k++
				}
				var orig string
				switch s.kind(k) {
				case tkIdent:
					orig = s.text(k)
				case tkString:
					orig, _ = s.str(k)
				default:
					continue
				}
				local := orig
				if s.is(k+1, "as") && s.kind(k+2) == tkIdent {
					local = s.text(k + 2)
					k += 2
				}
				if len(bounds) < 400 {
					bounds = append(bounds, bound{local, orig, bindNamed})
				}
			}
			j = m + 1
		case s.kind(j) == tkIdent && !s.is(j, "from"):
			bounds = append(bounds, bound{s.text(j), "default", bindDefault})
			j++
		}
		if s.p(j) != ',' {
			break
		}
		j++
	}
	spec := ""
	switch {
	case s.is(j, "from") && s.kind(j+1) == tkString:
		spec, _ = s.str(j + 1)
		j += 2
	case s.p(j) == '=' && s.is(j+1, "require") && s.p(j+2) == '(' && s.kind(j+3) == tkString:
		spec, _ = s.str(j + 3)
		j += 5
		if len(bounds) == 1 {
			alias = bounds[0].local
			bounds[0].kind = bindNamespace
		}
	default:
		return -1
	}
	var names []string
	for _, b := range bounds {
		switch {
		case b.kind == bindNamespace:
		case b.local == b.orig:
			names = append(names, b.local)
		default:
			names = append(names, b.local+"="+b.orig)
		}
	}
	at := s.addImport(spec, i, alias, names)
	for _, b := range bounds {
		s.bind(b.local, at, b.kind, b.orig)
	}
	if at >= 0 {
		for _, b := range bounds {
			if clientPackages[spec] && b.kind != bindNamed {
				s.httpClients[b.local] = ""
			}
		}
	}
	return s.importEnd(i, j)
}

// importEnd records the tokens of an import, so that its names are not counted as uses.
func (s *jsScan) importEnd(first, j int) int {
	if s.is(j, "with") || s.is(j, "assert") {
		if s.p(j+1) == '{' {
			j = s.skip(j + 1)
		}
	}
	if s.p(j) == ';' {
		j++
	}
	if len(s.importSpans) < 4*architecture.MaxImports {
		s.importSpans = append(s.importSpans, span{int32(first), int32(j)})
	}
	return j
}

// jsVerbExport is one method of web requests that a file exports by a name other than a definition.
type jsVerbExport struct {
	line   int
	symbol string
}

// routeVerbs are the methods of web requests that a file of routes of Next.js or SvelteKit exports.
var routeVerbs = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// verbExport records the export of a method of web requests by a name other than a definition.
func (s *jsScan) verbExport(name string, line int, symbol string) {
	if !slices.Contains(routeVerbs, name) {
		return
	}
	if s.verbExports == nil {
		s.verbExports = map[string]jsVerbExport{}
	}
	if _, ok := s.verbExports[name]; !ok {
		s.verbExports[name] = jsVerbExport{line: line, symbol: symbol}
	}
}

// exportStatement reads an export. It returns as statement does.
func (s *jsScan) exportStatement(i, first int) (next, open int) {
	j := i + 1
	if s.is(j, "type") && (s.p(j+1) == '{' || s.p(j+1) == '*') {
		j++
	}
	switch {
	case s.p(j) == '*':
		k := j + 1
		name := "*"
		if s.is(k, "as") && s.kind(k+1) == tkIdent {
			name = s.text(k+1) + "=*"
			k += 2
		}
		if !s.is(k, "from") || s.kind(k+1) != tkString {
			return -1, -1
		}
		spec, _ := s.str(k + 1)
		s.addImport(spec, i, "", []string{name})
		return s.importEnd(i, k+2), -1
	case s.p(j) == '{':
		m := int(s.match[j])
		if m < 0 {
			return -1, -1
		}
		type pair struct{ orig, as string }
		var pairs []pair
		for k := j + 1; k < m; k++ {
			if s.is(k, "type") && s.kind(k+1) == tkIdent && !s.is(k+1, "as") {
				k++
			}
			if s.kind(k) != tkIdent {
				continue
			}
			entry := pair{s.text(k), s.text(k)}
			if s.is(k+1, "as") && (s.kind(k+2) == tkIdent || s.kind(k+2) == tkString) {
				entry.as = s.text(k + 2)
				k += 2
			}
			if len(pairs) < 400 {
				pairs = append(pairs, entry)
			}
		}
		for _, entry := range pairs {
			s.verbExport(entry.as, s.line(i), entry.orig)
		}
		if s.is(m+1, "from") && s.kind(m+2) == tkString {
			spec, _ := s.str(m + 2)
			var names []string
			for _, entry := range pairs {
				if entry.orig == entry.as {
					names = append(names, entry.orig)
				} else {
					names = append(names, entry.as+"="+entry.orig)
				}
			}
			at := s.addImport(spec, i, "", names)
			for _, entry := range pairs {
				// A name that is exported again is used by this file as a whole.
				s.f.use(-1, s.line(i), at, entry.orig)
				if at >= 0 && entry.orig != entry.as && entry.as != "default" && isIdentName(entry.as) && len(s.f.Mounts) < maxMounts {
					// Firebase deploys a function under the name of the export that renames it.
					s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: architecture.ExportedAs + entry.orig, Prefix: entry.as, Line: s.line(i), Import: at})
				}
			}
			return s.importEnd(i, m+3), -1
		}
		for _, entry := range pairs {
			s.exported[entry.orig] = true
			if entry.as == "default" {
				s.defaultName = entry.orig
			}
		}
		return m + 1, -1
	case s.is(j, "default"):
		k := j + 1
		for s.is(k, "async") || s.is(k, "abstract") {
			k++
		}
		if s.is(k, "function") || s.is(k, "class") {
			return s.declaration(j+1, first, true, true)
		}
		if s.kind(k) == tkIdent && (s.kind(k+1) == 0 || s.p(k+1) == ';' || s.statementStart(k, k+1)) {
			s.defaultName = s.text(k)
			s.exported[s.defaultName] = true
			return k + 1, -1
		}
		if s.funcLike(j+1, 0) {
			s.defaultName = "default"
			return j + 1, s.addSym("default", "function", first, j, true, true, true)
		}
		s.defaultName = "default"
		return j + 1, -1
	case s.is(j, "import"):
		return s.importStatement(j), -1
	case s.p(j) == '=' || s.is(j, "as"):
		return -1, -1
	case (s.is(j, "const") || s.is(j, "let") || s.is(j, "var")) && s.p(j+1) == '{' && s.match[j+1] > 0:
		// export const { GET, POST } = handlers: each name that the pattern binds is exported.
		for k, steps := j+2, 0; k < int(s.match[j+1]) && steps < 400; k, steps = k+1, steps+1 {
			if s.kind(k) == tkIdent && s.p(k+1) != ':' && (s.p(k-1) == '{' || s.p(k-1) == ',' || s.p(k-1) == ':') {
				s.verbExport(s.text(k), s.line(k), s.text(k))
			}
		}
	}
	return s.declaration(j, first, true, false)
}

// commonExport reads an export of CommonJS: an assignment to module.exports or to exports.
func (s *jsScan) commonExport(i, first int) (next, open int) {
	j := i
	if s.is(j, "module") {
		if s.p(j+1) != '.' || !s.is(j+2, "exports") {
			return -1, -1
		}
		j += 2
	}
	j++
	name := ""
	if s.p(j) == '.' && s.kind(j+1) == tkIdent {
		name = s.text(j + 1)
		j += 2
	}
	if s.p(j) != '=' {
		return -1, -1
	}
	value := j + 1
	switch {
	case name != "":
		if s.kind(value) == tkIdent && (s.p(value+1) == ';' || s.kind(value+1) == 0 || s.statementStart(value, value+1)) {
			s.exported[s.text(value)] = true
			return value + 1, -1
		}
		fn := s.funcLike(value, 0)
		kind := "constant"
		if fn {
			kind = "function"
		}
		return value, s.addSym(name, kind, first, value, true, true, fn)
	case s.p(value) == '{' && s.match[value] > 0:
		m := int(s.match[value])
		for k := value + 1; k < m; k = s.skip(k) {
			if s.kind(k) != tkIdent || s.p(k-1) != '{' && s.p(k-1) != ',' {
				continue
			}
			switch s.p(k + 1) {
			case ',', '}', '(':
				s.exported[s.text(k)] = true
			case ':':
				if s.kind(k+2) == tkIdent && (s.p(k+3) == ',' || s.p(k+3) == '}') {
					s.exported[s.text(k+2)] = true
				}
			}
		}
		return m + 1, -1
	case s.kind(value) == tkIdent && !s.is(value, "function") && !s.is(value, "class") && !s.is(value, "async") && !s.is(value, "new"):
		if s.p(value+1) == ';' || s.kind(value+1) == 0 || s.statementStart(value, value+1) {
			s.defaultName = s.text(value)
			s.exported[s.defaultName] = true
			return value + 1, -1
		}
	case s.funcLike(value, 0):
		// module.exports = function (fastify) { ... }: the function is the module, as a default
		// export is, and the routes that it declares are mounted wherever the module is.
		s.defaultName = defaultMount
		return value, s.addSym(defaultMount, "function", first, value, true, true, true)
	}
	return -1, -1
}

// settleSymbols keeps the definitions that matter and gives each its last line.
func (s *jsScan) settleSymbols() {
	kept := s.syms[:0]
	seen := map[string]int{}
	for _, sym := range s.syms {
		if s.exported[sym.Name] && sym.Kind != "method" {
			sym.Exported = true
			sym.keep = true
		}
		if !sym.keep || sym.Name == "" {
			continue
		}
		// The signatures of an overloaded function are one definition.
		key := sym.Kind + " " + sym.Receiver + " " + sym.Name
		if at, ok := seen[key]; ok && sym.fn {
			if sym.end > kept[at].end {
				kept[at].end = sym.end
			}
			continue
		}
		seen[key] = len(kept)
		if int(sym.end) >= len(s.toks) {
			sym.end = int32(len(s.toks) - 1)
		}
		if sym.end < sym.start {
			sym.end = sym.start
		}
		kept = append(kept, sym)
		if len(kept) >= architecture.MaxSymbols {
			break
		}
	}
	s.syms = kept
}
