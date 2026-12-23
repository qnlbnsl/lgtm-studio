package architecture

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// breadSpecification is the specification of a product that has no code yet.
const breadSpecification = "A corner bakery sells bread online. A buyer picks loaves on a website and pays by card. The bakery sees the orders of the day."

// breadBlueprint is the blueprint that the stand-in agent plans from breadSpecification.
func breadBlueprint() *lgtmv1.ArchitecturePlan {
	return &lgtmv1.ArchitecturePlan{Name: "Corner bakery", Summary: "Sells bread online.",
		Areas: []*lgtmv1.ArchitecturePlanArea{
			{Id: "web", Label: "Shop website", Summary: "Shows the loaves of the day and takes orders."},
			{Id: "orders", Label: "Order service", Summary: "Accepts orders and charges the card."},
			{Id: "records", Label: "Order records", Summary: "Keeps every order of the day."},
		},
		Links: []*lgtmv1.ArchitecturePlanLink{
			{From: "web", To: "orders", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP, Reason: "The website sends each order."},
			{From: "orders", To: "records", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_WRITE, Reason: "Each order is kept."},
		},
		Flows: []*lgtmv1.ArchitecturePlanFlow{{Id: "buy", Title: "A buyer orders a loaf",
			Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}, {Item: "orders"}, {Item: "records"}}}},
	}
}

// startBlueprint asks for a blueprint of the first repository, from a specification or with a change.
func (f *fixture) startBlueprint(specification, path, change string) *lgtmv1.ArchitectureJob {
	f.t.Helper()
	response, err := f.svc.StartArchitectureBlueprint(f.t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureBlueprintRequest{
		RepositoryId: f.repo, Checkout: f.checkout(f.folder), Harness: "claude", SignInId: "sign-in-1", ModelId: "model-1",
		Specification: specification, SpecificationPath: path, Change: change,
	}))
	if err != nil {
		f.t.Fatalf("The blueprint did not start: %v", err)
	}
	if response.Msg.GetAlreadyRunning() || !response.Msg.GetJob().GetBlueprint() {
		f.t.Fatalf("The blueprint started as %v.", response.Msg)
	}
	return response.Msg.GetJob()
}

// planBlueprint runs one blueprint job to its end with the stand-in agent, which submits a plan.
func (f *fixture) planBlueprint(specification, path, change string, plan *lgtmv1.ArchitecturePlan) jobRow {
	f.t.Helper()
	job := f.startBlueprint(specification, path, change)
	f.planning(job.GetId())
	agent := f.state(f.repo).GetAgentId()
	if result := f.submit(agent, plan); !result.GetAccepted() {
		f.t.Fatalf("The blueprint was refused: %s", result.GetText())
	}
	ended := f.ended(job.GetId())
	if ended.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED {
		f.t.Fatalf("The blueprint job ended as %v: %s", ended.state, ended.failureSentence)
	}
	return ended
}

// boardLabels lists the labels of the cards of a board, and fails when a card's planned mark is not
// the one wanted.
func boardLabels(t *testing.T, board *lgtmv1.ArchitectureBoard, planned bool) []string {
	t.Helper()
	var labels []string
	for _, card := range board.GetCards() {
		if card.GetPlanned() != planned {
			t.Fatalf("The card %s is planned: %t, want %t.", card.GetId(), card.GetPlanned(), planned)
		}
		labels = append(labels, card.GetLabel())
	}
	slices.Sort(labels)
	return labels
}

func TestABlueprintIsPlannedFromASpecificationAndKeptApartFromTheScannedMap(t *testing.T) {
	t.Parallel()
	realOnBothStores(t, aBlueprintIsPlannedAndKeptApart)
}

