package langs

import (
	"bytes"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/architecture"
)

// A Laravel route is a chain of calls on Route that may run over several lines:
// Route::prefix('v1')->get('/orders', [OrderController::class, 'index'])->name('orders'). The calls
// in front of the route may name a prefix, and the calls after it may narrow a resource route to
// some of its actions.

// phCall is one call of a chain, with the offsets of its round brackets in the masked code. A call
// whose closing bracket lies too far away, such as a route with a long closure, is open: its
// arguments run to the limit, and the chain ends with it.
type phCall struct {
	name        string
	open, close int
	closed      bool
}

// phRouteCalls are the calls that declare routes. A resource route stands for several actions.
var phRouteCalls = map[string]bool{
	"get": true, "post": true, "put": true, "patch": true, "delete": true, "options": true, "any": true,
	"match": true, "view": true, "inertia": true,
	"resource": true, "apiResource": true, "resources": true, "apiResources": true, "singleton": true, "apiSingleton": true,
}

// phChain reads the chain of calls that starts at Route:: at an offset.
func (s *lightScan) phChain(at int) []phCall {
	code := s.m.code
	i := at + len("Route::")
	var calls []phCall
	for len(calls) < 16 {
		j := i
		for j < len(code) && isWordByte(code[j]) {
			j++
		}
		k := skipBlank(code, j)
		if j == i || k >= len(code) || code[k] != '(' {
			break
		}
		end := s.m.closeOf(k)
		if end < 0 {
			calls = append(calls, phCall{name: string(code[i:j]), open: k, close: min(k+maxCallBytes, len(code))})
			break
		}
		calls = append(calls, phCall{name: string(code[i:j]), open: k, close: end, closed: true})
		k = skipBlank(code, end+1)
		if k+1 >= len(code) || code[k] != '-' || code[k+1] != '>' {
			break
		}
		i = skipBlank(code, k+2)
	}
	return calls
}

// phArgs returns the strings inside the brackets of a call, by index.
func (s *lightScan) phArgs(call phCall) []int {
	return s.m.stringsBetween(call.open, call.close)
}

// phFirst returns the string that is the first argument of a call.
func (s *lightScan) phFirst(call phCall) (string, bool) {
	for _, at := range s.phArgs(call) {
		if s.m.leadsArgument(at) && skipBlank(s.m.code, call.open+1) == int(s.m.strings[at].start)-1 {
			return s.m.text(at), true
		}
		break
	}
	return "", false
}

// phRouteLine reads a chain of calls on Route that declares routes, from the line where it starts.
// It reports whether the chain declared any.
func (s *lightScan) phRouteLine(line, at int) bool {
	calls := s.phChain(at)
	prefix := s.phPrefix()
	for index, call := range calls {
		if call.name == "prefix" {
			if text, ok := s.phFirst(call); ok {
				prefix = joinRoute(prefix, "/"+strings.Trim(text, "/"))
			}
			continue
		}
		if call.name == "group" {
			return false
		}
		if !phRouteCalls[call.name] {
			continue
		}
		s.phRoutes(line)
		switch call.name {
		case "resource", "apiResource", "resources", "apiResources", "singleton", "apiSingleton":
			s.phResource(call, calls[index+1:], prefix, line)
		case "match":
			s.phMatch(call, prefix, line)
		default:
			route, ok := s.phFirst(call)
			if !ok {
				return true
			}
			method := "GET"
			if call.name != "view" && call.name != "inertia" {
				method = verbWords[call.name]
			}
			s.phEndpoint(method, joinRoute(prefix, route), line, s.phHandler(call), s.phController(call))
		}
		return true
	}
	return false
}

// phHandler returns the method of the controller that answers a route: the last string of
// [Controller::class, 'method'], or the part after the @ of 'Controller@method'. A closure has none.
func (s *lightScan) phHandler(call phCall) string {
	args := s.phArgs(call)
	if len(args) < 2 || !call.closed {
		return ""
	}
	last := s.m.text(args[len(args)-1])
	if at := strings.LastIndexByte(last, '@'); at >= 0 {
		return last[at+1:]
	}
	if bytes.Contains(s.m.code[call.open:call.close], []byte("::class")) {
		return last
	}
	return ""
}

// phController returns the controller whose method answers a route: the class of
// [Controller::class, 'method'], or the part before the @ of 'Controller@method'. A closure has none.
func (s *lightScan) phController(call phCall) string {
	args := s.phArgs(call)
	if len(args) < 2 || !call.closed {
		return ""
	}
	last := s.m.text(args[len(args)-1])
	if at := strings.LastIndexByte(last, '@'); at >= 0 {
		return last[:at]
	}
	return s.phClassIn(call.open, call.close)
}

// phClassIn returns the class that the first Name::class between two offsets of the masked code
// names, as it is written, or nothing.
func (s *lightScan) phClassIn(from, to int) string {
	if from < 0 || to > len(s.m.code) || from >= to {
		return ""
	}
	at := bytes.Index(s.m.code[from:to], []byte("::class"))
	if at < 0 {
		return ""
	}
	end := from + at
	start := end
	for start > from && (isWordByte(s.m.code[start-1]) || s.m.code[start-1] == '\\') {
		start--
	}
	return string(s.m.code[start:end])
}

