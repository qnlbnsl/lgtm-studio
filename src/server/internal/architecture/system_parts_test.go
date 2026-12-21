package architecture

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// backendScan is a repository with two programs: an interface for programs, which answers
// POST /orders, and a worker, which answers GET /jobs. The handler of POST /orders lives in a
// shared folder, internal/orders, and runs in the process of the interface. POST /refunds is
// answered by shared code whose process the scan does not know.
func backendScan(revision string) *linkv1.ArchitectureScan {
	const code = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	file := func(path, process string, lines uint32, symbols ...string) *linkv1.ArchitectureScanFile {
		f := &linkv1.ArchitectureScanFile{Path: path, Category: code, Language: "go", Process: process, Lines: lines, Bytes: uint64(lines) * 30, Hash: revision + path}
		for i, name := range symbols {
			f.Symbols = append(f.Symbols, &linkv1.ArchitectureScanSymbol{Name: name, Kind: "function", Line: uint32(10 + i*10), EndLine: uint32(18 + i*10), Exported: true})
		}
		return f
	}
	apiMain := file("cmd/api/main.go", "api", 40, "main")
	apiMain.Hints = []string{"entry"}
	apiMain.Imports = []*linkv1.ArchitectureScanImport{{Spec: "backend/internal/orders", Line: 3, Files: []string{"internal/orders/handler.go"}}}
	workerMain := file("cmd/worker/main.go", "worker", 40, "main", "ListJobs")
	workerMain.Hints = []string{"entry"}
	endpoint := func(method, address, path, symbol, process string, line uint32) *linkv1.ArchitectureScanEndpoint {
		return &linkv1.ArchitectureScanEndpoint{
			Id: "http " + method + " " + address, Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP, Method: method, Address: address,
			Path: path, Line: line, Symbol: symbol, Process: process,
		}
	}
	return &linkv1.ArchitectureScan{
		Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-" + revision,
		Processes: []*linkv1.ArchitectureScanProcess{
			{Id: "api", Name: "Orders", Kind: "server", EntryPath: "cmd/api/main.go", Folder: "cmd/api"},
			{Id: "worker", Name: "Jobs", Kind: "worker", EntryPath: "cmd/worker/main.go", Folder: "cmd/worker"},
		},
		Files: []*linkv1.ArchitectureScanFile{
			apiMain, workerMain,
			file("internal/orders/handler.go", "api", 60, "PlaceOrder"),
			file("internal/orders/refunds.go", "", 30, "Refund"),
		},
		Endpoints: []*linkv1.ArchitectureScanEndpoint{
			endpoint("POST", "/orders", "internal/orders/handler.go", "PlaceOrder", "api", 10),
			endpoint("GET", "/jobs", "cmd/worker/main.go", "ListJobs", "worker", 20),
			endpoint("POST", "/refunds", "internal/orders/refunds.go", "Refund", "", 10),
		},
	}
}

// partsWebsiteScan is the website, which sends POST /orders on line 5 and POST /refunds on line 9.
func partsWebsiteScan(revision string) *linkv1.ArchitectureScan {
	scan := websiteScan(revision)
	scan.Files[1].Symbols = append(scan.Files[1].Symbols, &linkv1.ArchitectureScanSymbol{Name: "refund", Kind: "function", Line: 8, EndLine: 10, Exported: true})
	scan.RemoteCalls = append(scan.RemoteCalls, &linkv1.ArchitectureScanRemoteCall{
		Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP, Path: "web/src/api/orders.ts", Line: 9, Symbol: "refund",
		Method: "POST", Address: "${API_BASE}/refunds", Match: "none", Process: "web",
	})
	return scan
}

// cardByKind finds the one area of a kind on a system view.
func cardByKind(t *testing.T, board *lgtmv1.ArchitectureBoard, kind lgtmv1.ArchitectureAreaKind) *lgtmv1.ArchitectureCard {
	t.Helper()
	var found *lgtmv1.ArchitectureCard
	for _, card := range board.GetCards() {
		if card.GetKind() == lgtmv1.ArchitectureItemKind_ARCHITECTURE_ITEM_KIND_AREA && card.GetAreaKind() == kind {
			if found != nil {
				t.Fatalf("The system view has two areas of the kind %v: %v", kind, board.GetCards())
			}
			found = card
		}
	}
	if found == nil {
		t.Fatalf("The system view has no area of the kind %v: %v", kind, board.GetCards())
	}
	return found
}

// linkByLabel finds the one link of a combined view with a label.
func linkByLabel(t *testing.T, links []*lgtmv1.ArchitectureSystemLink, label string) *lgtmv1.ArchitectureSystemLink {
	t.Helper()
	for _, link := range links {
		if link.GetLabel() == label {
			return link
		}
	}
	t.Fatalf("The combined view has no link %s: %v", label, links)
	return nil
}