// aBlueprintIsPlannedAndKeptApart plans a blueprint beside a scanned graph, redraws it with a change
// and undoes the change. The scanned graph, the map tools and the newest graph stay as they were.
func aBlueprintIsPlannedAndKeptApart(t *testing.T, f *fixture) {
	scanned := f.succeed(false)
	graphs := f.rows("architecture_graphs", f.repo)
	f.shareMap(f.repo, true)

	job := f.startBlueprint(breadSpecification, "docs/bakery.md", "")
	if job.GetFilesTotal() != 0 || job.GetStage() != lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING {
		t.Fatalf("A blueprint job starts as %v.", job)
	}
	f.planning(job.GetId())
	if f.hub.count("start") != 1 {
		t.Fatalf("The blueprint asked the runner to scan: %d scans in all.", f.hub.count("start"))
	}
	opening := f.chats.lastStart().text
	if !strings.Contains(opening, breadSpecification) || !strings.Contains(opening, "from docs/bakery.md") ||
		!strings.Contains(opening, "Read the specification only") {
		t.Fatalf("The agent's opening lacks the specification or its limits: %q", opening)
	}
	agent := f.state(f.repo).GetAgentId()

	// The agent of a blueprint reads the specification only: every other tool is refused.
	if text := f.lookup(agent).GetArchitecture().GetText(); text != toolBlueprintOnly {
		t.Fatalf("A lookup during a blueprint answered %q.", text)
	}
	if text := f.tool(agent, f.machine, readSource("server/main.go", 1, 10)).GetArchitecture().GetText(); text != toolBlueprintOnly {
		t.Fatalf("A read of the source during a blueprint answered %q.", text)
	}
	// Its plan is checked for structure, and a path is refused because no code exists.
	withPath := breadBlueprint()
	withPath.Areas[0].Paths = []string{"web/**"}
	withPath.Links[0].To = "server/main.go"
	if result := f.submit(agent, withPath); result.GetAccepted() ||
		!strings.Contains(result.GetText(), "areas[0].paths") || !strings.Contains(result.GetText(), "links[0].to") {
		t.Fatalf("A blueprint with paths was answered %q.", result.GetText())
	}
	if result := f.submit(agent, breadBlueprint()); !result.GetAccepted() {
		t.Fatalf("A sound blueprint was refused: %s", result.GetText())
	}
	ended := f.ended(job.GetId())
	if ended.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED || ended.graphID != "" {
		t.Fatalf("The blueprint job ended as %v with the graph %q: %s", ended.state, ended.graphID, ended.failureSentence)
	}

	state := f.state(f.repo)
	blueprint := state.GetBlueprint()
	if state.GetGraph().GetId() != scanned.graphID || f.rows("architecture_graphs", f.repo) != graphs {
		t.Fatalf("The blueprint changed the scanned graphs: newest %s, want %s.", state.GetGraph().GetId(), scanned.graphID)
	}
	if blueprint.GetVersion() != 1 || blueprint.GetUndoAvailable() || !blueprint.GetGraph().GetBlueprint() ||
		blueprint.GetSpecificationPath() != "docs/bakery.md" || blueprint.GetGraph().GetTitle() != "Corner bakery" {
		t.Fatalf("The page sees the blueprint as %v.", blueprint)
	}
	if state.GetChatId() != "" {
		t.Fatal("The conversation of the blueprint stays open for questions about the scanned map.")
	}
	board, err := f.board(blueprint.GetGraph().GetId())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(boardLabels(t, board, true), ", "); got != "Order records, Order service, Shop website" || !board.GetFocus().GetPlanned() {
		t.Fatalf("The blueprint shows %s.", got)
	}
	if board, err = f.board(scanned.graphID); err != nil {
		t.Fatal(err)
	}
	boardLabels(t, board, false)
	whole, err := f.svc.GetArchitectureGraph(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo, GraphId: blueprint.GetGraph().GetId()}))
	if err != nil || !whole.Msg.GetGraph().GetInfo().GetBlueprint() || len(whole.Msg.GetGraph().GetFlows()) != 1 {
		t.Fatalf("The blueprint reads as %v, %v.", whole, err)
	}
	// The other repository cannot read it.
	if _, err := f.svc.GetArchitectureGraph(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.other, GraphId: blueprint.GetGraph().GetId()})); code(err) != connect.CodeNotFound {
		t.Fatalf("Another repository read the blueprint: %v", err)
	}
	// A question reads the scanned map, never the blueprint.
	if _, err := f.svc.AskArchitecture(t.Context(), connect.NewRequest(&lgtmv1.AskArchitectureRequest{
		RepositoryId: f.repo, GraphId: blueprint.GetGraph().GetId(), Text: "What does the website do?", Harness: "claude", SignInId: "sign-in-1",
	})); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("A question about the blueprint was answered: %v", err)
	}
	// The map tools of team agents read the scanned map, also with a newer blueprint.
	text, _ := f.mapLookup(f.repo, mapRequest(mapFind, "order", "", ""))
	if !strings.HasPrefix(text, "From the saved map "+scanned.graphID) || strings.Contains(text, "Corner bakery") {
		t.Fatalf("A map lookup with a newer blueprint answered %q.", text)
	}

	// A change redraws the blueprint and keeps the version before it.
	changedPlan := breadBlueprint()
	changedPlan.Areas = append(changedPlan.Areas, &lgtmv1.ArchitecturePlanArea{Id: "delivery", Label: "Delivery rounds", Summary: "Plans the morning delivery of the orders."})
	changedPlan.Links = append(changedPlan.Links, &lgtmv1.ArchitecturePlanLink{From: "delivery", To: "records", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_READ, Reason: "Rounds read the orders."})
	f.planBlueprint("", "", "Deliver the bread in the morning.", changedPlan)
	opening = f.chats.lastStart().text
	if !strings.Contains(opening, "Deliver the bread in the morning.") || !strings.Contains(opening, `"label":"Order service"`) ||
		!strings.Contains(opening, breadSpecification) {
		t.Fatalf("The change did not give the agent the current blueprint, the change and the specification: %q", opening)
	}
	blueprint = f.state(f.repo).GetBlueprint()
	if blueprint.GetVersion() != 2 || !blueprint.GetUndoAvailable() || blueprint.GetChange() != "Deliver the bread in the morning." ||
		blueprint.GetSpecificationPath() != "docs/bakery.md" {
		t.Fatalf("The changed blueprint reads as %v.", blueprint)
	}
	if board, err = f.board(blueprint.GetGraph().GetId()); err != nil || len(board.GetCards()) != 4 {
		t.Fatalf("The changed blueprint shows %v, %v.", board, err)
	}

	// Undo goes back one version, and the first version cannot be undone.
	undo := func() (*lgtmv1.ArchitectureBlueprint, error) {
		response, err := f.svc.UndoArchitectureBlueprint(t.Context(), connect.NewRequest(&lgtmv1.UndoArchitectureBlueprintRequest{RepositoryId: f.repo}))
		if err != nil {
			return nil, err
		}
		return response.Msg.GetBlueprint(), nil
	}
	back, err := undo()
	if err != nil || back.GetVersion() != 1 || back.GetUndoAvailable() || back.GetGraph().GetCounts().GetAreas() != 3 {
		t.Fatalf("Undo gave %v, %v.", back, err)
	}
	if _, err := undo(); code(err) != connect.CodeFailedPrecondition {
		t.Fatalf("Undo of the first version answered %v.", err)
	}
	if f.state(f.repo).GetGraph().GetId() != scanned.graphID || f.rows("architecture_graphs", f.repo) != graphs {
		t.Fatal("A change or Undo of the blueprint touched the scanned graphs.")
	}
}

