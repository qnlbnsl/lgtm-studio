package graph

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// pageOf builds the shop with a person's note, uncommitted files and a stated checkout path, and
// exports it as a page with the chosen parts. A change may adjust the scan and the plan first.
func pageOf(t *testing.T, contents *lgtmv1.ArchitectureExportContents, changes ...func(*linkv1.ArchitectureScan, *lgtmv1.ArchitecturePlan)) (string, pageData) {
	t.Helper()
	scan, plan := shopScan(), shopPlan()
	for _, change := range changes {
		change(scan, plan)
	}
	// The scan reports uncommitted files, among them a private file and a path outside the checkout.
	scan.Dirty = true
	scan.DirtyPaths = []string{"server/orders/handler.go", ".env", "/home/someone/shop/notes.txt"}
	g, err := Build(Input{
		ID: "graph-1", RepositoryID: "repo-1", JobID: "job-1", CreatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC),
		Scan: scan, Plan: plan, AgentReviewed: true, ClientID: "client-1", ClientName: "laptop",
		Corrections: []*lgtmv1.ArchitectureCorrection{{Id: "note", Kind: correctNote, ItemId: "a:web", Text: "A note of a person."}},
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	name, media, raw, err := g.Export(lgtmv1.ArchitectureExportFormat_ARCHITECTURE_EXPORT_FORMAT_HTML, contents)
	if err != nil {
		t.Fatal(err)
	}
	if name != "architecture-0123456789ab.html" || media != "text/html; charset=utf-8" {
		t.Errorf("name %q, media type %q", name, media)
	}
	page := string(raw)
	at := strings.Index(page, `<script type="application/json" id="architecture-data">`)
	end := strings.Index(page[at:], "</script>")
	if at < 0 || end < 0 {
		t.Fatalf("the page holds no data")
	}
	var data pageData
	body := page[at+len(`<script type="application/json" id="architecture-data">`) : at+end]
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		t.Fatalf("the data of the page does not parse: %v", err)
	}
	return page, data
}

