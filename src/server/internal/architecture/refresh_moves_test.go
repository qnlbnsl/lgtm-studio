package architecture

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// movingScan is the real fixture's scan with two more files of the order service and three routes
// that the server's entry answers. Each file has the signature of what it offers. The first scan
// is the shop as described; the later ones rename, delete and add files and routes.
func movingScan(revision string, later bool) *linkv1.ArchitectureScan {
	exported := func(name string) []*linkv1.ArchitectureScanSymbol {
		return []*linkv1.ArchitectureScanSymbol{{Name: name, Kind: "function", Line: 3, EndLine: 20, Exported: true}}
	}
	extra := func(path, symbol string) *linkv1.ArchitectureScanFile {
		return &linkv1.ArchitectureScanFile{Path: path, Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: 30, Bytes: 900, Symbols: exported(symbol)}
	}
	route := func(method, address, symbol string) *linkv1.ArchitectureScanEndpoint {
		return &linkv1.ArchitectureScanEndpoint{Id: "http " + method + " " + address, Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP,
			Method: method, Address: address, Path: "server/main.go", Line: 20, Symbol: symbol, Process: "server"}
	}
	if !later {
		scan := realScan(revision, extra("server/orders/audit.go", "Record"), extra("server/orders/notify.go", "Send"))
		for _, file := range scan.GetFiles() {
			file.Signature = "offers " + file.GetPath()
		}
		scan.Endpoints = []*linkv1.ArchitectureScanEndpoint{route("POST", "/orders", "TakeOrder"), route("GET", "/health", "Probe"), route("GET", "/ready", "Probe")}
		return scan
	}
	// The audit log is gone, and two new files offer what it offered: a tie. The notifier is gone,
	// and a new mailer offers something else.
	auditA, auditB, mailer := extra("server/orders/audit_a.go", "Record"), extra("server/orders/audit_b.go", "Record"), extra("server/orders/mailer.go", "Mail")
	auditA.Signature, auditB.Signature, mailer.Signature = "offers server/orders/audit.go", "offers server/orders/audit.go", "offers server/orders/mailer.go"
	scan := realScan(revision, auditA, auditB, mailer)
	for _, file := range scan.GetFiles() {
		if file.GetSignature() == "" {
			file.Signature = "offers " + file.GetPath()
		}
		// The content of every file differs from the first scan's, and stays the same from here on.
		file.Hash = "later " + file.GetPath()
		if file.GetPath() == "server/orders/store.go" {
			// The order store is renamed with an edit inside a body: what it offers stays.
			file.Path, file.Hash = "server/orders/keeper.go", "later server/orders/keeper.go"
		}
		for _, imp := range file.GetImports() {
			for i, path := range imp.GetFiles() {
				if path == "server/orders/store.go" {
					imp.Files[i] = "server/orders/keeper.go"
				}
			}
		}
	}
	// The order intake moves to a new address under its handler. Both probes move too, and they
	// share one handler, so neither may take a description.
	scan.Endpoints = []*linkv1.ArchitectureScanEndpoint{route("POST", "/v2/orders", "TakeOrder"), route("GET", "/livez", "Probe"), route("GET", "/readyz", "Probe")}
	return scan
}

func TestARefreshKeepsDescriptionsOfRenamedFilesAndMovedRoutes(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, aRefreshKeepsDescriptionsOfRenamedFilesAndMovedRoutes)
}

