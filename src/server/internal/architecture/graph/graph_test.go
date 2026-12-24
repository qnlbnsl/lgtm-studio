package graph

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const (
	kHTTP    = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP
	kMessage = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_MESSAGE
	kImport  = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_IMPORT
	kCall    = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_CALL
	kWrite   = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_WRITE
	kRead    = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_READ
	kExtern  = lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_EXTERNAL

	observed = lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED
	inferred = lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_INFERRED
	mixed    = lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_MIXED
)

func board(t *testing.T, g *Graph, item string) *lgtmv1.ArchitectureBoard {
	t.Helper()
	b, err := g.Board(item, 0, nil, nil)
	if err != nil {
		t.Fatalf("Board(%q) failed: %v", item, err)
	}
	return b
}

func TestFilesBelongToTheDeepestAreaAndTheRestIsNotMapped(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	parentOf := func(id string) string {
		at := g.resolve(id)
		if at < 0 {
			t.Fatalf("no item %q", id)
		}
		return g.n[g.areaNodeOf(at)].id
	}
	for path, want := range map[string]string{
		"web/src/main.tsx":                 "a:web",
		"web/src/screens/orders.tsx":       "a:web.screens",
		"web/src/api/client.ts":            "a:web.api",
		"server/cmd/main.go":               "a:server",
		"server/orders/store.go":           "a:server.orders",
		"server/legacy/old_orders.go":      "a:legacy",
		"server/catalog/item01.go":         "a:server.catalog",
		"db/migrations/001_orders.sql":     "a:data",
		"server/gen/api.pb.go":             "a:~unmapped",
		"orphan/util.go":                   "a:~unmapped",
		"go.mod":                           "a:~unmapped",
		"server/catalog/prices/price01.go": "a:server.catalog",
	} {
		if got := parentOf("f:" + path); got != want {
			t.Errorf("%s is in %s, want %s", path, got, want)
		}
	}
	// An asset, a lock file and a private file are counted and never drawn.
	for _, path := range []string{"web/public/logo.png", "package-lock.json", ".env"} {
		if _, ok := g.Resolve(path); ok {
			t.Errorf("%s was drawn", path)
		}
	}
	cov := g.Info().GetCoverage()
	if cov.GetFilesTracked() != uint32(len(shopScan().GetFiles())) {
		t.Errorf("files tracked = %d", cov.GetFilesTracked())
	}
	if cov.GetFilesUnassigned() != 4 {
		t.Errorf("files unassigned = %d, want 4", cov.GetFilesUnassigned())
	}
	if cov.GetFilesMapped()+cov.GetFilesUnassigned()+3 != cov.GetFilesTracked() {
		t.Errorf("mapped %d + unassigned %d + 3 not drawn != tracked %d", cov.GetFilesMapped(), cov.GetFilesUnassigned(), cov.GetFilesTracked())
	}
	var unmapped *lgtmv1.ArchitectureGap
	for _, gap := range cov.GetGaps() {
		if gap.GetKind() == "unmapped" {
			unmapped = gap
		}
	}
	if unmapped == nil || unmapped.GetCount() != 4 || !has(unmapped.GetPaths(), "orphan/util.go") {
		t.Errorf("unmapped gap = %v", unmapped)
	}
	for _, c := range cov.GetCategories() {
		if (c.GetCategory() == "asset" || c.GetCategory() == "lock" || c.GetCategory() == "private") && c.GetMapped() {
			t.Errorf("category %s is marked as drawn", c.GetCategory())
		}
		if c.GetCategory() == "code" && !c.GetMapped() {
			t.Errorf("code is not marked as drawn")
		}
	}
}

func TestAreasNestAndLargeAreasGroupByFolder(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	server := board(t, g, "a:server")
	if got := ids(server.GetCards()); !has(got, "a:server.orders") || !has(got, "a:server.catalog") || !has(got, "f:server/cmd/main.go") {
		t.Fatalf("server cards = %v", got)
	}
	if n := len(server.GetBreadcrumbs()); n != 2 || server.GetBreadcrumbs()[0].GetId() != "sys" || server.GetBreadcrumbs()[1].GetId() != "a:server" {
		t.Errorf("server breadcrumbs = %v", server.GetBreadcrumbs())
	}
	// The catalog has 30 files, which is more than a board should hold, so it shows folders.
	catalog := board(t, g, "a:server.catalog")
	got := ids(catalog.GetCards())
	if !has(got, "d:server/catalog/prices") || !has(got, "d:server/catalog/stock/deep") || !has(got, "f:server/catalog/item01.go") {
		t.Fatalf("catalog cards = %v", got)
	}
	if len(got) != 10 {
		t.Errorf("catalog has %d cards, want 8 files and 2 folders", len(got))
	}
	if catalog.GetFocus().GetFiles() != 30 {
		t.Errorf("catalog files = %d", catalog.GetFocus().GetFiles())
	}
	prices := board(t, g, "d:server/catalog/prices")
	if len(prices.GetCards()) != 10 || prices.GetCards()[0].GetKind() != kindFile {
		t.Errorf("prices cards = %v", ids(prices.GetCards()))
	}
	if n := len(prices.GetBreadcrumbs()); n != 4 {
		t.Errorf("prices breadcrumbs = %v", prices.GetBreadcrumbs())
	}
	// A file opens into its definitions and its endpoints.
	handler := board(t, g, "f:server/orders/handler.go")
	got = ids(handler.GetCards())
	if !has(got, "s:server/orders/handler.go#PlaceOrder") || !has(got, "e:http POST /orders") {
		t.Fatalf("handler cards = %v", got)
	}
	if handler.GetCards()[0].GetKind() != kindEndpoint {
		t.Errorf("the first card of a file is %s, want an endpoint", handler.GetCards()[0].GetId())
	}
	// Status comes from the scan and from the plan, and goes down.
	for id, want := range map[string]lgtmv1.ArchitectureStatus{
		"a:legacy": statusLegacy, "f:server/legacy/old_orders.go": statusLegacy, "s:server/legacy/old_orders.go#OldTotal": statusLegacy,
		"f:server/orders/handler_test.go": statusTest, "f:server/gen/api.pb.go": statusGenerated, "a:docs": statusDocumentation,
		"f:docs/README.md": statusDocumentation, "a:tooling": statusTooling, "f:server/orders/handler.go": statusShipped,
		"e:http POST /orders": statusShipped,
	} {
		item, err := g.Item(id)
		if err != nil {
			t.Fatalf("Item(%q): %v", id, err)
		}
		if item.GetCard().GetStatus() != want {
			t.Errorf("status of %s = %v, want %v", id, item.GetCard().GetStatus(), want)
		}
	}
}

