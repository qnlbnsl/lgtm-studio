package graph

import (
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// routeGraph builds the shop after a task's commit changed the order handler, whose file holds
// three routes: POST /orders on lines 10 to 40, GET /orders on lines 42 to 60 and GET /health on
// lines 70 to 74. The commit carries the given line evidence for the handler, or none.
func routeGraph(t *testing.T, spans []uint32, notes []ChangeNote) *Graph {
	t.Helper()
	previous := shopScan()
	previous.Revision = strings.Repeat("e", 40)
	scan := shopScan()
	for _, f := range scan.GetFiles() {
		if f.GetPath() == "server/orders/handler.go" {
			f.Hash = "h-changed"
		}
	}
	commit := &linkv1.ArchitectureScanCommit{Hash: queueCommit, Paths: []string{"server/orders/handler.go"}}
	if spans != nil {
		commit.Lines = []*linkv1.ArchitectureScanLines{{Path: "server/orders/handler.go", Spans: spans}}
	}
	scan.CommitsSince, scan.Commits = previous.GetRevision(), []*linkv1.ArchitectureScanCommit{commit}
	g, err := Build(Input{Scan: scan, Plan: shopPlan(), Previous: previous, Work: []Work{queueTask}, Notes: notes})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// TestAChangedRouteCarriesItsOwnNote checks that a route counts as changed only when the commit
// that decides its file's task changed the lines of its handler, that such a route is listed with
// its file and takes a note of its own, that a route of the same file whose handler did not change
// is not marked, and that a route without line evidence is never marked.
func TestAChangedRouteCarriesItsOwnNote(t *testing.T) {
	t.Parallel()
	const (
		listID   = "e:http GET /orders"
		placeID  = "e:http POST /orders"
		healthID = "e:http GET /health"
	)
	// The commit changed lines 45 to 47 and removed lines after line 61: inside GET /orders only.
	g := routeGraph(t, []uint32{45, 47, 61, 62}, nil)
	routes := map[string]string{}
	for _, c := range g.Summary().GetRecentChanges() {
		if c.GetRoute() != "" {
			routes[c.GetItemId()] = c.GetRoute()
			if c.GetPath() != "server/orders/handler.go" || c.GetTaskId() != queueTask.TaskID || c.GetNote() != "" {
				t.Errorf("the change of the route = %v", c)
			}
		}
	}
	if len(routes) != 1 || routes[listID] != "GET /orders" {
		t.Fatalf("the changed routes = %v, want GET /orders only", routes)
	}
	if c := g.card(g.byID[listID]); c.GetChanged() != 1 || c.GetChangeTaskId() != queueTask.TaskID || c.GetChangeNote() != "" {
		t.Errorf("the card of the changed route = %v", c)
	}
	for _, id := range []string{placeID, healthID} {
		if c := g.card(g.byID[id]); c.GetChanged() != 0 || c.GetChangeTaskId() != "" {
			t.Errorf("the card of %s, whose handler did not change, is marked: %v", id, c)
		}
		if _, why := g.ChangeNoteTarget(id); why == "" {
			t.Errorf("the route %s, whose handler did not change, takes a note", id)
		}
	}
	if _, total := g.PendingChangeNotes(10); total != 2 {
		t.Errorf("the candidates for a note = %d, want the handler file and its changed route", total)
	}
	// The route takes a note of its own, also when the agent names it as it reads on its card.
	target, why := g.ChangeNoteTarget("GET /orders")
	if why != "" || target.Item != listID {
		t.Fatalf("the changed route is no target: %q %q", target.Item, why)
	}
	note := "Now lists only the open orders, in the order they arrived, which the queue needed."
	if reason := CheckChangeNote(target, note); reason != "" {
		t.Fatalf("the note of the route is refused: %s", reason)
	}
	g = routeGraph(t, []uint32{45, 47}, []ChangeNote{{Item: listID, TaskID: queueTask.TaskID, Note: note}})
	if c := g.card(g.byID[listID]); c.GetChangeNote() != note {
		t.Errorf("the card of the changed route notes %q", c.GetChangeNote())
	}
	if c := g.card(g.byID["f:server/orders/handler.go"]); c.GetChangeNote() != "" {
		t.Errorf("the handler file carries the note of its route: %q", c.GetChangeNote())
	}

	// Without line evidence, no route of the changed file is marked.
	g = routeGraph(t, nil, nil)
	for _, c := range g.Summary().GetRecentChanges() {
		if c.GetRoute() != "" {
			t.Errorf("a route without line evidence is listed: %v", c)
		}
	}
	for _, id := range []string{listID, placeID, healthID} {
		if c := g.card(g.byID[id]); c.GetChanged() != 0 {
			t.Errorf("the route %s is marked without line evidence", id)
		}
		if _, why := g.ChangeNoteTarget(id); why == "" {
			t.Errorf("the route %s takes a note without line evidence", id)
		}
	}
}

// TestAnAreaCarriesANoteOnlyWhenTheAgentWritesOne checks that an area that holds changed cards
// shows their count and the task, carries no note of its own, and shows one that the agent wrote.
func TestAnAreaCarriesANoteOnlyWhenTheAgentWritesOne(t *testing.T) {
	t.Parallel()
	g := workGraph(t)
	area := g.n[g.parent[g.byID["f:server/orders/store.go"]]].id
	if c := g.card(g.byID[area]); c.GetChanged() == 0 || c.GetChangeTaskId() != queueTask.TaskID || c.GetChangeNote() != "" {
		t.Fatalf("the area of the changed store = %v", c)
	}
	target, why := g.ChangeNoteTarget(area)
	if why != "" || target.TaskID != queueTask.TaskID {
		t.Fatalf("the area takes no note: %q", why)
	}
	note := "Now keeps the queue of open orders apart from the finished ones, which the page reads."
	g = workGraphWithNotes(t, []ChangeNote{{Item: area, TaskID: queueTask.TaskID, Note: note}})
	if c := g.card(g.byID[area]); c.GetChangeNote() != note {
		t.Errorf("the area notes %q, want the agent's note", c.GetChangeNote())
	}
	if _, why := g.ChangeNoteTarget("a:web"); why == "" && g.nnote[g.byID["a:web"]] < 0 {
		t.Error("an area without changed cards takes a note")
	}
}

// largeTaskGraph builds the shop after one task changed thirty files of the catalog and a test, with
// the given saved notes.
func largeTaskGraph(t *testing.T, notes []ChangeNote) *Graph {
	t.Helper()
	previous := shopScan()
	previous.Revision = strings.Repeat("e", 40)
	scan := shopScan()
	var paths []string
	for _, f := range scan.GetFiles() {
		if strings.HasPrefix(f.GetPath(), "server/catalog/") || f.GetPath() == "server/orders/handler_test.go" {
			f.Hash = "h-changed"
			paths = append(paths, f.GetPath())
		}
	}
	if len(paths) != 31 {
		t.Fatalf("the fixture changes %d files, want 30 and a test", len(paths))
	}
	scan.CommitsSince = previous.GetRevision()
	scan.Commits = []*linkv1.ArchitectureScanCommit{{Hash: queueCommit, Paths: paths}}
	g, err := Build(Input{Scan: scan, Plan: shopPlan(), Previous: previous, Work: []Work{queueTask}, Notes: notes})
	if err != nil {
		t.Fatal(err)
	}
	return g
}

// catalogNote is a note of its own for one catalog file.
func catalogNote(i int) ChangeNote {
	return ChangeNote{Item: fmt.Sprintf("f:server/catalog/item%02d.go", i%8+1), TaskID: queueTask.TaskID,
		Note: fmt.Sprintf("Catalog step %d now sorts its items for the queue of open orders.", i)}
}

// TestTheAgentChoosesTheNotesOfALargeTask checks that a task with thirty changed files ends with the
// notes that the agent chose and no others, that a test takes no note, that at most fifteen notes
// apply, that the job asks for three, and that the notes leave the coverage as it is.
func TestTheAgentChoosesTheNotesOfALargeTask(t *testing.T) {
	t.Parallel()
	g := largeTaskGraph(t, nil)
	if done, wanted := g.ChangeNoteProgress(); done != 0 || wanted != MinChangeNotes {
		t.Fatalf("progress = %d of %d, want 0 of %d", done, wanted, MinChangeNotes)
	}
	if _, total := g.PendingChangeNotes(maxNoteCandidates); total != 30 {
		t.Errorf("the candidates = %d, want the 30 files without the test", total)
	}
	if _, why := g.ChangeNoteTarget("server/orders/handler_test.go"); why != noteTest {
		t.Errorf("a changed test is refused with %q, want the refusal of a test", why)
	}
	coverage := g.Info().GetCoverage()

	// The agent chose five cards. Only they carry a note; the other 25 show none.
	var chosen []ChangeNote
	for i := range 5 {
		n := catalogNote(i)
		n.Item = fmt.Sprintf("f:server/catalog/prices/price%02d.go", i+1)
		chosen = append(chosen, n)
	}
	g = largeTaskGraph(t, chosen)
	if done, wanted := g.ChangeNoteProgress(); done != 5 || wanted != MinChangeNotes {
		t.Errorf("progress with the chosen notes = %d of %d", done, wanted)
	}
	noted := 0
	for _, c := range g.Summary().GetRecentChanges() {
		if c.GetNote() != "" {
			noted++
		}
	}
	if noted != 5 {
		t.Errorf("%d changes carry a note, want the 5 chosen", noted)
	}
	if _, total := g.PendingChangeNotes(maxNoteCandidates); total != 25 {
		t.Errorf("%d cards are left without a note, want 25", total)
	}
	if !proto.Equal(g.Info().GetCoverage(), coverage) {
		t.Errorf("the notes changed the coverage: %v, was %v", g.Info().GetCoverage(), coverage)
	}

	// Sixteen saved notes: the sixteenth does not apply.
	var many []ChangeNote
	for i := range 16 {
		n := catalogNote(i)
		switch {
		case i < 8:
			n.Item = fmt.Sprintf("f:server/catalog/item%02d.go", i+1)
		default:
			n.Item = fmt.Sprintf("f:server/catalog/prices/price%02d.go", i-7)
		}
		many = append(many, n)
	}
	g = largeTaskGraph(t, many)
	if done, _ := g.ChangeNoteProgress(); done != MaxChangeNotes {
		t.Errorf("%d notes apply, want %d", done, MaxChangeNotes)
	}
	if got := g.ChangeNotes()["f:server/catalog/prices/price08.go"]; got != "" {
		t.Errorf("the sixteenth note applies: %q", got)
	}
}
