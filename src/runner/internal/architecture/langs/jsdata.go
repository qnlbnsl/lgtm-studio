package langs

import (
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// This file reads the routes of a script that no call of a router declares: the controllers of
// NestJS, tables of routes written as data, the routes of Bun.serve, the functions of Firebase and
// the Edge Functions of Supabase.

// nestVerbs are the decorators of a method of a NestJS controller, with the method of web requests
// that each answers. An empty method answers every method.
var nestVerbs = map[string]string{
	"Get": "GET", "Post": "POST", "Put": "PUT", "Patch": "PATCH", "Delete": "DELETE",
	"Head": "HEAD", "Options": "OPTIONS", "All": "", "Search": "SEARCH",
}

// nestGlobalMount is the mount name of every route of a NestJS controller. A file that calls
// app.setGlobalPrefix states a mount of this name, so that the join step puts the prefix in front
// of the controllers' routes in the files of the same application.
const nestGlobalMount = "nest:global"

// nestController is a class that @Controller marks, with the prefixes of its routes and the token
// that closes its body.
type nestController struct {
	prefixes []string
	end      int
}

// tableVerbs are the methods that a key of a table of routes may name. ANY and ALL answer every method.
var tableVerbs = map[string]string{
	"GET": "GET", "POST": "POST", "PUT": "PUT", "PATCH": "PATCH", "DELETE": "DELETE",
	"HEAD": "HEAD", "OPTIONS": "OPTIONS", "ANY": "", "ALL": "",
}

// tableRoute is a route of a table of routes that counts only when the file serves web requests,
// or only when the file holds at least two of them.
type tableRoute struct {
	endpoint architecture.Endpoint
	// serving is true when the route names its handler by a key that only a server uses.
	serving bool
}

// nestLib reports whether the file imports the decorators of NestJS.
func (s *jsScan) nestLib() bool { return s.libs["@nestjs/common"] }

// decorator reads a decorator of NestJS: @Controller on a class and a verb on its methods.
func (s *jsScan) decorator(i int, word string) {
	if !s.nestLib() || s.p(i+1) != '(' {
		return
	}
	if word == "Controller" {
		s.nestController(i)
		return
	}
	method, verb := nestVerbs[word]
	if !verb {
		return
	}
	var ctrl *nestController
	for at := len(s.nestCtrls) - 1; at >= 0; at-- {
		if s.nestCtrls[at].end > i {
			ctrl = &s.nestCtrls[at]
			break
		}
	}
	if ctrl == nil {
		return
	}
	paths, ok := s.nestPaths(i + 2)
	if !ok {
		return
	}
	symbol := s.nestHandler(int(s.match[i+1]) + 1)
	for _, prefix := range ctrl.prefixes {
		for _, route := range paths {
			address := "/" + strings.Trim(prefix, "/")
			address = joinRoute(address, strings.Trim(route, "/"))
			s.f.endpoint(architecture.Endpoint{
				Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(address),
				Line: s.line(i), Symbol: symbol, Doc: s.docAt(i - 1), Mount: nestGlobalMount,
			})
		}
	}
}

// nestPaths reads the argument of a decorator of NestJS at k: nothing, a text, a list of texts, or
// an object with a path. It reports false when a path is not a literal.
func (s *jsScan) nestPaths(k int) ([]string, bool) {
	switch {
	case s.p(k) == ')':
		return []string{""}, true
	case s.p(k) == '{':
		at := s.prop(k, "path")
		if at < 0 {
			return []string{""}, true
		}
		k = at
	}
	if s.p(k) == '[' {
		var out []string
		for j, steps := k+1, 0; j < int(s.match[k]) && steps < 32; steps++ {
			if value, ok := s.str(j); ok && s.kind(j) == tkString {
				out = append(out, value)
			} else if s.p(j) != ',' {
				return nil, false
			}
			j = s.skip(j)
		}
		return out, len(out) > 0
	}
	if s.kind(k) != tkString && s.kind(k) != tkTemplate {
		return nil, false
	}
	value, ok := s.str(k)
	if !ok || strings.Contains(value, "${") {
		return nil, false
	}
	return []string{value}, true
}

// nestController reads @Controller(...) and the body of the class that follows it.
func (s *jsScan) nestController(i int) {
	prefixes, ok := s.nestPaths(i + 2)
	if !ok {
		return
	}
	k := int(s.match[i+1]) + 1
	for steps := 0; steps < 64 && k < len(s.toks); steps++ {
		switch {
		case s.p(k) == '@':
			k++
			for s.kind(k) == tkIdent || s.p(k) == '.' {
				k++
			}
			if s.p(k) == '(' {
				k = s.skip(k)
			}
			continue
		case s.is(k, "class"):
			for j, more := k+1, 0; j < len(s.toks) && more < 64; j, more = j+1, more+1 {
				if s.p(j) == '{' && !s.typeBrace(j) || s.p(j) == '{' && s.is(j-1, "class") {
					if closing := int(s.match[j]); closing > j && len(s.nestCtrls) < 64 {
						s.nestCtrls = append(s.nestCtrls, nestController{prefixes: prefixes, end: closing})
					}
					return
				}
				if s.p(j) == '<' || s.p(j) == '(' {
					j = s.skip(j) - 1
				}
			}
			return
		}
		k++
	}
}

// nestHandler returns the name of the method that the decorators from k stand before.
func (s *jsScan) nestHandler(k int) string {
	for steps := 0; steps < 64 && k < len(s.toks); steps++ {
		switch {
		case s.p(k) == '@':
			k++
			for s.kind(k) == tkIdent || s.p(k) == '.' {
				k++
			}
			if s.p(k) == '(' {
				k = s.skip(k)
			}
			continue
		case s.kind(k) == tkIdent && (s.p(k+1) == '(' || s.p(k+1) == '<'):
			return s.text(k)
		case s.kind(k) == tkIdent:
			k++
			continue
		}
		return ""
	}
	return ""
}

// globalPrefix reads app.setGlobalPrefix("api") of NestJS.
func (s *jsScan) globalPrefix(i int) {
	if !s.libs["@nestjs/core"] && !s.nestLib() {
		return
	}
	prefix, ok := s.str(i + 2)
	if !ok || prefix == "" || strings.Contains(prefix, "${") {
		return
	}
	prefix = architecture.NormalAddress(prefix)
	if len(s.f.Mounts) < maxMounts && s.f.once("mount", nestGlobalMount, prefix) {
		s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: nestGlobalMount, Prefix: prefix, Line: s.line(i), Import: architecture.MountAnywhere})
	}
}

