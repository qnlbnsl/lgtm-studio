package graph

import (
	"slices"
	"strings"
	"testing"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// reviewOf is a design review of blueprintPlan with one finding of each kind.
func reviewOf() *lgtmv1.ArchitectureReviewDraft {
	return &lgtmv1.ArchitectureReviewDraft{Summary: "  The shop is sound, but it lacks a way to tell the buyer about an order.  ",
		Findings: []*lgtmv1.ArchitectureReviewFinding{
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_MISSING_PART, ItemId: "orders",
				Title: "No order notices", Detail: "The specification asks for a message to the buyer, and no part sends one."},
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_UNCLEAR_RESPONSIBILITY, ItemId: "a:store",
				Title: "Records or state", Detail: "The records and the service both keep the state of an order."},
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_RISKY_DEPENDENCY, ItemId: "orders.pay", ToItemId: "web",
				Title: "Payment calls the website", Detail: "The payment part calls back into the website, which reverses the direction of the calls."},
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_SPECIFICATION_GAP, ItemId: "web",
				Title: "No list of the day", Detail: "The bakery must see the orders of the day, and no part shows them."},
			{Kind: lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_OPEN_QUESTION, ItemId: "a:orders.pay",
				Title: "Which cards are taken", Detail: "The specification names card payments, and not which cards."},
		}}
}

func problemFields(problems []Problem) []string {
	var fields []string
	for _, p := range problems {
		fields = append(fields, p.Field)
	}
	slices.Sort(fields)
	return fields
}

func TestAReviewNamesPlannedPartsAndIsSavedWithTheirCardsAndNames(t *testing.T) {
	t.Parallel()
	problems, saved := CheckReview(blueprintPlan(), reviewOf())
	if len(problems) > 0 || saved == nil {
		t.Fatalf("A sound review was refused: %v", problems)
	}
	if saved.GetSummary() != "The shop is sound, but it lacks a way to tell the buyer about an order." || len(saved.GetFindings()) != 5 {
		t.Fatalf("The review was saved as %v.", saved)
	}
	var got []string
	for _, f := range saved.GetFindings() {
		got = append(got, f.GetItemId()+"="+f.GetItemLabel()+">"+f.GetToItemId()+"="+f.GetToItemLabel()+" in "+strings.Join(f.GetWithinItemIds(), ","))
	}
	// A finding about a nested part names the parts that enclose it, so that their cards lead to it.
	want := []string{"a:orders=Order service>= in ", "a:store=Order records>= in ", "a:orders.pay=Card payments>a:web=Shop website in a:orders",
		"a:web=Shop website>= in ", "a:orders.pay=Card payments>= in a:orders"}
	if !slices.Equal(got, want) {
		t.Fatalf("The findings name the cards %v, want %v.", got, want)
	}
	// A sound blueprint can have nothing to report.
	if problems, saved := CheckReview(blueprintPlan(), &lgtmv1.ArchitectureReviewDraft{Summary: "Nothing to change."}); len(problems) > 0 || len(saved.GetFindings()) != 0 {
		t.Fatalf("A review without findings was answered %v.", problems)
	}
}

func TestAReviewFindingThatNamesNoPlannedPartIsRefusedByItsField(t *testing.T) {
	t.Parallel()
	bad := reviewOf()
	bad.Summary = " "
	bad.Findings[0].ItemId = "server/orders.go"
	bad.Findings[0].Kind = lgtmv1.ArchitectureReviewFindingKind_ARCHITECTURE_REVIEW_FINDING_KIND_UNSPECIFIED
	bad.Findings[1].ToItemId = "web"
	bad.Findings[1].Detail = ""
	bad.Findings[2].ToItemId = "billing"
	bad.Findings[3].Title = strings.Repeat("x", maxFindingTitle+1)
	bad.Findings = append(bad.Findings, reviewOf().Findings[3])
	bad.Findings[5].ItemId = "a:web"
	bad.Findings = append(bad.Findings, reviewOf().Findings[3])
	problems, saved := CheckReview(blueprintPlan(), bad)
	want := []string{"findings[0].item_id", "findings[0].kind", "findings[1].detail", "findings[1].to_item_id", "findings[2].to_item_id", "findings[3].title", "findings[6]", "summary"}
	if saved != nil || !slices.Equal(problemFields(problems), want) {
		t.Fatalf("A review with faults was answered %v, want problems in %v.", problemFields(problems), want)
	}
	for _, p := range problems {
		if p.Field == "findings[0].item_id" && !strings.Contains(p.Message, "names no planned part") {
			t.Fatalf("A path in a finding was answered %q.", p.Message)
		}
	}

	self := reviewOf()
	self.Findings[2].ToItemId = "a:orders.pay"
	if problems, _ := CheckReview(blueprintPlan(), self); !slices.Equal(problemFields(problems), []string{"findings[2].to_item_id"}) {
		t.Fatalf("A dependency of a part on itself was answered %v.", problems)
	}
	many := &lgtmv1.ArchitectureReviewDraft{Summary: "Too much."}
	for range maxReviewFindings + 1 {
		many.Findings = append(many.Findings, reviewOf().Findings[0])
	}
	if problems, _ := CheckReview(blueprintPlan(), many); !slices.Equal(problemFields(problems), []string{"findings"}) {
		t.Fatalf("A review with too many findings was answered %v.", problems)
	}
	if problems, _ := CheckReview(blueprintPlan(), nil); len(problems) != 1 {
		t.Fatal("A missing review was accepted.")
	}
}
