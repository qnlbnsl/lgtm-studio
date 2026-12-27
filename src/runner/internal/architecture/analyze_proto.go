package architecture

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

// protoAnalyzer reads Protocol Buffers files. It also resolves their imports.
type protoAnalyzer struct {
	// byBase lists the proto files of the checkout by their base name.
	byBase map[string][]string
}

func init() { Register(&protoAnalyzer{}) }

// Languages implements Analyzer.
func (*protoAnalyzer) Languages() []string { return []string{LangProto} }

// protoToken is one word, text or sign of a proto file.
type protoToken struct {
	text string
	line int
	// doc is the comment that ends on the line before the token, or on its own line.
	doc string
	// quoted is true for a text in quotation marks.
	quoted bool
}

// protoTokens cuts a proto file into tokens and gives each the comment in front of it.
func protoTokens(content []byte) []protoToken {
	var tokens []protoToken
	line := 1
	var comment []string
	commentEnd := 0
	take := func(text string, quoted bool) {
		token := protoToken{text: text, line: line, quoted: quoted}
		if len(comment) > 0 && commentEnd >= line-1 {
			token.doc = strings.Join(comment, " ")
		}
		comment = nil
		tokens = append(tokens, token)
	}
	for i := 0; i < len(content); {
		c := content[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '/' && i+1 < len(content) && content[i+1] == '/':
			end := i
			for end < len(content) && content[end] != '\n' {
				end++
			}
			text := strings.TrimSpace(strings.TrimLeft(string(content[i:end]), "/"))
			if commentEnd < line-1 {
				comment = nil
			}
			// A comment after code on the same line belongs to that code and not to the next token.
			if len(tokens) == 0 || tokens[len(tokens)-1].line != line {
				comment = append(comment, text)
				commentEnd = line
			}
			i = end
		case c == '/' && i+1 < len(content) && content[i+1] == '*':
			end := i + 2
			start := line
			for end+1 < len(content) && !(content[end] == '*' && content[end+1] == '/') {
				if content[end] == '\n' {
					line++
				}
				end++
			}
			text := string(content[i+2 : min(end, len(content))])
			var parts []string
			for _, part := range strings.Split(text, "\n") {
				parts = append(parts, strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(part), "*")))
			}
			if len(tokens) == 0 || tokens[len(tokens)-1].line != start {
				comment = []string{strings.TrimSpace(strings.Join(parts, " "))}
				commentEnd = line
			}
			i = min(end+2, len(content))
		case c == '"' || c == '\'':
			end := i + 1
			for end < len(content) && content[end] != c && content[end] != '\n' {
				if content[end] == '\\' {
					end++
				}
				end++
			}
			take(string(content[i+1:min(end, len(content))]), true)
			i = min(end+1, len(content))
		case c == '_' || c == '.' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-':
			end := i
			for end < len(content) {
				d := content[end]
				if d == '_' || d == '.' || d >= 'a' && d <= 'z' || d >= 'A' && d <= 'Z' || d >= '0' && d <= '9' || d == '-' {
					end++
					continue
				}
				break
			}
			take(string(content[i:end]), false)
			i = end
		default:
			take(string(content[i:i+1]), false)
			i++
		}
	}
	return tokens
}

var protoScalars = map[string]bool{
	"double": true, "float": true, "int32": true, "int64": true, "uint32": true, "uint64": true, "sint32": true,
	"sint64": true, "fixed32": true, "fixed64": true, "sfixed32": true, "sfixed64": true, "bool": true,
	"string": true, "bytes": true, "map": true, "group": true,
}

// protoParser walks the tokens of one file.
type protoParser struct {
	tokens  []protoToken
	at      int
	facts   *FileFacts
	pkg     string
	local   map[string]bool
	pending []Use
}

func (p *protoParser) peek() *protoToken {
	if p.at < len(p.tokens) {
		return &p.tokens[p.at]
	}
	return nil
}

func (p *protoParser) next() *protoToken {
	token := p.peek()
	if token != nil {
		p.at++
	}
	return token
}

// skipStatement moves past the next semicolon, or past a block in braces that comes first.
func (p *protoParser) skipStatement() {
	for token := p.next(); token != nil; token = p.next() {
		if token.quoted {
			continue
		}
		switch token.text {
		case ";":
			return
		case "{":
			p.skipBlock()
			return
		}
	}
}

