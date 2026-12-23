package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestKeptStartAdoption restarts the runner of a machine whose keepers outlived it. The run
// change fails no agent. The notices to a lead of the older run wait. The inventory adopts each
// kept and living start that names the current run, so the agent keeps its state and its active
// turn, its notices leave, and the reports of the new run apply to it. A kept start with another
// run, a kept start whose processes are gone, and an absent start fail as "process not reported".
// A living start that is not kept and names the agent's own older run waits for the runner's
// report of its end.
func TestKeptStartAdoption(t *testing.T) {
	t.Parallel()
	f := newInventoryFixture(t)
	machine := f.machine(t)
	oldRun, newRun, staleRun := recordsID(t), recordsID(t), recordsID(t)
	f.admitRun(t, machine, oldRun)

	keptWorking := f.boundLead(t, machine, "working", oldRun)
	keptIdle := f.boundLead(t, machine, "idle", oldRun)
	keptElsewhere := f.boundLead(t, machine, "working", oldRun)
	keptDead := f.boundLead(t, machine, "working", oldRun)
	missing := f.boundLead(t, machine, "idle", oldRun)
	endingByItself := f.boundLead(t, machine, "working", oldRun)
	leads := map[string]reportLead{
		"keptWorking": keptWorking, "keptIdle": keptIdle, "keptElsewhere": keptElsewhere,
		"keptDead": keptDead, "missing": missing, "endingByItself": endingByItself,
	}

	// The new runner process is admitted, and its run becomes ready after the replay.
	f.admitRun(t, machine, newRun)
	before := map[string]reportSnapshot{}
	for name, lead := range leads {
		before[name] = f.snapshot(t, lead)
	}
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: oldRun, RunID: newRun, FirstEventNumber: 1})
	})
	for name, lead := range leads {
		if f.snapshot(t, lead).rows != before[name].rows {
			t.Errorf("The run change changed the %s agent, want no change before the inventory.", name)
		}
	}

	// A worker's end is reported before the inventory. Its lead belongs to the older run.
	for _, lead := range []reportLead{keptIdle, missing} {
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.SendNotice(ctx, tx, machine, lead.agent, lead.agent, "notice: a local process event")
		})
	}
	if f.deliveredNotices(t, keptIdle) != 0 || f.waitingNotices(t, keptIdle) != 1 {
		t.Fatal("A notice reached a lead of the older run before the inventory decided on it.")
	}

	requireRecordsWrite(t, f.applyStarts(t, f.service, machine,
		keptHeld(keptWorking, newRun, true), keptHeld(keptIdle, newRun, true),
		keptHeld(keptElsewhere, staleRun, true), keptHeld(keptDead, newRun, false),
		endingByItself.held(oldRun, true),
	), "The inventory of the restarted runner did not commit.")

	t.Run("Adopted", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'working' AND run_id = $2 AND active_turn = 1 AND failure_reason IS NULL AND holds_folder
FROM agents WHERE id = $1`, keptWorking.agent, newRun) {
			t.Error("The kept working agent was not adopted into the new run with its active turn.")
		}
		f.requireNoCleanup(t, machine, keptWorking.agent, keptWorking.start)
		f.requireNoCleanup(t, machine, keptIdle.agent, keptIdle.start)
		if !storetest.Scalar[bool](t, f.observer, `
SELECT run_id = $2 AND failure_reason IS NULL AND holds_folder FROM agents WHERE id = $1`, keptIdle.agent, newRun) {
			t.Error("The kept idle agent was not adopted into the new run.")
		}
		if f.deliveredNotices(t, keptIdle) != 1 || f.waitingNotices(t, keptIdle) != 0 {
			t.Error("The adopted lead did not receive the notice that waited for it.")
		}
		// The reports of the kept start now arrive with the new run, and they apply.
		f.turnEnd(t, keptWorking, newRun, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		if !storetest.Scalar[bool](t, f.observer, "SELECT state = 'idle' FROM agents WHERE id = $1", keptWorking.agent) {
			t.Error("The end of a turn from the new run did not apply to the adopted agent.")
		}
	})

	t.Run("NotKept", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		for name, lead := range map[string]reportLead{"keptElsewhere": keptElsewhere, "keptDead": keptDead, "missing": missing} {
			if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'failed' AND failure_reason = 'process_not_reported' AND run_id = $2 FROM agents WHERE id = $1`,
				lead.agent, oldRun) {
				t.Errorf("The %s agent did not fail as process not reported in its older run.", name)
			}
			f.requireCleanup(t, machine, lead.agent, lead.start, false, nil)
		}
		if f.deliveredNotices(t, missing) != 0 || f.waitingNotices(t, missing) != 1 {
			t.Error("The notice to a lead that was not kept did not wait for its resume.")
		}
		if f.snapshot(t, endingByItself).rows != before["endingByItself"].rows {
			t.Error("The inventory changed a living start that was not kept, whose end the runner reports.")
		}
	})
}

func keptHeld(lead reportLead, run string, alive bool) *linkv1.HeldAgentStart {
	held := lead.held(run, alive)
	held.Kept = true
	return held
}

// admitRun admits a stream of the given runner run, as a new runner process's connection does.
func (f *inventoryFixture) admitRun(t *testing.T, machine, run string) {
	t.Helper()
	_, err := f.commands.BecomeCurrent(t.Context(), machine, recordsID(t), "127.0.0.1", link.RunAnnouncement{ID: run, FirstEventNumber: 1})
	requireRecordsWrite(t, err, "Link could not admit the scripted runner run.")
}

func (f *inventoryFixture) deliveredNotices(t *testing.T, lead reportLead) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM thread_items WHERE agent_id = $1 AND origin = 'notice'", lead.agent)
}

func (f *inventoryFixture) waitingNotices(t *testing.T, lead reportLead) int64 {
	t.Helper()
	return storetest.Scalar[int64](t, f.observer, "SELECT count(*) FROM agent_waiting_notices WHERE lead_id = $1", lead.agent)
}
