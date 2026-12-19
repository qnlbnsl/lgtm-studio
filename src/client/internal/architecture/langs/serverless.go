package langs

import (
	"path"
	"regexp"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// The Serverless Framework declares endpoints in its configuration, not in code. Each function of
// serverless.yml names its handler, such as `handler: src/orders.create`, which is the export create
// of the file src/orders, and lists the events that reach it. An event `http` of an API Gateway REST
// API names a path and a method, and an event `httpApi` of an HTTP API names both in one text, such
// as 'GET /orders/{id}'. The reader below is a small reader of YAML by indentation: it knows block
// maps, lists, quotes, comments, the flow map { path: x, method: y }, anchors, aliases and merges
// with <<. A tag such as !Ref stays text. A variable such as
// ${self:custom.base} in an address stands for one part of it.
//
// A configuration may take its functions from other files with ${file(./functions.yml)} or
// ${file(./functions.yml):functions}. The analyzer reads one file at a time, so it records what a
// file holds and where, and the join step follows the inclusions from each configuration. Every
// YAML file outside test folders that holds functions with web events, or an inclusion, records
// them:
//   - The routes of a function at the key path P carry the mount ServerlessFunction+P, such as
//     "serverless-fn:functions.createOrder". A file that is itself one function has the key path "".
//     A function in a list of maps of functions takes the key path of the list.
//   - An inclusion at the key path P is a mount named ServerlessInclude+P, whose Prefix is the
//     included file as written and whose On is the key that it selects.
//   - A configuration states the mount ServerlessConfig.
// Each route names the handler's file as its Owner, relative to the folder of the configuration.

// serverlessAnalyzer reads the configurations of the Serverless Framework and the YAML files that
// they may include.
type serverlessAnalyzer struct{}

func (serverlessAnalyzer) Languages() []string { return []string{architecture.LangYAML} }

// serverlessConfig is the name of a configuration of the Serverless Framework, such as
// serverless.yml or serverless-api.yaml.
var serverlessConfig = regexp.MustCompile(`(?i)^serverless[\w.-]*\.ya?ml$`)

// sampleFolder is a folder of tests or samples, whose configurations describe no real endpoints.
var sampleFolder = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|specs?|e2e|fixtures?)/`)

func (serverlessAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{}
	if testPath(file) || sampleFolder.MatchString(file) || len(content) > maxContent {
		return facts
	}
	config := serverlessConfig.MatchString(path.Base(file))
	// Most YAML files hold no functions: a cheap look decides before the file is read.
	text := string(content)
	if !config && !strings.Contains(text, "${file(") && !(strings.Contains(text, "handler") && strings.Contains(text, "http")) {
		return facts
	}
	guard(facts, func() {
		f := newFactSet(facts)
		if config {
			facts.Mounts = append(facts.Mounts, architecture.Mount{Name: architecture.ServerlessConfig, Import: architecture.MountLocal})
		}
		lines := yamlLines(content)
		reader := &yamlReader{lines: lines, anchors: map[string]*yamlNode{}}
		root, _ := reader.block(0, 0)
		walkServerless(&f, root, "", 0)
	})
	return facts
}

// yamlLine is one line of YAML without its comment: its indentation and its text. A list item
// "- key: value" is a line "-" and a line "key: value" one column further in.
type yamlLine struct {
	indent int
	text   string
	line   int
}

func yamlLines(content []byte) []yamlLine {
	var out []yamlLine
	for number, raw := range strings.Split(string(content), "\n") {
		raw = strings.ReplaceAll(strings.TrimRight(raw, "\r"), "\t", "  ")
		raw = strings.TrimRight(yamlUncomment(raw), " ")
		text := strings.TrimLeft(raw, " ")
		if text == "" || text == "---" || text == "..." {
			continue
		}
		indent := len(raw) - len(text)
		for text == "-" || strings.HasPrefix(text, "- ") {
			out = append(out, yamlLine{indent: indent, text: "-", line: number + 1})
			rest := strings.TrimPrefix(text, "-")
			trimmed := strings.TrimLeft(rest, " ")
			indent += 1 + len(rest) - len(trimmed)
			text = trimmed
		}
		if text != "" {
			out = append(out, yamlLine{indent: indent, text: text, line: number + 1})
		}
		if len(out) > 200000 {
			break
		}
	}
	return out
}

// yamlUncomment removes a comment: a # at the start or after a space, outside quotes.
func yamlUncomment(line string) string {
	var quote byte
	for at := 0; at < len(line); at++ {
		c := line[at]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '#' && (at == 0 || line[at-1] == ' '):
			return line[:at]
		}
	}
	return line
}

// yamlPair splits "key: value" into its key and its value, without quotes. It reports false for
// a line that is not a pair.
func yamlPair(text string) (key, value string, ok bool) {
	at := strings.Index(text, ": ")
	if strings.HasSuffix(text, ":") && (at < 0 || at == len(text)-1) {
		at = len(text) - 1
	}
	if at <= 0 {
		return "", "", false
	}
	return yamlUnquote(text[:at]), yamlUnquote(strings.TrimSpace(text[at+1:])), true
}

func yamlUnquote(text string) string {
	text = strings.TrimSpace(text)
	if len(text) >= 2 && (text[0] == '"' || text[0] == '\'') && text[len(text)-1] == text[0] {
		return text[1 : len(text)-1]
	}
	return text
}

// yamlFlow reads a flow map such as { path: orders, method: get }.
func yamlFlow(text string) map[string]string {
	if !strings.HasPrefix(text, "{") || !strings.HasSuffix(text, "}") {
		return nil
	}
	out := map[string]string{}
	for _, part := range strings.Split(text[1:len(text)-1], ",") {
		if key, value, ok := yamlPair(strings.TrimSpace(part)); ok {
			out[key] = value
		}
	}
	return out
}

// yamlNode is a value of YAML: a text, a map or a list.
type yamlNode struct {
	line   int
	text   string
	keys   []string
	values []*yamlNode
	items  []*yamlNode
}

// get returns the value of a key of a map, or nil.
func (n *yamlNode) get(key string) *yamlNode {
	if n == nil {
		return nil
	}
	for at, name := range n.keys {
		if name == key {
			return n.values[at]
		}
	}
	return nil
}

// maxYAMLDepth bounds the nesting that the reader follows.
const maxYAMLDepth = 40

// yamlReader reads blocks of YAML lines and remembers the anchors that they name, such as
// `defaults: &defaults`, so that an alias such as `*defaults`, and a merge such as
// `<<: *defaults`, stand for the value that the anchor names.
type yamlReader struct {
	lines   []yamlLine
	anchors map[string]*yamlNode
}

// set gives a key of a map a value, in place of a value that the key has.
func (n *yamlNode) set(key string, value *yamlNode) {
	for at, name := range n.keys {
		if name == key {
			n.values[at] = value
			return
		}
	}
	n.keys = append(n.keys, key)
	n.values = append(n.values, value)
}

// alias returns the value that an alias such as *defaults names, or nil for a text that is no alias.
func (r *yamlReader) alias(text string, line int) *yamlNode {
	if !strings.HasPrefix(text, "*") || len(text) < 2 || strings.ContainsAny(text, " ,") {
		return nil
	}
	if found := r.anchors[text[1:]]; found != nil {
		return found
	}
	return &yamlNode{line: line}
}

// anchor splits an anchor such as &defaults from the start of a value.
func yamlAnchor(value string) (name, rest string) {
	if !strings.HasPrefix(value, "&") {
		return "", value
	}
	name, rest, _ = strings.Cut(value[1:], " ")
	return name, strings.TrimSpace(rest)
}

// scalar reads the value of a key that stands on the key's line: an alias, a flow map or a text.
func (r *yamlReader) scalar(value string, line int) *yamlNode {
	if found := r.alias(value, line); found != nil {
		return found
	}
	child := &yamlNode{line: line, text: value}
	if flow := yamlFlow(value); flow != nil {
		child.text = ""
		for name, inner := range flow {
			child.set(name, r.scalar(inner, line))
		}
	}
	return child
}

// block reads the block of lines that starts at the line at and has its indentation, and returns
// it with the index of the first line after it.
func (r *yamlReader) block(at, depth int) (*yamlNode, int) {
	lines := r.lines
	node := &yamlNode{}
	if at >= len(lines) {
		return node, at
	}
	indent := lines[at].indent
	node.line = lines[at].line
	if depth > maxYAMLDepth {
		for at < len(lines) && lines[at].indent >= indent {
			at++
		}
		return node, at
	}
	if _, _, pair := yamlPair(lines[at].text); !pair && lines[at].text != "-" {
		// A text, such as an item of a list that is an inclusion or an alias.
		text := yamlUnquote(lines[at].text)
		for at++; at < len(lines) && lines[at].indent > indent; at++ {
		}
		if found := r.alias(text, node.line); found != nil {
			return found, at
		}
		node.text = text
		return node, at
	}
	if lines[at].text == "-" {
		for at < len(lines) && lines[at].indent == indent && lines[at].text == "-" {
			item := &yamlNode{line: lines[at].line}
			at++
			if at < len(lines) && lines[at].indent > indent {
				item, at = r.block(at, depth+1)
			}
			node.items = append(node.items, item)
		}
		return node, at
	}
	for at < len(lines) && lines[at].indent == indent && lines[at].text != "-" {
		key, value, ok := yamlPair(lines[at].text)
		line := lines[at].line
		at++
		if !ok {
			// A text on a line of its own, which a map of functions does not hold.
			continue
		}
		anchor, value := yamlAnchor(value)
		var child *yamlNode
		switch {
		case value != "":
			child = r.scalar(value, line)
		case at < len(lines) && (lines[at].indent > indent || lines[at].indent == indent && lines[at].text == "-"):
			child, at = r.block(at, depth+1)
		default:
			child = &yamlNode{line: line}
		}
		if anchor != "" && len(r.anchors) < 1000 {
			r.anchors[anchor] = child
		}
		if key == "<<" {
			// A merge gives the map the keys of the named maps that it does not have yet.
			sources := []*yamlNode{child}
			if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
				sources = sources[:0]
				for _, name := range strings.Split(value[1:len(value)-1], ",") {
					if found := r.alias(strings.TrimSpace(name), line); found != nil {
						sources = append(sources, found)
					}
				}
			}
			for _, source := range sources {
				for k, name := range source.keys {
					if node.get(name) == nil {
						node.set(name, source.values[k])
					}
				}
			}
			continue
		}
		node.set(key, child)
	}
	// Lines that are deeper than the map without a key above them belong to nothing.
	for at < len(lines) && lines[at].indent > indent {
		at++
	}
	return node, at
}

// serverlessFunctionLike reports whether a map is a function: it names a handler.
func serverlessFunctionLike(node *yamlNode) bool {
	handler := node.get("handler")
	return handler != nil && handler.text != ""
}

// serverlessFileRef reads ${file(./other.yml)} or ${file(./other.yml):key}, with or without quotes
// around the path, and an optional fallback after a comma. It returns the path and the key.
func serverlessFileRef(text string) (target, key string, ok bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "${file(") || !strings.HasSuffix(text, "}") {
		return "", "", false
	}
	inner := text[len("${file(") : len(text)-1]
	closing := strings.IndexByte(inner, ')')
	if closing < 0 {
		return "", "", false
	}
	target = strings.Trim(strings.TrimSpace(inner[:closing]), `'"`)
	rest := inner[closing+1:]
	if comma := strings.IndexByte(rest, ','); comma >= 0 {
		rest = rest[:comma]
	}
	rest = strings.TrimSpace(rest)
	if rest != "" {
		if rest[0] != ':' {
			return "", "", false
		}
		key = rest[1:]
		for _, c := range key {
			if !(c == '.' || c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
				return "", "", false
			}
		}
	}
	lower := strings.ToLower(target)
	if target == "" || !strings.HasSuffix(lower, ".yml") && !strings.HasSuffix(lower, ".yaml") {
		return "", "", false
	}
	return target, key, true
}