func TestAnExportedPageOpensOfflineAndKeepsPrivateThingsOut(t *testing.T) {
	t.Parallel()
	all := &lgtmv1.ArchitectureExportContents{Flows: true, Notes: true, RecentWork: true, Health: true}
	page, data := pageOf(t, all)

	// The page loads nothing: no address of a network, no file beside it, and a policy that allows
	// only its own script and style.
	for _, banned := range []string{"http://", "https://", "src=", "href=", "@import", "//cdn", "fetch(", "XMLHttpRequest", "WebSocket"} {
		if strings.Contains(page, banned) {
			t.Errorf("the page holds %q", banned)
		}
	}
	if regexp.MustCompile(`url\(\s*['"]?[^#'"\s]`).MatchString(page) {
		t.Errorf("the page names an address outside itself")
	}
	if !strings.Contains(page, `content="default-src &#39;none&#39;; script-src &#39;sha256-`) {
		t.Errorf("the page has no policy that blocks a network")
	}
	// The data cannot close its element: encoding/json writes < as an escape.
	if strings.Count(page, "</script>") != 2 {
		t.Errorf("the page has %d ends of a script", strings.Count(page, "</script>"))
	}

	// No client, no checkout, no absolute path, no private file and no line text of a source file.
	for _, banned := range []string{"laptop", "client-1", "/home/", ".env", "notes.txt", "h-web/", "h-server/"} {
		if strings.Contains(page, banned) {
			t.Errorf("the page holds %q", banned)
		}
	}
	if regexp.MustCompile(`"(?:f|e)":"/`).MatchString(page) || regexp.MustCompile(`"[A-Za-z]:\\\\`).MatchString(page) {
		t.Errorf("the page holds an absolute path")
	}

	// The system view, the boards inside, and the endpoints are there.
	number := map[string]int{}
	for i, it := range data.Items {
		number[it.ID] = i
	}
	for _, id := range []string{"sys", "a:web", "a:server.orders", "f:server/orders/handler.go", "e:http POST /orders", "t:table orders", "x:host:pay.example.com"} {
		if _, ok := number[id]; !ok {
			t.Errorf("the page lacks %s", id)
		}
	}
	if data.Items[0].ID != "sys" || data.Items[0].Parent != -1 || data.Items[number["a:web"]].Parent != 0 {
		t.Errorf("the system is not the root of the page")
	}
	if ep := data.Items[number["e:http POST /orders"]]; ep.Method != "POST" || ep.Address != "/orders" {
		t.Errorf("the endpoint has method %q and address %q", ep.Method, ep.Address)
	}
	// A connection ends at the file, or at a definition or an endpoint of it.
	within := func(x any, file string) bool {
		at := int(x.(float64))
		return at == number[file] || data.Items[at].Parent == number[file]
	}
	var crosses bool
	for _, l := range data.Links {
		if within(l[0], "f:web/src/api/client.ts") && within(l[1], "f:server/orders/handler.go") && l[2] == "http" && l[4].(float64) == 1 {
			crosses = true
		}
	}
	if !crosses {
		t.Errorf("the page lacks the request from the website to the server across a process boundary")
	}
	if len(data.Tour) == 0 || len(data.Flows) != 1 || len(data.Flows[0].Steps) < 2 {
		t.Fatalf("tour %d, flows %d", len(data.Tour), len(data.Flows))
	}
	if !data.Contents.Flows || !data.Contents.Notes || !data.Contents.Recent || !data.Contents.Health {
		t.Errorf("the chosen parts are %+v", data.Contents)
	}
	if notes := data.Items[number["a:web"]].Notes; len(notes) != 1 || notes[0] != "A note of a person." {
		t.Errorf("the notes of the website are %q", notes)
	}
	if len(data.Changes) != 1 || data.Changes[0].Path != "server/orders/handler.go" {
		t.Errorf("the recent work is %+v", data.Changes)
	}
	if len(data.Findings) == 0 {
		t.Errorf("the page holds no finding")
	}
	for _, f := range data.Findings {
		for _, ev := range f.Evidence {
			if strings.HasPrefix(ev, "/") || strings.Contains(ev, ".env") {
				t.Errorf("the finding %q points at %q", f.Title, ev)
			}
		}
	}
	for _, s := range data.Flows[0].Steps {
		if s.Item < 0 || s.Item >= len(data.Items) {
			t.Errorf("the step %q names no item of the page", s.Label)
		}
	}

	// Without the optional parts, the flows, the notes, the recent work and the health stay out.
	none, empty := pageOf(t, nil)
	if len(empty.Flows) != 0 || len(empty.Changes) != 0 || len(empty.Findings) != 0 || empty.Contents != (pageContents{}) {
		t.Errorf("a page without its parts holds flows %d, changes %d, findings %d, %+v", len(empty.Flows), len(empty.Changes), len(empty.Findings), empty.Contents)
	}
	for _, s := range empty.Screens {
		if len(s.Walk) != 0 {
			t.Errorf("a page without flows plays the screen %q", s.Label)
		}
	}
	for _, banned := range []string{"A note of a person.", data.Flows[0].Title} {
		if strings.Contains(none, banned) {
			t.Errorf("a page without its parts holds %q", banned)
		}
	}
	if len(empty.Items) != len(data.Items) || len(empty.Tour) != len(data.Tour) {
		t.Errorf("a page without its parts lost items or the tour")
	}
	// Each part can be left out alone.
	_, noNotes := pageOf(t, &lgtmv1.ArchitectureExportContents{Flows: true, RecentWork: true, Health: true})
	if noNotes.Contents.Notes || len(noNotes.Items[number["a:web"]].Notes) != 0 || len(noNotes.Flows) != 1 {
		t.Errorf("a page without notes holds %+v", noNotes.Contents)
	}
	_, noFlows := pageOf(t, &lgtmv1.ArchitectureExportContents{Notes: true, RecentWork: true, Health: true})
	if noFlows.Contents.Flows || len(noFlows.Flows) != 0 || !noFlows.Contents.Notes {
		t.Errorf("a page without flows holds %+v", noFlows.Contents)
	}
}

