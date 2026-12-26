package langs

import (
	"path"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// clientPackages are packages whose main export sends web requests.
var clientPackages = map[string]bool{
	"axios": true, "ky": true, "got": true, "superagent": true, "ofetch": true, "wretch": true,
	"needle": true, "ky-universal": true, "node-fetch": true, "undici": true,
}

// serverPackages are packages that answer web requests with routes.
var serverPackages = map[string]bool{
	"express": true, "fastify": true, "hono": true, "koa": true, "@koa/router": true, "koa-router": true,
	"restify": true, "polka": true, "elysia": true, "itty-router": true, "express-promise-router": true,
	"@hono/node-server": true, "@hono/zod-openapi": true, "find-my-way": true, "@tinyhttp/app": true,
	"h3": true, "hyper-express": true,
}

var jsVerbs = map[string]string{
	"get": "GET", "post": "POST", "put": "PUT", "delete": "DELETE", "del": "DELETE", "patch": "PATCH",
	"head": "HEAD", "options": "OPTIONS", "all": "",
}

// jsPlainMethods are methods of ordinary values. A call of one of them is never a remote call.
var jsPlainMethods = map[string]bool{}

func init() {
	for _, name := range strings.Fields(`then catch finally map filter forEach find findIndex findLast some every reduce
		reduceRight push pop shift unshift slice splice concat join sort reverse includes indexOf lastIndexOf keys values
		entries get set has delete add clear toString valueOf toJSON call apply bind on off once emit addEventListener
		removeEventListener dispatchEvent connect disconnect close end destroy send use query execute subscribe
		unsubscribe publish quit release start stop abort dispose trim split replace replaceAll match matchAll test exec
		startsWith endsWith toLowerCase toUpperCase padStart padEnd at flat flatMap fill from of assign freeze create
		log warn error info debug trace json text blob arrayBuffer formData clone next return throw mount unmount render
		focus blur click setHeader getHeader write read pipe resume pause listen request fetch head post put patch
		options del all substring substr charAt charCodeAt localeCompare normalize repeat toFixed toISOString getTime
		open init initialize reset update refresh register route service rpc interceptors defaults extend instance
		cancel resolve reject wait sleep tick flush sync save load parse stringify format toArray size length count
		isArray min max floor ceil round abs random now setTimeout clearTimeout setInterval clearInterval emitAsync
		getState setState subscribeKey dispatch select commit rollback transaction begin prepare run exists
		append prepend insert remove contains item toggle getAttribute setAttribute querySelector querySelectorAll
		pipeThrough pipeTo getReader getWriter cork uncork ref unref hasOwnProperty isPrototypeOf with without`) {
		jsPlainMethods[name] = true
	}
}

// walk reads every token once and collects the uses, the addresses, the stores and the entries.
func (s *jsScan) walk() {
	n := len(s.toks)
	spanAt := 0
	closeAt := 0
	for i := 0; i < n; i++ {
		for closeAt < len(s.closes) && int(s.closes[closeAt]) <= i {
			// An element closed before this token.
			if top := len(s.routes) - 1; top >= 0 && s.routes[top].depth >= s.depth {
				s.routes = s.routes[:top]
			}
			if s.depth--; s.depth <= 0 {
				s.depth, s.routes = 0, s.routes[:0]
			}
			closeAt++
		}
		for len(s.stack) > 0 && int(s.syms[s.stack[len(s.stack)-1]].end) < i {
			s.stack = s.stack[:len(s.stack)-1]
		}
		for s.nextSym < len(s.syms) && int(s.syms[s.nextSym].start) <= i {
			if int(s.syms[s.nextSym].end) >= i && len(s.stack) < 8 {
				s.stack = append(s.stack, s.nextSym)
			}
			s.nextSym++
		}
		for spanAt < len(s.importSpans) && int(s.importSpans[spanAt].end) <= i {
			spanAt++
		}
		inImport := spanAt < len(s.importSpans) && int(s.importSpans[spanAt].start) <= i
		t := s.toks[i]
		switch t.kind {
		case tkPunct:
			switch t.ch {
			case '{':
				if s.match[i] > int32(i) {
					s.braces = append(s.braces, int32(i))
				}
			case '}':
				if depth := len(s.braces); depth > 0 && s.match[i] == s.braces[depth-1] {
					s.braces = s.braces[:depth-1]
				}
			}
		case tkIdent:
			if !inImport {
				s.ident(i)
			}
		case tkString, tkTemplate:
			if !inImport {
				if t.kind == tkString && s.p(i+1) == ':' {
					s.keyedEntry(i)
				}
				s.literal(i)
			}
		case tkJSXOpen:
			s.element(i)
		case tkJSXEnd:
			if t.ch == '>' {
				s.depth++
				if s.opening.depth == i && i > 0 && len(s.routes) < 16 {
					s.routes = append(s.routes, routeFrame{depth: s.depth, prefix: s.opening.prefix})
				}
			}
		}
	}
}

// cur returns the index of the definition that holds the current token, or -1.
func (s *jsScan) cur() int {
	if len(s.stack) == 0 {
		return -1
	}
	return s.stack[len(s.stack)-1]
}

func (s *jsScan) curName() string {
	if at := s.cur(); at >= 0 {
		return s.syms[at].Name
	}
	return ""
}

// outerName returns the name of the outermost definition that holds the current token.
func (s *jsScan) outerName() string {
	for _, at := range s.stack {
		if !s.single || at > 0 {
			return s.syms[at].Name
		}
	}
	return ""
}

func (s *jsScan) serverLib() bool {
	for spec := range serverPackages {
		if s.libs[spec] {
			return true
		}
	}
	return false
}

func (s *jsScan) ident(i int) {
	t := s.toks[i]
	word := s.src[t.start:t.end]
	before := s.p(i - 1)
	member := before == '.' || before == chChain
	call := s.p(i+1) == '('
	if before == '@' {
		s.decorator(i, string(word))
	}
	if member {
		switch {
		case call:
			s.methodCall(i, string(word))
		case string(word) == "localStorage" || string(word) == "sessionStorage":
			s.browserStore(i)
		}
		return
	}
	if binding, ok := s.locals[string(word)]; ok {
		s.useOf(i, binding)
	}
	if call {
		s.plainCall(i, string(word))
		return
	}
	switch string(word) {
	case "localStorage", "sessionStorage":
		s.browserStore(i)
	case "path":
		if s.p(i+1) == ':' {
			s.routeObject(i)
		}
	case "method":
		if s.p(i+1) == ':' {
			s.tableObject(i)
		}
	case "return":
		s.returnRouter(i)
	case "require":
		if s.p(i+1) == '.' && s.is(i+2, "main") && s.p(i+3) == chCompare {
			s.f.entry(architecture.Entry{Kind: "program", Line: s.line(i), Symbol: s.curName()})
		}
	}
}

// useOf records a use of an imported name.
func (s *jsScan) useOf(i int, binding jsBinding) {
	if len(s.f.Uses) >= architecture.MaxUses {
		return
	}
	next, before := s.p(i+1), s.p(i-1)
	if next == ':' && (before == '{' || before == ',') {
		return
	}
	if s.kind(i-1) == tkIdent {
		switch string(s.word(i - 1)) {
		case "function", "class", "const", "let", "var", "interface", "type", "enum", "namespace":
			return
		}
	}
	name := binding.orig
	if binding.kind != bindNamed {
		if binding.kind == bindNamespace {
			name = ""
		}
		if (next == '.' || next == chChain) && s.kind(i+2) == tkIdent {
			name = s.text(i + 2)
		}
	}
	s.f.use(s.cur(), s.line(i), int(binding.imp), name)
}

// literal reads a string for the facts that a text can hold.
func (s *jsScan) literal(i int) {
	t := s.toks[i]
	if t.end-t.start < 9 {
		return
	}
	value, ok := s.str(i)
	if !ok {
		return
	}
	if hasScheme(value) {
		s.f.host(value, s.line(i), s.curName())
		return
	}
	if len(value) >= 12 && !(s.p(i-1) == '=' && s.kind(i-2) == tkJSXAttr) {
		// The value of an attribute of an element is never a statement of SQL (Structured Query Language).
		s.f.sql(value, s.line(i), s.curName())
	}
}

// assignTarget returns the name that the expression at i is assigned to: a variable or the key of
// a property.
func (s *jsScan) assignTarget(i int) string {
	for s.is(i-1, "await") || s.is(i-1, "new") {
		i--
	}
	if i < 2 {
		return ""
	}
	switch s.p(i - 1) {
	case ':':
		if before := s.p(i - 3); before == '{' || before == ',' {
			switch s.kind(i - 2) {
			case tkIdent:
				return s.text(i - 2)
			case tkString:
				name, _ := s.str(i - 2)
				return name
			}
		}
	case '=':
		if s.kind(i-2) == tkIdent && s.p(i-3) != ':' {
			return s.text(i - 2)
		}
		for j, steps := i-2, 0; j >= 1 && steps < 12; j, steps = j-1, steps+1 {
			if s.kind(j) == tkIdent && (s.is(j-1, "const") || s.is(j-1, "let") || s.is(j-1, "var")) {
				return s.text(j)
			}
			if c := s.p(j); c == ';' || c == '{' || c == '}' {
				break
			}
		}
	}
	return ""
}

type jsArg struct{ start, end int }

// args returns the arguments of the call whose opening bracket is at open. It reads at most eight,
// and it reports whether it read them all.
func (s *jsScan) args(open int) (args []jsArg, complete bool) {
	if s.p(open) != '(' {
		return nil, false
	}
	closing := int(s.match[open])
	if closing < 0 {
		return nil, false
	}
	start := open + 1
	for k, steps := start, 0; k < closing; steps++ {
		if steps >= 256 || len(args) >= 8 {
			return args, false
		}
		if s.p(k) == ',' {
			args = append(args, jsArg{start, k})
			start = k + 1
			k++
			continue
		}
		k = s.skip(k)
	}
	if start < closing {
		args = append(args, jsArg{start, closing})
	}
	return args, true
}

// address reads an argument that is an address: literals joined by "+". A part that is not a
// literal is written as "${}". It reports whether the argument holds a literal at all.
func (s *jsScan) address(arg jsArg) (string, bool) {
	k := arg.start
	if s.is(k, "new") && s.is(k+1, "URL") && s.p(k+2) == '(' {
		inner, _ := s.args(k + 2)
		if len(inner) == 0 || s.is(inner[0].start, "new") {
			return "", false
		}
		return s.address(inner[0])
	}
	var out []byte
	literal := false
	for steps := 0; k < arg.end; steps++ {
		if steps >= 32 {
			return "", false
		}
		switch s.kind(k) {
		case tkString, tkTemplate:
			value, ok := s.str(k)
			if !ok {
				return "", false
			}
			out = append(out, value...)
			literal = literal || value != ""
			k = s.skip(k)
		default:
			first := k
			for ; k < arg.end && s.p(k) != '+' && steps < 32; steps++ {
				k = s.skip(k)
			}
			if value, ok := s.consts[string(s.word(first))]; ok && k == first+1 {
				out = append(out, value...)
				literal = true
			} else {
				out = append(out, "${}"...)
			}
		}
		if k < arg.end {
			if s.p(k) != '+' {
				return "", false
			}
			k++
		}
	}
	return string(out), literal
}

// prop returns the index of the value of one of the keys of the object literal at open, or -1.
func (s *jsScan) prop(open int, keys ...string) int {
	if s.p(open) != '{' {
		return -1
	}
	closing := int(s.match[open])
	for k, steps := open+1, 0; k < closing && steps < 96; steps++ {
		if s.p(k+1) == ':' && (s.p(k-1) == '{' || s.p(k-1) == ',') {
			var name string
			switch s.kind(k) {
			case tkIdent:
				name = string(s.word(k))
			case tkString:
				name, _ = s.str(k)
			}
			for _, key := range keys {
				if name == key {
					return k + 2
				}
			}
		}
		k = s.skip(k)
	}
	return -1
}

func (s *jsScan) propText(open int, keys ...string) string {
	if at := s.prop(open, keys...); at >= 0 {
		if value, ok := s.str(at); ok {
			return value
		}
	}
	return ""
}

// httpCall records a web request.
func (s *jsScan) httpCall(i int, method, literal string) {
	address, host := requestAddress(literal)
	if address == "" {
		return
	}
	s.f.call(architecture.RemoteCall{Kind: architecture.KindHTTP, Method: method, Address: address, Line: s.line(i), Symbol: s.curName(), Host: host})
}

// withBase puts the base address of a client in front of a path.
func withBase(base, literal string, known bool) string {
	if hasScheme(literal) || strings.HasPrefix(literal, "${") {
		return literal
	}
	if base != "" {
		return strings.TrimSuffix(base, "/") + "/" + strings.TrimPrefix(literal, "/")
	}
	if known && !strings.HasPrefix(literal, "/") {
		return "/" + literal
	}
	return literal
}

// requestCall reads a call that takes an address and options, as fetch does.
func (s *jsScan) requestCall(i int, base string, known bool) {
	args, _ := s.args(i + 1)
	if len(args) == 0 {
		return
	}
	method := "GET"
	if s.p(args[0].start) == '{' {
		url := s.propText(args[0].start, "url", "uri")
		if url == "" {
			return
		}
		if m := s.propText(args[0].start, "method"); m != "" && len(m) < 10 {
			method = strings.ToUpper(m)
		}
		if own := s.propText(args[0].start, "baseURL", "prefixUrl"); own != "" {
			base = own
		}
		s.httpCall(i, method, withBase(base, url, known))
		return
	}
	literal, ok := s.address(args[0])
	if !ok {
		return
	}
	if len(args) > 1 {
		if m := s.propText(args[1].start, "method"); m != "" && len(m) < 10 {
			method = strings.ToUpper(m)
		}
	}
	s.httpCall(i, method, withBase(base, literal, known))
}

// plainCall reads a call of a function that is not a member of a value.
func (s *jsScan) plainCall(i int, word string) {
	switch word {
	case "import":
		s.dynamicImport(i)
		return
	case "require":
		if s.kind(i+2) == tkString && s.p(i+3) == ')' {
			s.dynamicImport(i)
		}
		return
	case "fetch", "$fetch", "ofetch":
		s.requestCall(i, "", false)
		return
	case "createClient", "createPromiseClient", "createCallbackClient":
		s.createClient(i, word)
		return
	case "express", "fastify", "Fastify", "polka", "Koa", "Express":
		if target := s.assignTarget(i); target != "" {
			s.apps[target] = true
		}
		return
	case "Router", "KoaRouter", "createRouter", "Hono", "OpenAPIHono", "Elysia", "AutoRouter", "IttyRouter":
		if !s.serverLib() {
			return
		}
		target := s.assignTarget(i)
		if target == "" {
			return
		}
		if target == "app" || target == "server" {
			s.apps[target] = true
			return
		}
		prefix := ""
		if args, _ := s.args(i + 1); len(args) > 0 {
			prefix = s.propText(args[0].start, "prefix")
		}
		s.newRouter(target, prefix)
		return
	case "onCall", "onCallGenkit", "onRequest":
		s.firebaseFunction(i, word)
		return
	case "httpsCallable":
		s.callableCall(i)
		return
	case "WebSocket", "EventSource":
		if s.is(i-1, "new") {
			if args, _ := s.args(i + 1); len(args) > 0 {
				if literal, ok := s.address(args[0]); ok {
					s.httpCall(i, "GET", literal)
				}
			}
		}
		return
	case "Queue", "Worker", "QueueEvents":
		if s.is(i-1, "new") && (s.libs["bullmq"] || s.libs["bull"] || s.libs["bee-queue"]) {
			s.queue(i, word)
		}
		return
	case "render", "hydrate":
		s.renderCall(i)
		return
	case "hydrateRoot":
		if args, _ := s.args(i + 1); len(args) > 1 && s.kind(args[1].start) == tkJSXOpen {
			s.f.entry(architecture.Entry{Kind: "program", Line: s.line(i), Symbol: s.curName(), Label: s.text(args[1].start)})
		}
		return
	case "createApp", "createSSRApp", "mount":
		if (s.libs["vue"] || s.libs["svelte"]) && s.kind(i+2) == tkIdent && isUpper(s.text(i+2)) {
			s.f.entry(architecture.Entry{Kind: "program", Line: s.line(i), Symbol: s.curName(), Label: s.text(i + 2)})
		}
		return
	case "serve":
		if binding, ok := s.locals[word]; ok && int(binding.imp) < len(s.f.Imports) {
			spec := s.f.Imports[binding.imp].Spec
			if strings.Contains(spec, "server") || strings.Contains(spec, "serve") || spec == "bun" || spec == "srvx" {
				s.f.entry(architecture.Entry{Kind: "server", Line: s.line(i), Symbol: s.curName()})
			}
		}
		return
	}
	if s.callableHelpers[word] {
		s.callableCall(i)
		return
	}
	if base, ok := s.httpClients[word]; ok {
		s.requestCall(i, base, true)
		return
	}
	if binding, ok := s.locals[word]; ok && int(binding.imp) == s.cpImport {
		s.spawn(i, word)
	}
}

// dynamicImport reads import("x") and require("x") inside code, with the names that they bind.
func (s *jsScan) dynamicImport(i int) {
	if s.kind(i+2) != tkString && s.kind(i+2) != tkTemplate {
		return
	}
	spec, ok := s.str(i + 2)
	if !ok || strings.Contains(spec, "${") {
		return
	}
	at := i
	for s.is(at-1, "await") || s.p(at-1) == '(' {
		at--
	}
	alias := ""
	var names []string
	type bound struct {
		local, orig string
		kind        uint8
	}
	var bounds []bound
	if s.p(at-1) == '=' {
		switch {
		case s.p(at-2) == '}' && s.match[at-2] >= 0:
			open := int(s.match[at-2])
			for k, steps := open+1, 0; k < at-2 && steps < 200; steps++ {
				if s.kind(k) == tkIdent && (s.p(k-1) == '{' || s.p(k-1) == ',') {
					orig, local := s.text(k), s.text(k)
					if s.p(k+1) == ':' && s.kind(k+2) == tkIdent {
						local = s.text(k + 2)
					}
					bounds = append(bounds, bound{local, orig, bindNamed})
					if local == orig {
						names = append(names, orig)
					} else {
						names = append(names, local+"="+orig)
					}
				}
				k = s.skip(k)
			}
		case s.kind(at-2) == tkIdent && s.p(at-3) != ':':
			alias = s.text(at - 2)
			bounds = append(bounds, bound{alias, "", bindNamespace})
		}
	} else if s.p(i-1) == chArrow {
		// A component that is loaded when it is first drawn, as in lazy(() => import("./page")).
		for j, steps := i-2, 0; j >= 2 && steps < 6; j, steps = j-1, steps+1 {
			if s.kind(j) == tkIdent && s.p(j+1) == '(' && s.p(j-1) == '=' && s.kind(j-2) == tkIdent {
				local := s.text(j - 2)
				bounds = append(bounds, bound{local, "default", bindDefault})
				names = append(names, local+"=default")
				break
			}
		}
	}
	imp := s.addImport(spec, i, alias, names)
	for _, b := range bounds {
		s.bind(b.local, imp, b.kind, b.orig)
	}
}

// createClient remembers which service a client of Connect was made from.
func (s *jsScan) createClient(i int, word string) {
	connect := true
	if binding, ok := s.locals[word]; ok && int(binding.imp) < len(s.f.Imports) {
		connect = strings.Contains(s.f.Imports[binding.imp].Spec, "connect")
	}
	at := i + 2
	service := ""
	switch {
	case s.kind(at) == tkString:
		// A client of another library may take the name of the service as a text.
		service, _ = s.str(at)
		connect = false
	case s.kind(at) == tkIdent:
		if s.p(at+1) == '.' && s.kind(at+2) == tkIdent {
			// The service is a member of a namespace import.
			at += 2
		}
		service = s.text(at)
	}
	if s.p(at+1) != ',' && s.p(at+1) != ')' || !isUpper(service) || len(service) > maxName {
		return
	}
	for at := 0; at < len(service); at++ {
		if !isIdentPart(service[at]) {
			return
		}
	}
	named := strings.HasSuffix(service, "Service")
	if !named && (!connect || !s.bound(service) && at == i+2) {
		return
	}
	if target := s.assignTarget(i); target != "" && len(s.rpcClients) < 400 {
		s.rpcClients[target] = service
	}
}

func (s *jsScan) bound(name string) bool {
	_, ok := s.locals[name]
	return ok
}

// renderCall records the place where a website draws its first component.
func (s *jsScan) renderCall(i int) {
	if s.kind(i+2) != tkJSXOpen {
		return
	}
	label := s.text(i + 2)
	if label == "" || !isUpper(label) {
		return
	}
	s.f.entry(architecture.Entry{Kind: "program", Line: s.line(i), Symbol: s.curName(), Label: label})
}

// receiver returns the name of the value whose method is called at i. It is empty when the
// value is the result of a call or of an index.
func (s *jsScan) receiver(i int) string {
	at := i - 2
	if s.p(at) == '!' {
		at--
	}
	if s.kind(at) == tkIdent {
		return s.text(at)
	}
	return ""
}

// The classes of a receiver of a method named as a method of web requests.
const (
	rcUnknown = iota
	rcServer
	rcSoftServer
	rcClient
	rcSoftClient
)

func (s *jsScan) receiverClass(name string) int {
	if name == "" {
		return rcUnknown
	}
	if _, ok := s.httpClients[name]; ok {
		return rcClient
	}
	if _, ok := s.routers[name]; ok || s.apps[name] {
		return rcServer
	}
	switch name {
	case "axios", "ky", "got", "http", "https", "superagent", "request", "$http", "$axios", "wretch", "httpClient", "apiClient":
		return rcClient
	case "app", "router", "server", "fastify", "routes", "route", "hono":
		return rcSoftServer
	case "api", "client":
		if s.serverLib() && len(s.httpClients) == 0 && name == "api" {
			return rcSoftServer
		}
		return rcSoftClient
	}
	switch {
	case strings.HasSuffix(name, "Router") || strings.HasSuffix(name, "Routes") || strings.HasSuffix(name, "App") || strings.HasSuffix(name, "Server"):
		return rcSoftServer
	case strings.HasSuffix(name, "Client") || strings.HasSuffix(name, "Api") || strings.HasSuffix(name, "API") || strings.HasSuffix(name, "Http"):
		return rcSoftClient
	}
	return rcUnknown
}

// exportsName reports whether the file exports a definition of a name.
func (s *jsScan) exportsName(name string) bool {
	if s.exported[name] {
		return true
	}
	for _, sym := range s.syms {
		if sym.Name == name && sym.Exported && sym.Kind != "method" {
			return true
		}
	}
	return false
}

// mountOf returns the name under which another file can mount the routes of a receiver.
func (s *jsScan) mountOf(name string) string {
	if s.apps[name] {
		if s.served[name] || s.exportsName(name) {
			// Firebase serves the application under the name of a function, in this file or in a
			// file that imports it.
			return name
		}
		return ""
	}
	if _, ok := s.routers[name]; ok {
		return name
	}
	if outer := s.outerName(); outer != "" {
		return outer
	}
	switch name {
	case "app", "server", "fastify", "":
		return ""
	}
	return name
}

// handlerName returns the name of the function that an argument names, or the enclosing definition.
func (s *jsScan) handlerName(arg jsArg) string {
	last := arg.end - 1
	if s.kind(last) == tkIdent && (arg.end-arg.start == 1 || s.p(last-1) == '.') {
		return s.text(last)
	}
	return s.curName()
}

func (s *jsScan) docAt(i int) string {
	for steps := 0; i >= 0 && steps < 6; i, steps = i-1, steps+1 {
		if doc, ok := s.docs[int32(i)]; ok {
			return docSentence(string(s.src[doc.start:doc.end]))
		}
		if c := s.p(i - 1); c == ';' || c == '{' || c == '}' {
			break
		}
	}
	return ""
}

// methodCall reads a call of a method.
func (s *jsScan) methodCall(i int, word string) {
	name := s.receiver(i)
	if word == "test" && (name == "Deno" || name == "QUnit") && architecture.BareTestScript(s.file) {
		s.testCalls = true
	}
	if _, verb := jsVerbs[word]; verb {
		if s.redisLike(name) {
			s.redisCall(i, word)
			return
		}
		s.verbCall(i, word, name)
		return
	}
	switch word {
	case "route":
		s.routeCall(i, name)
	case "use":
		s.useCall(i, name)
	case "register":
		s.registerCall(i, name)
	case "service":
		s.serviceCall(i)
	case "rpc":
		s.rpcCall(i)
	case "listen":
		class := s.receiverClass(name)
		if class == rcServer || class == rcSoftServer || name == "" && s.p(i-2) == ')' || name == "httpServer" || name == "httpsServer" || name == "wss" {
			s.f.entry(architecture.Entry{Kind: "server", Line: s.line(i), Symbol: s.curName()})
		}
	case "serve":
		if name == "Bun" || name == "Deno" {
			s.f.entry(architecture.Entry{Kind: "server", Line: s.line(i), Symbol: s.curName()})
		}
		if name == "Bun" {
			s.bunServe(i)
		}
	case "setGlobalPrefix":
		s.globalPrefix(i)
	case "onCall", "onCallGenkit", "onRequest":
		s.firebaseFunction(i, word)
	case "httpsCallable":
		s.callableCall(i)
	case "invoke":
		s.invokeCall(i)
	case "create", "extend", "instance":
		base, known := s.httpClients[name]
		if !known && name != "axios" && name != "ky" && name != "got" {
			return
		}
		if args, _ := s.args(i + 1); len(args) > 0 {
			if own := s.propText(args[0].start, "baseURL", "prefixUrl", "baseUrl"); own != "" {
				base = own
			}
		}
		if target := s.assignTarget(i - 2); target != "" && len(s.httpClients) < 400 {
			s.httpClients[target] = base
		}
	case "request":
		if base, ok := s.httpClients[name]; ok || name == "axios" {
			s.requestCall(i, base, true)
		}
	case "render", "hydrate":
		s.renderCall(i)
	case "Router":
		if target := s.assignTarget(i - 2); target != "" && (name == "express" || s.serverLib()) {
			s.newRouter(target, "")
		}
	case "open":
		if name == "indexedDB" {
			if key, ok := s.str(i + 2); ok && key != "" {
				s.f.store(architecture.StoreUse{Kind: "browser", Name: "indexedDB:" + key, Line: s.line(i), Symbol: s.curName()})
			}
		}
	case "createObjectStore", "objectStore":
		if key, ok := s.str(i + 2); ok && key != "" && s.kind(i+2) == tkString {
			define := word == "createObjectStore"
			s.f.store(architecture.StoreUse{Kind: "browser", Name: "indexedDB:" + key, Line: s.line(i), Symbol: s.curName(), Write: define, Defines: define})
		}
	case "spawn", "spawnSync", "exec", "execSync", "execFile", "execFileSync":
		binding, ok := s.locals[name]
		if ok && int(binding.imp) == s.cpImport || name == "child_process" || name == "childProcess" || name == "cp" || name == "Bun" {
			s.spawn(i, word)
		}
	case "add", "addBulk":
		if queue, ok := s.queues[name]; ok {
			s.f.store(architecture.StoreUse{Kind: "queue", Name: queue, Line: s.line(i), Symbol: s.curName(), Write: true})
		}
	case "send", "subscribe":
		if s.libs["kafkajs"] {
			s.topic(i, word)
		} else {
			s.clientCall(i, word)
		}
	default:
		if s.redisLike(name) && redisWrites[word] != 0 {
			s.redisCall(i, word)
			return
		}
		s.clientCall(i, word)
	}
}

// verbCall reads a call of a method named as a method of web requests. A server declares a route
// with it, and a client sends a request with it.
func (s *jsScan) verbCall(i int, word, name string) {
	args, _ := s.args(i + 1)
	if len(args) == 0 {
		return
	}
	literal, ok := s.address(args[0])
	if !ok {
		return
	}
	class := s.receiverClass(name)
	switch class {
	case rcClient, rcSoftClient:
		if word == "all" {
			return
		}
		if class == rcSoftClient && !strings.HasPrefix(literal, "/") && !hasScheme(literal) && !strings.HasPrefix(literal, "${") {
			return
		}
		s.httpCall(i, jsVerbs[word], withBase(s.httpClients[name], literal, class == rcClient))
		return
	case rcUnknown:
		if !s.serverLib() {
			return
		}
	}
	if len(args) < 2 || !strings.HasPrefix(literal, "/") && literal != "*" {
		return
	}
	s.f.endpoint(architecture.Endpoint{
		Kind: architecture.KindHTTP, Method: jsVerbs[word],
		Address: architecture.NormalAddress(joinRoute(s.routers[name], literal)),
		Line:    s.line(i), Symbol: s.handlerName(args[len(args)-1]), Doc: s.docAt(i - 2), Mount: s.mountOf(name),
	})
}

// routeCall reads route("/path"), which starts a chain of methods, mounts a router or declares a
// route with an object.
func (s *jsScan) routeCall(i int, name string) {
	args, _ := s.args(i + 1)
	if len(args) == 0 {
		return
	}
	class := s.receiverClass(name)
	if class == rcClient || class == rcSoftClient || class == rcUnknown && !s.serverLib() {
		return
	}
	if open := args[0].start; s.p(open) == '{' && len(args) == 1 {
		url := s.propText(open, "url", "path")
		if !strings.HasPrefix(url, "/") {
			return
		}
		symbol := s.curName()
		if at := s.prop(open, "handler"); at >= 0 && s.kind(at) == tkIdent {
			symbol = s.text(at)
		}
		var methods []string
		if at := s.prop(open, "method"); at >= 0 {
			if s.p(at) == '[' {
				for k, steps := at+1, 0; k < int(s.match[at]) && steps < 12; k, steps = k+1, steps+1 {
					if value, ok := s.str(k); ok && s.kind(k) == tkString {
						methods = append(methods, strings.ToUpper(value))
					}
				}
			} else if value, ok := s.str(at); ok {
				methods = append(methods, strings.ToUpper(value))
			}
		}
		if len(methods) == 0 {
			methods = []string{""}
		}
		for _, method := range methods {
			s.f.endpoint(architecture.Endpoint{
				Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(joinRoute(s.routers[name], url)),
				Line: s.line(i), Symbol: symbol, Doc: s.docAt(i - 2), Mount: s.mountOf(name),
			})
		}
		return
	}
	literal, ok := s.address(args[0])
	if !ok || !strings.HasPrefix(literal, "/") {
		return
	}
	if len(args) == 2 {
		s.mount(i, name, literal, args[1])
		return
	}
	k := int(s.match[i+1]) + 1
	for steps := 0; steps < 12 && s.p(k) == '.' && s.kind(k+1) == tkIdent && s.p(k+2) == '(' && s.match[k+2] > 0; steps++ {
		method, verb := jsVerbs[string(s.word(k+1))]
		if !verb {
			break
		}
		symbol := s.curName()
		if inner, _ := s.args(k + 2); len(inner) > 0 {
			symbol = s.handlerName(inner[len(inner)-1])
		}
		s.f.endpoint(architecture.Endpoint{
			Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(joinRoute(s.routers[name], literal)),
			Line: s.line(k + 1), Symbol: symbol, Mount: s.mountOf(name),
		})
		k = int(s.match[k+2]) + 1
	}
}

// newRouter records a router that the file creates, with the prefix that the router gives its
// routes and the definition that creates it.
func (s *jsScan) newRouter(target, prefix string) {
	s.routers[target] = prefix
	if outer := s.outerName(); outer != "" {
		s.routerScope[target] = outer
	} else {
		delete(s.routerScope, target)
	}
}

// returnRouter reads `return router` in a function that creates the router. Whoever mounts what
// the function returns mounts the router, so the routes of the router are the function's routes.
func (s *jsScan) returnRouter(i int) {
	if s.kind(i+1) != tkIdent || s.line(i+1) != s.line(i) {
		return
	}
	switch s.p(i + 2) {
	case ';', '}', ')':
	default:
		if s.line(i+2) == s.line(i) {
			return
		}
	}
	name := s.text(i + 1)
	scope, ok := s.routerScope[name]
	if _, router := s.routers[name]; router && ok && scope == s.outerName() {
		s.returnedBy[name] = scope
	}
}

// mount records that the router that an argument names is registered under a prefix, on the
// router or the application that the receiver names.
func (s *jsScan) mount(i int, receiver, prefix string, arg jsArg) {
	first := arg.start
	if s.is(first, "await") {
		first++
	}
	name := ""
	imp := -1
	switch {
	case s.kind(first) != tkIdent:
		return
	case (s.is(first, "require") || s.is(first, "import")) && s.p(first+1) == '(':
		spec, ok := s.str(first + 2)
		if !ok || spec == "" {
			return
		}
		// The walk adds the import when it reaches the token, so the mount names the next import.
		imp = len(s.f.Imports)
		name = defaultMount
	case arg.end-first == 1:
		name = s.text(first)
	case s.p(first+1) == '.' && s.kind(first+2) == tkIdent && s.p(first+3) == '(':
		switch string(s.word(first + 2)) {
		case "routes", "middleware", "fetch", "handler", "callback":
			name = s.text(first)
		default:
			return
		}
	case s.p(first+1) == '(' && int(s.match[first+1]) == arg.end-1:
		name = s.text(first)
	default:
		return
	}
	if binding, ok := s.locals[name]; ok && imp < 0 {
		imp = int(binding.imp)
		// The other file knows the router by the name that it exports.
		name = defaultMount
		if binding.kind == bindNamed {
			name = binding.orig
		}
	}
	on := s.mountOf(receiver)
	if len(s.f.Mounts) < maxMounts && s.f.once("mount", name, prefix, on) {
		s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: name, Prefix: architecture.NormalAddress(prefix), Line: s.line(i), Import: imp, On: on})
	}
}