// maxServerlessKeyDepth bounds the key paths at which functions and inclusions are recorded.
const maxServerlessKeyDepth = 4

// walkServerless records the functions and the inclusions of a value at a key path.
func walkServerless(f *factSet, node *yamlNode, keyPath string, depth int) {
	if node == nil || depth > maxServerlessKeyDepth {
		return
	}
	include := func(value *yamlNode, at string) {
		if target, key, ok := serverlessFileRef(value.text); ok && len(f.Mounts) < maxMounts {
			f.Mounts = append(f.Mounts, architecture.Mount{
				Name: architecture.ServerlessInclude + at, Prefix: target, On: key, Line: value.line, Import: architecture.MountLocal,
			})
		}
	}
	for _, item := range node.items {
		// A list of maps of functions, or of inclusions, stands where one map would.
		include(item, keyPath)
		walkServerless(f, item, keyPath, depth+1)
	}
	if len(node.keys) == 0 {
		return
	}
	if serverlessFunctionLike(node) {
		serverlessFunction(f, node, architecture.ServerlessFunction+keyPath)
		return
	}
	for at, key := range node.keys {
		value := node.values[at]
		inner := key
		if keyPath != "" {
			inner = keyPath + "." + key
		}
		include(value, inner)
		walkServerless(f, value, inner, depth+1)
	}
}

