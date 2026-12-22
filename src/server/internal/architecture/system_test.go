package architecture

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
)

// websiteScan is a repository that holds only a website. It sends POST /orders to a server that
// lives in another repository, so no endpoint of its own checkout answers the request.
func websiteScan(revision string) *linkv1.ArchitectureScan {
	const code = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	main := &linkv1.ArchitectureScanFile{Path: "web/src/main.tsx", Category: code, Language: "tsx", Process: "web", Lines: 30, Bytes: 900, Hash: revision + "main",
		Hints:   []string{"entry"},
		Imports: []*linkv1.ArchitectureScanImport{{Spec: "./api/orders", Line: 1, Files: []string{"web/src/api/orders.ts"}}}}
	orders := &linkv1.ArchitectureScanFile{Path: "web/src/api/orders.ts", Category: code, Language: "ts", Process: "web", Lines: 20, Bytes: 600, Hash: revision + "orders",
		Symbols: []*linkv1.ArchitectureScanSymbol{{Name: "placeOrder", Kind: "function", Line: 3, EndLine: 9, Exported: true}}}
	return &linkv1.ArchitectureScan{
		Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-" + revision,
		Processes: []*linkv1.ArchitectureScanProcess{{Id: "web", Name: "Website", Kind: "website", EntryPath: "web/src/main.tsx", Folder: "web"}},
		Files:     []*linkv1.ArchitectureScanFile{main, orders},
		RemoteCalls: []*linkv1.ArchitectureScanRemoteCall{{
			Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP, Path: "web/src/api/orders.ts", Line: 5, Symbol: "placeOrder",
			Method: "POST", Address: "${API_BASE}/orders", Match: "none", Process: "web",
		}},
	}
}

// ordersScan is a repository that holds only the server that answers POST /orders.
func ordersScan(revision string) *linkv1.ArchitectureScan {
	const code = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
	main := &linkv1.ArchitectureScanFile{Path: "server/main.go", Category: code, Language: "go", Process: "server", Lines: 40, Bytes: 1200, Hash: revision + "main",
		Hints:   []string{"entry"},
		Imports: []*linkv1.ArchitectureScanImport{{Spec: "orders/server/orders", Line: 3, Files: []string{"server/orders/handler.go"}}}}
	handler := &linkv1.ArchitectureScanFile{Path: "server/orders/handler.go", Category: code, Language: "go", Process: "server", Lines: 50, Bytes: 1500, Hash: revision + "handler",
		Symbols: []*linkv1.ArchitectureScanSymbol{{Name: "PlaceOrder", Kind: "function", Line: 12, EndLine: 40, Exported: true}}}
	return &linkv1.ArchitectureScan{
		Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-" + revision,
		Processes: []*linkv1.ArchitectureScanProcess{{Id: "server", Name: "Order server", Kind: "server", EntryPath: "server/main.go", Folder: "server"}},
		Files:     []*linkv1.ArchitectureScanFile{main, handler},
		Endpoints: []*linkv1.ArchitectureScanEndpoint{{
			Id: "http POST /orders", Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP, Method: "POST", Address: "/orders",
			Path: "server/orders/handler.go", Line: 12, Symbol: "PlaceOrder", Process: "server",
		}},
	}
}

// systemFixture runs the real graph package on one database and saves a graph for each of two
// repositories: the website in the first, and the order server in the second. A third repository
// stays without a graph.
func systemFixture(t *testing.T, db *store.Store) (f *fixture, website, orders jobRow, empty string) {
	t.Helper()
	return systemFixtureOf(t, db, websiteScan("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), ordersScan("bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"))
}

// systemFixtureOf is systemFixture with the two scans given: the first is saved for the first
// repository, and the second for the second repository.
func systemFixtureOf(t *testing.T, db *store.Store, first, second *linkv1.ArchitectureScan) (f *fixture, website, orders jobRow, empty string) {
	t.Helper()
	f = newFixtureOn(t, db)
	f.stop()
	f.real = true
	f.restart()
	f.hub.set(func(h *fakeHub) { h.next = first })
	website = f.succeed(false)
	f.hub.set(func(h *fakeHub) { h.next = second })
	started, err := f.svc.StartArchitectureAnalysis(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureAnalysisRequest{
		RepositoryId: f.other, Checkout: f.checkout(f.otherFolder),
	}))
	if err != nil {
		t.Fatal(err)
	}
	if orders = f.ended(started.Msg.GetJob().GetId()); orders.state != jobSucceeded {
		t.Fatalf("The order server's analysis ended as %v: %s", orders.state, orders.failureSentence)
	}
	empty, _ = f.addRepository("notes", f.machine, "/work/notes")
	return f, website, orders, empty
}

func (f *fixture) system(ids ...string) (*lgtmv1.ArchitectureSystem, error) {
	f.t.Helper()
	response, err := f.svc.GetArchitectureSystem(f.t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureSystemRequest{RepositoryIds: ids}))
	if err != nil {
		return nil, err
	}
	return response.Msg.GetSystem(), nil
}

