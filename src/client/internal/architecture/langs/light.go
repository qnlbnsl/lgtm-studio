package langs

import (
	"bytes"
	"path"
	"regexp"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// lightAnalyzer reads Rust, Java, Kotlin, C#, Ruby, PHP and Swift. It reads each line once against
// patterns that are anchored at the start of the line, after comments and strings are made blank.
// It finds imports, the definitions near the top level, plain routes and the starts of programs.
type lightAnalyzer struct{}

func (lightAnalyzer) Languages() []string {
	return []string{
		architecture.LangRust, architecture.LangJava, architecture.LangKotlin, architecture.LangCSharp,
		architecture.LangRuby, architecture.LangPHP, architecture.LangSwift,
	}
}

func (lightAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{}
	if len(content) > maxContent {
		return facts
	}
	guard(facts, func() { analyzeLight(facts, file, language, content) })
	return facts
}

func (lightAnalyzer) Prepare(repo architecture.Repository) []architecture.PackageFact {
	return light.Prepare(repo)
}

func (lightAnalyzer) Resolve(repo architecture.Repository, file string, imp architecture.Import) architecture.Resolution {
	return light.Resolve(repo, file, imp)
}

var lightSpecs = map[string]codeSpec{
	architecture.LangRust:   {slashes: true, block: true, nested: true, quotes: `"'`, multiline: true, char: true, rawHash: true},
	architecture.LangJava:   {slashes: true, block: true, quotes: `"'`, triple: true, char: true},
	architecture.LangKotlin: {slashes: true, block: true, nested: true, quotes: `"'`, triple: true, char: true},
	architecture.LangCSharp: {slashes: true, block: true, quotes: `"'`, triple: true, char: true, verbatim: true},
	architecture.LangRuby:   {hash: true, quotes: `"'`, multiline: true},
	architecture.LangPHP:    {hash: true, slashes: true, block: true, quotes: `"'`, multiline: true, php: true},
	architecture.LangSwift:  {slashes: true, block: true, nested: true, quotes: `"`, triple: true},
}

// maxLightLine is the longest line that is matched against the patterns.
const maxLightLine = 2000

// lightOwner is a type, a module or a group of routes that holds the lines inside its block.
type lightOwner struct {
	name   string
	depth  int
	prefix string
	symbol int
	// end is the last line of the block, in a language with braces.
	end int
	// group is true for a block that is not a type: a group of routes or the body of a function.
	group bool
	// area, csPrefixes and csRouted are the area and the route templates of a controller of C#,
	// and csBase the mount of an abstract or generic controller, whose actions belong to the
	// classes that derive from it.
	area       string
	csPrefixes []string
	csRouted   bool
	csBase     string
}

// lightPending is what the annotations above a definition declared.
type lightPending struct {
	first    int
	route    string
	hasRoute bool
	methods  []string
	entry    string
	consumer string
	// cs are the route templates of C# attributes, csVerbs the verbs of bare verb attributes, area
	// the area, action the name of the action, and nonAction marks a method that is no action.
	cs        []csTemplate
	csVerbs   []string
	area      string
	action    string
	nonAction bool
}

type lightScan struct {
	m      *maskedCode
	b      blocks
	file   string
	lang   string
	f      factSet
	owners []lightOwner
	// pending holds the annotations of the next definition.
	pending lightPending
	braces  bool
	// csGroups are the route groups that a C# file names, by variable, and csMappers the extension
	// methods of the file that map routes onto what they are called on.
	csGroups  map[string]csGroup
	csMappers []csMapper
	// phRouted is set once a Laravel file declares a route. phAPIMount is the mount that withRouting
	// gives the API routes, and phAPIPrefix the apiPrefix that it names, when phAPIPrefixSet.
	phRouted       bool
	phAPIMount     int
	phAPIPrefix    string
	phAPIPrefixSet bool
}

func analyzeLight(facts *architecture.FileFacts, file, language string, content []byte) {
	s := &lightScan{file: file, lang: language, f: newFactSet(facts), braces: language != architecture.LangRuby, phAPIMount: -1}
	s.m = maskCode(content, lightSpecs[language])
	s.b = s.m.blocks()
	pathHints(&s.f, file)
	lower := "/" + strings.ToLower(file)
	if testPath(file) || strings.Contains(lower, "/tests/") || strings.Contains(lower, "/test/") || strings.Contains(lower, "/spec/") {
		s.f.hint("test")
	}
	if bytes.HasPrefix(content, []byte("#!")) {
		s.f.hint("script")
	}
	facts.Doc = s.m.leadingDoc(&s.f)
	count := len(s.m.lines.starts)
	for line := 1; line <= count; line++ {
		code, start := s.m.lineOf(line)
		trimmed := bytes.TrimLeft(code, " \t")
		if len(trimmed) == 0 || len(trimmed) > maxLightLine {
			continue
		}
		indent := len(code) - len(trimmed)
		depth := int(s.b.depth[line])
		if !s.braces {
			depth = indent
		}
		for len(s.owners) > 0 {
			top := s.owners[len(s.owners)-1]
			if s.braces {
				if line <= top.end {
					break
				}
				s.owners = s.owners[:len(s.owners)-1]
				continue
			}
			// In Ruby a block ends at the "end" that stands at the indentation of its first line.
			if depth > top.depth {
				break
			}
			closes := depth == top.depth && rbEnd.Match(trimmed)
			if top.symbol >= 0 && top.symbol < len(facts.Symbols) {
				facts.Symbols[top.symbol].EndLine = line - 1
				if closes {
					facts.Symbols[top.symbol].EndLine = line
				}
			}
			s.owners = s.owners[:len(s.owners)-1]
			if closes {
				break
			}
		}
		at := start + indent
		switch language {
		case architecture.LangRust:
			s.rust(line, trimmed, at, depth)
		case architecture.LangJava, architecture.LangKotlin:
			s.jvm(line, trimmed, at, depth)
		case architecture.LangCSharp:
			s.csharp(line, trimmed, at, depth)
		case architecture.LangRuby:
			s.ruby(line, trimmed, at, depth)
		case architecture.LangPHP:
			s.php(line, trimmed, at, depth)
		case architecture.LangSwift:
			s.swift(line, trimmed, at, depth)
		}
	}
	for at := range facts.Symbols {
		if facts.Symbols[at].EndLine < facts.Symbols[at].Line {
			facts.Symbols[at].EndLine = facts.Symbols[at].Line
		}
	}
	s.texts()
	if language == architecture.LangPHP {
		s.phPage()
	}
	if s.f.onceSeen("hint", "test") {
		// A test starts programs and servers of its own, which are not parts of the product.
		facts.Entries = nil
	}
}

// onceSeen reports whether a key was recorded, without recording it.
func (f *factSet) onceSeen(parts ...string) bool {
	return f.seen[strings.Join(parts, "\x00")]
}

// owner returns the innermost type that holds the current line, or nil.
func (s *lightScan) owner() *lightOwner {
	for at := len(s.owners) - 1; at >= 0; at-- {
		if !s.owners[at].group {
			return &s.owners[at]
		}
	}
	return nil
}

func (s *lightScan) prefix() string {
	if len(s.owners) == 0 {
		return ""
	}
	return s.owners[len(s.owners)-1].prefix
}

// push opens the block of the definition that starts on a line. A definition without a body
// opens nothing.
func (s *lightScan) push(name string, line, depth, symbol int, prefix string, group bool) {
	end := line
	if s.braces {
		if end = s.b.bodyEnd(s.m, line); end == line {
			return
		}
	}
	if len(s.owners) < 64 {
		s.owners = append(s.owners, lightOwner{name: name, depth: depth, prefix: prefix, symbol: symbol, end: end, group: group})
	}
}

// symbol records a definition that starts on a line.
func (s *lightScan) symbol(name, kind string, line int, exported bool, receiver string) int {
	if name == "" || len(s.f.Symbols) >= architecture.MaxSymbols {
		return -1
	}
	first := line
	if s.pending.first > 0 && s.pending.first < line && line-s.pending.first <= 12 {
		first = s.pending.first
	}
	symbol := architecture.Symbol{Name: name, Kind: kind, Line: line, EndLine: line, Exported: exported, Receiver: receiver}
	if s.braces {
		symbol.EndLine = s.b.bodyEnd(s.m, line)
	}
	if comment := s.m.commentBefore(s.m.lines.startOf(first)); comment != "" {
		symbol.Doc = docSentence(comment)
	}
	s.f.Symbols = append(s.f.Symbols, symbol)
	return len(s.f.Symbols) - 1
}

func (s *lightScan) addImport(spec string, line int, alias string, names []string) {
	if spec == "" || len(spec) > 300 || len(s.f.Imports) >= architecture.MaxImports || !validText(spec) {
		return
	}
	s.f.Imports = append(s.f.Imports, architecture.Import{Spec: spec, Line: line, Alias: alias, Names: names})
}

// lineStrings returns the texts of the strings on a line, at most eight.
func (s *lightScan) lineStrings(line int) []string {
	start := s.m.lines.startOf(line)
	end := len(s.m.code)
	if line < len(s.m.lines.starts) {
		end = int(s.m.lines.starts[line])
	}
	var out []string
	for at := s.m.stringAt(start); at >= 0 && at < len(s.m.strings) && int(s.m.strings[at].start) < end && len(out) < 8; at++ {
		out = append(out, s.m.text(at))
	}
	return out
}

func (s *lightScan) httpEndpoint(method, route string, line int, symbol, mount string) {
	if !strings.HasPrefix(route, "/") {
		route = "/" + route
	}
	s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(route), Line: line, Symbol: symbol, Mount: mount})
}

