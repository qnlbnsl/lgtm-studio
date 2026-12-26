package graph

import (
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The tests draw a small shop of three processes: a website, a server and a worker. The website
// calls the server over web requests, the server writes a table and sends a message, and the
// worker handles the message. The shop also has a legacy folder, tests, generated code, a private
// file, an asset and a folder that is large enough to be grouped.

const (
	catCode    = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	catTest    = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST
	catGen     = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_GENERATED
	catDoc     = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_DOCUMENTATION
	catConfig  = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CONFIGURATION
	catAsset   = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_ASSET
	catLock    = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_LOCK
	catPrivate = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE
	catTooling = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TOOLING

	epHTTP    = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP
	epMessage = linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_MESSAGE

	revision = "0123456789abcdef0123456789abcdef01234567"
)

func scanFile(path string, category linkv1.ArchitectureFileCategory, language, process string, lines uint32) *linkv1.ArchitectureScanFile {
	return &linkv1.ArchitectureScanFile{Path: path, Category: category, Language: language, Process: process, Lines: lines, Bytes: uint64(lines) * 30, Hash: "h-" + path}
}

func scanSymbol(name, kind string, line, end uint32, exported bool, doc string) *linkv1.ArchitectureScanSymbol {
	return &linkv1.ArchitectureScanSymbol{Name: name, Kind: kind, Line: line, EndLine: end, Exported: exported, Doc: doc}
}

func scanImport(spec string, line uint32, files ...string) *linkv1.ArchitectureScanImport {
	return &linkv1.ArchitectureScanImport{Spec: spec, Line: line, Files: files}
}

func scanReference(from uint32, line uint32, file, name string) *linkv1.ArchitectureScanReference {
	return &linkv1.ArchitectureScanReference{FromSymbol: &from, Line: line, File: file, Name: name}
}

// shopScan makes the scan of the shop.
func shopScan() *linkv1.ArchitectureScan {
	scan := &linkv1.ArchitectureScan{
		Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-1",
		ScannedAt: timestamppb.New(time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)),
	}
	add := func(f *linkv1.ArchitectureScanFile) *linkv1.ArchitectureScanFile {
		scan.Files = append(scan.Files, f)
		return f
	}

	// The website.
	main := add(scanFile("web/src/main.tsx", catCode, "tsx", "web", 20))
	main.Imports = []*linkv1.ArchitectureScanImport{
		scanImport("./screens/orders", 2, "web/src/screens/orders.tsx"),
		scanImport("./screens/cart", 3, "web/src/screens/cart.tsx"),
	}
	main.Hints = []string{"entry"}
	orders := add(scanFile("web/src/screens/orders.tsx", catCode, "tsx", "web", 80))
	orders.Doc = "The screen that lists the orders and places a new one."
	orders.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("OrdersScreen", "component", 5, 60, true, "Draws the orders."), scanSymbol("formatTotal", "function", 62, 70, false, "")}
	orders.Imports = []*linkv1.ArchitectureScanImport{
		scanImport("../api/client", 1, "web/src/api/client.ts"),
		{Spec: "preact", Line: 2, External: "npm:preact"},
		{Spec: "../missing/thing", Line: 3, Unresolved: true},
	}
	orders.References = []*linkv1.ArchitectureScanReference{
		scanReference(0, 20, "web/src/api/client.ts", "placeOrder"),
		scanReference(0, 24, "web/src/api/client.ts", "listOrders"),
	}
	cart := add(scanFile("web/src/screens/cart.tsx", catCode, "tsx", "web", 40))
	cart.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("CartScreen", "component", 4, 38, true, "")}
	cart.Imports = []*linkv1.ArchitectureScanImport{scanImport("../api/client", 1, "web/src/api/client.ts")}
	cart.References = []*linkv1.ArchitectureScanReference{scanReference(0, 12, "web/src/api/client.ts", "placeOrder")}
	client := add(scanFile("web/src/api/client.ts", catCode, "typescript", "web", 50))
	client.Doc = "Calls the server of the shop."
	client.Symbols = []*linkv1.ArchitectureScanSymbol{
		scanSymbol("placeOrder", "function", 3, 10, true, "Sends a new order to the server."),
		scanSymbol("listOrders", "function", 12, 20, true, ""),
		scanSymbol("charge", "function", 36, 44, true, ""),
	}
	runnerTest := add(scanFile("web/src/api/client.test.ts", catTest, "typescript", "web", 30))
	runnerTest.Imports = []*linkv1.ArchitectureScanImport{scanImport("./client", 1, "web/src/api/client.ts")}
	add(scanFile("web/public/logo.png", catAsset, "", "", 0)).Skipped = "binary"

	// The server.
	serverMain := add(scanFile("server/cmd/main.go", catCode, "go", "server", 30))
	serverMain.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("main", "function", 10, 28, false, "Starts the server.")}
	serverMain.Imports = []*linkv1.ArchitectureScanImport{scanImport("shop/server/orders", 4, "server/orders/handler.go", "server/orders/store.go")}
	serverMain.References = []*linkv1.ArchitectureScanReference{scanReference(0, 14, "server/orders/handler.go", "PlaceOrder")}
	handler := add(scanFile("server/orders/handler.go", catCode, "go", "server", 90))
	handler.Doc = "Answers the requests about orders."
	handler.Symbols = []*linkv1.ArchitectureScanSymbol{
		scanSymbol("PlaceOrder", "function", 10, 40, true, "Stores a new order and tells the worker."),
		scanSymbol("ListOrders", "function", 42, 60, true, ""),
		scanSymbol("Health", "function", 70, 74, true, ""),
	}
	handler.Imports = []*linkv1.ArchitectureScanImport{scanImport("shop/server/legacy", 5, "server/legacy/old_orders.go")}
	handler.References = []*linkv1.ArchitectureScanReference{
		scanReference(0, 22, "server/orders/store.go", "InsertOrder"),
		scanReference(1, 50, "server/orders/store.go", "SelectOrders"),
		scanReference(0, 26, "server/legacy/old_orders.go", "OldTotal"),
	}
	store := add(scanFile("server/orders/store.go", catCode, "go", "server", 60))
	store.Symbols = []*linkv1.ArchitectureScanSymbol{
		scanSymbol("InsertOrder", "function", 8, 20, true, "Writes one order."),
		scanSymbol("SelectOrders", "function", 24, 40, true, ""),
	}
	handlerTest := add(scanFile("server/orders/handler_test.go", catTest, "go", "server", 45))
	handlerTest.Imports = []*linkv1.ArchitectureScanImport{scanImport("shop/server/orders", 3, "server/orders/handler.go")}
	legacy := add(scanFile("server/legacy/old_orders.go", catCode, "go", "server", 70))
	legacy.Hints = []string{"deprecated"}
	legacy.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("OldTotal", "function", 5, 30, true, "")}
	add(scanFile("server/gen/api.pb.go", catGen, "go", "server", 400))
	// A folder that is large enough to be grouped: 8 files directly inside and 22 in two folders.
	for i := 1; i <= 8; i++ {
		add(scanFile(fmt.Sprintf("server/catalog/item%02d.go", i), catCode, "go", "server", 25))
	}
	for i := 1; i <= 10; i++ {
		add(scanFile(fmt.Sprintf("server/catalog/prices/price%02d.go", i), catCode, "go", "server", 25))
	}
	for i := 1; i <= 12; i++ {
		add(scanFile(fmt.Sprintf("server/catalog/stock/deep/stock%02d.go", i), catCode, "go", "server", 25))
	}

	// The worker.
	worker := add(scanFile("worker/main.go", catCode, "go", "worker", 55))
	worker.Symbols = []*linkv1.ArchitectureScanSymbol{
		scanSymbol("main", "function", 5, 12, false, ""),
		scanSymbol("HandleOrderPlaced", "function", 15, 40, true, "Ships an order that was placed."),
	}

	// The rest.
	migration := add(scanFile("db/migrations/001_orders.sql", catCode, "sql", "", 24))
	migration.Hints = []string{"migration"}
	add(scanFile("docs/README.md", catDoc, "markdown", "", 40))
	add(scanFile("scripts/build.sh", catTooling, "shell", "", 12)).Hints = []string{"script"}
	add(scanFile(".env", catPrivate, "", "", 0)).Skipped = "private"
	add(scanFile("package-lock.json", catLock, "json", "", 900))
	add(scanFile("go.mod", catConfig, "", "", 8))
	add(scanFile("orphan/util.go", catCode, "go", "", 15))
	big := add(scanFile("orphan/huge.go", catCode, "go", "", 2400))
	big.Symbols = []*linkv1.ArchitectureScanSymbol{scanSymbol("Everything", "function", 1, 2400, true, "")}

	sort.Slice(scan.Files, func(i, j int) bool { return scan.Files[i].Path < scan.Files[j].Path })

	scan.Processes = []*linkv1.ArchitectureScanProcess{
		{Id: "web", Name: "shop website", Kind: "website", EntryPath: "web/src/main.tsx", EntryLine: 1, Folder: "web"},
		{Id: "server", Name: "shop server", Kind: "server", EntryPath: "server/cmd/main.go", EntryLine: 10, Folder: "server"},
		{Id: "worker", Name: "shipping worker", Kind: "worker", EntryPath: "worker/main.go", EntryLine: 5, Folder: "worker"},
	}
	scan.Packages = []*linkv1.ArchitectureScanPackage{
		{Id: "", Name: "shop", Ecosystem: "go", Manifest: "go.mod"},
		{Id: "web", Name: "@shop/web", Ecosystem: "npm", Manifest: "web/package.json"},
	}
	scan.Endpoints = []*linkv1.ArchitectureScanEndpoint{
		{Id: "http POST /orders", Kind: epHTTP, Method: "POST", Address: "/orders", Path: "server/orders/handler.go", Line: 10, Symbol: "PlaceOrder", Doc: "Places an order.", Process: "server"},
		{Id: "http GET /orders", Kind: epHTTP, Method: "GET", Address: "/orders", Path: "server/orders/handler.go", Line: 42, Symbol: "ListOrders", Process: "server"},
		{Id: "http GET /health", Kind: epHTTP, Method: "GET", Address: "/health", Path: "server/orders/handler.go", Line: 70, Symbol: "Health", Process: "server"},
		{Id: "message OrderPlaced", Kind: epMessage, Address: "OrderPlaced", Path: "worker/main.go", Line: 15, Symbol: "HandleOrderPlaced", Process: "worker"},
	}
	scan.RemoteCalls = []*linkv1.ArchitectureScanRemoteCall{
		{Kind: epHTTP, Path: "web/src/api/client.ts", Line: 5, Symbol: "placeOrder", Method: "POST", Address: "/orders", EndpointId: "http POST /orders", Match: "exact", Process: "web"},
		{Kind: epHTTP, Path: "web/src/api/client.ts", Line: 14, Symbol: "listOrders", Method: "GET", Address: "/orders", EndpointId: "http GET /orders", Match: "exact", Process: "web"},
		{Kind: epHTTP, Path: "web/src/api/client.ts", Line: 30, Method: "GET", Address: "/missing", Match: "none", Process: "web"},
		{Kind: epHTTP, Path: "web/src/api/client.ts", Line: 40, Symbol: "charge", Method: "POST", Address: "/v1/charges", Host: "pay.example.com", Match: "none", Process: "web"},
		{Kind: epMessage, Path: "server/orders/handler.go", Line: 30, Symbol: "PlaceOrder", Address: "OrderPlaced", EndpointId: "message OrderPlaced", Match: "name", Process: "server"},
	}
	scan.Stores = []*linkv1.ArchitectureScanStore{
		{Id: "table orders", Kind: "table", Name: "orders", DefinedPath: "db/migrations/001_orders.sql", DefinedLine: 1, AccessCount: 3, Accesses: []*linkv1.ArchitectureScanAccess{
			{Path: "server/orders/store.go", Line: 12, Symbol: "InsertOrder", Write: true},
			{Path: "server/orders/store.go", Line: 30, Symbol: "SelectOrders"},
			{Path: "worker/main.go", Line: 20, Symbol: "HandleOrderPlaced"},
		}},
		{Id: "table shipments", Kind: "table", Name: "shipments", DefinedPath: "db/migrations/001_orders.sql", DefinedLine: 10, AccessCount: 1, Accesses: []*linkv1.ArchitectureScanAccess{
			{Path: "worker/main.go", Line: 30, Symbol: "HandleOrderPlaced", Write: true},
		}},
	}
	scan.Externals = []*linkv1.ArchitectureScanExternal{
		{Id: "host:pay.example.com", Kind: "host", Name: "pay.example.com", UseCount: 1, Uses: []*linkv1.ArchitectureScanAccess{{Path: "web/src/api/client.ts", Line: 40, Symbol: "charge"}}},
		{Id: "npm:preact", Kind: "package", Name: "preact", UseCount: 1},
	}
	scan.EntryPoints = []*linkv1.ArchitectureScanEntryPoint{
		{Kind: "program", Path: "web/src/main.tsx", Line: 1, Label: "shop website"},
		{Kind: "server", Path: "server/cmd/main.go", Line: 10, Symbol: "main", Label: "shop server"},
		{Kind: "program", Path: "worker/main.go", Line: 5, Symbol: "main", Label: "shipping worker"},
	}
	scan.Screens = []*linkv1.ArchitectureScanScreen{
		{Path: "web/src/screens/orders.tsx", Line: 5, Symbol: "OrdersScreen", Route: "/orders", Label: "Orders"},
		{Path: "web/src/screens/cart.tsx", Line: 4, Symbol: "CartScreen", Route: "/cart", Label: "Cart"},
	}
	scan.Gaps = []*linkv1.ArchitectureScanGap{{Kind: "unsupported_language", Sentence: "The scan cannot read inside 1 shell file.", Count: 1, Paths: []string{"scripts/build.sh"}}}
	return scan
}

