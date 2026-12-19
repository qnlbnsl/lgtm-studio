package graph

import (
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The walkthrough of a screen follows what a person sees on it to where the work happens: the
// screen, the first request that it makes, the code that answers the request, and the data or the
// outside service where the request ends. Every step rests on a connection with its evidence, and
// a connection that the scan did not observe says so, as in any traced path.

const (
	// screenHops bounds each part of a screen's walkthrough.
	screenHops = 8
	// screenBehind bounds the items behind a screen.
	screenBehind = 40
)

// kindsOf makes the target of a route that ends with a connection of one of the kinds.
func (g *Graph) kindsOf(kinds ...uint8) func(int32) bool {
	return func(fi int32) bool {
		for _, k := range kinds {
			if g.fedges[fi].kind == k {
				return true
			}
		}
		return false
	}
}

// screenWalk returns the walkthrough of the screen drawn by an item, or nil when no connection
// leaves the screen.
func (g *Graph) screenWalk(r *router, at int32, label string) *lgtmv1.ArchitectureFlow {
	steps := []*lgtmv1.ArchitectureFlowStep{{ItemId: g.n[at].id, Label: g.n[at].label, Process: g.processLabel(at)}}
	last := at
	request := g.route(r, at, g.kindsOf(linkHTTP, linkRPC, linkMessage), true, screenHops)
	if request != nil {
		var nodes []int32
		steps, nodes = g.flowOf(at, -1, request)
		last = nodes[len(nodes)-1]
	}
	ends := false
	if end := g.route(r, last, g.kindsOf(linkStoreWrite, linkStoreRead, linkQueue, linkExternal), true, screenHops); end != nil {
		more, _ := g.flowOf(last, -1, end)
		steps = append(steps, more[1:]...)
		ends = true
	}
	if len(steps) < 2 {
		return nil
	}
	description := "What lies behind " + label + ": "
	switch {
	case request != nil && ends:
		description += "the first request that it makes, the code that answers it, and where the request ends."
	case request != nil:
		description += "the first request that it makes and the code that answers it. The scan found no data or outside service behind that code."
	default:
		description += "the data or outside service that it uses. The scan found no request that it makes."
	}
	inferred := 0
	for _, s := range steps {
		if s.GetBasis() == lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED {
			inferred++
		}
	}
	if inferred > 0 {
		description += " " + plural(inferred, "step") + " of it " + verb(inferred, "rest") + " on a stated connection that the scan did not observe."
	}
	return &lgtmv1.ArchitectureFlow{Id: "screen:" + g.n[at].id, Title: "Behind " + label, Description: description, Steps: steps, Origin: "screen"}
}

// screenBehindOf lists the items that connections from a screen reach, nearest first.
func (g *Graph) screenBehindOf(at int32) []string {
	start := g.level[at]
	seen := map[int32]bool{start: true}
	queue := []int32{start}
	var out []string
	for len(queue) > 0 && len(out) < screenBehind {
		node := queue[0]
		queue = queue[1:]
		for fi := g.fstart[node]; fi < g.fstart[node]+g.fcount[node] && len(out) < screenBehind; fi++ {
			to := g.fedges[fi].to
			if seen[to] {
				continue
			}
			seen[to] = true
			out = append(out, g.n[to].id)
			queue = append(queue, to)
		}
	}
	return out
}