// serverlessFunction records a route for each web event of a function.
func serverlessFunction(f *factSet, fn *yamlNode, mount string) {
	handler := fn.get("handler").text
	module, export := handler, ""
	if dot := strings.LastIndexByte(handler, '.'); dot > 0 {
		module, export = handler[:dot], handler[dot+1:]
	}
	owner := ""
	if module != "" && !strings.Contains(module, "${") && !path.IsAbs(module) {
		owner = "./" + strings.TrimPrefix(path.Clean(module), "./")
	}
	events := fn.get("events")
	if events == nil {
		return
	}
	for _, event := range events.items {
		for at, kind := range event.keys {
			if kind != "http" && kind != "httpApi" {
				continue
			}
			method, address, ok := serverlessEvent(kind, event.values[at])
			if !ok {
				continue
			}
			f.endpoint(architecture.Endpoint{
				Kind: architecture.KindHTTP, Method: method, Address: address,
				Line: event.values[at].line, Symbol: export, Owner: owner, Mount: mount,
			})
		}
	}
}

// serverlessEvent reads the method and the address of an event http or httpApi. A method "ANY" or
// "*" answers every method, and so does an event httpApi without a method. An event http without a
// method, or with a method that is not a word, gives nothing.
func serverlessEvent(kind string, spec *yamlNode) (method, address string, ok bool) {
	hasPath := false
	switch {
	case spec.text != "":
		// 'GET /orders/{id}', whose path may hold a variable with spaces, or '*'.
		method, address, hasPath = strings.Cut(strings.TrimSpace(spec.text), " ")
		address = strings.TrimSpace(address)
		if !hasPath && method != "*" {
			return "", "", false
		}
	case len(spec.keys) > 0:
		method = spec.get("method").textOr("")
		if value := spec.get("path"); value != nil {
			address, hasPath = value.text, true
		}
	default:
		return "", "", false
	}
	if method == "" && kind == "httpApi" {
		method = "*"
	}
	method = strings.ToUpper(method)
	switch {
	case method == "":
		return "", "", false
	case method == "*" || method == "ANY":
		method = ""
	default:
		for _, c := range method {
			if c < 'A' || c > 'Z' {
				return "", "", false
			}
		}
	}
	if !hasPath {
		if kind != "httpApi" || method != "" {
			return "", "", false
		}
		// An event httpApi '*' answers every address.
		return "", serverlessAddress("/{proxy+}"), true
	}
	return method, serverlessAddress(address), true
}

