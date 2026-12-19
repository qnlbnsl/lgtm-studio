package graph

import (
	"slices"
	"sort"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Short names of the kinds of a connection.
const (
	linkImport     = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_IMPORT)
	linkCall       = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_CALL)
	linkHTTP       = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP)
	linkRPC        = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC)
	linkMessage    = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_MESSAGE)
	linkStoreRead  = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_READ)
	linkStoreWrite = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_WRITE)
	linkQueue      = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_QUEUE)
	linkExternal   = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_EXTERNAL)
	linkOther      = uint8(lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_OTHER)
	linkKinds      = 11
)

// kindRank orders the kinds of connection by what they tell a person: a call between processes
// says more than a store access, which says more than an import.
var kindRank = [linkKinds]uint8{
	0: 10, linkHTTP: 0, linkRPC: 1, linkMessage: 2, linkQueue: 3, linkStoreWrite: 4, linkStoreRead: 5,
	linkExternal: 6, linkCall: 7, linkImport: 8, linkOther: 9,
}

// kindByRank lists the kinds in the order of kindRank.
var kindByRank = [...]uint8{linkHTTP, linkRPC, linkMessage, linkQueue, linkStoreWrite, linkStoreRead, linkExternal, linkCall, linkImport, linkOther}

// The flags of a connection.
const (
	// edgeInferred marks a connection that the agent or the person stated.
	edgeInferred = 1 << iota
	// edgeCross marks a connection between two processes.
	edgeCross
	// edgeByName marks a use that was matched by the spelling of its name alone.
	edgeByName
	// edgeRemote marks a connection that a remote call of the scan made. Its aux is the call.
	edgeRemote
)

// edge is one single connection between the deepest items that it joins.
type edge struct {
	from, to int32
	// line is the line of the use in the file of from. toLine is the line of what is used.
	line, toLine uint32
	// aux is the import of the file for an import, the remote call for a call between processes,
	// and the stated link for an inferred connection. It is -1 otherwise.
	aux   int32
	kind  uint8
	flags uint8
}

// fedge gathers the connections of one kind and one basis between two levels.
type fedge struct {
	from, to int32
	// first is the first single connection that the fedge gathers.
	first int32
	count uint32
	// crossing is the number of them that leave the process.
	crossing uint32
	kind     uint8
	flags    uint8
}

// stated is what the agent or the person said about an inferred connection.
type stated struct {
	label, reason string
	person        bool
}

// link appends one connection.
func (b *builder) link(from, to int32, kind uint8, line, toLine uint32, aux int32, flags uint8) {
	// The system is no end of a connection: everything is inside it.
	if from <= 0 || to <= 0 || from == to {
		return
	}
	if kind == 0 || kind >= linkKinds {
		kind = linkOther
	}
	b.g.edges = append(b.g.edges, edge{from: from, to: to, line: line, toLine: toLine, aux: aux, kind: kind, flags: flags})
}

// remoteKind is the kind of connection that a call of an endpoint makes.
func remoteKind(kind linkv1.ArchitectureEndpointKind) uint8 {
	switch kind {
	case linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP:
		return linkHTTP
	case linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC:
		return linkRPC
	case linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_MESSAGE:
		return linkMessage
	case linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_CONSUMER:
		return linkQueue
	}
	return linkOther
}

