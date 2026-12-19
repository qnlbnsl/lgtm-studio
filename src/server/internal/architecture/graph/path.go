package graph

import (
	"strings"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The costs of one step of a route. A route with fewer inferred connections always wins, then a
// route that stays in shipped code, then the shorter route.
const (
	costHop      = 1
	costAside    = 6
	costInferred = 100000
	maxRouteHops = 24
)

// router holds the working memory of a search for a route, so that the build can search often.
type router struct {
	cost    []uint32
	hops    []uint16
	via     []int32
	prev    []int32
	touched []int32
	heap    []routeAt
}

// routeAt is one item on the way, with the cost of reaching it.
type routeAt struct {
	cost uint32
	node int32
}

func (g *Graph) newRouter() *router {
	r := &router{cost: make([]uint32, len(g.n)), hops: make([]uint16, len(g.n)), via: make([]int32, len(g.n)), prev: make([]int32, len(g.n))}
	for i := range r.cost {
		r.cost[i] = ^uint32(0)
	}
	return r
}

func (r *router) reset() {
	for _, i := range r.touched {
		r.cost[i] = ^uint32(0)
	}
	r.touched = r.touched[:0]
	r.heap = r.heap[:0]
}

func (r *router) push(g *Graph, at routeAt) {
	r.heap = append(r.heap, at)
	i := len(r.heap) - 1
	for i > 0 {
		up := (i - 1) / 2
		if !r.less(g, i, up) {
			break
		}
		r.heap[i], r.heap[up] = r.heap[up], r.heap[i]
		i = up
	}
}

func (r *router) less(g *Graph, x, y int) bool {
	if r.heap[x].cost != r.heap[y].cost {
		return r.heap[x].cost < r.heap[y].cost
	}
	return g.pre[r.heap[x].node] < g.pre[r.heap[y].node]
}

func (r *router) pop(g *Graph) routeAt {
	top := r.heap[0]
	last := len(r.heap) - 1
	r.heap[0] = r.heap[last]
	r.heap = r.heap[:last]
	for i := 0; ; {
		l, rt, small := 2*i+1, 2*i+2, i
		if l < last && r.less(g, l, small) {
			small = l
		}
		if rt < last && r.less(g, rt, small) {
			small = rt
		}
		if small == i {
			break
		}
		r.heap[i], r.heap[small] = r.heap[small], r.heap[i]
		i = small
	}
	return top
}

// route finds the cheapest route of directed connections from one item to a connection for
// which target returns true. It works among levels: files, stores, externals and, for the
// connections that the agent stated between them, areas. It returns the gathered connections of
// the route in order, or nil.
func (g *Graph) route(r *router, start int32, target func(fe int32) bool, inferred bool, maxHops int) []int32 {
	r.reset()
	start = g.level[start]
	r.cost[start], r.hops[start], r.via[start], r.prev[start] = 0, 0, -1, -1
	r.touched = append(r.touched, start)
	r.push(g, routeAt{node: start})
	startShipped := g.n[start].status == statusShipped || g.n[start].kind != kindFile
	best, bestFrom, bestCost := int32(-1), int32(-1), ^uint32(0)
	for len(r.heap) > 0 {
		at := r.pop(g)
		if at.cost >= bestCost {
			break
		}
		if at.cost != r.cost[at.node] || int(r.hops[at.node]) >= maxHops {
			continue
		}
		scan := func(lo, hi int32) {
			for fi := lo; fi < hi; fi++ {
				fe := &g.fedges[fi]
				cost := at.cost + costHop
				if fe.flags&edgeInferred != 0 {
					if !inferred {
						continue
					}
					cost += costInferred
				}
				if startShipped && g.n[fe.to].kind == kindFile && g.n[fe.to].status != statusShipped {
					cost += costAside
				}
				if target(fi) {
					if cost < bestCost {
						best, bestFrom, bestCost = fi, at.node, cost
					}
					continue
				}
				if cost < r.cost[fe.to] {
					if r.cost[fe.to] == ^uint32(0) {
						r.touched = append(r.touched, fe.to)
					}
					r.cost[fe.to], r.hops[fe.to], r.via[fe.to], r.prev[fe.to] = cost, r.hops[at.node]+1, fi, at.node
					r.push(g, routeAt{cost: cost, node: fe.to})
				}
			}
		}
		switch g.n[at.node].kind {
		case kindArea, kindFolder, kindSystem:
			// Everything inside an area that is on the way can carry the route on.
			lo, hi := g.fedgeRange(at.node)
			scan(int32(lo), int32(hi))
		default:
			scan(g.fstart[at.node], g.fstart[at.node]+g.fcount[at.node])
		}
		// The connections that the agent or the person stated for an area hold for what is inside it.
		if inferred {
			for p := g.parent[at.node]; p > 0; p = g.parent[p] {
				scan(g.fstart[p], g.fstart[p]+g.fcount[p])
			}
		}
	}
	if best < 0 {
		return nil
	}
	out := []int32{best}
	for at := bestFrom; at != start && at >= 0 && len(out) <= maxRouteHops+1; at = r.prev[at] {
		out = append(out, r.via[at])
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// reaches makes the target of a route that ends at an item: the connection must end inside the
// item, or at an area that holds it.
func (g *Graph) reaches(item int32) func(int32) bool {
	item = g.level[item]
	return func(fi int32) bool {
		to := g.fedges[fi].to
		return g.inside(item, to) || g.inside(to, item)
	}
}

// hopNote says in a sentence what one gathered connection of a route does.
func (g *Graph) hopNote(fe *fedge) string {
	e := &g.edges[fe.first]
	from, to := g.n[g.level[e.from]].label, g.n[e.to].label
	var text string
	if e.flags&edgeInferred != 0 {
		st := g.stated[e.aux]
		who := "The agent"
		if st.person {
			who = "A person"
		}
		text = who + " stated this connection."
		if st.reason != "" {
			text += " The reason given: " + st.reason
		}
		return text
	}
	switch e.kind {
	case linkImport:
		text = from + " imports this file."
	case linkCall:
		text = from + " uses " + g.edgeLabel(e) + "."
	case linkHTTP, linkRPC, linkMessage, linkOther:
		text = from + " calls " + to + ", and this code answers."
	case linkStoreRead:
		text = from + " reads " + to + "."
	case linkStoreWrite:
		text = from + " writes " + to + "."
	case linkQueue:
		text = from + " uses the queue " + to + "."
	case linkExternal:
		text = from + " uses " + to + "."
	}
	if fe.count > 1 {
		text += " " + plural(int(fe.count)-1, "more connection") + " of this kind " + verb(int(fe.count)-1, "join") + " the two."
	}
	return text
}

// stepOf makes the step of a flow for an item that a gathered connection reaches.
func (g *Graph) stepOf(item int32, fe *fedge, previous int32) *lgtmv1.ArchitectureFlowStep {
	e := &g.edges[fe.first]
	step := &lgtmv1.ArchitectureFlowStep{
		ItemId: g.n[item].id, Label: g.n[item].label, Process: g.processLabel(item), Note: g.hopNote(fe),
		Basis: basisOf(fe.flags), LinkKind: lgtmv1.ArchitectureLinkKind(fe.kind),
		CrossesProcess: fe.flags&edgeCross != 0, Evidence: g.edgeEvidence(e),
	}
	if previous >= 0 && g.proc[previous] >= 0 && g.proc[item] >= 0 && g.proc[previous] != g.proc[item] {
		step.CrossesProcess = true
	}
	return step
}

// flowOf turns a route into a flow. The first and the last step are the items that the caller named.
func (g *Graph) flowOf(first, last int32, hops []int32) ([]*lgtmv1.ArchitectureFlowStep, []int32) {
	steps := []*lgtmv1.ArchitectureFlowStep{{
		ItemId: g.n[first].id, Label: g.n[first].label, Process: g.processLabel(first),
	}}
	nodes := []int32{first}
	if len(hops) > 0 {
		if from := g.level[g.edges[g.fedges[hops[0]].first].from]; from != g.level[first] {
			steps[0].Note = "The path starts in " + g.n[from].path + "."
		}
	}
	previous := first
	for i, fi := range hops {
		fe := &g.fedges[fi]
		item := fe.to
		if i == len(hops)-1 && last >= 0 && (g.inside(g.level[last], item) || g.inside(item, g.level[last])) {
			item = last
		}
		steps = append(steps, g.stepOf(item, fe, previous))
		nodes = append(nodes, item)
		previous = item
	}
	return steps, nodes
}

// Path returns a path of connections between two items as a flow, or nil. It follows the
// direction of the connections, from what uses to what is used, and it prefers connections that
// the scan observed. When no path leads from the first item to the second and one leads back, it
// returns that one and says so.
func (g *Graph) Path(from, to string) *lgtmv1.ArchitectureFlow {
	a, b := g.resolve(from), g.resolve(to)
	if a < 0 || b < 0 || a == b || a == 0 || b == 0 {
		return nil
	}
	if g.inside(g.level[a], g.level[b]) || g.inside(g.level[b], g.level[a]) {
		return nil
	}
	r := g.newRouter()
	first, last := a, b
	description := "The shortest path of connections from " + g.n[a].label + " to " + g.n[b].label + "."
	hops := g.route(r, a, g.reaches(b), true, maxRouteHops)
	if hops == nil {
		if hops = g.route(r, b, g.reaches(a), true, maxRouteHops); hops == nil {
			return nil
		}
		first, last = b, a
		description = "No connection leads from " + g.n[a].label + " to " + g.n[b].label +
			". The connections run the other way, so the path starts at " + g.n[b].label + "."
	}
	steps, _ := g.flowOf(first, last, hops)
	inferred := 0
	for _, s := range steps {
		if s.GetBasis() == lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED {
			inferred++
		}
	}
	if inferred == 0 {
		description += " The scan observed every step."
	} else {
		description += " " + plural(inferred, "step") + " of it " + verb(inferred, "rest") + " on a stated connection that the scan did not observe."
	}
	return &lgtmv1.ArchitectureFlow{
		Id: "trace:" + g.n[first].id + ">" + g.n[last].id, Title: "From " + g.n[first].label + " to " + g.n[last].label,
		Description: description, Steps: steps, Origin: "traced",
	}
}

// between finds how two consecutive steps of a written flow are connected. It looks for a
// connection that the scan observed between them, in either direction, then for a short route of
// observed connections, then for a stated connection.
func (b *builder) between(r *router, p, c int32) (basis lgtmv1.ArchitectureBasis, kind uint8, cross bool, evidence []*lgtmv1.ArchitectureEvidence) {
	g := b.g
	observed := lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED
	stated := lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED
	if g.inside(p, c) || g.inside(c, p) {
		// One step lies inside the other. That is a fact of the map and needs no connection.
		return observed, 0, false, nil
	}
	// direct returns the most telling single connection from inside x to inside y.
	direct := func(x, y int32, wantInferred bool) *edge {
		var best *edge
		consider := func(e *edge) {
			if (e.flags&edgeInferred != 0) != wantInferred {
				return
			}
			if best == nil || kindRank[e.kind] < kindRank[best.kind] {
				best = e
			}
		}
		lo, hi := g.edgeRange(x)
		inLo, inHi := g.edgeRangeIn(y)
		if hi-lo <= inHi-inLo {
			for i := lo; i < hi; i++ {
				if g.inside(y, g.edges[i].to) {
					consider(&g.edges[i])
				}
			}
		} else {
			for i := inLo; i < inHi; i++ {
				if e := &g.edges[g.ein[i]]; g.inside(x, e.from) {
					consider(e)
				}
			}
		}
		return best
	}
	if e := direct(p, c, false); e != nil {
		return observed, e.kind, e.flags&edgeCross != 0, g.edgeEvidence(e)
	}
	if e := direct(c, p, false); e != nil {
		return observed, e.kind, e.flags&edgeCross != 0, g.edgeEvidence(e)
	}
	if hops := g.route(r, p, g.reaches(c), false, 4); hops != nil {
		kind = linkOther
		for _, fi := range hops {
			fe := &g.fedges[fi]
			if kindRank[fe.kind] < kindRank[kind] {
				kind = fe.kind
			}
			cross = cross || fe.flags&edgeCross != 0
			if len(evidence) < 6 {
				evidence = append(evidence, g.edgeEvidence(&g.edges[fe.first])...)
			}
		}
		return observed, kind, cross, evidence
	}
	if e := direct(p, c, true); e != nil {
		return stated, e.kind, e.flags&edgeCross != 0, nil
	}
	if e := direct(c, p, true); e != nil {
		return stated, e.kind, e.flags&edgeCross != 0, nil
	}
	return stated, 0, false, nil
}

// readFlows resolves and checks the flows and the tour of the plan. A step whose item is gone is
// dropped and reported. A plan without flows gets flows that the server traced from the scan.
func (b *builder) readFlows() {
	g := b.g
	r := g.newRouter()
	origin := "agent"
	ids := map[string]bool{}
	for i, pf := range g.plan.GetFlows() {
		if i >= maxPlanFlows {
			break
		}
		field := "flows[" + itoa(i) + "]"
		flow := &lgtmv1.ArchitectureFlow{Id: strings.TrimSpace(pf.GetId()), Title: strings.TrimSpace(pf.GetTitle()), Description: strings.TrimSpace(pf.GetDescription()), Origin: origin}
		if flow.Id == "" || ids[flow.Id] {
			flow.Id = "flow-" + itoa(i+1)
		}
		ids[flow.Id] = true
		var nodes []int32
		for j, ps := range pf.GetSteps() {
			if j >= maxFlowSteps {
				break
			}
			at := g.resolve(ps.GetItem())
			if at < 0 {
				b.invalid = append(b.invalid, invalidReference{field: field + ".steps[" + itoa(j) + "].item", value: ps.GetItem()})
				continue
			}
			note := strings.TrimSpace(ps.GetNote())
			if title := strings.TrimSpace(ps.GetTitle()); title != "" && note == "" {
				note = title
			}
			flow.Steps = append(flow.Steps, b.flowStep(r, nodes, at, note))
			nodes = append(nodes, at)
		}
		if len(flow.Steps) < minFlowSteps {
			b.invalid = append(b.invalid, invalidReference{field: field, value: "the flow " + flow.Id + " has fewer than two steps that exist"})
			continue
		}
		if flow.Title == "" {
			flow.Title = flow.Steps[0].GetLabel() + " to " + flow.Steps[len(flow.Steps)-1].GetLabel()
		}
		g.flows = append(g.flows, flow)
		g.flowNodes = append(g.flowNodes, nodes)
	}
	if len(g.plan.GetFlows()) == 0 {
		b.traceFlows(r)
	}
	// The person changes a step of a flow of the agent or of a traced flow by a correction. A flow
	// that the person saved changes by saving it again.
	for i, flow := range g.flows {
		b.editFlow(r, flow, g.flowNodes[i])
	}
	b.savedFlows(r)
}

// flowStep is the step of a flow at a node, connected to the steps before it.
func (b *builder) flowStep(r *router, before []int32, at int32, note string) *lgtmv1.ArchitectureFlowStep {
	g := b.g
	step := &lgtmv1.ArchitectureFlowStep{ItemId: g.n[at].id, Note: note, Label: g.n[at].label, Process: g.processLabel(at)}
	if len(before) > 0 {
		previous := before[len(before)-1]
		basis, kind, cross, evidence := b.between(r, previous, at)
		step.Basis, step.LinkKind, step.Evidence = basis, lgtmv1.ArchitectureLinkKind(kind), evidence
		step.CrossesProcess = cross || (g.proc[previous] >= 0 && g.proc[at] >= 0 && g.proc[previous] != g.proc[at])
	}
	return step
}

// MaxSavedSteps is the most steps of a flow that a person saves: a walkthrough of a screen holds a
// few more than the 14 items of an answer.
const MaxSavedSteps = 24

// savedFlows draws the flows that the person saved, after the flows of the plan. A step whose code is
// gone is left out and counted, and a saved flow with fewer than two steps left is not drawn.
func (b *builder) savedFlows(r *router) {
	g := b.g
	for _, c := range g.corrections {
		if c.GetKind() != correctSaveFlow {
			continue
		}
		flow := &lgtmv1.ArchitectureFlow{Id: "saved:" + c.GetId(), Title: c.GetText(), Origin: "person", CorrectionId: c.GetId()}
		var nodes []int32
		for i, s := range c.GetSteps() {
			if i >= MaxSavedSteps {
				break
			}
			at := g.resolve(s.GetItemId())
			if at <= 0 {
				flow.DroppedSteps++
				continue
			}
			flow.Steps = append(flow.Steps, b.flowStep(r, nodes, at, strings.TrimSpace(s.GetNote())))
			nodes = append(nodes, at)
		}
		if len(flow.Steps) < minFlowSteps {
			continue
		}
		c.Applied = true
		g.flows = append(g.flows, flow)
		g.flowNodes = append(g.flowNodes, nodes)
	}
}

// maxTracedFlows is the most flows that the server traces for a plan without flows.
const maxTracedFlows = 6

// traceFlows follows the observed connections from the screens of the product, across a process
// boundary, down to a store. It gives a graph without an agent its first flows.
func (b *builder) traceFlows(r *router) {
	g := b.g
	var sources []int32
	seenSource := map[int32]bool{}
	source := func(path string) {
		if fi, ok := g.pathFile[path]; ok && g.fileNode[fi] >= 0 && !seenSource[g.fileNode[fi]] && g.n[g.fileNode[fi]].status == statusShipped {
			seenSource[g.fileNode[fi]] = true
			sources = append(sources, g.fileNode[fi])
		}
	}
	for _, s := range b.scan.GetScreens() {
		source(s.GetPath())
	}
	for _, e := range b.scan.GetEntryPoints() {
		source(e.GetPath())
	}
	for _, en := range g.epNode {
		if en >= 0 && g.n[g.parent[en]].kind == kindFile {
			source(g.n[g.parent[en]].path)
		}
	}
	crossing := func(fi int32) bool {
		fe := &g.fedges[fi]
		return fe.flags&edgeCross != 0 && g.n[fe.to].kind == kindFile
	}
	store := func(fi int32) bool { return g.n[g.fedges[fi].to].kind == kindStore }
	seen := map[[2]int32]bool{}
	tried := 0
	for _, s := range sources {
		if len(g.flows) >= maxTracedFlows || tried >= 60 {
			break
		}
		tried++
		hops := g.route(r, s, crossing, false, 6)
		if hops != nil {
			handler := g.fedges[hops[len(hops)-1]].to
			if more := g.route(r, handler, store, false, 6); more != nil {
				hops = append(hops, more...)
			}
		} else if hops = g.route(r, s, store, false, 6); hops == nil {
			continue
		}
		last := g.fedges[hops[len(hops)-1]]
		key := [2]int32{g.edges[g.fedges[hops[0]].first].to, last.to}
		for _, fi := range hops {
			if g.fedges[fi].flags&edgeCross != 0 {
				key[0] = g.edges[g.fedges[fi].first].to
			}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		steps, nodes := g.flowOf(s, -1, hops)
		g.flows = append(g.flows, &lgtmv1.ArchitectureFlow{
			Id: "traced-" + itoa(len(g.flows)+1), Title: g.n[s].label + " to " + g.n[last.to].label,
			Description: "Traced from the scan. Each step is a connection that the scan observed in the source.",
			Steps:       steps, Origin: "traced",
		})
		g.flowNodes = append(g.flowNodes, nodes)
	}
}
