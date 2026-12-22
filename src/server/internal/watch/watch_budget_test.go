package watch

import (
	"testing"
	"time"
)

// budgetWatches is two browser tabs that each hold every one of the contract's 18 Watch calls.
const budgetWatches = 36

// TestWatchLoadBudget covers points 2 and 3 of issue 1654 with a stated budget.
// On the smallest main pool that the store accepts, budgetWatches watches that open at once all receive their
// snapshot, although one snapshot is admitted at a time. One matching change then reaches every watch, although
// each watch reads it with a connection of the main pool.
func TestWatchLoadBudget(t *testing.T) {
	t.Parallel()
	const smallestPool = 8
	x := newFixSized(t, smallestPool)
	x.save("before", "budget", "v1")

	started := time.Now()
	runs := make([]*run, budgetWatches)
	for i := range runs {
		runs[i] = x.serve(x.source("budget"), nil, nil)
	}
	for i, r := range runs {
		msg := r.next(t, "a snapshot of a watch opened at once with the others")
		if msg.Snapshot == nil || len(msg.Snapshot.Records) != 1 {
			t.Fatalf("watch %d did not start with the one saved record", i)
		}
	}
	opened := time.Since(started)

	position := x.save("after", "budget", "v2")
	for _, r := range runs {
		requireSaved(t, r.next(t, "the change on every watch"), position, wRec{ID: "after", Scope: "budget", Value: "v2"})
	}
	t.Logf("%d watches opened in %v and received one change in %v", budgetWatches, opened, time.Since(started)-opened)
}