// jsEntry is one entry of an object literal: its key, the token of the key, and the tokens of its value.
type jsEntry struct {
	key        string
	at         int
	start, end int
}

// entries returns the entries of the object literal at open whose key is a name or a text.
func (s *jsScan) entries(open int) []jsEntry {
	if s.p(open) != '{' || s.match[open] < 0 {
		return nil
	}
	closing := int(s.match[open])
	var out []jsEntry
	for k, steps := open+1, 0; k < closing && steps < 4096 && len(out) < architecture.MaxEndpoints; steps++ {
		var key string
		switch s.kind(k) {
		case tkIdent:
			key = s.text(k)
		case tkString:
			key, _ = s.str(k)
		case tkTemplate:
			if value, ok := s.str(k); ok && !strings.Contains(value, "${") {
				key = value
			}
		}
		at := k
		if key != "" && s.p(k+1) == ':' {
			k += 2
		} else {
			key = ""
		}
		start := k
		for steps2 := 0; k < closing && s.p(k) != ',' && steps2 < 512; steps2++ {
			k = s.skip(k)
		}
		if key != "" && k > start {
			out = append(out, jsEntry{key: key, at: at, start: start, end: k})
		}
		k++
	}
	return out
}

// notHandlers are names that a value of a table can hold that are not functions.
var notHandlers = map[string]bool{
	"true": true, "false": true, "null": true, "undefined": true, "await": true, "new": true, "return": true,
	"function": true, "async": true, "this": true, "typeof": true, "void": true,
}