// defaultMount names the router that a file exports as its default export, in a Mount and in the
// Mount field of an Endpoint.
const defaultMount = "default"

func (s *jsScan) useCall(i int, name string) {
	args, _ := s.args(i + 1)
	if len(args) < 2 {
		return
	}
	class := s.receiverClass(name)
	if class == rcClient || class == rcSoftClient || class == rcUnknown && !s.serverLib() {
		return
	}
	if literal, ok := s.address(args[0]); ok && strings.HasPrefix(literal, "/") && s.kind(args[0].start) == tkString {
		s.mount(i, name, literal, args[len(args)-1])
	}
}

func (s *jsScan) registerCall(i int, name string) {
	args, _ := s.args(i + 1)
	if len(args) < 2 {
		return
	}
	if class := s.receiverClass(name); class == rcClient || class == rcSoftClient {
		return
	}
	if prefix := s.propText(args[1].start, "prefix"); strings.HasPrefix(prefix, "/") {
		s.mount(i, name, prefix, args[0])
	}
}

type jsKey struct {
	name string
	at   int
}

// objectKeys returns the keys of the object literal at open.
func (s *jsScan) objectKeys(open int) []jsKey {
	closing := int(s.match[open])
	var keys []jsKey
	entry := true
	for k := open + 1; k < closing && len(keys) < architecture.MaxEndpoints; {
		if s.p(k) == ',' {
			entry = true
			k++
			continue
		}
		if entry {
			entry = false
			at := k
			for steps := 0; steps < 4; steps++ {
				if s.p(at) == '*' || (s.is(at, "async") || s.is(at, "get") || s.is(at, "set")) && (s.kind(at+1) == tkIdent || s.p(at+1) == '*') {
					at++
					continue
				}
				break
			}
			if s.kind(at) == tkIdent {
				switch s.p(at + 1) {
				case '(', ':', ',', '}':
					keys = append(keys, jsKey{s.text(at), at})
				}
				k = at + 1
				continue
			}
		}
		k = s.skip(k)
	}
	return keys
}

