package langs

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/architecture"
)

// Route groups put a prefix in front of the routes that they hold. ASP.NET Core minimal APIs name a
// group with MapGroup, and Laravel wraps routes in a group with a prefix. The scan composes the
// prefixes inside a file, so that a website's request meets the route at its whole address. A
// prefix that another file gives is left to the join step through a mount.

// calledString is a string literal that is the first argument of a call.
type calledString struct {
	call, text string
}

// callStrings returns, in the order of the line, each call whose first argument is a string, with
// that string. A named argument (prefix: "/api") counts as the first argument.
func (s *lightScan) callStrings(line int) []calledString {
	start := s.m.lines.startOf(line)
	end := len(s.m.code)
	if line < len(s.m.lines.starts) {
		end = int(s.m.lines.starts[line])
	}
	src := s.m.src
	skip := func(at int, chars string) int {
		for at >= start && strings.IndexByte(chars, src[at]) >= 0 {
			at--
		}
		return at
	}
	var out []calledString
	for at := s.m.stringAt(start); at >= 0 && at < len(s.m.strings) && int(s.m.strings[at].start) < end && len(out) < 8; at++ {
		p := skip(int(s.m.strings[at].start)-1, "\"'@$ \t")
		if p >= start && src[p] == ':' && (p == start || src[p-1] != ':') {
			p = skip(p-1, " \t")
			for p >= start && isWordByte(src[p]) {
				p--
			}
			p = skip(p, " \t")
		}
		if p < start || src[p] != '(' {
			continue
		}
		name := skip(p-1, " \t")
		if name >= start && src[name] == '>' {
			// A generic call names its type between angle brackets: MapHub<ChatHub>("/chat").
			for name >= start && src[name] != '<' && name > int(s.m.strings[at].start)-200 {
				name--
			}
			name = skip(name-1, " \t")
		}
		from := name
		for from >= start && isWordByte(src[from]) {
			from--
		}
		if from < name {
			out = append(out, calledString{call: string(src[from+1 : name+1]), text: s.m.text(at)})
		}
	}
	return out
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// maxCallBytes is the longest call whose closing bracket is looked for.
const maxCallBytes = 8 << 10

// closeOf returns the offset of the bracket that closes the bracket at open, or -1. Strings and
// comments are blank in the masked code, so their brackets do not count.
func (m *maskedCode) closeOf(open int) int {
	depth := 0
	for at := open; at < len(m.code) && at < open+maxCallBytes; at++ {
		switch m.code[at] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				return at
			}
		}
	}
	return -1
}

// stringsBetween returns the indexes of the strings that start between two offsets.
func (m *maskedCode) stringsBetween(from, to int) []int {
	var out []int
	for at := m.stringAt(from); at >= 0 && at < len(m.strings) && int(m.strings[at].start) < to && len(out) < 64; at++ {
		out = append(out, at)
	}
	return out
}

// skipBlank returns the first offset at or after at that is not a space or a line break.
func skipBlank(code []byte, at int) int {
	for at < len(code) && (code[at] == ' ' || code[at] == '\t' || code[at] == '\n' || code[at] == '\r') {
		at++
	}
	return at
}

// leadsArgument reports whether the string at an index is the whole start of an argument of a
// call: only blanks, and an argument name with a colon, stand between it and the bracket or
// comma before it. A named property such as Name = "x" is not an argument.
func (m *maskedCode) leadsArgument(at int) bool {
	p := int(m.strings[at].start) - 1
	for p >= 0 && (m.src[p] == '"' || m.src[p] == '\'' || m.src[p] == '@' || m.src[p] == '$') {
		p--
	}
	for ; p >= 0; p-- {
		switch c := m.code[p]; {
		case c == '(' || c == ',' || c == '[':
			return true
		case c == ':' || isWordByte(c) || c == ' ' || c == '\t' || c == '\n' || c == '\r':
		default:
			return false
		}
	}
	return false
}

// ---- ASP.NET Core minimal APIs ---------------------------------------------------------------------

var (
	// csChain is a statement that starts a chain of calls on a variable, optionally assigned.
	csChain = regexp.MustCompile(`^(?:(?:var|[\w<>?.]+)\s+)?(?:(\w+)\s*=\s*)?(\w+)\s*\.`)
	// csMapperDefinition is an extension method that maps routes onto what it is called on:
	// static RouteGroupBuilder MapOrders(this RouteGroupBuilder group).
	csMapperDefinition = regexp.MustCompile(`\bstatic\s+[\w<>?.]+\s+(Map\w+)\s*\(\s*this\s+[\w<>?.]+\s+(\w+)`)
	// csMapperCall calls a mapper without arguments: api.MapOrders().
	csMapperCall = regexp.MustCompile(`\.\s*(Map\w+)\s*\(\s*\)`)
	// csOwnMaps are the parameterless Map calls of ASP.NET Core itself, which map no project routes.
	csOwnMaps = regexp.MustCompile(`^Map(?:Controllers|DefaultControllerRoute|RazorPages|StaticAssets|OpenApi|BlazorHub|FallbackToPage|Fallback|Group|Hub|HealthChecks|Swagger|GrpcReflectionService)$`)
	// csVerbs are the calls that map one route, with the method that each answers. A hub of SignalR
	// answers any method, and MapMethods the methods that it lists.
	csVerbs = map[string]string{
		"MapGet": "GET", "MapPost": "POST", "MapPut": "PUT", "MapDelete": "DELETE", "MapPatch": "PATCH",
		"MapHub": "", "MapMethods": "",
	}
	// csMethodNames are the constants of HttpMethods that MapMethods may list.
	csMethodNames = regexp.MustCompile(`\bHttpMethods\.(Get|Post|Put|Delete|Patch|Head|Options)\b`)
)

