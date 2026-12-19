package langs

import (
	"regexp"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// pyDotted is a name or a member of a value, such as views.orders.
var pyDotted = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*$`)

// pyCalled finds the functions that a lambda calls, and pyWrapped the function that a call wraps.
var (
	pyCalled  = regexp.MustCompile(`(?:^|[^A-Za-z0-9_.])([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)\s*\(`)
	pyWrapped = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*\(\s*([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)\s*[,)]`)
)

// pyHandler reads the value of an entry of a table of routes. It reports whether the value is a
// function: the name of one, a lambda, or a call that wraps the name of one. The name is the
// function that answers, or empty when a lambda calls none.
func pyHandler(value string) (string, bool) {
	value = strings.TrimSpace(value)
	plain := func(dotted string) bool {
		name := lastPart(dotted)
		return name != "None" && name != "True" && name != "False" && name != "lambda" && name != "await" && !isConstantName(name)
	}
	switch {
	case pyDotted.MatchString(value):
		if plain(value) {
			return lastPart(value), true
		}
	case strings.HasPrefix(value, "lambda"):
		colon := strings.IndexByte(value, ':')
		if colon < 0 {
			return "", false
		}
		for _, match := range pyCalled.FindAllStringSubmatch(value[colon+1:], 4) {
			if plain(match[1]) {
				return lastPart(match[1]), true
			}
		}
		return "", true
	default:
		if match := pyWrapped.FindStringSubmatch(value); match != nil && plain(match[1]) {
			return lastPart(match[1]), true
		}
	}
	return "", false
}

// keyedEntry reads an entry of a table keyed by method and path, such as
// "POST /v1/claim": claim_draft. The content of the string is at content.
func (s *pyScan) keyedEntry(content span, text string, line int) {
	space := strings.IndexAny(text, " \t")
	if space < 0 || space > 8 || len(s.keyed) >= architecture.MaxEndpoints {
		return
	}
	method, verb := tableVerbs[text[:space]]
	route := strings.TrimSpace(text[space:])
	if !verb || !strings.HasPrefix(route, "/") || strings.ContainsAny(route, " \t") {
		return
	}
	code := s.m.code
	before := int(content.start) - 2
	for before >= 0 && (code[before] == ' ' || code[before] == '\t' || code[before] == '\n' || code[before] == '\r') {
		before--
	}
	if before < 0 || code[before] != '{' && code[before] != ',' {
		return
	}
	at := int(content.end) + 1
	for at < len(code) && (code[at] == ' ' || code[at] == '\t') {
		at++
	}
	if at >= len(code) || code[at] != ':' {
		return
	}
	start := at + 1
	depth := 0
	end := start
	// The parameters of a lambda are parted by commas that do not end the value.
	params := strings.HasPrefix(strings.TrimLeft(string(code[start:min(start+16, len(code))]), " \t"), "lambda")
	for ; end < len(code) && end-start < 400; end++ {
		c := code[end]
		if params && depth == 0 && c == ':' {
			params = false
		}
		if depth == 0 && (c == ',' && !params || c == '}' || c == '\n') {
			break
		}
		switch c {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		}
	}
	symbol, handler := pyHandler(string(code[start:end]))
	if !handler {
		return
	}
	s.keyed = append(s.keyed, architecture.Endpoint{Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(route), Line: line, Symbol: symbol})
}
