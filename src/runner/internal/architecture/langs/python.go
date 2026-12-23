package langs

import (
	"bytes"
	"path"
	"regexp"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// pythonAnalyzer reads Python.
type pythonAnalyzer struct{}

func (pythonAnalyzer) Languages() []string { return []string{architecture.LangPython} }

func (pythonAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{}
	if len(content) > maxContent {
		return facts
	}
	guard(facts, func() { analyzePython(facts, file, content) })
	return facts
}

func (pythonAnalyzer) Prepare(repo architecture.Repository) []architecture.PackageFact {
	return python.Prepare(repo)
}

func (pythonAnalyzer) Resolve(repo architecture.Repository, file string, imp architecture.Import) architecture.Resolution {
	return python.Resolve(repo, file, imp)
}

var pythonSpec = codeSpec{hash: true, quotes: `"'`, triple: true}

// maxLogicalLine is the longest statement that is read in full.
const maxLogicalLine = 8 << 10

var (
	pyDef       = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
	pyClass     = regexp.MustCompile(`^class\s+([A-Za-z_]\w*)`)
	pyImport    = regexp.MustCompile(`^import\s+(.+)$`)
	pyFrom      = regexp.MustCompile(`^from\s+(\.*[\w.]*)\s+import\s+(.+)$`)
	pyAssign    = regexp.MustCompile(`^(?:self\.)?([A-Za-z_]\w*)\s*(?::[^=]+)?=\s*(?:await\s+)?([\w.]*)`)
	pyWith      = regexp.MustCompile(`^(?:async\s+)?with\s+([\w.]+)\(.*\)\s+as\s+([A-Za-z_]\w*)`)
	pyRoute     = regexp.MustCompile(`^@([\w.]+)\.(route|get|post|put|delete|patch|head|options|websocket|api_route)\(`)
	pyDecorator = regexp.MustCompile(`^@([\w.]+)`)
	pyMain      = regexp.MustCompile(`^if\s+__name__\s*==\s*["']`)
	pyMount     = regexp.MustCompile(`^([\w.]+)\.(include_router|register_blueprint|mount)\(\s*(?:["']\s*["']\s*,\s*)?([\w.]+)`)
	pyDjango    = regexp.MustCompile(`^(path|re_path|url)\(`)
	pyRegister  = regexp.MustCompile(`^([\w.]+)\.register\(\s*r?["']`)
	pyServe     = regexp.MustCompile(`^(?:uvicorn\.run|[\w.]*app\.run|web\.run_app|[\w.]*serve_forever|waitress\.serve|[\w.]*socketio\.run)\(`)
	pyName      = regexp.MustCompile(`[A-Za-z_]\w*`)
)

type pyBinding struct {
	imp  int
	orig string
	// module is true when the name stands for a module, and rest holds the further parts of a
	// dotted module that was imported without another name.
	module bool
	rest   []string
}

type pyBlock struct {
	indent int
	symbol int
	class  bool
	name   string
}

type pyScan struct {
	m    *maskedCode
	file string
	f    factSet

	locals   map[string]pyBinding
	consts   map[string]string
	apps     map[string]bool
	routers  map[string]string
	clients  map[string]string
	stack    []pyBlock
	pending  []pyLine
	nextStr  int
	lastCode int
	django   bool
	docNext  int
	// keyed holds the entries of tables keyed by method and path, which count from two on.
	keyed []architecture.Endpoint
}

// pyLine is one statement: the code of its lines joined, without the indentation.
type pyLine struct {
	code       []byte
	line       int
	indent     int
	start, end int
}

func analyzePython(facts *architecture.FileFacts, file string, content []byte) {
	s := &pyScan{
		m: maskCode(content, pythonSpec), file: file, f: newFactSet(facts),
		locals: map[string]pyBinding{}, consts: map[string]string{}, apps: map[string]bool{},
		routers: map[string]string{}, clients: map[string]string{}, docNext: -1,
	}
	pathHints(&s.f, file)
	if testPath(file) || strings.HasPrefix(path.Base(file), "conftest") {
		s.f.hint("test")
	}
	if bytes.HasPrefix(content, []byte("#!")) {
		s.f.hint("script")
	}
	s.django = path.Base(file) == "urls.py" || bytes.Contains(content, []byte("urlpatterns"))
	facts.Doc = s.m.leadingDoc(&s.f)
	first := true
	s.statements(func(line pyLine) {
		if first {
			first = false
			if text, ok := s.docstring(line); ok {
				if doc := docSentence(text); doc != "" {
					facts.Doc = doc
				}
				if deprecatedComment(text) {
					s.f.hint("deprecated")
				}
				if generatedComment(text) {
					s.f.hint("generated")
				}
			}
		}
		s.statement(line)
	})
	last := len(s.m.lines.starts)
	for len(s.stack) > 0 {
		s.closeBlock(last)
	}
	for at := range facts.Symbols {
		if facts.Symbols[at].EndLine > last {
			facts.Symbols[at].EndLine = last
		}
	}
	if len(s.keyed) >= 2 {
		for _, endpoint := range s.keyed {
			s.f.endpoint(endpoint)
		}
	}
	if s.f.onceSeen("hint", "test") {
		// A test starts programs of its own, which are not parts of the product.
		facts.Entries = nil
	}
}

// statements calls a function for each statement. A statement runs over several lines while a
// bracket is open or a line ends with a backslash.
func (s *pyScan) statements(each func(pyLine)) {
	code := s.m.code
	n := len(code)
	lineNumber := 1
	texts := s.m.strings
	nextText := 0
	for at := 0; at < n; {
		start := at
		startLine := lineNumber
		depth := 0
		end := at
		for at < n {
			// The text of a string is blank in the code. Its line breaks do not end the statement.
			for nextText < len(texts) && int(texts[nextText].start) < at {
				nextText++
			}
			if nextText < len(texts) && int(texts[nextText].start) == at && texts[nextText].end > texts[nextText].start {
				stop := int(texts[nextText].end)
				lineNumber += bytes.Count(code[at:stop], []byte{'\n'})
				at = stop
				end = at
				nextText++
				continue
			}
			c := code[at]
			switch c {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				if depth > 0 {
					depth--
				}
			}
			if c == '\n' {
				lineNumber++
				at++
				if depth == 0 && !(at >= 2 && code[at-2] == '\\') {
					break
				}
				continue
			}
			at++
			end = at
		}
		text := code[start:end]
		indent := 0
		for indent < len(text) && (text[indent] == ' ' || text[indent] == '\t') {
			indent++
		}
		width := 0
		for _, c := range text[:indent] {
			if c == '\t' {
				width += 8 - width%8
			} else {
				width++
			}
		}
		text = text[indent:]
		if len(bytes.TrimSpace(text)) == 0 {
			continue
		}
		if len(text) > maxLogicalLine {
			text = text[:maxLogicalLine]
		}
		if bytes.IndexByte(text, '\n') >= 0 {
			text = bytes.ReplaceAll(text, []byte{'\n'}, []byte{' '})
		}
		each(pyLine{code: text, line: startLine, indent: width, start: start + indent, end: end})
	}
}

// docstring returns the text of a statement that is only a string.
func (s *pyScan) docstring(line pyLine) (string, bool) {
	if len(line.code) == 0 {
		return "", false
	}
	at := 0
	for at < len(line.code) && at < 3 && (line.code[at] == 'r' || line.code[at] == 'u' || line.code[at] == 'R' || line.code[at] == 'b') {
		at++
	}
	if at >= len(line.code) || line.code[at] != '"' && line.code[at] != '\'' {
		return "", false
	}
	index := s.m.stringAt(line.start)
	if index < 0 || int(s.m.strings[index].start) > line.start+at+3 {
		return "", false
	}
	if after := int(s.m.strings[index].end); after < line.end {
		if rest := bytes.Trim(s.m.code[after:line.end], "\"' \t\r\n"); len(rest) != 0 {
			return "", false
		}
	}
	return s.m.text(index), true
}

func (s *pyScan) current() (index int, name string) {
	for at := len(s.stack) - 1; at >= 0; at-- {
		if s.stack[at].symbol >= 0 {
			return s.stack[at].symbol, s.stack[at].name
		}
	}
	return -1, ""
}

func (s *pyScan) closeBlock(line int) {
	block := s.stack[len(s.stack)-1]
	s.stack = s.stack[:len(s.stack)-1]
	if block.symbol >= 0 && block.symbol < len(s.f.Symbols) {
		end := s.lastCode
		if end < s.f.Symbols[block.symbol].Line {
			end = s.f.Symbols[block.symbol].Line
		}
		if end > line {
			end = line
		}
		s.f.Symbols[block.symbol].EndLine = end
	}
}

func (s *pyScan) statement(line pyLine) {
	for len(s.stack) > 0 && line.indent <= s.stack[len(s.stack)-1].indent {
		s.closeBlock(line.line)
	}
	code := line.code
	if s.docNext >= 0 {
		if text, ok := s.docstring(line); ok && s.docNext < len(s.f.Symbols) {
			s.f.Symbols[s.docNext].Doc = docSentence(text)
		}
		s.docNext = -1
	}
	_, symbol := s.current()
	switch {
	case code[0] == '@':
		if len(s.pending) < 16 {
			s.pending = append(s.pending, line)
		}
	case bytes.HasPrefix(code, []byte("def ")) || bytes.HasPrefix(code, []byte("async def ")):
		if match := pyDef.FindSubmatch(code); match != nil {
			s.define(line, string(match[1]), false)
		}
	case bytes.HasPrefix(code, []byte("class ")):
		if match := pyClass.FindSubmatch(code); match != nil {
			s.define(line, string(match[1]), true)
		}
	case bytes.HasPrefix(code, []byte("import ")):
		s.importLine(line, code)
	case bytes.HasPrefix(code, []byte("from ")):
		s.fromLine(line, code)
	case bytes.HasPrefix(code, []byte("if ")) && pyMain.Match(code):
		base := path.Base(s.file)
		s.f.entry(architecture.Entry{Kind: "program", Line: line.line, Label: strings.TrimSuffix(base, ".py")})
	default:
		s.plain(line, symbol)
	}
	if code[0] != '@' && !bytes.HasPrefix(code, []byte("def ")) && !bytes.HasPrefix(code, []byte("async def ")) && !bytes.HasPrefix(code, []byte("class ")) {
		s.pending = s.pending[:0]
	}
	if !bytes.HasPrefix(code, []byte("import ")) && !bytes.HasPrefix(code, []byte("from ")) {
		s.uses(line)
	}
	s.literals(line)
	s.lastCode = s.m.lines.line(max(line.start, line.end-1))
}

// define records a function or a class and what its decorators declare.
func (s *pyScan) define(line pyLine, name string, class bool) {
	first := line.line
	if len(s.pending) > 0 {
		first = s.pending[0].line
	}
	index := -1
	var outer *pyBlock
	if depth := len(s.stack); depth > 0 {
		outer = &s.stack[depth-1]
	}
	exported := !strings.HasPrefix(name, "_")
	switch {
	case len(s.f.Symbols) >= architecture.MaxSymbols:
	case outer == nil:
		kind := "function"
		if class {
			kind = "class"
		}
		s.f.Symbols = append(s.f.Symbols, architecture.Symbol{Name: name, Kind: kind, Line: first, EndLine: line.line, Exported: exported})
		index = len(s.f.Symbols) - 1
	case outer.class && outer.symbol >= 0 && !class:
		s.f.Symbols = append(s.f.Symbols, architecture.Symbol{
			Name: name, Kind: "method", Line: first, EndLine: line.line, Receiver: outer.name,
			Exported: exported || strings.HasPrefix(name, "__") && strings.HasSuffix(name, "__"),
		})
		index = len(s.f.Symbols) - 1
	}
	if index >= 0 {
		s.docNext = index
		if comment := s.m.commentBefore(s.m.lines.startOf(first)); comment != "" {
			s.f.Symbols[index].Doc = docSentence(comment)
		}
	}
	if !class {
		for _, decorator := range s.pending {
			s.decorator(decorator, name)
		}
	}
	s.pending = s.pending[:0]
	// A definition on one line, such as "def f(): return 1", has no block.
	s.stack = append(s.stack, pyBlock{indent: line.indent, symbol: index, class: class, name: name})
}

// startOf returns the offset of the start of a line, from 1.
func (l lineIndex) startOf(line int) int {
	if line < 1 {
		return 0
	}
	if line > len(l.starts) {
		line = len(l.starts)
	}
	return int(l.starts[line-1])
}

// stringsIn returns the texts of the strings of a statement, at most twelve.
func (s *pyScan) stringsIn(line pyLine) []string {
	var out []string
	for at := s.m.stringAt(line.start); at >= 0 && at < len(s.m.strings) && int(s.m.strings[at].start) < line.end && len(out) < 12; at++ {
		out = append(out, s.m.text(at))
	}
	return out
}

// keywordString returns the string that follows a keyword argument of a statement.
func (s *pyScan) keywordString(line pyLine, keyword string) string {
	at := bytes.Index(line.code, []byte(keyword))
	if at < 0 {
		return ""
	}
	text, _ := s.m.firstString(line.start+at, line.end)
	return text
}

var pyVerbs = map[string]bool{"GET": true, "POST": true, "PUT": true, "DELETE": true, "PATCH": true, "HEAD": true, "OPTIONS": true}

// decorator reads a decorator of a function for a route, a command or a task.
func (s *pyScan) decorator(line pyLine, function string) {
	if match := pyRoute.FindSubmatch(line.code); match != nil {
		receiver, verb := string(match[1]), string(match[2])
		texts := s.stringsIn(line)
		if len(texts) == 0 {
			return
		}
		route := texts[0]
		var methods []string
		switch verb {
		case "route", "api_route":
			for _, text := range texts[1:] {
				if pyVerbs[strings.ToUpper(text)] {
					methods = append(methods, strings.ToUpper(text))
				}
			}
			if len(methods) == 0 {
				methods = []string{"GET"}
			}
		case "websocket":
			methods = []string{"GET"}
		default:
			methods = []string{strings.ToUpper(verb)}
		}
		mount := ""
		if name := lastPart(receiver); !s.apps[name] && name != "app" {
			mount = name
		}
		for _, method := range methods {
			s.f.endpoint(architecture.Endpoint{
				Kind: architecture.KindHTTP, Method: method, Line: line.line, Symbol: function, Mount: mount,
				Address: architecture.NormalAddress(joinRoute(s.routers[lastPart(receiver)], route)),
			})
		}
		return
	}
	match := pyDecorator.FindSubmatch(line.code)
	if match == nil {
		return
	}
	switch name := string(match[1]); {
	case strings.HasSuffix(name, ".command") || name == "command" || strings.HasSuffix(name, ".group"):
		s.f.entry(architecture.Entry{Kind: "command", Line: line.line, Symbol: function, Label: function})
	case strings.HasSuffix(name, ".task") || name == "shared_task" || name == "task" || strings.HasSuffix(name, ".actor"):
		s.f.entry(architecture.Entry{Kind: "handler", Line: line.line, Symbol: function, Label: function})
	case strings.HasSuffix(name, "scheduled_job") || strings.HasSuffix(name, "periodic_task") || strings.HasSuffix(name, ".cron"):
		s.f.entry(architecture.Entry{Kind: "schedule", Line: line.line, Symbol: function, Label: function})
	}
}

func lastPart(dotted string) string {
	return dotted[strings.LastIndexByte(dotted, '.')+1:]
}

func (s *pyScan) addImport(spec string, line int, alias string, names []string) int {
	if spec == "" || len(spec) > 300 || len(s.f.Imports) >= architecture.MaxImports {
		return -1
	}
	s.f.Imports = append(s.f.Imports, architecture.Import{Spec: spec, Line: line, Alias: alias, Names: names})
	switch firstDotted(spec) {
	case "pytest", "unittest", "hypothesis", "nose":
		s.f.hint("test")
	}
	return len(s.f.Imports) - 1
}

func firstDotted(spec string) string {
	if i := strings.IndexByte(spec, '.'); i > 0 {
		return spec[:i]
	}
	return spec
}

// importLine reads "import a.b as c, d".
func (s *pyScan) importLine(line pyLine, code []byte) {
	match := pyImport.FindSubmatch(code)
	if match == nil {
		return
	}
	for _, part := range strings.Split(string(match[1]), ",") {
		fields := strings.Fields(strings.Trim(part, "() \\\t\r\n;"))
		if len(fields) == 0 || !pyModuleName(fields[0]) {
			continue
		}
		spec := fields[0]
		if len(fields) == 3 && fields[1] == "as" {
			if at := s.addImport(spec, line.line, fields[2], nil); at >= 0 {
				s.locals[fields[2]] = pyBinding{imp: at, module: true}
			}
			continue
		}
		parts := strings.Split(spec, ".")
		if at := s.addImport(spec, line.line, spec, nil); at >= 0 {
			if _, taken := s.locals[parts[0]]; !taken || len(parts) == 1 {
				s.locals[parts[0]] = pyBinding{imp: at, module: true, rest: parts[1:]}
			}
		}
	}
}

func pyModuleName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if !(isIdentPart(c) || c == '.') || c == '$' {
			return false
		}
	}
	return true
}

