package architecture

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
)

// The tests of this file run the service with the graph package itself. They check the seam
// between the two, and leave the content of a graph to the tests of the graph package.

// realScan is a small product of two programs: a website that calls a server.
func realScan(revision string, extra ...*linkv1.ArchitectureScanFile) *linkv1.ArchitectureScan {
	const (
		code    = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE
		private = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE
		asset   = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_ASSET
	)
	file := func(path string, category linkv1.ArchitectureFileCategory, language, process string) *linkv1.ArchitectureScanFile {
		return &linkv1.ArchitectureScanFile{Path: path, Category: category, Language: language, Process: process, Lines: 40, Bytes: 1200, Hash: revision + path}
	}
	scan := &linkv1.ArchitectureScan{
		Version: 1, Revision: revision, Branch: "main", Fingerprint: "fp-" + revision,
		Processes: []*linkv1.ArchitectureScanProcess{
			{Id: "web", Name: "Website", Kind: "website", EntryPath: "web/src/main.tsx", Folder: "web"},
			{Id: "server", Name: "Server", Kind: "server", EntryPath: "server/main.go", Folder: "server"},
		},
	}
	main := file("web/src/main.tsx", code, "tsx", "web")
	main.Hints = []string{"entry"}
	main.Imports = []*linkv1.ArchitectureScanImport{{Spec: "./api/client", Line: 1, Files: []string{"web/src/api/client.ts"}}}
	client := file("web/src/api/client.ts", code, "ts", "web")
	client.Doc = "Calls the server."
	client.Symbols = []*linkv1.ArchitectureScanSymbol{{Name: "placeOrder", Kind: "function", Line: 3, EndLine: 12, Exported: true}}
	server := file("server/main.go", code, "go", "server")
	server.Hints = []string{"entry"}
	server.Imports = []*linkv1.ArchitectureScanImport{{Spec: "shop/server/orders", Line: 4, Files: []string{"server/orders/store.go"}}}
	store := file("server/orders/store.go", code, "go", "server")
	store.Symbols = []*linkv1.ArchitectureScanSymbol{{Name: "Save", Kind: "function", Line: 10, EndLine: 30, Exported: true}}
	scan.Files = append(scan.Files, main, client, server, store, file(".env", private, "", ""), file("web/logo.png", asset, "", "web"))
	scan.Files = append(scan.Files, extra...)
	return scan
}

func realPlan() *lgtmv1.ArchitecturePlan {
	return &lgtmv1.ArchitecturePlan{
		Name: "Shop", Summary: "A shop that takes orders.",
		Areas: []*lgtmv1.ArchitecturePlanArea{
			{Id: "storefront", Label: "Storefront", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE, Summary: "Shows the shop to a customer.", Paths: []string{"web/**"}},
			{Id: "orders", Label: "Order service", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_SERVICE, Summary: "Takes and stores orders.", Paths: []string{"server/**"}},
		},
		Tour:  []*lgtmv1.ArchitecturePlanStep{{Item: "storefront", Title: "Start here", Note: "The customer starts here."}},
		Flows: []*lgtmv1.ArchitecturePlanFlow{{Id: "order", Title: "Placing an order", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web/src/api/client.ts", Note: "The website sends the order."}, {Item: "server/orders/store.go", Note: "The server stores it."}}}},
	}
}

func newRealFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.stop()
	f.real = true
	f.restart()
	f.hub.set(func(h *fakeHub) { h.next = realScan("1111111111111111111111111111111111111111") })
	return f
}

func labels(cards []*lgtmv1.ArchitectureCard) string {
	var out []string
	for _, card := range cards {
		out = append(out, card.GetLabel())
	}
	return strings.Join(out, " | ")
}

func TestBoardResolvesProductComponents(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	job := f.succeed(false)
	read := func(paths ...string) (*connect.Response[lgtmv1.GetArchitectureBoardResponse], error) {
		return f.svc.GetArchitectureBoard(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureBoardRequest{
			GraphId: job.graphID, ComponentPaths: paths,
		}))
	}
	reply, err := read("web/src", "web/src/main.tsx", strings.Repeat("x", 1024))
	if err != nil {
		t.Fatal(err)
	}
	got := reply.Msg.Board.Components
	if len(got) != 3 || len(got[0].ItemIds) == 0 || len(got[1].ItemIds) == 0 || len(got[2].ItemIds) != 0 {
		t.Fatal(got)
	}
	for _, paths := range [][]string{{strings.Repeat("x", 1025)}, {"../other"}, make([]string, 257)} {
		if _, err := read(paths...); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("invalid component paths: %v", err)
		}
	}
}

