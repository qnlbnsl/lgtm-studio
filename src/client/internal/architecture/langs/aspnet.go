package langs

import (
	"bytes"
	"regexp"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// The attribute routes of ASP.NET Core controllers. A class may carry several [Route] templates,
// and an action may carry [Route] and the verb attributes, several in one bracket. An action's
// template joins each template of its class, unless it starts with "/" or "~/". The tokens
// [controller], [action] and [area] stand for the names of the controller, the action and the
// area. An action of a controller without any attribute route is reached through conventional
// routing, which the scan does not follow.

// csTemplate is one route template that an attribute declares, with its method. A [Route]
// template has no method of its own: it takes those of the bare verb attributes, or any method.
type csTemplate struct {
	path, method string
}

// csInherit is the prefix of the mount under which an abstract or generic controller states the
// routes of its actions. Each class that derives from it states the mount with its own templates,
// and the join step copies the routes into that class's file under each template.
const csInherit = architecture.InheritedMount

var (
	// csHeadBase finds the first base type in the head of a class: class OrdersController : Base<T>.
	csHeadBase = regexp.MustCompile(`^[^:{;]*?\b(?:class|record)\s+\w+\s*(?:<[^>{]*>)?\s*(?:\([^)]*\))?\s*:\s*(?:global::)?([\w.]+)`)
	// csFrameworkBases are the base types of ASP.NET Core itself, which give a controller no routes.
	csFrameworkBases = map[string]bool{"Controller": true, "ControllerBase": true, "ApiController": true, "PageModel": true, "Hub": true}
	csHTTPVerbs      = map[string]string{
		"HttpGet": "GET", "HttpPost": "POST", "HttpPut": "PUT", "HttpDelete": "DELETE", "HttpPatch": "PATCH",
		"HttpHead": "HEAD", "HttpOptions": "OPTIONS",
	}
)

// csAttributes reads the attribute lists at the start of a line of C#: [A] [B, C("x")]. It
// returns the code after them, which is empty when the line holds attributes only.
func (s *lightScan) csAttributes(line int, code []byte, at int) []byte {
	s.note(line)
	for len(code) > 0 && code[0] == '[' {
		end := s.m.closeOf(at)
		lineEnd := at + len(code)
		if end < 0 || end >= lineEnd {
			// The list runs past the line: what the line holds is read.
			end = lineEnd
		}
		s.csAttributeList(line, at+1, end)
		if end >= lineEnd {
			return nil
		}
		rest := bytes.TrimLeft(code[end+1-at:], " \t")
		at += len(code) - len(rest)
		code = rest
	}
	return code
}

// csAttributeList reads the attributes of one list, between two offsets, split at the commas
// outside brackets.
func (s *lightScan) csAttributeList(line, from, to int) {
	code := s.m.code
	start, depth := from, 0
	for at := from; at <= to; at++ {
		if at < to {
			switch code[at] {
			case '(', '[', '{':
				depth++
				continue
			case ')', ']', '}':
				depth--
				continue
			case ',':
				if depth > 0 {
					continue
				}
			default:
				continue
			}
		}
		s.csAttribute(line, start, at)
		start = at + 1
	}
}

// csAttribute reads one attribute between two offsets, such as HttpPost("{id}/lock").
func (s *lightScan) csAttribute(line, from, to int) {
	part := bytes.TrimSpace(s.m.code[from:to])
	// A target such as "return:" or "assembly:" comes first.
	if colon := bytes.IndexByte(part, ':'); colon > 0 && !bytes.ContainsAny(part[:colon], "( ") {
		part = bytes.TrimSpace(part[colon+1:])
	}
	nameEnd := 0
	for nameEnd < len(part) && (isWordByte(part[nameEnd]) || part[nameEnd] == '.') {
		nameEnd++
	}
	name := strings.TrimSuffix(lastSegment(string(part[:nameEnd]), "."), "Attribute")
	if name == "" {
		return
	}
	var template string
	hasTemplate := false
	var texts []string
	for _, at := range s.m.stringsBetween(from, to) {
		text := s.m.text(at)
		texts = append(texts, text)
		if !hasTemplate && s.m.leadsArgument(at) {
			template, hasTemplate = text, true
		}
	}
	switch name {
	case "Route":
		if hasTemplate {
			s.pending.cs = append(s.pending.cs, csTemplate{path: template})
		}
	case "HttpGet", "HttpPost", "HttpPut", "HttpDelete", "HttpPatch", "HttpHead", "HttpOptions":
		verb := csHTTPVerbs[name]
		if hasTemplate {
			s.pending.cs = append(s.pending.cs, csTemplate{path: template, method: verb})
		} else {
			s.pending.csVerbs = append(s.pending.csVerbs, verb)
		}
	case "AcceptVerbs":
		// The verbs are the arguments, and the template is the property Route.
		var verbs []string
		route, routed := "", false
		for _, at := range s.m.stringsBetween(from, to) {
			text := s.m.text(at)
			switch {
			case s.m.leadsArgument(at):
				if verb := strings.ToUpper(text); pyVerbs[verb] {
					verbs = append(verbs, verb)
				}
			case s.m.propertyBefore(at) == "Route":
				route, routed = text, true
			}
		}
		if !routed {
			s.pending.csVerbs = append(s.pending.csVerbs, verbs...)
			break
		}
		for _, verb := range verbs {
			s.pending.cs = append(s.pending.cs, csTemplate{path: route, method: verb})
		}
	case "Area":
		if len(texts) > 0 {
			s.pending.area = texts[0]
		}
	case "ActionName":
		if hasTemplate {
			s.pending.action = template
		}
	case "NonAction":
		s.pending.nonAction = true
	default:
		s.annotation(name, line, part)
	}
}

// csClass gives a class of C# the templates, the area and the base that its head and its
// attributes declare. It runs after the class is pushed as the owner of its block.
func (s *lightScan) csClass(owner *lightOwner, pending lightPending, at int) {
	owner.area = pending.area
	controller := strings.TrimSuffix(owner.name, "Controller")
	for _, template := range pending.cs {
		path := csTokens(template.path, controller, owner.area, "")
		owner.csPrefixes = append(owner.csPrefixes, path)
	}
	owner.csRouted = len(owner.csPrefixes) > 0
	head := s.m.code[at:min(at+600, len(s.m.code))]
	if brace := bytes.IndexAny(head, "{;"); brace >= 0 {
		head = head[:brace+1]
	}
	head = bytes.ReplaceAll(bytes.ReplaceAll(head, []byte("\n"), []byte(" ")), []byte("\r"), []byte(" "))
	nameAt := bytes.Index(head, []byte(" "+owner.name))
	generic := nameAt >= 0 && bytes.HasPrefix(bytes.TrimLeft(head[nameAt+1+len(owner.name):], " "), []byte("<"))
	if bytes.Contains(head, []byte("abstract ")) || generic {
		// ASP.NET Core takes no abstract class and no open generic class as a controller. Its
		// actions are routes of each class that derives from it.
		owner.csBase = csInherit + owner.name
	}
	line := s.m.lines.line(at)
	if owner.csBase != "" {
		// A class that derives from this base without templates of its own takes these templates,
		// with its own name for the [controller] token.
		for _, template := range pending.cs {
			if len(s.f.Mounts) < maxMounts {
				path := "/" + strings.TrimPrefix(csTokens(template.path, "", owner.area, ""), "/")
				s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: architecture.BaseTemplateMount + owner.name, Prefix: path, Line: line, Import: architecture.MountLocal})
			}
		}
	}
	if match := csHeadBase.FindSubmatch(head); match != nil {
		base := lastSegment(string(match[1]), ".")
		// An interface, by the naming of .NET, gives no routes either.
		iface := len(base) > 1 && base[0] == 'I' && base[1] >= 'A' && base[1] <= 'Z'
		prefixes := owner.csPrefixes
		if !owner.csRouted && owner.csBase == "" && strings.HasSuffix(owner.name, "Controller") {
			prefixes = []string{architecture.BaseTemplate + strings.ToLower(controller)}
		}
		if !csFrameworkBases[base] && !iface {
			s.csInheritMounts(prefixes, csInherit+base, line)
		}
	}
}