// fromLine reads "from a.b import c as d, e".
func (s *pyScan) fromLine(line pyLine, code []byte) {
	match := pyFrom.FindSubmatch(code)
	if match == nil {
		return
	}
	spec := string(match[1])
	type bound struct{ local, orig string }
	var bounds []bound
	var names []string
	for _, part := range strings.Split(string(match[2]), ",") {
		fields := strings.Fields(strings.Trim(part, "() \\\t\r\n;"))
		if len(fields) == 0 || len(names) >= 200 {
			continue
		}
		orig := fields[0]
		if orig != "*" && !pyModuleName(orig) {
			continue
		}
		local := orig
		if len(fields) == 3 && fields[1] == "as" {
			local = fields[2]
		}
		bounds = append(bounds, bound{local, orig})
		if local == orig {
			names = append(names, orig)
		} else {
			names = append(names, local+"="+orig)
		}
	}
	at := s.addImport(spec, line.line, "", names)
	if at < 0 {
		return
	}
	for _, b := range bounds {
		if b.orig != "*" && len(s.locals) < 4000 {
			s.locals[b.local] = pyBinding{imp: at, orig: b.orig}
		}
	}
}

// plain reads a statement that defines nothing: an assignment, a route of Django or a call.
func (s *pyScan) plain(line pyLine, symbol string) {
	code := line.code
	if match := pyAssign.FindSubmatch(code); match != nil {
		name, callee := string(match[1]), string(match[2])
		call := len(match[0]) < len(code) && code[len(match[0])] == '('
		switch last := lastPart(callee); {
		case !call:
			if line.indent == 0 && len(s.stack) == 0 {
				if text, ok := s.docstringValue(line, len(match[0])); ok && len(s.consts) < 400 && len(text) <= 512 {
					s.consts[name] = text
				}
				if name == strings.ToUpper(name) && len(name) > 1 && !strings.HasPrefix(name, "__") && len(s.f.Symbols) < architecture.MaxSymbols && !s.hasSymbol(name) {
					s.f.Symbols = append(s.f.Symbols, architecture.Symbol{
						Name: name, Kind: "constant", Line: line.line, EndLine: s.m.lines.line(max(line.start, line.end-1)),
						Exported: !strings.HasPrefix(name, "_"),
					})
				}
			}
		case last == "FastAPI" || last == "Flask" || last == "Starlette" || last == "Sanic" || last == "Quart" || last == "Litestar":
			s.apps[name] = true
		case last == "APIRouter" || last == "Blueprint":
			prefix := s.keywordString(line, "prefix")
			if !strings.HasPrefix(prefix, "/") {
				prefix = ""
			}
			s.routers[name] = prefix
		case callee == "requests.Session" || callee == "requests.session" || last == "AsyncClient" && strings.HasPrefix(callee, "httpx") ||
			callee == "httpx.Client" || last == "ClientSession":
			s.clients[name] = s.keywordString(line, "base_url")
		}
	}
	if match := pyWith.FindSubmatch(code); match != nil {
		switch callee := string(match[1]); callee {
		case "httpx.Client", "httpx.AsyncClient", "requests.Session", "aiohttp.ClientSession", "ClientSession":
			s.clients[string(match[2])] = s.keywordString(line, "base_url")
		}
	}
	if match := pyMount.FindSubmatch(code); match != nil {
		prefix := s.keywordString(line, "prefix")
		if string(match[2]) == "mount" {
			prefix, _ = s.m.firstString(line.start, line.end)
		}
		if target := string(match[3]); strings.HasPrefix(prefix, "/") && len(s.f.Mounts) < maxMounts && !isUpper(lastPart(target)) {
			name, imp := lastPart(target), -1
			if binding, ok := s.locals[firstDotted(target)]; ok {
				imp = binding.imp
				if !binding.module && !strings.Contains(target, ".") {
					name = binding.orig
				}
			}
			// The mount is made on the receiver, which another file may mount in turn.
			on := lastPart(string(match[1]))
			if s.apps[on] || on == "app" {
				on = ""
			}
			s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: name, Prefix: architecture.NormalAddress(prefix), Line: line.line, Import: imp, On: on})
		}
	}
	if s.django {
		// A list of routes is one statement, and each of its lines may hold one route.
		number := line.line
		for at, parts := line.start, 0; at < line.end && parts < 4000; parts++ {
			stop := bytes.IndexByte(s.m.code[at:line.end], '\n')
			if stop < 0 {
				stop = line.end - at
			}
			part := s.m.code[at : at+stop]
			trimmed := bytes.TrimLeft(part, " \t")
			if bytes.HasPrefix(trimmed, []byte("urlpatterns")) {
				// The first route may stand on the line that opens the list.
				if open := bytes.IndexByte(trimmed, '['); open >= 0 {
					trimmed = bytes.TrimLeft(trimmed[open+1:], " \t")
				}
			}
			if len(trimmed) > 0 && len(trimmed) < maxLogicalLine && pyDjango.Match(trimmed) {
				from := at + len(part) - len(trimmed)
				s.djangoRoute(pyLine{code: trimmed, line: number, start: from, end: at + stop})
			}
			number++
			at += stop + 1
		}
	}
	if match := pyRegister.FindSubmatch(code); match != nil && strings.Contains(strings.ToLower(string(match[1])), "router") {
		if route, ok := s.m.firstString(line.start, line.end); ok && route != "" {
			view := ""
			if comma := bytes.IndexByte(code, ','); comma >= 0 {
				view = string(pyName.Find(code[comma:]))
			}
			s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Address: architecture.NormalAddress("/" + route), Line: line.line, Symbol: view, Mount: lastPart(string(match[1]))})
		}
	}
	if pyServe.Match(code) {
		s.f.entry(architecture.Entry{Kind: "server", Line: line.line, Symbol: symbol})
	}
}