// phEndpoint records a route of Laravel that a method of a controller may answer.
func (s *lightScan) phEndpoint(method, route string, line int, symbol, controller string) {
	if !strings.HasPrefix(route, "/") {
		route = "/" + route
	}
	if symbol == "" {
		controller = ""
	}
	if controller != "" && !strings.Contains(controller, `\`) {
		// A use statement of the file names the class's namespace.
		for _, imp := range s.f.Imports {
			if slices.Contains(imp.Names, controller) || slices.ContainsFunc(imp.Names, func(name string) bool { return strings.HasPrefix(name, controller+"=") }) {
				controller = `\` + imp.Spec
				break
			}
		}
	}
	s.f.endpoint(architecture.Endpoint{
		Kind: architecture.KindHTTP, Method: method, Address: architecture.NormalAddress(route),
		Line: line, Symbol: symbol, Mount: phMount(s.file), Owner: controller,
	})
}

// phMatch reads Route::match(['get', 'post'], '/contact', ...), which declares one route per verb.
func (s *lightScan) phMatch(call phCall, prefix string, line int) {
	open := skipBlank(s.m.code, call.open+1)
	if open >= call.close || s.m.code[open] != '[' {
		return
	}
	end := s.m.closeOf(open)
	if end < 0 || end > call.close {
		return
	}
	var methods []string
	for _, at := range s.m.stringsBetween(open, end) {
		if verb := strings.ToUpper(s.m.text(at)); pyVerbs[verb] {
			methods = append(methods, verb)
		}
	}
	route := ""
	for _, at := range s.m.stringsBetween(end, call.close) {
		route = s.m.text(at)
		break
	}
	if route == "" {
		return
	}
	for _, method := range methods {
		s.phEndpoint(method, joinRoute(prefix, route), line, s.phHandler(call), s.phController(call))
	}
}

// phAction is one action of a resource route: its name, its methods and its path after the
// resource's own path.
type phAction struct {
	name    string
	methods []string
	path    string
	// member is true for an action on one item, which a shallow resource serves without its parents.
	member bool
}

var (
	phResourceActions = []phAction{
		{"index", []string{"GET"}, "", false},
		{"create", []string{"GET"}, "/create", false},
		{"store", []string{"POST"}, "", false},
		{"show", []string{"GET"}, "/{id}", true},
		{"edit", []string{"GET"}, "/{id}/edit", true},
		{"update", []string{"PUT", "PATCH"}, "/{id}", true},
		{"destroy", []string{"DELETE"}, "/{id}", true},
	}
	phSingletonActions = []phAction{
		{"create", []string{"GET"}, "/create", false},
		{"store", []string{"POST"}, "", false},
		{"show", []string{"GET"}, "", false},
		{"edit", []string{"GET"}, "/edit", false},
		{"update", []string{"PUT", "PATCH"}, "", false},
		{"destroy", []string{"DELETE"}, "", false},
	}
)

// phResource expands a resource route into the routes of its actions, as Laravel registers them.
// A resource has seven actions, and an API resource leaves out create and edit. A singleton has
// show, edit and update, and an API singleton show and update; creatable adds the actions that
// make and remove it, and destroyable adds destroy. The calls after the route keep or drop actions
// with only and except, and shallow serves the actions on one item without the parents.
func (s *lightScan) phResource(call phCall, after []phCall, prefix string, line int) {
	var names []string
	// controllers holds the controller of each resource.
	controllers := map[string]string{}
	switch call.name {
	case "resources", "apiResources":
		// The resources are the keys of an array: ['photos' => PhotoController::class].
		for _, at := range s.phArgs(call) {
			end := skipBlank(s.m.code, int(s.m.strings[at].end)+1)
			if end+1 < len(s.m.code) && s.m.code[end] == '=' && s.m.code[end+1] == '>' {
				names = append(names, s.m.text(at))
				until := min(end+400, call.close)
				if comma := bytes.IndexByte(s.m.code[end:until], ','); comma >= 0 {
					until = end + comma
				}
				controllers[s.m.text(at)] = s.phClassIn(end, until)
			}
		}
	default:
		if name, ok := s.phFirst(call); ok {
			names = append(names, name)
			controllers[name] = s.phClassIn(call.open, call.close)
		}
	}
	api := strings.HasPrefix(call.name, "api")
	singleton := strings.HasSuffix(call.name, "ingleton")
	keep := map[string]bool{}
	for _, name := range []string{"index", "create", "store", "show", "edit", "update", "destroy"} {
		keep[name] = !singleton || name == "show" || name == "update" || name == "edit"
	}
	if api {
		keep["create"], keep["edit"] = false, false
	}
	shallow := false
	for _, modifier := range after {
		switch modifier.name {
		case "only", "except":
			listed := map[string]bool{}
			for _, at := range s.phArgs(modifier) {
				listed[s.m.text(at)] = true
			}
			for name := range keep {
				if modifier.name == "only" && !listed[name] || modifier.name == "except" && listed[name] {
					keep[name] = false
				}
			}
		case "shallow":
			shallow = true
		case "creatable":
			keep["store"], keep["destroy"] = true, true
			keep["create"] = !api
		case "destroyable":
			keep["destroy"] = true
		}
	}
	actions := phResourceActions
	if singleton {
		actions = phSingletonActions
	}
	for _, name := range names {
		parts := strings.Split(strings.Trim(name, "/"), ".")
		// photos.comments is /photos/{photo}/comments: each parent adds its item.
		nested := ""
		for _, parent := range parts[:len(parts)-1] {
			nested += "/" + parent + "/{" + parent + "}"
		}
		own := "/" + parts[len(parts)-1]
		for _, action := range actions {
			if !keep[action.name] {
				continue
			}
			base := nested + own
			if shallow && action.member {
				base = own
			}
			for _, method := range action.methods {
				s.phEndpoint(method, joinRoute(prefix, base+action.path), line, action.name, controllers[name])
			}
		}
	}
}