// skipBlock moves past the brace that closes the block whose opening brace was just read.
func (p *protoParser) skipBlock() int {
	depth := 1
	last := 0
	for token := p.next(); token != nil; token = p.next() {
		last = token.line
		if token.quoted {
			continue
		}
		switch token.text {
		case "{":
			depth++
		case "}":
			depth--
			if depth == 0 {
				return last
			}
		}
	}
	return last
}

func (p *protoParser) symbol(symbol Symbol) int {
	if len(p.facts.Symbols) >= MaxSymbols {
		return -1
	}
	symbol.Doc = cutDoc(FirstSentence(symbol.Doc), 200)
	p.facts.Symbols = append(p.facts.Symbols, symbol)
	return len(p.facts.Symbols) - 1
}

// typeUse remembers that a definition names a type. The uses of types of this file are dropped
// when the whole file is read.
func (p *protoParser) typeUse(symbol int, name string, line int) {
	name = strings.TrimPrefix(name, ".")
	if name == "" || protoScalars[name] || strings.HasPrefix(name, "google.protobuf.") {
		return
	}
	p.pending = append(p.pending, Use{Symbol: symbol, Line: line, Import: UseSamePackage, Name: name})
}

func (p *protoParser) file() {
	for token := p.next(); token != nil; token = p.next() {
		if token.quoted {
			continue
		}
		switch token.text {
		case "package":
			if name := p.next(); name != nil {
				p.pkg = name.text
				p.facts.Package = name.text
			}
			p.skipStatement()
		case "import":
			spec := p.next()
			if spec != nil && !spec.quoted {
				spec = p.next()
			}
			if spec != nil && spec.quoted && len(p.facts.Imports) < MaxImports {
				p.facts.Imports = append(p.facts.Imports, Import{Spec: spec.text, Line: spec.line})
			}
			p.skipStatement()
		case "message":
			p.message("", token)
		case "enum":
			p.enum("", token)
		case "service":
			p.service(token)
		case ";":
		default:
			p.skipStatement()
		}
	}
}

func (p *protoParser) enum(outer string, keyword *protoToken) {
	name := p.next()
	if name == nil {
		return
	}
	full := name.text
	if outer != "" {
		full = outer + "." + name.text
	}
	p.local[full] = true
	p.local[name.text] = true
	index := p.symbol(Symbol{Name: full, Kind: "type", Line: keyword.line, Exported: true, Doc: keyword.doc})
	if open := p.next(); open != nil && open.text == "{" {
		end := p.skipBlock()
		if index >= 0 {
			p.facts.Symbols[index].EndLine = end
		}
	}
}

func (p *protoParser) message(outer string, keyword *protoToken) {
	name := p.next()
	if name == nil {
		return
	}
	full := name.text
	if outer != "" {
		full = outer + "." + name.text
	}
	p.local[full] = true
	p.local[name.text] = true
	index := p.symbol(Symbol{Name: full, Kind: "message", Line: keyword.line, Exported: true, Doc: keyword.doc})
	if open := p.next(); open == nil || open.text != "{" {
		return
	}
	end := p.fields(full, index, false)
	if index >= 0 {
		p.facts.Symbols[index].EndLine = end
	}
}

// fields reads the body of a message or of a oneof up to its closing brace, and returns the line
// of that brace.
func (p *protoParser) fields(message string, symbol int, oneof bool) int {
	for token := p.next(); token != nil; token = p.next() {
		if token.quoted {
			continue
		}
		switch token.text {
		case "}":
			return token.line
		case ";":
		case "message":
			p.message(message, token)
		case "enum":
			p.enum(message, token)
		case "oneof":
			p.next()
			if open := p.next(); open != nil && open.text == "{" {
				p.fields(message, symbol, true)
			}
		case "option", "reserved", "extensions", "extend":
			p.skipStatement()
		case "map":
			// map<Key, Value> name = 1;
			for inner := p.next(); inner != nil && inner.text != ">"; inner = p.next() {
				if inner.text != "<" && inner.text != "," {
					p.typeUse(symbol, inner.text, inner.line)
				}
			}
			p.skipStatement()
		default:
			typeToken := token
			if token.text == "repeated" || token.text == "optional" || token.text == "required" {
				typeToken = p.next()
			}
			if typeToken == nil {
				return 0
			}
			field := p.next()
			if field == nil {
				return 0
			}
			p.typeUse(symbol, typeToken.text, typeToken.line)
			if oneof && field.text != "=" && len(p.facts.Endpoints) < MaxEndpoints {
				address := message + "." + field.text
				if p.pkg != "" {
					address = p.pkg + "." + address
				}
				p.facts.Endpoints = append(p.facts.Endpoints, Endpoint{
					Kind: KindMessage, Address: address, Line: typeToken.line, Declared: true,
					Keys: p.messageKeys(message + "_" + field.text), Doc: cutDoc(FirstSentence(token.doc), 200),
				})
			}
			p.skipStatement()
		}
	}
	return 0
}

