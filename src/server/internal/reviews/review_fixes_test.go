package reviews

import (
	"context"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func (f *fixture) startRefused(sprintID string, kind linkv1.ReviewSeriesKind, scope *string, want linkv1.ToolRefusalKind, what string) string {
	f.t.Helper()
	return refused(f, what, want, func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
		return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprintID, Kind: kind, ScopeChange: scope})
	})
}

func (f *fixture) keep(seriesID, statement string) {
	f.t.Helper()
	f.write("The owner could not keep "+statement, func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.decide(ctx, tx, &webv1.DecideStatementRequest{SeriesId: seriesID, Statement: statement,
			Decision: webv1.StatementDecision_STATEMENT_DECISION_KEEP})
		return err
	})
}

func (f *fixture) approveRound(seriesID string, round uint32) {
	f.t.Helper()
	f.write("The owner could not approve the round", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.approve(ctx, tx, &webv1.ApproveReviewRoundRequest{SeriesId: seriesID, Round: round, Approve: true})
		return err
	})
}

// Review finding M1: the owner's keep restarts the stuck count of a statement, and it does not
// settle the blocker that the reviewers found. The review goes on, and the sprint stays held.
func TestKeepLeavesTheFindingsOpen(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	for _, to := range []string{"build", "verify", "review"} {
		if err := f.moveSprint(sprintID, to); err != nil {
			t.Fatalf("The move to %s was refused: %v", to, err)
		}
	}
	opened := f.start(sprintID, prodK)
	seriesID := opened.GetSeriesId()
	f.round(sprintID, []*linkv1.Finding{product("E2", 450)}, []*linkv1.Finding{product("E2", 200)})
	if state := f.close(seriesID, 1).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK {
		t.Fatalf("Round 1 closed as %s, want stuck.", state)
	}
	f.told = nil
	f.keep(seriesID, "E2")
	if state := f.series(seriesID).GetState(); state != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_OPEN {
		t.Fatalf("After the owner kept E2 the series is %s, want open: nobody reviewed its blocker again.", state)
	}
	if len(f.told) != 1 || !strings.Contains(f.told[0], "goes on with round 2") {
		t.Errorf("The lead was told %q, want the review to go on with round 2.", f.told)
	}
	if err := f.moveSprint(sprintID, "handover"); err == nil {
		t.Fatal("The sprint moved to 7 Hand over with the blocker on E2 never reviewed again.")
	}

	// The count of E2 starts again: majors in rounds 2, 3 and 4 make it stuck after round 4, in a
	// round that looks only for blockers and majors.
	for round := uint32(2); round <= 4; round++ {
		next := f.start(sprintID, prodK)
		if next.GetRound() != round {
			t.Fatalf("Round %d opened as %d.", round, next.GetRound())
		}
		f.round(sprintID, []*linkv1.Finding{product("E2", 200)})
		want := linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_OPEN
		if round == 4 {
			want = linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK
		}
		if state := f.close(seriesID, round).GetState(); state != want {
			t.Fatalf("Round %d closed as %s, want %s.", round, state, want)
		}
	}
	// After the keep, round 5 needs the owner's approval; the review is not done.
	f.keep(seriesID, "E2")
	if state := f.series(seriesID).GetState(); state != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL {
		t.Fatalf("After the owner kept E2 in round 4 the series is %s, want waiting for approval.", state)
	}
	f.startRefused(sprintID, prodK, nil, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL, "round 5 after the second keep")
}

// Review finding M2: a round that the owner approved after a change of scope opens, as a full
// round, when the lead starts it without the scope again.
func TestApprovedRoundAfterScopeChangeOpens(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	for _, to := range []string{"build", "verify", "review"} {
		if err := f.moveSprint(sprintID, to); err != nil {
			t.Fatalf("The move to %s was refused: %v", to, err)
		}
	}
	var seriesID string
	for round := uint32(1); round <= 4; round++ {
		opened := f.start(sprintID, prodK)
		seriesID = opened.GetSeriesId()
		if round == 3 {
			f.round(sprintID, []*linkv1.Finding{product("E1", 200)})
		} else {
			f.round(sprintID, nil)
		}
		f.close(seriesID, round)
	}
	if state := f.series(seriesID).GetState(); state != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN {
		t.Fatalf("After round 4 the series is %s, want clean.", state)
	}
	scope := "The owner moved the archive into this sprint."
	f.startRefused(sprintID, prodK, &scope, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL, "round 5 with a change of scope")
	f.approveRound(seriesID, 5)
	fifth := f.start(sprintID, prodK)
	if fifth.GetRound() != 5 || fifth.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL {
		t.Fatalf("The approved round opened as %v, want a full round 5.", fifth)
	}
	if !f.series(seriesID).GetRounds()[4].GetApprovedByOwner() {
		t.Error("Round 5 does not show the owner's approval.")
	}
	f.round(sprintID, nil)
	if state := f.close(seriesID, 5).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN {
		t.Errorf("The approved round closed as %s, want clean.", state)
	}
}