// tableHandler reads the value of a table of routes between start and end. It reports whether the
// value is a function: the name of one, a function written in place, or a call that wraps the
// name of one. The name is the function that answers, or empty when the value names none.
func (s *jsScan) tableHandler(start, end int) (string, bool) {
	plain := func(k int) bool {
		name := s.text(k)
		return s.kind(k) == tkIdent && !notHandlers[name] && !isConstantName(name)
	}
	// A name, or a member of a value, such as orders.list.
	k := start
	for steps := 0; steps < 6 && s.kind(k) == tkIdent && s.p(k+1) == '.' && s.kind(k+2) == tkIdent; steps++ {
		k += 2
	}
	if k+1 == end && plain(k) {
		return s.text(k), true
	}
	if s.funcLike(start, 0) {
		// The function that the function written in place calls.
		for j, steps := start, 0; j < end && steps < 64; j, steps = j+1, steps+1 {
			if s.kind(j) == tkIdent && s.p(j+1) == '(' && s.p(j-1) != '.' && plain(j) && !s.is(j, "function") {
				return s.text(j), true
			}
		}
		return "", true
	}
	// A call that wraps a function, such as requireAuth(listOrders).
	if s.kind(start) == tkIdent && s.p(start+1) == '(' && int(s.match[start+1]) == end-1 {
		k := start + 2
		for steps := 0; steps < 6 && s.kind(k) == tkIdent && s.p(k+1) == '.' && s.kind(k+2) == tkIdent; steps++ {
			k += 2
		}
		if plain(k) && (s.p(k+1) == ',' || s.p(k+1) == ')') {
			return s.text(k), true
		}
	}
	return "", false
}

// isConstantName reports whether a name is written in capitals, as a constant is.
func isConstantName(name string) bool {
	letters := false
	for at := 0; at < len(name); at++ {
		c := name[at]
		if c >= 'a' && c <= 'z' {
			return false
		}
		letters = letters || c >= 'A' && c <= 'Z'
	}
	return letters
}

// keyedEntry reads an entry of a table keyed by method and path, such as "GET /orders": listOrders.
func (s *jsScan) keyedEntry(i int) {
	if c := s.p(i - 1); c != '{' && c != ',' || s.p(i+1) != ':' {
		return
	}
	key, ok := s.str(i)
	if !ok {
		return
	}
	space := strings.IndexAny(key, " \t")
	if space < 0 {
		return
	}
	method, verb := tableVerbs[key[:space]]
	route := strings.TrimSpace(key[space:])
	if !verb || !strings.HasPrefix(route, "/") || strings.ContainsAny(route, " \t") || len(s.braces) == 0 {
		return
	}
	closing := int(s.match[s.braces[len(s.braces)-1]])
	end := i + 2
	for steps := 0; end < closing && s.p(end) != ',' && steps < 512; steps++ {
		end = s.skip(end)
	}
	symbol, handler := s.tableHandler(i+2, end)
	if !handler || len(s.keyed) >= architecture.MaxEndpoints {
		return
	}
	s.keyed = append(s.keyed, architecture.Endpoint{
		Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(route),
		Line: s.line(i), Symbol: symbol, Doc: s.docAt(i),
	})
}

// tableObject reads an object of a table of routes, such as { method: "GET", path: "/x", handler }.
// The name of its key method is at i.
func (s *jsScan) tableObject(i int) {
	if c := s.p(i - 1); c != '{' && c != ',' || len(s.braces) == 0 || s.kind(i+2) != tkString {
		return
	}
	open := int(s.braces[len(s.braces)-1])
	if s.p(open-1) == '(' && s.is(open-2, "route") && s.p(open-3) == '.' {
		// The object of a call of route() is read with the call.
		return
	}
	value, _ := s.str(i + 2)
	method, verb := tableVerbs[strings.ToUpper(value)]
	if !verb || strings.EqualFold(value, "ALL") || strings.EqualFold(value, "ANY") {
		return
	}
	var routes []string
	var handler, serving, found bool
	var symbol string
	line := s.line(i)
	for _, entry := range s.entries(open) {
		switch entry.key {
		case "path":
			line = s.line(entry.at)
			routes = s.tablePaths(entry.start, entry.end)
		case "handle", "handler", "action", "resolve", "fetch":
			if found {
				continue
			}
			if name, ok := s.tableHandler(entry.start, entry.end); ok {
				symbol, handler, found = name, true, true
				serving = entry.key == "handle" || entry.key == "handler"
			}
		}
	}
	if !handler || len(routes) == 0 {
		return
	}
	for _, route := range routes {
		if len(s.tables) >= architecture.MaxEndpoints {
			return
		}
		s.tables = append(s.tables, tableRoute{
			endpoint: architecture.Endpoint{Kind: architecture.KindHTTP, Method: method, Address: route, Line: line, Symbol: symbol, Doc: s.docAt(open)},
			serving:  serving,
		})
	}
}

