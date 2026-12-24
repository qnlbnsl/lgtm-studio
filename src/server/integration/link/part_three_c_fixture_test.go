package linktest

import (
	"context"
	"slices"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The paired checks of sprint C of stage 1, part 3: review rounds and stuck statements. They run on
// the fixture of sprint A: the real server and the real runner against a real PostgreSQL, with the
// stand-in for the harness and a real Git. The fixture supplies synthetic accounts for a lead and an independent reviewer.
//
// The stand-in needs nothing new for sprint C. It calls any tool by its name, so it calls
// start_review_round, close_review_round and finish_task with findings as it calls the tools of
// sprint A.
//
// The checks choose these readings of the design:
//   - The arguments are the names in tools.proto, as s1-loop-C-C1 built them: kind (plan or
//     product), scope_change, series_id, round, repeats with finding_ids, and findings with
//     statement, severity (minor, major or blocker), risk_score and text.
//   - A reviewer of a round is a worker of the role reviewer on a review task that the lead added
//     with add_tasks after start_review_round opened the round, as the result of s1-loop-C-S1
//     describes. The round is its saved subject.
//   - The lead learns the identifiers of the findings that repeat each other from the owner's
//     WatchReviews. The design gives the lead no tool that lists them, so the check writes them
//     into the lead's close_review_round, as a lead reads them from its reviewers' summaries.
//   - The browser halves of LC3 and LC4 are not in this item, whose files are Go files of
//     src/server/integration/link. The checks observe what the website reads: WatchReviews, WatchTasks and
//     WatchProjectStages.

// partThreeCFixture is the fixture of sprint B with the owner's calls of sprint C.
type partThreeCFixture struct {
	*partThreeBFixture
}

func newPartThreeCFixture(t *testing.T) *partThreeCFixture {
	t.Helper()
	f := &partThreeCFixture{partThreeBFixture: newPartThreeBFixture(t)}
	configureGovernedLead(t, f.sprintSixFixture, true)
	return f
}

// agreeRevision has the owner agree a revision of the project's end result, which moves the project
// out of 1 Define, and then releases the lead's planning.
func (f *partThreeCFixture) agreeRevision(t *testing.T, projectID, leadStart string, revision uint32) {
	t.Helper()
	req := partThreeBKeyed(&webv1.AgreeEndResultRequest{ProjectId: projectID, Revision: revision})
	if _, err := f.work.AgreeEndResult(t.Context(), req); err != nil {
		t.Fatalf("The owner could not agree revision %d of the end result (%s).", revision, connect.CodeOf(err))
	}
	f.release(t, leadStart, partThreeAAgreed)
}

// reviews returns the project's review series, as WatchReviews shows them.
func (f *partThreeCFixture) reviews(t *testing.T, projectID string) []*webv1.ReviewSeries {
	t.Helper()
	return partThreeASnapshot(t, "reviews", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchReviewsResponse], error) {
		return f.work.WatchReviews(ctx, connect.NewRequest(&webv1.WatchReviewsRequest{ProjectId: projectID}))
	}).GetAll().GetSeries()
}

// series waits until a review series of the project holds, and returns it.
func (f *partThreeCFixture) series(t *testing.T, projectID, seriesID, what string, ready func(*webv1.ReviewSeries) bool) *webv1.ReviewSeries {
	t.Helper()
	var found *webv1.ReviewSeries
	waitFor(t, sprintSixWait, what, func() bool {
		all := f.reviews(t, projectID)
		index := slices.IndexFunc(all, func(s *webv1.ReviewSeries) bool { return s.GetId() == seriesID })
		if index < 0 {
			return false
		}
		found = all[index]
		return ready(found)
	})
	return found
}