// checkDeployableParts checks the deployable parts of the website's two requests to the backend.
func checkDeployableParts(t *testing.T, links []*lgtmv1.ArchitectureSystemLink, website, backend *lgtmv1.ArchitectureBoard) {
	t.Helper()
	// The website's one area runs in the process of the website, and the default map gives it no kind.
	var web *lgtmv1.ArchitectureCard
	for _, card := range website.GetCards() {
		if isDeployable(card) {
			if web != nil {
				t.Fatalf("The website has two deployable parts: %v", website.GetCards())
			}
			web = card
		}
	}
	if web == nil || web.GetProcess() != "Website" {
		t.Fatalf("The website has no deployable part of its process: %v", website.GetCards())
	}
	api := cardByKind(t, backend, lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE)
	worker := cardByKind(t, backend, lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_WORKER)
	if api.GetId() == worker.GetId() {
		t.Fatalf("The interface and the worker share one card: %v", api)
	}
	// POST /orders is answered in the shared folder, by code of the interface's process. The link
	// keeps the shared card as its end, and names the interface as the part that answers it.
	orders := linkByLabel(t, links, "POST /orders")
	if orders.GetTo() == api.GetId() || orders.GetTo() == worker.GetId() {
		t.Fatalf("The handler's own card is a deployable part, so the test proves nothing: %v", orders)
	}
	if orders.GetFromPart() != web.GetId() || orders.GetToPart() != api.GetId() {
		t.Fatalf("POST /orders goes from part %q to part %q, want %q to %q.", orders.GetFromPart(), orders.GetToPart(), web.GetId(), api.GetId())
	}
	// POST /refunds is answered by shared code of no known process, so it names no answering part.
	refunds := linkByLabel(t, links, "POST /refunds")
	if refunds.GetFromPart() != web.GetId() || refunds.GetToPart() != "" {
		t.Fatalf("POST /refunds goes from part %q to part %q, want %q to none.", refunds.GetFromPart(), refunds.GetToPart(), web.GetId())
	}
}

// TestARequestOfOneRepositoryReachesTheDeployablePartOfAnotherThatAnswersIt covers the deployable
// parts of the ends of a link. A request reaches the interface that answers it and not the worker
// of the same repository, also when the handler lives in a shared folder. An end that names no one
// deployable part, because its process is unknown or two parts share it, names none.
func TestARequestOfOneRepositoryReachesTheDeployablePartOfAnotherThatAnswersIt(t *testing.T) {
	t.Parallel()
	website, _ := buildPart(t, "website", partsWebsiteScan("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"))
	backend, _ := buildPart(t, "backend", backendScan("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
	checkDeployableParts(t, systemLinks([]*systemPart{website, backend}), website.part.GetBoard(), backend.part.GetBoard())

	// When two deployable parts share the process of the handler, neither is named.
	api := cardByKind(t, backend.part.GetBoard(), lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE)
	worker := cardByKind(t, backend.part.GetBoard(), lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_WORKER)
	shared := &lgtmv1.ArchitectureBoard{Cards: []*lgtmv1.ArchitectureCard{
		{Id: api.GetId(), Kind: api.GetKind(), AreaKind: api.GetAreaKind(), Process: "Orders"},
		{Id: worker.GetId(), Kind: worker.GetKind(), AreaKind: worker.GetAreaKind(), Process: "Orders"},
	}}
	backend.readDeployables(shared)
	if part := linkByLabel(t, systemLinks([]*systemPart{website, backend}), "POST /orders").GetToPart(); part != "" {
		t.Fatalf("A process of two deployable parts named the part %q.", part)
	}
	// A repository without deployable parts names none.
	backend.readDeployables(&lgtmv1.ArchitectureBoard{})
	if part := linkByLabel(t, systemLinks([]*systemPart{website, backend}), "POST /orders").GetToPart(); part != "" {
		t.Fatalf("A repository without deployable parts named the part %q.", part)
	}
}

// checkCombinedDeployables runs the same view through the service on one database.
func checkCombinedDeployables(t *testing.T, db *store.Store) {
	f, website, backend, _ := systemFixtureOf(t, db, partsWebsiteScan("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), backendScan("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
	system, err := f.system(f.repo, f.other)
	if err != nil {
		t.Fatalf("The combined view was refused: %v", err)
	}
	websiteBoard, err := f.board(website.graphID)
	if err != nil {
		t.Fatal(err)
	}
	backendBoard, err := f.board(backend.graphID)
	if err != nil {
		t.Fatal(err)
	}
	checkDeployableParts(t, system.GetLinks(), websiteBoard, backendBoard)
	if f.rows("architecture_graphs", f.repo) != 1 || f.rows("architecture_graphs", f.other) != 1 {
		t.Fatal("The combined view wrote a graph.")
	}
}

func TestCombinedViewNamesTheDeployablePartsOfALink(t *testing.T) {
	t.Parallel()
	checkCombinedDeployables(t, openSQLite(t))
}

func TestPostgresCombinedViewNamesTheDeployablePartsOfALink(t *testing.T) {
	t.Parallel()
	checkCombinedDeployables(t, migrated.NewStore(t, "architecture", fixtureMigrations()...))
}