func (s *pyScan) hasSymbol(name string) bool {
	for _, symbol := range s.f.Symbols {
		if symbol.Name == name && symbol.Receiver == "" {
			return true
		}
	}
	return false
}

// docstringValue returns the string that is the whole value of an assignment.
func (s *pyScan) docstringValue(line pyLine, after int) (string, bool) {
	after = min(after, len(line.code))
	rest := line
	rest.code = bytes.TrimLeft(line.code[after:], " \t")
	rest.start = line.start + after + len(line.code) - after - len(rest.code)
	return s.docstring(rest)
}

// djangoRegex turns a route of Django that is a regular expression into a path.
func djangoRegex(route string) string {
	route = strings.TrimSuffix(strings.TrimPrefix(route, "^"), "$")
	var out []byte
	depth := 0
	for i := 0; i < len(route); i++ {
		switch c := route[i]; {
		case c == '\\' && i+1 < len(route):
			i++
			if depth == 0 {
				out = append(out, route[i])
			}
		case c == '(':
			if depth == 0 {
				out = append(out, ":x"...)
			}
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case depth == 0 && c != '?' && c != '+' && c != '*':
			out = append(out, c)
		}
	}
	return string(out)
}

// djangoRoute reads path("route/", view) of a file of routes of Django.
func (s *pyScan) djangoRoute(line pyLine) {
	code := line.code
	first := s.m.stringAt(line.start)
	if first < 0 || int(s.m.strings[first].start) > line.start+10 {
		return
	}
	route := s.m.text(first)
	if !bytes.HasPrefix(code, []byte("path(")) {
		route = djangoRegex(route)
	}
	comma := bytes.IndexByte(code, ',')
	if comma < 0 {
		return
	}
	rest := code[comma+1:]
	if end := bytes.IndexAny(rest, ",)"); end >= 0 && !bytes.HasPrefix(bytes.TrimSpace(rest), []byte("include")) {
		rest = rest[:end+1]
	}
	names := pyName.FindAll(rest, 6)
	if len(names) == 0 {
		return
	}
	if string(names[0]) == "include" {
		target, ok := s.m.firstString(int(s.m.strings[first].end)+1, line.end)
		if !ok {
			if len(names) < 2 {
				return
			}
			target = string(names[len(names)-1])
		}
		if len(s.f.Mounts) < maxMounts && pyModuleName(target) {
			imp := -1
			if binding, ok := s.locals[firstDotted(target)]; ok {
				imp = binding.imp
			} else if len(s.f.Imports) < architecture.MaxImports {
				// The module that include names is loaded when the routes are read, so it is an import.
				imp = len(s.f.Imports)
				s.f.Imports = append(s.f.Imports, architecture.Import{Spec: target, Line: line.line})
			}
			// The routes of this module are themselves included by another module, whose prefix
			// comes in front.
			s.f.Mounts = append(s.f.Mounts, architecture.Mount{
				Name: djangoMount(target), Prefix: architecture.NormalAddress("/" + route), Line: line.line, Import: imp, On: s.djangoOwn(),
			})
		}
		return
	}
	view := ""
	for _, name := range names {
		if text := string(name); text != "as_view" && text != "views" {
			view = text
		}
	}
	s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Address: architecture.NormalAddress("/" + route), Line: line.line, Symbol: view, Mount: s.djangoOwn()})
}

