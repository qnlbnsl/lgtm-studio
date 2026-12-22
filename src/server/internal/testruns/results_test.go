package testruns

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestMigrationKeepsOutstandingBudgetException(t *testing.T) {
	t.Parallel()
	current := Migrations()
	names, err := fs.Glob(current.Files, "000[1-9]_*.sql")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, name := range names {
		data, err := fs.ReadFile(current.Files, name)
		if err != nil {
			t.Fatal(err)
		}
		before[name] = &fstest.MapFile{Data: data}
	}
	s, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "upgrade.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	parts := []store.Migrations{auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), agents.Migrations()}
	if err := s.Migrate(t.Context(), append(parts, store.Migrations{Part: current.Part, Files: before})...); err != nil {
		t.Fatal(err)
	}
	f := &fixture{store: s, part: New(Options{Store: s})}
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	run := newID(t)
	exec := func(query string, args ...any) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, query, args...)
			return err
		})
	}
	exec(`INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ('repo', 'lake', 'main', false)`)
	exec(`INSERT INTO test_budgets (repository_id, suite_key, test_budget_seconds) VALUES ('repo', 'unit', 5)`)
	exec(`INSERT INTO test_budget_items (repository_id, suite_key, item, budget_seconds) VALUES ('repo', 'unit', 'pkg/TestSlow', 15)`)
	exec(`INSERT INTO test_runs (id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256,
    definition, definition_sha256, definition_differs, state, started_at)
VALUES ($1, 'repo', 'check', 1, 'tree', false, 0, $2, $3, $2, false, 'running', clock_timestamp())`, run, make([]byte, 32), poolDefinition)
	exec(`INSERT INTO test_legs (run_id, suite_key, os, position, state, test_budget_ms, items)
VALUES ($1, 'unit', 'linux', 0, 'running', 5000, 1)`, run)
	exec(`INSERT INTO test_jobs (id, run_id, suite_key, os, kind, machine_id, state, item_count, sent_at)
VALUES ('part', $1, 'unit', 'linux', 'part', $2, 'sent', 1, clock_timestamp())`, run, runner)
	exec(`INSERT INTO test_part_items (job_id, position, item) VALUES ('part', 0, 'pkg/TestSlow')`)

	if err := s.Migrate(t.Context(), append(parts, current)...); err != nil {
		t.Fatal(err)
	}
	exec(`DELETE FROM test_budget_items WHERE repository_id = 'repo'`)
	finishPoolPart(t, f, runner, &linkv1.RunTestPart{JobId: "part", Items: []string{"pkg/TestSlow"}}, 10000)
	reply, err := f.part.GetTestRun(t.Context(), connect.NewRequest(&lgtmv1.GetTestRunRequest{RunId: run}))
	if err != nil {
		t.Fatal(err)
	}
	if got := reply.Msg.GetRun().GetState(); got != lgtmv1.TestRunState_TEST_RUN_STATE_PASSED {
		t.Fatalf("The 10-second result should pass with its 15-second exception. Got %v.", got)
	}
	if got := reply.Msg.GetSlowest(); len(got) != 1 || got[0].GetBudgetMilliseconds() != 15000 {
		t.Fatalf("Expected the original 15-second item budget. Got %v.", got)
	}
}

func TestResultPagesUseDispatchBudget(t *testing.T) {
	t.Parallel()
	t.Run("SQLite", func(t *testing.T) {
		t.Parallel()
		s, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		checkResultPagesUseDispatchBudget(t, newFixtureFromStore(t, s))
	})
	t.Run("Postgres", func(t *testing.T) {
		t.Parallel()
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