// shopPlan is the plan that an agent could submit for the shop. It leaves the folder `orphan`
// and the file `go.mod` to no area, and it names two things that do not exist.
func shopPlan() *lgtmv1.ArchitecturePlan {
	interfaceKind := lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE
	service := lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE
	feature := lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_FEATURE
	return &lgtmv1.ArchitecturePlan{
		Name:    "Shop",
		Summary: "A small shop: a website places orders, a server stores them, and a worker ships them.",
		Areas: []*lgtmv1.ArchitecturePlanArea{
			{Id: "docs", Label: "Written documents", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DOCUMENTATION, Summary: "The documents of the shop.", Paths: []string{"docs/**"}},
			{Id: "data", Label: "Database schema", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA, Summary: "The tables of the shop.", Paths: []string{"db"}},
			{Id: "worker", Label: "Shipping worker", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_WORKER, Summary: "Ships the orders that were placed.", Paths: []string{"worker/**"}},
			{Id: "server", Label: "Shop server", Kind: service, Summary: "Answers the website and keeps the orders.", Details: "It is one Go program.", Paths: []string{"server/**"}, Exclude: []string{"server/gen/**"}},
			{Id: "server.orders", Parent: "server", Label: "Order handling", Kind: feature, Summary: "Places and lists orders.", Paths: []string{"server/orders/**"}},
			{Id: "server.catalog", Parent: "server", Label: "Product catalog", Kind: feature, Summary: "The products and their prices.", Paths: []string{"server/catalog/**"}},
			{Id: "legacy", Label: "Old order code", Kind: feature, Status: statusLegacy, Summary: "The order code from before the rewrite.", Paths: []string{"server/legacy/**"}},
			{Id: "web", Label: "Shop website", Kind: interfaceKind, Summary: "The screens that a customer uses.", Paths: []string{"web/**"}},
			{Id: "web.screens", Parent: "web", Label: "Customer screens", Kind: interfaceKind, Summary: "The screens.", Paths: []string{"web/src/screens/*.tsx"}},
			{Id: "web.api", Parent: "web", Label: "Server runner", Kind: feature, Summary: "The calls of the server.", Paths: []string{"web/src/api/**"}},
			{Id: "tooling", Label: "Build scripts", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_TOOLING, Summary: "The scripts of the build.", Paths: []string{"scripts/**"}},
		},
		Links: []*lgtmv1.ArchitecturePlanLink{
			{From: "worker", To: "x:host:pay.example.com", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_EXTERNAL, Label: "refunds", Reason: "The worker refunds a failed shipment through a host that it reads from its settings."},
			{From: "worker", To: "nowhere/at/all.go", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_OTHER, Reason: "A link that names nothing."},
		},
		Flows: []*lgtmv1.ArchitecturePlanFlow{{
			Id: "place-order", Title: "A customer places an order", Description: "From the screen to the table.",
			Steps: []*lgtmv1.ArchitecturePlanStep{
				{Item: "web/src/screens/orders.tsx", Note: "The customer presses the button."},
				{Item: "web/src/api/client.ts#placeOrder", Note: "The website sends the order."},
				{Item: "does/not/exist.go", Note: "A step that names nothing."},
				{Item: "server/orders/handler.go", Note: "The server takes the request."},
				{Item: "table orders", Note: "The order is stored."},
				{Item: "docs", Note: "The documents describe it."},
			},
		}},
		Tour: []*lgtmv1.ArchitecturePlanStep{
			{Item: "web", Title: "Start at the website", Note: "A customer meets the shop here."},
			{Item: "server"},
			{Item: "gone"},
		},
		Descriptions: []*lgtmv1.ArchitecturePlanDescription{
			{Item: "server/orders/handler.go", Label: "Order requests", Summary: "Takes the web requests about orders."},
			{Item: "t:table orders", Label: "Orders table"},
		},
	}
}