// textOr returns the text of a value, or a default for a missing value.
func (n *yamlNode) textOr(fallback string) string {
	if n == nil {
		return fallback
	}
	return n.text
}

// serverlessAddress turns the path of an event into an address. A variable such as
// ${self:custom.base} stands for one part, and a last part such as {proxy+}, which API Gateway
// matches against the rest of the path, makes the address answer everything below it.
func serverlessAddress(raw string) string {
	var out strings.Builder
	for at := 0; at < len(raw); {
		if strings.HasPrefix(raw[at:], "${") {
			depth, end := 0, at
			for ; end < len(raw); end++ {
				if raw[end] == '{' {
					depth++
				} else if raw[end] == '}' {
					depth--
					if depth == 0 {
						break
					}
				}
			}
			out.WriteString("{var}")
			at = end + 1
			continue
		}
		out.WriteByte(raw[at])
		at++
	}
	address := strings.TrimSpace(out.String())
	last := address[strings.LastIndexByte(address, '/')+1:]
	if !strings.HasPrefix(last, "{") || !strings.HasSuffix(last, "+}") {
		return architecture.NormalAddress(address)
	}
	address = architecture.NormalAddress(strings.TrimSuffix(address, last))
	if address == "/" {
		// Everything below the root: one variable part and what follows it.
		return architecture.NormalAddress("/{proxy}") + "/"
	}
	return address + "/"
}
