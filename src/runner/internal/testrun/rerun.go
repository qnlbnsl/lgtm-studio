package testrun

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	outcomeMissingItem  = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MISSING
	outcomeBesideOthers = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILS_BESIDE_OTHERS
	// soloRerunMax is how many failed items a part runs again alone (rule 56).
	soloRerunMax = 10
	// missingWords end the output of an item that the runner could not find (rule 52).
	missingWords = "Missing"
)

// itemFinder is a kind that can tell which named items of a part it cannot find.
type itemFinder interface {
	missing(ctx context.Context, w *workspace, items []string) []string
}

// runPrepared lists or runs in a prepared folder. A list reports its items and keeps the folder
// for its own part; from sprint 2 the server plans the parts, so the lister runs no item itself
// (rules 44 and 52). A part runs its named items: a named item that the kind cannot find fails as
// missing, and the others run in the pool and then alone when they failed (rule 56).
func (j *job) runPrepared(ws *prepared, started time.Time) (linkv1.TestJobFault, string, time.Time) {
	ctx := j.ctx
	ws.work.slots = j.slots
	if j.spec.list {
		items, output, err := ws.kind.list(ctx, ws.work)
		if err != nil {
			return j.listFault(faultPrepare, output, started)
		}
		prepared := time.Now()
		if !j.reportListed(items, prepared.Sub(started)) {
			return faultOther, "", prepared
		}
		if ctx.Err() != nil {
			return faultStopped, "", prepared
		}
		if len(items) > 0 {
			j.handover = ws
		}
		return faultNone, "", prepared
	}
	items := j.items()
	if output, err := ws.kind.ready(ctx, ws.work, items); err != nil {
		return faultPrepare, output, time.Now()
	}
	var missing []string
	if finder, ok := ws.kind.(itemFinder); ok {
		missing = finder.missing(ctx, ws.work, items)
	}
	prepared := time.Now()
	if ctx.Err() != nil {
		return faultStopped, "", prepared
	}
	reports := newResultBatch(j)
	for _, item := range missing {
		reports.add(itemResult{item: item, outcome: outcomeMissingItem, output: missingWords})
	}
	runnable := slices.DeleteFunc(slices.Clone(items), func(item string) bool { return slices.Contains(missing, item) })
	j.runItems(ctx, ws, runnable, reports.add)
	reports.close()
	if ctx.Err() != nil {
		return faultStopped, "", prepared
	}
	return faultNone, "", prepared
}

// runItems runs the items of a part side by side within its slots, and then each failed item
// once more alone, at most 10 in a part, in the order of the part. An item that passes alone ends
// as failing beside other tests, with the output and the time of its failure. A part that the
// server marks as a solo rerun runs its items one at a time, and an item that passes there fails
// beside other tests as well (rule 56).
func (j *job) runItems(ctx context.Context, ws *prepared, items []string, report func(itemResult)) {
	run := func(ctx context.Context, item string) itemResult {
		n := j.active.Add(1)
		defer j.active.Add(^uint32(0))
		for peak := j.peakWorkers.Load(); peak < n && !j.peakWorkers.CompareAndSwap(peak, n); peak = j.peakWorkers.Load() {
		}
		return ws.kind.run(ctx, ws.work, item, j.spec.budgets.stopLimit(item))
	}
	if j.spec.soloRerun {
		runPool(ctx, items, 1, run, func(result itemResult) {
			if result.outcome == outcomePassed {
				result.outcome = outcomeBesideOthers
			}
			report(result)
		})
		return
	}
	var failed []itemResult
	slots := j.slots
	if suite := ws.work.suite; suite != nil && (suite.Kind == kindCommand || (suite.Kind == kindPlaywright && j.spec.maxParallel == 0)) {
		// An older server has no memory estimate. Keep its conservative
		// browser limit. Generic commands may start their own pools.
		slots = min(2, slots)
	}
	runPool(ctx, items, slots, run, func(result itemResult) {
		if rerunnable(result) {
			failed = append(failed, result)
			return
		}
		report(result)
	})
	order := make(map[string]int, len(items))
	for i, item := range items {
		order[item] = i
	}
	slices.SortFunc(failed, func(a, b itemResult) int { return cmp.Compare(order[a.item], order[b.item]) })
	for i, result := range failed {
		if i < soloRerunMax && ctx.Err() == nil {
			if alone := run(ctx, result.item); ctx.Err() == nil && alone.outcome == outcomePassed {
				result.outcome = outcomeBesideOthers
			}
		}
		report(result)
	}
}

// rerunnable says whether a failed item runs again alone: a plain failure. A package that did not
// compile fails the same way alone, and an item stopped at its limit or at the memory cap would
// take as long again.
func rerunnable(result itemResult) bool {
	return result.outcome == outcomeFailed && !strings.HasSuffix(result.item, " "+buildFailed)
}