func TestRealGraphIsDrawnFromTheScanAlone(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	job := f.succeed(false)
	info := f.state(f.repo).GetGraph()
	if info.GetId() != job.graphID || info.GetRepositoryId() != f.repo || info.GetJobId() != job.id || info.GetAgentReviewed() ||
		info.GetCounts().GetFiles() == 0 || info.GetRootId() == "" || info.GetRunnerName() != "desk" || !strings.HasPrefix(info.GetRevision(), "1111") {
		t.Fatalf("The description of the real graph is incomplete: %v", info)
	}
	board, err := f.board(job.graphID)
	if err != nil || len(board.GetCards()) == 0 || board.GetGraphId() != job.graphID || board.GetFocus().GetId() != info.GetRootId() {
		t.Fatalf("The system view of the real graph is empty: %v %v", board, err)
	}
	// Every card of the system view opens as a board and as an item.
	for _, card := range board.GetCards() {
		inner, err := f.svc.GetArchitectureBoard(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureBoardRequest{GraphId: job.graphID, ItemId: card.GetId()}))
		if err != nil || inner.Msg.GetBoard().GetFocus().GetId() != card.GetId() {
			t.Fatalf("The card %q does not open: %v", card.GetId(), err)
		}
		item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: card.GetId()}))
		if err != nil || item.Msg.GetItem().GetCard().GetId() != card.GetId() {
			t.Fatalf("The item %q does not open: %v", card.GetId(), err)
		}
	}
	search, err := f.svc.SearchArchitecture(t.Context(), connect.NewRequest(&lgtmv1.SearchArchitectureRequest{GraphId: job.graphID, Query: "store"}))
	if err != nil || len(search.Msg.GetHits()) == 0 {
		t.Fatalf("The search of the real graph found nothing: %v", err)
	}
	item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: "server/orders/store.go"}))
	if err != nil || item.Msg.GetItem().GetCard().GetPath() != "server/orders/store.go" {
		t.Fatalf("A path does not open its file: %v %v", item, err)
	}
	if _, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: "nowhere/at/all.go"})); code(err) != connect.CodeNotFound {
		t.Fatalf("An unknown item of the real graph was not reported as not found: %v", err)
	}
	trace, err := f.svc.TraceArchitecturePath(t.Context(), connect.NewRequest(&lgtmv1.TraceArchitecturePathRequest{GraphId: job.graphID, From: "web/src/main.tsx", To: "web/src/api/client.ts"}))
	if err != nil || len(trace.Msg.GetFlow().GetSteps()) < 2 {
		t.Fatalf("The import from the entry to the runner is not a path: %v %v", trace, err)
	}
	summary, err := f.summary(f.repo, "")
	if err != nil || summary.GetInfo().GetId() != job.graphID || len(summary.GetProcesses()) != 2 {
		t.Fatalf("The summary of the real graph is incomplete: %v %v", summary, err)
	}

	// A correction is applied by the real build, and it outlives a refresh.
	saved, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo,
		Correction: &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME, ItemId: "server/orders/store.go", Text: "Order book"}}))
	if err != nil || !saved.Msg.GetCorrection().GetApplied() {
		t.Fatalf("The real graph did not apply the correction: %v %v", saved, err)
	}
	renamed := func(graphID string) string {
		item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: graphID, ItemId: "server/orders/store.go"}))
		if err != nil {
			t.Fatal(err)
		}
		return item.Msg.GetItem().GetCard().GetLabel()
	}
	if label := renamed(job.graphID); label != "Order book" {
		t.Fatalf("The corrected file is labelled %q.", label)
	}
	added := &linkv1.ArchitectureScanFile{Path: "server/orders/refund.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE, Language: "go", Process: "server", Lines: 10, Bytes: 200, Hash: "new"}
	f.hub.set(func(h *fakeHub) { h.next = realScan("2222222222222222222222222222222222222222", added) })
	refreshed := f.succeed(true)
	if label := renamed(refreshed.graphID); label != "Order book" {
		t.Fatalf("The correction did not outlive the refresh: %q", label)
	}
	summary, err = f.summary(f.repo, "")
	if err != nil || len(summary.GetRecentChanges()) == 0 || summary.GetInfo().GetCorrections() != 1 {
		t.Fatalf("The refreshed real graph does not report its changes: %v %v", summary.GetRecentChanges(), err)
	}
	found := false
	for _, change := range summary.GetRecentChanges() {
		found = found || change.GetPath() == "server/orders/refund.go"
	}
	if !found {
		t.Fatalf("The recent changes do not hold the added file: %v", summary.GetRecentChanges())
	}
}