// djangoOwn names the routes of this module of Django.
func (s *pyScan) djangoOwn() string {
	return djangoMount(strings.ReplaceAll(strings.TrimSuffix(s.file, ".py"), "/", "."))
}

// djangoMount names the routes of a module of Django by the last two parts of the module's name.
// The file that holds the routes and the file that includes them both know these parts.
func djangoMount(module string) string {
	parts := strings.Split(module, ".")
	if len(parts) > 2 {
		parts = parts[len(parts)-2:]
	}
	return "urls:" + strings.Join(parts, ".")
}

// uses records the uses of imported names in a statement.
func (s *pyScan) uses(line pyLine) {
	if len(s.locals) == 0 || len(s.f.Uses) >= architecture.MaxUses {
		return
	}
	code := line.code
	symbol, _ := s.current()
	for i := 0; i < len(code); {
		c := code[i]
		if !isIdentStart(c) || c == '$' {
			i++
			continue
		}
		j := i + 1
		for j < len(code) && isIdentPart(code[j]) {
			j++
		}
		if i > 0 && code[i-1] == '.' {
			i = j
			continue
		}
		binding, ok := s.locals[string(code[i:j])]
		if next := bytes.TrimLeft(code[j:min(len(code), j+4)], " "); ok && len(next) > 0 && next[0] == '=' && !(len(next) > 1 && next[1] == '=') {
			// A keyword argument or an assignment of the same name is not a use.
			ok = false
		}
		if !ok {
			i = j
			continue
		}
		name := binding.orig
		if binding.module {
			// The parts of a dotted module come first, and the name that is used follows them.
			k := j
			for _, part := range binding.rest {
				after := k + 1 + len(part)
				if k < len(code) && code[k] == '.' && bytes.HasPrefix(code[k+1:], []byte(part)) && (after >= len(code) || !isIdentPart(code[after])) {
					k = after
				}
			}
			name = ""
			if k < len(code) && code[k] == '.' {
				end := k + 1
				for end < len(code) && isIdentPart(code[end]) {
					end++
				}
				name = string(code[k+1 : end])
				j = end
			}
		}
		s.f.use(symbol, s.m.lines.line(line.start+i), binding.imp, name)
		i = j
	}
}