// settle gives what the annotations above a function declared to that function.
func (s *lightScan) settle(name string, line int) {
	pending := s.pending
	s.pending = lightPending{}
	if pending.hasRoute || len(pending.methods) > 0 {
		methods := pending.methods
		if len(methods) == 0 {
			methods = []string{""}
		}
		for _, method := range methods {
			s.httpEndpoint(method, joinRoute(s.prefix(), pending.route), line, name, "")
		}
	}
	if pending.entry != "" {
		s.f.entry(architecture.Entry{Kind: pending.entry, Line: line, Symbol: name, Label: name})
	}
	if pending.consumer != "" {
		s.f.endpoint(architecture.Endpoint{Kind: architecture.KindConsumer, Address: pending.consumer, Line: line, Symbol: name})
	}
}

func (s *lightScan) note(line int) {
	if s.pending.first == 0 {
		s.pending.first = line
	}
}

var verbWords = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "delete": "DELETE", "patch": "PATCH", "head": "HEAD", "options": "OPTIONS",
	"any": "", "match": "", "all": "",
}

// ---- Rust ------------------------------------------------------------------------------

var (
	rsVisible = `(pub(?:\([^)]*\))?\s+)?`
	rsUse     = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?use\s+([^;]+)`)
	rsMod     = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?mod\s+(\w+)\s*(;|\{)`)
	rsExtern  = regexp.MustCompile(`^extern\s+crate\s+(\w+)`)
	rsFn      = regexp.MustCompile(`^` + rsVisible + `(?:default\s+)?(?:const\s+)?(?:async\s+)?(?:unsafe\s+)?(?:extern\s+"[^"]*"\s+)?fn\s+(\w+)`)
	rsType    = regexp.MustCompile(`^` + rsVisible + `(struct|enum|union|trait|type)\s+(\w+)`)
	rsConst   = regexp.MustCompile(`^` + rsVisible + `(?:const|static)\s+(?:mut\s+)?([A-Z_][A-Z0-9_]*)\s*:`)
	rsImpl    = regexp.MustCompile(`^(?:unsafe\s+)?impl(?:<[^>]*>)?\s+(?:!?[\w:<>, ']+\s+for\s+)?([\w:]+)`)
	rsAttr    = regexp.MustCompile(`^#\[(?:\w+::)*(get|post|put|delete|patch|head|options)\(`)
	rsRoute   = regexp.MustCompile(`\.(route|nest)\(`)
	rsHandler = regexp.MustCompile(`\b(get|post|put|delete|patch|head|options)\(\s*([\w:]+)`)
	rsServe   = regexp.MustCompile(`^(?:let\s+\w+\s*=\s*)?(?:axum::serve|HttpServer::new|warp::serve|rocket::build|Server::bind|actix_web::HttpServer::new)\b`)
)