// propertyBefore returns the name of the property that a string is assigned to, as in Route = "x",
// or nothing.
func (m *maskedCode) propertyBefore(at int) string {
	p := int(m.strings[at].start) - 1
	for p >= 0 && (m.src[p] == '"' || m.src[p] == '\'' || m.src[p] == '@' || m.src[p] == '$') {
		p--
	}
	for p >= 0 && (m.code[p] == ' ' || m.code[p] == '\t') {
		p--
	}
	if p < 0 || m.code[p] != '=' {
		return ""
	}
	p--
	for p >= 0 && (m.code[p] == ' ' || m.code[p] == '\t') {
		p--
	}
	end := p + 1
	for p >= 0 && isWordByte(m.code[p]) {
		p--
	}
	return string(m.code[p+1 : end])
}

// csInheritMounts states that a class derives the routes of a base under each of its templates. The
// base may sit in the class's folder, in any namespace that the file uses, or anywhere. A class
// without templates of its own states the templates of the base, which BaseTemplate marks.
func (s *lightScan) csInheritMounts(prefixes []string, name string, line int) {
	for _, prefix := range prefixes {
		if len(s.f.Mounts) >= 200 {
			return
		}
		prefix = "/" + strings.TrimPrefix(prefix, "/")
		s.f.Mounts = append(s.f.Mounts,
			architecture.Mount{Name: name, Prefix: prefix, Line: line, Import: architecture.MountLocal},
			architecture.Mount{Name: name, Prefix: prefix, Line: line, Import: architecture.MountAnywhere})
		for at, spec := range s.f.Imports {
			if spec.Line < line && len(s.f.Mounts) < 200 {
				s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: name, Prefix: prefix, Line: line, Import: at})
			}
		}
	}
}

