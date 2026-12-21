package architecture

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
)

// TestTheAgentChoosesTheNotesOfALargeTask checks on SQLite and PostgreSQL that a task with thirty
// changed files ends complete with only the notes that the agent chose, without a warning and
// without asking for more, and that a sixteenth note is refused.
func TestTheAgentChoosesTheNotesOfALargeTask(t *testing.T) {
	t.Parallel()
	onBothStores(t, agentChoosesTheNotesOfALargeTask)
}

func agentChoosesTheNotesOfALargeTask(t *testing.T, f *fixture) {
	id, paths := f.describingWithNotes(30, 30, 0)
	f.until("the job waits for the notes", func() bool { return f.job(id).describing() })
	if job := f.job(id); job.notesNeeded != graph.MinChangeNotes {
		t.Fatalf("The job asks for %d notes, want %d.", job.notesNeeded, graph.MinChangeNotes)
	}
	var chosen []*linkv1.ArchitectureChangeNote
	for _, path := range paths[:5] {
		chosen = append(chosen, noteOf(path))
	}
	if result := f.notes(f.agentNow(), chosen...); !result.GetAccepted() {
		t.Fatalf("The chosen notes were refused: %q", result.GetText())
	}
	ended := f.ended(id)
	if ended.state != jobSucceeded || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE ||
		ended.notesDone != 5 || slices.ContainsFunc(ended.warnings, func(w string) bool { return strings.HasPrefix(w, "The changed cards carry") }) {
		t.Fatalf("The chosen notes did not end the job complete: %+v %v", jobView(ended), ended.warnings)
	}
	if _, sends := f.chats.counts(); sends != 0 {
		t.Fatalf("The agent was asked %d times for more notes.", sends)
	}
	if got := f.savedNotes(); got != 5 {
		t.Fatalf("The repository holds %d notes, want the 5 chosen.", got)
	}

	// Sixteen notes in one batch are refused whole with the limit of one call, which is the limit of
	// the graph, and nothing is saved.
	id, paths = f.describingWithNotes(30, 30, 0, "second")
	f.until("the second job waits for the notes", func() bool { return f.job(id).describing() })
	var many []*linkv1.ArchitectureChangeNote
	for _, path := range paths[:graph.MaxChangeNotes+1] {
		many = append(many, noteOf(path))
	}
	before := f.savedNotes()
	result := f.notes(f.agentNow(), many...)
	if result.GetAccepted() || result.GetText() != toolNotesTooMany {
		t.Fatalf("Sixteen notes in one call were not refused whole: %q", result.GetText())
	}
	if got := f.savedNotes(); got != before || !f.job(id).describing() {
		t.Fatalf("A refused batch saved %d notes, or ended the job.", got-before)
	}
	// Across calls, the graph still carries at most fifteen: two notes, then fourteen more, saves
	// thirteen of them and refuses the last with the limit of the graph.
	if result := f.notes(f.agentNow(), many[:2]...); !result.GetAccepted() {
		t.Fatalf("Two notes were refused: %q", result.GetText())
	}
	result = f.notes(f.agentNow(), many[2:]...)
	if result.GetAccepted() || !strings.Contains(result.GetText(), "notes[14]") || !strings.Contains(result.GetText(), toolNotesFull) ||
		strings.Contains(result.GetText(), "notes[13]") {
		t.Fatalf("The note past the fifteenth was not refused alone: %q", result.GetText())
	}
	if ended := f.ended(id); ended.notesDone != graph.MaxChangeNotes || ended.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		t.Fatalf("The second job ended as %+v", jobView(ended))
	}
}