// shopGraph builds the shop with the plan of the agent.
func shopGraph(t testing.TB, corrections ...*lgtmv1.ArchitectureCorrection) *Graph {
	t.Helper()
	g, err := Build(Input{
		ID: "graph-1", RepositoryID: "repo-1", JobID: "job-1", CreatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC),
		Scan: shopScan(), Plan: shopPlan(), AgentReviewed: true, Corrections: corrections, RunnerID: "runner-1", RunnerName: "laptop",
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	return g
}

// ids lists the identifiers of cards.
func ids(cards []*lgtmv1.ArchitectureCard) []string {
	out := make([]string, 0, len(cards))
	for _, c := range cards {
		out = append(out, c.GetId())
	}
	return out
}

// has reports whether a list holds a text.
func has(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// linkBetween finds the arrow from one card to another.
func linkBetween(links []*lgtmv1.ArchitectureLink, from, to string) *lgtmv1.ArchitectureLink {
	for _, l := range links {
		if l.GetFrom() == from && l.GetTo() == to {
			return l
		}
	}
	return nil
}

// part returns the counts of one kind inside an arrow.
func part(l *lgtmv1.ArchitectureLink, kind lgtmv1.ArchitectureLinkKind) (observed, inferred uint32) {
	for _, p := range l.GetParts() {
		if p.GetKind() == kind {
			return p.GetObserved(), p.GetInferred()
		}
	}
	return 0, 0
}

// distinctText is a name and a sentence for the item with a number, in words that few other numbers
// share, as an agent writes that read each file.
func distinctText(n int) (label, summary string) {
	does := strings.Fields("Prices Packs Ships Counts Sorts Prints Weighs Labels Books Refunds Tracks Greets Bills Stacks Audits Taxes Quotes Routes Grades Merges Holds")
	what := strings.Fields("parcels baskets invoices coupons pallets returns receipts samples vouchers gifts stamps crates orders tickets rebates carts swaps")
	who := strings.Fields("drivers clerks buyers auditors suppliers couriers cashiers managers packers students tenants farmers bakers")
	when := strings.Fields("overnight weekly twice abroad early late indoors monthly offline daily yearly")
	verb, thing, person, moment := does[n%len(does)], what[n*7%len(what)], who[n*5%len(who)], when[n*3%len(when)]
	return strings.TrimSuffix(verb, "s") + " " + thing + " " + moment, verb + " " + moment + " " + thing + " so that " + person + " find them " + when[n/11%len(when)] + "."
}
