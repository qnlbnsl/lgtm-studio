package agents

import (
	"context"
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Issue 1967: a lead's first thread item holds the owner's goal, and the steps of the phase that
// the lead heard after it apart from the goal, with the phase's name. The window and a single save
// both carry them, and the window counts their bytes.
func TestLeadFirstItemKeepsStepsApart(t *testing.T) {
	t.Parallel()
	f := newLeadRecordsFixture(t)
	machineID := f.machine(t)
	f.saveChoice(t, machineID)
	lead, start := recordsLead(t, machineID), recordsID(t)
	steps := &webv1.PhaseSteps{PhaseName: "1 Define", Text: "The project entered 1 Define.\n\nThe steps of 1 Define:\nAsk."}
	err := f.write(t, machineID, func(ctx context.Context, tx *store.Tx, service projects.AgentLifecycle) error {
		if err := service.CreateLead(ctx, tx, lead, initialRecordsGoal, steps); err != nil {
			return err
		}
		return service.BindLeadStart(ctx, tx, lead.GetId(), start)
	})
	requireRecordsWrite(t, err, "The starting lead and its first item could not commit.")
	var window, save *webv1.ThreadItem
	var fitted, cut bool
	err = f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		items, _, err := readThreadItems(ctx, tx, lead.GetId(), 1, 10, 1<<20)
		if err != nil {
			return err
		}
		if len(items) == 1 {
			window = items[0]
		}
		// The window counts the steps: a limit that holds the goal alone leaves the item out.
		_, fitted, err = readThreadItems(ctx, tx, lead.GetId(), 1, 10, len(initialRecordsGoal)+len(steps.GetText()))
		if err != nil {
			return err
		}
		_, cut, err = readThreadItems(ctx, tx, lead.GetId(), 1, 10, len(initialRecordsGoal))
		if err != nil {
			return err
		}
		save, err = loadThreadSave(ctx, tx, lead.GetId(), "1/1")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, item := range map[string]*webv1.ThreadItem{"window": window, "save": save} {
		if item.GetText() != initialRecordsGoal || item.GetPhaseSteps().GetPhaseName() != "1 Define" ||
			item.GetPhaseSteps().GetText() != steps.GetText() {
			t.Errorf("The %s holds the text %q and the steps %v, want the goal and the steps of 1 Define apart.", name, item.GetText(), item.GetPhaseSteps())
		}
	}
	if fitted || !cut {
		t.Errorf("The window left the item out %v with room for its goal and steps and %v with room for its goal alone, want false and true.", fitted, cut)
	}
}