// connect makes the connections that the scan observed and the connections that the plan states.
func (b *builder) connect() {
	g := b.g
	files := b.scan.GetFiles()
	extByID := map[string]int32{}
	for i, x := range b.scan.GetExternals() {
		if g.extNode[i] >= 0 {
			extByID[x.GetId()] = g.extNode[i]
		}
	}
	type use struct {
		from, to int32
		line     uint32
	}
	externalSeen := map[use]bool{}
	external := func(from, to int32, line uint32) {
		key := use{g.level[from], to, line}
		if externalSeen[key] {
			return
		}
		externalSeen[key] = true
		b.link(from, to, linkExternal, line, 0, -1, 0)
	}
	// The level of an item is needed before order runs: a definition stands for its file here.
	g.level = make([]int32, len(g.n))
	for i := range g.n {
		g.level[i] = int32(i)
		if p := g.parent[i]; p > 0 && g.n[p].kind == kindFile {
			g.level[i] = p
		}
	}
	g.edges = make([]edge, 0, len(files)*8)

	used := map[string]bool{}
	for fi, f := range files {
		fn := g.fileNode[fi]
		if fn < 0 {
			continue
		}
		many := false
		for _, imp := range f.GetImports() {
			if len(imp.GetFiles()) > 1 {
				many = true
				break
			}
		}
		if many {
			clear(used)
			// A use that was matched by its name alone does not say which file is meant.
			for _, r := range f.GetReferences() {
				if !r.GetByName() {
					used[r.GetFile()] = true
				}
			}
		}
		isTest := f.GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST
		for ii, imp := range f.GetImports() {
			if imp.GetExternal() == "" {
				b.importsRead++
			}
			if imp.GetUnresolved() {
				b.unresolvedImports = append(b.unresolvedImports, evidenceAt{file: int32(fi), line: imp.GetLine(), note: imp.GetSpec()})
				continue
			}
			if imp.GetExternal() != "" {
				if xn, ok := extByID[imp.GetExternal()]; ok {
					external(fn, xn, imp.GetLine())
				}
			}
			targets := imp.GetFiles()
			// An import of a package of several files reaches the files that this file really uses.
			// The test files of a package are not what a file of the product imports.
			narrow, skipTests := false, false
			if len(targets) > 1 {
				for _, t := range targets {
					if used[t] {
						narrow = true
					}
					if ti, ok := g.pathFile[t]; ok && !isTest && files[ti].GetCategory() != linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST {
						skipTests = true
					}
				}
			}
			for _, t := range targets {
				if narrow && !used[t] {
					continue
				}
				ti, ok := g.pathFile[t]
				if !ok || g.fileNode[ti] < 0 || ti == int32(fi) {
					continue
				}
				if skipTests && files[ti].GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST {
					continue
				}
				b.link(fn, g.fileNode[ti], linkImport, imp.GetLine(), 0, int32(ii), 0)
			}
		}
		for _, r := range f.GetReferences() {
			ti, ok := g.pathFile[r.GetFile()]
			if !ok {
				b.lostReferences++
				continue
			}
			if g.fileNode[ti] < 0 || ti == int32(fi) {
				continue
			}
			from := fn
			if r.FromSymbol != nil && int(r.GetFromSymbol()) < len(f.GetSymbols()) {
				from = g.symStart[fi] + int32(r.GetFromSymbol())
			}
			to, toLine := g.fileNode[ti], uint32(0)
			if si := b.symbol(ti, r.GetName()); si >= 0 {
				to = g.symStart[ti] + si
				toLine = g.n[to].line
			}
			flags := uint8(0)
			if r.GetByName() {
				flags = edgeByName
			}
			b.link(from, to, linkCall, r.GetLine(), toLine, -1, flags)
		}
	}

	// at returns the deepest item of a place in the source: the definition, or its file.
	at := func(path, symbol string) int32 {
		fi, ok := g.pathFile[path]
		if !ok || g.fileNode[fi] < 0 {
			return -1
		}
		if si := b.symbol(fi, symbol); si >= 0 {
			return g.symStart[fi] + si
		}
		return g.fileNode[fi]
	}

	epByID := map[string]int32{}
	for i, ep := range b.scan.GetEndpoints() {
		if g.epNode[i] >= 0 {
			epByID[ep.GetId()] = g.epNode[i]
		}
	}
	for ci, rc := range b.scan.GetRemoteCalls() {
		from := at(rc.GetPath(), rc.GetSymbol())
		if from < 0 {
			continue
		}
		if rc.GetEndpointId() != "" {
			if en, ok := epByID[rc.GetEndpointId()]; ok {
				ep := b.scan.GetEndpoints()[g.n[en].ref]
				kind := remoteKind(ep.GetKind())
				if kind == linkOther && rc.GetKind() != 0 {
					kind = remoteKind(rc.GetKind())
				}
				b.link(from, en, kind, rc.GetLine(), g.n[en].line, int32(ci), edgeRemote)
				continue
			}
		}
		if rc.GetHost() != "" {
			if xn, ok := extByID["host:"+rc.GetHost()]; ok {
				external(from, xn, rc.GetLine())
			}
			continue
		}
		b.unansweredCalls = append(b.unansweredCalls, int32(ci))
	}

	for i, st := range b.scan.GetStores() {
		sn := g.storeNode[i]
		if sn < 0 {
			continue
		}
		queue := st.GetKind() == "queue" || st.GetKind() == "topic"
		for _, a := range st.GetAccesses() {
			from := at(a.GetPath(), a.GetSymbol())
			if from < 0 {
				continue
			}
			kind := linkStoreRead
			switch {
			case queue:
				kind = linkQueue
			case a.GetWrite():
				kind = linkStoreWrite
			}
			b.link(from, sn, kind, a.GetLine(), st.GetDefinedLine(), -1, 0)
		}
	}
	for i, x := range b.scan.GetExternals() {
		xn := g.extNode[i]
		if xn < 0 {
			continue
		}
		for _, u := range x.GetUses() {
			if from := at(u.GetPath(), u.GetSymbol()); from >= 0 {
				external(from, xn, u.GetLine())
			}
		}
	}

	for i, l := range g.plan.GetLinks() {
		if i >= maxPlanLinks {
			break
		}
		from, to := g.resolve(l.GetFrom()), g.resolve(l.GetTo())
		if from < 0 {
			b.invalid = append(b.invalid, invalidReference{field: "links[" + itoa(i) + "].from", value: l.GetFrom()})
		}
		if to < 0 {
			b.invalid = append(b.invalid, invalidReference{field: "links[" + itoa(i) + "].to", value: l.GetTo()})
		}
		if from < 0 || to < 0 || from == to {
			continue
		}
		g.stated = append(g.stated, stated{label: strings.TrimSpace(l.GetLabel()), reason: strings.TrimSpace(l.GetReason())})
		b.link(from, to, uint8(l.GetKind()), 0, 0, int32(len(g.stated)-1), edgeInferred)
	}
}