var pyHTTP = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "delete": "DELETE", "patch": "PATCH", "head": "HEAD", "options": "OPTIONS",
	"urlopen": "GET", "stream": "", "request": "",
}

var pyPrograms = map[string]bool{
	"subprocess.run": true, "subprocess.Popen": true, "subprocess.call": true, "subprocess.check_call": true,
	"subprocess.check_output": true, "os.system": true, "os.popen": true, "Popen": true, "check_output": true,
	"check_call": true, "asyncio.create_subprocess_exec": true, "asyncio.create_subprocess_shell": true,
	"os.execvp": true, "shutil.which": true,
}

// pyAddress turns a string of a request into an address. A leading variable part of a formatted
// string stands for a base address.
func (s *pyScan) pyAddress(text string) string {
	if strings.HasPrefix(text, "{") {
		end := strings.IndexByte(text, '}')
		if end < 0 {
			return ""
		}
		if value, ok := s.consts[strings.TrimSpace(text[1:end])]; ok {
			return strings.TrimSuffix(value, "/") + text[end+1:]
		}
		return text[end+1:]
	}
	return text
}

// literals reads the strings of a statement: addresses of requests, programs, hosts and SQL (Structured Query Language).
func (s *pyScan) literals(line pyLine) {
	_, symbol := s.current()
	for ; s.nextStr < len(s.m.strings) && int(s.m.strings[s.nextStr].start) < line.end; s.nextStr++ {
		at := s.nextStr
		span := s.m.strings[at]
		if int(span.start) < line.start || span.end-span.start < 2 {
			continue
		}
		text := s.m.text(at)
		if text == "" {
			continue
		}
		number := s.m.lines.line(int(span.start))
		callee := s.m.callee(at)
		if callee != "" {
			receiver, method := "", callee
			if dot := strings.LastIndexByte(callee, '.'); dot >= 0 {
				receiver, method = callee[:dot], callee[dot+1:]
			}
			verb, isHTTP := pyHTTP[method]
			base, client := s.clients[lastPart(receiver)]
			switch {
			case pyPrograms[callee]:
				s.f.program(text, number, symbol)
				continue
			case isHTTP && (client || receiver == "requests" || receiver == "httpx" || receiver == "urllib.request" || receiver == "aiohttp" || callee == "urlopen"):
				address := text
				if method == "request" || method == "stream" {
					verb = strings.ToUpper(text)
					address = ""
					if at+1 < len(s.m.strings) && int(s.m.strings[at+1].start)-int(span.end) < 8 {
						address = s.m.text(at + 1)
					}
				}
				address = s.pyAddress(address)
				if rest := bytes.TrimLeft(s.m.code[span.end:min(int(span.end)+8, len(s.m.code))], " \t\"'"); len(rest) > 0 && rest[0] == '+' && strings.HasSuffix(address, "/") {
					// A value is joined to the address, as in "/orders/" + order_id.
					address += "{x}"
				}
				if base != "" && !hasScheme(address) {
					address = strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(address, "/")
				} else if client && !hasScheme(address) && !strings.HasPrefix(address, "/") && address != "" {
					address = "/" + address
				}
				if normal, host := requestAddress(address); normal != "" {
					s.f.call(architecture.RemoteCall{Kind: architecture.KindHTTP, Method: verb, Address: normal, Line: number, Symbol: symbol, Host: host})
				}
			}
		}
		if hasScheme(text) {
			s.f.host(text, number, symbol)
			continue
		}
		s.keyedEntry(span, text, number)
		if len(text) >= 12 {
			s.f.sql(text, number, symbol)
		}
	}
}