func TestABlueprintAloneIsNoCodeMap(t *testing.T) {
	t.Parallel()
	test := func(t *testing.T, f *fixture) {
		f.planBlueprint(breadSpecification, "", "", breadBlueprint())
		state := f.state(f.repo)
		if state.GetGraph() != nil || state.GetBlueprint() == nil {
			t.Fatalf("A repository with a blueprint alone shows the graph %v and the blueprint %v.", state.GetGraph(), state.GetBlueprint())
		}
		// The newest graph, which the import, the corrections and the descriptions read, is not the blueprint.
		f.write(func(ctx context.Context, tx *store.Tx) error {
			_, has, err := newestGraph(ctx, tx, f.repo)
			if has {
				t.Error("The blueprint is the newest graph of the repository.")
			}
			list, _ := listGraphs(ctx, tx, f.repo, 10)
			if len(list) != 0 {
				t.Errorf("The graphs of the repository hold %d rows.", len(list))
			}
			return err
		})
		if _, err := f.svc.GetArchitectureGraph(t.Context(), connect.NewRequest(&lgtmv1.GetArchitectureGraphRequest{RepositoryId: f.repo})); code(err) != connect.CodeFailedPrecondition {
			t.Fatalf("The newest graph of a repository with a blueprint alone answered %v.", err)
		}
		f.shareMap(f.repo, true)
		if text, _ := f.mapLookup(f.repo, mapRequest(mapFind, "order", "", "")); text != mapNoGraph {
			t.Fatalf("A map lookup with a blueprint alone answered %q.", text)
		}
	}
	t.Run("sqlite", func(t *testing.T) {
		t.Parallel()
		test(t, newFixture(t))
	})
	t.Run("postgres", func(t *testing.T) {
		t.Parallel()
		test(t, newPostgresFixture(t))
	})
}

func TestACancelledOrRefusedBlueprintSavesNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if _, err := f.svc.StartArchitectureBlueprint(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureBlueprintRequest{
		RepositoryId: f.repo, Checkout: f.checkout(f.folder), Harness: "claude", SignInId: "sign-in-1",
	})); code(err) != connect.CodeInvalidArgument {
		t.Fatalf("A blueprint without a specification answered %v.", err)
	}
	if _, err := f.svc.StartArchitectureBlueprint(t.Context(), connect.NewRequest(&lgtmv1.StartArchitectureBlueprintRequest{
		RepositoryId: f.repo, Checkout: f.checkout(f.folder), Harness: "claude", SignInId: "sign-in-1", Change: "Add a café.",
	})); code(err) != connect.CodeNotFound {
		t.Fatalf("A change without a blueprint answered %v.", err)
	}

	job := f.startBlueprint(breadSpecification, "", "")
	f.planning(job.GetId())
	if cancelled := f.cancel(job.GetId()); cancelled.GetState() != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED {
		t.Fatalf("The blueprint was cancelled as %v.", cancelled)
	}
	if len(f.chats.interrupted()) != 1 || f.rows("architecture_blueprints", f.repo) != 0 {
		t.Fatal("A cancelled blueprint did not stop its agent, or saved a version.")
	}

	job = f.startBlueprint(breadSpecification, "", "")
	f.planning(job.GetId())
	agent := f.state(f.repo).GetAgentId()
	empty := &lgtmv1.ArchitecturePlan{Name: "Nothing"}
	for attempt := 0; attempt < maxPlanAttempts; attempt++ {
		if result := f.submit(agent, empty); result.GetAccepted() {
			t.Fatal("A blueprint without areas was accepted.")
		}
	}
	ended := f.ended(job.GetId())
	if ended.state != lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED || !strings.HasPrefix(ended.failureSentence, sentenceBlueprintRefused) {
		t.Fatalf("A refused blueprint ended as %v: %s", ended.state, ended.failureSentence)
	}
	if f.rows("architecture_blueprints", f.repo) != 0 || f.state(f.repo).GetBlueprint() != nil {
		t.Fatal("A refused blueprint saved a version.")
	}
}