// tablePaths reads the path of an object of a table of routes: a text, or a regular expression
// whose shape is a path with variable parts.
func (s *jsScan) tablePaths(start, end int) []string {
	if end != start+1 {
		return nil
	}
	switch s.kind(start) {
	case tkString, tkTemplate:
		value, ok := s.str(start)
		if !ok || !strings.HasPrefix(value, "/") || strings.Contains(value, "${") {
			return nil
		}
		return []string{architecture.NormalAddress(value)}
	case tkRegex:
		if route := regexRoute(string(s.raw(start))); route != "" {
			return []string{route}
		}
	}
	return nil
}

// regexRoute turns a regular expression that matches a path into the path, such as
// /^\/api\/items\/([^/]+)$/ into /api/items/:x. A group that may hold a slash, such as (.*), makes
// the route answer its whole subtree. It returns nothing for any other syntax, so that an odd
// expression never matches every request.
func regexRoute(literal string) string {
	last := strings.LastIndexByte(literal, '/')
	if !strings.HasPrefix(literal, "/") || last <= 1 {
		return ""
	}
	body := literal[1:last]
	body = strings.TrimPrefix(body, "^")
	body = strings.TrimSuffix(body, "$")
	body = strings.TrimSuffix(body, `\/?`)
	body = strings.TrimSuffix(body, `/?`)
	var out strings.Builder
	subtree := false
	words := 0
	for at := 0; at < len(body); at++ {
		if subtree {
			return ""
		}
		c := body[at]
		switch {
		case c == '\\' && at+1 < len(body) && strings.IndexByte("/.-_~", body[at+1]) >= 0:
			out.WriteByte(body[at+1])
			at++
		case c == '(':
			depth, end := 0, -1
			for j := at; j < len(body); j++ {
				if body[j] == '\\' {
					j++
					continue
				}
				if body[j] == '(' {
					depth++
				} else if body[j] == ')' {
					if depth--; depth == 0 {
						end = j
						break
					}
				}
			}
			if end < 0 {
				return ""
			}
			group := body[at+1 : end]
			group = strings.TrimPrefix(strings.TrimPrefix(group, "?:"), "?<")
			if gt := strings.IndexByte(group, '>'); strings.HasPrefix(body[at+1:], "?<") && gt >= 0 {
				group = group[gt+1:]
			}
			switch group {
			case "[^/]+", `[^\/]+`, `\d+`, `\w+`, "[0-9]+", "[a-zA-Z0-9_-]+", `[\w-]+`, "[^/]*", `[^\/]*`:
				out.WriteString(":x")
			case ".*", ".+":
				out.WriteString("*")
				subtree = true
			default:
				return ""
			}
			at = end
			if end+1 < len(body) && strings.IndexByte("?*+{", body[end+1]) >= 0 {
				return ""
			}
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z':
			words++
			out.WriteByte(c)
		case c >= '0' && c <= '9' || c == '-' || c == '_' || c == '/':
			out.WriteByte(c)
		default:
			return ""
		}
	}
	route := out.String()
	if words < 2 || !strings.HasPrefix(route, "/") {
		return ""
	}
	if subtree {
		route = strings.TrimSuffix(route, "*")
		return strings.TrimSuffix(architecture.NormalAddress(route), "/") + "/"
	}
	return architecture.NormalAddress(route)
}

// bunServe reads the routes of Bun.serve({ routes: { "/api/x": { GET: a, POST: b }, "/y": handler } }).
func (s *jsScan) bunServe(i int) {
	args, _ := s.args(i + 1)
	if len(args) == 0 || s.p(args[0].start) != '{' {
		return
	}
	at := s.prop(args[0].start, "routes")
	if at < 0 || s.p(at) != '{' {
		return
	}
	for _, entry := range s.entries(at) {
		if !strings.HasPrefix(entry.key, "/") || s.kind(entry.at) == tkIdent {
			continue
		}
		address := bunAddress(entry.key)
		line := s.line(entry.at)
		emit := func(method string, start, end int) {
			if end == start+1 && (s.is(start, "false") || s.is(start, "null") || s.is(start, "undefined")) {
				// The route is left to the server's fetch.
				return
			}
			symbol, _ := s.tableHandler(start, end)
			s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Method: method, Address: address, Line: line, Symbol: symbol, Doc: s.docAt(entry.at)})
		}
		verbs := 0
		if s.p(entry.start) == '{' && entry.end == int(s.match[entry.start])+1 {
			for _, inner := range s.entries(entry.start) {
				if method, ok := tableVerbs[inner.key]; ok && inner.key == strings.ToUpper(inner.key) && method != "" {
					verbs++
					emit(method, inner.start, inner.end)
				}
			}
		}
		if verbs == 0 {
			emit("", entry.start, entry.end)
		}
	}
}

