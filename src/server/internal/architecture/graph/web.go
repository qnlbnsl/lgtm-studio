package graph

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/webaddress"
)

// WebRequest is one web request of a graph that no endpoint of its own checkout answers and that
// names no outside host. Another repository may answer it.
type WebRequest struct {
	// Method and Address are as the source writes them.
	Method, Address string
	Path            string
	Line            uint32
	// Card is the card of the system view that holds the file of the request.
	Card string
}

// WebEndpoint is one web endpoint of a graph.
type WebEndpoint struct {
	// Item is the identifier of the endpoint, such as `e:POST /orders`.
	Item string
	// Card is the card of the system view that holds the endpoint, or the endpoint itself when it
	// belongs to no area.
	Card string
	// Label is the method and the address, such as POST /orders.
	Label string
	Route webaddress.Route
}

// WebFacts lists the web requests that the graph leaves unanswered and the web endpoints that it
// offers, for a view of several repositories. It reads the built graph and changes nothing.
func (g *Graph) WebFacts() ([]WebRequest, []WebEndpoint) {
	const http = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP
	answered := map[string]bool{}
	var endpoints []WebEndpoint
	for i, ep := range g.scan.GetEndpoints() {
		en := g.epNode[i]
		if en < 0 {
			continue
		}
		answered[ep.GetId()] = true
		if ep.GetKind() != http {
			continue
		}
		route := webaddress.NewRoute(ep.GetMethod(), ep.GetAddress())
		// ASP.NET Core matches addresses without regard to case, as the client's join does.
		if fi, ok := g.pathFile[ep.GetPath()]; ok && g.scan.GetFiles()[fi].GetLanguage() == "csharp" {
			route.Fold = true
		}
		if len(route.Segments) == 0 {
			continue
		}
		endpoints = append(endpoints, WebEndpoint{Item: g.n[en].id, Card: g.n[g.topOf(en)].id, Label: g.n[en].label, Route: route})
	}
	var requests []WebRequest
	for _, rc := range g.scan.GetRemoteCalls() {
		if rc.GetKind() != http || rc.GetHost() != "" || answered[rc.GetEndpointId()] {
			continue
		}
		fi, ok := g.pathFile[rc.GetPath()]
		if !ok || g.fileNode[fi] < 0 {
			continue
		}
		requests = append(requests, WebRequest{
			Method: rc.GetMethod(), Address: rc.GetAddress(), Path: rc.GetPath(), Line: rc.GetLine(),
			Card: g.n[g.topOf(g.fileNode[fi])].id,
		})
	}
	return requests, endpoints
}