// upperFirst returns a name with its first letter as a capital.
func upperFirst(name string) string {
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		return name
	}
	return string(name[0]-('a'-'A')) + name[1:]
}

// rpcEndpoint records a method of a service of Connect that the file answers.
func (s *jsScan) rpcEndpoint(service, method, symbol string, at int) {
	s.f.endpoint(architecture.Endpoint{
		Kind: architecture.KindRPC, Address: "/" + service + "/" + upperFirst(method), Line: s.line(at), Symbol: symbol,
		Keys: []string{architecture.RPCServiceKey(service, method), architecture.RPCStemKey(service, method), architecture.RPCMethodKey(method)},
		Doc:  s.docAt(at),
	})
}

// serviceCall reads router.service(Service, { method() {} }).
func (s *jsScan) serviceCall(i int) {
	args, _ := s.args(i + 1)
	if len(args) < 2 || s.p(args[1].start) != '{' || s.match[args[1].start] < 0 {
		return
	}
	last := args[0].end - 1
	if s.kind(last) != tkIdent || args[0].end-args[0].start != 1 && s.p(last-1) != '.' {
		return
	}
	service := s.text(last)
	if !isUpper(service) || !strings.HasSuffix(service, "Service") && !s.bound(service) {
		return
	}
	for _, key := range s.objectKeys(args[1].start) {
		s.rpcEndpoint(service, key.name, key.name, key.at)
	}
}

