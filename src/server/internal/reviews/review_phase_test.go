package reviews

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// A review series is tied to its phase (finding m2 of the review of stage 1, part 3): a plan review
// opens only in the sprint's first phase, 3 Plan, and a product review only in the phase whose move
// needs the gate review_closed, 6 Review. Both are read from the sprint's kept workflow.
func TestReviewSeriesFollowItsPhase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	other := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER
	f.startRefused(sprintID, prodK, nil, other, "A product review in 3 Plan")
	opened := f.start(sprintID, planK)
	f.round(sprintID, nil)
	f.close(opened.GetSeriesId(), 1)
	for _, to := range []string{"build", "verify"} {
		if err := f.moveSprint(sprintID, to); err != nil {
			t.Fatalf("The move to %s was refused: %v", to, err)
		}
		f.startRefused(sprintID, planK, nil, other, "A plan review in "+to)
		f.startRefused(sprintID, prodK, nil, other, "A product review in "+to)
	}
	if err := f.moveSprint(sprintID, "review"); err != nil {
		t.Fatalf("The move to review was refused: %v", err)
	}
	f.startRefused(sprintID, planK, nil, other, "A plan review in 6 Review")
	if opened := f.start(sprintID, prodK); opened.GetRound() != 1 {
		t.Fatalf("The product review in 6 Review opened round %d, want 1.", opened.GetRound())
	}
}