// bunAddress turns a route of Bun into the normal address of an endpoint. A route that ends with a
// star answers its whole subtree.
func bunAddress(route string) string {
	if strings.HasSuffix(route, "/*") {
		return strings.TrimSuffix(architecture.NormalAddress(strings.TrimSuffix(route, "*")), "/") + "/"
	}
	return architecture.NormalAddress(route)
}

// settleTables adds the routes of tables that count: a keyed table counts with two entries or
// more, and an object whose handler is named by action, resolve or fetch counts in a file that
// serves web requests.
func (s *jsScan) settleTables() {
	if len(s.keyed) >= 2 {
		for _, endpoint := range s.keyed {
			s.f.endpoint(endpoint)
		}
	}
	if len(s.tables) == 0 {
		return
	}
	serves := s.serverLib() || len(s.apps) > 0 || len(s.routers) > 0
	for _, entry := range s.f.Entries {
		serves = serves || entry.Kind == "server"
	}
	for _, table := range s.tables {
		serves = serves || table.serving
	}
	if !serves {
		return
	}
	for _, table := range s.tables {
		s.f.endpoint(table.endpoint)
	}
}

// firebaseLib reports whether the file imports the functions of Firebase for the server.
func (s *jsScan) firebaseLib() bool {
	for spec := range s.libs {
		if spec == "firebase-functions" || strings.HasPrefix(spec, "firebase-functions/") {
			return true
		}
	}
	return false
}

// firebaseFunction reads a function of Firebase that answers web requests:
// `export const approve = onCall(...)` or `exports.sign = functions.https.onRequest(app)`. The
// function answers at its exported name. A callable function answers POST.
func (s *jsScan) firebaseFunction(i int, word string) {
	if !s.firebaseLib() {
		return
	}
	// The start of the chain of calls, such as functions.region("eu").https.onRequest.
	start := i
	for steps := 0; steps < 12; steps++ {
		switch {
		case s.p(start-1) == '.' && s.kind(start-2) == tkIdent:
			start -= 2
		case s.p(start-1) == '.' && s.p(start-2) == ')' && s.match[start-2] >= 0 && s.kind(int(s.match[start-2])-1) == tkIdent:
			start = int(s.match[start-2]) - 1
		default:
			steps = 12
		}
	}
	name := s.assignTarget(start)
	if name == "" || !isIdentName(name) {
		return
	}
	method := "POST"
	if word == "onRequest" {
		method = ""
	}
	s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Method: method, Address: "/" + name, Line: s.line(i), Symbol: name, Doc: s.docAt(start), Mount: architecture.FirebaseFunction})
	if word != "onRequest" {
		return
	}
	// Firebase serves an application of Express that onRequest takes under the function's name.
	args, _ := s.args(i + 1)
	if len(args) == 0 {
		return
	}
	last := args[len(args)-1]
	if last.end != last.start+1 || s.kind(last.start) != tkIdent {
		return
	}
	// An application of this file takes the prefix only for its own routes.
	app, imp := s.text(last.start), architecture.MountDefault
	if binding, ok := s.locals[app]; ok {
		// The other file knows the application by the name that it exports.
		imp, app = int(binding.imp), defaultMount
		if binding.kind == bindNamed {
			app = binding.orig
		}
	}
	if len(s.f.Mounts) < maxMounts && s.f.once("mount", app, "/"+name, "") {
		s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: app, Prefix: "/" + name, Line: s.line(i), Import: imp})
	}
}

// isIdentName reports whether a text is a name of a variable.
func isIdentName(name string) bool {
	if name == "" {
		return false
	}
	for at := 0; at < len(name); at++ {
		if !isIdentPart(name[at]) {
			return false
		}
	}
	return !(name[0] >= '0' && name[0] <= '9')
}