func TestRealGraphTakesTheAgentsPlanAndAnswersItsTools(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	overview := f.lookup("agent-1").GetArchitecture().GetText()
	if !strings.Contains(overview, "server/main.go") && !strings.Contains(overview, "server") {
		t.Fatalf("The overview of the real scan does not name the server: %q", overview)
	}
	if len(overview) > maxToolText {
		t.Fatalf("The overview holds %d bytes.", len(overview))
	}
	files := f.tool("agent-1", f.machine, &linkv1.ArchitectureToolRequest{Action: &linkv1.ArchitectureToolRequest_Lookup{
		Lookup: &linkv1.ArchitectureLookup{Kind: linkv1.ArchitectureLookupKind_ARCHITECTURE_LOOKUP_KIND_FILES, Item: "server"},
	}}).GetArchitecture().GetText()
	if !strings.Contains(files, "store.go") {
		t.Fatalf("The files of the server folder are not listed: %q", files)
	}
	// The scan lists the private file and the asset, and neither can be read.
	for path, want := range map[string]bool{"server/main.go": true, ".env": false, "web/logo.png": false, "server/unknown.go": false} {
		result := f.tool("agent-1", f.machine, readSource(path, 1, 50)).GetArchitecture()
		if (result.GetSource() != nil) != want {
			t.Fatalf("The read of %q was granted=%v: %q", path, result.GetSource() != nil, result.GetText())
		}
	}
	bad := realPlan()
	bad.Areas[1].Paths = []string{"backend/**"}
	result := f.submit("agent-1", bad)
	if result.GetAccepted() || !strings.Contains(result.GetText(), "areas[1].paths[0]") {
		t.Fatalf("The real check did not refuse a pattern without files by its field: %v", result)
	}
	if result := f.submit("agent-1", realPlan()); !result.GetAccepted() || !strings.Contains(result.GetText(), "architecture_describe") {
		t.Fatalf("The real check refused a good plan: %v", result.GetText())
	}
	// The graph is saved at once and the job goes on while the agent describes the files.
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	early := f.state(f.repo).GetGraph()
	if early.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL || early.GetDescriptionsRequired() != 4 ||
		early.GetDescriptionsDone() != 0 || !strings.Contains(early.GetIncompleteSentence(), "4 of 4") {
		t.Fatalf("The early graph does not say that it lacks descriptions: %v", early)
	}
	pending := f.describe("agent-1").GetArchitecture()
	for _, path := range []string{"web/src/main.tsx", "web/src/api/client.ts", "server/main.go", "server/orders/store.go"} {
		if !strings.Contains(pending.GetText(), "f:"+path) {
			t.Fatalf("The pending list misses %s: %q", path, pending.GetText())
		}
	}
	if strings.Contains(pending.GetText(), ".env") || strings.Contains(pending.GetText(), "logo.png") {
		t.Fatalf("The pending list holds a private file or an asset: %q", pending.GetText())
	}
	// A description that only repeats the file name is refused, and the good ones are saved.
	first := f.describe("agent-1",
		description("web/src/main.tsx", "Website start", "Opens the shop page and wires the order form to the server."),
		description("server/orders/store.go", "store.go", "Keeps each placed order so the shop can show it later."))
	if first.GetArchitecture().GetAccepted() || !strings.Contains(first.GetArchitecture().GetText(), "Saved 1 descriptions") ||
		!strings.Contains(first.GetArchitecture().GetText(), "file name") {
		t.Fatalf("The batch was not checked item by item: %q", first.GetArchitecture().GetText())
	}
	// The same batch again saves nothing twice.
	f.describe("agent-1", description("web/src/main.tsx", "Website start", "Opens the shop page and wires the order form to the server."))
	if job := f.job(started.GetId()); job.descriptionsDone != 1 || !job.describing() {
		t.Fatalf("A repeated batch counted twice: %+v", job)
	}
	last := f.describe("agent-1",
		description("server/orders/store.go", "Order storage", "Keeps each placed order so the shop can show it later."),
		description("web/src/api/client.ts", "Order requests", "Sends the customer's order from the website to the server."),
		description("server/main.go", "Server start", "Starts the order service and hands each request to its handler."))
	if !last.GetArchitecture().GetAccepted() || !strings.Contains(last.GetArchitecture().GetText(), "Nothing is missing") {
		t.Fatalf("The last batch did not complete the descriptions: %q", last.GetArchitecture().GetText())
	}
	job := f.ended(started.GetId())
	if job.state != jobSucceeded || job.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The job with the real graph ended as %v, %v: %s", job.state, job.analysis, job.failureSentence)
	}
	info := f.state(f.repo).GetGraph()
	if info.GetAnalysis() != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE || info.GetDescriptionsDone() != 4 || info.GetIncompleteSentence() != "" {
		t.Fatalf("The finished graph does not say that it is complete: %v", info)
	}
	if item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: "f:server/orders/store.go"})); err != nil ||
		item.Msg.GetItem().GetCard().GetLabel() != "Order storage" {
		t.Fatalf("The card does not carry the agent's name: %v %v", item, err)
	}
	if !info.GetAgentReviewed() || info.GetTitle() != "Shop" || info.GetCounts().GetAreas() < 2 || info.GetCounts().GetFlows() != 1 {
		t.Fatalf("The saved real graph is not the agent's: %v", info)
	}
	board, err := f.board(job.graphID)
	if err != nil || !strings.Contains(labels(board.GetCards()), "Storefront") || !strings.Contains(labels(board.GetCards()), "Order service") {
		t.Fatalf("The system view does not show the agent's areas: %q %v", labels(board.GetCards()), err)
	}
	summary, err := f.summary(f.repo, "")
	if err != nil || len(summary.GetTour()) != 1 || len(summary.GetFlows()) == 0 {
		t.Fatalf("The summary does not hold the agent's tour and flow: %v %v", summary, err)
	}
	// An answer names an area, a path and something unknown.
	reply := f.tool("agent-1", f.machine, answer("The storefront calls the order service.", true, "storefront", "server/main.go", "server/orders/store.go", "nowhere.go")).GetArchitecture()
	if !reply.GetAccepted() || !strings.Contains(reply.GetText(), "nowhere.go") {
		t.Fatalf("The real graph did not check the answer: %v", reply)
	}
	answers := f.state(f.repo).GetAnswers()
	if len(answers) != 1 || len(answers[0].GetItems()) != 3 || len(answers[0].GetUnknownItems()) != 1 {
		t.Fatalf("The stored answer is wrong: %v", answers)
	}
	for _, item := range answers[0].GetItems() {
		if _, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: job.graphID, ItemId: item.GetItemId()})); err != nil {
			t.Fatalf("An item of the answer does not open: %q %v", item.GetItemId(), err)
		}
	}
	// The export of the real graph arrives whole.
	site := f.serve()
	request := connect.NewRequest(&lgtmv1.ExportArchitectureRequest{GraphId: job.graphID, Format: lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON})
	request.Header().Set("Cookie", site.cookie)
	stream, err := site.client.ExportArchitecture(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var data []byte
	name := ""
	for stream.Receive() {
		if name == "" {
			name = stream.Msg().GetFileName()
		}
		data = append(data, stream.Msg().GetData()...)
	}
	if stream.Err() != nil || !strings.HasSuffix(name, ".json") || !strings.HasPrefix(strings.TrimSpace(string(data)), "{") || !strings.Contains(string(data), "Storefront") {
		t.Fatalf("The JSON export of the real graph is wrong: %q %d bytes %v", name, len(data), stream.Err())
	}
	// A refresh without the agent keeps the agent's plan with the real check.
	f.hub.set(func(h *fakeHub) { h.next = realScan("3333333333333333333333333333333333333333") })
	refreshed := f.succeed(true)
	if info := f.state(f.repo).GetGraph(); info.GetId() != refreshed.graphID || !info.GetAgentReviewed() || info.GetTitle() != "Shop" {
		t.Fatalf("The refresh did not keep the agent's plan: %v", info)
	}
	// Every file changed its content, so the descriptions wait for a new look, and the graph says
	// so instead of claiming to be complete.
	if info := f.state(f.repo).GetGraph(); info.GetDescriptionsDone() != 0 || info.GetDescriptionsRequired() != 4 {
		t.Fatalf("A refresh with changed files kept descriptions it cannot vouch for: %v", info)
	}
}

