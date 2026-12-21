package graph

import (
	"slices"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestAFocusedBoardHoldsExactlyTheGivenItemsAndTheirConnections draws the walkthrough of a screen
// on one board: every step is a card in order, from different areas and depths, and the arrows
// join the steps that connect, the way Floorplan's board of an answer does.
func TestAFocusedBoardHoldsExactlyTheGivenItemsAndTheirConnections(t *testing.T) {
	t.Parallel()
	g, err := Build(Input{Scan: shopScan(), Plan: shopPlan()})
	if err != nil {
		t.Fatal(err)
	}
	walk := g.Summary().GetScreens()[0].GetWalkthrough()
	var ids []string
	for _, step := range walk.GetSteps() {
		ids = append(ids, step.GetItemId())
	}
	// An unknown reference and a repeated one are left out; an area beside its own file stays a card.
	up := g.parent[g.byID[ids[0]]]
	for g.n[up].kind != kindArea {
		up = g.parent[up]
	}
	area := g.n[up].id
	given := append(append([]string{}, ids...), "nowhere.go", ids[0], area)
	board := g.FocusedBoard(given, nil, nil)
	var cards []string
	for _, card := range board.GetCards() {
		cards = append(cards, card.GetId())
	}
	if want := append(append([]string{}, ids...), area); !slices.Equal(cards, want) {
		t.Fatalf("The focused board holds %v, want %v", cards, want)
	}
	if board.GetFocus().GetId() != g.n[0].id || board.GetPages() != 1 {
		t.Errorf("The focused board is not drawn from the system view: %v", board.GetFocus())
	}
	// Each step of the walk is joined to the next by an arrow, in one direction or the other.
	joined := map[[2]string]bool{}
	for _, link := range board.GetLinks() {
		joined[[2]string{link.GetFrom(), link.GetTo()}] = true
		if !slices.Contains(cards, link.GetFrom()) || !slices.Contains(cards, link.GetTo()) {
			t.Fatalf("An arrow leaves the focused board: %v", link)
		}
	}
	for i := 1; i < len(ids); i++ {
		if !joined[[2]string{ids[i-1], ids[i]}] && !joined[[2]string{ids[i], ids[i-1]}] {
			t.Errorf("The steps %s and %s are not joined: %v", ids[i-1], ids[i], joined)
		}
	}
	// A hidden kind of connection leaves its arrows out.
	hidden := g.FocusedBoard(ids, []lgtmv1.ArchitectureLinkKind{lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP}, nil)
	for _, link := range hidden.GetLinks() {
		for _, part := range link.GetParts() {
			if part.GetKind() == lgtmv1.ArchitectureLinkKind_ARCHITECTURE_LINK_KIND_HTTP {
				t.Fatalf("A hidden kind is drawn: %v", link)
			}
		}
	}
	if g.FocusedBoard([]string{"nowhere.go"}, nil, nil) != nil {
		t.Error("A board of nothing was drawn.")
	}
	many := make([]string, 0, 40)
	for _, n := range g.n[1:] {
		many = append(many, n.id)
	}
	if got := len(g.FocusedBoard(many, nil, nil).GetCards()); got != MaxFocusedCards {
		t.Errorf("A focused board holds %d cards.", got)
	}
}