// rsPath is a path of Rust, such as crate::orders::routes.
var rsPath = regexp.MustCompile(`[A-Za-z_]\w*(?:::[A-Za-z_]\w*)*`)

// rsModuleImport returns the index of the module declaration that a path such as admin::routes
// goes through, so that the join step finds the file of the nested router by its module. It
// returns -1, a router of a file in the same folder, for a path of another shape.
func (s *lightScan) rsModuleImport(path string) int {
	parts := strings.Split(path, "::")
	for len(parts) > 0 && (parts[0] == "crate" || parts[0] == "self") {
		parts = parts[1:]
	}
	if len(parts) != 2 {
		return -1
	}
	for at, imp := range s.f.Imports {
		if imp.Spec == "mod "+parts[0] {
			return at
		}
	}
	return -1
}

// rustRoutes reads each .route("/path", get(handler)) and .nest("/prefix", router) of a line of
// Rust. A line may hold several of them in a chain. The code starts at the offset at.
func (s *lightScan) rustRoutes(line int, code []byte, at int) {
	_, symbol := s.enclosing(line)
	for from, steps := 0, 0; from < len(code) && steps < 16; steps++ {
		match := rsRoute.FindSubmatchIndex(code[from:])
		if match == nil {
			return
		}
		open := from + match[1]
		kind := string(code[from+match[2] : from+match[3]])
		// The arguments of this call run to the next call of the chain on the line.
		next := len(code)
		if more := rsRoute.FindIndex(code[open:]); more != nil {
			next = open + more[0]
		}
		from = next
		route, ok := s.m.firstString(at+open, at+open+4)
		if !ok || !strings.HasPrefix(route, "/") {
			continue
		}
		args := code[open:next]
		if kind == "nest" {
			if comma := bytes.IndexByte(args, ','); comma >= 0 && len(s.f.Mounts) < maxMounts {
				if path := string(rsPath.Find(args[comma:])); path != "" {
					s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: lastSegment(path, "::"), Prefix: architecture.NormalAddress(route), Line: line, Import: s.rsModuleImport(path), On: symbol})
				}
			}
			continue
		}
		for _, handler := range rsHandler.FindAllSubmatch(args, 8) {
			s.f.endpoint(architecture.Endpoint{
				Kind: architecture.KindHTTP, Method: verbWords[string(handler[1])], Address: architecture.NormalAddress(route),
				Line: line, Symbol: lastSegment(string(handler[2]), "::"), Mount: symbol,
			})
		}
	}
}

func (s *lightScan) rust(line int, code []byte, at, depth int) {
	switch {
	case code[0] == '#':
		s.note(line)
		if match := rsAttr.FindSubmatch(code); match != nil {
			if texts := s.lineStrings(line); len(texts) > 0 {
				s.pending.route, s.pending.hasRoute = texts[0], true
				s.pending.methods = append(s.pending.methods, verbWords[string(match[1])])
			}
		}
		return
	case code[0] == '.':
		s.rustRoutes(line, code, at)
		return
	}
	if bytes.Contains(code, []byte(".route(")) || bytes.Contains(code, []byte(".nest(")) {
		// Router::new().route("/health", get(health)) on one line.
		s.rustRoutes(line, code, at)
	}
	owner := s.owner()
	inside := owner != nil && depth == owner.depth+1
	if depth > 0 && !inside {
		if rsServe.Match(code) {
			_, symbol := s.enclosing(line)
			s.f.entry(architecture.Entry{Kind: "server", Line: line, Symbol: symbol})
		}
		return
	}
	switch {
	case bytes.HasPrefix(code, []byte("use ")) || bytes.HasPrefix(code, []byte("pub use ")) || bytes.HasPrefix(code, []byte("pub(")) && rsUse.Match(code):
		if match := rsUse.FindSubmatch(code); match != nil {
			text := string(match[1])
			if strings.Count(text, "{") > strings.Count(text, "}") {
				// The list of names runs over several lines, up to the semicolon.
				rest := s.m.code[at:min(at+maxLightLine, len(s.m.code))]
				if end := bytes.IndexByte(rest, ';'); end >= 0 {
					if match = rsUse.FindSubmatch(bytes.ReplaceAll(rest[:end], []byte("\n"), []byte(" "))); match != nil {
						text = string(match[1])
					}
				}
			}
			s.rustUse(strings.TrimSpace(text), line)
		}
	case rsMod.Match(code):
		match := rsMod.FindSubmatch(code)
		if string(match[2]) == ";" {
			s.addImport("mod "+string(match[1]), line, "", nil)
		} else {
			s.push("", line, depth, -1, "", false)
		}
	case rsExtern.Match(code):
		s.addImport(string(rsExtern.FindSubmatch(code)[1]), line, "", nil)
	case rsFn.Match(code):
		match := rsFn.FindSubmatch(code)
		name := string(match[2])
		receiver, kind := "", "function"
		if inside && owner.name != "" {
			receiver, kind = owner.name, "method"
		}
		s.symbol(name, kind, line, len(match[1]) > 0, receiver)
		if name == "main" && depth == 0 {
			s.f.entry(architecture.Entry{Kind: "program", Line: line, Symbol: "main", Label: rustProgram(s.file)})
		}
		s.settle(name, line)
	case rsType.Match(code):
		match := rsType.FindSubmatch(code)
		kind := "type"
		if string(match[2]) == "trait" {
			kind = "interface"
			s.push(string(match[3]), line, depth, -1, "", false)
		}
		s.symbol(string(match[3]), kind, line, len(match[1]) > 0, "")
		s.pending = lightPending{}
	case rsConst.Match(code):
		match := rsConst.FindSubmatch(code)
		s.symbol(string(match[2]), "constant", line, len(match[1]) > 0, "")
		s.pending = lightPending{}
	case rsImpl.Match(code):
		s.push(lastSegment(string(rsImpl.FindSubmatch(code)[1]), "::"), line, depth, -1, "", false)
		s.pending = lightPending{}
	}
}