// followed reports whether a connection of a kind is one that a person follows from one process
// into another: a web request, a remote call, a message or a queue use.
func followed(kind uint8) bool {
	return kind == linkHTTP || kind == linkRPC || kind == linkMessage || kind == linkQueue
}

// sortEdges marks the connections between processes, sorts the connections by the tree, and
// gathers them between levels.
func (b *builder) sortEdges() {
	g := b.g
	pre := g.pre
	calls := b.scan.GetRemoteCalls()
	endpoints := b.scan.GetEndpoints()
	b.classifyExternals()
	for i := range g.edges {
		e := &g.edges[i]
		from, to := g.proc[e.from], g.proc[e.to]
		if e.flags&edgeRemote != 0 {
			if p := calls[e.aux].GetProcess(); p != "" {
				if known, ok := g.procByID[p]; ok {
					from = known
				}
			}
			// A call of an address leaves its process, unless the scan knows that both ends are
			// one. A call that only reaches the declaration of an address, such as a message
			// type in a contract file, shows no receiver, so it marks no boundary.
			declared := g.n[e.to].kind == kindEndpoint && endpoints[g.n[e.to].ref].GetPath() == ""
			if !(from >= 0 && to >= 0 && from == to) && (!declared || (from >= 0 && to >= 0)) && followed(e.kind) {
				e.flags |= edgeCross
			}
			continue
		}
		// An import or a use of a definition never leaves the process: the code that is used
		// runs inside the process that uses it, wherever its folder is. A stated web request,
		// remote call, message or queue use between two processes does leave it.
		if from >= 0 && to >= 0 && from != to && followed(e.kind) {
			e.flags |= edgeCross
		}
	}
	slices.SortFunc(g.edges, func(x, y edge) int {
		switch {
		case pre[x.from] != pre[y.from]:
			return int(pre[x.from]) - int(pre[y.from])
		case pre[x.to] != pre[y.to]:
			return int(pre[x.to]) - int(pre[y.to])
		case x.kind != y.kind:
			return int(kindRank[x.kind]) - int(kindRank[y.kind])
		case x.line != y.line:
			return int(x.line) - int(y.line)
		case x.flags != y.flags:
			return int(x.flags) - int(y.flags)
		}
		return int(x.aux) - int(y.aux)
	})
	g.ein = make([]int32, len(g.edges))
	for i := range g.ein {
		g.ein[i] = int32(i)
	}
	sort.SliceStable(g.ein, func(x, y int) bool { return pre[g.edges[g.ein[x]].to] < pre[g.edges[g.ein[y]].to] })

	type key struct {
		from, to int32
		rank     uint8
		inferred uint8
		index    int32
	}
	keys := make([]key, 0, len(g.edges))
	for i := range g.edges {
		e := &g.edges[i]
		from, to := g.level[e.from], g.level[e.to]
		if from == to {
			continue
		}
		keys = append(keys, key{from: pre[from], to: pre[to], rank: kindRank[e.kind], inferred: e.flags & edgeInferred, index: int32(i)})
	}
	slices.SortFunc(keys, func(x, y key) int {
		switch {
		case x.from != y.from:
			return int(x.from) - int(y.from)
		case x.to != y.to:
			return int(x.to) - int(y.to)
		case x.rank != y.rank:
			return int(x.rank) - int(y.rank)
		case x.inferred != y.inferred:
			return int(x.inferred) - int(y.inferred)
		}
		return int(x.index) - int(y.index)
	})
	g.fedges = make([]fedge, 0, len(keys)/2+1)
	for i, k := range keys {
		e := &g.edges[k.index]
		if i > 0 && keys[i-1].from == k.from && keys[i-1].to == k.to && keys[i-1].rank == k.rank && keys[i-1].inferred == k.inferred {
			last := &g.fedges[len(g.fedges)-1]
			last.count++
			last.flags |= e.flags & edgeCross
			if e.flags&edgeCross != 0 {
				last.crossing++
			}
			// A gathered link rests on names alone only when every connection in it does. Its
			// first connection is one that the scan is sure of, when it has one.
			if last.flags&edgeByName != 0 && e.flags&edgeByName == 0 {
				last.flags &^= edgeByName
				last.first = k.index
			}
			continue
		}
		g.fedges = append(g.fedges, fedge{
			from: g.byPre[k.from], to: g.byPre[k.to], first: k.index, count: 1, kind: e.kind,
			flags: e.flags & (edgeInferred | edgeCross | edgeByName), crossing: uint32(e.flags&edgeCross) / edgeCross,
		})
	}
	g.fin = make([]int32, len(g.fedges))
	for i := range g.fin {
		g.fin[i] = int32(i)
	}
	sort.SliceStable(g.fin, func(x, y int) bool { return pre[g.fedges[g.fin[x]].to] < pre[g.fedges[g.fin[y]].to] })
	g.fstart = make([]int32, len(g.n))
	g.fcount = make([]int32, len(g.n))
	for i := range g.fedges {
		from := g.fedges[i].from
		if g.fcount[from] == 0 {
			g.fstart[from] = int32(i)
		}
		g.fcount[from]++
	}
}