// storedScan reads the bytes of the scan that a saved graph keeps.
func (f *fixture) storedScan(graphID string) []byte {
	f.t.Helper()
	var scan []byte
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT scan FROM architecture_graphs WHERE id = $1`, graphID).Scan(&scan)
	}); err != nil {
		f.t.Fatal(err)
	}
	return scan
}

func cardIDs(board *lgtmv1.ArchitectureBoard) []string {
	var ids []string
	for _, card := range board.GetCards() {
		ids = append(ids, card.GetId())
	}
	return ids
}

// checkCombinedView covers the combined view on one database: both repositories are shown with
// their own system views, the website's request meets the order server's endpoint as an inferred
// link, a repository without a graph is named as missing and is not analysed, and nothing of
// either repository changes.
func checkCombinedView(t *testing.T, db *store.Store) {
	f, website, orders, empty := systemFixture(t, db)
	before := map[string]*lgtmv1.ArchitectureBoard{}
	scans := map[string][]byte{}
	for _, graphID := range []string{website.graphID, orders.graphID} {
		board, err := f.board(graphID)
		if err != nil {
			t.Fatal(err)
		}
		before[graphID], scans[graphID] = board, f.storedScan(graphID)
	}
	// Inside its own repository the request is unanswered, and the endpoint has no caller.
	for _, link := range before[website.graphID].GetLinks() {
		for _, part := range link.GetParts() {
			if part.GetKind() == lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP {
				t.Fatalf("The website's own graph links a web request: %v", link)
			}
		}
	}

	system, err := f.system(f.repo, f.other, empty)
	if err != nil {
		t.Fatalf("The combined view was refused: %v", err)
	}
	parts := system.GetParts()
	if len(parts) != 3 || parts[0].GetRepositoryId() != f.repo || parts[0].GetName() != "shop" || parts[1].GetRepositoryId() != f.other || parts[1].GetName() != "blog" {
		t.Fatalf("The parts are not the repositories in the order of the request: %v", parts)
	}
	for i, graphID := range []string{website.graphID, orders.graphID} {
		if parts[i].GetMissing() || !proto.Equal(parts[i].GetBoard(), before[graphID]) {
			t.Fatalf("The part of %s is not the system view of its own graph:\n%v\nwant\n%v", parts[i].GetName(), parts[i].GetBoard(), before[graphID])
		}
	}
	if !parts[2].GetMissing() || parts[2].GetBoard() != nil || parts[2].GetName() != "notes" {
		t.Fatalf("A repository without a graph is not named as missing: %v", parts[2])
	}

	if len(system.GetLinks()) != 1 {
		t.Fatalf("The combined view has %d links between repositories, want 1: %v", len(system.GetLinks()), system.GetLinks())
	}
	link := system.GetLinks()[0]
	if link.GetFromRepositoryId() != f.repo || link.GetToRepositoryId() != f.other ||
		!slices.Contains(cardIDs(before[website.graphID]), link.GetFrom()) || !slices.Contains(cardIDs(before[orders.graphID]), link.GetTo()) {
		t.Fatalf("The link does not join a card of the website to a card of the order server: %v", link)
	}
	if link.GetBasis() != lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED || link.GetLabel() != "POST /orders" || link.GetConnections() != 1 ||
		link.GetKind() != lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP {
		t.Fatalf("The link is not an inferred web request POST /orders with one request: %v", link)
	}
	call := link.GetCalls()
	if len(call) != 1 || call[0].GetPath() != "web/src/api/orders.ts" || call[0].GetLine() != 5 || call[0].GetEndpoint() != "e:http POST /orders" || call[0].GetMatch() != "exact" {
		t.Fatalf("The request behind the link is not the website's: %v", call)
	}

	// The view reads only. Each repository's own graph reads as before, its stored scan is the
	// same, it has one graph and no correction, and the missing repository got no job.
	for _, graphID := range []string{website.graphID, orders.graphID} {
		board, err := f.board(graphID)
		if err != nil || !proto.Equal(board, before[graphID]) {
			t.Fatalf("The graph %s reads differently after the combined view: %v", graphID, err)
		}
		if string(f.storedScan(graphID)) != string(scans[graphID]) {
			t.Fatalf("The stored scan of %s changed.", graphID)
		}
	}
	for _, repositoryID := range []string{f.repo, f.other} {
		if f.rows("architecture_graphs", repositoryID) != 1 || f.rows("architecture_corrections", repositoryID) != 0 || f.rows("architecture_jobs", repositoryID) != 1 {
			t.Fatalf("The combined view changed the rows of %s.", repositoryID)
		}
	}
	if state := f.state(empty); state.GetJob() != nil || state.GetGraph() != nil || f.rows("architecture_jobs", empty) != 0 {
		t.Fatalf("The combined view analysed the repository without a graph: %v", state)
	}

	// The order of the request decides only the order of the parts.
	reversed, err := f.system(f.other, f.repo)
	if err != nil || len(reversed.GetLinks()) != 1 || reversed.GetLinks()[0].GetFromRepositoryId() != f.repo || reversed.GetParts()[0].GetRepositoryId() != f.other {
		t.Fatalf("The reversed view differs: %v %v", reversed, err)
	}

	// A view of one repository, a repeated repository, an unknown repository and too many are refused.
	if _, err := f.system(f.repo); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A view of one repository was not refused: %v", err)
	}
	if _, err := f.system(f.repo, f.repo); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A repeated repository was not refused: %v", err)
	}
	if _, err := f.system(f.repo, newID(t)); code(err) != connect.CodeNotFound {
		t.Fatalf("An unknown repository was not reported as not found: %v", err)
	}
	many := []string{f.repo}
	for len(many) <= maxSystemRepositories {
		many = append(many, newID(t))
	}
	if _, err := f.system(many...); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A view of %d repositories was not refused: %v", len(many), err)
	}
}

func TestCombinedViewLinksARequestOfOneRepositoryToAnEndpointOfAnother(t *testing.T) {
	t.Parallel()
	checkCombinedView(t, openSQLite(t))
}

func TestPostgresCombinedViewLinksARequestOfOneRepositoryToAnEndpointOfAnother(t *testing.T) {
	t.Parallel()
	checkCombinedView(t, migrated.NewStore(t, "architecture", fixtureMigrations()...))
}

// TestAgentsNeverCrossACombinedView proves that the consent of a repository stays with it after a
// person combined it with another: the map tools of the website's agents find nothing of the order
// server, and the order server's agents find nothing of the website.
func TestAgentsNeverCrossACombinedView(t *testing.T) {
	t.Parallel()
	f, website, orders, _ := systemFixture(t, openSQLite(t))
	f.shareMap(f.repo, true)
	f.shareMap(f.other, true)
	if _, err := f.system(f.repo, f.other); err != nil {
		t.Fatal(err)
	}
	// The items of a graph appear in an answer by their identifiers, which a request never echoes.
	ofOrders := []string{orders.graphID, "f:server/", "s:server/", "e:http POST /orders", "Order server"}
	ofWebsite := []string{website.graphID, "f:web/", "s:web/", "Website"}
	for _, c := range []struct {
		repositoryID string
		heading      string
		requests     []*linkv1.ArchitectureToolRequest
		foreign      []string
	}{
		{f.repo, website.graphID, []*linkv1.ArchitectureToolRequest{
			mapRequest(mapFind, "orders", "", ""),
			mapRequest(mapFind, "PlaceOrder", "", ""),
			mapRequest(mapShow, "", "server/orders/handler.go", ""),
			mapRequest(mapPath, "", "web/src/api/orders.ts", "server/orders/handler.go"),
		}, ofOrders},
		{f.other, orders.graphID, []*linkv1.ArchitectureToolRequest{
			mapRequest(mapFind, "orders", "", ""),
			mapRequest(mapFind, "placeOrder", "", ""),
			mapRequest(mapShow, "", "web/src/api/orders.ts", ""),
			mapRequest(mapPath, "", "server/orders/handler.go", "web/src/main.tsx"),
		}, ofWebsite},
	} {
		for _, request := range c.requests {
			text, _ := f.mapLookup(c.repositoryID, request)
			if !strings.Contains(text, c.heading) {
				t.Fatalf("A lookup of %s did not answer from its own map %s: %q", c.repositoryID, c.heading, text)
			}
			for _, foreign := range c.foreign {
				if strings.Contains(text, foreign) {
					t.Fatalf("A lookup of %s answered %q, which names %q of the other repository.", c.repositoryID, text, foreign)
				}
			}
		}
	}
}