// ---- the resolver ----------------------------------------------------------------------

type pythonResolver struct {
	cache repoCache[pyState]
}

type pyState struct {
	roots []string
	// dirs are the folders that hold a file of Python, at any depth.
	dirs  map[string]bool
	facts []architecture.PackageFact
}

// pythonStandard are the modules of the standard library that programs import most.
var pythonStandard = map[string]bool{}

// pythonDistributions maps a module to the package that provides it, where the names differ.
var pythonDistributions = map[string]string{
	"yaml": "pyyaml", "cv2": "opencv-python", "PIL": "pillow", "sklearn": "scikit-learn", "bs4": "beautifulsoup4",
	"dateutil": "python-dateutil", "dotenv": "python-dotenv", "jwt": "pyjwt", "attr": "attrs", "git": "gitpython",
	"jose": "python-jose", "magic": "python-magic", "serial": "pyserial", "OpenSSL": "pyopenssl", "zmq": "pyzmq",
	"psycopg2": "psycopg2", "MySQLdb": "mysqlclient", "Crypto": "pycryptodome", "socks": "pysocks",
}

func init() {
	for _, name := range strings.Fields(`__future__ abc argparse array ast asyncio atexit base64 binascii bisect builtins
		bz2 calendar cmath cmd codecs collections colorsys concurrent configparser contextlib contextvars copy copyreg
		csv ctypes curses dataclasses datetime dbm decimal difflib dis doctest email encodings enum errno faulthandler
		fcntl filecmp fileinput fnmatch fractions ftplib functools gc getopt getpass gettext glob graphlib grp gzip
		hashlib heapq hmac html http imaplib importlib inspect io ipaddress itertools json keyword linecache locale
		logging lzma mailbox marshal math mimetypes mmap multiprocessing netrc numbers operator optparse os pathlib
		pdb pickle pkgutil platform plistlib poplib posixpath pprint profile pstats pty pwd queue quopri random re
		readline reprlib resource runpy sched secrets select selectors shelve shlex shutil signal site smtplib socket
		socketserver sqlite3 ssl stat statistics string stringprep struct subprocess sys sysconfig syslog tarfile
		tempfile termios textwrap threading time timeit tkinter token tokenize tomllib trace traceback tracemalloc tty
		types typing unicodedata unittest urllib uuid venv warnings wave weakref webbrowser wsgiref xml xmlrpc zipapp
		zipfile zipimport zlib zoneinfo _thread`) {
		pythonStandard[name] = true
	}
}