// rpcCall reads router.rpc(Service.method.name, handler) and router.rpc(Service, Service.methods.name, handler).
func (s *jsScan) rpcCall(i int) {
	args, _ := s.args(i + 1)
	for at, arg := range args {
		if at > 1 || arg.end-arg.start != 5 {
			continue
		}
		k := arg.start
		if s.kind(k) != tkIdent || s.p(k+1) != '.' || !s.is(k+2, "method") && !s.is(k+2, "methods") || s.p(k+3) != '.' || s.kind(k+4) != tkIdent {
			continue
		}
		service := s.text(k)
		if !isUpper(service) {
			return
		}
		s.rpcEndpoint(service, s.text(k+4), s.text(k+4), i)
		return
	}
}

// clientWord reports whether a name of a variable or of a property says that it holds clients of
// remote calls.
func clientWord(name string) (client, generic bool) {
	switch strings.ToLower(name) {
	case "clients", "client", "api", "apis", "rpc":
		return true, true
	}
	for _, suffix := range []string{"Client", "Clients", "Api", "Rpc"} {
		if strings.HasSuffix(name, suffix) {
			return true, false
		}
	}
	return false, false
}

// clientCall reads a call such as clients.files.listCheckouts(...) as a remote call. The chain of
// names before the method must show that the value is a client.
func (s *jsScan) clientCall(i int, method string) {
	if len(method) < 3 || isUpper(method) || jsPlainMethods[method] || strings.HasPrefix(method, "use") && len(method) > 3 && isUpper(method[3:]) {
		return
	}
	var chain [8]int
	count := 0
	for k := i - 1; count < len(chain); {
		// The token at k is the "." before a name that is already read.
		at := k - 1
		if s.p(at) == '!' {
			at--
		}
		switch {
		case s.kind(at) == tkIdent:
		case s.p(at) == ')' && s.match[at] > 0 && s.kind(int(s.match[at])-1) == tkIdent:
			at = int(s.match[at]) - 1
		default:
			at = -1
		}
		if at < 0 {
			break
		}
		chain[count] = at
		count++
		if c := s.p(at - 1); c != '.' && c != chChain {
			break
		}
		k = at - 1
	}
	if count == 0 {
		return
	}
	owner := s.text(chain[0])
	service, created := s.rpcClients[owner]
	qualified := created
	ownerGeneric := false
	for at := 0; at < count; at++ {
		name := string(s.raw(chain[at]))
		if _, ok := s.httpClients[name]; ok || s.apps[name] || name == "console" || name == "window" || name == "document" || name == "process" || name == "Math" || name == "JSON" || name == "Object" {
			return
		}
		if _, ok := s.routers[name]; ok {
			return
		}
		client, generic := clientWord(name)
		if client {
			qualified = true
			if at == 0 {
				ownerGeneric = generic
			}
		}
	}
	if !qualified || s.redisLike(owner) {
		return
	}
	var keys []string
	switch {
	case created:
		keys = append(keys, architecture.RPCServiceKey(service, method), architecture.RPCStemKey(service, method))
	case !ownerGeneric:
		keys = append(keys, architecture.RPCStemKey(owner, method))
	}
	keys = append(keys, architecture.RPCMethodKey(method))
	s.f.call(architecture.RemoteCall{Kind: architecture.KindRPC, Address: owner + "." + method, Line: s.line(i), Symbol: s.curName(), Keys: keys})
}

