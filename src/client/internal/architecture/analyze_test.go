package architecture

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fixtureFacts runs the analyzer of a file of the fixture application on its content.
func fixtureFacts(t *testing.T, name string) *FileFacts {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("testdata", "shop", filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	language := LanguageOf(name)
	analyzer := AnalyzerFor(language)
	if analyzer == nil {
		t.Fatalf("no analyzer for %s", name)
	}
	facts := analyzer.Analyze(name, language, content)
	if facts == nil {
		t.Fatalf("no facts for %s", name)
	}
	return facts
}

func symbolNamed(facts *FileFacts, name string) *Symbol {
	for i := range facts.Symbols {
		if facts.Symbols[i].Name == name {
			return &facts.Symbols[i]
		}
	}
	return nil
}

func endpointAtAddress(facts *FileFacts, kind, method, address string) *Endpoint {
	for i := range facts.Endpoints {
		endpoint := &facts.Endpoints[i]
		if endpoint.Kind == kind && endpoint.Address == address && strings.EqualFold(endpoint.Method, method) {
			return endpoint
		}
	}
	return nil
}

func TestGoAnalyzerFindsSymbolsImportsAndUses(t *testing.T) {
	t.Parallel()
	facts := fixtureFacts(t, "internal/api/orders.go")
	if facts.Package != "api" {
		t.Errorf("package = %q", facts.Package)
	}
	handler := symbolNamed(facts, "createOrder")
	if handler == nil || handler.Kind != "method" || handler.Receiver != "handlers" || handler.Exported {
		t.Fatalf("createOrder = %+v", handler)
	}
	if handler.Doc != "createOrder saves a new order and tells the customer." {
		t.Errorf("doc = %q", handler.Doc)
	}
	if handler.Line == 0 || handler.EndLine <= handler.Line {
		t.Errorf("lines = %d to %d", handler.Line, handler.EndLine)
	}
	var specs []string
	for _, imp := range facts.Imports {
		specs = append(specs, imp.Spec)
	}
	for _, want := range []string{"encoding/json", "net/http", "example.com/shop/internal/store", "example.com/shop/internal/notify", "example.com/shop/internal/link"} {
		if !slices.Contains(specs, want) {
			t.Errorf("the imports %v lack %q", specs, want)
		}
	}
	// createOrder calls notify.OrderPlaced: a use of the import of notify by that name.
	found := false
	for _, use := range facts.Uses {
		if use.Name == "OrderPlaced" && use.Import >= 0 && facts.Imports[use.Import].Spec == "example.com/shop/internal/notify" {
			found = true
			if use.Symbol < 0 || facts.Symbols[use.Symbol].Name != "createOrder" {
				t.Errorf("the use of OrderPlaced is not inside createOrder: %+v", use)
			}
		}
	}
	if !found {
		t.Errorf("no use of notify.OrderPlaced in %+v", facts.Uses)
	}
}

func TestGoAnalyzerFindsWebEndpoints(t *testing.T) {
	t.Parallel()
	facts := fixtureFacts(t, "internal/api/routes.go")
	for _, want := range []struct{ method, address, symbol string }{
		{"GET", "/api/orders", "listOrders"},
		{"POST", "/api/orders", "createOrder"},
		{"GET", "/api/orders/{id}", "getOrder"},
		{"DELETE", "/api/orders/{id}", "cancelOrder"},
		{"", "/admin/reindex", "reindex"},
		{"", "/healthz", "Register"},
	} {
		endpoint := endpointAtAddress(facts, KindHTTP, want.method, want.address)
		if endpoint == nil {
			t.Errorf("no endpoint %s %s in %+v", want.method, want.address, facts.Endpoints)
			continue
		}
		if endpoint.Symbol != want.symbol {
			t.Errorf("%s %s is answered by %q, want %q", want.method, want.address, endpoint.Symbol, want.symbol)
		}
	}
}

func TestGoAnalyzerFindsAddressesOfAHandWrittenRouter(t *testing.T) {
	t.Parallel()
	source := `package api

import "net/http"

const healthPath = "/healthz"

type router struct{}

func (r *router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	p := req.URL.Path
	if p == "/mcp" {
		return
	}
	if p == healthPath {
		return
	}
	switch p {
	case "/callback/created", "/callback/installed":
		return
	}
	if req.Method == "POST" {
		return
	}
}
`
	facts := (&goAnalyzer{}).Analyze("internal/api/router.go", LangGo, []byte(source))
	for _, address := range []string{"/mcp", "/healthz", "/callback/created", "/callback/installed"} {
		if endpointAtAddress(facts, KindHTTP, "", address) == nil {
			t.Errorf("no endpoint %s in %+v", address, facts.Endpoints)
		}
	}
	if len(facts.Endpoints) != 4 {
		t.Errorf("%d endpoints, want 4: %+v", len(facts.Endpoints), facts.Endpoints)
	}
}

func TestGoAnalyzerFindsHandlersOfRemoteCalls(t *testing.T) {
	t.Parallel()
	facts := fixtureFacts(t, "internal/rpc/order_service.go")
	var place *Endpoint
	for i := range facts.Endpoints {
		if facts.Endpoints[i].Kind == KindRPC && facts.Endpoints[i].Symbol == "PlaceOrder" {
			place = &facts.Endpoints[i]
		}
	}
	if place == nil {
		t.Fatalf("no handler of PlaceOrder in %+v", facts.Endpoints)
	}
	for _, key := range []string{RPCInputKey("PlaceOrderRequest"), RPCMethodKey("PlaceOrder"), RPCServiceKey("OrderService", "PlaceOrder")} {
		if !slices.Contains(place.Keys, key) {
			t.Errorf("the handler has the keys %v, want %q among them", place.Keys, key)
		}
	}
	if place.Declared {
		t.Error("a handler is no declaration")
	}
	if place.Weight <= 0 {
		t.Error("a handler with a body has no weight")
	}
}

func TestGoAnalyzerFindsCallsToAServer(t *testing.T) {
	t.Parallel()
	facts := fixtureFacts(t, "internal/agent/report.go")
	type call struct{ kind, method, address string }
	var got []call
	for _, remote := range facts.RemoteCalls {
		got = append(got, call{remote.Kind, remote.Method, NormalAddress(remote.Address)})
	}
	for _, want := range []call{
		{KindHTTP, "DELETE", "/api/orders/:x"},
		{KindHTTP, "POST", "/api/orders"},
		{KindHTTP, "GET", "/api/missing/things"},
	} {
		if !slices.Contains(got, want) {
			t.Errorf("the calls %+v lack %+v", got, want)
		}
	}
	var remote *RemoteCall
	for i := range facts.RemoteCalls {
		if facts.RemoteCalls[i].Kind == KindRPC {
			remote = &facts.RemoteCalls[i]
		}
	}
	if remote == nil {
		t.Fatalf("no remote call in %+v", facts.RemoteCalls)
	}
	if !slices.Contains(remote.Keys, RPCInputKey("PlaceOrderRequest")) || remote.Symbol != "Restock" {
		t.Errorf("the remote call is %+v", remote)
	}
}

func TestGoAnalyzerFindsTypedMessages(t *testing.T) {
	t.Parallel()
	sent := fixtureFacts(t, "internal/link/send.go")
	var names []string
	for _, call := range sent.RemoteCalls {
		if call.Kind == KindMessage {
			names = append(names, call.Address)
			if !slices.Contains(call.Keys, MessageKey(call.Address)) {
				t.Errorf("the call %s lacks its message key: %v", call.Address, call.Keys)
			}
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"WorkerCall_Reindex", "WorkerCall_SendReceipt"}) {
		t.Errorf("the messages that send.go sends are %v", names)
	}

	handled := fixtureFacts(t, "internal/agent/agent.go")
	strong := map[string]Endpoint{}
	var weak []Endpoint
	for _, endpoint := range handled.Endpoints {
		if endpoint.Kind != KindMessage {
			continue
		}
		if endpoint.Address == "" {
			weak = append(weak, endpoint)
		} else {
			strong[endpoint.Address] = endpoint
		}
	}
	reindex, ok := strong["WorkerCall_Reindex"]
	if !ok || reindex.Symbol != "dispatch" {
		t.Fatalf("the handler of WorkerCall_Reindex is %+v, want the function dispatch (all: %+v)", reindex, strong)
	}
	if _, ok := strong["WorkerCall_SendReceipt"]; !ok {
		t.Errorf("no handler of WorkerCall_SendReceipt in %+v", strong)
	}
	if len(weak) != 1 || !slices.Contains(weak[0].Keys, MessageKey("WorkerCall_Ping")) || weak[0].Symbol != "dispatch" {
		t.Errorf("the check of GetPing is %+v, want one weak handler with the key of WorkerCall_Ping", weak)
	}
}

func TestGoAnalyzerFindsStoresExternalsAndEntries(t *testing.T) {
	t.Parallel()
	store := fixtureFacts(t, "internal/store/store.go")
	writes, reads := map[string]bool{}, map[string]bool{}
	for _, use := range store.StoreUses {
		if use.Kind != "table" {
			continue
		}
		if use.Write {
			writes[use.Name] = true
		} else {
			reads[use.Name] = true
		}
	}
	if !reads["orders"] || !reads["customers"] || !writes["orders"] || !writes["payments"] {
		t.Errorf("reads %v, writes %v", reads, writes)
	}
	if writes["customers"] {
		t.Error("store.go never writes the table customers")
	}

	notify := fixtureFacts(t, "internal/notify/notify.go")
	externals := map[string]bool{}
	for _, external := range notify.Externals {
		externals[external.Kind+":"+external.Name] = true
	}
	if !externals["host:api.mailer.dev"] || !externals["program:lpr"] {
		t.Errorf("the externals of notify.go are %v", externals)
	}
	hosted := false
	for _, call := range notify.RemoteCalls {
		if call.Kind == KindHTTP && call.Host == "api.mailer.dev" && call.Method == "POST" {
			hosted = true
		}
	}
	if !hosted {
		t.Errorf("no call to the mail host in %+v", notify.RemoteCalls)
	}

	program := fixtureFacts(t, "cmd/shopd/main.go")
	kinds := map[string]bool{}
	for _, entry := range program.Entries {
		kinds[entry.Kind] = true
	}
	if !kinds["program"] || !kinds["server"] {
		t.Errorf("the entries of main.go are %+v", program.Entries)
	}
	for _, name := range []string{"migrate", "version"} {
		if endpointAtAddress(program, KindCommand, "", name) == nil {
			t.Errorf("no command %q in %+v", name, program.Endpoints)
		}
	}
}

func TestGoAnalyzerMarksGeneratedFilesAndKeepsNoEndpointsOfThem(t *testing.T) {
	t.Parallel()
	facts := fixtureFacts(t, "gen/shopv1/shopv1connect/shop.connect.go")
	if !slices.Contains(facts.Hints, hintGenerated) {
		t.Errorf("the hints are %v", facts.Hints)
	}
	if len(facts.Endpoints) != 0 || len(facts.RemoteCalls) != 0 {
		t.Errorf("a generated file has endpoints %+v and calls %+v", facts.Endpoints, facts.RemoteCalls)
	}
	if symbolNamed(facts, "OrderServiceHandler") == nil {
		t.Error("a generated file lost its symbols")
	}
}

func TestGoAnalyzerSurvivesBrokenSource(t *testing.T) {
	t.Parallel()
	for _, source := range []string{"", "package", "package x\nfunc (", "\x00\x01\x02", "package x\nfunc f() { if { } }}}"} {
		facts := (&goAnalyzer{}).Analyze("broken.go", LangGo, []byte(source))
		if facts == nil {
			t.Errorf("no facts for %q", source)
		}
	}
}

func TestProtoAnalyzerFindsServicesAndArms(t *testing.T) {
	t.Parallel()
	facts := fixtureFacts(t, "proto/shop/v1/shop.proto")
	if facts.Package != "shop.v1" {
		t.Errorf("package = %q", facts.Package)
	}
	var specs []string
	for _, imp := range facts.Imports {
		specs = append(specs, imp.Spec)
	}
	if !slices.Equal(specs, []string{"google/protobuf/timestamp.proto", "shop/v1/money.proto"}) {
		t.Errorf("imports = %v", specs)
	}
	place := endpointAtAddress(facts, KindRPC, "", "/shop.v1.OrderService/PlaceOrder")
	if place == nil || !place.Declared {
		t.Fatalf("PlaceOrder is %+v in %+v", place, facts.Endpoints)
	}
	if place.Doc != "Place one order." {
		t.Errorf("doc = %q", place.Doc)
	}
	for _, key := range []string{RPCInputKey("PlaceOrderRequest"), RPCMethodKey("PlaceOrder"), RPCServiceKey("OrderService", "PlaceOrder"), RPCStemKey("OrderService", "PlaceOrder")} {
		if !slices.Contains(place.Keys, key) {
			t.Errorf("the keys %v lack %q", place.Keys, key)
		}
	}
	if endpointAtAddress(facts, KindRPC, "", "/shop.v1.OrderService/WatchOrders") == nil {
		t.Error("the streaming call WatchOrders is missing")
	}
	arm := endpointAtAddress(facts, KindMessage, "", "shop.v1.WorkerCall.send_receipt")
	if arm == nil || !arm.Declared {
		t.Fatalf("the arm send_receipt is %+v", arm)
	}
	if !slices.Contains(arm.Keys, MessageKey("WorkerCall_SendReceipt")) || !slices.Contains(arm.Keys, PackageKey("shop.v1")) {
		t.Errorf("the keys of the arm are %v", arm.Keys)
	}
	if arm.Doc != "Print the receipt of an order." {
		t.Errorf("doc of the arm = %q", arm.Doc)
	}
	// A field of a message outside a oneof is no address.
	if endpointAtAddress(facts, KindMessage, "", "shop.v1.WorkerCall.call_id") != nil {
		t.Error("an ordinary field became an endpoint")
	}
	for name, kind := range map[string]string{"OrderService": "service", "Order": "message", "WorkerCall": "message"} {
		if symbol := symbolNamed(facts, name); symbol == nil || symbol.Kind != kind {
			t.Errorf("the symbol %s is %+v, want the kind %s", name, symbol, kind)
		}
	}
}

func TestProtoResolverFindsTheImportedFile(t *testing.T) {
	t.Parallel()
	repo := &fakeRepository{files: map[string]string{
		"proto/shop/v1/shop.proto":  "",
		"proto/shop/v1/money.proto": "",
		"other/v1/money.proto":      "",
	}}
	analyzer := &protoAnalyzer{}
	analyzer.Prepare(repo)
	local := analyzer.Resolve(repo, "proto/shop/v1/shop.proto", Import{Spec: "shop/v1/money.proto"})
	if !slices.Equal(local.Files, []string{"proto/shop/v1/money.proto"}) {
		t.Errorf("shop/v1/money.proto leads to %+v", local)
	}
	outside := analyzer.Resolve(repo, "proto/shop/v1/shop.proto", Import{Spec: "google/protobuf/timestamp.proto"})
	if outside.External != "proto:google/protobuf" || len(outside.Files) != 0 {
		t.Errorf("the import of a well-known type leads to %+v", outside)
	}
}

func TestSQLAnalyzerFindsTablesAndWrites(t *testing.T) {
	t.Parallel()
	first := fixtureFacts(t, "internal/store/migrations/001_init.sql")
	defined := map[string]int{}
	for _, use := range first.StoreUses {
		if use.Defines {
			defined[use.Name] = use.Line
		}
	}
	if defined["customers"] != 2 || defined["orders"] != 7 || len(defined) != 2 {
		t.Errorf("001_init.sql defines %v", defined)
	}
	if symbol := symbolNamed(first, "orders"); symbol == nil || symbol.Kind != "table" {
		t.Errorf("the symbol of the table orders is %+v", symbol)
	}
	if first.Doc == "" {
		t.Error("the leading comment of the migration is lost")
	}

	second := fixtureFacts(t, "internal/store/migrations/002_add_payments.sql")
	var altered, inserted bool
	for _, use := range second.StoreUses {
		switch {
		case use.Name == "orders" && use.Write && !use.Defines:
			altered = true
		case use.Name == "customers" && use.Write && !use.Defines:
			inserted = true
		case use.Name == "customer":
			t.Error("a semicolon inside a text cut the statement, and a word of the text became a table")
		}
	}
	if !altered || !inserted {
		t.Errorf("002_add_payments.sql: %+v", second.StoreUses)
	}
}

func TestSQLTextLeavesOutSubqueriesAndProse(t *testing.T) {
	t.Parallel()
	uses := sqlUses("WITH recent AS (SELECT id FROM orders) SELECT id FROM recent JOIN customers ON true FOR UPDATE SKIP LOCKED", 1, "f")
	var names []string
	for _, use := range uses {
		names = append(names, use.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"customers", "orders"}) {
		t.Errorf("the tables are %v", names)
	}
	if got := SQLStoreUses("The update conflicts with the saved revision. SELECT nothing.", 1, "f"); len(got) != 0 {
		t.Errorf("prose with the word update names the tables %+v", got)
	}
	temporary := SQLStoreUses("CREATE TEMP TABLE IF NOT EXISTS stamped(id TEXT PRIMARY KEY)", 1, "f")
	if len(temporary) != 1 || temporary[0].Name != "stamped" || !temporary[0].Defines {
		t.Errorf("a temporary table gives %+v", temporary)
	}
}