var (
	tomlSection = regexp.MustCompile(`^\[([^\]]+)\]`)
	tomlPair    = regexp.MustCompile(`^([\w.-]+|"[^"]+")\s*=\s*["']([^"']*)["']`)
	setupName   = regexp.MustCompile(`\bname\s*=\s*["']([^"']+)["']`)
)

func (r *pythonResolver) Prepare(repo architecture.Repository) []architecture.PackageFact {
	state := r.build(repo)
	r.cache.put(repo, state)
	return state.facts
}

func (r *pythonResolver) state(repo architecture.Repository) *pyState {
	if state := r.cache.get(repo); state != nil {
		return state
	}
	state := r.build(repo)
	r.cache.put(repo, state)
	return state
}

func (r *pythonResolver) build(repo architecture.Repository) (state *pyState) {
	state = &pyState{dirs: map[string]bool{}}
	defer func() { _ = recover() }()
	manifests := map[string]string{}
	var folders []string
	for _, file := range repo.Files() {
		base := file[strings.LastIndexByte(file, '/')+1:]
		switch {
		case strings.HasSuffix(base, ".py"):
			for folder := dirOf(file); !state.dirs[folder]; folder = dirOf(folder) {
				state.dirs[folder] = true
				if folder == "" {
					break
				}
			}
		}
		switch base {
		case "pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "requirements.txt":
			folder := dirOf(file)
			if previous, ok := manifests[folder]; !ok {
				manifests[folder] = file
				folders = append(folders, folder)
			} else if rank := pyManifestRank(base); rank < pyManifestRank(path.Base(previous)) {
				manifests[folder] = file
			}
		}
	}
	seen := map[string]bool{}
	add := func(root string) {
		if root != "\x00" && !seen[root] {
			seen[root] = true
			state.roots = append(state.roots, root)
		}
	}
	for _, folder := range folders {
		add(cleanPath(folder, "src"))
		add(folder)
	}
	add("src")
	add("")
	if len(folders) > 2000 {
		folders = folders[:2000]
	}
	for _, folder := range folders {
		manifest := manifests[folder]
		name := ""
		var entries []architecture.PackageEntry
		data := repo.ReadSmall(manifest)
		switch path.Base(manifest) {
		case "pyproject.toml":
			section := ""
			for _, line := range strings.Split(string(data), "\n") {
				line = strings.TrimSpace(line)
				if match := tomlSection.FindStringSubmatch(line); match != nil {
					section = match[1]
					continue
				}
				match := tomlPair.FindStringSubmatch(line)
				if match == nil {
					continue
				}
				key := strings.Trim(match[1], `"`)
				switch {
				case (section == "project" || section == "tool.poetry") && key == "name" && name == "":
					name = match[2]
				case section == "project.scripts" || section == "tool.poetry.scripts" || section == "project.gui-scripts":
					module := match[2]
					if colon := strings.IndexByte(module, ':'); colon >= 0 {
						module = module[:colon]
					}
					for _, root := range []string{cleanPath(folder, "src"), folder} {
						if file := pyModuleFile(repo, root, strings.Split(module, ".")); file != "" && len(entries) < 12 {
							entries = append(entries, architecture.PackageEntry{Path: file, Name: key, Kind: "command"})
							break
						}
					}
				}
			}
		default:
			if match := setupName.FindSubmatch(data); match != nil {
				name = string(match[1])
			}
		}
		if name == "" {
			name = path.Base(folder)
			if folder == "" {
				name = "root"
			}
		}
		for _, candidate := range []string{"manage.py", "main.py", "app.py", "server.py", "wsgi.py", "asgi.py", "src/main.py", "app/main.py", name + "/__main__.py", name + "/main.py"} {
			file := cleanPath(folder, candidate)
			if !repo.Has(file) || len(entries) >= 12 {
				continue
			}
			kind := ""
			if candidate == "manage.py" || candidate == "wsgi.py" || candidate == "asgi.py" {
				kind = "server"
			}
			if facts := repo.Facts(file); facts != nil {
				for _, entry := range facts.Entries {
					if entry.Kind == "server" {
						kind = "server"
					} else if kind == "" && entry.Kind == "program" {
						kind = "command"
					}
				}
				if kind == "" && len(facts.Endpoints) > 0 {
					kind = "server"
				}
			}
			if kind != "" {
				entries = append(entries, architecture.PackageEntry{Path: file, Name: name, Kind: kind})
			}
		}
		if len(entries) == 0 {
			// A folder of scripts: each file that starts a program is one.
			for _, file := range repo.InFolder(folder) {
				facts := repo.Facts(file)
				if facts == nil || !strings.HasSuffix(file, ".py") || len(entries) >= 6 {
					continue
				}
				kind := ""
				for _, entry := range facts.Entries {
					switch {
					case entry.Kind == "server":
						kind = "server"
					case kind == "" && entry.Kind == "program":
						kind = "command"
					}
				}
				stem := strings.TrimSuffix(path.Base(file), ".py")
				if kind == "command" && (strings.Contains(stem, "worker") || strings.Contains(stem, "consumer") || strings.Contains(stem, "scheduler")) {
					kind = "worker"
				}
				if kind != "" {
					entries = append(entries, architecture.PackageEntry{Path: file, Name: stem, Kind: kind})
				}
			}
		}
		state.facts = append(state.facts, architecture.PackageFact{Folder: folder, Name: name, Ecosystem: "python", Manifest: manifest, Entries: entries})
	}
	return state
}