// browserStore reads a use of localStorage or sessionStorage.
func (s *jsScan) browserStore(i int) {
	if s.p(i+1) != '.' || s.kind(i+2) != tkIdent || s.p(i+3) != '(' {
		return
	}
	write := false
	switch string(s.word(i + 2)) {
	case "getItem":
	case "setItem", "removeItem", "clear":
		write = true
	default:
		return
	}
	name := s.text(i)
	key := ""
	switch s.kind(i + 4) {
	case tkString:
		key, _ = s.str(i + 4)
	case tkIdent:
		if c := s.p(i + 5); c == ',' || c == ')' {
			key = s.consts[string(s.word(i+4))]
		}
	}
	if key != "" && len(key) <= 80 {
		name += ":" + key
	}
	s.f.store(architecture.StoreUse{Kind: "browser", Name: name, Line: s.line(i), Symbol: s.curName(), Write: write})
}

// spawn reads a call that starts a program.
func (s *jsScan) spawn(i int, word string) {
	at := i + 2
	if s.p(at) == '[' {
		at++
	}
	command, ok := s.str(at)
	if !ok || command == "" {
		return
	}
	if word != "exec" && word != "execSync" && word != "execaCommand" && word != "execaCommandSync" {
		if fields := strings.Fields(command); len(fields) > 0 && s.kind(at) == tkString {
			command = fields[0]
		}
	}
	s.f.program(command, s.line(i), s.curName())
}