func (p *protoParser) service(keyword *protoToken) {
	name := p.next()
	if name == nil {
		return
	}
	index := p.symbol(Symbol{Name: name.text, Kind: "service", Line: keyword.line, Exported: true, Doc: keyword.doc})
	if open := p.next(); open == nil || open.text != "{" {
		return
	}
	for token := p.next(); token != nil; token = p.next() {
		if token.quoted {
			continue
		}
		switch token.text {
		case "}":
			if index >= 0 {
				p.facts.Symbols[index].EndLine = token.line
			}
			return
		case "rpc":
			method := p.next()
			if method == nil {
				return
			}
			var types []string
			// rpc Name(stream? In) returns (stream? Out)
			for inner := p.peek(); inner != nil && inner.text != ";" && inner.text != "{"; inner = p.peek() {
				p.next()
				switch inner.text {
				case "(", ")", "returns", "stream":
				default:
					types = append(types, inner.text)
				}
			}
			methodIndex := p.symbol(Symbol{Name: method.text, Kind: "method", Line: token.line, EndLine: method.line, Exported: true, Doc: token.doc, Receiver: name.text})
			input := ""
			for i, typeName := range types {
				if i == 0 {
					input = typeName
				}
				p.typeUse(methodIndex, typeName, method.line)
			}
			service := name.text
			if p.pkg != "" {
				service = p.pkg + "." + name.text
			}
			if len(p.facts.Endpoints) < MaxEndpoints {
				keys := []string{}
				if input != "" {
					keys = append(keys, RPCInputKey(input))
				}
				keys = append(keys, RPCMethodKey(method.text), RPCServiceKey(name.text, method.text), RPCStemKey(name.text, method.text))
				p.facts.Endpoints = append(p.facts.Endpoints, Endpoint{
					Kind: KindRPC, Address: "/" + service + "/" + method.text, Line: token.line, Declared: true,
					Keys: keys, Doc: cutDoc(FirstSentence(token.doc), 200),
				})
			}
			p.skipStatement()
		case "option":
			p.skipStatement()
		}
	}
}

// Analyze implements Analyzer.
func (*protoAnalyzer) Analyze(_, _ string, content []byte) *FileFacts {
	facts := &FileFacts{}
	tokens := protoTokens(content)
	if len(tokens) == 0 {
		return facts
	}
	facts.Doc = FirstSentence(tokens[0].doc)
	parser := &protoParser{tokens: tokens, facts: facts, local: map[string]bool{}}
	parser.file()
	seen := map[string]bool{}
	for _, use := range parser.pending {
		name := use.Name
		// The package in front of a name is dropped: `shop.v1.Order` and `Order` name one message.
		parts := strings.Split(name, ".")
		for len(parts) > 1 && parts[0] != "" && parts[0][0] >= 'a' && parts[0][0] <= 'z' {
			parts = parts[1:]
		}
		name = strings.Join(parts, ".")
		if name == "" || parser.local[name] || parser.local[use.Name] || len(facts.Uses) >= MaxUses {
			continue
		}
		key := name + "\x00" + string(rune(use.Symbol+1))
		if seen[key] {
			continue
		}
		seen[key] = true
		use.Name = name
		facts.Uses = append(facts.Uses, use)
	}
	return facts
}

