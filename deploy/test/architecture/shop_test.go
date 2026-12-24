package architecture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// shopCheckout makes a temporary Git checkout of the fixture application of the runner's scanner.
func shopCheckout(t *testing.T) string {
	t.Helper()
	checkout := filepath.Join(privateFolder(t), "shop")
	copyTree(t, filepath.Join("..", "..", "..", "src", "runner", "internal", "architecture", "testdata", "shop"), checkout)
	git(t, checkout, "init", "--initial-branch=main")
	git(t, checkout, "add", ".")
	git(t, checkout, "commit", "-m", "The fixture application")
	return checkout
}

// TestArchitectureShop walks the Architecture of the fixture application through the real server
// and the real runner: no call before a start, an estimate, a scan without the agent, every read
// of the graph, a correction, both exports, a refresh after an edit, and a second repository.
func TestArchitectureShop(t *testing.T) {
	// Serial. The stacks share the Git command log installed by TestMain.
	s := startStack(t)
	checkout := shopCheckout(t)
	head := git(t, checkout, "rev-parse", "HEAD")
	shop := s.addRepository(t, checkout)

	// Reading the state starts nothing: no job, no graph, no row, no command of the scanner.
	before := s.state(t, shop.id)
	if before.GetJob() != nil || before.GetGraph() != nil || len(before.GetHistory()) != 0 {
		t.Fatalf("A repository that nobody analysed has a job or a graph: %v.", before)
	}
	time.Sleep(time.Second)
	if n := scannerCommands(t); n != 0 {
		t.Fatalf("The scanner ran %d Git commands before anybody asked.", n)
	}
	if n := s.rows(t, `SELECT count(*) FROM architecture_jobs`); n != 0 {
		t.Fatalf("The job table holds %d rows before a start.", n)
	}
	if _, err := os.Stat(filepath.Join(s.clientOpts.StateDir, "architecture")); !os.IsNotExist(err) {
		t.Fatal("The runner has a scan folder before a start.")
	}

	// The estimate measures the checkout with one probe and starts no job.
	estimate, err := s.arch.EstimateArchitectureAnalysis(t.Context(), connect.NewRequest(&webv1.EstimateArchitectureAnalysisRequest{RepositoryId: shop.id, Checkout: shop.ref()}))
	if err != nil {
		s.showLogs(t)
		t.Fatalf("The estimate failed (%s: %v).", connect.CodeOf(err), err)
	}
	e := estimate.Msg.GetEstimate()
	t.Logf("Estimate: %d files, %d bytes, revision %s, dirty %v, scan %d to %d seconds, agent %d to %d minutes, %d cached.",
		e.GetFiles(), e.GetBytes(), e.GetRevision(), e.GetDirty(), e.GetScanSecondsLow(), e.GetScanSecondsHigh(), e.GetAgentMinutesLow(), e.GetAgentMinutesHigh(), e.GetFilesCached())
	if e.GetFiles() != 38 || e.GetRevision() != head || e.GetDirty() || e.GetBytes() == 0 {
		t.Fatalf("The estimate does not describe the checkout: %v.", e)
	}
	if n := s.rows(t, `SELECT count(*) FROM architecture_jobs`); n != 0 {
		t.Fatalf("The estimate left %d job rows.", n)
	}
	t.Logf("The estimate ran %d Git commands of the scanner.", scannerCommands(t))

	// One deliberate start. The same key gives the same job, and another key does not start a second job.
	key := requestKey()
	started := s.start(t, shop, false, key)
	if started.GetJob().GetId() == "" || started.GetAlreadyRunning() {
		t.Fatalf("The first start did not start a job: %v.", started)
	}
	if again := s.start(t, shop, false, key); again.GetJob().GetId() != started.GetJob().GetId() {
		t.Fatalf("The same request key gave another job: %v.", again)
	}
	second := s.start(t, shop, false, requestKey())
	t.Logf("A second start with a new key answered job %s, already running %v (first job %s).", second.GetJob().GetId(), second.GetAlreadyRunning(), started.GetJob().GetId())
	done, seen := s.follow(t, shop.id, 2*time.Minute, func(state *webv1.ArchitectureState) bool {
		return state.GetJob().GetId() == started.GetJob().GetId() && state.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
	})
	job := done.GetJob()
	t.Logf("The job went through %v and ended %s: %d of %d files, %d reused, graph %s, warnings %v, failure %q.",
		seen, job.GetState(), job.GetFilesDone(), job.GetFilesTotal(), job.GetFilesReused(), job.GetGraphId(), job.GetWarnings(), job.GetFailureSentence())
	if job.GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED || job.GetGraphId() == "" || job.GetUseAgent() || job.GetTokens() != 0 {
		s.showLogs(t)
		t.Fatalf("The scan without the agent did not succeed: %v.", job)
	}
	if second.GetAlreadyRunning() && second.GetJob().GetId() != started.GetJob().GetId() {
		t.Fatalf("The second start names another running job: %v.", second)
	}
	if n := s.rows(t, `SELECT count(*) FROM architecture_jobs WHERE repository_id = ?`, shop.id); !second.GetAlreadyRunning() && n != 2 || second.GetAlreadyRunning() && n != 1 {
		t.Fatalf("The job table holds %d rows after the starts (second start already running: %v).", n, second.GetAlreadyRunning())
	}
	// When the first job had already ended, the second start was a job of its own. Wait for it.
	final, _ := s.follow(t, shop.id, 2*time.Minute, func(state *webv1.ArchitectureState) bool {
		return state.GetGraph() != nil && state.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
	})
	info := final.GetGraph()
	graphID := info.GetId()
	t.Logf("Graph %s: title %q, revision %s, branch %s, agent reviewed %v, counts %v.", graphID, info.GetTitle(), info.GetRevision(), info.GetBranch(), info.GetAgentReviewed(), info.GetCounts())
	if info.GetRevision() != head || info.GetBranch() != "main" || info.GetAgentReviewed() || info.GetRunnerId() != s.machineID || info.GetCheckout().GetFolderId() != shop.folderID {
		t.Fatalf("The graph does not name its checkout: %v.", info)
	}

	graph := s.graph(t, shop.id, graphID)
	for _, process := range graph.GetProcesses() {
		t.Logf("Process %s %q, kind %s, entry %s.", process.GetId(), process.GetLabel(), process.GetKind(), process.GetEntryPath())
	}
	for _, flow := range graph.GetFlows() {
		t.Logf("Flow %s", flowText(flow))
	}
	t.Logf("%d tour stops, %d entry points, %d screens, %d findings.", len(graph.GetTour()), len(graph.GetEntryPoints()), len(graph.GetScreens()), len(graph.GetFindings()))
	system := s.board(t, graphID, info.GetRootId(), 0)
	t.Logf("System board:\n%s", boardText(system))
	// The system view shows the website and the server's code, and the requests between them
	// cross a process boundary that the scan observed.
	cards := map[string]*webv1.ArchitectureCard{}
	for _, card := range system.GetCards() {
		cards[card.GetId()] = card
	}
	if cards["a:web"].GetProcess() == "" || cards["a:internal"] == nil {
		t.Fatalf("The system view lacks the website or the server's code: %v.", system.GetCards())
	}
	crossing := false
	for _, link := range system.GetLinks() {
		if link.GetFrom() == "a:web" && link.GetTo() == "a:internal" && link.GetCrossesProcess() && link.GetBasis() == webv1.ArchitectureBasis_ARCHITECTURE_BASIS_OBSERVED {
			crossing = true
		}
	}
	if !crossing {
		t.Fatal("The system view does not show the observed requests from the website to the server.")
	}
	for _, card := range system.GetCards() {
		if card.GetChildren() > 0 {
			t.Logf("Board %s:\n%s", card.GetId(), boardText(s.board(t, graphID, card.GetId(), 0)))
		}
	}
	if hits := s.search(t, graphID, "Checkout"); len(hits) == 0 || hits[0].GetBoardId() == "" {
		t.Fatalf("A search for a screen found nothing to open: %v.", hits)
	}

	// Drilling down reaches a file with its definitions and the line to open.
	file := s.item(t, graphID, "f:internal/api/orders.go")
	t.Logf("File item: summary %q, open %s:%d, %d symbols, %d endpoints, crumbs %v.", file.GetCard().GetSummary(), file.GetOpenPath(), file.GetOpenLine(), len(file.GetSymbols()), len(file.GetEndpoints()), file.GetBreadcrumbs())
	if file.GetOpenPath() != "internal/api/orders.go" || len(file.GetSymbols()) == 0 || len(file.GetBreadcrumbs()) < 2 {
		t.Fatalf("The file item cannot be opened or explored: %v.", file)
	}
	symbol := s.item(t, graphID, "s:internal/api/orders.go#handlers.listOrders")
	if symbol.GetOpenPath() != "internal/api/orders.go" || symbol.GetOpenLine() == 0 || len(symbol.GetEvidence()) == 0 {
		t.Fatalf("The definition has no evidence at its line: %v.", symbol)
	}
	connection, err := s.arch.GetArchitectureConnection(t.Context(), connect.NewRequest(&webv1.GetArchitectureConnectionRequest{GraphId: graphID, From: "a:web", To: "a:internal"}))
	if err != nil || len(connection.Msg.GetConnections()) == 0 {
		t.Fatalf("The link from the website to the server has no single connections (%s: %v).", connect.CodeOf(err), err)
	}
	for _, one := range connection.Msg.GetConnections() {
		t.Logf("Connection %s -> %s: %s %q, crosses %v, evidence %v.", one.GetFrom().GetId(), one.GetTo().GetId(), one.GetKind(), one.GetLabel(), one.GetCrossesProcess(), one.GetEvidence())
		if len(one.GetEvidence()) == 0 || one.GetEvidence()[0].GetLine() == 0 {
			t.Errorf("An observed connection has no line: %v.", one)
		}
	}

	// A path from a screen to the table that it changes crosses from the website into the server.
	traced, err := s.arch.TraceArchitecturePath(t.Context(), connect.NewRequest(&webv1.TraceArchitecturePathRequest{GraphId: graphID, From: "f:web/src/screens/Checkout.tsx", To: "t:table orders"}))
	if err != nil {
		t.Fatalf("TraceArchitecturePath failed (%s: %v).", connect.CodeOf(err), err)
	}
	flow := traced.Msg.GetFlow()
	t.Logf("Traced %s", flowText(flow))
	steps := flow.GetSteps()
	crossed := false
	for _, step := range steps {
		crossed = crossed || step.GetCrossesProcess()
	}
	if len(steps) < 3 || steps[len(steps)-1].GetItemId() != "t:table orders" || !crossed {
		t.Fatalf("The traced path from the checkout screen to the orders table is wrong: %s.", flowText(flow))
	}
	for _, finding := range graph.GetFindings() {
		t.Logf("Finding %s (%s, severity %d): %s. %s", finding.GetId(), finding.GetKind(), finding.GetSeverity(), finding.GetTitle(), finding.GetDetail())
	}

	// A correction changes the board, and removing it restores the board.
	saved, err := s.arch.SaveArchitectureCorrection(t.Context(), keyed(&webv1.SaveArchitectureCorrectionRequest{RepositoryId: shop.id, Correction: &webv1.ArchitectureCorrection{
		Kind: webv1.ArchitectureCorrectionKind_ARCHITECTURE_CORRECTION_KIND_RENAME, ItemId: "a:internal", Text: "Order service",
	}}, requestKey()))
	if err != nil {
		t.Fatalf("The correction was refused (%s: %v).", connect.CodeOf(err), err)
	}
	if label := cardOf(s.board(t, graphID, info.GetRootId(), 0), "a:internal").GetLabel(); label != "Order service" {
		t.Fatalf("The renamed area is called %q.", label)
	}
	if _, err := s.arch.RemoveArchitectureCorrection(t.Context(), keyed(&webv1.RemoveArchitectureCorrectionRequest{RepositoryId: shop.id, CorrectionId: saved.Msg.GetCorrection().GetId()}, requestKey())); err != nil {
		t.Fatalf("The correction could not be removed (%s: %v).", connect.CodeOf(err), err)
	}
	if label := cardOf(s.board(t, graphID, info.GetRootId(), 0), "a:internal").GetLabel(); label != cards["a:internal"].GetLabel() {
		t.Fatalf("The area is still called %q after the correction was removed.", label)
	}

	// Both exports.
	data, name, media := s.export(t, graphID, webv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_JSON)
	var exported struct {
		SchemaVersion int               `json:"schema_version"`
		Items         []json.RawMessage `json:"items"`
		Links         []json.RawMessage `json:"links"`
	}
	if err := json.Unmarshal(data, &exported); err != nil || exported.SchemaVersion != 2 || len(exported.Items) < 38 || len(exported.Links) == 0 {
		t.Fatalf("The JSON export is wrong: version %d, %d items, %d links, %v.", exported.SchemaVersion, len(exported.Items), len(exported.Links), err)
	}
	t.Logf("JSON export %s (%s): %d bytes.", name, media, len(data))
	markdown, name, _ := s.export(t, graphID, webv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_MARKDOWN)
	if !strings.HasPrefix(string(markdown), "# Architecture of ") || !strings.HasSuffix(name, ".md") {
		t.Fatalf("The Markdown export is wrong: %s, %.80q.", name, markdown)
	}

	// The saved graph stays readable while the runner is offline, and nothing starts.
	s.stopRunner()
	s.waitOnline(t, false)
	if offline := s.board(t, graphID, info.GetRootId(), 0); len(offline.GetCards()) != len(system.GetCards()) {
		t.Fatalf("The saved graph is not readable while the runner is offline: %v.", offline)
	}
	if state := s.state(t, shop.id); state.GetGraph().GetId() != graphID {
		t.Fatalf("The state lost its graph while the runner is offline: %v.", state)
	}
	if _, err := s.arch.StartArchitectureAnalysis(t.Context(), keyed(&webv1.StartArchitectureAnalysisRequest{RepositoryId: shop.id, Checkout: shop.ref(), Refresh: true}, requestKey())); err == nil {
		failed, _ := s.follow(t, shop.id, 2*time.Minute, jobIs(webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED, webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED))
		t.Logf("A start while the runner is offline ended %s: %q.", failed.GetJob().GetState(), failed.GetJob().GetFailureSentence())
		if failed.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED || failed.GetJob().GetFailureSentence() == "" || failed.GetGraph().GetId() != graphID {
			t.Fatalf("A start while the runner is offline did not fail with a sentence and keep the graph: %v.", failed)
		}
	} else {
		t.Logf("A start while the runner is offline was refused: %v.", err)
	}
	s.runRunner(t)
	s.waitOnline(t, true)

	// An edit makes the graph stale. A refresh reads only the changed file again and shows the change.
	edited := filepath.Join(checkout, "internal", "api", "orders.go")
	body, err := os.ReadFile(edited)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(edited, append(body, []byte("\n// cancelOrder is planned.\nfunc cancelOrder() {}\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	// The server compares the graph with its checkout when a page opens, at most once in 30
	// seconds, so the test opens the page again until the comparison shows the edit.
	var stale *webv1.ArchitectureState
	for deadline := time.Now().Add(2 * time.Minute); ; {
		stale = s.state(t, shop.id)
		if stale.GetFreshness().GetStale() && stale.GetFreshness().GetRunnerOnline() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("The graph never became stale after the edit: %v.", stale.GetFreshness())
		}
		time.Sleep(2 * time.Second)
	}
	t.Logf("Freshness after the edit: %v.", stale.GetFreshness())
	if !slices.Contains(stale.GetFreshness().GetPaths(), "internal/api/orders.go") {
		t.Fatalf("The freshness does not name the edited file: %v.", stale.GetFreshness())
	}
	refresh := s.start(t, shop, true, requestKey())
	refreshed, _ := s.follow(t, shop.id, 2*time.Minute, func(state *webv1.ArchitectureState) bool {
		return state.GetJob().GetId() == refresh.GetJob().GetId() && state.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
	})
	t.Logf("The refresh ended %s with %d of %d files reused.", refreshed.GetJob().GetState(), refreshed.GetJob().GetFilesReused(), refreshed.GetJob().GetFilesTotal())
	if refreshed.GetJob().GetState() != webv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED || refreshed.GetJob().GetFilesReused() < 30 || refreshed.GetGraph().GetId() == graphID {
		t.Fatalf("The refresh did not reuse the unchanged files or did not draw a new graph: %v.", refreshed.GetJob())
	}
	newer := s.graph(t, shop.id, refreshed.GetGraph().GetId())
	changes := false
	for _, change := range newer.GetRecentChanges() {
		t.Logf("Recent change: %v.", change)
		changes = changes || strings.Contains(change.String(), "internal/api/orders.go")
	}
	if !changes || !refreshed.GetGraph().GetDirty() || len(refreshed.GetHistory()) == 0 || refreshed.GetHistory()[0].GetId() != graphID {
		t.Fatalf("The refreshed graph does not show the edit or keep the history: changes %v, dirty %v, history %d.", changes, refreshed.GetGraph().GetDirty(), len(refreshed.GetHistory()))
	}

	// A second repository sees nothing of the first, and nobody opened its page, so it has no job.
	other := filepath.Join(privateFolder(t), "notes")
	if err := os.MkdirAll(filepath.Join(other, "cmd", "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "cmd", "notes", "main.go"), []byte("// Command notes keeps notes.\npackage main\n\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git(t, other, "init", "--initial-branch=main")
	git(t, other, "add", ".")
	git(t, other, "commit", "-m", "Notes")
	notes := s.addRepository(t, other)
	if state := s.state(t, notes.id); state.GetGraph() != nil || state.GetJob() != nil {
		t.Fatalf("A new repository shows the state of another: %v.", state)
	}
	if _, err := s.arch.GetArchitectureGraph(t.Context(), connect.NewRequest(&webv1.GetArchitectureGraphRequest{RepositoryId: notes.id, GraphId: graphID})); err == nil {
		t.Fatal("A repository can read the graph of another repository.")
	}
	if n := s.rows(t, `SELECT count(*) FROM architecture_jobs WHERE repository_id = ?`, notes.id); n != 0 {
		t.Fatalf("A repository whose page nobody opened has %d jobs.", n)
	}
}

// cardOf finds a card of a board.
func cardOf(board *webv1.ArchitectureBoard, id string) *webv1.ArchitectureCard {
	for _, card := range board.GetCards() {
		if card.GetId() == id {
			return card
		}
	}
	return nil
}
