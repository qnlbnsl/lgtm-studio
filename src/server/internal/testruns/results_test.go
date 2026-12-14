package testruns

import (
	"context"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestResultPagesUseDispatchBudget(t *testing.T) {
	t.Run("SQLite", func(t *testing.T) {
		s, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		checkResultPagesUseDispatchBudget(t, newFixtureFromStore(t, s))
	})
	t.Run("Postgres", func(t *testing.T) {
		checkResultPagesUseDispatchBudget(t, newFixture(t, "test_dispatch_budget"))
	})
}

func checkResultPagesUseDispatchBudget(t *testing.T, f *fixture) {
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	const defaultA, defaultB = "pkg/TestDefaultA", "pkg/TestDefaultB"
	const exceptionA, exceptionB = "pkg/TestExceptionA", "pkg/TestExceptionB"
	setBudget := func(seconds uint32, exceptions ...*lgtmv1.TestBudgetItem) {
		t.Helper()
		budget := &lgtmv1.TestBudget{SuiteKey: "unit", TestBudgetSeconds: seconds, Exceptions: exceptions}
		if _, err := f.part.SetTestBudgets(t.Context(), request(f, &lgtmv1.SetTestBudgetsRequest{
			RepositoryId: f.repository, Budget: budget,
		})); err != nil {
			t.Fatal(err)
		}
	}
	source := poolSource(t, f)
	runID := startPoolLeg(t, f, source, runner, []string{defaultA, defaultB, exceptionA, exceptionB})
	setBudget(5, &lgtmv1.TestBudgetItem{Item: exceptionA, BudgetSeconds: 15}, &lgtmv1.TestBudgetItem{Item: exceptionB, BudgetSeconds: 18})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	commands := f.commands.take(runner)
	if len(commands) != 1 || commands[0].GetRunTestPart() == nil {
		t.Fatalf("The runner received %v, want one test part.", commands)
	}
	part := commands[0].GetRunTestPart()
	exceptions := make(map[string]uint32)
	for _, exception := range part.GetExceptions() {
		exceptions[exception.GetItem()] = exception.GetBudgetMilliseconds()
	}
	if part.GetTestBudgetMilliseconds() != 5000 || len(part.GetExceptions()) != 2 ||
		exceptions[exceptionA] != 15000 || exceptions[exceptionB] != 18000 {
		t.Fatalf("The runner received the wrong budget: %v", part)
	}
	reportPage := func(defaultItem, exceptionItem string) {
		t.Helper()
		f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
			JobId: part.GetJobId(), Results: []*linkv1.TestItemResult{
				{Item: defaultItem, DurationMilliseconds: 10000, Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED},
				{Item: exceptionItem, DurationMilliseconds: 10000, Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED},
			},
		}}})
	}
	setBudget(9, &lgtmv1.TestBudgetItem{Item: defaultA, BudgetSeconds: 25})
	reportPage(defaultA, exceptionA)
	setBudget(30, &lgtmv1.TestBudgetItem{Item: exceptionB, BudgetSeconds: 3})
	reportPage(defaultB, exceptionB)
	f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: part.GetJobId(), ResultCount: 4,
	}}})

	if err := f.store.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		for item, want := range map[string]int32{defaultA: 5000, defaultB: 5000, exceptionA: 15000, exceptionB: 18000} {
			var got int32
			if err := tx.QueryRow(ctx, `SELECT budget_ms FROM test_results WHERE run_id = $1 AND item = $2`, runID, item).Scan(&got); err != nil {
				return err
			}
			if got != want {
				t.Errorf("The stored budget for %s was %d ms, want %d ms.", item, got, want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	run, err := f.part.GetTestRun(t.Context(), connect.NewRequest(&lgtmv1.GetTestRunRequest{RunId: runID}))
	if err != nil {
		t.Fatal(err)
	}
	if got := run.Msg.GetRun().GetState(); got != lgtmv1.TestRunState_TEST_RUN_STATE_OVER_BUDGET {
		t.Errorf("The run ended in %v, want over budget.", got)
	}
	over := run.Msg.GetOverBudget()
	if len(over) != 2 || over[0].GetItem() != defaultA || over[1].GetItem() != defaultB {
		t.Fatalf("The over-budget results were %v, want %s and %s.", over, defaultA, defaultB)
	}
}