// Review finding m1: a finding names a line of the plan that exists.
func TestFindingNamesAPlanLineThatExists(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	f.start(sprintID, planK)
	taskID := f.addReview(sprintID, reviewers[0])
	for _, statement := range []string{"P3", "P99"} {
		err := f.finish(reviewers[0], taskID, plan(statement, major))
		var refusal *board.Refusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST ||
			!strings.Contains(refusal.Sentence, statement) {
			t.Errorf("A finding on %s of a plan of two lines got %v, want an invalid request that names it.", statement, err)
		}
	}
	if err := f.finish(reviewers[0], taskID, plan("P2", major)); err != nil {
		t.Fatalf("A finding on the plan's last line was refused: %v", err)
	}
}

// The usage hooks: a close reports the series in its own write, and the guardrail of a repository
// makes a round above its limit wait for the owner.
func TestUsageHooks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var closed []string
	failClose := false
	f.reviews.SetRoundClosed(func(_ context.Context, _ *store.Tx, seriesID string) error {
		if failClose {
			return errors.New("the usage write failed")
		}
		closed = append(closed, seriesID)
		return nil
	})
	var asked []string
	f.reviews.SetRoundLimit(func(_ context.Context, _ *store.Tx, repositoryID string, kind linkv1.ReviewSeriesKind) (uint32, bool, error) {
		asked = append(asked, repositoryID+" "+kind.String())
		return 1, kind == planK, nil
	})
	sprintID := f.plan()
	first := f.start(sprintID, planK)
	seriesID := first.GetSeriesId()
	f.round(sprintID, []*linkv1.Finding{plan("E1", blocker)})
	f.close(seriesID, 1)

	sentence := f.startRefused(sprintID, planK, nil, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL, "round 2 above the guardrail")
	if !strings.Contains(sentence, "usage guardrail") || !strings.Contains(sentence, "1 automated round") ||
		!strings.Contains(sentence, "round 2") {
		t.Errorf("The refusal reads %q, want the guardrail, its 1 round and round 2 named.", sentence)
	}
	if !strings.Contains(strings.Join(asked, ","), "r1 REVIEW_SERIES_KIND_PLAN") {
		t.Errorf("The guardrail was asked about %v, want repository r1 and the plan review.", asked)
	}
	record := f.series(seriesID)
	if record.GetState() != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL || len(record.GetRounds()) != 1 {
		t.Fatalf("Above the guardrail the series is %s with %d rounds, want waiting with 1.", record.GetState(), len(record.GetRounds()))
	}
	f.approveRound(seriesID, 2)
	second := f.start(sprintID, planK)
	if second.GetRound() != 2 || second.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY ||
		!f.series(seriesID).GetRounds()[1].GetApprovedByOwner() {
		t.Fatalf("The approved round 2 opened as %v.", second)
	}

	// A failed usage write fails the close, which leaves the round open.
	f.round(sprintID, nil)
	failClose = true
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.CloseRound(ctx, tx, lead, &linkv1.CloseReviewRoundRequest{SeriesId: seriesID, Round: 2})
		return err
	})
	if err == nil || f.series(seriesID).GetRounds()[1].GetClosedAt() != nil {
		t.Fatalf("A close whose usage write failed returned %v and closed the round.", err)
	}
	failClose = false
	f.close(seriesID, 2)
	if len(closed) != 2 || closed[0] != seriesID || closed[1] != seriesID {
		t.Fatalf("The usage hook saw the closes %v, want the series twice.", closed)
	}

	// The product review has no rule, so its rounds do not wait.
	for _, to := range []string{"build", "verify", "review"} {
		if err := f.moveSprint(sprintID, to); err != nil {
			t.Fatalf("The move to %s was refused: %v", to, err)
		}
	}
	for round := uint32(1); round <= 3; round++ {
		product := f.start(sprintID, prodK)
		if product.GetRound() != round {
			t.Fatalf("Product round %d opened as %d.", round, product.GetRound())
		}
		f.round(sprintID, nil)
		f.close(product.GetSeriesId(), round)
	}
}
