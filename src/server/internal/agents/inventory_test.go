package agents

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestAgentStartsReconcile(t *testing.T) {
	t.Parallel()
	f := newInventoryFixture(t)
	machine, otherMachine := f.machine(t), f.machine(t)
	oldRun, run, staleRun := recordsID(t), recordsID(t), recordsID(t)

	// A run change before inventory fails nothing. The inventory decides on this lead of the
	// older run, and it does not report the lead's start.
	restarted := f.boundLead(t, machine, "working", oldRun)
	restartedBefore := f.snapshot(t, restarted)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: oldRun, RunID: run, FirstEventNumber: 1})
	})
	if f.snapshot(t, restarted).rows != restartedBefore.rows {
		t.Error("The run change changed a lead of the older run before the inventory.")
	}
	f.requireNoCleanup(t, restarted.machine, restarted.agent, restarted.start)

	living := f.boundLead(t, machine, "working", run)
	missing := f.boundLead(t, machine, "working", run)
	dead := f.boundLead(t, machine, "working", run)
	conflicting := f.boundLead(t, machine, "working", run)
	idle := f.boundLead(t, machine, "idle", run)
	neverOffered := f.lead(t, machine, "starting", true)
	neverOfferedStart := f.seedStartCommand(t, neverOffered, "")
	handedOver := f.lead(t, machine, "starting", true)
	handedOverStart := f.seedStartCommand(t, handedOver, recordsID(t))
	finalHeld := f.lead(t, machine, "failed", true)
	released := f.boundLead(t, machine, "working", run)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, machine, released.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED))
	})
	f.requireLead(t, released, "failed", run, 0, "process_ended", false, false, 2)
	ownerLive := f.boundLead(t, machine, "working", run)
	ownerIntent := f.intent(t, ownerLive, false, true)
	other := f.boundLead(t, otherMachine, "working", run)
	unknown := reportLead{machine: machine, agent: recordsID(t), start: recordsID(t)}

	unchanged := map[string]reportSnapshot{}
	for name, lead := range map[string]reportLead{
		"living": living, "neverOffered": neverOffered, "handedOver": handedOver,
		"finalHeld": finalHeld, "released": released, "ownerLive": ownerLive, "other": other,
	} {
		unchanged[name] = f.snapshot(t, lead)
	}
	releases := f.projects.releaseCalls.Load()

	requireRecordsWrite(t, f.applyStarts(t, f.service, machine,
		living.held(run, true), dead.held(run, false), conflicting.held(staleRun, true), handedOver.held(run, true),
		finalHeld.held(finalHeld.run, true), released.held(run, true), ownerLive.held(run, true), unknown.held(run, true),
	), "The first fresh inventory did not commit.")

	t.Run("Liveness", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		for name, lead := range map[string]reportLead{"living": living, "ownerLive": ownerLive, "other": other} {
			if f.snapshot(t, lead).rows != unchanged[name].rows {
				t.Errorf("Inventory changed the %s lead whose exact start and run live.", name)
			}
		}
		for name, lead := range map[string]reportLead{"missing": missing, "dead": dead, "conflicting": conflicting} {
			t.Run(name, func(t *testing.T) {
				// Serial. The cases inspect successive states of the same inventory.
				f.requireLead(t, lead, "failed", run, 0, "process_not_reported", false, true, 2)
				f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
				f.requireCheckout(t, lead, true, nil)
				f.requireCleanup(t, machine, lead.agent, lead.start, false, nil)
				f.requireIntentAtFailure(t, lead)
			})
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'failed' AND failure_reason = 'process_not_reported' AND NOT failure_before_start
    AND active_turn IS NULL AND holds_folder AND run_id = $2
FROM agents WHERE id = $1`, idle.agent, run) {
			t.Error("Inventory did not fail the missing idle lead while keeping its hold.")
		}
		f.requireCleanup(t, machine, idle.agent, idle.start, false, nil)
	})

	t.Run("StartingAndFinalLeads", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		for name, lead := range map[string]reportLead{"neverOffered": neverOffered, "handedOver": handedOver} {
			if f.snapshot(t, lead).rows != unchanged[name].rows {
				t.Errorf("Inventory changed or bound the producer of the %s starting lead.", name)
			}
			f.requireNoCleanup(t, lead.machine, lead.agent, lead.start)
		}
		for _, start := range []string{neverOfferedStart, handedOverStart} {
			if !storetest.Scalar[bool](t, f.observer, "SELECT outcome IS NULL FROM link_commands WHERE id = $1", start) {
				t.Error("Inventory settled a start that Link still owns.")
			}
		}
		if f.snapshot(t, finalHeld).rows != unchanged["finalHeld"].rows {
			t.Error("Inventory replaced the final reason of a held lead.")
		}
		f.requireCleanup(t, machine, finalHeld.agent, finalHeld.start, false, nil)
		// The lead of the older run whose start is not reported fails, and its cleanup is queued.
		f.requireLead(t, restarted, "failed", oldRun, 0, "process_not_reported", false, true, 2)
		f.requireNote(t, restarted, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
		f.requireCleanup(t, machine, restarted.agent, restarted.start, false, nil)
		if f.projects.releaseCalls.Load() != releases {
			t.Error("Inventory released a reservation.")
		}
	})

	var unknownStop, releasedStop string
	t.Run("CleanupOnlyAndUnknownPairs", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		if f.snapshot(t, released).rows != unchanged["released"].rows {
			t.Error("A pair reported after its own release changed the released lead.")
		}
		releasedStop = f.requireCleanup(t, machine, released.agent, released.start, true, nil)
		unknownStop = f.requireCleanup(t, machine, unknown.agent, unknown.start, true, nil)
		ownerIntent.command = proto.String(f.requireCleanup(t, machine, ownerLive.agent, ownerLive.start, false, proto.String("owner")))
		f.requireIntent(t, ownerIntent, true)
		// Each exact intent has one outstanding attempt.
		if got := f.unsettledStops(t, machine); got != 9 {
			t.Errorf("The machine has %d unsettled stops after inventory, want nine.", got)
		}
		if f.allowStart(t, f.service, machine) {
			t.Error("The start gate opened while unknown cleanup is outstanding.")
		}
		if !f.allowStart(t, f.service, otherMachine) {
			t.Error("Unknown cleanup on one machine closed the gate of another.")
		}
	})

	// Before the next stream, the owner's stop of the living lead is in flight.
	livingIntent := f.installIntentCommand(t, f.intent(t, living, false, true))
	claimant := reportLead{machine: machine, agent: recordsID(t), start: living.start}
	requireRecordsWrite(t, f.applyStarts(t, f.service, machine,
		claimant.held(run, true), unknown.held(run, true), handedOver.held(run, true),
		finalHeld.held(finalHeld.run, true), released.held(run, true), ownerLive.held(run, true),
	), "The second fresh inventory did not commit.")

	t.Run("ConflictingClaimKeepsEachTuple", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		f.requireLead(t, living, "failed", run, 0, "process_not_reported", false, true, 2)
		f.requireIntent(t, livingIntent, true)
		claim := f.requireCleanup(t, machine, claimant.agent, claimant.start, true, nil)
		if claim == *livingIntent.command {
			t.Error("The conflicting claim reused the known lead's stop pointer.")
		}
		if got := f.requireCleanup(t, machine, unknown.agent, unknown.start, true, nil); got != unknownStop {
			t.Error("A repeated unknown pair received a second stop attempt.")
		}
		if got := f.requireCleanup(t, machine, released.agent, released.start, true, nil); got != releasedStop {
			t.Error("A repeated cleanup-only pair received a second stop attempt.")
		}
		f.requireCheckout(t, living, true, nil)

		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, machine, claimant.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		f.requireNoCleanup(t, machine, claimant.agent, claimant.start)
		f.requireIntent(t, livingIntent, true)
		f.requireCheckout(t, living, true, nil)
		f.requireLead(t, living, "failed", run, 0, "process_not_reported", false, true, 2)

		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, machine, living.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		f.requireIntent(t, livingIntent, false)
		f.requireCheckout(t, living, false, nil)
		f.requireLead(t, living, "failed", run, 0, "process_not_reported", false, false, 2)
	})

	t.Run("OmissionKeepsUnknownCleanup", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		reopened := reopenedSettlementService(t, f.leadReportsFixture)
		releases := f.projects.releaseCalls.Load()
		requireRecordsWrite(t, f.applyStarts(t, reopened, machine, ownerLive.held(run, true), handedOver.held(run, true)),
			"The third fresh inventory did not commit.")
		if got := f.requireCleanup(t, machine, unknown.agent, unknown.start, true, nil); got != unknownStop {
			t.Error("Omission changed the unknown cleanup attempt.")
		}
		if got := f.requireCleanup(t, machine, released.agent, released.start, true, nil); got != releasedStop {
			t.Error("Omission changed the cleanup-only attempt.")
		}
		if f.allowStart(t, reopened, machine) {
			t.Error("Omitting an unknown pair opened the start gate.")
		}
		if f.projects.releaseCalls.Load() != releases {
			t.Error("Inventory released a reservation.")
		}

		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, machine, unknown.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		f.requireNoCleanup(t, machine, unknown.agent, unknown.start)
		if f.allowStart(t, f.service, machine) {
			t.Error("The gate opened while the cleanup-only pair is outstanding.")
		}
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, machine, released.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
		})
		f.requireNoCleanup(t, machine, released.agent, released.start)
		if f.snapshot(t, released).rows != unchanged["released"].rows {
			t.Error("Confirming the cleanup-only pair changed the released lead.")
		}
		// A known final held lead still waits for cleanup but holds only its own slot.
		f.requireCleanup(t, machine, finalHeld.agent, finalHeld.start, false, nil)
		if !f.allowStart(t, reopened, machine) {
			t.Error("The gate stayed closed after every unknown pair confirmed cleanup.")
		}
	})
}

// TestAgentStartsWaitForTheEndOfAStop lets a runner reconnect while it carries out a stop. The group
// is gone before the inventory, and the report of its end follows. The agent then ends as stopped,
// and not as a process that nobody reported. Without a stop, a dead group still fails the agent.
func TestAgentStartsWaitForTheEndOfAStop(t *testing.T) {
	t.Parallel()
	f := newInventoryFixture(t)
	machine, run := f.machine(t), recordsID(t)
	stopping, crashed := f.boundLead(t, machine, "working", run), f.boundLead(t, machine, "working", run)
	intent := f.installIntentCommand(t, f.intent(t, stopping, false, true))
	before := f.snapshot(t, stopping)

	requireRecordsWrite(t, f.applyStarts(t, f.service, machine, stopping.held(run, false), crashed.held(run, false)),
		"The inventory during the stop did not commit.")
	if f.snapshot(t, stopping).rows != before.rows {
		t.Error("The inventory ended an agent whose stop the runner still reports.")
	}
	f.requireIntent(t, intent, true)
	f.requireCheckout(t, stopping, true, nil)
	f.requireLead(t, crashed, "failed", run, 0, "process_not_reported", false, true, 2)

	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, machine, stopping.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	f.requireLead(t, stopping, "stopped", run, 0, "", false, false, 2)
	f.requireIntent(t, intent, false)
	f.requireCheckout(t, stopping, false, nil)
}

func TestAgentStartsCutoffOrder(t *testing.T) {
	t.Parallel()
	f := newInventoryFixture(t)
	machine, run := f.machine(t), recordsID(t)
	ending := f.boundLead(t, machine, "working", run)
	eligible := f.boundLead(t, machine, "working", run)
	unknown := reportLead{machine: machine, agent: recordsID(t), start: recordsID(t)}
	saveRepairSettlementsDouble(t, f.leadReportsFixture, machine, []link.Settlement{
		agentSettlement(t, ending, link.CommandPrompt, link.OutcomeHistoryRestored, 1),
		agentSettlement(t, eligible, link.CommandPrompt, link.OutcomeHistoryRestored, 1),
	})
	requireDeferredRows(t, f.leadReportsFixture, machine, 2)
	endingBefore, eligibleBefore := f.snapshot(t, ending), f.snapshot(t, eligible)
	starts := []*linkv1.HeldAgentStart{eligible.held(run, true), unknown.held(run, true)}

	t.Run("StopEnqueueFailureRollsBack", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		f.commands.failStop.Store(true)
		err := f.applyStarts(t, f.service, machine, starts...)
		f.commands.failStop.Store(false)
		if err == nil {
			t.Fatal("A refused stop enqueue did not abort the inventory write.")
		}
		if f.commands.stopAttempts.Load() == 0 {
			t.Fatal("The inventory write did not try to queue the required cleanup.")
		}
		f.requireSnapshot(t, ending, endingBefore)
		f.requireSnapshot(t, eligible, eligibleBefore)
		requireDeferredRows(t, f.leadReportsFixture, machine, 2)
		if got := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_stop_intents WHERE machine_id = $1", machine); got != 0 {
			t.Errorf("The aborted inventory left %d stop intents.", got)
		}
		if got := f.unsettledStops(t, machine); got != 0 {
			t.Errorf("The aborted inventory left %d stop commands.", got)
		}
	})

	t.Run("LivenessBeforeDeferredEffects", func(t *testing.T) {
		// Serial. The cases inspect successive states of the same inventory.
		// The deferred rows survive for the next fresh apply, also after a restart.
		reopened := reopenedSettlementService(t, f.leadReportsFixture)
		requireRecordsWrite(t, f.applyStarts(t, reopened, machine, starts...), "The retried inventory did not commit.")
		requireSettlementNotes(t, f.leadReportsFixture, eligible, 1, 1, webv1.ThreadNoteKind_THREAD_NOTE_KIND_HISTORY_RESTORED)
		f.requireCheckout(t, eligible, true, nil)
		f.requireNoCleanup(t, machine, eligible.agent, eligible.start)

		f.requireLead(t, ending, "failed", run, 0, "process_not_reported", false, true, 2)
		got := storetest.Rows[webv1.ThreadNoteKind](t, f.observer,
			"SELECT note_kind FROM thread_items WHERE agent_id = $1 AND kind = 'note' ORDER BY number", ending.agent)
		if !slices.Equal(got, []webv1.ThreadNoteKind{webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED}) {
			t.Errorf("The lead that inventory ended has notes %v, want only the failure note.", got)
		}
		f.requireCheckout(t, ending, true, nil)
		f.requireCleanup(t, machine, ending.agent, ending.start, false, nil)
		f.requireCleanup(t, machine, unknown.agent, unknown.start, true, nil)
		requireDeferredRows(t, f.leadReportsFixture, machine, 0)
		if f.allowStart(t, reopened, machine) {
			t.Error("The start gate opened while unknown cleanup is outstanding.")
		}

		after := f.snapshot(t, eligible)
		requireRecordsWrite(t, f.applyStarts(t, reopened, machine, starts...), "A later inventory did not commit.")
		if f.snapshot(t, eligible).rows != after.rows {
			t.Error("A later inventory applied a consumed deferred effect again.")
		}
	})
}

var errInventoryStopFault = errors.New("The scripted stop enqueue failed.")

// inventoryCommandsDouble stores real Link commands and can refuse one stop enqueue.
// Link item 5 supplies the real current-stream presence at inventory.
type inventoryCommandsDouble struct {
	*link.State
	failStop     atomic.Bool
	stopAttempts atomic.Int32
}

func (d *inventoryCommandsDouble) EnqueueCommand(ctx context.Context, tx *store.Tx, machineID string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetStopAgent() != nil {
		d.stopAttempts.Add(1)
		if d.failStop.Load() {
			return "", errInventoryStopFault
		}
	}
	return d.State.EnqueueCommand(ctx, tx, machineID, command, ttl)
}

func (d *inventoryCommandsDouble) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	found := make(map[string]machines.Presence)
	for _, id := range ids {
		found[id] = machines.Presence{StreamID: id, Held: true, FactsReceived: true, HarnessesReceived: true}
	}
	return found, nil
}

type inventoryFixture struct {
	*leadReportsFixture
	commands *inventoryCommandsDouble
}

func newInventoryFixture(t *testing.T) *inventoryFixture {
	t.Helper()
	f := newLeadReportsFixture(t)
	commands := &inventoryCommandsDouble{State: link.NewState(f.db, f.registry, link.NewHub())}
	f.service.commands = commands
	return &inventoryFixture{leadReportsFixture: f, commands: commands}
}

func (f *inventoryFixture) boundLead(t *testing.T, machine, state, run string) reportLead {
	t.Helper()
	lead := f.lead(t, machine, state, true)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET run_id = $2 WHERE id = $1", lead.agent, run)
		return err
	})
	lead.run = run
	return lead
}

// seedStartCommand stores the lead's StartAgent in the Link ledger, offered on a stream or not.
func (f *inventoryFixture) seedStartCommand(t *testing.T, lead reportLead, stream string) string {
	t.Helper()
	payload, err := proto.Marshal(agentSettlement(t, lead, link.CommandStartAgent, link.OutcomeDone, 0).Command)
	if err != nil {
		t.Fatal("The start command fixture could not be encoded.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, sent_stream_id, handoff_started, dispatched)
VALUES ($1, $2, 'start_agent', $3, transaction_timestamp(), transaction_timestamp() + interval '5 minutes',
    NULLIF($4, ''), $4 <> '', $4 <> '')`, lead.start, lead.machine, payload, stream)
		return err
	})
	return lead.start
}

