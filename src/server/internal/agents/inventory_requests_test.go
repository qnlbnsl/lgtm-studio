package agents

import (
	"context"
	"slices"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestInventoryRequestsOfOlderRun lets the inventory of a restarted client fail a start of the
// older run that it does not report. The start's open requests close as "client restarted"
// before the failure closes the rest. A start of the current run that the inventory lacks did not
// end with a restart of the client, so its requests close only through the failure.
func TestInventoryRequestsOfOlderRun(t *testing.T) {
	t.Parallel()
	f := newInventoryFixture(t)
	machine := f.machine(t)
	oldRun, newRun := recordsID(t), recordsID(t)
	f.admitRun(t, machine, oldRun)
	older := f.boundLead(t, machine, "working", oldRun)
	f.admitRun(t, machine, newRun)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	current := f.boundLead(t, machine, "working", newRun)

	ends := map[string][]string{}
	f.service.RegisterRequestHooks(RequestHooks{
		StartEnded: func(_ context.Context, _ *store.Tx, agentID, startID, reason string) error {
			ends[agentID+"/"+startID] = append(ends[agentID+"/"+startID], reason)
			return nil
		},
	})
	requireRecordsWrite(t, f.applyStarts(t, f.service, machine), "The inventory of the restarted client did not commit.")

	if got := ends[older.agent+"/"+older.start]; !slices.Equal(got, []string{"client_restarted", "process_not_reported"}) {
		t.Errorf("The requests of the older run's start closed with the reasons %q, want client_restarted first.", got)
	}
	if got := ends[current.agent+"/"+current.start]; !slices.Equal(got, []string{"process_not_reported"}) {
		t.Errorf("The requests of the current run's start closed with the reasons %q, want only process_not_reported.", got)
	}
}