// csListedVerbs returns the methods that a MapMethods call on a line lists after its route, as
// strings or as constants of HttpMethods. A list that the line does not spell out is any method.
func (s *lightScan) csListedVerbs(line int, route string) []string {
	var out []string
	passed := false
	for _, text := range s.lineStrings(line) {
		if !passed {
			passed = text == route
			continue
		}
		if verb := strings.ToUpper(text); pyVerbs[verb] && !slices.Contains(out, verb) {
			out = append(out, verb)
		}
	}
	for _, match := range csMethodNames.FindAllSubmatch(s.lineCode(line), 7) {
		if verb := strings.ToUpper(string(match[1])); !slices.Contains(out, verb) {
			out = append(out, verb)
		}
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// csGroup is the prefix of a route group, and the mapper that the group lies in, if any. The join
// step adds the prefix of each place that calls that mapper.
type csGroup struct {
	prefix, mount string
}

// csMapper is an extension method of the file that maps routes onto its parameter.
type csMapper struct {
	name, param string
	end         int
}

// csRoutes reads a line of C# that maps routes or groups. It reports whether the line did.
func (s *lightScan) csRoutes(line int, code []byte) bool {
	if match := csMapperDefinition.FindSubmatch(code); match != nil {
		if end := s.b.bodyEnd(s.m, line); end > line && len(s.csMappers) < 64 {
			s.csMappers = append(s.csMappers, csMapper{name: string(match[1]), param: string(match[2]), end: end})
		}
		return false
	}
	chain := csChain.FindSubmatch(code)
	if chain == nil {
		return false
	}
	group := s.csGroupOf(string(chain[2]), line)
	grouped := false
	for _, call := range s.callStrings(line) {
		if call.call == "MapGroup" {
			group.prefix, grouped = joinRoute(group.prefix, call.text), true
			continue
		}
		if method, ok := csVerbs[call.call]; ok {
			_, symbol := s.enclosing(line)
			methods := []string{method}
			if call.call == "MapMethods" {
				methods = s.csListedVerbs(line, call.text)
			}
			for _, method := range methods {
				s.httpEndpoint(method, joinRoute(group.prefix, call.text), line, symbol, group.mount)
			}
			return true
		}
	}
	if grouped && len(chain[1]) > 0 && len(s.csGroups) < 64 {
		if s.csGroups == nil {
			s.csGroups = map[string]csGroup{}
		}
		s.csGroups[string(chain[1])] = group
	}
	// A mapper called on a group gets the group's prefix. The mapper may sit in any namespace that
	// the file uses, so the file states the mount once for its own folder, once for each using, and
	// once for any C# file, which a global using or the global namespace makes visible. A mapper
	// called inside another mapper is mounted on that mapper, so that a chain of mappers composes.
	if group.prefix != "" || group.mount != "" {
		for _, match := range csMapperCall.FindAllSubmatch(code, 4) {
			name := string(match[1])
			if csOwnMaps.MatchString(name) || name == group.mount {
				continue
			}
			s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: name, Prefix: group.prefix, Line: line, Import: architecture.MountLocal, On: group.mount},
				architecture.Mount{Name: name, Prefix: group.prefix, Line: line, Import: architecture.MountAnywhere, On: group.mount})
			for at, spec := range s.f.Imports {
				if spec.Line < line && len(s.f.Mounts) < 200 {
					s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: name, Prefix: group.prefix, Line: line, Import: at, On: group.mount})
				}
			}
			grouped = true
		}
	}
	return grouped
}

// csGroupOf returns the group that a variable names on a line: a group of the file, the parameter
// of the mapper that holds the line, or no group.
func (s *lightScan) csGroupOf(name string, line int) csGroup {
	if group, ok := s.csGroups[name]; ok {
		return group
	}
	for at := len(s.csMappers) - 1; at >= 0; at-- {
		if mapper := s.csMappers[at]; mapper.param == name && line <= mapper.end {
			return csGroup{mount: mapper.name}
		}
	}
	return csGroup{}
}

// ---- Laravel ---------------------------------------------------------------------------------------