// csAction records the routes of an action of a controller.
func (s *lightScan) csAction(name string, line int, pending lightPending) {
	if pending.nonAction || len(pending.cs) == 0 && len(pending.csVerbs) == 0 {
		return
	}
	owner := s.owner()
	controller, area, mount := "", "", ""
	var prefixes []string
	routed := false
	if owner != nil {
		controller, area, mount = strings.TrimSuffix(owner.name, "Controller"), owner.area, owner.csBase
		prefixes, routed = owner.csPrefixes, owner.csRouted
	}
	action := pending.action
	if action == "" {
		// ASP.NET Core leaves the suffix Async out of the name of an action.
		action = strings.TrimSuffix(name, "Async")
	}
	templates := pending.cs
	if len(templates) == 0 {
		templates = []csTemplate{{}}
	}
	for _, template := range templates {
		methods := []string{template.method}
		if template.method == "" && len(pending.csVerbs) > 0 {
			methods = pending.csVerbs
		}
		path, bases := template.path, prefixes
		switch {
		case strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~/"):
			// An absolute template does not join the class's templates.
			if mount != "" {
				continue
			}
			path, bases = strings.TrimPrefix(path, "~"), []string{""}
		case mount != "":
			// An abstract or generic class states its actions for the classes that derive from it.
			bases = []string{""}
		case !routed && len(pending.cs) == 0:
			// Neither the action nor its class has an attribute route.
			continue
		case !routed:
			bases = []string{""}
		}
		for _, base := range bases {
			address := csTokens(joinRoute(base, path), controller, area, action)
			for _, method := range methods {
				s.httpEndpoint(method, address, line, name, mount)
			}
		}
	}
}

// csTokens puts the names of the controller, the area and the action in place of their tokens. An
// empty name leaves its token.
func csTokens(path, controller, area, action string) string {
	for token, value := range map[string]string{"[controller]": controller, "[area]": area, "[action]": action} {
		if value != "" {
			path = strings.ReplaceAll(path, token, strings.ToLower(value))
		}
	}
	return path
}