// queue reads new Queue("name") and new Worker("name", handler) of a queue library.
func (s *jsScan) queue(i int, word string) {
	name, ok := s.str(i + 2)
	if !ok || name == "" || s.kind(i+2) != tkString {
		return
	}
	if target := s.assignTarget(i); target != "" && word == "Queue" && len(s.queues) < 200 {
		s.queues[target] = name
	}
	s.f.store(architecture.StoreUse{Kind: "queue", Name: name, Line: s.line(i), Symbol: s.curName()})
	if word == "Worker" {
		s.f.endpoint(architecture.Endpoint{Kind: architecture.KindConsumer, Address: name, Line: s.line(i), Symbol: s.curName()})
	}
}

// topic reads producer.send({ topic: "name" }) and consumer.subscribe({ topic: "name" }).
func (s *jsScan) topic(i int, word string) {
	name := s.propText(i+2, "topic")
	if name == "" {
		return
	}
	s.f.store(architecture.StoreUse{Kind: "topic", Name: name, Line: s.line(i), Symbol: s.curName(), Write: word == "send"})
	if word == "subscribe" {
		s.f.endpoint(architecture.Endpoint{Kind: architecture.KindConsumer, Address: name, Line: s.line(i), Symbol: s.curName()})
	}
}

// redisWrites says for each command of a key-value store whether it writes: 1 reads, 2 writes.
var redisWrites = map[string]int{
	"get": 1, "mget": 1, "hget": 1, "hgetall": 1, "exists": 1, "ttl": 1, "lrange": 1, "smembers": 1, "zrange": 1,
	"getItem": 1, "set": 2, "setex": 2, "mset": 2, "del": 2, "delete": 2, "hset": 2, "hdel": 2, "incr": 2, "decr": 2,
	"expire": 2, "lpush": 2, "rpush": 2, "sadd": 2, "srem": 2, "zadd": 2, "put": 2, "setItem": 2, "removeItem": 2,
}

// redisLike reports whether a name says that the value is a client of a key-value store.
func (s *jsScan) redisLike(name string) bool {
	switch name {
	case "redis", "redisClient", "kv", "KV":
		return true
	}
	return strings.HasSuffix(name, "Redis") || strings.HasSuffix(name, "KV")
}

func (s *jsScan) redisCall(i int, word string) {
	mode := redisWrites[word]
	if mode == 0 {
		return
	}
	key, ok := s.str(i + 2)
	if !ok || key == "" || len(key) > 100 {
		return
	}
	// A key with a variable part is named by its pattern.
	key = strings.ReplaceAll(key, "${}", "*")
	s.f.store(architecture.StoreUse{Kind: "key", Name: key, Line: s.line(i), Symbol: s.curName(), Write: mode == 2})
}

// ---- screens ---------------------------------------------------------------------------

// element reads an opening tag.
func (s *jsScan) element(i int) {
	for _, at := range s.stack {
		s.syms[at].hasJSX = true
	}
	name := s.raw(i)
	if len(name) == 0 || len(name) > maxName {
		return
	}
	first, member := string(name), ""
	if dot := strings.IndexByte(first, '.'); dot >= 0 {
		first, member = first[:dot], first[dot+1:]
	}
	if !isUpper(first) && member == "" {
		return
	}
	if binding, ok := s.locals[first]; ok {
		used := binding.orig
		if binding.kind != bindNamed {
			if binding.kind == bindNamespace {
				used = ""
			}
			if member != "" {
				used = member
			}
		}
		s.f.use(s.cur(), s.line(i), int(binding.imp), used)
	} else if len(s.jsxUsed) < 2000 {
		s.jsxUsed[first] = true
	}
	base := first
	if member != "" {
		base = member[strings.LastIndexByte(member, '.')+1:]
	}
	router := s.libs["preact-router"] || s.libs["preact-iso"]
	if strings.HasSuffix(base, "Route") || router {
		s.routeElement(i, base, strings.HasSuffix(base, "Route"))
	}
}