// edgeRange returns the single connections that start inside an item, as a range of Graph.edges.
func (g *Graph) edgeRange(item int32) (int, int) {
	lo, hi := g.pre[item], g.end[item]
	a := sort.Search(len(g.edges), func(i int) bool { return g.pre[g.edges[i].from] >= lo })
	b := a + sort.Search(len(g.edges)-a, func(i int) bool { return g.pre[g.edges[a+i].from] >= hi })
	return a, b
}

// edgeRangeIn returns the single connections that end inside an item, as a range of Graph.ein.
func (g *Graph) edgeRangeIn(item int32) (int, int) {
	lo, hi := g.pre[item], g.end[item]
	a := sort.Search(len(g.ein), func(i int) bool { return g.pre[g.edges[g.ein[i]].to] >= lo })
	b := a + sort.Search(len(g.ein)-a, func(i int) bool { return g.pre[g.edges[g.ein[a+i]].to] >= hi })
	return a, b
}

// fedgeRange returns the gathered connections that start inside an item, as a range of Graph.fedges.
func (g *Graph) fedgeRange(item int32) (int, int) {
	lo, hi := g.pre[item], g.end[item]
	a := sort.Search(len(g.fedges), func(i int) bool { return g.pre[g.fedges[i].from] >= lo })
	b := a + sort.Search(len(g.fedges)-a, func(i int) bool { return g.pre[g.fedges[a+i].from] >= hi })
	return a, b
}

