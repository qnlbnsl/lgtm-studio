package actions

import (
	"context"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestNightlySettlementNotifiesOwnerAndLeadOnce(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.now = time.Date(2026, 12, 4, 2, 0, 0, 0, time.UTC)
	f.step(f.part.fireNightly(t.Context()))
	runs := f.runs(place{projectID: "p1"})
	if len(runs) != 1 {
		t.Fatalf("Expected a single nightly run, got %v.", runs)
	}
	wantID := runs[0].GetId()
	calls := 0
	f.part.SetNightlyNotification(func(_ context.Context, _ *store.Tx, runID, projectID string, outcome lgtmv1.RunState) error {
		calls++
		if runID != wantID || projectID != "p1" || outcome != lgtmv1.RunState_RUN_STATE_PASSED {
			t.Errorf("Unexpected nightly notification: %s %s %s.", runID, projectID, outcome)
		}
		return nil
	})
	event := &linkv1.Event{Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: &linkv1.ActionRunEnded{
		RunId: wantID, Outcome: linkv1.RunState_RUN_STATE_PASSED,
	}}}
	f.report(desk, event, f.part.runEnded)
	f.report(desk, event, f.part.runEnded)
	f.step(f.part.deliverNotices(t.Context()))
	if calls != 1 || len(f.link.notices) != 1 {
		t.Fatalf("The owner received %d notifications and the lead received %d notices.", calls, len(f.link.notices))
	}
}
