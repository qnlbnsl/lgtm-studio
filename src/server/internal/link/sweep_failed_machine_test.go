package link

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// TestSweepRetentionContinuesAfterFailedDelete holds point 2 of issue 1702. The retention pass goes on
// to the other machines when one machine's delete fails, as the timeout pass does.
func TestSweepRetentionContinuesAfterFailedDelete(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	failing := f.machine(t, bytes.Repeat([]byte{1}, 32), "failing retention delete")
	healthy := f.machine(t, bytes.Repeat([]byte{2}, 32), "healthy retention delete")
	f.approve(t, failing.ID)
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.r.SetApproved(ctx, tx, healthy.ID, "Healthy retention machine")
	}); err != nil {
		t.Fatalf("The fixture could not approve the healthy machine. %v", err)
	}
	failingStream := f.admit(t, failing.ID, 1)
	healthyStream := f.admit(t, healthy.ID, 1)

	now := storetest.Scalar[time.Time](t, f.obs, "SELECT clock_timestamp()")
	// The failing machine's row finished first, so the pass reaches it before the healthy one.
	kept := seedSweepTerminal(t, f, failing.ID, failingStream.ID, now.Add(-12*24*time.Hour), now.Add(-9*24*time.Hour))
	pruned := seedSweepTerminal(t, f, healthy.ID, healthyStream.ID, now.Add(-10*24*time.Hour), now.Add(-8*24*time.Hour))
	outboxFixtureExec(t, f.obs, `CREATE TABLE fixture_delete_fault (machine_id text NOT NULL);
		CREATE FUNCTION fixture_refuse_delete() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF EXISTS (SELECT FROM fixture_delete_fault WHERE machine_id = OLD.machine_id) THEN
				RAISE EXCEPTION 'The fixture refused the retention delete.';
			END IF;
			RETURN OLD;
		END $$;
		CREATE TRIGGER fixture_refuse_delete BEFORE DELETE ON link_commands
			FOR EACH ROW EXECUTE FUNCTION fixture_refuse_delete()`)
	outboxFixtureExec(t, f.obs, `INSERT INTO fixture_delete_fault (machine_id) VALUES ($1)`, failing.ID)

	if err := f.state.SweepCommands(t.Context()); err == nil {
		t.Error("The sweep returned no error after one machine's retention delete failed.")
	}
	if !storetest.Scalar[bool](t, f.obs, "SELECT EXISTS (SELECT FROM link_commands WHERE id = $1)", kept) {
		t.Error("The failing machine's refused delete removed its terminal command.")
	}
	if storetest.Scalar[bool](t, f.obs, "SELECT EXISTS (SELECT FROM link_commands WHERE id = $1)", pruned) {
		t.Error("The retention pass stopped at the failed machine and kept the healthy machine's eight-day-old terminal command.")
	}
}

// TestSweepSkipsFailedMachineOnLaterPages holds point 3 of issue 1702. A machine whose timeout batch
// failed is not tried again on a later page of the same sweep.
func TestSweepSkipsFailedMachineOnLaterPages(t *testing.T) {
	t.Parallel()
	f := newPresenceFixture(t, nil)
	failing := f.machine(t, bytes.Repeat([]byte{1}, 32), "failing on every page")
	healthy := f.machine(t, bytes.Repeat([]byte{2}, 32), "healthy after the pages")
	f.approve(t, failing.ID)
	if err := f.s.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.r.SetApproved(ctx, tx, healthy.ID, "Healthy paged machine")
	}); err != nil {
		t.Fatalf("The fixture could not approve the healthy machine. %v", err)
	}
	failingStream := f.admit(t, failing.ID, 1)
	healthyStream := f.admit(t, healthy.ID, 1)

	// The failing machine's due commands fill the first page and reach into the second one.
	for i := range commandSweepPageSize + 1 {
		seedSettlementCommand(t, f, failing.ID, failingStream.ID, restartAction(), -49*time.Hour+time.Duration(i)*time.Second)
	}
	other := seedSettlementCommand(t, f, healthy.ID, healthyStream.ID, restartAction(), -47*time.Hour)

	newSettlementAudit(t, f)
	refusal := store.NewDomainError("The fixture refused the failing machine's timeout callback.")
	var failingCalls int
	registerRestartSettlement(t, f, func(ctx context.Context, tx *store.Tx, settlement Settlement) error {
		if settlement.MachineID == failing.ID {
			failingCalls++
			return refusal
		}
		return recordRestartSettlement(ctx, tx, settlement)
	})

	if err := f.state.SweepCommands(t.Context()); err == nil {
		t.Error("The sweep returned no error after the failing machine's timeout callback.")
	}
	if failingCalls != 1 {
		t.Errorf("The sweep tried the failing machine %d times in one pass, want once.", failingCalls)
	}
	requireSettlementTerminal(t, f, other.id, "timed_out")
	requireSettlementAudit(t, f, other.id, OutcomeTimedOut, nil, 0)
}
