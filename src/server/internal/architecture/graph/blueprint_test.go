package graph

import (
	"slices"
	"strings"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// blueprintPlan is a plan of a shop that does not exist yet: three planned parts, one nested part,
// two planned links and one flow.
func blueprintPlan() *lgtmv1.ArchitecturePlan {
	return &lgtmv1.ArchitecturePlan{Name: "Corner shop", Summary: "Sells bread online.",
		Areas: []*lgtmv1.ArchitecturePlanArea{
			{Id: "web", Label: "Shop website", Summary: "Shows the bread of the day and takes orders.", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_INTERFACE},
			{Id: "orders", Label: "Order service", Summary: "Accepts orders and keeps their state."},
			{Id: "orders.pay", Parent: "orders", Label: "Card payments", Summary: "Charges the card of a buyer."},
			{Id: "store", Label: "Order records", Summary: "Keeps every order and its state.", Kind: lgtmv1.ArchitectureAreaKind_ARCHITECTURE_AREA_KIND_DATA},
		},
		Links: []*lgtmv1.ArchitecturePlanLink{
			{From: "web", To: "orders", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP, Reason: "The website sends each order to the service."},
			{From: "a:orders", To: "store", Kind: lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_STORE_WRITE, Reason: "The service records each order."},
		},
		Flows: []*lgtmv1.ArchitecturePlanFlow{{Id: "buy", Title: "A buyer orders bread", Steps: []*lgtmv1.ArchitecturePlanStep{{Item: "web"}, {Item: "orders"}, {Item: "store"}}}},
	}
}

func TestABlueprintIsCheckedForStructureAndNotForPaths(t *testing.T) {
	t.Parallel()
	if problems, _ := CheckBlueprint(blueprintPlan()); len(problems) > 0 {
		t.Fatalf("A sound blueprint was refused: %v", problems)
	}
	bad := blueprintPlan()
	bad.Name = ""
	bad.Areas[1].Paths = []string{"server/**"}
	bad.Areas[3].Summary = ""
	bad.Links[0].To = "src/server/main.go"
	bad.Links[1].Reason = ""
	bad.Flows[0].Steps = bad.Flows[0].Steps[:1]
	bad.Tour = []*lgtmv1.ArchitecturePlanStep{{Item: "billing"}}
	bad.Descriptions = []*lgtmv1.ArchitecturePlanDescription{{Item: "web/main.ts", Label: "Main", Summary: "Starts."}}
	problems, _ := CheckBlueprint(bad)
	fields := map[string]bool{}
	for _, p := range problems {
		fields[p.Field] = true
	}
	for _, want := range []string{"name", "areas[1].paths", "areas[3].summary", "links[0].to", "links[1].reason", "flows[0].steps", "tour[0].item", "descriptions"} {
		if !fields[want] {
			t.Errorf("The check did not name %s. It named %v.", want, problems)
		}
	}
}

func TestEveryCardOfABlueprintIsPlanned(t *testing.T) {
	t.Parallel()
	g, err := Build(Input{ID: "bp", Scan: BlueprintScan(), Plan: blueprintPlan(), AgentReviewed: true, Blueprint: true})
	if err != nil {
		t.Fatal(err)
	}
	if !g.Info().GetBlueprint() || g.Info().GetCounts().GetFiles() != 0 {
		t.Fatalf("The info of a blueprint is %v.", g.Info())
	}
	board, err := g.Board("", 0, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	var labels []string
	for _, card := range append([]*lgtmv1.ArchitectureCard{board.GetFocus()}, board.GetCards()...) {
		if !card.GetPlanned() {
			t.Errorf("The card %s is not planned.", card.GetId())
		}
		labels = append(labels, card.GetLabel())
	}
	slices.Sort(labels)
	if got := strings.Join(labels, ", "); got != "Corner shop, Order records, Order service, Shop website" {
		t.Fatalf("The system view of the blueprint shows %s.", got)
	}
	if len(board.GetLinks()) != 2 {
		t.Fatalf("The system view shows %d planned links, not 2.", len(board.GetLinks()))
	}
	item, err := g.Item("a:orders.pay")
	if err != nil || !item.GetCard().GetPlanned() {
		t.Fatalf("The nested part reads as %v, %v.", item, err)
	}
	if flows := g.Summary().GetFlows(); len(flows) != 1 || len(flows[0].GetSteps()) != 3 {
		t.Fatalf("The planned flow reads as %v.", flows)
	}

	// A graph of scanned code has no planned card.
	scanned, err := Build(Input{Scan: BlueprintScan(), Plan: blueprintPlan(), AgentReviewed: true})
	if err != nil {
		t.Fatal(err)
	}
	board, _ = scanned.Board("", 0, nil, nil)
	if board.GetCards()[0].GetPlanned() || scanned.Info().GetBlueprint() {
		t.Fatal("A graph that is not a blueprint marks its cards as planned.")
	}
}