func lastSegment(name, separator string) string {
	if at := strings.LastIndex(name, separator); at >= 0 {
		return name[at+len(separator):]
	}
	return name
}

// rustProgram names the program of a file of Rust from its place.
func rustProgram(file string) string {
	base := strings.TrimSuffix(path.Base(file), ".rs")
	if base != "main" {
		return base
	}
	folder := path.Dir(file)
	if path.Base(folder) == "src" {
		folder = path.Dir(folder)
	}
	if name := path.Base(folder); name != "." && name != "/" {
		return name
	}
	return "main"
}

// rustUse reads the path of a use declaration.
func (s *lightScan) rustUse(text string, line int) {
	text = strings.TrimSpace(strings.TrimSuffix(text, ";"))
	if brace := strings.IndexByte(text, '{'); brace >= 0 {
		prefix := strings.TrimSuffix(strings.TrimSpace(text[:brace]), "::")
		var names []string
		// A nested list gives its names to the same import: the first part of the path decides
		// where the import leads.
		inner := strings.NewReplacer("{", " ", "}", " ").Replace(text[brace+1:])
		for _, part := range strings.Split(inner, ",") {
			fields := strings.Fields(part)
			if len(fields) > 3 {
				fields = fields[len(fields)-1:]
			}
			if len(fields) == 0 || len(names) >= 60 {
				continue
			}
			name := lastSegment(fields[len(fields)-1], "::")
			if len(fields) == 3 && fields[1] == "as" {
				name = lastSegment(fields[0], "::")
			}
			if name == "self" || name == "" {
				continue
			}
			if len(fields) == 3 && fields[1] == "as" {
				name = fields[2] + "=" + name
			}
			names = append(names, name)
		}
		if prefix != "" {
			s.addImport(prefix, line, "", names)
		}
		return
	}
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return
	}
	name := lastSegment(fields[0], "::")
	if len(fields) == 3 && fields[1] == "as" {
		s.addImport(fields[0], line, "", []string{fields[2] + "=" + name})
		return
	}
	s.addImport(fields[0], line, "", []string{name})
}

// enclosing returns the definition that holds a line: the latest one that started before it and
// has not ended.
func (s *lightScan) enclosing(line int) (int, string) {
	for at, tries := len(s.f.Symbols)-1, 0; at >= 0 && tries < 6; at, tries = at-1, tries+1 {
		if symbol := s.f.Symbols[at]; symbol.Line <= line && symbol.EndLine >= line {
			return at, symbol.Name
		}
	}
	return -1, ""
}

// ---- Java and Kotlin -------------------------------------------------------------------

var (
	jvModifiers = `(?:(?:public|private|protected|internal|abstract|final|static|sealed|data|open|inner|value|expect|actual|non-sealed|strictfp|annotation|enum|fun|companion|synchronized|native|default|override|suspend|inline|operator|infix|tailrec|external|virtual|async|partial|readonly|unsafe|extern|new|file|ref|required)\s+)*`
	jvPackage   = regexp.MustCompile(`^package\s+([\w.]+)`)
	jvImport    = regexp.MustCompile(`^import\s+(?:static\s+)?((?:\w+\.)*\w+(?:\.\*)?)(?:\s+as\s+(\w+))?`)
	jvType      = regexp.MustCompile(`^` + jvModifiers + `(class|interface|enum|record|object|@interface|struct)\s+(\w+)`)
	jvMethod    = regexp.MustCompile(`^` + jvModifiers + `(?:<[^>]+>\s+)?([\w.<>\[\],?]+)\s+(\w+)\s*\(`)
	ktFun       = regexp.MustCompile(`^` + jvModifiers + `fun\s+(?:<[^>]+>\s*)?(?:[\w.<>?, ]+\.)?(\w+)\s*\(`)
	jvAnnot     = regexp.MustCompile(`^@(\w+)`)
	jvMain      = regexp.MustCompile(`^public\s+static\s+void\s+main\s*\(`)
	jvVerb      = regexp.MustCompile(`RequestMethod\.([A-Z]+)`)
	ktRoute     = regexp.MustCompile(`^(get|post|put|delete|patch|head|options|route)\(\s*"`)
	jvTopics    = regexp.MustCompile(`\b(?:topics|queues|destination)\s*=`)
)

var jvNotTypes = map[string]bool{
	"return": true, "new": true, "throw": true, "else": true, "case": true, "assert": true, "yield": true,
	"await": true, "if": true, "for": true, "while": true, "switch": true, "catch": true, "using": true,
	"lock": true, "foreach": true, "do": true, "try": true, "var": true, "val": true, "package": true, "import": true,
}

