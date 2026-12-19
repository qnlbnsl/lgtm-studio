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
// maps, lists, quotes, comments and the flow map { path: x, method: y }, and keeps variables such
// as ${self:custom.base} as text. The endpoint names the handler's file as its Owner, so the join
// step places it there.

// serverlessAnalyzer reads the configuration files of the Serverless Framework. It gives no facts
// for any other YAML file.
type serverlessAnalyzer struct{}

func (serverlessAnalyzer) Languages() []string { return []string{architecture.LangYAML} }

// serverlessConfig is the name of a configuration of the Serverless Framework, such as
// serverless.yml or serverless-api.yaml.
var serverlessConfig = regexp.MustCompile(`(?i)^serverless[\w.-]*\.ya?ml$`)

// sampleFolder is a folder of tests or samples, whose configurations describe no real endpoints.
var sampleFolder = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|specs?|e2e|fixtures?)/`)

func (serverlessAnalyzer) Analyze(file, language string, content []byte) *architecture.FileFacts {
	facts := &architecture.FileFacts{}
	if !serverlessConfig.MatchString(path.Base(file)) || testPath(file) || sampleFolder.MatchString(file) || len(content) > maxContent {
		return facts
	}
	guard(facts, func() { readServerless(newFactSet(facts), content) })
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

// serverlessEvent is an event of a function that reaches it by a web request.
type serverlessEvent struct {
	kind, method, path string
	line               int
}

// readServerless reads the functions of a configuration and records an endpoint for each event of
// a web request.
func readServerless(f factSet, content []byte) {
	lines := yamlLines(content)
	// block returns the end of the block of children of the line at i.
	block := func(i int) int {
		end := i + 1
		for end < len(lines) && lines[end].indent > lines[i].indent {
			end++
		}
		return end
	}
	for i := 0; i < len(lines); i++ {
		if lines[i].indent != 0 || lines[i].text != "functions:" {
			continue
		}
		end := block(i)
		for j := i + 1; j < end; {
			fn := j
			next := block(fn)
			name, _, ok := yamlPair(lines[fn].text)
			if ok {
				readServerlessFunction(f, lines[fn+1:next], name)
			}
			j = next
		}
		i = end - 1
	}
}

// readServerlessFunction reads the lines of one function.
func readServerlessFunction(f factSet, lines []yamlLine, name string) {
	if len(lines) == 0 {
		return
	}
	own := lines[0].indent
	handler := ""
	var events []serverlessEvent
	for k := 0; k < len(lines); k++ {
		if lines[k].indent != own {
			continue
		}
		key, value, ok := yamlPair(lines[k].text)
		if !ok {
			continue
		}
		switch key {
		case "handler":
			handler = value
		case "events":
			for e := k + 1; e < len(lines) && lines[e].indent > own; e++ {
				if lines[e].text != "-" || e+1 >= len(lines) {
					continue
				}
				item := lines[e+1]
				kind, value, ok := yamlPair(item.text)
				if !ok || kind != "http" && kind != "httpApi" {
					continue
				}
				event := serverlessEvent{kind: kind, line: item.line}
				switch {
				case value == "":
					for c := e + 2; c < len(lines) && lines[c].indent > item.indent; c++ {
						if lines[c].indent != lines[e+2].indent {
							continue
						}
						if key, value, ok := yamlPair(lines[c].text); ok {
							switch key {
							case "path":
								event.path = value
							case "method":
								event.method = value
							}
						}
					}
				case strings.HasPrefix(value, "{"):
					flow := yamlFlow(value)
					event.path, event.method = flow["path"], flow["method"]
				default:
					// 'GET /orders/{id}', or a path alone, whose method the scan does not know.
					if space := strings.IndexByte(value, ' '); space > 0 {
						event.method, event.path = value[:space], strings.TrimSpace(value[space+1:])
					} else {
						event.path = value
					}
				}
				events = append(events, event)
			}
		}
	}
	module, export := handler, name
	if dot := strings.LastIndexByte(handler, '.'); dot > 0 {
		module, export = handler[:dot], handler[dot+1:]
	}
	owner := ""
	if module != "" && !strings.Contains(module, "${") {
		owner = "./" + strings.TrimPrefix(path.Clean(module), "./")
	}
	for _, event := range events {
		if event.path == "" || event.path == "*" || strings.HasPrefix(event.path, "${") && !strings.Contains(event.path, "/") {
			continue
		}
		method := strings.ToUpper(event.method)
		if method == "ANY" || method == "*" {
			method = ""
		}
		address := event.path
		if !strings.HasPrefix(address, "/") {
			address = "/" + address
		}
		f.endpoint(architecture.Endpoint{
			Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(address),
			Line: event.line, Symbol: export, Owner: owner,
		})
	}
}
