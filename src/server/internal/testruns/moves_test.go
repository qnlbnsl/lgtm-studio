package testruns

import (
	"context"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestPoolMovesOnlyUnfinishedItems(t *testing.T) {
	f := newFixture(t, "test_pool_moves")
	lister := f.addMachine(t, "alpha", "linux", "amd64", true)
	backup := f.addMachine(t, "beta", "linux", "amd64", true)
	runID := startPoolLeg(t, f, poolSource(t, f), lister, []string{"pkg TestA", "pkg TestB"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := f.commands.take(lister)[0].GetRunTestPart()
	report := func(item string, outcome linkv1.TestItemOutcome) {
		f.report(t, lister, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
			JobId: original.GetJobId(), Results: []*linkv1.TestItemResult{{Item: item, Outcome: outcome, DurationMilliseconds: 10}},
		}}})
	}
	report("pkg TestA", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED)
	f.commands.offline[lister] = true
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE machines SET last_seen_at = clock_timestamp() - interval '2 minutes' WHERE id = $1`, lister)
		return err
	})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := f.commands.take(backup)
	if len(next) != 1 || next[0].GetRunTestPart() == nil {
		t.Fatalf("The backup runner received %v.", next)
	}
	part := next[0].GetRunTestPart()
	if part.GetJobId() == original.GetJobId() || !slices.Equal(part.GetItems(), []string{"pkg TestB"}) {
		t.Fatalf("The replacement received %v.", part)
	}
	report("pkg TestB", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED)
	finishPoolPart(t, f, backup, part, 10)
	run := f.run(t, runID)
	if run.GetState() != webv1.TestRunState_TEST_RUN_STATE_PASSED || run.GetItemsDone() != 2 ||
		run.GetLegs()[0].GetParts()[0].GetState() != webv1.TestPartState_TEST_PART_STATE_MOVED {
		t.Fatalf("The moved run was %v.", run)
	}
}