func TestLinksGatherConnectionsWithTheirBasisAndProcessCrossing(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	sys := board(t, g, "")
	if sys.GetFocus().GetId() != "sys" || sys.GetFocus().GetLabel() != "Shop" {
		t.Fatalf("focus = %v", sys.GetFocus())
	}
	web := linkBetween(sys.GetLinks(), "a:web", "a:server")
	if web == nil {
		t.Fatalf("no link from the website to the server: %v", sys.GetLinks())
	}
	if o, i := part(web, kHTTP); o != 2 || i != 0 {
		t.Errorf("website to server: %d observed and %d inferred web requests, want 2 and 0", o, i)
	}
	if web.GetBasis() != observed || !web.GetCrossesProcess() || web.GetConnections() != 2 {
		t.Errorf("website to server link = %v", web)
	}
	msg := linkBetween(sys.GetLinks(), "a:server", "a:worker")
	if msg == nil || !msg.GetCrossesProcess() {
		t.Fatalf("server to worker link = %v", msg)
	}
	if o, _ := part(msg, kMessage); o != 1 {
		t.Errorf("server to worker messages = %d", o)
	}
	if msg.GetLabel() != "OrderPlaced" {
		t.Errorf("label of a single connection = %q, want the address", msg.GetLabel())
	}
	// Imports and uses of definitions inside one process do not cross.
	old := linkBetween(sys.GetLinks(), "a:server", "a:legacy")
	if old == nil || old.GetCrossesProcess() {
		t.Fatalf("server to legacy link = %v", old)
	}
	if o, _ := part(old, kImport); o != 1 {
		t.Errorf("server to legacy imports = %d", o)
	}
	if o, _ := part(old, kCall); o != 1 {
		t.Errorf("server to legacy calls = %d", o)
	}
	// Stores and externals are outside the system board, on the side of what is used.
	if !has(ids(sys.GetUses()), "t:table orders") || !has(ids(sys.GetUses()), "x:host:pay.example.com") {
		t.Fatalf("uses = %v", ids(sys.GetUses()))
	}
	if has(ids(sys.GetCards()), "t:table orders") {
		t.Errorf("a store is a card inside the system")
	}
	table := linkBetween(sys.GetLinks(), "a:server", "t:table orders")
	if table == nil {
		t.Fatalf("no link from the server to the table")
	}
	if w, _ := part(table, kWrite); w != 1 {
		t.Errorf("writes = %d", w)
	}
	if r, _ := part(table, kRead); r != 1 {
		t.Errorf("reads = %d", r)
	}
	// The plan states a link that the scan did not find.
	stated := linkBetween(sys.GetLinks(), "a:worker", "x:host:pay.example.com")
	if stated == nil || stated.GetBasis() != inferred {
		t.Fatalf("stated link = %v", stated)
	}
	if _, i := part(stated, kExtern); i != 1 {
		t.Errorf("stated link parts = %v", stated.GetParts())
	}
	// The website uses the host too, and the scan saw it.
	seen := linkBetween(sys.GetLinks(), "a:web", "x:host:pay.example.com")
	if seen == nil || seen.GetBasis() != observed {
		t.Fatalf("observed external link = %v", seen)
	}
	counts := g.Info().GetCounts()
	if counts.GetInferredConnections() != 1 || counts.GetProcessConnections() != 3 {
		t.Errorf("inferred = %d, between processes = %d", counts.GetInferredConnections(), counts.GetProcessConnections())
	}

	// A person adds a link where the scan already has one: the arrow is mixed.
	g = shopGraph(t, &lgtmv1.ArchitectureCorrection{Id: "c1", Kind: correctAddLink, ItemId: "a:web", ToItemId: "a:server", LinkKind: kHTTP, Text: "The website also polls the server."})
	web = linkBetween(board(t, g, "").GetLinks(), "a:web", "a:server")
	if web.GetBasis() != mixed || web.GetConnections() != 3 {
		t.Errorf("mixed link = %v", web)
	}
	if o, i := part(web, kHTTP); o != 2 || i != 1 {
		t.Errorf("mixed parts = %d observed, %d inferred", o, i)
	}
}

func TestBoardShowsTheSurroundingsAtTheLevelOfSiblings(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	orders := board(t, g, "a:server.orders")
	// The website is far away, so it is drawn as the whole area and not as single files.
	if got := ids(orders.GetUsedBy()); !has(got, "a:web") || !has(got, "f:server/cmd/main.go") {
		t.Errorf("used by = %v", got)
	}
	if got := ids(orders.GetUses()); !has(got, "t:table orders") || !has(got, "a:worker") || !has(got, "a:legacy") {
		t.Errorf("uses = %v", got)
	}
	in := linkBetween(orders.GetLinks(), "a:web", "f:server/orders/handler.go")
	if in == nil || !in.GetCrossesProcess() {
		t.Fatalf("link into the handler = %v", orders.GetLinks())
	}
	if linkBetween(orders.GetLinks(), "f:server/orders/handler.go", "f:server/orders/store.go") == nil {
		t.Errorf("no link between two cards of the board")
	}
	// Inside the website, the runner is a sibling area of the screens.
	screens := board(t, g, "a:web.screens")
	if got := ids(screens.GetUses()); !has(got, "a:web.api") || !has(got, "x:npm:preact") {
		t.Errorf("screens use %v", got)
	}
	if got := ids(screens.GetUsedBy()); !has(got, "f:web/src/main.tsx") {
		t.Errorf("screens are used by %v", got)
	}
	// A file board draws the connections of its definitions, and those of the file itself.
	client := board(t, g, "f:web/src/api/client.ts")
	if l := linkBetween(client.GetLinks(), "s:web/src/api/client.ts#placeOrder", "a:server"); l == nil || !l.GetCrossesProcess() {
		t.Errorf("no link from placeOrder to the server: %v", client.GetLinks())
	}
	if l := linkBetween(client.GetLinks(), "a:web.screens", "s:web/src/api/client.ts#placeOrder"); l == nil || l.GetConnections() != 2 {
		t.Errorf("link from the screens to placeOrder = %v", l)
	}
	if l := linkBetween(client.GetLinks(), "f:web/src/api/client.test.ts", "f:web/src/api/client.ts"); l == nil {
		t.Errorf("the import of the whole file is not drawn at the focus: %v", client.GetLinks())
	}
	// A store shows the files that use it.
	table := board(t, g, "t:table orders")
	if got := ids(table.GetUsedBy()); !has(got, "f:server/orders/store.go") || !has(got, "f:worker/main.go") {
		t.Errorf("table is used by %v", got)
	}
	if _, err := g.Board("f:nothing.go", 0, nil, nil); !errors.Is(err, ErrNoItem) {
		t.Errorf("unknown item gives %v", err)
	}
}

// crowdScan makes a scan with one folder of many files, each used by its own file elsewhere.
func crowdScan(inside, users int) *linkv1.ArchitectureScan {
	scan := &linkv1.ArchitectureScan{Version: 1, Revision: revision}
	for i := 0; i < inside; i++ {
		scan.Files = append(scan.Files, scanFile(fmt.Sprintf("big/file%03d.go", i), catCode, "go", "", 10))
	}
	for i := 0; i < users; i++ {
		f := scanFile(fmt.Sprintf("users/u%02d/main.go", i), catCode, "go", "", 10)
		f.Imports = []*linkv1.ArchitectureScanImport{scanImport("big", 1, "big/file000.go")}
		for j := 0; j <= i; j++ {
			f.Imports = append(f.Imports, scanImport("big", uint32(2+j), fmt.Sprintf("big/file%03d.go", 1+j%3)))
		}
		scan.Files = append(scan.Files, f)
	}
	return scan
}