// annotation reads an annotation of Java or Kotlin, or an attribute of C#, that declares a route,
// a start or a consumer.
func (s *lightScan) annotation(name string, line int, code []byte) {
	s.note(line)
	texts := s.lineStrings(line)
	route := ""
	if len(texts) > 0 {
		route = texts[0]
	}
	switch name {
	case "GetMapping", "PostMapping", "PutMapping", "DeleteMapping", "PatchMapping":
		verb := strings.TrimSuffix(name, "Mapping")
		s.pending.route, s.pending.hasRoute = route, true
		s.pending.methods = append(s.pending.methods, strings.ToUpper(verb))
	case "RequestMapping", "Path", "Route":
		s.pending.route, s.pending.hasRoute = route, true
		for _, verb := range jvVerb.FindAllSubmatch(code, 6) {
			s.pending.methods = append(s.pending.methods, string(verb[1]))
		}
	case "GET", "POST", "PUT", "DELETE", "PATCH", "HEAD", "OPTIONS":
		s.pending.methods = append(s.pending.methods, name)
	case "Test", "ParameterizedTest", "Fact", "Theory", "TestMethod", "TestFixture", "TestClass":
		s.f.hint("test")
	case "SpringBootApplication", "QuarkusMain", "EnableAutoConfiguration":
		s.pending.entry = "server"
	case "Scheduled", "Schedules":
		s.pending.entry = "schedule"
	case "KafkaListener", "RabbitListener", "JmsListener", "SqsListener":
		if jvTopics.Match(code) || len(texts) > 0 {
			s.pending.consumer = route
		}
	}
}

// typeLine records a type and what the annotations above it declared.
func (s *lightScan) typeLine(name, word string, line, depth int, exported bool) {
	kind := "class"
	switch word {
	case "interface", "@interface", "protocol":
		kind = "interface"
	case "enum", "record", "struct":
		kind = "type"
	}
	pending := s.pending
	index := s.symbol(name, kind, line, exported, "")
	s.pending = lightPending{}
	prefix := s.prefix()
	if pending.hasRoute {
		prefix = joinRoute(prefix, "/"+strings.TrimPrefix(pending.route, "/"))
	}
	if pending.entry == "server" {
		s.f.entry(architecture.Entry{Kind: "server", Line: line, Symbol: name, Label: name})
	}
	pushed := len(s.owners)
	s.push(name, line, depth, index, prefix, false)
	if s.lang == architecture.LangCSharp && len(s.owners) > pushed {
		s.csClass(&s.owners[len(s.owners)-1], pending, s.m.lines.startOf(line))
	}
}

func (s *lightScan) jvm(line int, code []byte, at, depth int) {
	kotlin := s.lang == architecture.LangKotlin
	if code[0] == '@' {
		if match := jvAnnot.FindSubmatch(code); match != nil && !bytes.HasPrefix(code, []byte("@interface")) {
			s.annotation(string(match[1]), line, code)
			// An annotation may stand on the line of the definition itself.
			rest := bytes.TrimLeft(code[len(match[0]):], " \t")
			if len(rest) > 0 && rest[0] == '(' {
				if end := bytes.IndexByte(rest, ')'); end >= 0 {
					rest = bytes.TrimLeft(rest[end+1:], " \t")
				} else {
					return
				}
			}
			if len(rest) == 0 || rest[0] == '@' {
				return
			}
			code = rest
		}
	}
	owner := s.owner()
	switch {
	case depth == 0 && bytes.HasPrefix(code, []byte("package ")):
		if match := jvPackage.FindSubmatch(code); match != nil {
			s.f.Package = string(match[1])
		}
		return
	case depth == 0 && bytes.HasPrefix(code, []byte("import ")):
		if match := jvImport.FindSubmatch(code); match != nil {
			spec := string(match[1])
			name := lastSegment(spec, ".")
			var names []string
			switch {
			case name == "*":
			case len(match[2]) > 0:
				names = []string{string(match[2]) + "=" + name}
			default:
				names = []string{name}
			}
			s.addImport(spec, line, "", names)
		}
		return
	}
	if kotlin {
		if match := ktRoute.FindSubmatch(code); match != nil {
			texts := s.lineStrings(line)
			if len(texts) == 0 {
				return
			}
			route := joinRoute(s.prefix(), "/"+strings.TrimPrefix(texts[0], "/"))
			if string(match[1]) == "route" {
				s.push("", line, depth, -1, route, true)
				return
			}
			_, symbol := s.enclosing(line)
			s.httpEndpoint(verbWords[string(match[1])], route, line, symbol, "")
			return
		}
	}
	if owner != nil && depth > owner.depth+1 || owner == nil && depth > 0 {
		return
	}
	if match := jvType.FindSubmatch(code); match != nil {
		exported := !bytes.HasPrefix(code, []byte("private")) && !bytes.Contains(match[0], []byte(" private "))
		s.typeLine(string(match[2]), string(match[1]), line, depth, exported)
		return
	}
	exported := !bytes.HasPrefix(code, []byte("private"))
	receiver, kind := "", "function"
	if owner != nil {
		receiver, kind = owner.name, "method"
	}
	if kotlin {
		if match := ktFun.FindSubmatch(code); match != nil {
			name := string(match[1])
			s.symbol(name, kind, line, exported, receiver)
			if name == "main" && depth == 0 {
				s.f.entry(architecture.Entry{Kind: "program", Line: line, Symbol: "main", Label: strings.TrimSuffix(path.Base(s.file), ".kt")})
			}
			s.settle(name, line)
		}
		return
	}
	if owner == nil {
		return
	}
	if jvMain.Match(code) {
		s.f.entry(architecture.Entry{Kind: "program", Line: line, Symbol: "main", Label: owner.name})
	}
	if match := jvMethod.FindSubmatch(code); match != nil {
		name := string(match[2])
		paren := bytes.IndexByte(code, '(')
		if jvNotTypes[string(match[1])] || jvNotTypes[name] || name == owner.name || paren >= 0 && bytes.IndexByte(code[:paren], '=') >= 0 {
			return
		}
		s.symbol(name, kind, line, exported, receiver)
		s.settle(name, line)
	}
}

