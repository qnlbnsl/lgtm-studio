package architecture

import (
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/webaddress"
)

// The qualities of a match between a call and an endpoint.
const (
	matchExact   = webaddress.Exact
	matchPattern = webaddress.Pattern
	matchName    = webaddress.Name
	matchNone    = webaddress.None
)

var endpointKinds = map[string]linkv1.ArchitectureEndpointKind{
	KindHTTP:     linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP,
	KindRPC:      linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC,
	KindMessage:  linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_MESSAGE,
	KindCommand:  linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_COMMAND,
	KindSchedule: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_SCHEDULE,
	KindConsumer: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_CONSUMER,
}

// mountAt is one mount of one file.
type mountAt struct {
	file  int
	mount Mount
}

// endpointAt is one endpoint of one file.
type endpointAt struct {
	file     int
	endpoint Endpoint
}

// endpointGroup is one address with its declaration and the places that answer it.
type endpointGroup struct {
	kind     string
	declared *endpointAt
	handlers []endpointAt
	chosen   *endpointAt
	// callers counts the calls from each process.
	callers map[string]int
	calls   int
	// segments are the parts of the normal form of a web address.
	segments []string
	method   string
	id       string
	// subtree is true for a web address that ends with a slash and so answers everything below it.
	subtree bool
	// fold is true for a web address that matches without regard to case, as ASP.NET Core routes do.
	fold bool
}

func (g *endpointGroup) address() string {
	if g.declared != nil {
		return g.declared.endpoint.Address
	}
	if g.chosen != nil {
		return g.chosen.endpoint.Address
	}
	if len(g.handlers) > 0 {
		return g.handlers[0].endpoint.Address
	}
	return ""
}

// linker matches calls with endpoints.
type linker struct {
	j      *joiner
	groups []*endpointGroup
	// byAddress finds a group by its kind and its address, and byKey by its kind and one key.
	byAddress map[string]*endpointGroup
	byKey     map[string][]*endpointGroup
	web       []*endpointGroup
	// A method shared with a discarded service cannot identify a receiver alone.
	draftMethods map[string]bool
}

// nameKey reports whether a key joins by a name alone, which is a weaker match.
func nameKey(key string) bool {
	return strings.HasPrefix(key, "rpc-method:") || strings.HasPrefix(key, "rpc-stem:")
}

func (l *linker) index(group *endpointGroup, endpoint Endpoint) {
	for _, key := range endpoint.Keys {
		full := group.kind + "\x00" + key
		known := false
		for _, other := range l.byKey[full] {
			if other == group {
				known = true
			}
		}
		if !known {
			l.byKey[full] = append(l.byKey[full], group)
		}
	}
}

// byKeys finds the one group that shares a key with a handler or a call. A key of an input type,
// of a service or of a message is an exact match. A key of a name alone is a match by name.
func (l *linker) byKeys(kind string, keys []string, names bool) (*endpointGroup, string) {
	for _, key := range keys {
		if nameKey(key) || strings.HasPrefix(key, "package:") {
			continue
		}
		candidates := l.byKey[kind+"\x00"+key]
		if len(candidates) == 1 {
			return candidates[0], matchExact
		}
		if len(candidates) > 1 {
			// Two addresses share the key, such as two calls with one request type. A second key decides.
			var narrowed []*endpointGroup
			for _, other := range keys {
				if other == key {
					continue
				}
				for _, candidate := range candidates {
					for _, group := range l.byKey[kind+"\x00"+other] {
						if group == candidate {
							narrowed = append(narrowed, candidate)
						}
					}
				}
				if len(narrowed) > 0 {
					break
				}
			}
			if len(narrowed) == 1 {
				return narrowed[0], matchExact
			}
		}
	}
	if !names {
		return nil, matchNone
	}
	for _, prefix := range []string{"rpc-stem:", "rpc-method:"} {
		for _, key := range keys {
			if !strings.HasPrefix(key, prefix) || l.draftMethods[key] {
				continue
			}
			candidates := l.byKey[kind+"\x00"+key]
			if len(candidates) == 1 {
				return candidates[0], matchName
			}
			// Two services have a method of this name. Another name of the caller decides, such as
			// the name of the service's client.
			var narrowed []*endpointGroup
			for _, other := range keys {
				if other == key || !nameKey(other) {
					continue
				}
				for _, candidate := range candidates {
					for _, group := range l.byKey[kind+"\x00"+other] {
						if group == candidate {
							narrowed = append(narrowed, candidate)
						}
					}
				}
			}
			if len(narrowed) == 1 {
				return narrowed[0], matchName
			}
		}
	}
	return nil, matchNone
}