func (lead reportLead) held(run string, alive bool) *linkv1.HeldAgentStart {
	return &linkv1.HeldAgentStart{AgentId: lead.agent, StartId: lead.start, RunId: run, ProcessAlive: alive}
}

// applyStarts replaces Link item 5, which applies the first fresh inventory under the machine lock.
func (f *inventoryFixture) applyStarts(t *testing.T, service *Service, machine string, starts ...*linkv1.HeldAgentStart) error {
	t.Helper()
	ordered := slices.Clone(starts)
	slices.SortFunc(ordered, func(a, b *linkv1.HeldAgentStart) int { return strings.Compare(a.GetStartId(), b.GetStartId()) })
	return f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return service.AgentStartsApplied(ctx, tx, machine, &linkv1.AgentStarts{Starts: ordered})
	})
}

// allowStart replaces the Agents half of the combined read that Link item 5 provides.
func (f *inventoryFixture) allowStart(t *testing.T, service *Service, machine string) bool {
	t.Helper()
	var allowed bool
	err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		var err error
		allowed, err = service.AllowAgentStart(ctx, tx, machine)
		return err
	})
	requireRecordsWrite(t, err, "The start gate could not be read.")
	return allowed
}

// requireCleanup checks one exact intent and its outstanding stop, and returns the stop identifier.
func (f *inventoryFixture) requireCleanup(t *testing.T, machine, agent, start string, unknown bool, owner *string) string {
	t.Helper()
	id := storetest.Scalar[string](t, f.observer, `
SELECT coalesce((
    SELECT c.id FROM agent_stop_intents i
    JOIN link_commands c ON c.id = i.command_id AND c.machine_id = i.machine_id
    WHERE i.machine_id = $1 AND i.agent_id = $2 AND i.start_id = $3
        AND i.unknown_start = $4 AND i.owner_requested_by IS NOT DISTINCT FROM $5
        AND c.action = 'stop_agent' AND c.outcome IS NULL AND c.expires_at - c.created_at = interval '2 minutes'
), '')`, machine, agent, start, unknown, owner)
	if id == "" {
		t.Errorf("The exact pair has no cleanup intent with unknown %t and one outstanding two-minute stop.", unknown)
		return ""
	}
	command := new(linkv1.Command)
	payload := storetest.Scalar[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE id = $1", id)
	if err := proto.Unmarshal(payload, command); err != nil ||
		!proto.Equal(command.GetStopAgent(), &linkv1.StopAgent{AgentId: agent, StartId: start}) {
		t.Error("The cleanup stop does not name the exact agent and start.")
	}
	return id
}

func (f *inventoryFixture) requireNoCleanup(t *testing.T, machine, agent, start string) {
	t.Helper()
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3)`,
		machine, agent, start) {
		t.Error("The exact pair has a stop intent, want none.")
	}
}

func (f *inventoryFixture) unsettledStops(t *testing.T, machine string) int {
	t.Helper()
	return storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'stop_agent' AND outcome IS NULL`, machine)
}
