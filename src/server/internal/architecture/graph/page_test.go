package graph

import (
	"encoding/json"
	"regexp"
	"strings"
	"testing"
	"time"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// pageOf builds the shop with a person's note, uncommitted files and a stated checkout path, and
// exports it as a page with the chosen parts.
func pageOf(t *testing.T, contents *lgtmv1.ArchitectureExportContents) (string, pageData) {
	t.Helper()
	scan := shopScan()
	// The scan reports uncommitted files, among them a private file and a path outside the checkout.
	scan.Dirty = true
	scan.DirtyPaths = []string{"server/orders/handler.go", ".env", "/home/someone/shop/notes.txt"}
	g, err := Build(Input{
		ID: "graph-1", RepositoryID: "repo-1", JobID: "job-1", CreatedAt: time.Date(2026, 12, 15, 11, 0, 0, 0, time.UTC),
		Scan: scan, Plan: shopPlan(), AgentReviewed: true, ClientID: "client-1", ClientName: "laptop",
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
		if it.Kind == "symbol" {
			t.Errorf("the page holds the definition %s", it.ID)
		}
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
	var crosses bool
	for _, l := range data.Links {
		if int(l[0].(float64)) == number["f:web/src/api/client.ts"] && int(l[1].(float64)) == number["f:server/orders/handler.go"] && l[2] == "http" && l[4].(float64) == 1 {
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