// TestARouteTakesANoteAndATestTakesNone checks on SQLite and PostgreSQL, with the real graph, that
// a route whose handler a task's commit changed takes a note of its own on its card, that a route
// whose handler did not change and a test that the task changed take none, and that the notes
// leave the coverage as it is.
func TestARouteTakesANoteAndATestTakesNone(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, f *fixture) {
		f.succeed(false)
		before := strings.Repeat("1", 40)
		commit := strings.Repeat("a", 40)
		task := f.addTask(f.repo, newID(t), 3, 1, 1, "Take refunds", "Refunds.", "The server takes refunds.", commit)
		storeTest := &linkv1.ArchitectureScanFile{Path: "server/orders/store_test.go", Category: linkv1.ArchitectureFileCategory_ARCHITECTURE_FILE_CATEGORY_TEST,
			Language: "go", Process: "server", Lines: 30, Bytes: 600, Hash: "test"}
		next := realScan(strings.Repeat("2", 40), storeTest)
		for _, file := range next.GetFiles() {
			switch file.GetPath() {
			case "server/orders/store.go":
				file.Hash = "changed"
				file.Symbols = append(file.Symbols, &linkv1.ArchitectureScanSymbol{Name: "Health", Kind: "function", Line: 32, EndLine: 36, Exported: true})
			case "server/orders/store_test.go":
			default:
				file.Hash = before + file.GetPath()
			}
		}
		next.Endpoints = []*linkv1.ArchitectureScanEndpoint{
			{Id: "http POST /refunds", Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP, Method: "POST", Address: "/refunds",
				Path: "server/orders/store.go", Line: 10, Symbol: "Save", Process: "server"},
			{Id: "http GET /health", Kind: linkv1.ArchitectureEndpointKind_ARCHITECTURE_ENDPOINT_KIND_HTTP, Method: "GET", Address: "/health",
				Path: "server/orders/store.go", Line: 32, Symbol: "Health", Process: "server"},
		}
		next.CommitsSince = before
		next.Commits = []*linkv1.ArchitectureScanCommit{{Hash: commit, Paths: []string{"server/orders/store.go", "server/orders/store_test.go"},
			Lines: []*linkv1.ArchitectureScanLines{{Path: "server/orders/store.go", Spans: []uint32{12, 14}}}}}
		f.hub.set(func(h *fakeHub) { h.next = next })
		job := f.startJob(true, true)
		f.planning(job.GetId())
		if result := f.submit("agent-1", realPlan()); !result.GetAccepted() {
			t.Fatalf("The plan was refused: %v", result)
		}
		f.until("the job describes", func() bool { return f.job(job.GetId()).describing() })
		graphID := f.job(job.GetId()).graphID
		card := func(id string) *lgtmv1.ArchitectureCard {
			item, err := f.svc.GetArchitectureItem(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureItemRequest{GraphId: graphID, ItemId: id}))
			if err != nil {
				t.Fatal(err)
			}
			return item.Msg.GetItem().GetCard()
		}
		coverage := f.state(f.repo).GetGraph().GetCoverage()

		if result := f.notes("agent-1", &linkv1.ArchitectureChangeNote{Item: "server/orders/store_test.go",
			Note: "Checks that a refund is saved once, which the refund flow relies on."}); result.GetAccepted() || !strings.Contains(result.GetText(), "is a test") {
			t.Errorf("A note on a test was not refused as a test: %q", result.GetText())
		}
		if result := f.notes("agent-1", &linkv1.ArchitectureChangeNote{Item: "GET /health",
			Note: "Answers whether the order service is up, which nothing of the refunds needed."}); result.GetAccepted() || !strings.Contains(result.GetText(), "names no card that changed") {
			t.Errorf("A note on a route whose handler did not change was accepted: %q", result.GetText())
		}
		routeNote := "Now takes a refund request for an order, so that a customer can ask for the money back."
		if result := f.notes("agent-1", &linkv1.ArchitectureChangeNote{Item: "POST /refunds", Note: routeNote}); !result.GetAccepted() {
			t.Fatalf("The note of the changed route was refused: %q", result.GetText())
		}
		if c := card("e:http POST /refunds"); c.GetChangeNote() != routeNote || c.GetChangeTaskId() != task || c.GetChanged() != 1 {
			t.Errorf("The card of the changed route = %v", c)
		}
		for _, id := range []string{"e:http GET /health", "f:server/orders/store_test.go", "f:server/orders/store.go"} {
			if c := card(id); c.GetChangeNote() != "" {
				t.Errorf("The card %s carries the note %q.", id, c.GetChangeNote())
			}
		}
		if got := f.state(f.repo).GetGraph().GetCoverage(); !proto.Equal(got, coverage) || coverage == nil {
			t.Errorf("The note changed the coverage: %v, was %v", got, coverage)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, withTeams(t, false))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, withTeams(t, true))
	})
}

// TestTheDescribeLimitsMatchTheContract checks that the server takes as many descriptions and notes
// in one call as the link contract states, 40 and 15, and that the note bound is the bound of the
// graph.
func TestTheDescribeLimitsMatchTheContract(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("../../../contracts/proto/lgtm/link/v1/architecture.proto")
	if err != nil {
		t.Fatal(err)
	}
	bound := func(pattern string) int {
		match := regexp.MustCompile(pattern).FindSubmatch(source)
		if match == nil {
			t.Fatalf("The link contract states no bound for %q.", pattern)
		}
		n, _ := strconv.Atoi(string(match[1]))
		return n
	}
	if got := bound(`// At most (\d+) descriptions\.`); got != describeBatch {
		t.Errorf("The contract allows %d descriptions in one call, the server %d.", got, describeBatch)
	}
	if got := bound(`// At most (\d+) notes on changed cards`); got != graph.MaxChangeNotes {
		t.Errorf("The contract allows %d notes in one call, the graph carries %d.", got, graph.MaxChangeNotes)
	}
	if !strings.Contains(toolNotesTooMany, strconv.Itoa(graph.MaxChangeNotes)+" notes") || strings.Contains(toolNotesTooMany, "40") {
		t.Errorf("The refusal of too many notes names another bound: %q", toolNotesTooMany)
	}
}
