package graph

import (
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestAnEditOfAWalkthroughStepIsDrawnOnTheScreen checks that the walkthrough of a screen takes the
// person's edit of a step, and that an edit finds its step by its item when the step moved.
func TestAnEditOfAWalkthroughStepIsDrawnOnTheScreen(t *testing.T) {
	t.Parallel()
	g, err := Build(Input{Scan: shopScan(), Plan: shopPlan()})
	if err != nil {
		t.Fatal(err)
	}
	walk := g.Summary().GetScreens()[0].GetWalkthrough()
	second := walk.GetSteps()[1]
	edit := &lgtmv1.ArchitectureCorrection{Id: "edit-1", Kind: correctFlowStep, FlowId: walk.GetId(), Step: 7,
		ItemId: second.GetItemId(), Text: "The screen asks for the list.", CreatedAt: timestamppb.Now()}
	gone := &lgtmv1.ArchitectureCorrection{Id: "edit-2", Kind: correctFlowStep, FlowId: walk.GetId(), Step: 0,
		ItemId: "f:nowhere.go", Text: "Lost.", CreatedAt: timestamppb.Now()}
	edited, err := Build(Input{Scan: shopScan(), Plan: shopPlan(), Corrections: []*lgtmv1.ArchitectureCorrection{edit, gone}})
	if err != nil {
		t.Fatal(err)
	}
	sum := edited.Summary()
	step := sum.GetScreens()[0].GetWalkthrough().GetSteps()[1]
	if step.GetNote() != "The screen asks for the list." || step.GetCorrectionId() != "edit-1" || step.GetItemId() != second.GetItemId() {
		t.Fatalf("The walkthrough does not show the edit: %v", step)
	}
	for _, c := range sum.GetCorrections() {
		if want := c.GetId() == "edit-1"; c.GetApplied() != want {
			t.Fatalf("The correction %s is applied: %v", c.GetId(), c.GetApplied())
		}
	}
}

func TestStepAtPrefersThePositionAndElseTheOnlyMatch(t *testing.T) {
	t.Parallel()
	items := []string{"a", "b", "c", "b"}
	for _, test := range []struct {
		position uint32
		item     string
		want     int
	}{{1, "b", 1}, {3, "b", 3}, {0, "b", -1}, {0, "c", 2}, {9, "a", 0}, {0, "z", -1}} {
		if got := StepAt(items, test.position, test.item); got != test.want {
			t.Fatalf("StepAt(%d, %s) = %d, want %d.", test.position, test.item, got, test.want)
		}
	}
}