// description is one item of a batch of architecture_describe.
func description(item, label, summary string) *lgtmv1.ArchitecturePlanDescription {
	return &lgtmv1.ArchitecturePlanDescription{Item: item, Label: label, Summary: summary}
}

// TestPlanDescriptionsCountAndAreSaved shows that a description inside the plan counts like one of
// architecture_describe when it passes the same check, and is saved with its fingerprint, so the
// agent is not asked for it again.
func TestPlanDescriptionsCountAndAreSaved(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	started := f.startJob(true, false)
	f.planning(started.GetId())
	plan := realPlan()
	plan.Descriptions = []*lgtmv1.ArchitecturePlanDescription{
		description("server/main.go", "Server start", "Starts the order service and hands each request to its handler."),
		description("web/src/main.tsx", "Website start", "Opens the shop page and wires the order form to the server."),
		// A name that only repeats the file name does not count.
		description("server/orders/store.go", "store.go", "Keeps each placed order so the shop can show it later."),
	}
	if result := f.submit("agent-1", plan); !result.GetAccepted() {
		t.Fatalf("The plan was refused: %v", result.GetText())
	}
	f.until("the job describes", func() bool { return f.job(started.GetId()).describing() })
	early := f.state(f.repo).GetGraph()
	if early.GetDescriptionsDone() != 2 || early.GetDescriptionsRequired() != 4 || !strings.Contains(early.GetIncompleteSentence(), "2 of 4") {
		t.Fatalf("The plan's descriptions do not count: %v", early)
	}
	if n := f.rows("architecture_descriptions", f.repo); n != 2 {
		t.Fatalf("%d descriptions of the plan were saved, want 2", n)
	}
	pending := f.describe("agent-1").GetArchitecture().GetText()
	if strings.Contains(pending, "f:server/main.go") || !strings.Contains(pending, "f:server/orders/store.go") {
		t.Fatalf("The agent is asked again for a description of the plan: %q", pending)
	}
}