// webMatch finds the web endpoint that a call reaches, by the rule of webaddress.Score.
func (l *linker) webMatch(method, address string) (*endpointGroup, string) {
	segments := webaddress.RequestSegments(address)
	if len(segments) == 0 {
		return nil, matchNone
	}
	var best *endpointGroup
	quality, score := matchNone, -1
	for _, group := range l.web {
		found, rank := webaddress.Score(method, segments, webaddress.Route{Method: group.method, Segments: group.segments, Subtree: group.subtree, Fold: group.fold})
		if found != matchNone && rank > score {
			best, quality, score = group, found, rank
		}
	}
	return best, quality
}

// linkEndpoints gathers the addresses that the code answers and the places that call them, and
// joins the two.
func (j *joiner) linkEndpoints() ([]*linkv1.ArchitectureScanEndpoint, []*linkv1.ArchitectureScanRemoteCall) {
	l := &linker{j: j, byAddress: map[string]*endpointGroup{}, byKey: map[string][]*endpointGroup{}}

	// The places that mount a router under a prefix.
	mounts := map[string][]mountAt{}
	for at, file := range j.files {
		if file.facts == nil {
			continue
		}
		for _, mount := range file.facts.Mounts {
			mounts[mount.Name] = append(mounts[mount.Name], mountAt{at, mount})
		}
	}
	// A mount that names the file wins, and among those a mount that the file states itself wins
	// over the mounts of other files. A mount that names no file comes next: first those of the
	// file's own package, then those of any package of the same language, each only when all of
	// them agree on one prefix, so that two applications of a repository that call a mapper of the
	// same name under different prefixes leave its routes without a prefix rather than joined to
	// the wrong application. The file's own default prefix comes last. A mount made on a router
	// that is itself mounted gets that router's prefixes in front of its own, so a chain of mounts
	// composes. A router that is mounted at several places gets each of their prefixes.
	type mountKey struct {
		file int
		name string
	}
	known := map[mountKey][]string{}
	visiting := map[mountKey]bool{}
	// cuts counts the cycles met, so that a result that a cycle cut short is not kept.
	cuts := 0
	var prefixesOf func(at int, name string, depth int) ([]string, bool)
	// composed puts the prefixes of the router that a mount is made on in front of the mount's own.
	// It reports false for a mount on a router that is mounted back inside its own chain.
	composed := func(candidate mountAt, depth int) ([]string, bool) {
		outer := []string{""}
		if on := candidate.mount.On; on != "" {
			found, ok := prefixesOf(candidate.file, on, depth+1)
			if !ok {
				return nil, false
			}
			if len(found) > 0 {
				outer = found
			}
		}
		out := make([]string, 0, len(outer))
		for _, prefix := range outer {
			out = append(out, joinPrefix(prefix, candidate.mount.Prefix))
		}
		return out, true
	}
	prefixesOf = func(at int, name string, depth int) ([]string, bool) {
		key := mountKey{at, name}
		if found, ok := known[key]; ok {
			return found, true
		}
		if visiting[key] || depth > maxMountDepth {
			// A cycle of mounts, or a chain too long to be real: the chain stops here.
			cuts++
			return nil, false
		}
		visiting[key] = true
		defer delete(visiting, key)
		before := cuts
		var fallback string
		var own, direct, near, far []mountAt
		for _, candidate := range mounts[name] {
			switch {
			case candidate.mount.Import == MountDefault:
				if candidate.file == at && fallback == "" {
					fallback = candidate.mount.Prefix
				}
			case candidate.mount.Import == MountAnywhere:
				if candidate.file == at || j.files[candidate.file].language != j.files[at].language {
					continue
				}
				if j.files[candidate.file].pkg == j.files[at].pkg {
					near = append(near, candidate)
				} else {
					far = append(far, candidate)
				}
			case candidate.file == at && candidate.mount.Import < 0:
				// A mount through an import of this file names the router of another file.
				own = append(own, candidate)
			case candidate.mount.Import >= 0 && candidate.mount.Import < len(j.imports[candidate.file]):
				if slices.ContainsFunc(j.imports[candidate.file][candidate.mount.Import].Files, func(target string) bool { return j.index[target] == at }) {
					direct = append(direct, candidate)
				}
			case candidate.mount.Import == MountLocal && j.files[candidate.file].facts != nil && j.files[at].facts != nil && j.siblingKey(candidate.file) == j.siblingKey(at):
				direct = append(direct, candidate)
			}
		}
		var out []string
		// lost is true when a cycle took away a mount, so that a router mounted only inside its own
		// chain is not taken for a router that nothing mounts.
		lost := false
		switch {
		case len(own) > 0 || len(direct) > 0:
			if len(own) > 0 {
				direct = own
			}
			for _, candidate := range direct {
				prefixes, ok := composed(candidate, depth)
				lost = lost || !ok
				out = append(out, prefixes...)
			}
		default:
			for _, candidates := range [][]mountAt{near, far} {
				var all []string
				for _, candidate := range candidates {
					prefixes, ok := composed(candidate, depth)
					lost = lost || !ok
					all = append(all, prefixes...)
				}
				if len(all) == 0 {
					continue
				}
				if !slices.ContainsFunc(all, func(prefix string) bool { return prefix != all[0] }) {
					out = all[:1]
				}
				// When the candidates disagree, the routes keep the address that their file gives them.
				break
			}
			if len(out) == 0 && fallback != "" {
				out = []string{fallback}
			}
		}
		slices.Sort(out)
		out = slices.Compact(out)
		if len(out) > maxMountPrefixes {
			out = out[:maxMountPrefixes]
		}
		if cuts == before {
			known[key] = out
		}
		if len(out) == 0 && lost {
			return nil, false
		}
		return out, true
	}

	var declared, strong, weak, inherited, serverless []endpointAt
	var pages phpPages
	for at, file := range j.files {
		if file.facts == nil {
			continue
		}
		for _, endpoint := range file.facts.Endpoints {
			if endpointKinds[endpoint.Kind] == 0 {
				continue
			}
			if endpoint.Kind == KindHTTP && strings.HasPrefix(endpoint.Mount, InheritedMount) {
				inherited = append(inherited, endpointAt{at, endpoint})
				continue
			}
			if endpoint.Kind == KindHTTP && endpoint.Mount == DocumentPage && pages.dropped(j, at) {
				continue
			}
			if endpoint.Kind == KindHTTP && strings.HasPrefix(endpoint.Mount, ServerlessFunction) {
				serverless = append(serverless, endpointAt{at, endpoint})
				continue
			}
			placed := []Endpoint{endpoint}
			if endpoint.Kind == KindHTTP && endpoint.Mount == FirebaseFunction {
				placed = j.firebaseNames(at, endpoint, mounts)
			} else if endpoint.Kind == KindHTTP && (endpoint.Mount == ConventionalMount || endpoint.Mount == ConventionalAreaMount) {
				placed = j.conventionalRoutes(at, endpoint, mounts[ConventionalMount])
				if len(placed) == 0 {
					// No pattern of conventional routing reaches the action.
					continue
				}
			} else if endpoint.Kind == KindHTTP && endpoint.Mount != "" && endpoint.Address != "" {
				prefixes, _ := prefixesOf(at, endpoint.Mount, 0)
				if len(prefixes) > 0 {
					placed = placed[:0]
					for _, prefix := range prefixes {
						one := endpoint
						if prefix != "" && prefix != "/" && one.Address != prefix && !strings.HasPrefix(one.Address, prefix+"/") {
							one.Address = prefix + "/" + strings.TrimPrefix(one.Address, "/")
						}
						placed = append(placed, one)
					}
				}
			}
			for _, endpoint := range placed {
				switch {
				case endpoint.Declared && endpoint.Address != "":
					declared = append(declared, endpointAt{at, endpoint})
				case endpoint.Address != "":
					strong = append(strong, j.atController(endpointAt{at, endpoint}))
				case len(endpoint.Keys) > 0:
					weak = append(weak, endpointAt{at, endpoint})
				}
			}
		}
	}

	strong = append(strong, j.inheritRoutes(inherited, mounts)...)
	strong = append(strong, j.serverlessRoutes(serverless)...)

	groupKey := func(endpoint Endpoint) string {
		if endpoint.Kind == KindHTTP {
			return endpoint.Kind + "\x00" + strings.ToUpper(endpoint.Method) + " " + NormalAddress(endpoint.Address)
		}
		return endpoint.Kind + "\x00" + endpoint.Address
	}
	for i := range declared {
		item := declared[i]
		key := groupKey(item.endpoint)
		if _, again := l.byAddress[key]; again {
			continue
		}
		group := &endpointGroup{kind: item.endpoint.Kind, declared: &declared[i], callers: map[string]int{}}
		l.byAddress[key] = group
		l.groups = append(l.groups, group)
		l.index(group, item.endpoint)
	}
	l.draftMethods = map[string]bool{}
	for _, file := range j.files {
		if file.draft == nil {
			continue
		}
		for _, ep := range file.draft.Endpoints {
			if ep.Kind != KindRPC {
				continue
			}
			// A draft may name an older package of the same service and method.
			var method, service string
			for _, key := range ep.Keys {
				switch {
				case strings.HasPrefix(key, "rpc-method:"):
					method = key
				case strings.HasPrefix(key, "rpc:"):
					service = key
				}
			}
			if method != "" && len(l.byKey[KindRPC+"\x00"+service]) == 0 {
				l.draftMethods[method] = true
			}
		}
	}
	for _, item := range strong {
		key := groupKey(item.endpoint)
		group := l.byAddress[key]
		if group == nil {
			group, _ = l.byKeys(item.endpoint.Kind, item.endpoint.Keys, true)
		}
		if group == nil {
			group = &endpointGroup{kind: item.endpoint.Kind, callers: map[string]int{}}
			l.byAddress[key] = group
			l.groups = append(l.groups, group)
		}
		if group.declared == nil {
			l.index(group, item.endpoint)
		}
		group.handlers = append(group.handlers, item)
	}
	for _, item := range weak {
		if group, _ := l.byKeys(item.endpoint.Kind, item.endpoint.Keys, false); group != nil {
			group.handlers = append(group.handlers, item)
		}
	}
	for _, group := range l.groups {
		if group.kind != KindHTTP {
			continue
		}
		first := group.declared
		if first == nil {
			first = &group.handlers[0]
		}
		group.method = strings.ToUpper(first.endpoint.Method)
		route := webaddress.NewRoute(first.endpoint.Method, first.endpoint.Address)
		group.segments, group.subtree = route.Segments, route.Subtree
		group.fold = j.files[first.file].language == LangCSharp
		if len(group.segments) > 0 {
			l.web = append(l.web, group)
		}
	}

	// The calls, each with the group that it reaches.
	type callAt struct {
		file  int
		call  RemoteCall
		group *endpointGroup
		match string
	}
	var calls []callAt
	for at, file := range j.files {
		if file.facts == nil {
			continue
		}
		for _, call := range file.facts.RemoteCalls {
			if endpointKinds[call.Kind] == 0 {
				continue
			}
			found := callAt{file: at, call: call, match: matchNone}
			switch {
			case call.Host != "":
			case call.Kind == KindHTTP:
				// A request to the path of a remote call is that remote call, sent by hand.
				if group := l.byAddress[KindRPC+"\x00"+webaddress.ProcedurePath(call.Address)]; group != nil {
					found.group, found.match = group, matchExact
					break
				}
				found.group, found.match = l.webMatch(strings.ToUpper(call.Method), call.Address)
			default:
				if group := l.byAddress[call.Kind+"\x00"+call.Address]; group != nil && call.Address != "" {
					found.group, found.match = group, matchExact
				} else {
					found.group, found.match = l.byKeys(call.Kind, call.Keys, true)
				}
			}
			if found.group != nil {
				found.group.calls++
				if process := file.process; process != "" && file.category != catTest {
					found.group.callers[process]++
				}
			}
			calls = append(calls, found)
		}
	}

	// The place that answers each address: product code before tests and mocks, a process other
	// than the callers' before the callers' own, and then the heaviest.
	rank := func(group *endpointGroup, item endpointAt) [4]int {
		file := j.files[item.file]
		category := 4
		switch file.category {
		case catCode:
			category = 0
		case catTooling:
			category = 1
		case catGenerated:
			category = 2
		case catTest:
			category = 3
		}
		standing := 0
		for _, hint := range file.hints {
			switch hint {
			case hintMock, hintExample, hintFixture, hintDeprecated, hintExperiment:
				standing = 1
			}
		}
		same := 0
		if len(group.callers) > 0 && group.callers[file.process] > 0 {
			same = 1
		}
		return [4]int{category, standing, same, -item.endpoint.Weight}
	}
	contract := false
	for _, group := range l.groups {
		contract = contract || group.kind == KindMessage && group.declared != nil
	}
	kept := l.groups[:0]
	for _, group := range l.groups {
		if len(group.handlers) > 0 {
			sort.SliceStable(group.handlers, func(a, b int) bool {
				ra, rb := rank(group, group.handlers[a]), rank(group, group.handlers[b])
				if ra != rb {
					for i := range ra {
						if ra[i] != rb[i] {
							return ra[i] < rb[i]
						}
					}
				}
				pa, pb := j.paths[group.handlers[a].file], j.paths[group.handlers[b].file]
				if pa != pb {
					return pa < pb
				}
				return group.handlers[a].endpoint.Line < group.handlers[b].endpoint.Line
			})
			group.chosen = &group.handlers[0]
		}
		// A declared arm of a oneof that nothing sends and nothing handles is no address between
		// processes. It is an ordinary field.
		if group.kind == KindMessage && group.chosen == nil && group.calls == 0 {
			continue
		}
		// With the contract in the checkout, a typed message that the contract does not declare
		// and that nothing sends belongs to a package outside the repository.
		if group.kind == KindMessage && contract && group.declared == nil && group.calls == 0 {
			continue
		}
		kept = append(kept, group)
	}
	l.groups = kept

	// The identifiers. Two programs may answer one address, and the second is told apart by its folder.
	sort.SliceStable(l.groups, func(a, b int) bool {
		ia, ib := l.plainID(l.groups[a]), l.plainID(l.groups[b])
		if ia != ib {
			return ia < ib
		}
		return l.where(l.groups[a]) < l.where(l.groups[b])
	})
	ids := map[string]bool{}
	for _, group := range l.groups {
		id := l.plainID(group)
		if ids[id] {
			id += " @" + rootName(folderOf(l.where(group)))
		}
		for suffix := 2; ids[id]; suffix++ {
			id = l.plainID(group) + " #" + strconv.Itoa(suffix)
		}
		ids[id] = true
		group.id = id
	}

	endpoints := make([]*linkv1.ArchitectureScanEndpoint, 0, len(l.groups))
	for _, group := range l.groups {
		out := &linkv1.ArchitectureScanEndpoint{Id: group.id, Kind: endpointKinds[group.kind], Address: group.address()}
		if group.chosen != nil {
			file := j.files[group.chosen.file]
			out.Path, out.Line, out.Symbol = file.rec.Path, uint32(max(group.chosen.endpoint.Line, 0)), group.chosen.endpoint.Symbol
			out.Method = strings.ToUpper(group.chosen.endpoint.Method)
			out.Process = file.process
			out.Doc = group.chosen.endpoint.Doc
		}
		if group.declared != nil {
			out.DeclaredPath, out.DeclaredLine = j.paths[group.declared.file], uint32(max(group.declared.endpoint.Line, 0))
			if group.declared.endpoint.Doc != "" {
				out.Doc = group.declared.endpoint.Doc
			}
			if out.Method == "" {
				out.Method = strings.ToUpper(group.declared.endpoint.Method)
			}
		}
		out.Doc = cutDoc(out.Doc, maxSymbolDocBytes)
		endpoints = append(endpoints, out)
	}
	sort.SliceStable(endpoints, func(a, b int) bool { return endpoints[a].Id < endpoints[b].Id })

	remote := make([]*linkv1.ArchitectureScanRemoteCall, 0, len(calls))
	for _, found := range calls {
		file := j.files[found.file]
		out := &linkv1.ArchitectureScanRemoteCall{
			Kind: endpointKinds[found.call.Kind], Path: file.rec.Path, Line: uint32(max(found.call.Line, 0)), Symbol: found.call.Symbol,
			Method: strings.ToUpper(found.call.Method), Address: found.call.Address, Match: matchNone, Host: found.call.Host, Process: file.process,
		}
		if found.group != nil && found.group.id != "" {
			out.EndpointId, out.Match = found.group.id, found.match
		}
		remote = append(remote, out)
	}
	sort.SliceStable(remote, func(a, b int) bool {
		if remote[a].Path != remote[b].Path {
			return remote[a].Path < remote[b].Path
		}
		if remote[a].Line != remote[b].Line {
			return remote[a].Line < remote[b].Line
		}
		return remote[a].Address < remote[b].Address
	})
	return endpoints, remote
}