func TestBoardPagesAndLimits(t *testing.T) {
	t.Parallel()
	plan := &lgtmv1.ArchitecturePlan{Name: "Crowd", Summary: "Many files.", Areas: []*lgtmv1.ArchitecturePlanArea{{Id: "big", Label: "Big folder", Summary: "Big.", Paths: []string{"big"}}}}
	for i := 0; i < 20; i++ {
		plan.Areas = append(plan.Areas, &lgtmv1.ArchitecturePlanArea{Id: fmt.Sprintf("u%02d", i), Label: fmt.Sprintf("User %d", i), Summary: "A user.", Paths: []string{fmt.Sprintf("users/u%02d/**", i)}})
	}
	g, err := Build(Input{ID: "g", Scan: crowdScan(120, 20), Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for page := uint32(0); page < 3; page++ {
		b, err := g.Board("a:big", page, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if b.GetPages() != 3 || b.GetPage() != page {
			t.Fatalf("page %d of %d", b.GetPage(), b.GetPages())
		}
		want := MaxBoardCards
		if page == 2 {
			want = 120 - 2*MaxBoardCards
		}
		if len(b.GetCards()) != want || int(b.GetMoreCards()) != 120-want {
			t.Errorf("page %d: %d cards, %d more", page, len(b.GetCards()), b.GetMoreCards())
		}
		for _, c := range b.GetCards() {
			if seen[c.GetId()] {
				t.Errorf("%s is on two pages", c.GetId())
			}
			seen[c.GetId()] = true
		}
		if page == 0 {
			// 20 areas use the folder, and a board shows the 12 with the most connections.
			if len(b.GetUsedBy()) != MaxOutsideCards || b.GetMoreUsedBy() != 20-MaxOutsideCards {
				t.Errorf("used by: %d shown, %d more", len(b.GetUsedBy()), b.GetMoreUsedBy())
			}
			if b.GetUsedBy()[0].GetId() != "a:u19" {
				t.Errorf("the strongest user is %s, want a:u19", b.GetUsedBy()[0].GetId())
			}
			// The files that are used most come first, because none is an entry. The second
			// file is imported 77 times, and the first one 20 times.
			if b.GetCards()[0].GetId() != "f:big/file001.go" {
				t.Errorf("first card = %s", b.GetCards()[0].GetId())
			}
		}
		if page == 2 && len(b.GetUsedBy()) != 0 {
			t.Errorf("page 2 shows users of cards that are on other pages: %v", ids(b.GetUsedBy()))
		}
	}
	if len(seen) != 120 {
		t.Errorf("the pages hold %d cards, want 120", len(seen))
	}
	// A page past the end is the last page.
	if b, _ := g.Board("a:big", 9, nil, nil); b.GetPage() != 2 {
		t.Errorf("page 9 became page %d", b.GetPage())
	}
	// The order of a page is the same on every call.
	a, _ := g.Board("a:big", 1, nil, nil)
	b, _ := g.Board("a:big", 1, nil, nil)
	if !proto.Equal(a, b) {
		t.Errorf("two reads of one page differ")
	}
}

func TestHiddenKindsAndStatuses(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	all := board(t, g, "")
	if !has(ids(all.GetCards()), "a:legacy") || !has(ids(all.GetCards()), "a:docs") {
		t.Fatalf("cards = %v", ids(all.GetCards()))
	}
	b, err := g.Board("", 0, []lgtmv1.ArchitectureLinkKind{kHTTP, kMessage}, []lgtmv1.ArchitectureStatus{statusLegacy, statusDocumentation})
	if err != nil {
		t.Fatal(err)
	}
	if has(ids(b.GetCards()), "a:legacy") || has(ids(b.GetCards()), "a:docs") {
		t.Errorf("hidden statuses are drawn: %v", ids(b.GetCards()))
	}
	if linkBetween(b.GetLinks(), "a:web", "a:server") != nil || linkBetween(b.GetLinks(), "a:server", "a:worker") != nil {
		t.Errorf("links of hidden kinds are drawn")
	}
	if linkBetween(b.GetLinks(), "a:server", "a:legacy") != nil {
		t.Errorf("a link to a hidden card is drawn")
	}
	if linkBetween(b.GetLinks(), "a:server", "t:table orders") == nil {
		t.Errorf("a link of a kind that is not hidden is gone")
	}
	// Hiding tests removes the connections that only tests make.
	api := board(t, g, "a:web.api")
	if linkBetween(api.GetLinks(), "f:web/src/api/client.test.ts", "f:web/src/api/client.ts") == nil {
		t.Fatalf("the test does not import the runner: %v", api.GetLinks())
	}
	noTests, _ := g.Board("a:web.api", 0, nil, []lgtmv1.ArchitectureStatus{statusTest})
	if has(ids(noTests.GetCards()), "f:web/src/api/client.test.ts") || len(noTests.GetCards()) != 1 {
		t.Errorf("cards without tests = %v", ids(noTests.GetCards()))
	}
}

func TestEntryPointsComeFirst(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	got := ids(board(t, g, "").GetCards())
	want := []string{"a:web", "a:server", "a:worker", "a:data"}
	for i, id := range want {
		if got[i] != id {
			t.Fatalf("system cards = %v, want them to start with %v", got, want)
		}
	}
	if got[len(got)-1] != "a:~unmapped" {
		t.Errorf("the last card is %s, want the area of unmapped files", got[len(got)-1])
	}
	for _, c := range board(t, g, "").GetCards() {
		entry := c.GetId() == "a:web" || c.GetId() == "a:server" || c.GetId() == "a:worker"
		if c.GetEntryPoint() != entry {
			t.Errorf("entry point of %s = %v", c.GetId(), c.GetEntryPoint())
		}
	}
	// Inside the website, the screens come before the runner, and the program file before both
	// would be wrong: a screen is where a person enters.
	web := ids(board(t, g, "a:web").GetCards())
	if web[0] != "a:web.screens" || web[1] != "f:web/src/main.tsx" || web[2] != "a:web.api" {
		t.Errorf("website cards = %v", web)
	}
	// Inside the server, the file that starts the process comes first.
	server := ids(board(t, g, "a:server").GetCards())
	if server[0] != "f:server/cmd/main.go" {
		t.Errorf("server cards = %v", server)
	}
	if c := board(t, g, "a:server").GetCards()[0]; !c.GetEntryPoint() || c.GetProcess() != "shop server" {
		t.Errorf("entry card = %v", c)
	}
}

func TestItemDetailsAndEvidence(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	item, err := g.Item("server/orders/handler.go")
	if err != nil {
		t.Fatal(err)
	}
	card := item.GetCard()
	if card.GetId() != "f:server/orders/handler.go" || card.GetLabel() != "Order requests" || card.GetSummary() != "Takes the web requests about orders." {
		t.Errorf("card = %v", card)
	}
	if item.GetDescribedBy() != "agent" || card.GetLanguage() != "go" || card.GetLines() != 90 || card.GetProcess() != "shop server" {
		t.Errorf("described by %q, card %v", item.GetDescribedBy(), card)
	}
	if !strings.Contains(item.GetDetails(), "go file") || !strings.Contains(item.GetDetails(), "3 addresses") {
		t.Errorf("details = %q", item.GetDetails())
	}
	if n := len(item.GetBreadcrumbs()); n != 4 || item.GetBreadcrumbs()[n-1].GetId() != card.GetId() || item.GetBreadcrumbs()[1].GetId() != "a:server" {
		t.Errorf("breadcrumbs = %v", item.GetBreadcrumbs())
	}
	if len(item.GetEvidence()) == 0 || item.GetEvidence()[0].GetPath() != "server/orders/handler.go" || item.GetEvidence()[0].GetRevision() != revision {
		t.Errorf("evidence = %v", item.GetEvidence())
	}
	if len(item.GetEndpoints()) != 3 || len(item.GetSymbols()) != 3 {
		t.Errorf("%d endpoints and %d symbols", len(item.GetEndpoints()), len(item.GetSymbols()))
	}
	if item.GetOpenPath() != "server/orders/handler.go" || item.GetOpenLine() != 0 {
		t.Errorf("open at %s:%d", item.GetOpenPath(), item.GetOpenLine())
	}
	if !has(item.GetFlowIds(), "place-order") {
		t.Errorf("flows = %v", item.GetFlowIds())
	}
	var users, used []string
	for _, n := range item.GetUsedBy() {
		users = append(users, n.GetCard().GetId())
		if n.GetCard().GetId() == "a:web" && (!n.GetCrossesProcess() || n.GetBasis() != observed) {
			t.Errorf("neighbour website = %v", n)
		}
	}
	for _, n := range item.GetUses() {
		used = append(used, n.GetCard().GetId())
	}
	if !has(users, "a:web") || !has(users, "f:server/orders/handler_test.go") || int(item.GetUsedByTotal()) != len(users) {
		t.Errorf("used by %v, total %d", users, item.GetUsedByTotal())
	}
	if !has(used, "f:server/orders/store.go") || !has(used, "a:worker") || !has(used, "a:legacy") || int(item.GetUsesTotal()) != len(used) {
		t.Errorf("uses %v, total %d", used, item.GetUsesTotal())
	}
	found := false
	for _, f := range item.GetFindings() {
		if f.GetKind() == "legacy_import" {
			found = true
		}
	}
	if !found {
		t.Errorf("findings of the handler = %v", item.GetFindings())
	}

	symbol, err := g.Item("s:server/orders/handler.go#PlaceOrder")
	if err != nil {
		t.Fatal(err)
	}
	if ev := symbol.GetEvidence(); len(ev) != 1 || ev[0].GetLine() != 10 || ev[0].GetEndLine() != 40 {
		t.Errorf("symbol evidence = %v", ev)
	}
	if symbol.GetOpenPath() != "server/orders/handler.go" || symbol.GetOpenLine() != 10 || symbol.GetCard().GetDetailKind() != "function" {
		t.Errorf("symbol = %v", symbol)
	}
	if len(symbol.GetUsedBy()) != 1 || symbol.GetUsedBy()[0].GetCard().GetId() != "s:server/cmd/main.go#main" {
		t.Errorf("symbol is used by %v", symbol.GetUsedBy())
	}

	endpoint, err := g.Item("POST /orders")
	if err != nil {
		t.Fatal(err)
	}
	if c := endpoint.GetCard(); c.GetMethod() != "POST" || c.GetAddress() != "/orders" || c.GetDetailKind() != "http" || !c.GetEntryPoint() || c.GetLine() != 10 {
		t.Errorf("endpoint card = %v", c)
	}
	if len(endpoint.GetUsedBy()) != 1 || endpoint.GetUsedBy()[0].GetCard().GetId() != "f:web/src/api/client.ts" || !endpoint.GetUsedBy()[0].GetCrossesProcess() {
		t.Errorf("endpoint is used by %v", endpoint.GetUsedBy())
	}

	table, err := g.Item("orders")
	if err != nil {
		t.Fatal(err)
	}
	if table.GetCard().GetId() != "t:table orders" || table.GetCard().GetLabel() != "Orders table" || table.GetCard().GetDetailKind() != "table" {
		t.Errorf("table card = %v", table.GetCard())
	}
	if table.GetOpenPath() != "db/migrations/001_orders.sql" || table.GetOpenLine() != 1 || len(table.GetEvidence()) != 4 {
		t.Errorf("table opens at %s:%d with %d pieces of evidence", table.GetOpenPath(), table.GetOpenLine(), len(table.GetEvidence()))
	}

	area, err := g.Item("server")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(area.GetDetails(), "It is one Go program.") || len(area.GetEndpoints()) != 3 || area.GetCard().GetChildren() != 3 {
		t.Errorf("area = %v", area)
	}
	if _, err := g.Item("nothing"); !errors.Is(err, ErrNoItem) {
		t.Errorf("unknown item gives %v", err)
	}
}

func TestConnectionListsEveryConnectionWithEvidenceAtBothEnds(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	got, err := g.Connection("a:web", "a:server", 0)
	if err != nil {
		t.Fatal(err)
	}
	if got.GetTotal() != 2 || len(got.GetConnections()) != 2 || got.GetFrom().GetId() != "a:web" || got.GetTo().GetId() != "a:server" {
		t.Fatalf("connections = %v", got)
	}
	var post *lgtmv1.ArchitectureConnection
	for _, c := range got.GetConnections() {
		if c.GetTo().GetId() == "e:http POST /orders" {
			post = c
		}
	}
	if post == nil {
		t.Fatalf("no connection to POST /orders")
	}
	if post.GetFrom().GetId() != "s:web/src/api/client.ts#placeOrder" || post.GetKind() != kHTTP || post.GetBasis() != observed || !post.GetCrossesProcess() {
		t.Errorf("connection = %v", post)
	}
	ev := post.GetEvidence()
	if len(ev) != 2 || ev[0].GetPath() != "web/src/api/client.ts" || ev[0].GetLine() != 5 || ev[1].GetPath() != "server/orders/handler.go" || ev[1].GetLine() != 10 {
		t.Errorf("evidence = %v", ev)
	}
	if ev[0].GetRevision() != revision || !strings.Contains(ev[1].GetNote(), "PlaceOrder") {
		t.Errorf("evidence notes = %v", ev)
	}
	// A use of a definition points at the line of the use and at the definition.
	uses, _ := g.Connection("f:server/orders/handler.go", "f:server/orders/store.go", 0)
	if uses.GetTotal() != 2 {
		t.Fatalf("handler to store = %v", uses)
	}
	first := uses.GetConnections()[0]
	if first.GetKind() != kCall || first.GetLabel() != "InsertOrder" || first.GetEvidence()[0].GetLine() != 22 || first.GetEvidence()[1].GetLine() != 8 || first.GetEvidence()[1].GetEndLine() != 20 {
		t.Errorf("use = %v", first)
	}
	// An inferred connection names who stated it and why, and has no evidence.
	stated, _ := g.Connection("a:worker", "x:host:pay.example.com", 0)
	if stated.GetTotal() != 1 {
		t.Fatalf("stated = %v", stated)
	}
	c := stated.GetConnections()[0]
	if c.GetBasis() != inferred || c.GetStatedBy() != "agent" || !strings.Contains(c.GetReason(), "refunds") || len(c.GetEvidence()) != 0 || c.GetLabel() != "refunds" {
		t.Errorf("stated connection = %v", c)
	}
	// Pages hold 50 connections.
	crowd, _ := Build(Input{ID: "g", Scan: crowdScan(4, 20)})
	all, err := crowd.Connection("users", "big", 0)
	if err != nil {
		t.Fatal(err)
	}
	if all.GetTotal() != 230 || len(all.GetConnections()) != 50 {
		t.Errorf("total %d, page of %d", all.GetTotal(), len(all.GetConnections()))
	}
	last, _ := crowd.Connection("users", "big", 4)
	if len(last.GetConnections()) != 30 {
		t.Errorf("last page holds %d", len(last.GetConnections()))
	}
	if _, err := g.Connection("a:web", "nothing", 0); !errors.Is(err, ErrNoItem) {
		t.Errorf("unknown end gives %v", err)
	}
}

func TestSearchRanksExactThenPrefixThenWordThenSubstring(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	first := func(query string, kinds ...lgtmv1.ArchitectureItemKind) string {
		t.Helper()
		got := g.Search(query, kinds)
		if len(got.GetHits()) == 0 {
			t.Fatalf("search %q found nothing", query)
		}
		return got.GetHits()[0].GetCard().GetId()
	}
	if got := first("PlaceOrder"); got != "s:server/orders/handler.go#PlaceOrder" {
		t.Errorf("exact name: %s", got)
	}
	// A whole name wins over the start of a name, which wins over a part.
	order := g.Search("orders", nil)
	pos := map[string]int{}
	for i, h := range order.GetHits() {
		pos[h.GetCard().GetId()] = i + 1
	}
	if pos["f:web/src/screens/orders.tsx"] == 0 || pos["t:table orders"] == 0 || pos["e:http POST /orders"] == 0 {
		t.Fatalf("search orders = %v", pos)
	}
	if pos["t:table orders"] > pos["f:web/src/screens/orders.tsx"] || pos["f:web/src/screens/orders.tsx"] > pos["f:server/legacy/old_orders.go"] {
		t.Errorf("ranking = %v", pos)
	}
	if got := first("/orders"); got != "e:http POST /orders" && got != "e:http GET /orders" {
		t.Errorf("address: %s", got)
	}
	if got := first("server/orders/store.go"); got != "f:server/orders/store.go" {
		t.Errorf("path: %s", got)
	}
	if got := first("pay.example"); got != "x:host:pay.example.com" {
		t.Errorf("external: %s", got)
	}
	if got := first("customer uses"); got != "a:web" {
		t.Errorf("description: %s", got)
	}
	if got := first("order", kindStore); got != "t:table orders" {
		t.Errorf("kinds filter: %s", got)
	}
	hit := g.Search("store.go", nil).GetHits()[0]
	if hit.GetBoardId() != "a:server.orders" || len(hit.GetBreadcrumbs()) != 4 {
		t.Errorf("hit = %v", hit)
	}
	if got := g.Search("zzzz-nothing", nil); got.GetTotal() != 0 || len(got.GetHits()) != 0 {
		t.Errorf("nothing = %v", got)
	}
	// A search never returns more than MaxHits, and says how many matched.
	many := g.Search("go", nil)
	if len(many.GetHits()) != MaxHits || many.GetTotal() <= MaxHits {
		t.Errorf("%d hits of %d", len(many.GetHits()), many.GetTotal())
	}
}

func TestPathCrossesTheProcessBoundaryFromScreenToTable(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	flow := g.Path("web/src/screens/orders.tsx", "table orders")
	if flow == nil {
		t.Fatal("no path from the screen to the table")
	}
	var got []string
	for _, s := range flow.GetSteps() {
		got = append(got, s.GetItemId())
	}
	want := []string{"f:web/src/screens/orders.tsx", "f:web/src/api/client.ts", "f:server/orders/handler.go", "f:server/orders/store.go", "t:table orders"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Fatalf("path = %v, want %v", got, want)
	}
	if flow.GetOrigin() != "traced" || flow.GetTitle() == "" || !strings.Contains(flow.GetDescription(), "observed every step") {
		t.Errorf("flow = %v", flow)
	}
	steps := flow.GetSteps()
	if steps[0].GetBasis() != lgtmv1.ArchitectureBasis_ARCHITECTURE_BASIS_UNSPECIFIED || steps[0].GetProcess() != "shop website" {
		t.Errorf("first step = %v", steps[0])
	}
	remote := steps[2]
	if remote.GetLinkKind() != kHTTP || remote.GetBasis() != observed || !remote.GetCrossesProcess() || remote.GetProcess() != "shop server" || remote.GetLabel() != "Order requests" {
		t.Errorf("remote step = %v", remote)
	}
	if ev := remote.GetEvidence(); len(ev) != 2 || ev[0].GetPath() != "web/src/api/client.ts" || ev[1].GetPath() != "server/orders/handler.go" || ev[1].GetLine() == 0 {
		t.Errorf("remote evidence = %v", ev)
	}
	if steps[1].GetCrossesProcess() || steps[3].GetCrossesProcess() {
		t.Errorf("steps inside one process cross: %v", steps)
	}
	if last := steps[4]; last.GetBasis() != observed || (last.GetLinkKind() != kWrite && last.GetLinkKind() != kRead) || len(last.GetEvidence()) == 0 {
		t.Errorf("last step = %v", last)
	}
	// The ends are lifted to the items that the caller named.
	lifted := g.Path("a:web.screens", "a:worker")
	if lifted == nil {
		t.Fatal("no path from the screens to the worker")
	}
	if first, last := lifted.GetSteps()[0], lifted.GetSteps()[len(lifted.GetSteps())-1]; first.GetItemId() != "a:web.screens" || last.GetItemId() != "a:worker" || last.GetLinkKind() != kMessage {
		t.Errorf("lifted path = %v", lifted.GetSteps())
	}
	// No connection leads from the table to the screen, so the path is given the other way.
	back := g.Path("table orders", "web/src/screens/orders.tsx")
	if back == nil || back.GetSteps()[0].GetItemId() != "f:web/src/screens/orders.tsx" || !strings.Contains(back.GetDescription(), "other way") {
		t.Errorf("backward path = %v", back)
	}
	// An observed path is preferred over a stated link.
	g2, _ := Build(Input{Scan: shopScan(), Plan: shopPlan(), Corrections: []*lgtmv1.ArchitectureCorrection{
		{Id: "c", Kind: correctAddLink, ItemId: "f:web/src/screens/orders.tsx", ToItemId: "t:table orders", Text: "A shortcut that does not exist."},
	}})
	if f := g2.Path("web/src/screens/orders.tsx", "table orders"); f == nil || len(f.GetSteps()) != 5 {
		t.Errorf("the stated shortcut was preferred: %v", f)
	}
	// A stated link is used when nothing else joins the two.
	if f := g.Path("a:worker", "x:host:pay.example.com"); f == nil || f.GetSteps()[1].GetBasis() != inferred || !strings.Contains(f.GetDescription(), "stated") {
		t.Errorf("stated path = %v", f)
	}
	if f := g.Path("a:docs", "a:worker"); f != nil {
		t.Errorf("a path joins the documents and the worker: %v", f)
	}
	if f := g.Path("a:web", "nothing"); f != nil {
		t.Errorf("a path to nothing: %v", f)
	}
}

func TestSummaryChecksFlowsTourAndReportsWhatIsBroken(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	sum := g.Summary()
	if len(sum.GetFlows()) != 1 {
		t.Fatalf("flows = %v", sum.GetFlows())
	}
	flow := sum.GetFlows()[0]
	if flow.GetId() != "place-order" || flow.GetOrigin() != "agent" || len(flow.GetSteps()) != 5 {
		t.Fatalf("flow = %v", flow)
	}
	steps := flow.GetSteps()
	if steps[0].GetItemId() != "f:web/src/screens/orders.tsx" || steps[0].GetBasis() != 0 || steps[0].GetNote() != "The customer presses the button." {
		t.Errorf("step 1 = %v", steps[0])
	}
	if steps[1].GetItemId() != "s:web/src/api/client.ts#placeOrder" || steps[1].GetBasis() != observed || steps[1].GetLinkKind() != kCall {
		t.Errorf("step 2 = %v", steps[1])
	}
	// The broken step is dropped, and the step after it is joined to the step before it.
	if steps[2].GetItemId() != "f:server/orders/handler.go" || steps[2].GetBasis() != observed || steps[2].GetLinkKind() != kHTTP || !steps[2].GetCrossesProcess() || len(steps[2].GetEvidence()) != 2 {
		t.Errorf("step 3 = %v", steps[2])
	}
	// The handler reaches the table through the store file: a short observed route.
	if steps[3].GetItemId() != "t:table orders" || steps[3].GetBasis() != observed || len(steps[3].GetEvidence()) < 2 || steps[3].GetLabel() != "Orders table" {
		t.Errorf("step 4 = %v", steps[3])
	}
	// Nothing in the scan joins the table and the documents: the agent stated the step.
	if steps[4].GetItemId() != "a:docs" || steps[4].GetBasis() != inferred || len(steps[4].GetEvidence()) != 0 {
		t.Errorf("step 5 = %v", steps[4])
	}
	if len(sum.GetTour()) != 2 || sum.GetTour()[0].GetItemId() != "a:web" || sum.GetTour()[0].GetTitle() != "Start at the website" || sum.GetTour()[1].GetTitle() != "Shop server" {
		t.Errorf("tour = %v", sum.GetTour())
	}
	var invalid *lgtmv1.ArchitectureGap
	kinds := map[string]uint32{}
	for _, gap := range sum.GetInfo().GetCoverage().GetGaps() {
		kinds[gap.GetKind()] = gap.GetCount()
		if gap.GetKind() == "invalid_reference" {
			invalid = gap
		}
	}
	if invalid == nil || invalid.GetCount() != 3 {
		t.Fatalf("invalid references = %v", invalid)
	}
	joined := strings.Join(invalid.GetPaths(), "\n")
	for _, want := range []string{"links[1].to: nowhere/at/all.go", "flows[0].steps[2].item: does/not/exist.go", "tour[2].item: gone"} {
		if !strings.Contains(joined, want) {
			t.Errorf("invalid references miss %q: %s", want, joined)
		}
	}
	if kinds["unresolved_import"] != 1 || kinds["unresolved_call"] != 1 || kinds["unsupported_language"] != 1 || kinds["unmapped"] != 4 {
		t.Errorf("gaps = %v", kinds)
	}
	if len(sum.GetEntryPoints()) != 3 || sum.GetEntryPoints()[1].GetItemId() != "s:server/cmd/main.go#main" || sum.GetEntryPoints()[1].GetKind() != "server" {
		t.Errorf("entry points = %v", sum.GetEntryPoints())
	}
	if len(sum.GetScreens()) != 2 || sum.GetScreens()[0].GetItemId() != "f:web/src/screens/orders.tsx" || sum.GetScreens()[0].GetRoute() != "/orders" {
		t.Errorf("screens = %v", sum.GetScreens())
	}
	if len(sum.GetProcesses()) != 3 || sum.GetProcesses()[1].GetLabel() != "shop server" || sum.GetProcesses()[1].GetEntryPath() != "server/cmd/main.go" {
		t.Errorf("processes = %v", sum.GetProcesses())
	}
	info := sum.GetInfo()
	if info.GetId() != "graph-1" || info.GetRepositoryId() != "repo-1" || info.GetJobId() != "job-1" || info.GetRevision() != revision || info.GetBranch() != "main" ||
		!info.GetAgentReviewed() || info.GetTitle() != "Shop" || info.GetRootId() != "sys" || info.GetRunnerName() != "laptop" || info.GetCreatedAt() == nil {
		t.Errorf("info = %v", info)
	}
	c := info.GetCounts()
	if c.GetAreas() != 12 || c.GetEndpoints() != 4 || c.GetStores() != 2 || c.GetExternals() != 2 || c.GetScreens() != 2 || c.GetFlows() != 1 || c.GetSymbols() != 16 || int(c.GetFindings()) != len(sum.GetFindings()) {
		t.Errorf("counts = %v", c)
	}
	// The caller may change what it gets without changing the graph.
	sum.Info.Title = "changed"
	if g.Info().GetTitle() != "Shop" {
		t.Errorf("a change of the summary reached the graph")
	}
}

func TestFindingsArePlainAndCarryEvidence(t *testing.T) {
	t.Parallel()
	scan := shopScan()
	// Make the worker import the server and the server import the worker: a circle of two areas.
	for _, f := range scan.GetFiles() {
		switch f.GetPath() {
		case "worker/main.go":
			f.Imports = append(f.Imports, scanImport("shop/server/orders", 3, "server/orders/store.go"))
		case "server/orders/store.go":
			f.Imports = append(f.Imports, scanImport("shop/worker", 4, "worker/main.go"))
		case "server/orders/handler.go":
			f.Imports = append(f.Imports, scanImport("shop/server/orders_test", 6, "server/orders/handler_test.go"))
		}
	}
	// Six more files of code that no area claims: more than a tenth of the code is unmapped.
	for i := 0; i < 6; i++ {
		scan.Files = append(scan.Files, scanFile(fmt.Sprintf("orphan/x%d.go", i), catCode, "go", "", 10))
	}
	g, err := Build(Input{Scan: scan, Plan: shopPlan(), AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	byKind := map[string]*lgtmv1.ArchitectureFinding{}
	for _, f := range g.Summary().GetFindings() {
		if byKind[f.GetKind()] == nil {
			byKind[f.GetKind()] = f
		}
		if f.GetId() == "" || f.GetTitle() == "" || f.GetDetail() == "" || f.GetSeverity() < 1 || f.GetSeverity() > 3 {
			t.Errorf("finding without its parts: %v", f)
		}
	}
	for _, kind := range []string{"cycle", "legacy_import", "test_imported_by_product", "unresolved_import", "unanswered_call", "uncalled_endpoint", "large_file", "private_file", "unmapped_share"} {
		if byKind[kind] == nil {
			t.Errorf("no finding of the kind %s", kind)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	// What was checked: each check says how much it read and how many findings it raised.
	found := map[string]uint32{}
	for _, f := range g.Summary().GetFindings() {
		found[f.GetKind()]++
	}
	codeFiles, internalImports := uint32(0), uint32(0)
	for _, f := range scan.GetFiles() {
		if f.GetCategory() == catCode {
			codeFiles++
		}
		for _, imp := range f.GetImports() {
			if imp.GetExternal() == "" {
				internalImports++
			}
		}
	}
	checks := map[string]*lgtmv1.ArchitectureHealthCheck{}
	for _, c := range g.Summary().GetChecks() {
		checks[c.GetKind()] = c
		if c.GetFound() != found[c.GetKind()] || c.GetUnit() == "" {
			t.Errorf("the check %s raised %d findings and says %d: %v", c.GetKind(), found[c.GetKind()], c.GetFound(), c)
		}
	}
	if len(checks) != 10 || checks["unused_file"] == nil {
		t.Fatalf("checks = %v", g.Summary().GetChecks())
	}
	if c := checks["large_file"]; c.GetUnit() != "files" || c.GetChecked() != codeFiles {
		t.Errorf("the large-file check read %v, want %d files of code", c, codeFiles)
	}
	if c := checks["private_file"]; c.GetChecked() != uint32(len(scan.GetFiles())) {
		t.Errorf("the private-file check read %v, want every file", c)
	}
	if c := checks["unresolved_import"]; c.GetUnit() != "imports" || c.GetChecked() == 0 || c.GetChecked() > internalImports {
		t.Errorf("the import check read %v of %d imports", c, internalImports)
	}
	if c := checks["uncalled_endpoint"]; c.GetUnit() != "endpoints" || c.GetChecked() == 0 {
		t.Errorf("the endpoint check read %v", c)
	}
	if c := checks["cycle"]; c.GetUnit() != "connections" || c.GetChecked() == 0 {
		t.Errorf("the cycle check read %v", c)
	}
	cycle := byKind["cycle"]
	if !has(cycle.GetItemIds(), "a:server") || !has(cycle.GetItemIds(), "a:worker") || len(cycle.GetEvidence()) != 2 || !strings.Contains(cycle.GetTitle(), "depend on each other") {
		t.Errorf("cycle = %v", cycle)
	}
	old := byKind["legacy_import"]
	if !has(old.GetItemIds(), "a:legacy") || !has(old.GetItemIds(), "f:server/orders/handler.go") || old.GetEvidence()[0].GetPath() != "server/orders/handler.go" || old.GetEvidence()[0].GetLine() == 0 {
		t.Errorf("legacy import = %v", old)
	}
	if call := byKind["unanswered_call"]; !strings.Contains(call.GetTitle(), "GET /missing") || call.GetEvidence()[0].GetLine() != 30 {
		t.Errorf("unanswered call = %v", call)
	}
	if quiet := byKind["uncalled_endpoint"]; !has(quiet.GetItemIds(), "e:http GET /health") || has(quiet.GetItemIds(), "e:http POST /orders") {
		t.Errorf("uncalled endpoint = %v", quiet)
	}
	if large := byKind["large_file"]; !has(large.GetItemIds(), "f:orphan/huge.go") {
		t.Errorf("large file = %v", large)
	}
	private := byKind["private_file"]
	if private.GetSeverity() != 3 || private.GetEvidence()[0].GetPath() != ".env" {
		t.Errorf("private file = %v", private)
	}
	// The cards count the findings that name them or something inside them.
	b, _ := g.Board("", 0, nil, nil)
	// The worker imports a file from the folder of the server. That code then runs inside the
	// worker, so the import does not cross a process boundary. The message does.
	if l := linkBetween(b.GetLinks(), "a:worker", "a:server"); l == nil || l.GetCrossesProcess() {
		t.Errorf("an import between the folders of two processes = %v", l)
	}
	if l := linkBetween(b.GetLinks(), "a:server", "a:worker"); l == nil || !l.GetCrossesProcess() {
		t.Errorf("a message and an import between two processes = %v", l)
	}
	for _, c := range b.GetCards() {
		if c.GetId() == "a:server" && c.GetFindings() < 3 {
			t.Errorf("the server card counts %d findings", c.GetFindings())
		}
		if c.GetId() == "a:docs" && c.GetFindings() != 0 {
			t.Errorf("the documents card counts %d findings", c.GetFindings())
		}
	}
}

func TestRecentChangesAgainstThePreviousScan(t *testing.T) {
	t.Parallel()
	previous := shopScan()
	scan := shopScan()
	var kept []*linkv1.ArchitectureScanFile
	for _, f := range scan.GetFiles() {
		switch f.GetPath() {
		case "server/orders/store.go":
			f.Hash = "h-changed"
		case "docs/README.md":
			continue
		case "orphan/util.go":
			f.Path = "orphan/moved.go"
		}
		kept = append(kept, f)
	}
	scan.Files = append(kept, scanFile("worker/retry.go", catCode, "go", "worker", 10))
	scan.Dirty, scan.DirtyPaths = true, []string{"web/src/main.tsx", "server/orders/store.go"}
	g, err := Build(Input{Scan: scan, Plan: shopPlan(), Previous: previous})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*lgtmv1.ArchitectureChange{}
	for _, c := range g.Summary().GetRecentChanges() {
		got[c.GetPath()] = c
	}
	for path, want := range map[string][3]string{
		"server/orders/store.go": {"changed", "f:server/orders/store.go", "a:server.orders"},
		"docs/README.md":         {"deleted", "", "a:docs"},
		"orphan/moved.go":        {"renamed", "f:orphan/moved.go", "a:~unmapped"},
		"worker/retry.go":        {"added", "f:worker/retry.go", "a:worker"},
		"web/src/main.tsx":       {"uncommitted", "f:web/src/main.tsx", "a:web"},
	} {
		c := got[path]
		if c == nil || c.GetChange() != want[0] || c.GetItemId() != want[1] || c.GetAreaId() != want[2] {
			t.Errorf("change of %s = %v, want %v", path, c, want)
		}
	}
	if len(got) != 5 {
		t.Errorf("changes = %v", got)
	}
	b, _ := g.Board("", 0, nil, nil)
	for _, c := range b.GetCards() {
		want := map[string]uint32{"a:server": 1, "a:worker": 1, "a:web": 1, "a:~unmapped": 1}[c.GetId()]
		if c.GetChanged() != want {
			t.Errorf("changed on %s = %d, want %d", c.GetId(), c.GetChanged(), want)
		}
	}
	if info := g.Info(); !info.GetDirty() || info.GetDirtyFiles() != 2 {
		t.Errorf("info = %v", info)
	}
}

func TestCorrectionsAreAppliedOnEveryBuild(t *testing.T) {
	t.Parallel()
	at := func(minute int) *timestamppb.Timestamp {
		return timestamppb.New(time.Date(2026, 12, 15, 12, minute, 0, 0, time.UTC))
	}
	corrections := []*lgtmv1.ArchitectureCorrection{
		{Id: "rename", Kind: correctRename, ItemId: "a:worker", Text: "Shipping", CreatedAt: at(1)},
		{Id: "describe", Kind: correctDescribe, ItemId: "f:worker/main.go", Text: "Ships what was ordered.", CreatedAt: at(2)},
		{Id: "move-file", Kind: correctMove, ItemId: "f:orphan/util.go", ToItemId: "a:server.orders", CreatedAt: at(3)},
		{Id: "move-area", Kind: correctMove, ItemId: "a:legacy", ToItemId: "a:server", CreatedAt: at(4)},
		{Id: "move-folder", Kind: correctMove, ItemId: "d:server/catalog/prices", ToItemId: "a:data", CreatedAt: at(5)},
		{Id: "status", Kind: correctStatus, ItemId: "a:worker", Status: statusExperiment, CreatedAt: at(6)},
		{Id: "add", Kind: correctAddLink, ItemId: "a:worker", ToItemId: "a:data", LinkKind: kRead, Text: "The worker reads the schema at start.", CreatedAt: at(7)},
		{Id: "hide", Kind: correctHideLink, ItemId: "a:server", ToItemId: "a:legacy", CreatedAt: at(8)},
		{Id: "note", Kind: correctNote, ItemId: "t:table orders", Text: "This table moves to another database next year.", CreatedAt: at(9)},
		{Id: "stale", Kind: correctRename, ItemId: "f:gone/file.go", Text: "Gone", CreatedAt: at(10)},
		{Id: "stale-link", Kind: correctAddLink, ItemId: "a:worker", ToItemId: "a:gone", CreatedAt: at(11)},
	}
	g := shopGraph(t, corrections...)
	sum := g.Summary()
	applied := map[string]bool{}
	for _, c := range sum.GetCorrections() {
		applied[c.GetId()] = c.GetApplied()
	}
	if len(applied) != len(corrections) {
		t.Fatalf("the summary lists %d corrections, want %d", len(applied), len(corrections))
	}
	for _, c := range corrections {
		want := c.GetId() != "stale" && c.GetId() != "stale-link"
		if applied[c.GetId()] != want {
			t.Errorf("applied of %s = %v, want %v", c.GetId(), applied[c.GetId()], want)
		}
	}
	if g.Info().GetCorrections() != 9 {
		t.Errorf("the info counts %d applied corrections", g.Info().GetCorrections())
	}
	worker, _ := g.Item("a:worker")
	if c := worker.GetCard(); c.GetLabel() != "Shipping" || !c.GetCorrected() || c.GetStatus() != statusExperiment || worker.GetDescribedBy() != "person" {
		t.Errorf("worker = %v, described by %s", c, worker.GetDescribedBy())
	}
	if len(worker.GetCorrections()) != 4 {
		t.Errorf("the worker lists %d corrections", len(worker.GetCorrections()))
	}
	file, _ := g.Item("f:worker/main.go")
	if c := file.GetCard(); c.GetSummary() != "Ships what was ordered." || c.GetStatus() != statusExperiment || !c.GetCorrected() {
		t.Errorf("worker file = %v", c)
	}
	if moved, _ := g.Item("f:orphan/util.go"); moved.GetBreadcrumbs()[2].GetId() != "a:server.orders" || !moved.GetCard().GetCorrected() {
		t.Errorf("moved file = %v", moved.GetBreadcrumbs())
	}
	if legacy, _ := g.Item("a:legacy"); legacy.GetBreadcrumbs()[1].GetId() != "a:server" || len(legacy.GetBreadcrumbs()) != 3 {
		t.Errorf("moved area = %v", legacy.GetBreadcrumbs())
	}
	if price, _ := g.Item("f:server/catalog/prices/price01.go"); price.GetBreadcrumbs()[1].GetId() != "a:data" {
		t.Errorf("file of the moved folder = %v", price.GetBreadcrumbs())
	}
	sys := board(t, g, "")
	added := linkBetween(sys.GetLinks(), "a:worker", "a:data")
	if added == nil || added.GetBasis() != inferred {
		t.Fatalf("added link = %v", added)
	}
	conn, _ := g.Connection("a:worker", "a:data", 0)
	if c := conn.GetConnections()[0]; c.GetStatedBy() != "person" || c.GetReason() != "The worker reads the schema at start." {
		t.Errorf("added connection = %v", c)
	}
	if hidden, _ := g.Connection("a:server", "a:legacy", 0); hidden.GetTotal() != 0 {
		t.Errorf("hidden connections = %d", hidden.GetTotal())
	}
	if table, _ := g.Item("t:table orders"); len(table.GetNotes()) != 1 || !strings.Contains(table.GetNotes()[0], "another database") || table.GetCard().GetCorrected() {
		t.Errorf("table notes = %v", table.GetNotes())
	}
	// A move that would nest areas more than three levels deep is refused.
	deep := shopGraph(t, &lgtmv1.ArchitectureCorrection{Id: "deep", Kind: correctMove, ItemId: "a:server", ToItemId: "a:web.screens"})
	if deep.Summary().GetCorrections()[0].GetApplied() {
		t.Errorf("a move below three levels was applied")
	}
	// A later correction of the same item wins, whatever the order of the list.
	twice := shopGraph(t,
		&lgtmv1.ArchitectureCorrection{Id: "b", Kind: correctRename, ItemId: "a:web", Text: "Second", CreatedAt: at(2)},
		&lgtmv1.ArchitectureCorrection{Id: "a", Kind: correctRename, ItemId: "a:web", Text: "First", CreatedAt: at(1)},
	)
	if web, _ := twice.Item("a:web"); web.GetCard().GetLabel() != "Second" {
		t.Errorf("label = %q", web.GetCard().GetLabel())
	}
}

func TestResolveAcceptsEveryFormThatAnAgentWrites(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	for reference, want := range map[string]string{
		"sys":                                 "sys",
		"a:server.orders":                     "a:server.orders",
		"server.orders":                       "a:server.orders",
		"Shop server":                         "a:server",
		"server/orders/handler.go":            "f:server/orders/handler.go",
		"./server/orders/handler.go":          "f:server/orders/handler.go",
		"`server/orders/handler.go`":          "f:server/orders/handler.go",
		"f:server/orders/handler.go":          "f:server/orders/handler.go",
		"server/orders/handler.go:12":         "s:server/orders/handler.go#PlaceOrder",
		"server/orders/handler.go:65":         "f:server/orders/handler.go",
		"server/orders/handler.go:42-60":      "s:server/orders/handler.go#ListOrders",
		"server/orders/handler.go#ListOrders": "s:server/orders/handler.go#ListOrders",
		"s:server/orders/handler.go#Health":   "s:server/orders/handler.go#Health",
		"POST /orders":                        "e:http POST /orders",
		"post /orders":                        "e:http POST /orders",
		"http GET /health":                    "e:http GET /health",
		"OrderPlaced":                         "e:message OrderPlaced",
		"orders":                              "t:table orders",
		"table shipments":                     "t:table shipments",
		"t:table orders":                      "t:table orders",
		"npm:preact":                          "x:npm:preact",
		"pay.example.com":                     "x:host:pay.example.com",
		"server/catalog/prices":               "d:server/catalog/prices",
		"server/catalog/prices/":              "d:server/catalog/prices",
		"server/catalog":                      "a:server.catalog",
		"web/src/screens":                     "a:web.screens",
		"server/catalog/stock":                "d:server/catalog/stock/deep",
		"web":                                 "a:web",
	} {
		got, ok := g.Resolve(reference)
		if !ok || got != want {
			t.Errorf("Resolve(%q) = %q, %v, want %q", reference, got, ok, want)
		}
	}
	for _, reference := range []string{"", "  ", "nothing/here.go", "a:gone", ".env", "web/public/logo.png", "DELETE /orders"} {
		if got, ok := g.Resolve(reference); ok {
			t.Errorf("Resolve(%q) = %q, want nothing", reference, got)
		}
	}
}

func TestSourceAllowedOnlyForFilesThatMayBeRead(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	for path, want := range map[string]bool{
		"server/orders/handler.go": true, "docs/README.md": true, "go.mod": true, "package-lock.json": true, "server/gen/api.pb.go": true,
		".env": false, "web/public/logo.png": false, "not/tracked.go": false, "": false, "../outside": false, "server/orders": false,
	} {
		if got := g.SourceAllowed(path); got != want {
			t.Errorf("SourceAllowed(%q) = %v, want %v", path, got, want)
		}
	}
	// A file that the scan skipped as binary is not read, whatever its category.
	scan := shopScan()
	scan.Files = append(scan.Files, &linkv1.ArchitectureScanFile{Path: "tools/blob.go", Category: catCode, Skipped: "binary"})
	g2, _ := Build(Input{Scan: scan})
	if g2.SourceAllowed("tools/blob.go") {
		t.Errorf("a binary file may be read")
	}
}

func TestAnswerKeepsTheItemsThatExist(t *testing.T) {
	t.Parallel()
	g := shopGraph(t)
	draft := &linkv1.ArchitectureAnswerDraft{Text: "The order goes from the screen to the table.", Items: []*lgtmv1.ArchitectureAnswerItem{
		{ItemId: "web/src/screens/orders.tsx", Note: "It starts here."},
		{ItemId: "POST /orders", Note: " The request. "},
		{ItemId: "server/orders/nothing.go", Note: "A file that does not exist."},
		{ItemId: "orders"},
		{ItemId: "web/src/screens/orders.tsx", Note: "Again."},
		{ItemId: "a:gone"},
	}}
	items, unknown := g.Answer(draft)
	if len(items) != 3 || items[0].GetItemId() != "f:web/src/screens/orders.tsx" || items[1].GetItemId() != "e:http POST /orders" || items[1].GetNote() != "The request." || items[2].GetItemId() != "t:table orders" {
		t.Errorf("items = %v", items)
	}
	if len(unknown) != 2 || unknown[0] != "server/orders/nothing.go" || unknown[1] != "a:gone" {
		t.Errorf("unknown = %v", unknown)
	}
	// The steps of a walkthrough may come back to an item.
	draft.Walkthrough = true
	if items, _ := g.Answer(draft); len(items) != 4 {
		t.Errorf("walkthrough items = %v", items)
	}
	// An answer shows at most 24 items.
	long := &linkv1.ArchitectureAnswerDraft{Walkthrough: true}
	for i := 0; i < 40; i++ {
		long.Items = append(long.Items, &lgtmv1.ArchitectureAnswerItem{ItemId: "a:web"})
	}
	if items, _ := g.Answer(long); len(items) != 24 {
		t.Errorf("a long answer keeps %d items", len(items))
	}
	if items, unknown := g.Answer(nil); items != nil || unknown != nil {
		t.Errorf("an empty answer gives %v and %v", items, unknown)
	}
}

func TestTwoBuildsGiveEqualGraphs(t *testing.T) {
	t.Parallel()
	a, b := shopGraph(t), shopGraph(t)
	if !proto.Equal(a.Summary(), b.Summary()) {
		t.Errorf("two summaries differ")
	}
	var walk func(id string)
	seen := 0
	walk = func(id string) {
		seen++
		ba, errA := a.Board(id, 0, nil, nil)
		bb, errB := b.Board(id, 0, nil, nil)
		if errA != nil || errB != nil {
			t.Fatalf("Board(%q): %v, %v", id, errA, errB)
		}
		if !proto.Equal(ba, bb) {
			t.Errorf("two boards of %s differ", id)
		}
		ia, _ := a.Item(id)
		ib, _ := b.Item(id)
		if !proto.Equal(ia, ib) {
			t.Errorf("two items of %s differ", id)
		}
		for _, c := range ba.GetCards() {
			if c.GetChildren() > 0 {
				walk(c.GetId())
			}
		}
	}
	walk("sys")
	if seen < 20 {
		t.Errorf("the walk visited only %d boards", seen)
	}
	if !proto.Equal(a.Search("order", nil), b.Search("order", nil)) {
		t.Errorf("two searches differ")
	}
	for _, format := range []lgtmv1.ArchitectureExportFormat{lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN, lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML} {
		_, _, da, _ := a.Export(format, nil)
		_, _, db, _ := b.Export(format, nil)
		if string(da) != string(db) {
			t.Errorf("two exports of the format %v differ", format)
		}
	}
	// The derived plan is the same on every call too.
	if !proto.Equal(DefaultPlan(shopScan()), DefaultPlan(shopScan())) {
		t.Errorf("two derived plans differ")
	}
}

func TestBuildNeedsAScanAndSurvivesABrokenPlan(t *testing.T) {
	t.Parallel()
	if _, err := Build(Input{}); err == nil {
		t.Errorf("a build without a scan succeeded")
	}
	// An empty scan gives an empty graph that every reader can still answer.
	g, err := Build(Input{Scan: &linkv1.ArchitectureScan{}})
	if err != nil {
		t.Fatal(err)
	}
	if b, err := g.Board("", 0, nil, nil); err != nil || len(b.GetCards()) != 0 || b.GetPages() != 1 {
		t.Errorf("empty board = %v, %v", b, err)
	}
	if g.Summary() == nil || g.Info().GetCounts().GetFiles() != 0 || g.Lookup(&linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_OVERVIEW}) == "" {
		t.Errorf("an empty graph cannot be read")
	}
	// A plan with every structural fault still builds. The faults are reported as gaps.
	plan := &lgtmv1.ArchitecturePlan{Areas: []*lgtmv1.ArchitecturePlanArea{
		{Id: "a", Parent: "b", Paths: []string{"web/**"}},
		{Id: "b", Parent: "a", Paths: []string{"server/**"}},
		{Id: "a", Paths: []string{"worker/**"}},
		{Id: "bad id", Paths: []string{"docs/**"}},
		{Id: "c", Parent: "missing", Paths: []string{"../escape", "db/**"}},
		{Id: "d1", Parent: "c"}, {Id: "d2", Parent: "d1"}, {Id: "d3", Parent: "d2", Paths: []string{"scripts/**"}},
	}, Links: []*lgtmv1.ArchitecturePlanLink{{From: "sys", To: "a"}}}
	g, err = Build(Input{Scan: shopScan(), Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := g.Board("", 0, nil, nil)
	if len(b.GetCards()) < 3 {
		t.Errorf("cards of a broken plan = %v", ids(b.GetCards()))
	}
	if script, _ := g.Item("f:scripts/build.sh"); script == nil || len(script.GetBreadcrumbs()) > 5 {
		t.Errorf("an area nested four levels deep was kept: %v", script.GetBreadcrumbs())
	}
	found := false
	for _, gap := range g.Info().GetCoverage().GetGaps() {
		if gap.GetKind() == "invalid_reference" && gap.GetCount() >= 5 {
			found = true
		}
	}
	if !found {
		t.Errorf("the faults of the plan are not reported: %v", g.Info().GetCoverage().GetGaps())
	}
}

func TestProductMapSeparatesDirectAndNestedGroups(t *testing.T) {
	t.Parallel()
	scan := crowdScan(0, 0)
	scan.Files = append(scan.Files, scanFile("src/main.go", catCode, "go", "", 10), scanFile("src/web/app.go", catCode, "go", "", 10))
	plan := &lgtmv1.ArchitecturePlan{Areas: []*lgtmv1.ArchitecturePlanArea{
		{Id: "cli", Label: "Command", Paths: []string{"src/main.go"}},
		{Id: "web", Label: "Website", Paths: []string{"src/web/**"}},
	}}
	g, err := Build(Input{Scan: scan, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	got := g.Components(board(t, g, ""), []string{"src", "src/web"})
	if !has(got[0].ItemIds, "a:cli") || has(got[0].ItemIds, "a:web") ||
		!has(got[1].ItemIds, "a:web") || has(got[1].ItemIds, "a:cli") {
		t.Fatal(got)
	}
}

func TestComponentsReachEveryAreaBeyondSearchLimits(t *testing.T) {
	t.Parallel()
	scan := crowdScan(65, 0)
	// Plan patterns are limited to 512 bytes. A short folder pattern can
	// still claim a file at the full 1,024-byte component path limit.
	long := "big/z/" + strings.Repeat(strings.Repeat("x", 199)+"/", 5) + "long-components.go"
	if len(long) != 1024 {
		t.Fatalf("fixture length = %d", len(long))
	}
	scan.Files = append(scan.Files, scanFile(long, catCode, "go", "", 10))
	plan := &lgtmv1.ArchitecturePlan{Areas: []*lgtmv1.ArchitecturePlanArea{
		{Id: "big", Label: "Main", Paths: []string{"big/**"}},
		{Id: "last", Label: "Last", Parent: "big", Paths: []string{"big/z/**"}},
	}}
	g, err := Build(Input{Scan: scan, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	got := g.Components(board(t, g, ""), []string{"big", long, "bi", "big/file"})
	for _, p := range got[:2] {
		if !has(p.ItemIds, "a:big") || !has(p.ItemIds, "a:last") {
			t.Fatalf("Missing area: %v", p)
		}
	}
	if got[1].AreaLabel != "Last" || len(got[2].ItemIds) != 0 || len(got[3].ItemIds) != 0 {
		t.Fatal(got)
	}
}

func TestComponentFollowsMovedFileAndLeavesOldFolderUnmarked(t *testing.T) {
	t.Parallel()
	path := "server/catalog/prices/price01.go"
	g := shopGraph(t, &lgtmv1.ArchitectureCorrection{Id: "move", Kind: correctMove, ItemId: "f:" + path, ToItemId: "a:server.orders"})
	old := board(t, g, "a:server.catalog")
	folder := "d:server/catalog/prices"
	if !has(ids(old.Cards), folder) {
		t.Fatal("missing split folder")
	}
	got := g.Components(old, []string{path, "server/catalog/prices"})
	if has(got[0].ItemIds, folder) || has(got[0].ItemIds, "a:server.catalog") || !has(got[0].ItemIds, "a:server.orders") ||
		got[0].AreaLabel != "Order handling" || !has(got[1].ItemIds, folder) {
		t.Fatal(got)
	}
	if !has(g.Components(board(t, g, "a:server.orders"), []string{path})[0].ItemIds, "f:"+path) {
		t.Fatal("missing file")
	}
}