// TestAFocusedBoardIsReadOverTheService asks the service for the board of some items: it holds
// those items, it refuses more than the limit, and it says not found when the graph holds none.
func TestAFocusedBoardIsReadOverTheService(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	job := f.succeed(false)
	read := func(ids ...string) (*lgtmv1.ArchitectureBoard, error) {
		reply, err := f.svc.GetArchitectureBoard(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureBoardRequest{GraphId: job.graphID, ItemIds: ids}))
		if err != nil {
			return nil, err
		}
		return reply.Msg.GetBoard(), nil
	}
	board, err := read("f:web/src/api/client.ts", "f:server/main.go", "nowhere.go")
	if err != nil || len(board.GetCards()) != 2 || board.GetCards()[0].GetId() != "f:web/src/api/client.ts" || board.GetGraphId() != job.graphID {
		t.Fatalf("The focused board is wrong: %v %v", board, err)
	}
	if _, err := read("nowhere.go"); code(err) != connect.CodeNotFound {
		t.Errorf("A board of nothing was not refused as not found: %v", err)
	}
	if _, err := read(strings.Split(strings.Repeat("f:web/app.ts,", graph.MaxFocusedCards+1), ",")[:graph.MaxFocusedCards+1]...); code(err) != connect.CodeInvalidArgument {
		t.Errorf("A board of %d items was not refused: %v", graph.MaxFocusedCards+1, err)
	}
}