// pyManifestRank orders the manifests of one folder: the lowest describes the package.
func pyManifestRank(base string) int {
	switch base {
	case "pyproject.toml":
		return 0
	case "setup.py":
		return 1
	case "setup.cfg":
		return 2
	case "Pipfile":
		return 3
	}
	return 4
}

// pyModuleFile returns the file of a module under a root: a file of its name, or the start file
// of a folder of its name.
func pyModuleFile(repo architecture.Repository, root string, parts []string) string {
	if root == "\x00" || len(parts) == 0 || len(parts) > 24 {
		return ""
	}
	base := cleanPath(root, strings.Join(parts, "/"))
	if base == "\x00" || base == "" {
		return ""
	}
	for _, candidate := range []string{base + ".py", base + "/__init__.py", base + ".pyi"} {
		if repo.Has(candidate) {
			return candidate
		}
	}
	return ""
}

// Resolve says where one import of Python leads.
func (r *pythonResolver) Resolve(repo architecture.Repository, file string, imp architecture.Import) (out architecture.Resolution) {
	defer func() {
		if recover() != nil {
			out = architecture.Resolution{}
		}
	}()
	state := r.state(repo)
	spec := imp.Spec
	if spec == "" || len(spec) > 300 {
		return architecture.Resolution{}
	}
	var names []string
	for _, name := range imp.Names {
		if eq := strings.IndexByte(name, '='); eq >= 0 {
			name = name[eq+1:]
		}
		if name != "*" && len(names) < 40 {
			names = append(names, name)
		}
	}
	// under collects the file of a module and the files of the names that are modules inside it.
	under := func(root string, parts []string) []string {
		var files []string
		if len(parts) > 0 {
			if file := pyModuleFile(repo, root, parts); file != "" {
				files = append(files, file)
			}
		}
		folder := cleanPath(root, strings.Join(parts, "/"))
		if folder != "\x00" && (state.dirs[folder] || len(parts) == 0) {
			for _, name := range names {
				if file := pyModuleFile(repo, folder, []string{name}); file != "" {
					files = append(files, file)
				}
			}
		}
		return files
	}
	if strings.HasPrefix(spec, ".") {
		level := 0
		for level < len(spec) && spec[level] == '.' {
			level++
		}
		base := dirOf(file)
		for up := 1; up < level; up++ {
			if base == "" {
				return architecture.Resolution{Unresolved: true}
			}
			base = dirOf(base)
		}
		var parts []string
		if rest := spec[level:]; rest != "" {
			parts = strings.Split(rest, ".")
		}
		if files := under(base, parts); len(files) > 0 {
			return architecture.Resolution{Files: files}
		}
		if len(parts) == 0 && base != "" && repo.Has(base+"/__init__.py") {
			return architecture.Resolution{Files: []string{base + "/__init__.py"}}
		}
		return architecture.Resolution{Unresolved: true}
	}
	parts := strings.Split(spec, ".")
	// The root of the importing file's own package comes first, then the file's folder, then the
	// roots that the manifests show.
	top := dirOf(file)
	for top != "" && repo.Has(top+"/__init__.py") {
		top = dirOf(top)
	}
	roots := append([]string{top, dirOf(file)}, state.roots...)
	local := false
	for at, root := range roots {
		if at > 1 && (root == top || root == dirOf(file)) {
			continue
		}
		if files := under(root, parts); len(files) > 0 {
			return architecture.Resolution{Files: files}
		}
		first := cleanPath(root, parts[0])
		if first != "\x00" && (state.dirs[first] && repo.Has(first+"/__init__.py") || repo.Has(first+".py")) {
			local = true
		}
	}
	if local {
		return architecture.Resolution{Unresolved: true}
	}
	if pythonStandard[parts[0]] {
		return architecture.Resolution{External: "python:stdlib"}
	}
	name := parts[0]
	if distribution, ok := pythonDistributions[name]; ok {
		name = distribution
	}
	return architecture.Resolution{External: "python:" + strings.ToLower(strings.ReplaceAll(name, "_", "-"))}
}