// ---- C# --------------------------------------------------------------------------------

var (
	csNamespace = regexp.MustCompile(`^namespace\s+([\w.]+)`)
	csUsing     = regexp.MustCompile(`^(?:global\s+)?using\s+(?:static\s+)?(?:(\w+)\s*=\s*)?([\w.]+)\s*;`)
	csMain      = regexp.MustCompile(`^(?:(?:public|private|internal)\s+)?static\s+(?:async\s+)?[\w<>]+\s+Main\s*\(`)
	csBuilder   = regexp.MustCompile(`^(?:var|[\w.]+)\s+\w+\s*=\s*(?:WebApplication\.CreateBuilder|Host\.CreateDefaultBuilder|WebHost\.CreateDefaultBuilder)\(`)
)

func (s *lightScan) csharp(line int, code []byte, at, depth int) {
	if code[0] == '[' {
		// Attributes may stand on the line of the definition itself.
		if code = s.csAttributes(line, code, at); len(code) == 0 {
			return
		}
	}
	owner := s.owner()
	switch {
	case bytes.HasPrefix(code, []byte("namespace ")):
		if match := csNamespace.FindSubmatch(code); match != nil && s.f.Package == "" {
			s.f.Package = string(match[1])
		}
		return
	case owner == nil && (bytes.HasPrefix(code, []byte("using ")) || bytes.HasPrefix(code, []byte("global using "))):
		if match := csUsing.FindSubmatch(code); match != nil {
			s.addImport(string(match[2]), line, string(match[1]), nil)
		}
		return
	}
	if bytes.Contains(code, []byte("ControllerRoute")) {
		s.csConvention(line, code, at)
	}
	if bytes.Contains(code, []byte("Map")) && s.csRoutes(line, code) {
		return
	}
	if csBuilder.Match(code) {
		_, symbol := s.enclosing(line)
		s.f.entry(architecture.Entry{Kind: "server", Line: line, Symbol: symbol})
		return
	}
	if owner != nil && depth > owner.depth+1 {
		return
	}
	if match := jvType.FindSubmatch(code); match != nil {
		s.typeLine(string(match[2]), string(match[1]), line, depth, !bytes.Contains(match[0], []byte("private ")))
		return
	}
	if owner == nil {
		return
	}
	if csMain.Match(code) {
		s.f.entry(architecture.Entry{Kind: "program", Line: line, Symbol: "Main", Label: owner.name})
	}
	if match := jvMethod.FindSubmatch(code); match != nil {
		name := string(match[2])
		paren := bytes.IndexByte(code, '(')
		if jvNotTypes[string(match[1])] || jvNotTypes[name] || name == owner.name || paren >= 0 && bytes.IndexByte(code[:paren], '=') >= 0 {
			return
		}
		s.symbol(name, "method", line, !bytes.HasPrefix(code, []byte("private")), owner.name)
		pending := s.pending
		s.settle(name, line)
		s.csAction(name, line, pending)
		if bytes.HasPrefix(code, []byte("public ")) && !csStatic.Match(code) {
			s.csConventional(name, line, pending)
		}
	}
}

// ---- Ruby ------------------------------------------------------------------------------

var (
	rbRequire   = regexp.MustCompile(`^require(_relative)?\s*\(?\s*["']`)
	rbType      = regexp.MustCompile(`^(class|module)\s+([A-Z][\w:]*)`)
	rbDef       = regexp.MustCompile(`^def\s+(self\.)?([\w?!=]+)`)
	rbRoute     = regexp.MustCompile(`^(get|post|put|patch|delete|match|root)\s*\(?\s*["']`)
	rbResources = regexp.MustCompile(`^resources?\s+:(\w+)`)
	rbScope     = regexp.MustCompile(`^(?:namespace|scope)\s+:?["']?(\w*)`)
	rbEnd       = regexp.MustCompile(`^end\b`)
	rbOneLine   = regexp.MustCompile(`^def\s+[\w.?!]+\s*(?:\([^)]*\))?\s*=[^=]|[;\s]end\s*$`)
	rbMain      = regexp.MustCompile(`^if\s+(?:__FILE__\s*==\s*\$(?:0|PROGRAM_NAME)|\$(?:0|PROGRAM_NAME)\s*==\s*__FILE__)`)
)

