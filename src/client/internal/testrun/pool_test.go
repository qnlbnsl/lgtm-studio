package testrun

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The pool runs at most as many items at a time as the part has slots, and hands every result
// to the report.
func TestPoolRunsWithinItsSlots(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	running, most := 0, 0
	var reported []string
	items := []string{"a", "b", "c", "d", "e", "f", "g"}
	runPool(context.Background(), items, 3, func(_ context.Context, item string) itemResult {
		mu.Lock()
		running++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(30 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return itemResult{item: item, outcome: outcomePassed}
	}, func(result itemResult) { reported = append(reported, result.item) })
	if most != 3 {
		t.Errorf("at most %d items ran at a time, want 3", most)
	}
	if len(reported) != len(items) {
		t.Errorf("reported %v", reported)
	}
}

// The runner stops a test at three times its budget, and at no less than the minimum (rule 34).
// An item with an exception has its own budget.
func TestStopLimit(t *testing.T) {
	t.Parallel()
	b := newBudgets(10_000, []*linkv1.TestBudgetException{{Item: "long", BudgetMilliseconds: 100_000}}, time.Minute)
	if got := b.stopLimit("any"); got != time.Minute {
		t.Errorf("a test of 10 seconds stops at %s, want the minimum of 1m", got)
	}
	if got := b.stopLimit("long"); got != 300*time.Second {
		t.Errorf("an exception of 100 seconds stops at %s, want 5m", got)
	}
	if got := newBudgets(0, nil, 0).stopLimit("x"); got != DefaultStopMinimum {
		t.Errorf("a job without a budget stops at %s, want %s", got, DefaultStopMinimum)
	}
	if got := newBudgets(40_000, nil, time.Second).stopLimit("x"); got != 120*time.Second {
		t.Errorf("a test of 40 seconds stops at %s, want 2m", got)
	}
}

// A process past its limit ends with every process of its group, as "Stopped at the limit".
func TestProcessStoppedAtLimit(t *testing.T) {
	// Serial. The deadline kills the entire group of sleeping processes.
	var l *launcher
	started := time.Now()
	result := l.run(context.Background(), process{
		argv: []string{"sh", "-c", "echo before; sleep 30 & sleep 30; echo after"}, env: testEnv(t), limit: 300 * time.Millisecond,
	})
	if time.Since(started) > 10*time.Second {
		t.Fatalf("the process ran %s past a limit of 300 ms", time.Since(started))
	}
	r := judge("item", result, false, false)
	if r.outcome != outcomeAtLimit || !strings.Contains(r.output, "before") || !strings.HasSuffix(r.output, atLimitWords) {
		t.Errorf("the item ended %v with %q", r.outcome, r.output)
	}
}

// An output keeps its last 16 KiB, cut at a character boundary from the start.
func TestOutputKeepsItsEnd(t *testing.T) {
	t.Parallel()
	w := &tailWriter{limit: 8}
	_, _ = w.Write([]byte("abcdef"))
	_, _ = w.Write([]byte("ghé"))
	if got := w.String(); got != "cdefghé" {
		t.Errorf("kept %q, want %q", got, "cdefghé")
	}
	long := strings.Repeat("x", outputLimit) + "end"
	if got := tailText("é"+long, outputLimit); len(got) > outputLimit || !strings.HasSuffix(got, "end") {
		t.Errorf("kept %d bytes ending %q", len(got), got[len(got)-3:])
	}
}
