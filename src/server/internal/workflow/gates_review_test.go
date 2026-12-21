package workflow_test

import (
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// From sprint C, the gate review_closed also needs the sprint's product review to be clean or
// accepted, with no stuck statement waiting for the owner.
func TestReviewClosedWithSeries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		facts    workflow.Facts
		met      bool
		sentence string
	}{
		{"no series", workflow.Facts{}, true, "No task of the sprint is in review"},
		{"required product review missing", workflow.Facts{ProductReviewMissing: true}, false, "needs a product review"},
		{"product review open", workflow.Facts{ProductReviewOpen: true}, false, "product review"},
		{"stuck statement waits", workflow.Facts{StuckWaiting: true}, false, "stuck statement"},
		{"a task in review first", workflow.Facts{TasksInReview: 1, StuckWaiting: true}, false, "in review"},
	}
	for _, c := range cases {
		met, sentence := workflow.Evaluate(workflow.GateReviewClosed, c.facts)
		if met != c.met || !strings.Contains(sentence, c.sentence) || !strings.HasSuffix(sentence, ".") {
			t.Errorf("%s: got %t, %q; want %t and a sentence with %q.", c.name, met, sentence, c.met, c.sentence)
		}
	}
	text := workflow.StepsMessage(workflow.Shipped().Workflow, "review", "Sprint 1 entered 6 Review.")
	if !strings.Contains(text, "product review is clean or accepted") {
		t.Errorf("The steps of 6 Review do not state the gate's condition of sprint C:\n%s", text)
	}
}