// TestADismissedFindingStaysApartUntilItSaysSomethingNew follows Floorplan's health list: a person
// marks a finding as not a problem, it leaves the count and stays dismissed after a refresh, and it
// returns when the same check finds something new about the file.
func TestADismissedFindingStaysApartUntilItSaysSomethingNew(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	big := func(lines uint32) *linkv1.ArchitectureScanFile {
		return &linkv1.ArchitectureScanFile{Path: "server/orders/big.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: lines, Bytes: uint64(lines) * 30, Hash: fmt.Sprint("big-", lines)}
	}
	f.hub.set(func(h *fakeHub) { h.next = realScan("1111111111111111111111111111111111111111", big(2000)) })
	f.succeed(false)
	large := func() (*lgtmv1.ArchitectureFinding, uint32) {
		summary, err := f.summary(f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, finding := range summary.GetFindings() {
			if finding.GetKind() == "large_file" && slices.Contains(finding.GetItemIds(), "f:server/orders/big.go") {
				return finding, summary.GetInfo().GetCounts().GetFindings()
			}
		}
		t.Fatalf("The large file has no finding: %v", summary.GetFindings())
		return nil, 0
	}
	finding, before := large()
	dismiss := func(id string) (*lgtmv1.ArchitectureCorrection, error) {
		saved, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo,
			Correction: &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_DISMISS, ItemId: "f:server/orders/big.go", Text: id}}))
		if err != nil {
			return nil, err
		}
		return saved.Msg.GetCorrection(), nil
	}
	if _, err := dismiss("large_file-00000000"); code(err) != connect.CodeNotFound {
		t.Fatalf("A dismissal of no finding was not refused: %v", err)
	}
	saved, err := dismiss(finding.GetId())
	if err != nil || !saved.GetApplied() {
		t.Fatalf("The dismissal was not applied: %v %v", saved, err)
	}
	dismissed, after := large()
	if !dismissed.GetDismissed() || dismissed.GetDismissalId() != saved.GetId() || after != before-1 {
		t.Fatalf("The dismissed finding still counts: %v, %d then %d", dismissed, before, after)
	}
	// A refresh that leaves the file as it was keeps the finding apart.
	f.hub.set(func(h *fakeHub) { h.next = realScan("2222222222222222222222222222222222222222", big(2000)) })
	f.succeed(true)
	if again, count := large(); !again.GetDismissed() || count != after {
		t.Fatalf("The dismissal did not outlive a refresh: %v %d", again, count)
	}
	// The file grew, so the same check says something new, and the finding returns.
	f.hub.set(func(h *fakeHub) { h.next = realScan("3333333333333333333333333333333333333333", big(2600)) })
	f.succeed(true)
	if back, count := large(); back.GetDismissed() || count != before {
		t.Fatalf("The finding about a grown file stayed dismissed: %v %d", back, count)
	}
}