// aRefreshKeepsDescriptionsOfRenamedFilesAndMovedRoutes covers ledger row 95 of the parity with
// Floorplan. A file renamed with a small edit and a route whose address changed under its handler
// keep their descriptions after a refresh, marked for a new look. A tie and a stranger take none.
// The mark outlives a refresh that prunes the old identifiers and a restart, and a new description
// of the agent clears it.
func aRefreshKeepsDescriptionsOfRenamedFilesAndMovedRoutes(t *testing.T, f *fixture) {
	const revA, revB, revC, revD = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		"cccccccccccccccccccccccccccccccccccccccc", "dddddddddddddddddddddddddddddddddddddddd"
	const keeps, intake = "Keeps every placed order for later delivery.", "Accepts a new order from a buyer's basket."
	item := func(graphID, itemID string) *lgtmv1.ArchitectureItem {
		t.Helper()
		read, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: graphID, ItemId: itemID}))
		if err != nil {
			t.Fatalf("%s did not open on graph %s: %v", itemID, graphID, err)
		}
		return read.Msg.GetItem()
	}
	agentRun := func(scan *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan, refresh bool, descriptions ...*lgtmv1.ArchitecturePlanDescription) string {
		t.Helper()
		f.hub.set(func(h *fakeHub) { h.next = scan })
		started := f.startJob(true, refresh)
		f.planning(started.GetId())
		agent := f.state(f.repo).GetAgentId()
		if result := f.submit(agent, plan); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %s", result.GetText())
		}
		f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
		if result := f.describe(agent, descriptions...).GetArchitecture(); !result.GetAccepted() || strings.Contains(result.GetText(), "refused") {
			t.Fatalf("The descriptions were refused: %s", result.GetText())
		}
		job := f.ended(started.GetId())
		if job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
			t.Fatalf("The run on %s is not complete: %v %s", scan.GetRevision()[:1], job.analysis, f.state(f.repo).GetGraph().GetIncompleteSentence())
		}
		return job.graphID
	}

	agentRun(movingScan(revA, false), realPlan(), false, append(shopDescriptions(),
		description("server/orders/audit.go", "Order audit trail", "Records who changed an order and when it happened."),
		description("server/orders/notify.go", "Buyer notices", "Tells a buyer by message that the order shipped."),
		description("e:http POST /orders", "Order intake", intake),
		description("e:http GET /health", "Liveness probe", "Tells the platform that the backend process still runs."),
		description("e:http GET /ready", "Readiness probe", "Tells the platform that the backend accepts traffic now."))...)

	// B renames and moves. The renamed store and the moved intake keep their descriptions, marked
	// for a new look; the tie, the stranger and the probes take none.
	f.hub.set(func(h *fakeHub) { h.next = movingScan(revB, true) })
	graphB := f.succeed(true).graphID
	carried := func(graphID string, outdated bool) {
		t.Helper()
		for itemID, want := range map[string]string{"server/orders/keeper.go": keeps, "e:http POST /v2/orders": intake} {
			got := item(graphID, itemID)
			if got.GetCard().GetSummary() != want || got.GetDescriptionOutdated() != outdated {
				t.Fatalf("On graph %s, %s carries %q, outdated %v; want %q, outdated %v", graphID, itemID, got.GetCard().GetSummary(),
					got.GetDescriptionOutdated(), want, outdated)
			}
		}
	}
	carried(graphB, true)
	taken := []string{keeps, intake, "Records who changed an order and when it happened.", "Tells a buyer by message that the order shipped.",
		"Tells the platform that the backend process still runs.", "Tells the platform that the backend accepts traffic now."}
	for _, itemID := range []string{"server/orders/audit_a.go", "server/orders/audit_b.go", "server/orders/mailer.go", "e:http GET /livez", "e:http GET /readyz"} {
		if got := item(graphB, itemID).GetCard().GetSummary(); slices.Contains(taken, got) {
			t.Fatalf("%s took the description %q of another item", itemID, got)
		}
	}
	info := f.state(f.repo).GetGraph()
	// Of 7 files and 3 routes, the entry, the website's two files and the server's entry count.
	if info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || info.GetDescriptionsRequired() != 10 || info.GetDescriptionsDone() != 3 {
		t.Fatalf("After the renames, the graph counts %d of %d descriptions: %v", info.GetDescriptionsDone(), info.GetDescriptionsRequired(), info)
	}

	// C refreshes again. Only B and C keep scans, so the old identifiers lose their descriptions;
	// the carried ones stay, with their mark, also after a restart.
	f.hub.set(func(h *fakeHub) { h.next = movingScan(revC, true) })
	graphC := f.succeed(true).graphID
	f.stop()
	f.restart()
	carried(graphC, true)
	carried(graphB, true)

	// D: the agent describes the carried items again, and the mark goes. Its plan names the renamed
	// store in the flow.
	plan := realPlan()
	plan.Flows[0].Steps[1].Item = "server/orders/keeper.go"
	graphD := agentRun(movingScan(revD, true), plan, true,
		description("server/orders/keeper.go", "Order keeper", keeps),
		description("e:http POST /v2/orders", "Order intake", intake),
		description("server/orders/audit_a.go", "Order audit trail", "Records who changed an order and when it happened."),
		description("server/orders/audit_b.go", "Refund audit trail", "Records who refunded an order and for what reason."),
		description("server/orders/mailer.go", "Buyer mail", "Sends the buyer a mail about every step of delivery."),
		description("e:http GET /livez", "Liveness probe", "Tells the platform that the backend process still runs."),
		description("e:http GET /readyz", "Readiness probe", "Tells the platform that the backend accepts traffic now."))
	carried(graphD, false)
}