// routeElement reads the attributes of a tag that may declare a route.
func (s *jsScan) routeElement(i int, tag string, table bool) {
	route, symbol := "", ""
	hasRoute := false
	k := i + 1
	closed := false
scan:
	for steps := 0; steps < 48; steps++ {
		switch s.kind(k) {
		case tkJSXAttr:
			attr := string(s.raw(k))
			switch {
			case s.kind(k+1) == tkString:
				if attr == "path" {
					route, _ = s.str(k + 1)
					hasRoute = true
				}
				k += 2
			case s.p(k+1) == '{':
				value := k + 2
				switch attr {
				case "path":
					if text, ok := s.str(value); ok && (s.kind(value) == tkString || s.kind(value) == tkTemplate) {
						route, hasRoute = text, true
					}
				case "component", "Component":
					if s.kind(value) == tkIdent {
						symbol = s.text(value)
					}
				case "element", "render", "children":
					for j, tries := value, 0; j < int(s.match[k+1]) && tries < 8; j, tries = j+1, tries+1 {
						if s.kind(j) == tkJSXOpen && isUpper(s.text(j)) {
							symbol = s.text(j)
							// A guard or a layout that wraps one element stands for that element.
							for wraps := 0; wraps < 3 && s.kind(j+1) == tkJSXEnd && s.toks[j+1].ch == '>' && s.kind(j+2) == tkJSXOpen && isUpper(s.text(j+2)); wraps++ {
								j += 2
								symbol = s.text(j)
							}
							break
						}
					}
				}
				k = s.skip(k + 1)
			default:
				if attr == "index" {
					hasRoute = true
				}
				k++
			}
		case tkJSXEnd:
			closed = s.toks[k].ch == '/'
			break scan
		case tkPunct:
			if s.p(k) != '{' {
				break scan
			}
			k = s.skip(k)
		default:
			break scan
		}
	}
	if !hasRoute {
		return
	}
	if !table {
		// A router of Preact gives the path to the component itself.
		symbol = tag
	} else if symbol == "" && !closed && s.kind(k+1) == tkJSXOpen && isUpper(s.text(k+1)) {
		symbol = s.text(k + 1)
	}
	if table && len(s.routes) > 0 && !strings.HasPrefix(route, "/") && route != "*" {
		// A route inside a route continues the address of the outer one.
		route = joinRoute(s.routes[len(s.routes)-1].prefix, route)
	}
	if route != "" && route != "*" && !strings.HasPrefix(route, "/") {
		route = "/" + route
	}
	if table && !closed && s.kind(k) == tkJSXEnd && route != "*" {
		// The element opens when the walk reaches the end of its tag, after its attributes.
		s.opening = routeFrame{depth: k, prefix: route}
	}
	if symbol == "" || !isUpper(symbol) {
		return
	}
	s.f.screen(architecture.Screen{Line: s.line(i), Symbol: symbol, Route: route, Label: symbol})
}

// routeObject reads an entry of a table of routes: an object with a path and a component.
func (s *jsScan) routeObject(i int) {
	if c := s.p(i - 1); c != '{' && c != ',' || len(s.braces) == 0 {
		return
	}
	if k := s.kind(i + 2); k != tkString && k != tkTemplate {
		return
	}
	route, ok := s.str(i + 2)
	if !ok || len(route) > 200 {
		return
	}
	open := int(s.braces[len(s.braces)-1])
	for len(s.routeStack) > 0 && int(s.match[s.routeStack[len(s.routeStack)-1].open]) < i {
		s.routeStack = s.routeStack[:len(s.routeStack)-1]
	}
	symbol, children := s.routeTarget(open)
	if symbol == "" && !children {
		return
	}
	full := route
	if !strings.HasPrefix(route, "/") && route != "*" && route != "**" {
		parent := "/"
		if depth := len(s.routeStack); depth > 0 {
			parent = s.routeStack[depth-1].full
		}
		full = joinRoute(parent, route)
	}
	if children && len(s.routeStack) < 64 {
		s.routeStack = append(s.routeStack, jsRoute{int32(open), full})
	}
	if symbol != "" {
		s.f.screen(architecture.Screen{Line: s.line(i), Symbol: symbol, Route: full, Label: symbol})
	}
}

// routeTarget finds the component of an entry of a table of routes, and whether the entry has children.
func (s *jsScan) routeTarget(open int) (symbol string, children bool) {
	closing := int(s.match[open])
	for k, steps := open+1, 0; k < closing && steps < 64; steps++ {
		if s.kind(k) == tkIdent && s.p(k+1) == ':' && (s.p(k-1) == '{' || s.p(k-1) == ',') {
			value := k + 2
			switch string(s.word(k)) {
			case "children", "routes":
				children = true
			case "component", "Component", "view", "page", "lazy", "loadComponent":
				switch {
				case s.kind(value) == tkIdent && !s.is(value, "async") && !s.is(value, "function") && s.p(value+1) != chArrow:
					symbol = s.text(value)
					if s.p(value+1) == '.' && s.kind(value+2) == tkIdent {
						symbol = s.text(value + 2)
					}
				default:
					for j, tries := value, 0; tries < 12 && j < closing; j, tries = j+1, tries+1 {
						if s.is(j, "import") && s.p(j+1) == '(' {
							if spec, ok := s.str(j + 2); ok && spec != "" {
								symbol = componentName(spec)
							}
							break
						}
					}
				}
			case "element":
				if s.kind(value) == tkJSXOpen && isUpper(s.text(value)) {
					symbol = s.text(value)
				}
			}
		}
		k = s.skip(k)
	}
	return symbol, children
}

// ---- the end of the analysis -----------------------------------------------------------

// fileDoc finds the comment that describes the file: the first comment that is not for a tool and
// that stands before the code or among the leading imports.
func (s *jsScan) fileDoc(lx *jsLexer) {
	for _, comment := range lx.comments {
		text := string(s.src[comment.start:comment.end])
		leading := comment.before == 0
		if leading || comment.start < 3000 {
			if generatedComment(text) {
				s.f.hint("generated")
			}
		}
		if int(comment.before) >= s.prologue && !leading {
			break
		}
		if leading && deprecatedComment(text) {
			s.f.hint("deprecated")
		}
		if s.f.Doc != "" || directiveComment(text) || generatedComment(text) {
			continue
		}
		s.f.Doc = docSentence(text)
	}
}

func (s *jsScan) finish(lx *jsLexer) {
	facts := s.f.FileFacts
	for at := range s.syms {
		sym := &s.syms[at]
		if isUpper(sym.Name) && (sym.fn || sym.Kind == "class") && sym.Kind != "method" && (sym.hasJSX || sym.fn && s.jsxUsed[sym.Name]) {
			sym.Kind = "component"
		}
		sym.EndLine = s.endLine(int(sym.end))
		if sym.EndLine < sym.Line {
			sym.EndLine = sym.Line
		}
		facts.Symbols = append(facts.Symbols, sym.Symbol)
	}
	if len(s.returnedBy) > 0 {
		// The routes of a router that a function returns are mounted wherever the function's
		// result is mounted.
		for at := range facts.Endpoints {
			if scope, ok := s.returnedBy[facts.Endpoints[at].Mount]; ok {
				facts.Endpoints[at].Mount = scope
			}
		}
		for at := range facts.Mounts {
			if scope, ok := s.returnedBy[facts.Mounts[at].On]; ok {
				facts.Mounts[at].On = scope
			}
		}
	}
	if s.defaultName != "" && s.defaultName != defaultMount {
		// A file that mounts this router, or the plugin function that holds these routes, by its
		// default export cannot know its name here. A name that is a mount of this file is a router
		// or an outer definition of the file, so it is the default export itself.
		for at := range facts.Endpoints {
			if facts.Endpoints[at].Mount == s.defaultName {
				facts.Endpoints[at].Mount = defaultMount
			}
		}
		for at := range facts.Mounts {
			if facts.Mounts[at].On == s.defaultName {
				facts.Mounts[at].On = defaultMount
			}
		}
	}
	if s.isTest || s.testCalls {
		s.f.hint("test")
	}
	if lx.shebang {
		base := path.Base(s.file)
		s.f.entry(architecture.Entry{Kind: "command", Line: 1, Label: strings.TrimSuffix(base, path.Ext(base))})
		s.f.hint("script")
	}
	if s.isTest || s.testCalls {
		// A test draws components and starts servers of its own, which are not parts of the product.
		facts.Entries, facts.Screens = nil, nil
		return
	}
	s.settleTables()
	s.edgeFunction()
	s.pathFacts()
}

