package testrun

import (
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

type outcome = linkv1.TestItemOutcome

const (
	outcomePassed     = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED
	outcomeFailed     = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED
	outcomeSkipped    = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_SKIPPED
	outcomeAtLimit    = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_STOPPED_AT_LIMIT
	outcomeMemoryCap  = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MEMORY_CAP
	defaultTestBudget = 20 * time.Second
	// DefaultStopMinimum is the least time after which the runner stops a test (rule 34).
	DefaultStopMinimum = 60 * time.Second
	// stopFactor is how many times its budget a test may run before the runner stops it.
	stopFactor = 3
)

// Words that the runner adds to the output of an item that it ended.
const (
	atLimitWords   = "Stopped at the limit"
	memoryCapWords = "Ended at the memory cap"
)

// budgets holds the budget of each test of a part: one for every test, and exceptions by item.
type budgets struct {
	test       time.Duration
	exceptions map[string]time.Duration
	minimum    time.Duration
}

func newBudgets(testMilliseconds uint32, exceptions []*linkv1.TestBudgetException, minimum time.Duration) budgets {
	b := budgets{test: time.Duration(testMilliseconds) * time.Millisecond, minimum: minimum}
	if b.test <= 0 {
		// A list job carries no budget, and the owner's rule of 2026-11-29 is 20 seconds a test.
		b.test = defaultTestBudget
	}
	if b.minimum <= 0 {
		b.minimum = DefaultStopMinimum
	}
	for _, exception := range exceptions {
		if exception.GetBudgetMilliseconds() == 0 {
			continue
		}
		if b.exceptions == nil {
			b.exceptions = make(map[string]time.Duration)
		}
		b.exceptions[exception.GetItem()] = time.Duration(exception.GetBudgetMilliseconds()) * time.Millisecond
	}
	return b
}

// budget returns the budget of an item.
func (b budgets) budget(item string) time.Duration {
	if budget, ok := b.exceptions[item]; ok {
		return budget
	}
	return b.test
}

// stopLimit returns when the runner stops an item: at three times its budget, and at no less than
// the minimum (rule 34).
func (b budgets) stopLimit(item string) time.Duration {
	return max(stopFactor*b.budget(item), b.minimum)
}

// judge turns the end of an item's process into its outcome. passed says whether the kind found
// the item passed, and skipped whether it found the item skipped. Only a failed item keeps its
// output.
func judge(item string, result processResult, passed, skipped bool) itemResult {
	r := itemResult{item: item, duration: result.duration}
	switch {
	case result.atLimit:
		r.outcome = outcomeAtLimit
		r.output = withWords(result.output, atLimitWords)
	case result.memoryCap:
		r.outcome = outcomeMemoryCap
		r.output = withWords(result.output, memoryCapWords)
	case result.err != nil:
		r.outcome = outcomeFailed
		r.output = withWords(result.output, result.err.Error())
	case passed && skipped:
		r.outcome = outcomeSkipped
	case passed:
		r.outcome = outcomePassed
	default:
		r.outcome = outcomeFailed
		r.output = result.output
	}
	return r
}

// withWords ends an output with the runner's words, within the limit of an output.
func withWords(output, words string) string {
	if output != "" && !strings.HasSuffix(output, "\n") {
		output += "\n"
	}
	return tailText(output+words, outputLimit)
}
