package testruns

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of budgets, rules 30 to 32 and SetTestBudgets.
const (
	defaultTestBudgetSeconds = 20
	maxTestBudgetSeconds     = 3600
	maxSuiteBudgetSeconds    = 86400
	maxBudgetExceptions      = 200
)

// suiteBudget is the owner's budget of one suite of a repository.
type suiteBudget struct {
	SuiteSeconds    *uint32
	TestSeconds     uint32
	Exceptions      map[string]uint32
	ProposedSeconds *uint32
	ProposedFrom    *string
}

// readBudget returns the budget of a suite, with the default test budget of 20 seconds when the
// owner set none (rule 31).
func readBudget(ctx context.Context, q machines.Querier, repositoryID, suiteKey string) (suiteBudget, error) {
	budget := suiteBudget{TestSeconds: defaultTestBudgetSeconds, Exceptions: map[string]uint32{}}
	err := q.QueryRow(ctx, `
SELECT suite_budget_seconds, test_budget_seconds, proposed_suite_budget_seconds, proposed_from_run_id
FROM test_budgets WHERE repository_id = $1 AND suite_key = $2`, repositoryID, suiteKey).Scan(
		&budget.SuiteSeconds, &budget.TestSeconds, &budget.ProposedSeconds, &budget.ProposedFrom)
	if errors.Is(err, pgx.ErrNoRows) {
		return budget, nil
	}
	if err != nil {
		return suiteBudget{}, err
	}
	rows, err := q.Query(ctx, `
SELECT item, budget_seconds FROM test_budget_items WHERE repository_id = $1 AND suite_key = $2 ORDER BY item`,
		repositoryID, suiteKey)
	if err != nil {
		return suiteBudget{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var item string
		var seconds uint32
		if err := rows.Scan(&item, &seconds); err != nil {
			return suiteBudget{}, err
		}
		budget.Exceptions[item] = seconds
	}
	return budget, rows.Err()
}

// itemBudgetMilliseconds is the budget of one item: its exception, or the test budget.
func (b suiteBudget) itemBudgetMilliseconds(item string) uint32 {
	if seconds, ok := b.Exceptions[item]; ok {
		return seconds * 1000
	}
	return b.TestSeconds * 1000
}

// project returns the budget as the Tests view shows it.
func (b suiteBudget) project(suiteKey string) *lgtmv1.TestBudget {
	budget := &lgtmv1.TestBudget{
		SuiteKey: suiteKey, SuiteBudgetSeconds: b.SuiteSeconds, TestBudgetSeconds: b.TestSeconds,
		ProposedSuiteBudgetSeconds: b.ProposedSeconds, ProposedFromRunId: b.ProposedFrom,
	}
	for item, seconds := range b.Exceptions {
		budget.Exceptions = append(budget.Exceptions, &lgtmv1.TestBudgetItem{Item: item, BudgetSeconds: seconds})
	}
	sortBudgetItems(budget.Exceptions)
	return budget
}

func sortBudgetItems(items []*lgtmv1.TestBudgetItem) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j].GetItem() < items[j-1].GetItem(); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// validBudget checks a budget of SetTestBudgets. The proposed fields are read-only and ignored.
func validBudget(budget *lgtmv1.TestBudget) bool {
	if budget == nil || !link.TestSuiteKey.MatchString(budget.GetSuiteKey()) ||
		budget.GetTestBudgetSeconds() < 1 || budget.GetTestBudgetSeconds() > maxTestBudgetSeconds ||
		(budget.SuiteBudgetSeconds != nil && (budget.GetSuiteBudgetSeconds() < 1 || budget.GetSuiteBudgetSeconds() > maxSuiteBudgetSeconds)) ||
		len(budget.GetExceptions()) > maxBudgetExceptions {
		return false
	}
	seen := map[string]bool{}
	for _, exception := range budget.GetExceptions() {
		if exception == nil || !link.ValidTestItem(exception.GetItem()) || seen[exception.GetItem()] ||
			exception.GetBudgetSeconds() < 1 || exception.GetBudgetSeconds() > maxTestBudgetSeconds {
			return false
		}
		seen[exception.GetItem()] = true
	}
	return true
}

// writeBudget replaces the budget of a suite. Setting a suite's budget removes its proposal (rule
// 32c).
func writeBudget(ctx context.Context, tx *store.Tx, repositoryID string, budget *lgtmv1.TestBudget) error {
	_, err := tx.Exec(ctx, `
INSERT INTO test_budgets (repository_id, suite_key, suite_budget_seconds, test_budget_seconds)
VALUES ($1, $2, $3, $4)
ON CONFLICT (repository_id, suite_key) DO UPDATE SET
    suite_budget_seconds = EXCLUDED.suite_budget_seconds, test_budget_seconds = EXCLUDED.test_budget_seconds,
    proposed_suite_budget_seconds = CASE WHEN EXCLUDED.suite_budget_seconds IS NULL
        THEN test_budgets.proposed_suite_budget_seconds END,
    proposed_from_run_id = CASE WHEN EXCLUDED.suite_budget_seconds IS NULL
        THEN test_budgets.proposed_from_run_id END`,
		repositoryID, budget.GetSuiteKey(), budget.SuiteBudgetSeconds, budget.GetTestBudgetSeconds())
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM test_budget_items WHERE repository_id = $1 AND suite_key = $2`,
		repositoryID, budget.GetSuiteKey()); err != nil {
		return err
	}
	for _, exception := range budget.GetExceptions() {
		if _, err := tx.Exec(ctx, `
INSERT INTO test_budget_items (repository_id, suite_key, item, budget_seconds) VALUES ($1, $2, $3, $4)`,
			repositoryID, budget.GetSuiteKey(), exception.GetItem(), exception.GetBudgetSeconds()); err != nil {
			return err
		}
	}
	return nil
}