// servedApps finds the applications that onRequest of Firebase serves, before the walk, so that
// the routes of such an application carry its name as a mount.
func (s *jsScan) servedApps() {
	for i := 0; i+3 < len(s.toks); i++ {
		if s.kind(i) != tkIdent || !s.is(i, "onRequest") || s.p(i+1) != '(' {
			continue
		}
		closing := int(s.match[i+1])
		if closing > i+2 && s.kind(closing-1) == tkIdent && (s.p(closing-2) == '(' || s.p(closing-2) == ',') {
			if s.served == nil {
				s.served = map[string]bool{}
			}
			s.served[s.text(closing-1)] = true
		}
	}
}

// callableCall reads httpsCallable(functions, "approve") of Firebase, a request to a callable function.
// A helper of the file that passes its parameter to httpsCallable, such as
// `const call = (name, data) => httpsCallable(functions, name)(data)`, is remembered, and each later
// call of it with a text, such as call("approveItem", data), is a request to that function.
func (s *jsScan) callableCall(i int) {
	args, _ := s.args(i + 1)
	for _, arg := range args {
		if arg.end != arg.start+1 || s.kind(arg.start) != tkString {
			continue
		}
		name, ok := s.str(arg.start)
		if !ok || name == "" || strings.ContainsAny(name, "/ ") {
			return
		}
		s.f.call(architecture.RemoteCall{Kind: architecture.KindHTTP, Method: "POST", Address: "/" + name, Line: s.line(i), Symbol: s.curName()})
		return
	}
	if helper := s.curName(); helper != "" && s.is(i, "httpsCallable") && len(args) > 0 {
		if last := args[len(args)-1]; last.end == last.start+1 && s.kind(last.start) == tkIdent {
			if s.callableHelpers == nil {
				s.callableHelpers = map[string]bool{}
			}
			if len(s.callableHelpers) < 40 {
				s.callableHelpers[helper] = true
			}
		}
	}
}

// edgePrefix is where Supabase serves its Edge Functions.
const edgePrefix = "/functions/v1"

// invokeCall reads supabase.functions.invoke("name", { method }) of Supabase, a request to an Edge
// Function. Its method is POST unless its options name another.
func (s *jsScan) invokeCall(i int) {
	if !s.is(i-2, "functions") {
		return
	}
	args, _ := s.args(i + 1)
	if len(args) == 0 || args[0].end != args[0].start+1 || s.kind(args[0].start) != tkString {
		return
	}
	name, ok := s.str(args[0].start)
	if !ok || name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, " ?") {
		return
	}
	method := "POST"
	if len(args) > 1 {
		if m := s.propText(args[1].start, "method"); m != "" && len(m) < 10 {
			method = strings.ToUpper(m)
		}
	}
	s.f.call(architecture.RemoteCall{Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(edgePrefix + "/" + name), Line: s.line(i), Symbol: s.curName()})
}

// edgeFunction adds the address of an Edge Function of Supabase, for a file in the folder of one.
// A router of the function sees the address from the function's name on, so its routes move under
// /functions/v1. The index file of a function without routes answers every request to the
// function's address.
func (s *jsScan) edgeFunction() {
	segments := strings.Split(s.file, "/")
	at := -1
	for k := 0; k+2 < len(segments); k++ {
		if segments[k] == "supabase" && segments[k+1] == "functions" {
			at = k + 2
		}
	}
	if at < 0 || at >= len(segments)-1 {
		return
	}
	name := segments[at]
	if name == "" || name[0] == '_' || name[0] == '.' {
		return
	}
	own := false
	for k := range s.f.Endpoints {
		endpoint := &s.f.Endpoints[k]
		if endpoint.Kind != architecture.KindHTTP {
			continue
		}
		if endpoint.Address == "/"+name || strings.HasPrefix(endpoint.Address, "/"+name+"/") {
			endpoint.Address = edgePrefix + endpoint.Address
			own = true
		}
	}
	base := segments[len(segments)-1]
	if own || at != len(segments)-2 || !strings.HasPrefix(base, "index.") {
		return
	}
	for _, entry := range s.f.Entries {
		if entry.Kind == "server" {
			s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Address: edgePrefix + "/" + name + "/", Line: entry.Line, Symbol: entry.Symbol})
			return
		}
	}
}
