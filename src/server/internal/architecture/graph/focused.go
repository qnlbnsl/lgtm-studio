package graph

import (
	"sort"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// MaxFocusedCards is the most items that one focused board holds: an answer shows at most 14, a
// flow its steps, and a screen itself, its walkthrough and the at most 40 items behind it.
const MaxFocusedCards = 48

// FocusedBoard draws one board that holds exactly the given items, in their order, and the
// connections among them, as Floorplan's boards of an answer and of a screen do. An item may lie at
// any depth of the graph: a connection counts for the deepest given item that holds each of its
// ends, so an area and a file inside it are two cards with the file's own connections on the file.
// References that the graph does not hold are left out; the board is nil when none is held.
func (g *Graph) FocusedBoard(itemIDs []string, hiddenKinds []lgtmv1.ArchitectureLinkKind, hiddenStatuses []lgtmv1.ArchitectureStatus) *lgtmv1.ArchitectureBoard {
	place := map[int32]int{}
	var order []int32
	for _, id := range itemIDs {
		if len(order) == MaxFocusedCards {
			break
		}
		at := g.resolve(id)
		if at <= 0 {
			continue
		}
		if _, seen := place[at]; !seen {
			place[at] = len(order)
			order = append(order, at)
		}
	}
	if len(order) == 0 {
		return nil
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

	// holder is the deepest given item that holds a node, or -1. Each node is looked up once.
	holders := map[int32]int32{}
	var holder func(int32) int32
	holder = func(x int32) int32 {
		if h, ok := holders[x]; ok {
			return h
		}
		h := int32(-1)
		if _, given := place[x]; given {
			h = x
		} else if p := g.parent[x]; p >= 0 {
			h = holder(p)
		}
		holders[x] = h
		return h
	}
	got := &gathered{index: map[uint64]int32{}}
	for i := range g.edges {
		e := &g.edges[i]
		if hk&(1<<e.kind) != 0 || (hs != 0 && (hs&statusBit(g.n[e.from].status) != 0 || hs&statusBit(g.n[e.to].status) != 0)) {
			continue
		}
		a, b := holder(e.from), holder(e.to)
		if a >= 0 && b >= 0 && a != b {
			got.add(a, b, e.kind, e.flags, 1, uint32(e.flags&edgeCross)/edgeCross, int32(i))
		}
	}

	board := &lgtmv1.ArchitectureBoard{GraphId: g.id, Focus: g.card(0), Breadcrumbs: g.crumbs(0), Pages: 1}
	for _, at := range order {
		board.Cards = append(board.Cards, g.card(at))
	}
	links := make([]*bundle, 0, len(got.list))
	for i := range got.list {
		links = append(links, &got.list[i])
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
	return board
}