// fedgeRangeIn returns the gathered connections that end inside an item, as a range of Graph.fin.
func (g *Graph) fedgeRangeIn(item int32) (int, int) {
	lo, hi := g.pre[item], g.end[item]
	a := sort.Search(len(g.fin), func(i int) bool { return g.pre[g.fedges[g.fin[i]].to] >= lo })
	b := a + sort.Search(len(g.fin)-a, func(i int) bool { return g.pre[g.fedges[g.fin[a+i]].to] >= hi })
	return a, b
}

// basisOf is the basis of a single connection.
func basisOf(flags uint8) lgtmv1.ArchitectureBasis {
	if flags&edgeInferred != 0 {
		return lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED
	}
	return lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED
}

// evidence makes one piece of evidence at the revision of the graph.
func (g *Graph) evidence(path string, line, end uint32, note string) *lgtmv1.ArchitectureEvidence {
	if end < line {
		end = line
	}
	return &lgtmv1.ArchitectureEvidence{Path: path, Line: line, EndLine: end, Revision: g.revision, Note: note}
}

// edgeLabel is the short label of a single connection: the name of what it carries.
func (g *Graph) edgeLabel(e *edge) string {
	if e.flags&edgeInferred != 0 {
		if label := g.stated[e.aux].label; label != "" {
			return label
		}
		return ""
	}
	to := &g.n[e.to]
	switch e.kind {
	case linkImport:
		return baseOf(to.path)
	case linkCall:
		if to.kind == kindSymbol {
			return to.label
		}
		return baseOf(to.path)
	}
	return to.label
}

// edgeEvidence points at the source of a single connection: the line that uses, and the place
// that is used where the scan knows it. An inferred connection has no evidence.
func (g *Graph) edgeEvidence(e *edge) []*lgtmv1.ArchitectureEvidence {
	if e.flags&edgeInferred != 0 {
		return nil
	}
	from, to := &g.n[e.from], &g.n[e.to]
	var out []*lgtmv1.ArchitectureEvidence
	note := ""
	switch e.kind {
	case linkImport:
		note = "The import."
		if from.file >= 0 && int(e.aux) < len(g.scan.GetFiles()[from.file].GetImports()) && e.aux >= 0 {
			note = "Imports " + g.scan.GetFiles()[from.file].GetImports()[e.aux].GetSpec() + "."
		}
	case linkCall:
		note = "Uses " + g.edgeLabel(e) + "."
		if e.flags&edgeByName != 0 {
			note = "Uses " + g.edgeLabel(e) + ", matched by its name alone."
		}
	case linkStoreRead:
		note = "Reads " + to.label + "."
	case linkStoreWrite:
		note = "Writes " + to.label + "."
	case linkQueue:
		note = "Uses the queue " + to.label + "."
	case linkExternal:
		note = "Uses " + to.label + "."
	default:
		note = "Calls " + to.label + "."
	}
	out = append(out, g.evidence(from.path, e.line, e.line, note))
	switch to.kind {
	case kindSymbol:
		out = append(out, g.evidence(to.path, to.line, to.endLine, to.label+" is defined here."))
	case kindFile:
		out = append(out, g.evidence(to.path, 0, 0, "The file that is used."))
	case kindEndpoint:
		ep := g.scan.GetEndpoints()[to.ref]
		if ep.GetPath() != "" {
			note := "The code that answers."
			if ep.GetSymbol() != "" {
				note = ep.GetSymbol() + " answers here."
			}
			out = append(out, g.evidence(ep.GetPath(), ep.GetLine(), ep.GetLine(), note))
		}
		if ep.GetDeclaredPath() != "" && (ep.GetDeclaredPath() != ep.GetPath() || ep.GetDeclaredLine() != ep.GetLine()) {
			out = append(out, g.evidence(ep.GetDeclaredPath(), ep.GetDeclaredLine(), ep.GetDeclaredLine(), "The contract declares the address here."))
		}
	case kindStore:
		if to.path != "" {
			out = append(out, g.evidence(to.path, to.line, to.line, to.label+" is defined here."))
		}
	}
	return out
}