// The limits of a chain of mounts: how many mounts deep it may go, and how many prefixes one
// router may get.
const (
	maxMountDepth    = 12
	maxMountPrefixes = 16
)

// joinPrefix puts an outer prefix in front of an inner one. Both are normal addresses or empty,
// and the result is empty when both are.
func joinPrefix(outer, inner string) string {
	outer, inner = strings.TrimSuffix(outer, "/"), strings.TrimSuffix(inner, "/")
	if inner != "" && !strings.HasPrefix(inner, "/") {
		inner = "/" + inner
	}
	return outer + inner
}

// atController places a route whose Owner names a class of another file at the method of that
// class that answers it. The files of the same language that define the class are the candidates,
// narrowed to those that declare the Owner's namespace when any does. The first candidate in path
// order that defines the method wins, and otherwise the first candidate holds the route at the line
// of its class, as a controller may inherit the method. The route stays where it is when no file
// defines the class.
func (j *joiner) atController(item endpointAt) endpointAt {
	if strings.HasPrefix(item.endpoint.Owner, "./") {
		return j.atHandlerFile(item)
	}
	owner := strings.TrimPrefix(item.endpoint.Owner, `\`)
	if owner == "" || item.endpoint.Symbol == "" {
		return item
	}
	name, space := owner, ""
	if cut := strings.LastIndexByte(owner, '\\'); cut >= 0 {
		name, space = owner[cut+1:], owner[:cut]
	}
	var candidates, spaced []int
	for _, candidate := range j.definedIn[name] {
		file := j.files[candidate]
		if file.facts == nil || file.language != j.files[item.file].language {
			continue
		}
		candidates = append(candidates, candidate)
		if space != "" && file.facts.Package == space {
			spaced = append(spaced, candidate)
		}
	}
	if len(spaced) > 0 {
		candidates = spaced
	}
	slices.SortFunc(candidates, func(a, b int) int { return strings.Compare(j.paths[a], j.paths[b]) })
	place := func(file int, symbol Symbol) endpointAt {
		item.file, item.endpoint.Line = file, symbol.Line
		if item.endpoint.Doc == "" {
			item.endpoint.Doc = symbol.Doc
		}
		return item
	}
	for _, candidate := range candidates {
		for _, symbol := range j.files[candidate].facts.Symbols {
			if symbol.Kind == "method" && symbol.Receiver == name && strings.EqualFold(symbol.Name, item.endpoint.Symbol) {
				return place(candidate, symbol)
			}
		}
	}
	for _, candidate := range candidates {
		for _, symbol := range j.files[candidate].facts.Symbols {
			if symbol.Kind != "method" && symbol.Name == name {
				return place(candidate, Symbol{Line: symbol.Line})
			}
		}
	}
	return item
}

// handlerExtensions are the extensions of a file that a configuration names without one, in the
// order in which the join step tries them.
var handlerExtensions = []string{".ts", ".js", ".mjs", ".cjs", ".tsx", ".jsx", ".mts", ".cts", ".py"}

// atHandlerFile places a route whose Owner names a file, relative to the folder of the file that
// declares the route and without its extension, at the definition of that file that answers it,
// or at its first line. A script that only exports the definition again from another file of the
// project, or whose definition hands the request to a function of another file of the project,
// passes the route on to that file. It leaves the route where it is when no such file is tracked.
func (j *joiner) atHandlerFile(item endpointAt) endpointAt {
	base := path.Join(path.Dir(j.paths[item.file]), strings.TrimPrefix(item.endpoint.Owner, "./"))
	for _, extension := range handlerExtensions {
		found, ok := j.index[base+extension]
		if !ok || j.files[found].facts == nil {
			continue
		}
		name := item.endpoint.Symbol
		if extension != ".py" {
			found, name = j.handlerHop(found, name)
		}
		item.file, item.endpoint.Line = found, 1
		if at, ok := j.names[found][name]; ok {
			symbol := j.files[found].facts.Symbols[at]
			item.endpoint.Line = symbol.Line
			if item.endpoint.Doc == "" {
				item.endpoint.Doc = symbol.Doc
			}
		}
		return item
	}
	return item
}

// handlerHop follows a handler of a script one step to the file that holds its work: from a file
// that exports the name again from one other file of the project, or from a definition that uses a
// function of one other file of the project, either by the same name, such as users.signUp for the
// export signUp, or as the only such function that it uses. It returns the file and the name
// unchanged when no one step decides.
func (j *joiner) handlerHop(file int, name string) (int, string) {
	facts := j.files[file].facts
	target := func(imp int) int {
		if imp < 0 || imp >= len(j.imports[file]) || len(j.imports[file][imp].Files) != 1 {
			return -1
		}
		at, ok := j.index[j.imports[file][imp].Files[0]]
		if !ok || at == file || j.files[at].facts == nil {
			return -1
		}
		return at
	}
	defines := func(at int, name string) bool { _, ok := j.names[at][name]; return ok }
	own, ok := j.names[file][name]
	if !ok {
		// The file exports the name again: `export { signUp } from './users'` or `export * from`.
		for imp, spec := range facts.Imports {
			to := target(imp)
			if to < 0 {
				continue
			}
			for _, bound := range spec.Names {
				local, original, renamed := strings.Cut(bound, "=")
				if !renamed {
					original = local
				}
				switch {
				case local == name && defines(to, original):
					return to, original
				case bound == "*" && defines(to, name):
					return to, name
				}
			}
		}
		return file, name
	}
	var same, other []Use
	for _, use := range facts.Uses {
		if use.Symbol != own || use.Name == "" || target(use.Import) < 0 || !defines(target(use.Import), use.Name) {
			continue
		}
		if use.Name == name {
			same = append(same, use)
		} else {
			other = append(other, use)
		}
	}
	switch {
	case len(same) > 0:
		return target(same[0].Import), name
	case len(other) > 0 && !slices.ContainsFunc(other, func(use Use) bool { return use.Import != other[0].Import || use.Name != other[0].Name }):
		return target(other[0].Import), other[0].Name
	}
	return file, name
}

// plainID is the kind, the method and the address of a group.
func (l *linker) plainID(group *endpointGroup) string {
	method := group.method
	if group.kind != KindHTTP {
		method = ""
	}
	if method != "" {
		return group.kind + " " + method + " " + group.address()
	}
	return group.kind + " " + group.address()
}

// where is the file that answers or declares a group.
func (l *linker) where(group *endpointGroup) string {
	if group.chosen != nil {
		return l.j.paths[group.chosen.file]
	}
	if group.declared != nil {
		return l.j.paths[group.declared.file]
	}
	return ""
}

// accessOrder puts the uses of product code before those of tests, and then orders by place.
func (j *joiner) accessOrder(a, b accessAt) bool {
	ta, tb := j.files[a.file].category == catTest, j.files[b.file].category == catTest
	if ta != tb {
		return !ta
	}
	if a.file != b.file {
		return j.paths[a.file] < j.paths[b.file]
	}
	return a.line < b.line
}

// accessAt is one use of a store or of something outside the repository.
type accessAt struct {
	file   int
	line   int
	symbol string
	write  bool
}

func (j *joiner) accesses(found []accessAt, most int) []*linkv1.ArchitectureScanAccess {
	sort.SliceStable(found, func(a, b int) bool { return j.accessOrder(found[a], found[b]) })
	if len(found) > most {
		found = found[:most]
	}
	out := make([]*linkv1.ArchitectureScanAccess, len(found))
	for i, access := range found {
		out[i] = &linkv1.ArchitectureScanAccess{Path: j.paths[access.file], Line: uint32(max(access.line, 0)), Symbol: access.symbol, Write: access.write}
	}
	return out
}

// collectStores gathers the places that keep state, with where each is defined and used.
func (j *joiner) collectStores() []*linkv1.ArchitectureScanStore {
	type store struct {
		kind, name string
		defined    *accessAt
		uses       []accessAt
		product    bool
		written    bool
	}
	stores := map[string]*store{}
	definedTables := 0
	// definitionRank prefers a migration in SQL to a statement in a string, and product code to a test.
	definitionRank := func(at int) int {
		file := j.files[at]
		rank := 0
		if file.language != LangSQL {
			rank += 1
		}
		if file.category == catTest {
			rank += 2
		}
		return rank
	}
	for at, file := range j.files {
		if file.facts == nil {
			continue
		}
		for _, use := range file.facts.StoreUses {
			if use.Kind == "" || use.Name == "" {
				continue
			}
			id := use.Kind + " " + use.Name
			found := stores[id]
			if found == nil {
				found = &store{kind: use.Kind, name: use.Name}
				stores[id] = found
			}
			access := accessAt{file: at, line: use.Line, symbol: use.Symbol, write: use.Write}
			if file.category != catTest {
				found.product = true
			}
			if use.Defines {
				if found.defined == nil {
					if use.Kind == "table" {
						definedTables++
					}
					found.defined = &access
					continue
				}
				if definitionRank(at) < definitionRank(found.defined.file) {
					found.uses = append(found.uses, *found.defined)
					found.defined = &access
					continue
				}
			}
			found.written = found.written || use.Write
			found.uses = append(found.uses, access)
		}
	}
	ids := make([]string, 0, len(stores))
	for id, found := range stores {
		// A store that only tests name is no state of the product.
		if !found.product {
			continue
		}
		// With the schema in the checkout, a name that nothing defines and nothing writes is the
		// name of a subquery or of a table of the database itself.
		if found.kind == "table" && definedTables >= 3 && found.defined == nil && !found.written {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*linkv1.ArchitectureScanStore, 0, len(ids))
	for _, id := range ids {
		found := stores[id]
		record := &linkv1.ArchitectureScanStore{Id: id, Kind: found.kind, Name: found.name, AccessCount: uint32(len(found.uses))}
		if found.defined != nil {
			record.DefinedPath, record.DefinedLine = j.paths[found.defined.file], uint32(max(found.defined.line, 0))
		}
		record.Accesses = j.accesses(found.uses, maxStoreAccesses)
		out = append(out, record)
	}
	return out
}

// collectExternals gathers the packages, the hosts and the programs outside the repository.
func (j *joiner) collectExternals() []*linkv1.ArchitectureScanExternal {
	type external struct {
		kind, name string
		uses       []accessAt
	}
	externals := map[string]*external{}
	add := func(id, kind, name string, access accessAt) {
		found := externals[id]
		if found == nil {
			found = &external{kind: kind, name: name}
			externals[id] = found
		}
		found.uses = append(found.uses, access)
	}
	for at, file := range j.files {
		if file.facts == nil {
			continue
		}
		for i, resolution := range j.imports[at] {
			if resolution.External == "" {
				continue
			}
			name := resolution.External
			if _, rest, ok := strings.Cut(name, ":"); ok && rest != "" {
				name = rest
			}
			add(resolution.External, "package", name, accessAt{file: at, line: file.facts.Imports[i].Line})
		}
		for _, use := range file.facts.Externals {
			if use.Name == "" || use.Kind != "host" && use.Kind != "program" {
				continue
			}
			add(use.Kind+":"+use.Name, use.Kind, use.Name, accessAt{file: at, line: use.Line, symbol: use.Symbol})
		}
	}
	ids := make([]string, 0, len(externals))
	for id := range externals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]*linkv1.ArchitectureScanExternal, 0, len(ids))
	for _, id := range ids {
		found := externals[id]
		record := &linkv1.ArchitectureScanExternal{Id: id, Kind: found.kind, Name: found.name, UseCount: uint32(len(found.uses))}
		if found.kind == "package" {
			record.DevelopmentOnly = true
			for _, use := range found.uses {
				if category := j.files[use.file].category; category != catTest && category != catTooling {
					record.DevelopmentOnly = false
					break
				}
			}
		}
		record.Uses = j.accesses(found.uses, maxExternalUses)
		out = append(out, record)
	}
	return out
}

// firebaseNames gives the route of a Firebase function under each name that a file that exports it
// again gives it, as Firebase deploys it, or under its own name when no file renames it.
func (j *joiner) firebaseNames(at int, endpoint Endpoint, mounts map[string][]mountAt) []Endpoint {
	endpoint.Mount = ""
	var out []Endpoint
	seen := map[string]bool{}
	for _, candidate := range mounts[ExportedAs+endpoint.Symbol] {
		imports := j.imports[candidate.file]
		if candidate.mount.Import < 0 || candidate.mount.Import >= len(imports) ||
			!slices.ContainsFunc(imports[candidate.mount.Import].Files, func(target string) bool { return j.index[target] == at }) {
			continue
		}
		if name := candidate.mount.Prefix; !seen[name] {
			seen[name] = true
			one := endpoint
			one.Address = "/" + name
			out = append(out, one)
		}
	}
	if len(out) == 0 {
		return []Endpoint{endpoint}
	}
	slices.SortFunc(out, func(a, b Endpoint) int { return strings.Compare(a.Address, b.Address) })
	return out
}