var (
	// phGroup opens a group of routes with a closure: Route::prefix('v1')->group(function () {,
	// Route::middleware('auth')->group(fn () ..., or Route::group(['prefix' => 'v1'], function () {.
	phGroup = regexp.MustCompile(`^Route::(?:\w+\(.*\)\s*->\s*)*group\(.*\b(?:function|fn)\b`)
	// phGroupFile loads a file of routes inside a group:
	// Route::prefix('admin')->group(base_path('routes/admin.php')) or ->group(__DIR__.'/admin.php').
	phGroupFile = regexp.MustCompile(`^Route::(?:\w+\(.*\)\s*->\s*)*group\(\s*(?:base_path\s*\(|__DIR__)`)
	// phRoutingAPI and phRoutingPrefix are the arguments of withRouting in bootstrap/app.php that
	// load the API routes and name their prefix.
	phRoutingAPI    = regexp.MustCompile(`\bapi:\s*__DIR__\s*\.\s*['"]([^'"]+\.php)['"]`)
	phRoutingPrefix = regexp.MustCompile(`\bapiPrefix:\s*['"]([^'"]*)['"]`)
)

// A Laravel file of routes does not know the prefix of the group that loads it. Its routes carry a
// mount named after the file, and the file that loads it inside a group states the prefix. The
// routes of routes/api.php default to /api, as Laravel serves them, until a file states another
// prefix, such as a custom apiPrefix in withRouting.

// phMount is the name under which the routes of a file are mounted.
func phMount(file string) string {
	return "laravel:" + path.Base(file)
}

// phPrefix is the prefix of the routes on the current line, inside this file.
func (s *lightScan) phPrefix() string {
	return s.prefix()
}

// phRoutes notes that the file holds routes: routes/api.php gives them its default prefix once.
func (s *lightScan) phRoutes(line int) {
	if s.phRouted {
		return
	}
	s.phRouted = true
	if path.Base(s.file) == "api.php" && path.Base(path.Dir(s.file)) == "routes" {
		s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: phMount(s.file), Prefix: "/api", Line: line, Import: architecture.MountDefault})
	}
}

// phGroupLine opens a group of routes, with the prefix that its chain or its attributes name.
func (s *lightScan) phGroupLine(line, depth int) {
	s.push("", line, depth, -1, s.phChainPrefix(line), true)
}

// phChainPrefix is the prefix of the current group joined with the prefixes that a line names.
func (s *lightScan) phChainPrefix(line int) string {
	prefix := s.phPrefix()
	for _, call := range s.callStrings(line) {
		if call.call == "prefix" {
			prefix = joinRoute(prefix, "/"+strings.Trim(call.text, "/"))
		}
	}
	if texts := s.lineStrings(line); bytes.Contains(s.lineCode(line), []byte("Route::group(")) {
		for at := 0; at+1 < len(texts); at++ {
			if texts[at] == "prefix" {
				prefix = joinRoute(prefix, "/"+strings.Trim(texts[at+1], "/"))
				break
			}
		}
	}
	return prefix
}

// phGroupFileLine loads a file of routes inside a group, and mounts its routes under the prefix.
func (s *lightScan) phGroupFileLine(line int) {
	spec := ""
	for _, call := range s.callStrings(line) {
		if call.call == "base_path" {
			// base_path names a path from the root of the project.
			spec = "./" + strings.TrimPrefix(call.text, "/")
		}
	}
	if spec == "" {
		if texts := s.lineStrings(line); len(texts) > 0 && strings.HasSuffix(texts[len(texts)-1], ".php") {
			spec = "./" + strings.TrimPrefix(texts[len(texts)-1], "/")
		}
	}
	if spec != "" {
		s.phLoad(spec, s.phChainPrefix(line), line)
	}
}

// phLoad records that the file loads a file of routes under a prefix.
func (s *lightScan) phLoad(spec, prefix string, line int) {
	s.addImport(spec, line, "", nil)
	at := -1
	for i, one := range s.f.Imports {
		if one.Spec == spec {
			at = i
		}
	}
	if at >= 0 && prefix != "" {
		s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: phMount(spec), Prefix: prefix, Line: line, Import: at})
	}
}

// phRouting reads the arguments of withRouting in bootstrap/app.php, on one line or on several.
func (s *lightScan) phRouting(line int) {
	start := s.m.lines.startOf(line)
	end := len(s.m.src)
	if line < len(s.m.lines.starts) {
		end = int(s.m.lines.starts[line])
	}
	source := s.m.src[start:end]
	if match := phRoutingPrefix.FindSubmatch(source); match != nil {
		s.phAPIPrefix, s.phAPIPrefixSet = "/"+strings.Trim(string(match[1]), "/"), true
		if s.phAPIMount >= 0 && s.phAPIMount < len(s.f.Mounts) {
			s.f.Mounts[s.phAPIMount].Prefix = s.phAPIPrefix
		}
	}
	if match := phRoutingAPI.FindSubmatch(source); match != nil {
		prefix := "/api"
		if s.phAPIPrefixSet {
			prefix = s.phAPIPrefix
		}
		s.phLoad("./"+strings.TrimPrefix(string(match[1]), "/"), prefix, line)
		s.phAPIMount = len(s.f.Mounts) - 1
	}
}

// lineCode returns the masked code of a line, without its indentation.
func (s *lightScan) lineCode(line int) []byte {
	code, _ := s.m.lineOf(line)
	return bytes.TrimLeft(code, " \t")
}