func (s *lightScan) ruby(line int, code []byte, at, indent int) {
	owner := s.owner()
	switch {
	case rbRequire.Match(code):
		texts := s.lineStrings(line)
		if len(texts) == 0 {
			return
		}
		spec := texts[0]
		if bytes.HasPrefix(code, []byte("require_relative")) && !strings.HasPrefix(spec, ".") {
			spec = "./" + spec
		}
		s.addImport(spec, line, "", nil)
	case rbType.Match(code):
		match := rbType.FindSubmatch(code)
		name := string(match[2])
		kind := "class"
		if string(match[1]) == "module" {
			kind = "type"
		}
		index := s.symbol(lastSegment(name, "::"), kind, line, true, "")
		if string(match[1]) == "module" && s.f.Package == "" {
			s.f.Package = name
		}
		s.push(lastSegment(name, "::"), line, indent, index, s.prefix(), false)
	case rbDef.Match(code):
		match := rbDef.FindSubmatch(code)
		name := string(match[2])
		receiver, kind := "", "function"
		if owner != nil {
			receiver, kind = owner.name, "method"
		}
		index := s.symbol(name, kind, line, !strings.HasPrefix(name, "_"), receiver)
		if !rbOneLine.Match(code) {
			s.push(name, line, indent, index, s.prefix(), true)
		}
	case rbRoute.Match(code):
		match := rbRoute.FindSubmatch(code)
		texts := s.lineStrings(line)
		if len(texts) == 0 {
			return
		}
		verb, route, symbol := string(match[1]), texts[0], ""
		if verb == "root" {
			verb, route, symbol = "get", "/", texts[0]
		} else if len(texts) > 1 && strings.Contains(texts[1], "#") {
			symbol = texts[1]
		}
		if strings.Contains(route, "#") && symbol == "" {
			return
		}
		s.httpEndpoint(verbWords[verb], joinRoute(s.prefix(), "/"+strings.TrimPrefix(route, "/")), line, symbol, "")
	case rbResources.Match(code):
		name := string(rbResources.FindSubmatch(code)[1])
		s.httpEndpoint("", joinRoute(s.prefix(), "/"+name), line, name, "")
		if bytes.HasSuffix(bytes.TrimSpace(code), []byte(" do")) {
			s.push("", line, indent, -1, joinRoute(s.prefix(), "/"+name), true)
		}
	case rbScope.Match(code) && bytes.HasSuffix(bytes.TrimSpace(code), []byte(" do")):
		name := string(rbScope.FindSubmatch(code)[1])
		if texts := s.lineStrings(line); name == "" && len(texts) > 0 {
			name = strings.Trim(texts[0], "/")
		}
		s.push("", line, indent, -1, joinRoute(s.prefix(), "/"+name), true)
	case rbMain.Match(code):
		s.f.entry(architecture.Entry{Kind: "program", Line: line, Label: strings.TrimSuffix(path.Base(s.file), ".rb")})
	}
}

// ---- PHP -------------------------------------------------------------------------------

var (
	phNamespace = regexp.MustCompile(`^namespace\s+([\w\\]+)`)
	phUse       = regexp.MustCompile(`^use\s+(?:function\s+|const\s+)?\\?([\w\\]+)(?:\s+as\s+(\w+))?\s*[;,{]`)
	phInclude   = regexp.MustCompile(`^(?:require|include)(?:_once)?\s*\(?\s*(?:__DIR__\s*\.\s*)?["']`)
	phType      = regexp.MustCompile(`^(?:(?:abstract|final|readonly)\s+)*(class|interface|trait|enum)\s+(\w+)`)
	phFunc      = regexp.MustCompile(`^((?:(?:public|private|protected|static|abstract|final)\s+)*)function\s+&?(\w+)\s*\(`)
	phAttr      = regexp.MustCompile(`^#\[Route\(`)
)