// The page carries what the controls of the board need: the definitions of each file, the kind of
// a definition and of a store, and the sentences in developer terms. Its script is the viewer with
// pan, zoom, filters, technical detail, definitions and a place kept in the fragment of the
// address, and the policy of the page allows exactly that script to run. A definition of a private
// file stays out with its file.
func TestAnExportedPageCarriesTheControlsOfTheBoard(t *testing.T) {
	t.Parallel()
	technical := "Preact screens built with Vite that call the server over fetch with JSON."
	page, data := pageOf(t, &lgtmv1.ArchitectureExportContents{Flows: true}, func(_ *linkv1.ArchitectureScan, plan *lgtmv1.ArchitecturePlan) {
		for _, a := range plan.GetAreas() {
			if a.GetId() == "web" {
				a.Technical = technical
			}
		}
	})
	if data.Version != 2 {
		t.Errorf("the page has version %d", data.Version)
	}
	number := map[string]int{}
	for i, it := range data.Items {
		number[it.ID] = i
	}
	file, ok := number["f:server/orders/handler.go"]
	if !ok {
		t.Fatalf("the page lacks the handler file")
	}
	var defs []string
	for _, it := range data.Items {
		if it.Kind != "symbol" {
			continue
		}
		parent := data.Items[it.Parent]
		if parent.Kind != "file" || parent.Path != it.Path {
			t.Errorf("the definition %s stands under %s %q", it.ID, parent.Kind, parent.Path)
		}
		if it.Parent == file {
			defs = append(defs, it.Label+" "+it.Detail)
		}
	}
	if strings.Join(defs, ", ") != "PlaceOrder function, ListOrders function, Health function" {
		t.Errorf("the definitions of the handler are %q", defs)
	}
	if def := data.Items[number["s:server/orders/handler.go#PlaceOrder"]]; def.Line != 10 || def.Summary != "Stores a new order and tells the worker." {
		t.Errorf("the definition PlaceOrder is %+v", def)
	}
	if got := data.Items[number["a:web"]].Technical; got != technical {
		t.Errorf("the technical sentence of the website is %q", got)
	}
	if got := data.Items[number["t:table orders"]].Detail; got != "table" {
		t.Errorf("the kind of the orders table is %q", got)
	}
	// A call of a definition ends at the definition, so the board of its file shows the arrow.
	var toDefinition bool
	for _, l := range data.Links {
		if data.Items[int(l[1].(float64))].ID == "s:server/orders/store.go#InsertOrder" && l[2] == "call" {
			toDefinition = true
		}
	}
	if !toDefinition {
		t.Errorf("no call of the page ends at the definition InsertOrder")
	}

	// The policy allows the one script of the page by its hash, so the viewer runs and nothing else does.
	script := page[strings.LastIndex(page, "<script>")+len("<script>") : strings.LastIndex(page, "</script>")]
	sum := sha256.Sum256([]byte(script))
	// The policy is an attribute, so html/template writes a quote or a plus sign of the hash as a character reference.
	policy := regexp.MustCompile(`http-equiv="Content-Security-Policy" content="([^"]*)"`).FindStringSubmatch(page)
	if policy == nil || !strings.Contains(html.UnescapeString(policy[1]), "script-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"';") {
		t.Errorf("the policy does not allow the script of the page")
	}
	for _, control := range []string{"Zoom in", "Zoom out", "'Fit'", "Filters of the map", "Technical detail", "Kinds of link", "Cards by status",
		"Definitions", "In developer terms:", "replaceState", "hashchange", "pointermove", "wheel"} {
		if !strings.Contains(script, control) {
			t.Errorf("the viewer lacks %q", control)
		}
	}
	// No link to a file of the computer, and no element that loads or links anything.
	for _, banned := range []string{"file:", "<a ", "<link", "<img", "<iframe", "import(", "localStorage"} {
		if strings.Contains(page, banned) {
			t.Errorf("the page holds %q", banned)
		}
	}

	// A private file and its definitions stay out of the page.
	private, hidden := pageOf(t, nil, func(scan *linkv1.ArchitectureScan, _ *lgtmv1.ArchitecturePlan) {
		for _, f := range scan.GetFiles() {
			if f.GetPath() == "server/orders/store.go" {
				f.Category = linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_PRIVATE
			}
		}
	})
	for _, it := range hidden.Items {
		if it.Path == "server/orders/store.go" {
			t.Errorf("the page holds %s of a private file", it.ID)
		}
	}
	for _, banned := range []string{"InsertOrder", "SelectOrders"} {
		if strings.Contains(private, banned) {
			t.Errorf("the page holds the definition %q of a private file", banned)
		}
	}
}