// approveRound is the owner's answer to a round that waits: approve it, or stop reviewing and go
// on, which ends the series as accepted.
func (f *partThreeCFixture) approveRound(t *testing.T, seriesID string, round uint32, approve bool, note string) *webv1.ReviewSeries {
	t.Helper()
	reply, err := f.work.ApproveReviewRound(t.Context(), partThreeBKeyed(&webv1.ApproveReviewRoundRequest{
		SeriesId: seriesID, Round: round, Approve: approve, Note: note}))
	if err != nil {
		t.Fatalf("The owner's answer to round %d was refused (%s).", round, connect.CodeOf(err))
	}
	return reply.Msg.GetSeries()
}

// partThreeCRound returns a round of a series, or nil.
func partThreeCRound(series *webv1.ReviewSeries, number uint32) *webv1.ReviewRound {
	rounds := series.GetRounds()
	if index := slices.IndexFunc(rounds, func(r *webv1.ReviewRound) bool { return r.GetNumber() == number }); index >= 0 {
		return rounds[index]
	}
	return nil
}

// partThreeCScore returns the score of a statement in a round, or nil.
func partThreeCScore(round *webv1.ReviewRound, statement string) *webv1.StatementScore {
	scores := round.GetScores()
	if index := slices.IndexFunc(scores, func(s *webv1.StatementScore) bool { return s.GetStatement() == statement }); index >= 0 {
		return scores[index]
	}
	return nil
}

// partThreeCStuck returns the stuck entry of a statement of a round, or nil.
func partThreeCStuck(series *webv1.ReviewSeries, statement string, round uint32) *webv1.StuckStatement {
	stuck := series.GetStuck()
	if index := slices.IndexFunc(stuck, func(s *webv1.StuckStatement) bool {
		return s.GetStatement() == statement && s.GetRound() == round
	}); index >= 0 {
		return stuck[index]
	}
	return nil
}

// partThreeCFindingOf returns the finding of a review task on a statement in a round, or nil.
func partThreeCFindingOf(round *webv1.ReviewRound, reviewTaskID, statement string) *webv1.FindingRecord {
	findings := round.GetFindings()
	if index := slices.IndexFunc(findings, func(f *webv1.FindingRecord) bool {
		return f.GetReviewTaskId() == reviewTaskID && f.GetFinding().GetStatement() == statement
	}); index >= 0 {
		return findings[index]
	}
	return nil
}

// partThreeCReviewTask is one review task of add_tasks's arguments: a reviewer of a round with its
// lens and the statements that it may name.
func partThreeCReviewTask(lens string) map[string]any {
	return map[string]any{"title": "Review: " + lens, "kind": "review", "complexity": "medium",
		"work_area": "backend", "complexity_reason": "Verify the parser through one review lens.",
		"brief": "Review the sprint through the lens " + lens + ". Name the statement of each finding: E1 to E3 of the " +
			"end result, or P and the line of the plan.",
		"done_when": "Finish with your findings, your grade and your flags."}
}

// partThreeCStartReviewer are the arguments of start_worker for a reviewer of a round's review
// task. The model policy selects the reviewer using the saved subject.
func partThreeCStartReviewer(taskID string) map[string]any {
	return map[string]any{"role": "reviewer", "task_id": taskID}
}

// partThreeCPlanFinding is a finding of a plan review.
func partThreeCPlanFinding(statement, severity, text string) map[string]any {
	return map[string]any{"statement": statement, "severity": severity, "text": text}
}

// partThreeCProductFinding is a finding of a product review, with its risk score.
func partThreeCProductFinding(statement string, risk int, text string) map[string]any {
	return map[string]any{"statement": statement, "risk_score": risk, "text": text}
}

// partThreeCScores returns the scores of close_review_round's result by their statements.
func partThreeCScores(fields map[string]any) map[string]map[string]any {
	list, _ := fields["scores"].([]any)
	scores := make(map[string]map[string]any, len(list))
	for _, entry := range list {
		if score, _ := entry.(map[string]any); score != nil {
			statement, _ := score["statement"].(string)
			scores[statement] = score
		}
	}
	return scores
}