// TestACorrectionIsFlaggedWhenItsItemChanges follows Floorplan's review of corrections: a person's
// rename stays applied through every refresh, and is marked for a look once the file changed what it
// offers. An edit inside the body of the file does not mark it.
func TestACorrectionIsFlaggedWhenItsItemChanges(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	refund := func(hash, signature string) *linkv1.ArchitectureScanFile {
		return &linkv1.ArchitectureScanFile{Path: "server/orders/refund.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
			Language: "go", Process: "server", Lines: 10, Bytes: 200, Hash: hash, Signature: signature}
	}
	f.hub.set(func(h *fakeHub) {
		h.next = realScan("1111111111111111111111111111111111111111", refund("body-1", "offers-1"))
	})
	f.succeed(false)
	before := f.state(f.repo)
	saved, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo,
		Correction: &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME,
			ItemId: "server/orders/refund.go", Text: "Refunds", Signature: "chosen by the caller"}}))
	if err != nil {
		t.Fatal(err)
	}
	after := f.state(f.repo)
	if after.Graph.Id != before.Graph.Id || after.CorrectionsVersion <= before.CorrectionsVersion {
		t.Fatal("the watch did not distinguish a correction to the same graph")
	}
	if got := saved.Msg.GetCorrection(); got.GetSignature() != "offers-1" || got.GetNeedsReview() {
		t.Fatalf("The rename did not remember what the file offered: %v", got)
	}
	rename := func() *lgtmv1.ArchitectureCorrection {
		summary, err := f.summary(f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range summary.GetCorrections() {
			if c.GetId() == saved.Msg.GetCorrection().GetId() {
				return c
			}
		}
		t.Fatalf("The rename is gone: %v", summary.GetCorrections())
		return nil
	}
	// An edit inside the body keeps what the file offers.
	f.hub.set(func(h *fakeHub) {
		h.next = realScan("2222222222222222222222222222222222222222", refund("body-2", "offers-1"))
	})
	f.succeed(true)
	if c := rename(); !c.GetApplied() || c.GetNeedsReview() {
		t.Fatalf("An edit inside the body marked the rename: %v", c)
	}
	// A new export changes what the file offers. The rename stays applied and asks for a look.
	f.hub.set(func(h *fakeHub) {
		h.next = realScan("3333333333333333333333333333333333333333", refund("body-3", "offers-2"))
	})
	f.succeed(true)
	if c := rename(); !c.GetApplied() || !c.GetNeedsReview() {
		t.Fatalf("A changed file did not mark the rename: %v", c)
	}
	summaryOf := func(t *testing.T, f *fixture) *lgtmv1.ArchitectureGraph {
		summary, err := f.summary(f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		return summary
	}
	item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: summaryOf(t, f).GetInfo().GetId(), ItemId: "f:server/orders/refund.go"}))
	if err != nil {
		t.Fatal(err)
	}
	if got := item.Msg.GetItem(); got.GetCard().GetLabel() != "Refunds" || len(got.GetCorrections()) != 1 || !got.GetCorrections()[0].GetNeedsReview() {
		t.Fatalf("The details do not mark the rename: %v", got)
	}
}

