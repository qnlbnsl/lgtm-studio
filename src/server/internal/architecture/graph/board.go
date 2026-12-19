package graph

import (
	"sort"
	"strings"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// maxBoardLinks is the most arrows of one board. The arrows with the most connections stay.
const maxBoardLinks = 800

// card makes the card of an item.
func (g *Graph) card(i int32) *lgtmv1.ArchitectureCard {
	n := &g.n[i]
	c := &lgtmv1.ArchitectureCard{
		Id: n.id, Kind: n.kind, Label: n.label, Summary: n.summary, Path: n.path, Status: n.status,
		Children: uint32(len(g.kids[i])), Files: g.nfiles[i], Lines: g.nlines[i],
		EntryPoint: n.flags&flagEntry != 0, Changed: g.nchanged[i], Findings: g.nfindings[i],
		Corrected: n.flags&flagCorrected != 0, Line: n.line, Process: g.processLabel(i), Technical: g.technical[i],
		Planned: g.blueprint,
	}
	if w := g.nnote[i]; w >= 0 {
		c.ChangeTaskId = g.work[w].TaskID
	}
	c.ChangeNote = g.cardNote[i]
	switch n.kind {
	case kindArea:
		c.AreaKind = g.areas[n.ref].kind
	case kindFile:
		c.Language = g.scan.GetFiles()[n.ref].GetLanguage()
	case kindSymbol:
		f := g.scan.GetFiles()[n.file]
		c.Language = f.GetLanguage()
		c.DetailKind = f.GetSymbols()[n.ref].GetKind()
	case kindEndpoint:
		ep := g.scan.GetEndpoints()[n.ref]
		c.Method, c.Address = ep.GetMethod(), ep.GetAddress()
		c.DetailKind = endpointKindWord(ep.GetKind())
	case kindStore:
		c.DetailKind = g.scan.GetStores()[n.ref].GetKind()
	case kindExternal:
		c.DetailKind = g.scan.GetExternals()[n.ref].GetKind()
		c.Service = n.flags&flagService != 0
	}
	return c
}

// endpointKindWord is the kind of an endpoint in lower case.
func endpointKindWord(kind interface{ String() string }) string {
	return strings.ToLower(strings.TrimPrefix(kind.String(), "ARCHITECTURE_ENDPOINT_KIND_"))
}

// processLabel is the label of the process of an item, or the empty string.
func (g *Graph) processLabel(i int32) string {
	if p := g.proc[i]; p >= 0 && int(p) < len(g.procs) {
		return g.procs[p].GetLabel()
	}
	return ""
}

// crumbs lists the items from the system down to an item, with the item itself.
func (g *Graph) crumbs(i int32) []*lgtmv1.ArchitectureCrumb {
	var chain []int32
	for x := i; x >= 0; x = g.parent[x] {
		chain = append(chain, x)
	}
	out := make([]*lgtmv1.ArchitectureCrumb, 0, len(chain))
	for j := len(chain) - 1; j >= 0; j-- {
		n := &g.n[chain[j]]
		out = append(out, &lgtmv1.ArchitectureCrumb{Id: n.id, Label: n.label, Kind: n.kind})
	}
	return out
}

// childOf returns the card of a board that holds an item: the child of the focus that holds it,
// or the focus when the item is the focus.
func (g *Graph) childOf(focus, item int32) int32 {
	x := item
	for x != focus && g.parent[x] != focus {
		x = g.parent[x]
	}
	return x
}

// outside returns the card that stands for an item outside the focus: the nearest holder of the
// item that is a sibling of the focus or of one of the items around the focus.
func (g *Graph) outside(focus, item int32) int32 {
	x := item
	for !g.inside(g.parent[x], focus) {
		x = g.parent[x]
	}
	return x
}

// isCard reports whether an item is the focus or a card inside it.
func (g *Graph) isCard(focus, item int32) bool {
	if item == focus {
		return true
	}
	return g.parent[item] == focus && g.n[item].flags&flagSatellite == 0
}

// bundle gathers every connection from one card to another.
type bundle struct {
	a, b     int32
	observed [linkKinds]uint32
	inferred [linkKinds]uint32
	total    uint32
	// crossing is the number of connections that leave the process.
	crossing uint32
	// first is the first single connection of the bundle, for the label of a bundle of one.
	first int32
}

// gathered holds the bundles around one focus.
type gathered struct {
	list  []bundle
	index map[uint64]int32
}

func (s *gathered) add(a, b int32, kind, flags uint8, count, crossing uint32, first int32) {
	key := uint64(uint32(a))<<32 | uint64(uint32(b))
	at, ok := s.index[key]
	if !ok {
		at = int32(len(s.list))
		s.index[key] = at
		s.list = append(s.list, bundle{a: a, b: b, first: first})
	}
	bd := &s.list[at]
	if flags&edgeInferred != 0 {
		bd.inferred[kind] += count
	} else {
		bd.observed[kind] += count
	}
	bd.total += count
	bd.crossing += crossing
}

// crosses says whether an arrow between two cards gets the mark of a process boundary. One mark
// stands for the whole arrow, so it must be true at a glance: the arrow gets it when the two
// cards run in two known processes and a connection leaves the process, or when at least a fifth
// of its connections do. A few messages among thousands of imports give no mark.
func (g *Graph) crosses(a, b int32, crossing, total uint32) bool {
	if crossing == 0 {
		return false
	}
	if pa, pb := g.proc[a], g.proc[b]; pa >= 0 && pb >= 0 && pa != pb {
		return true
	}
	return crossing*5 >= total
}

// statusBit is the bit of a status in a mask of hidden statuses.
func statusBit(s lgtmv1.ArchitectureStatus) uint32 { return 1 << uint(s) }

// gather bundles the connections of a focus: between its cards, and between its cards and what
// lies outside. hiddenKinds and hiddenStatuses are masks of what to leave out.
//
// What stands for the outside depends on the focus. Around a system, an area, a folder or a file
// it is the nearest sibling of an item around the focus, so that the picture stays small. Around
// an endpoint, a store or an external it is the file of the other end, and around a definition it
// is the other end itself, because a person who opens these wants to see exactly who uses them.
func (g *Graph) gather(focus int32, hiddenKinds, hiddenStatuses uint32) *gathered {
	out := &gathered{index: map[uint64]int32{}}
	kind := g.n[focus].kind
	hidden := func(from, to int32, k uint8) bool {
		if hiddenKinds&(1<<k) != 0 {
			return true
		}
		return hiddenStatuses != 0 && (hiddenStatuses&statusBit(g.n[from].status) != 0 || hiddenStatuses&statusBit(g.n[to].status) != 0)
	}
	far := func(item int32) int32 {
		switch kind {
		case kindSymbol:
			return item
		case kindEndpoint, kindStore, kindExternal:
			return g.level[item]
		}
		return g.outside(focus, item)
	}
	shown := func(card int32) bool {
		return hiddenStatuses == 0 || hiddenStatuses&statusBit(g.n[card].status) == 0
	}
	if kind == kindSystem || kind == kindArea || kind == kindFolder {
		lo, hi := g.fedgeRange(focus)
		for i := lo; i < hi; i++ {
			e := &g.fedges[i]
			if hidden(e.from, e.to, e.kind) {
				continue
			}
			a := g.childOf(focus, e.from)
			var b int32
			if g.inside(focus, e.to) {
				b = g.childOf(focus, e.to)
			} else {
				b = far(e.to)
			}
			if a != b && shown(a) && shown(b) {
				out.add(a, b, e.kind, e.flags, e.count, e.crossing, e.first)
			}
		}
		if focus != 0 {
			lo, hi = g.fedgeRangeIn(focus)
			for i := lo; i < hi; i++ {
				e := &g.fedges[g.fin[i]]
				if g.inside(focus, e.from) || hidden(e.from, e.to, e.kind) {
					continue
				}
				a, b := far(e.from), g.childOf(focus, e.to)
				if a != b && shown(a) && shown(b) {
					out.add(a, b, e.kind, e.flags, e.count, e.crossing, e.first)
				}
			}
		}
		return out
	}
	lo, hi := g.edgeRange(focus)
	for i := lo; i < hi; i++ {
		e := &g.edges[i]
		if hidden(e.from, e.to, e.kind) {
			continue
		}
		a := g.childOf(focus, e.from)
		var b int32
		if g.inside(focus, e.to) {
			b = g.childOf(focus, e.to)
		} else {
			b = far(e.to)
		}
		if a != b && shown(a) && shown(b) {
			out.add(a, b, e.kind, e.flags, 1, uint32(e.flags&edgeCross)/edgeCross, int32(i))
		}
	}
	lo, hi = g.edgeRangeIn(focus)
	for i := lo; i < hi; i++ {
		e := &g.edges[g.ein[i]]
		if g.inside(focus, e.from) || hidden(e.from, e.to, e.kind) {
			continue
		}
		a, b := far(e.from), g.childOf(focus, e.to)
		if a != b && shown(a) && shown(b) {
			out.add(a, b, e.kind, e.flags, 1, uint32(e.flags&edgeCross)/edgeCross, g.ein[i])
		}
	}
	return out
}

// parts lists the connections of a bundle by kind, the most telling kind first.
func (bd *bundle) parts() []*lgtmv1.ArchitectureLinkPart {
	var out []*lgtmv1.ArchitectureLinkPart
	for _, k := range kindByRank {
		if bd.observed[k]+bd.inferred[k] > 0 {
			out = append(out, &lgtmv1.ArchitectureLinkPart{Kind: lgtmv1.ArchitectureLinkKind(k), Observed: bd.observed[k], Inferred: bd.inferred[k]})
		}
	}
	return out
}

// basis says how the connections of a bundle are known.
func (bd *bundle) basis() lgtmv1.ArchitectureBasis {
	observed, inferred := uint32(0), uint32(0)
	for k := range bd.observed {
		observed += bd.observed[k]
		inferred += bd.inferred[k]
	}
	switch {
	case inferred == 0:
		return lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED
	case observed == 0:
		return lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED
	}
	return lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_MIXED
}

// merge adds the connections of another bundle.
func (bd *bundle) merge(other *bundle) {
	for k := range bd.observed {
		bd.observed[k] += other.observed[k]
		bd.inferred[k] += other.inferred[k]
	}
	bd.total += other.total
	bd.crossing += other.crossing
}

// kindWords names one and several connections of each kind.
var kindWords = [linkKinds][2]string{
	linkImport: {"import", "imports"}, linkCall: {"call", "calls"}, linkHTTP: {"web request", "web requests"},
	linkRPC: {"remote call", "remote calls"}, linkMessage: {"message", "messages"}, linkStoreRead: {"read", "reads"},
	linkStoreWrite: {"write", "writes"}, linkQueue: {"queue use", "queue uses"}, linkExternal: {"use", "uses"},
	linkOther: {"connection", "connections"},
}

// kindCount writes a count with the word of a kind.
func kindCount(kind uint8, count uint32) string {
	if count == 1 {
		return "1 " + kindWords[kind][0]
	}
	return itoa(int(count)) + " " + kindWords[kind][1]
}

// label is the short label of an arrow: the name of what a single connection carries, or the
// count of the most telling kind.
func (g *Graph) bundleLabel(bd *bundle) string {
	if bd.total == 1 && bd.first >= 0 {
		return g.edgeLabel(&g.edges[bd.first])
	}
	if bd.observed[linkStoreRead]+bd.inferred[linkStoreRead] > 0 && bd.observed[linkStoreWrite]+bd.inferred[linkStoreWrite] > 0 {
		return "reads and writes"
	}
	for _, k := range kindByRank {
		if c := bd.observed[k] + bd.inferred[k]; c > 0 {
			return kindCount(k, c)
		}
	}
	return ""
}

// link makes the arrow of a bundle.
func (g *Graph) linkOf(bd *bundle) *lgtmv1.ArchitectureLink {
	return &lgtmv1.ArchitectureLink{
		From: g.n[bd.a].id, To: g.n[bd.b].id, Parts: bd.parts(), Basis: bd.basis(), Label: g.bundleLabel(bd),
		CrossesProcess: g.crosses(bd.a, bd.b, bd.crossing, bd.total), Connections: bd.total,
	}
}

// side is one card outside a board, with its connections to and from the cards of the page.
type side struct {
	node    int32
	out, in uint32
}

// outsideQuota is how many cards of each class the first and the second round of the choice take.
var outsideQuota = [2][outClasses]int{
	{outTree: 5, outStore: 3, outHost: 1, outProgram: 1, outPackage: 2},
	{outTree: 5, outStore: 2, outHost: 1, outPackage: 2},
}

// pickOutside chooses the cards of one side of a board, and counts the cards that it leaves
// out. What matters comes first: the items of the repository, then stores, hosts, programs and
// packages, each with its strongest connections first. Two rounds give every class its share, so
// that many tables do not push every host and package off the board. A standard library and an
// external that only tests and tooling use say little: the system view and the board of a
// top-level area never show them, and a deeper board shows them only when it has room left.
func (g *Graph) pickOutside(focus int32, list []*side) (shown []*side, more int) {
	top := g.depth[focus] <= 1
	var classes [outClasses][]*side
	total := 0
	for _, s := range list {
		c := g.outClass(s.node)
		if top && c >= outDevelopment {
			continue
		}
		classes[c] = append(classes[c], s)
		total++
	}
	for c := range classes {
		l := classes[c]
		sort.Slice(l, func(x, y int) bool {
			if tx, ty := l[x].out+l[x].in, l[y].out+l[y].in; tx != ty {
				return tx > ty
			}
			return g.pre[l[x].node] < g.pre[l[y].node]
		})
	}
	var taken [outClasses]int
	left := MaxOutsideCards
	for round := 0; round < 3 && left > 0; round++ {
		for c := range classes {
			n := left
			if round < 2 {
				n = outsideQuota[round][c]
			}
			n = min(n, len(classes[c])-taken[c], left)
			taken[c] += n
			left -= n
		}
	}
	for c := range classes {
		shown = append(shown, classes[c][:taken[c]]...)
	}
	return shown, total - len(shown)
}

// Board returns one board. An empty item is the system view.
func (g *Graph) Board(itemID string, page uint32, hiddenKinds []lgtmv1.ArchitectureLinkKind, hiddenStatuses []lgtmv1.ArchitectureStatus) (*lgtmv1.ArchitectureBoard, error) {
	focus := int32(0)
	if strings.TrimSpace(itemID) != "" {
		if focus = g.resolve(itemID); focus < 0 {
			return nil, ErrNoItem
		}
	}
	var hk, hs uint32
	for _, k := range hiddenKinds {
		if k > 0 && int(k) < linkKinds {
			hk |= 1 << uint(k)
		}
	}
	for _, s := range hiddenStatuses {
		if s > 0 && int(s) < statusCount {
			hs |= statusBit(s)
		}
	}

	var cards []int32
	for _, k := range g.kids[focus] {
		if hs&statusBit(g.n[k].status) == 0 {
			cards = append(cards, k)
		}
	}
	pages := uint32((len(cards) + MaxBoardCards - 1) / MaxBoardCards)
	if pages == 0 {
		pages = 1
	}
	if page >= pages {
		page = pages - 1
	}
	lo := int(page) * MaxBoardCards
	hi := min(lo+MaxBoardCards, len(cards))
	shown := cards[lo:hi]

	// place is the position of every drawn card, for the order of the arrows.
	place := map[int32]int{focus: 0}
	for i, c := range shown {
		place[c] = i + 1
	}
	got := g.gather(focus, hk, hs)

	// The cards outside, counted by their connections with the cards of this page.
	sides := map[int32]*side{}
	sideOf := func(n int32) *side {
		s := sides[n]
		if s == nil {
			s = &side{node: n}
			sides[n] = s
		}
		return s
	}
	for i := range got.list {
		bd := &got.list[i]
		aIn, bIn := g.isCard(focus, bd.a), g.isCard(focus, bd.b)
		switch {
		case aIn && !bIn:
			if _, ok := place[bd.a]; ok {
				sideOf(bd.b).out += bd.total
			}
		case bIn && !aIn:
			if _, ok := place[bd.b]; ok {
				sideOf(bd.a).in += bd.total
			}
		}
	}
	var uses, usedBy []*side
	for _, s := range sides {
		if s.out >= s.in {
			uses = append(uses, s)
		} else {
			usedBy = append(usedBy, s)
		}
	}
	uses, moreUses := g.pickOutside(focus, uses)
	usedBy, moreUsedBy := g.pickOutside(focus, usedBy)

	board := &lgtmv1.ArchitectureBoard{
		GraphId: g.id, Focus: g.card(focus), Breadcrumbs: g.crumbs(focus), Page: page, Pages: pages,
		MoreCards: uint32(len(cards) - len(shown)),
	}
	for _, c := range shown {
		board.Cards = append(board.Cards, g.card(c))
	}
	next := len(shown) + 1
	board.MoreUsedBy, board.MoreUses = uint32(moreUsedBy), uint32(moreUses)
	for _, s := range usedBy {
		board.UsedBy = append(board.UsedBy, g.card(s.node))
		place[s.node] = next
		next++
	}
	for _, s := range uses {
		board.Uses = append(board.Uses, g.card(s.node))
		place[s.node] = next
		next++
	}

	var links []*bundle
	for i := range got.list {
		bd := &got.list[i]
		_, okA := place[bd.a]
		_, okB := place[bd.b]
		if okA && okB {
			links = append(links, bd)
		}
	}
	if len(links) > maxBoardLinks {
		sort.SliceStable(links, func(x, y int) bool { return links[x].total > links[y].total })
		links = links[:maxBoardLinks]
	}
	sort.SliceStable(links, func(x, y int) bool {
		if place[links[x].a] != place[links[y].a] {
			return place[links[x].a] < place[links[y].a]
		}
		return place[links[x].b] < place[links[y].b]
	})
	for _, bd := range links {
		board.Links = append(board.Links, g.linkOf(bd))
	}
	return board, nil
}