func (s *lightScan) php(line int, code []byte, at, depth int) {
	owner := s.owner()
	switch {
	case bytes.HasPrefix(code, []byte("namespace ")):
		if match := phNamespace.FindSubmatch(code); match != nil {
			s.f.Package = string(match[1])
		}
	case owner == nil && bytes.HasPrefix(code, []byte("use ")):
		if match := phUse.FindSubmatch(code); match != nil {
			spec := string(match[1])
			name := lastSegment(spec, `\`)
			if len(match[2]) > 0 {
				name = string(match[2]) + "=" + name
			}
			s.addImport(spec, line, "", []string{name})
		}
	case phInclude.Match(code):
		if texts := s.lineStrings(line); len(texts) > 0 && strings.HasSuffix(texts[0], ".php") {
			spec := texts[0]
			if !strings.HasPrefix(spec, ".") {
				spec = "./" + strings.TrimPrefix(spec, "/")
			}
			// A file of routes required inside a group is mounted under the group's prefix.
			s.phLoad(spec, s.phPrefix(), line)
		}
	case bytes.Contains(code, []byte("api:")) || bytes.Contains(code, []byte("apiPrefix:")):
		s.phRouting(line)
	case phGroupFile.Match(code):
		s.phGroupFileLine(line)
	case phAttr.Match(code):
		s.note(line)
		texts := s.lineStrings(line)
		if len(texts) == 0 {
			return
		}
		s.pending.route, s.pending.hasRoute = texts[0], true
		for _, text := range texts[1:] {
			if pyVerbs[strings.ToUpper(text)] {
				s.pending.methods = append(s.pending.methods, strings.ToUpper(text))
			}
		}
	case phGroup.Match(code):
		s.phGroupLine(line, depth)
	case bytes.HasPrefix(code, []byte("Route::")) && s.phRouteLine(line, at):
	case owner != nil && depth > owner.depth+1 || owner == nil && depth > 0:
	case phType.Match(code):
		match := phType.FindSubmatch(code)
		s.typeLine(string(match[2]), string(match[1]), line, depth, true)
	case phFunc.Match(code):
		match := phFunc.FindSubmatch(code)
		name := string(match[2])
		receiver, kind := "", "function"
		if owner != nil {
			receiver, kind = owner.name, "method"
		}
		s.symbol(name, kind, line, !bytes.Contains(match[1], []byte("private")) && !bytes.Contains(match[1], []byte("protected")), receiver)
		s.settle(name, line)
	}
}

// ---- Swift -----------------------------------------------------------------------------

var (
	swAttrs  = `(?:@\w+(?:\([^)]*\))?\s+)*`
	swAccess = `((?:(?:public|open|internal|private|fileprivate|final|indirect|static|class|override|mutating|nonisolated|convenience|nonmutating)\s+)*)`
	swImport = regexp.MustCompile(`^(?:@\w+\s+)?import\s+(?:(?:class|struct|func|enum|protocol|typealias|var|let)\s+)?([\w.]+)`)
	swType   = regexp.MustCompile(`^` + swAttrs + swAccess + `(class|struct|enum|protocol|actor|extension)\s+(\w+)`)
	swFunc   = regexp.MustCompile(`^` + swAttrs + swAccess + `func\s+(\w+)`)
	swRoute  = regexp.MustCompile(`^\w+\.(get|post|put|delete|patch)\s*[({]`)
	swView   = regexp.MustCompile(`:\s*(?:[\w.]+\s*,\s*)*(?:SwiftUI\.)?View\b`)
	swMain   = regexp.MustCompile(`^@(?:main|UIApplicationMain|NSApplicationMain)\b`)
)

func (s *lightScan) swift(line int, code []byte, at, depth int) {
	owner := s.owner()
	if swMain.Match(code) {
		s.f.entry(architecture.Entry{Kind: "program", Line: line, Label: strings.TrimSuffix(path.Base(s.file), ".swift")})
	}
	switch {
	case depth == 0 && bytes.HasPrefix(bytes.TrimPrefix(code, []byte("@testable ")), []byte("import ")):
		if match := swImport.FindSubmatch(code); match != nil {
			s.addImport(string(match[1]), line, "", nil)
		}
	case swRoute.Match(code):
		match := swRoute.FindSubmatch(code)
		_, symbol := s.enclosing(line)
		// The parts of the address are the strings inside the round brackets of the call.
		texts := s.lineStrings(line)
		count := 0
		if open := bytes.IndexByte(code, '('); open >= 0 && open < bytes.IndexByte(code, '{') || open >= 0 && bytes.IndexByte(code, '{') < 0 {
			if end := bytes.IndexByte(code[open:], ')'); end >= 0 {
				for count < len(texts) && int(s.m.strings[s.m.stringAt(at)+count].start) < at+open+end {
					count++
				}
			}
		}
		s.httpEndpoint(verbWords[string(match[1])], "/"+strings.Join(texts[:count], "/"), line, symbol, "")
	case owner != nil && depth > owner.depth+1 || owner == nil && depth > 0:
	case swType.Match(code):
		match := swType.FindSubmatch(code)
		name, word := string(match[3]), string(match[2])
		exported := !bytes.Contains(match[1], []byte("private"))
		if word == "extension" {
			s.push(name, line, depth, -1, "", false)
			return
		}
		kind := "class"
		switch {
		case swView.Match(code):
			kind = "component"
		case word == "protocol":
			kind = "interface"
		case word == "enum" || word == "struct":
			kind = "type"
		}
		s.push(name, line, depth, s.symbol(name, kind, line, exported, ""), "", false)
	case swFunc.Match(code):
		match := swFunc.FindSubmatch(code)
		receiver, kind := "", "function"
		if owner != nil {
			receiver, kind = owner.name, "method"
		}
		s.symbol(string(match[2]), kind, line, !bytes.Contains(match[1], []byte("private")), receiver)
	}
	if depth == 0 && path.Base(s.file) == "main.swift" {
		s.f.entry(architecture.Entry{Kind: "program", Line: 1, Label: path.Base(path.Dir(s.file))})
	}
}

// ---- strings ---------------------------------------------------------------------------

// lightPrograms are the calls that start a program, by language.
var lightPrograms = map[string]bool{
	"Command::new": true, "process::Command::new": true, "std::process::Command::new": true, "tokio::process::Command::new": true,
	"ProcessBuilder": true, "exec": true, "Runtime.getRuntime().exec": true, "Process.Start": true, "ProcessStartInfo": true,
	"system": true, "spawn": true, "Process.spawn": true, "Open3.capture2": true, "Open3.capture3": true, "IO.popen": true,
	"shell_exec": true, "passthru": true, "proc_open": true, "popen": true, "Kernel.system": true,
}

// texts reads the strings of the file for hosts, programs and SQL (Structured Query Language).
func (s *lightScan) texts() {
	symbols := s.f.Symbols
	next := 0
	current := -1
	for at := range s.m.strings {
		span := s.m.strings[at]
		if span.end-span.start < 3 {
			continue
		}
		line := s.m.lines.line(int(span.start))
		for next < len(symbols) && symbols[next].Line <= line {
			current = next
			next++
		}
		name := ""
		for back, tries := current, 0; back >= 0 && tries < 4; back, tries = back-1, tries+1 {
			if symbols[back].EndLine >= line {
				name = symbols[back].Name
				break
			}
		}
		text := s.m.text(at)
		if text == "" {
			continue
		}
		if hasScheme(text) {
			s.f.host(text, line, name)
			continue
		}
		if span.end-span.start <= 200 {
			if callee := s.m.callee(at); callee != "" && (lightPrograms[callee] || strings.HasSuffix(callee, "Command::new")) {
				s.f.program(text, line, name)
				continue
			}
		}
		if len(text) >= 12 {
			s.f.sql(text, line, name)
		}
	}
}

// ---- shell -----------------------------------------------------------------------------

// shellAnalyzer reads a shell script for its leading comment only.
type shellAnalyzer struct{}

func (shellAnalyzer) Languages() []string { return []string{architecture.LangShell} }

func (shellAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{Hints: []string{"script"}}
	if len(content) > maxContent {
		return facts
	}
	guard(facts, func() {
		head := content
		if len(head) > 8<<10 {
			head = head[:8<<10]
		}
		var comment []string
		for _, line := range strings.Split(string(head), "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "#!"):
			case strings.HasPrefix(line, "#"):
				if directiveComment(line) {
					if len(comment) > 0 {
						facts.Doc = docSentence(strings.Join(comment, "\n"))
						return
					}
					continue
				}
				comment = append(comment, line)
			case line == "" && len(comment) == 0:
			default:
				facts.Doc = docSentence(strings.Join(comment, "\n"))
				return
			}
		}
		facts.Doc = docSentence(strings.Join(comment, "\n"))
	})
	return facts
}