// TestASavedFlowIsDrawnOnEveryBuild follows Floorplan's saved flows: a person saves a traced path or
// a walkthrough as a flow, the flow is listed after a refresh, and a step whose code is gone is left
// out and counted.
func TestASavedFlowIsDrawnOnEveryBuild(t *testing.T) {
	t.Parallel()
	f := newRealFixture(t)
	refund := &linkv1.ArchitectureScanFile{Path: "server/orders/refund.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_CODE,
		Language: "go", Process: "server", Lines: 10, Bytes: 200, Hash: "refund"}
	f.hub.set(func(h *fakeHub) { h.next = realScan("1111111111111111111111111111111111111111", refund) })
	f.succeed(false)
	save := func(title string, items ...string) (*lgtmv1.ArchitectureCorrection, error) {
		correction := &lgtmv1.ArchitectureCorrection{Kind: lgtmv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_SAVE_FLOW, Text: title}
		for i, item := range items {
			correction.Steps = append(correction.Steps, &lgtmv1.ArchitectureSavedStep{ItemId: item, Note: fmt.Sprint("Step ", i+1, ".")})
		}
		if len(items) > 0 {
			correction.ItemId = items[0]
		}
		saved, err := f.svc.SaveArchitectureCorrection(t.Context(), connect.NewRequest(&lgtmv1.SaveArchitectureCorrectionRequest{RepositoryId: f.repo, Correction: correction}))
		if err != nil {
			return nil, err
		}
		return saved.Msg.GetCorrection(), nil
	}
	if _, err := save("One step", "web/src/main.tsx"); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A flow of one step was not refused: %v", err)
	}
	if _, err := save("", "web/src/main.tsx", "server/main.go"); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A flow without a title was not refused: %v", err)
	}
	if _, err := save("Lost", "web/src/main.tsx", "server/nowhere.go"); err == nil {
		t.Fatal("A flow through an unknown item was saved.")
	}
	saved, err := save("Refunding an order", "web/src/api/client.ts", "server/main.go", "server/orders/refund.go", "server/orders/store.go")
	if err != nil || !saved.GetApplied() || saved.GetItemId() != "f:web/src/api/client.ts" || len(saved.GetSteps()) != 4 {
		t.Fatalf("The flow was not saved: %v %v", saved, err)
	}
	flowOf := func() *lgtmv1.ArchitectureFlow {
		summary, err := f.summary(f.repo, "")
		if err != nil {
			t.Fatal(err)
		}
		for _, flow := range summary.GetFlows() {
			if flow.GetCorrectionId() == saved.GetId() {
				return flow
			}
		}
		return nil
	}
	flow := flowOf()
	if flow == nil || flow.GetOrigin() != "person" || flow.GetTitle() != "Refunding an order" || len(flow.GetSteps()) != 4 || flow.GetDroppedSteps() != 0 {
		t.Fatalf("The saved flow is not drawn: %v", flow)
	}
	if step := flow.GetSteps()[1]; step.GetNote() != "Step 2." || !step.GetCrossesProcess() {
		t.Fatalf("The second step lost its note or its crossing: %v", step)
	}
	// A refresh that keeps every file keeps the flow as it was.
	f.hub.set(func(h *fakeHub) { h.next = realScan("2222222222222222222222222222222222222222", refund) })
	f.succeed(true)
	if again := flowOf(); again == nil || len(again.GetSteps()) != 4 {
		t.Fatalf("The saved flow did not outlive a refresh: %v", again)
	}
	// The refund file is deleted, so its step is left out and counted.
	f.hub.set(func(h *fakeHub) { h.next = realScan("3333333333333333333333333333333333333333") })
	f.succeed(true)
	if shorter := flowOf(); shorter == nil || len(shorter.GetSteps()) != 3 || shorter.GetDroppedSteps() != 1 || shorter.GetSteps()[2].GetItemId() != "f:server/orders/store.go" {
		t.Fatalf("The step of the deleted file was not left out: %v", shorter)
	}
}
