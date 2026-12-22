package reviews

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestUsageGuardrailAsksTheLead covers finding m4 of review s1-conform-account-usage. Above the
// usage guardrail of its repository, round 2 of a plan review waits for the lead's decision. The
// lead opens it with over_usage_guardrail, and the round counts as automated, not approved.
func TestUsageGuardrailAsksTheLead(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.reviews.SetRoundLimit(func(context.Context, *store.Tx, string, linkv1.ReviewSeriesKind) (uint32, bool, error) {
		return 1, true, nil
	})
	sprintID := f.plan()
	seriesID := f.start(sprintID, planK).GetSeriesId()
	f.round(sprintID, []*linkv1.Finding{plan("E1", blocker)})
	f.close(seriesID, 1)

	// Finding m1 of review s1-conform2-account-usage. The flag answers the guardrail's question, so
	// a call that sets it before the guardrail asked is refused with the guardrail's sentence.
	unasked := refused(f, "round 2 with the flag before the guardrail asked", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL,
		func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
			return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprintID, Kind: planK, OverUsageGuardrail: true})
		})
	if !strings.Contains(unasked, "usage guardrail") {
		t.Errorf("The unasked flag was refused with %q, want the guardrail's sentence.", unasked)
	}

	sentence := f.startRefused(sprintID, planK, nil, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL, "round 2 above the guardrail")
	if !strings.Contains(sentence, "usage guardrail") || !strings.Contains(sentence, "your decision") ||
		!strings.Contains(sentence, "over_usage_guardrail") {
		t.Errorf("The refusal reads %q, want the guardrail and the lead's decision named.", sentence)
	}
	second := must(f, "start_review_round over the guardrail", func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
		return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprintID, Kind: planK, OverUsageGuardrail: true})
	})
	if second.GetRound() != 2 {
		t.Fatalf("The lead's decision opened round %d, want 2.", second.GetRound())
	}
	if rounds := f.series(seriesID).GetRounds(); len(rounds) != 2 || rounds[1].GetApprovedByOwner() {
		t.Fatalf("Round 2 opened by the lead's decision reads %v, want an automated round.", rounds)
	}
}