// Generated Go, Python and JavaScript bindings name their input in a header.
var protoHeader = regexp.MustCompile(`(?m)^(?://|#)[ \t]*(?:[Ss]ource:|@generated from file)[ \t]+([^\s]+\.proto)(?:\s|$)`)

func generatedProtoSource(content []byte) string {
	if m := protoHeader.FindSubmatch(content[:min(len(content), 16<<10)]); m != nil {
		return string(m[1])
	}
	return ""
}

// resolveContracts starts at product contracts and generated bindings. Only these
// roots and their transitive imports can establish a source inside a draft folder.
// An unqualified suffix must identify a single draft and no ordinary source.
func resolveContracts(files []*scanFile) {
	byBase := map[string][]*scanFile{}
	byPath := map[string]*scanFile{}
	var queue []string
	for _, f := range files {
		if f.protoSource != "" && !importpaths.InDraftFolder(f.rec.Path) {
			queue = append(queue, f.protoSource)
		}
		if f.language != LangProto {
			continue
		}
		byPath[f.rec.Path] = f
		base := path.Base(f.rec.Path)
		byBase[base] = append(byBase[base], f)
	}
	for _, f := range files {
		if f.category != catCode || f.facts == nil {
			continue
		}
		for _, imp := range f.facts.Imports {
			if f.language == LangProto {
				queue = append(queue, imp.Spec)
			} else if strings.HasSuffix(imp.Spec, ".proto") && (strings.HasPrefix(imp.Spec, "./") || strings.HasPrefix(imp.Spec, "../")) {
				// A relative import in product code must point to the exact file.
				name := path.Join(path.Dir(f.rec.Path), imp.Spec)
				if byPath[name] != nil {
					queue = append(queue, name)
				}
			}
		}
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		spec := queue[0]
		queue = queue[1:]
		if seen[spec] {
			continue
		}
		seen[spec] = true
		draft := byPath[spec]
		if draft == nil {
			for _, f := range byBase[path.Base(spec)] {
				if !strings.HasSuffix(f.rec.Path, "/"+spec) {
					continue
				}
				if draft != nil {
					draft = nil
					break
				}
				draft = f
			}
		}
		if draft == nil || draft.category != catDocumentation || draft.facts == nil {
			continue
		}
		draft.category = catCode
		draft.hints = append(draft.hints, importpaths.ContractSource)
		for _, imp := range draft.facts.Imports {
			queue = append(queue, imp.Spec)
		}
	}
	for _, f := range files {
		if f.language == LangProto && f.category == catDocumentation {
			f.draft, f.facts = f.facts, nil
		}
	}
}

// Prepare implements Resolver. It lists the proto files by their base names.
func (a *protoAnalyzer) Prepare(repo Repository) []PackageFact {
	a.byBase = map[string][]string{}
	for _, name := range repo.Files() {
		if strings.HasSuffix(name, ".proto") && (!importpaths.DocumentationSource(name) || repo.Facts(name) != nil) {
			a.byBase[path.Base(name)] = append(a.byBase[path.Base(name)], name)
		}
	}
	return nil
}

// Resolve implements Resolver. An import names a file by the end of its path. Of several files
// with that end, the one nearest to the importing file is meant.
func (a *protoAnalyzer) Resolve(_ Repository, name string, imp Import) Resolution {
	var candidates []string
	for _, candidate := range a.byBase[path.Base(imp.Spec)] {
		if candidate == imp.Spec {
			return Resolution{Files: []string{candidate}}
		}
		if strings.HasSuffix(candidate, "/"+imp.Spec) {
			candidates = append(candidates, candidate)
		}
	}
	if len(candidates) == 0 {
		folder := path.Dir(imp.Spec)
		if folder == "." {
			folder = imp.Spec
		}
		return Resolution{External: "proto:" + folder}
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := commonPrefix(candidates[i], name), commonPrefix(candidates[j], name)
		if a != b {
			return a > b
		}
		return candidates[i] < candidates[j]
	})
	return Resolution{Files: candidates[:1]}
}

// commonPrefix counts the leading bytes that two paths share.
func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// messageKeys returns the key of one arm of a oneof and the key of the package that declares it.
func (p *protoParser) messageKeys(name string) []string {
	keys := []string{MessageKey(name)}
	if p.pkg != "" {
		keys = append(keys, PackageKey(p.pkg))
	}
	return keys
}
