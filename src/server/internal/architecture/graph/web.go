package graph

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/webaddress"
)

// SystemFacts are the facts of one graph that a view of several repositories joins with the facts
// of the other graphs. Each fact carries the card of the system view that holds it.
type SystemFacts struct {
	// Requests are the web requests that no endpoint of the checkout answers.
	Requests []WebRequest
	// Endpoints are the web endpoints of the checkout.
	Endpoints []WebEndpoint
	// Calls are the remote procedure calls whose procedure no handler of the checkout answers.
	Calls []ProcedureCall
	// Handlers are the procedures that a handler of the checkout answers.
	Handlers []ProcedureHandler
}

// WebRequest is one web request of a graph that no endpoint of its own checkout answers and that
// names no outside host. Another repository may answer it.
type WebRequest struct {
	// Method and Address are as the source writes them.
	Method, Address string
	Path            string
	Line            uint32
	// Card is the card of the system view that holds the file of the request.
	Card string
	// Process is the label of the process of the file, or empty when it is shared or unknown.
	Process string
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
	// Process is the label of the process of the endpoint, or empty when it is shared or unknown.
	Process string
}

// ProcedureCall is one remote procedure call of a graph, named by its full procedure, that no
// handler of its own checkout answers. Another repository may hold the handler.
//
// The scan keeps the full name of a procedure only in two cases, and so only these become facts.
// The call reached, by an exact match, a procedure that the contract of the checkout declares and
// that no code of the checkout handles, as when a website keeps a copy of the server's Protocol
// Buffers files. Or the call is a web request that no endpoint answers, sent by hand to the path
// of a procedure. A call that the scan knows only by the name of its method is left out, because
// the name of a method alone does not say which service it belongs to.
type ProcedureCall struct {
	// Procedure is the full name, such as /shop.v1.OrderService/PlaceOrder.
	Procedure string
	// Method and Address are as the source writes them. The method is empty for a remote call.
	Method, Address string
	Path            string
	Line            uint32
	// Card is the card of the system view that holds the file of the call.
	Card string
	// Process is the label of the process of the file, or empty when it is shared or unknown.
	Process string
}

// ProcedureHandler is one remote procedure that code of the checkout handles.
type ProcedureHandler struct {
	// Procedure is the full name, such as /shop.v1.OrderService/PlaceOrder.
	Procedure string
	// Item is the identifier of the endpoint, such as `e:rpc /shop.v1.OrderService/PlaceOrder`.
	Item string
	// Card is the card of the system view that holds the endpoint.
	Card string
	// Label is the short name, such as OrderService.PlaceOrder.
	Label string
	// Process is the label of the process of the endpoint, or empty when it is shared or unknown.
	Process string
}

// SystemFacts lists the facts of the graph that a view of several repositories joins. It reads the
// built graph and changes nothing.
func (g *Graph) SystemFacts() SystemFacts {
	const (
		http = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP
		rpc  = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC
	)
	var facts SystemFacts
	answered := map[string]bool{}
	// The procedures that the contract of the checkout declares and that no code of it handles.
	declaredOnly := map[string]string{}
	for i, ep := range g.scan.GetEndpoints() {
		en := g.epNode[i]
		if en < 0 {
			continue
		}
		answered[ep.GetId()] = true
		switch ep.GetKind() {
		case http:
			route := webaddress.NewRoute(ep.GetMethod(), ep.GetAddress())
			// ASP.NET Core matches addresses without regard to case, as the client's join does.
			if fi, ok := g.pathFile[ep.GetPath()]; ok && g.scan.GetFiles()[fi].GetLanguage() == "csharp" {
				route.Fold = true
			}
			if len(route.Segments) == 0 {
				continue
			}
			facts.Endpoints = append(facts.Endpoints, WebEndpoint{Item: g.n[en].id, Card: g.n[g.topOf(en)].id, Label: g.n[en].label, Route: route, Process: g.processLabel(en)})
		case rpc:
			procedure := webaddress.ProcedurePath(ep.GetAddress())
			if procedure == "" {
				continue
			}
			if ep.GetPath() == "" {
				declaredOnly[ep.GetId()] = procedure
				continue
			}
			facts.Handlers = append(facts.Handlers, ProcedureHandler{Procedure: procedure, Item: g.n[en].id, Card: g.n[g.topOf(en)].id, Label: g.n[en].label, Process: g.processLabel(en)})
		}
	}
	for _, rc := range g.scan.GetRemoteCalls() {
		if rc.GetHost() != "" {
			continue
		}
		fi, ok := g.pathFile[rc.GetPath()]
		if !ok || g.fileNode[fi] < 0 {
			continue
		}
		card, process := g.n[g.topOf(g.fileNode[fi])].id, g.processLabel(g.fileNode[fi])
		call := ProcedureCall{Method: rc.GetMethod(), Address: rc.GetAddress(), Path: rc.GetPath(), Line: rc.GetLine(), Card: card, Process: process}
		if procedure, ok := declaredOnly[rc.GetEndpointId()]; ok {
			// The scan joined the call with a declaration of the contract. Only an exact join names
			// the procedure for certain.
			if rc.GetMatch() == webaddress.Exact {
				call.Procedure = procedure
				facts.Calls = append(facts.Calls, call)
			}
			continue
		}
		if rc.GetKind() != http || answered[rc.GetEndpointId()] {
			continue
		}
		if procedure := webaddress.ProcedurePath(rc.GetAddress()); procedure != "" {
			call.Procedure = procedure
			facts.Calls = append(facts.Calls, call)
		}
		facts.Requests = append(facts.Requests, WebRequest{Method: rc.GetMethod(), Address: rc.GetAddress(), Path: rc.GetPath(), Line: rc.GetLine(), Card: card, Process: process})
	}
	return facts
}