// The classes of what can stand outside a board, the most telling first.
const (
	outTree = iota
	outStore
	outHost
	outProgram
	outPackage
	// outDevelopment is an external that only tests and tooling use.
	outDevelopment
	// outBuiltin is a standard library or a module that comes with the language.
	outBuiltin
	outClasses
)

// builtinExternal reports whether an external is part of a language or of its runtime, such as
// `node:fs`, the standard library of Go or the well-known types of Protocol Buffers. Nobody
// chose it, so it says nothing about the architecture.
func builtinExternal(id string) bool {
	scheme, name, ok := strings.Cut(id, ":")
	if !ok {
		return false
	}
	switch scheme {
	case "node", "bun", "deno":
		return true
	case "go":
		first, _, _ := strings.Cut(name, "/")
		return !strings.Contains(first, ".")
	case "python":
		return name == "stdlib" || strings.HasPrefix(name, "stdlib/") || strings.HasPrefix(name, "stdlib.")
	case "proto":
		return strings.HasPrefix(name, "google/protobuf")
	case "rust":
		return name == "std" || name == "core" || name == "alloc"
	case "jvm":
		return strings.HasPrefix(name, "java.") || strings.HasPrefix(name, "javax.") || strings.HasPrefix(name, "kotlin.") || name == "kotlin"
	case "dotnet":
		return name == "System" || strings.HasPrefix(name, "System.")
	case "npm":
		return strings.HasPrefix(name, "node:")
	}
	return false
}

// classifyExternals gives every external its class. An external is for development only when
// the scan says so, or when no file of code that ships uses it.
func (b *builder) classifyExternals() {
	g := b.g
	files := b.scan.GetFiles()
	externals := b.scan.GetExternals()
	used := make([]bool, len(externals))
	shipped := make([]bool, len(externals))
	for i := range g.edges {
		e := &g.edges[i]
		if g.n[e.to].kind != kindExternal || e.flags&edgeInferred != 0 {
			continue
		}
		x := g.n[e.to].ref
		used[x] = true
		if from := g.level[e.from]; g.n[from].kind == kindFile && g.n[from].status == statusShipped &&
			files[g.n[from].ref].GetCategory() == linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE {
			shipped[x] = true
		}
	}
	g.extClass = make([]uint8, len(externals))
	for i, x := range externals {
		class := uint8(outPackage)
		switch x.GetKind() {
		case "host":
			class = outHost
		case "program":
			class = outProgram
		}
		switch {
		case builtinExternal(x.GetId()):
			class = outBuiltin
		case x.GetDevelopmentOnly() || (used[i] && !shipped[i]):
			class = outDevelopment
			if xn := g.extNode[i]; xn >= 0 && !x.GetDevelopmentOnly() {
				if g.n[xn].status == statusShipped {
					g.n[xn].status = statusTooling
				}
				if g.n[xn].summary == externalSummary(x) {
					g.n[xn].summary += " Only tests and tooling use it."
				}
			}
		}
		// A package that the agent marked as an outside service stands with the hosts, so that the
		// system view keeps it among its outside cards. No name of a package makes it one.
		if xn := g.extNode[i]; class == outPackage && xn >= 0 && g.n[xn].flags&flagService != 0 {
			class = outHost
		}
		g.extClass[i] = class
	}
}

// outClass is the class of an item that stands outside a board.
func (g *Graph) outClass(i int32) uint8 {
	switch g.n[i].kind {
	case kindStore:
		return outStore
	case kindExternal:
		return g.extClass[g.n[i].ref]
	}
	return outTree
}
