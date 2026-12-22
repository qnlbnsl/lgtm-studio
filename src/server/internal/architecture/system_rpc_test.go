package architecture

import (
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

const (
	rpcKind  = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_RPC
	httpKind = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP
)

// declaredProcedure is a procedure that a copy of the contract declares and that no code of the
// checkout handles.
func declaredProcedure(contract, procedure string, line uint32) *linkv1.ArchitectureScanEndpoint {
	return &linkv1.ArchitectureScanEndpoint{Id: "rpc " + procedure, Kind: rpcKind, Address: procedure, DeclaredPath: contract, DeclaredLine: line}
}

// rpcWebsiteScan is a website that keeps a copy of the order server's Protocol Buffers files. Its
// calls reach the procedures of that copy, and no code of its own checkout handles them.
//
//   - Line 5 reaches PlaceOrder by an exact match. It is the one remote call that may be linked.
//   - Line 12 reaches ListOrders only by the name of its method, which is no proof of its service.
//   - Line 15 reaches nothing in its own checkout, and its address names a method alone.
//   - Line 20 is a web request sent by hand to the full path of RefundOrder.
//   - Line 25 reaches PlaceOrder of version 2 exactly, which the order server does not handle.
func rpcWebsiteScan(revision string) *linkv1.ArchitectureScan {
	scan := websiteScan(revision)
	const code = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	const contract = "web/proto/shop/v1/orders.proto"
	scan.Files = append(scan.Files, &linkv1.ArchitectureScanFile{Path: contract, Category: code, Language: "proto", Lines: 30, Bytes: 700, Hash: revision + "proto"})
	scan.Files[1].Symbols = append(scan.Files[1].Symbols,
		&linkv1.ArchitectureScanSymbol{Name: "listOrders", Kind: "function", Line: 11, EndLine: 13, Exported: true},
		&linkv1.ArchitectureScanSymbol{Name: "cancelOrder", Kind: "function", Line: 14, EndLine: 16, Exported: true},
		&linkv1.ArchitectureScanSymbol{Name: "refundOrder", Kind: "function", Line: 19, EndLine: 21, Exported: true},
		&linkv1.ArchitectureScanSymbol{Name: "placeOrderNext", Kind: "function", Line: 24, EndLine: 26, Exported: true})
	scan.Endpoints = append(scan.Endpoints,
		declaredProcedure(contract, "/shop.v1.OrderService/PlaceOrder", 8),
		declaredProcedure(contract, "/shop.v1.OrderService/ListOrders", 9),
		declaredProcedure(contract, "/shop.v2.OrderService/PlaceOrder", 10))
	const orders = "web/src/api/orders.ts"
	scan.RemoteCalls = append(scan.RemoteCalls,
		&linkv1.ArchitectureScanRemoteCall{Kind: rpcKind, Path: orders, Line: 5, Symbol: "placeOrder", Address: "orders.placeOrder",
			EndpointId: "rpc /shop.v1.OrderService/PlaceOrder", Match: "exact", Process: "web"},
		&linkv1.ArchitectureScanRemoteCall{Kind: rpcKind, Path: orders, Line: 12, Symbol: "listOrders", Address: "client.listOrders",
			EndpointId: "rpc /shop.v1.OrderService/ListOrders", Match: "name", Process: "web"},
		&linkv1.ArchitectureScanRemoteCall{Kind: rpcKind, Path: orders, Line: 15, Symbol: "cancelOrder", Address: "client.cancelOrder", Match: "none", Process: "web"},
		&linkv1.ArchitectureScanRemoteCall{Kind: httpKind, Path: orders, Line: 20, Symbol: "refundOrder", Method: "POST",
			Address: "${API_BASE}/shop.v1.OrderService/RefundOrder", Match: "none", Process: "web"},
		&linkv1.ArchitectureScanRemoteCall{Kind: rpcKind, Path: orders, Line: 25, Symbol: "placeOrderNext", Address: "next.placeOrder",
			EndpointId: "rpc /shop.v2.OrderService/PlaceOrder", Match: "exact", Process: "web"})
	return scan
}

// rpcOrdersScan is the order server, which handles every procedure of version 1 of the contract.
func rpcOrdersScan(revision string) *linkv1.ArchitectureScan {
	scan := ordersScan(revision)
	const code = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	const contract = "proto/shop/v1/orders.proto"
	scan.Files = append(scan.Files, &linkv1.ArchitectureScanFile{Path: contract, Category: code, Language: "proto", Lines: 30, Bytes: 700, Hash: revision + "proto"})
	handler := scan.Files[1]
	for i, method := range []string{"ListOrders", "CancelOrder", "RefundOrder"} {
		handler.Symbols = append(handler.Symbols, &linkv1.ArchitectureScanSymbol{Name: method, Kind: "function", Line: uint32(42 + i*2), EndLine: uint32(43 + i*2), Exported: true})
	}
	for i, method := range []string{"PlaceOrder", "ListOrders", "CancelOrder", "RefundOrder"} {
		procedure := "/shop.v1.OrderService/" + method
		line := uint32(12)
		if i > 0 {
			line = uint32(40 + i*2)
		}
		scan.Endpoints = append(scan.Endpoints, &linkv1.ArchitectureScanEndpoint{
			Id: "rpc " + procedure, Kind: rpcKind, Address: procedure, Path: handler.GetPath(), Line: line, Symbol: method,
			DeclaredPath: contract, DeclaredLine: uint32(8 + i), Process: "server",
		})
	}
	return scan
}

// buildPart builds the graph of a scan with the real graph package, as the server does when it
// reads a saved graph, and returns the facts that a combined view joins.
func buildPart(t *testing.T, repositoryID string, scan *linkv1.ArchitectureScan) (*systemPart, *graph.Graph) {
	t.Helper()
	g, err := graph.Build(graph.Input{ID: "g-" + repositoryID, RepositoryID: repositoryID, Scan: scan})
	if err != nil {
		t.Fatal(err)
	}
	board, err := g.Board("", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	part := &systemPart{part: &lgtmv1.ArchitectureSystemPart{RepositoryId: repositoryID, Name: repositoryID, Board: board}, facts: g.SystemFacts()}
	part.readDeployables(board)
	return part, g
}

func rpcLinks(links []*lgtmv1.ArchitectureSystemLink) []*lgtmv1.ArchitectureSystemLink {
	var out []*lgtmv1.ArchitectureSystemLink
	for _, link := range links {
		if link.GetKind() == lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_RPC {
			out = append(out, link)
		}
	}
	return out
}

func procedures(link *lgtmv1.ArchitectureSystemLink) []string {
	var out []string
	for _, call := range link.GetCalls() {
		out = append(out, call.GetProcedure())
	}
	return out
}

// TestARemoteCallMeetsItsHandlerInAnotherRepositoryOnlyByItsFullProcedure covers the rule that
// joins remote procedure calls across repositories. A call is linked only when the saved graph
// names its full procedure, and exactly one other repository handles that procedure.
func TestARemoteCallMeetsItsHandlerInAnotherRepositoryOnlyByItsFullProcedure(t *testing.T) {
	t.Parallel()
	website, _ := buildPart(t, "website", rpcWebsiteScan("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	orders, ordersGraph := buildPart(t, "orders", rpcOrdersScan("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))

	links := rpcLinks(systemLinks([]*systemPart{website, orders}))
	if len(links) != 1 {
		t.Fatalf("The view has %d links of remote calls, want 1: %v", len(links), links)
	}
	link := links[0]
	handlerCard := ordersGraph.SystemFacts().Handlers[0].Card
	if link.GetFromRepositoryId() != "website" || link.GetToRepositoryId() != "orders" || link.GetTo() != handlerCard ||
		link.GetBasis() != lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED || link.GetLabel() != "OrderService.PlaceOrder" {
		t.Fatalf("The link does not join the website to the card of the order server's handler as inferred: %v", link)
	}
	// PlaceOrder of version 1 by its exact join, and RefundOrder by the path of its web request.
	if got := procedures(link); !slices.Equal(got, []string{"/shop.v1.OrderService/PlaceOrder", "/shop.v1.OrderService/RefundOrder"}) || link.GetConnections() != 2 {
		t.Fatalf("The link carries the calls %v (%d), want PlaceOrder and RefundOrder of version 1.", got, link.GetConnections())
	}
	for _, call := range link.GetCalls() {
		if call.GetMatch() != "exact" || call.GetEndpoint() != "e:rpc "+call.GetProcedure() || call.GetPath() != "web/src/api/orders.ts" {
			t.Fatalf("A call does not name the handler that it reaches: %v", call)
		}
	}
	// The web request to the path of a procedure is not also linked as a web request.
	for _, l := range systemLinks([]*systemPart{website, orders}) {
		if l.GetKind() == lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP && slices.ContainsFunc(l.GetCalls(), func(c *lgtmv1.ArchitectureSystemCall) bool { return c.GetLine() == 20 }) {
			t.Fatalf("The request to the path of RefundOrder is linked twice: %v", l)
		}
	}

	// A procedure that two other repositories handle is left unlinked.
	copied, _ := buildPart(t, "orders-copy", rpcOrdersScan("cccccccccccccccccccccccccccccccccccccccc"))
	if got := rpcLinks(systemLinks([]*systemPart{website, orders, copied})); len(got) != 0 {
		t.Fatalf("A procedure that two repositories handle was linked: %v", got)
	}

	// A website whose calls the scan knows only by the names of their methods links nothing, even
	// though the order server handles methods of those names.
	byName := rpcWebsiteScan("dddddddddddddddddddddddddddddddddddddddd")
	for _, call := range byName.GetRemoteCalls() {
		if call.GetKind() == rpcKind {
			call.Match, call.EndpointId = "none", ""
		}
	}
	byName.RemoteCalls = slices.DeleteFunc(byName.RemoteCalls, func(c *linkv1.ArchitectureScanRemoteCall) bool { return c.GetKind() == httpKind && c.GetLine() == 20 })
	named, _ := buildPart(t, "named", byName)
	if got := rpcLinks(systemLinks([]*systemPart{named, orders})); len(got) != 0 {
		t.Fatalf("A call known only by the name of its method was linked: %v", got)
	}

	// The order of the repositories decides nothing about the link.
	reversed := rpcLinks(systemLinks([]*systemPart{orders, website}))
	if len(reversed) != 1 || !proto.Equal(reversed[0], link) {
		t.Fatalf("The reversed view links differently: %v", reversed)
	}
}

// checkCombinedRemoteCall runs the remote call through the service on one database: the website
// and the order server are analysed and saved, and the combined view links the call to the
// handler, reading only.
func checkCombinedRemoteCall(t *testing.T, db *store.Store) {
	f, website, orders, _ := systemFixtureOf(t, db, rpcWebsiteScan("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), rpcOrdersScan("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
	scans := map[string][]byte{website.graphID: f.storedScan(website.graphID), orders.graphID: f.storedScan(orders.graphID)}
	system, err := f.system(f.repo, f.other)
	if err != nil {
		t.Fatal(err)
	}
	links := rpcLinks(system.GetLinks())
	if len(links) != 1 || links[0].GetFromRepositoryId() != f.repo || links[0].GetToRepositoryId() != f.other ||
		!slices.Equal(procedures(links[0]), []string{"/shop.v1.OrderService/PlaceOrder", "/shop.v1.OrderService/RefundOrder"}) ||
		!slices.Contains(cardIDs(system.GetParts()[1].GetBoard()), links[0].GetTo()) {
		t.Fatalf("The combined view does not link the website's remote calls to the order server's handler: %v", system.GetLinks())
	}
	for graphID, scan := range scans {
		if string(f.storedScan(graphID)) != string(scan) {
			t.Fatalf("The stored scan of %s changed.", graphID)
		}
	}
	for _, repositoryID := range []string{f.repo, f.other} {
		if f.rows("architecture_graphs", repositoryID) != 1 || f.rows("architecture_jobs", repositoryID) != 1 {
			t.Fatalf("The combined view changed the rows of %s.", repositoryID)
		}
	}
}

func TestCombinedViewLinksARemoteCallOfOneRepositoryToItsHandlerInAnother(t *testing.T) {
	t.Parallel()
	checkCombinedRemoteCall(t, openSQLite(t))
}

func TestPostgresCombinedViewLinksARemoteCallOfOneRepositoryToItsHandlerInAnother(t *testing.T) {
	t.Parallel()
	checkCombinedRemoteCall(t, migrated.NewStore(t, "architecture", fixtureMigrations()...))
}