// routeSegments turns the folders of a route of the file system into the address of the route.
func routeSegments(segments []string) string {
	var out []string
	for _, segment := range segments {
		switch {
		case segment == "" || segment == "index" || segment == "page" || segment == "route" || strings.HasPrefix(segment, "+") ||
			strings.HasPrefix(segment, "(") && strings.HasSuffix(segment, ")") || strings.HasPrefix(segment, "@"):
			continue
		case strings.HasPrefix(segment, "[[...") && strings.HasSuffix(segment, "]]"):
			segment = ":" + segment[5:len(segment)-2] + "*"
		case strings.HasPrefix(segment, "[...") && strings.HasSuffix(segment, "]"):
			segment = ":" + segment[4:len(segment)-1] + "*"
		case strings.HasPrefix(segment, "[") && strings.HasSuffix(segment, "]"):
			segment = ":" + segment[1:len(segment)-1]
		}
		out = append(out, segment)
	}
	return "/" + strings.Join(out, "/")
}

// endpointRoute turns the folders of a route of the file system into the normal address of an
// endpoint. A route that catches every path below a folder, such as [...nextauth], answers the
// whole subtree, which an address that ends with a slash says.
func endpointRoute(segments []string) string {
	if n := len(segments); n > 0 && (strings.HasPrefix(segments[n-1], "[...") || strings.HasPrefix(segments[n-1], "[[...")) {
		return strings.TrimSuffix(architecture.NormalAddress(routeSegments(segments[:n-1])), "/") + "/"
	}
	return architecture.NormalAddress(routeSegments(segments))
}

// pathFacts adds the screens and the addresses that the place of the file declares.
func (s *jsScan) pathFacts() {
	segments := strings.Split(s.file, "/")
	last := len(segments) - 1
	base := segments[last]
	// The name of a route such as [...slug].ts holds dots of its own, so the extension starts at
	// the first dot after the last bracket.
	stem := base
	from := strings.LastIndexByte(stem, ']') + 1
	if dot := strings.IndexByte(stem[from:], '.'); dot >= 0 && from+dot > 0 {
		stem = stem[:from+dot]
	}
	folder := func(name string) int {
		for at := 0; at < last; at++ {
			if segments[at] == name {
				return at
			}
		}
		return -1
	}
	var component, exported *jsSym
	for at := range s.syms {
		sym := &s.syms[at]
		if s.single && at == 0 || sym.Name == s.defaultName && sym.Kind == "component" {
			component = sym
			break
		}
	}
	for at := range s.syms {
		if sym := &s.syms[at]; sym.Kind == "component" && sym.Exported && exported == nil {
			exported = sym
		}
	}
	if component == nil {
		component = exported
	}
	screen := func(route string) {
		line, symbol := 1, ""
		if component != nil {
			line, symbol = component.Line, component.Name
		}
		label := symbol
		if label == "" || label == "default" {
			label = route
		}
		s.f.screen(architecture.Screen{Line: line, Symbol: symbol, Route: route, Label: label})
	}
	methods := func(route string) {
		answered := map[string]bool{}
		for _, sym := range s.syms {
			if sym.Exported && slices.Contains(routeVerbs, sym.Name) && !answered[sym.Name] {
				answered[sym.Name] = true
				s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Method: sym.Name, Address: route, Line: sym.Line, Symbol: sym.Name, Doc: sym.Doc})
			}
		}
		// A method that is exported by a renamed export, from another module or from a
		// destructuring, such as the handlers of NextAuth.
		for _, verb := range routeVerbs {
			if export, ok := s.verbExports[verb]; ok && !answered[verb] {
				answered[verb] = true
				s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Method: verb, Address: route, Line: export.line, Symbol: export.symbol})
			}
		}
		if len(answered) == 0 {
			// A file of routes without a method of its own answers whatever its default export or
			// its fallback answers.
			line, symbol := 1, ""
			for _, sym := range s.syms {
				if sym.Exported && (sym.Name == s.defaultName || sym.Name == "fallback") {
					line, symbol = sym.Line, sym.Name
					break
				}
			}
			s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Address: route, Line: line, Symbol: symbol})
		}
	}
	app, pages, routes := folder("app"), folder("pages"), folder("routes")
	switch {
	case app >= 0 && stem == "page" && (component != nil || strings.HasSuffix(base, ".mdx")):
		screen(routeSegments(segments[app+1 : last]))
		return
	case app >= 0 && stem == "route":
		methods(endpointRoute(segments[app+1 : last]))
		return
	case routes >= 0 && strings.HasPrefix(stem, "+page") && s.single:
		screen(routeSegments(segments[routes+1 : last]))
		return
	case routes >= 0 && stem == "+server":
		methods(endpointRoute(segments[routes+1 : last]))
		return
	case pages >= 0 && last > pages+1 && segments[pages+1] == "api" && s.defaultName != "":
		symbol := s.defaultName
		line := 1
		for _, sym := range s.syms {
			if sym.Name == symbol {
				line = sym.Line
			}
		}
		rest := append(append([]string{}, segments[pages+1:last]...), stem)
		s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Address: endpointRoute(rest), Line: line, Symbol: symbol})
		return
	case pages >= 0 && !isUpper(stem) && !strings.HasPrefix(stem, "_") && (s.single || s.defaultName != "" && component != nil):
		rest := append(append([]string{}, segments[pages+1:last]...), stem)
		screen(routeSegments(rest))
		return
	}
	for _, name := range []string{"screens", "pages", "views", "routes"} {
		at := folder(name)
		if at < 0 || !screenFile(segments[at+1:last], stem, name == "screens" || name == "views") {
			continue
		}
		// A file of screens draws one screen. The other components that it exports are its parts.
		best, rank := (*jsSym)(nil), 0
		plain := strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "").Replace(stem))
		for at := range s.syms {
			sym := &s.syms[at]
			if sym.Kind != "component" || !sym.Exported {
				continue
			}
			lower := strings.ToLower(sym.Name)
			score := 1
			switch {
			case sym.Name == s.defaultName || s.single && at == 0:
				score = 5
			case lower == plain:
				score = 4
			case strings.HasPrefix(lower, plain) || strings.HasSuffix(lower, plain):
				score = 3
			case strings.HasSuffix(lower, "page") || strings.HasSuffix(lower, "screen") || strings.HasSuffix(lower, "view") || strings.HasSuffix(lower, "tab"):
				score = 2
			}
			if score > rank {
				best, rank = sym, score
			}
		}
		if best != nil {
			s.f.screen(architecture.Screen{Line: best.Line, Symbol: best.Name, Label: best.Name})
		}
		return
	}
}

// screenFile reports whether a file below a folder of screens is a screen itself. The folders
// are the ones between the folder of screens and the file. In a folder named screens or views, a
// file deeper down is a part of a screen unless its name says that it is the screen.
func screenFile(folders []string, stem string, shallow bool) bool {
	for _, folder := range folders {
		switch folder {
		case "components", "parts", "widgets", "lib", "hooks", "utils", "helpers", "shared", "common", "internal":
			return false
		}
		if strings.HasPrefix(folder, "_") {
			return false
		}
	}
	if len(folders) == 0 || !shallow {
		return true
	}
	switch stem {
	case "index", "page", "screen", "view", "main":
		return true
	}
	return strings.EqualFold(stem, folders[len(folders)-1])
}
