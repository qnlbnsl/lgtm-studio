package graph

import (
	"strings"
	"testing"
)

// TestAScreenWalksFromItsRequestToWhereItEnds checks the walkthrough of a screen of the shop: from
// the screen to its first request, to the code that answers, to the data where the request ends,
// with evidence on each connection, and the items behind the screen.
func TestAScreenWalksFromItsRequestToWhereItEnds(t *testing.T) {
	t.Parallel()
	g, err := Build(Input{Scan: shopScan(), Plan: shopPlan()})
	if err != nil {
		t.Fatal(err)
	}
	sum := g.Summary()
	if len(sum.GetScreens()) == 0 {
		t.Fatal("The shop has no screens.")
	}
	for _, screen := range sum.GetScreens() {
		walk := screen.GetWalkthrough()
		if walk == nil {
			t.Fatalf("The screen %s has no walkthrough.", screen.GetPath())
		}
		var ids []string
		for _, step := range walk.GetSteps() {
			ids = append(ids, step.GetItemId())
		}
		t.Logf("%s: %s", screen.GetLabel(), strings.Join(ids, " > "))
		if walk.GetSteps()[0].GetItemId() != screen.GetItemId() || len(walk.GetSteps()) < 3 || walk.GetOrigin() != "screen" {
			t.Fatalf("The walkthrough of %s does not start at the screen and go on: %v", screen.GetPath(), ids)
		}
		for _, step := range walk.GetSteps()[1:] {
			if len(step.GetEvidence()) == 0 {
				t.Fatalf("A step of the walkthrough of %s has no evidence: %v", screen.GetPath(), step)
			}
		}
		lastKind := g.n[g.byID[walk.GetSteps()[len(walk.GetSteps())-1].GetItemId()]].kind
		if lastKind != kindStore && lastKind != kindExternal {
			t.Fatalf("The walkthrough of %s does not end at data or an outside service: %v", screen.GetPath(), ids)
		}
		if len(screen.GetBehind()) == 0 || len(screen.GetBehind()) > screenBehind {
			t.Fatalf("The screen %s lists %d items behind it.", screen.GetPath(), len(screen.GetBehind()))
		}
	}
}