// Conventional routing reaches the actions of a controller without attribute routes through a
// pattern that MapControllerRoute names, such as "{controller=Home}/{action=Index}/{id?}". The
// controller's file states each such action at /controller/action/, an address that answers the
// optional parts after it. The file that names the pattern states the pattern's fixed prefix as a
// mount, and the join step keeps the actions only when a file of the same language names one.

var (
	// csStatic is a static member, which is no action.
	csStatic = regexp.MustCompile(`^(?:\w+\s+)*static\s`)
	// csOptionalPart is a part of a pattern that a request may leave out: {id?}, {id=1} or {*rest}.
	csOptionalPart   = regexp.MustCompile(`^\{(?:\*{1,2}[^}]*|[^}]*\?|[^}=]*=[^}]*)\}$`)
	csControllerPart = regexp.MustCompile(`^\{controller(?:=\w*)?\}$`)
	csActionPart     = regexp.MustCompile(`^\{action(?:=\w*)?\}$`)
)

// csDefaultPattern is the pattern of MapDefaultControllerRoute.
const csDefaultPattern = "{controller=Home}/{action=Index}/{id?}"

// csConvention reads MapControllerRoute and MapDefaultControllerRoute, whose call starts on a line.
func (s *lightScan) csConvention(line int, code []byte, at int) {
	pattern := ""
	switch {
	case bytes.Contains(code, []byte("MapDefaultControllerRoute(")):
		pattern = csDefaultPattern
	case bytes.Contains(code, []byte("MapControllerRoute(")):
		from := at + bytes.Index(code, []byte("MapControllerRoute("))
		end := min(from+2000, len(s.m.code))
		if semi := bytes.IndexByte(s.m.code[from:end], ';'); semi >= 0 {
			end = from + semi
		}
		for k := s.m.stringAt(from); k >= 0 && k < len(s.m.strings) && int(s.m.strings[k].start) < end; k++ {
			if text := s.m.text(k); strings.Contains(text, "{controller") {
				pattern = text
				break
			}
		}
	}
	prefix, ok := csPatternPrefix(pattern)
	if !ok || len(s.f.Mounts) >= maxMounts {
		return
	}
	s.f.Mounts = append(s.f.Mounts, architecture.Mount{Name: architecture.ConventionalMount, Prefix: prefix, Line: line, Import: architecture.MountAnywhere})
}

// csPatternPrefix returns the fixed parts of a pattern of conventional routing before its
// controller. It reports false for a pattern of another shape, such as one with an area, whose
// addresses the scan does not compose.
func csPatternPrefix(pattern string) (string, bool) {
	parts := strings.Split(strings.Trim(pattern, "/"), "/")
	at := slices.IndexFunc(parts, func(part string) bool { return csControllerPart.MatchString(part) })
	if at < 0 || at+1 >= len(parts) || !csActionPart.MatchString(parts[at+1]) {
		return "", false
	}
	for _, part := range parts[:at] {
		if strings.ContainsAny(part, "{}") || part == "" {
			return "", false
		}
	}
	for _, part := range parts[at+2:] {
		if !csOptionalPart.MatchString(part) {
			return "", false
		}
	}
	return "/" + strings.Join(parts[:at], "/"), true
}

// csConventional records a public action of a controller without attribute routes, which
// conventional routing reaches.
func (s *lightScan) csConventional(name string, line int, pending lightPending) {
	owner := s.owner()
	if owner == nil || pending.nonAction || len(pending.cs) > 0 || owner.csRouted || owner.csBase != "" || owner.area != "" ||
		!strings.HasSuffix(owner.name, "Controller") || owner.name == "Controller" {
		return
	}
	action := pending.action
	if action == "" {
		action = strings.TrimSuffix(name, "Async")
	}
	controller := strings.TrimSuffix(owner.name, "Controller")
	address := "/" + strings.ToLower(controller) + "/" + strings.ToLower(action) + "/"
	methods := pending.csVerbs
	if len(methods) == 0 {
		methods = []string{""}
	}
	for _, method := range methods {
		s.f.endpoint(architecture.Endpoint{Kind: architecture.KindHTTP, Method: method, Address: address, Line: line, Symbol: name, Mount: architecture.ConventionalMount})
	}
}
