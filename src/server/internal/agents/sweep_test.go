package agents

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestAgentStartDeadline(t *testing.T) {
	t.Parallel()
	t.Run("ControlledBoundary", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		atDeadline := f.lead(t, machine, "starting", true)
		overdue := f.lead(t, machine, "starting", true)
		live := f.lead(t, machine, "working", true)
		created := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
		setAgentCreationTime(t, f, atDeadline, created)
		setAgentCreationTime(t, f, overdue, created.Add(time.Microsecond))
		setAgentCreationTime(t, f, live, created.Add(-time.Hour))
		beforeDeadline, beforeOverdue := f.snapshot(t, atDeadline), f.snapshot(t, overdue)
		liveBefore := f.snapshot(t, live)
		deadline := created.Add(8 * time.Minute)
		start := agentSettlement(t, atDeadline, link.CommandStartAgent, link.OutcomeTimedOut, 0).Command
		payload, err := proto.Marshal(start)
		if err != nil {
			t.Fatal("The unrelated Link expiry fixture could not encode the start.")
		}
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at)
VALUES ($1, $2, 'start_agent', $3, $4, $4::timestamptz + interval '5 minutes')
`, start.GetId(), machine, payload, created)
			return err
		})

		requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(-time.Microsecond)), "The pre-deadline sweep failed.")
		f.requireSnapshot(t, atDeadline, beforeDeadline)
		f.requireSnapshot(t, overdue, beforeOverdue)
		requireSettlementIntent(t, f, atDeadline, false)
		requireSettlementIntent(t, f, overdue, false)

		requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline), "The exact-deadline sweep failed.")
		requireStartDeadlineFailure(t, f, atDeadline)
		if !storetest.Scalar[bool](t, f.observer, `SELECT outcome IS NULL FROM link_commands WHERE id = $1`, start.GetId()) {
			t.Error("The Agents deadline also settled the Link ledger.")
		}
		// The other row is one microsecond short of its own deadline.
		f.requireLead(t, overdue, "starting", "", 0, "", false, true, 1)
		requireSettlementIntent(t, f, overdue, false)
		f.requireLead(t, live, "working", live.run, 1, "", false, true, 1)
		if f.snapshot(t, live).rows != liveBefore.rows {
			t.Error("The sweep changed a lead whose start already applied.")
		}

		requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(time.Second)), "The overdue sweep failed.")
		requireStartDeadlineFailure(t, f, overdue)
		after := f.snapshot(t, atDeadline)
		requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(time.Minute)), "The repeated sweep failed.")
		f.requireSnapshot(t, atDeadline, after)
		settleAgentDouble(t, f, agentSettlement(t, atDeadline, link.CommandStartAgent, link.OutcomeTimedOut, 0))
		f.requireSnapshot(t, atDeadline, after)
		if slots := f.count(t, machine); slots != 3 {
			t.Errorf("The sweep left %d occupied slots, want three.", slots)
		}

		releaseSettlementLead(t, f, atDeadline, recordsID(t))
		f.requireLead(t, atDeadline, "failed", "", 0, "start_timed_out", true, false, 2)
		f.requireCheckout(t, atDeadline, false, nil)
		requireSettlementIntent(t, f, atDeadline, false)
		if slots := f.count(t, machine); slots != 2 {
			t.Errorf("Matching cleanup left %d occupied slots, want two.", slots)
		}
	})

	// RealTick waits for one pass of the production ticker of 30 seconds on purpose: it proves that the real periodic
	// pass runs after the first one. Alone with the race detector it took 30.5 seconds on 2026-11-29. The agents
	// service has no setting for its interval, so a shorter pass is proven through app.Limits.AgentSweep in
	// servertest.TestLimitsAgentStopAndSweep instead.
	t.Run("RealTick", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		machine := f.machine(t)
		startup, target := f.lead(t, machine, "starting", true), f.lead(t, machine, "starting", true)
		dbNow := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
		setAgentCreationTime(t, f, startup, dbNow.Add(-9*time.Minute))
		setAgentCreationTime(t, f, target, dbNow)

		ctx, cancel := context.WithCancel(t.Context())
		finished := make(chan struct{})
		diagnostics := make(chan struct{}, 1)
		go func() {
			defer close(finished)
			f.service.RunSweep(ctx, func(error) {
				select {
				case diagnostics <- struct{}{}:
				default:
				}
			})
		}()
		t.Cleanup(func() {
			cancel()
			select {
			case <-finished:
			case <-time.After(5 * time.Second):
				t.Error("The sweep did not stop after cancellation.")
			}
		})
		awaitDeadlineFailure(t, f, startup, diagnostics, 5*time.Second)
		f.requireLead(t, target, "starting", "", 0, "", false, true, 1)
		// The worker is running. Age only the target, then observe the real periodic pass.
		dbNow = storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()")
		setAgentCreationTime(t, f, target, dbNow.Add(-8*time.Minute-time.Second))
		awaitDeadlineFailure(t, f, target, diagnostics, 40*time.Second)
		requireStartDeadlineFailure(t, f, target)
		if slots := f.count(t, machine); slots != 2 {
			t.Errorf("The real sweep left %d occupied slots, want two.", slots)
		}
	})

	t.Run("ContinuesAfterMachineFailure", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		failedMachine, otherMachine := f.machine(t), f.machine(t)
		f.service.commands = &stopPresenceDouble{
			State: link.NewState(f.db, f.registry, link.NewHub()), unavailable: failedMachine,
		}
		bad := f.lead(t, failedMachine, "starting", true)
		good := f.lead(t, otherMachine, "starting", true)
		f.intent(t, bad, false, false)
		at := storetest.Scalar[time.Time](t, f.observer, "SELECT clock_timestamp()").Add(-time.Hour)
		setAgentCreationTime(t, f, bad, at)
		setAgentCreationTime(t, f, good, at)
		err := f.service.Sweep(t.Context(), at.Add(time.Hour))
		if err == nil || err.Error() == stopPresenceFault.Error() {
			t.Error("An unavailable machine did not produce a fixed sweep diagnostic.")
		}
		requireStartDeadlineFailure(t, f, good)
	})
}

func setAgentCreationTime(t *testing.T, f *leadReportsFixture, lead reportLead, at time.Time) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET created_at = $2 WHERE id = $1", lead.agent, at)
		return err
	})
}

func requireStartDeadlineFailure(t *testing.T, f *leadReportsFixture, lead reportLead) {
	t.Helper()
	f.requireLead(t, lead, "failed", "", 0, "start_timed_out", true, true, 2)
	f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
	f.requireCheckout(t, lead, true, nil)
	requireSettlementIntent(t, f, lead, true)
	f.requireIntentAtFailure(t, lead)
}

// requireIntentAtFailure checks that the stop intent of a failed lead carries the database's time
// of the write that failed it, which is also the beginning time of the lead's failure note.
func (f *leadReportsFixture) requireIntentAtFailure(t *testing.T, lead reportLead) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM agent_stop_intents AS i
    JOIN thread_items AS n ON n.agent_id = i.agent_id AND n.kind = 'note' AND n.note_kind = $4
    WHERE i.machine_id = $1 AND i.agent_id = $2 AND i.start_id = $3 AND i.requested_at = n.began_at
)`, lead.machine, lead.agent, lead.start, int32(webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)) {
		t.Error("The stop intent's request time is not the database time of the write that failed the lead.")
	}
}

func awaitDeadlineFailure(t *testing.T, f *leadReportsFixture, lead reportLead, diagnostics <-chan struct{}, limit time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	ticks := time.NewTicker(100 * time.Millisecond)
	defer ticks.Stop()
	for {
		if storetest.Scalar[bool](t, f.observer, "SELECT state = 'failed' FROM agents WHERE id = $1", lead.agent) {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("The production sweep did not fail the overdue held start.")
		case <-diagnostics:
			t.Fatal("The production sweep reported an error before applying the deadline.")
		case <-ticks.C:
		}
	}
}

func TestAgentStopReplacement(t *testing.T) {
	t.Parallel()
	t.Run("WaitingApproval", func(t *testing.T) {
		t.Parallel()
		f := newSettlementFixture(t)
		var waiting machines.Machine
		requireRecordsWrite(t, f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			var err error
			waiting, err = f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
				PublicKey: make([]byte, 32), HostName: "Waiting scripted machine", TokenID: recordsID(t),
			})
			return err
		}), "The unapproved fixture machine could not be created.")
		lead := f.lead(t, waiting.ID, "starting", true)
		intent := f.intent(t, lead, false, true)
		run := recordsID(t)
		state, stream := settlementLink(t, f, waiting.ID, run, link.PartHooks{})
		f.service.commands = &stopPresenceDouble{State: state, machine: waiting.ID, stream: stream, held: true}
		f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
			return f.service.StreamAdmitted(ctx, tx, link.Admission{
				MachineID: waiting.ID, StreamID: stream, RunID: run, Ready: true,
			})
		})
		requireRecordsWrite(t, f.service.Sweep(t.Context(), intent.at), "The unapproved sweep failed.")
		f.requireIntent(t, intent, true)
		if count := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'stop_agent'`, waiting.ID); count != 0 {
			t.Error("The unapproved machine received a stop command.")
		}
	})
	t.Run("PromotionRetriesReplayIntent", testStopReplacementOnPromotion)
	t.Run("SameRun", testStopReplacementSameRun)
}

func testStopReplacementOnPromotion(t *testing.T) {
	t.Parallel()
	f := newSettlementFixture(t)
	machine, oldRun, run := f.machine(t), recordsID(t), recordsID(t)
	lead := f.lead(t, machine, "starting", true)
	f.timeoutStarting(t, lead)
	state, _ := settlementLink(t, f, machine, oldRun, link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportFolderSeen: replayCleanupIntentDouble(f.service, lead),
		},
		StreamAdmitted: f.service.StreamAdmitted,
		RunChanged:     f.service.RunChanged,
	})
	f.service.commands = &stopPresenceDouble{State: state}
	// The replacement needs two replayed events before promotion. No held
	// presence is visible to the hook, and no sweep is running.
	stream := recordsID(t)
	_, err := state.BecomeCurrent(t.Context(), machine, stream, "127.0.0.1", link.RunAnnouncement{
		ID: run, FirstEventNumber: 3, LastEventNumber: 2,
	})
	requireRecordsWrite(t, err, "The replaying stream could not be admitted.")
	requireSettlementEvent(t, state, machine, stream, lead.reportCarrier(1), true)
	f.requireLead(t, lead, "failed", "", 0, "start_timed_out", true, true, 2)
	f.requireCheckout(t, lead, true, nil)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
    AND command_id IS NULL AND owner_requested_by IS NULL AND NOT unknown_start)
`, machine, lead.agent, lead.start) {
		t.Error("Replay did not leave an automatic cleanup intent waiting for promotion.")
	}

	requireSettlementEvent(t, state, machine, stream, lead.reportCarrier(2), true)
	f.requireMark(t, machine, 2)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM agent_stop_intents i JOIN link_commands c ON c.id = i.command_id AND c.machine_id = i.machine_id
    WHERE i.machine_id = $1 AND i.agent_id = $2 AND i.start_id = $3
    AND i.owner_requested_by IS NULL AND c.action = 'stop_agent' AND c.outcome IS NULL
)`, machine, lead.agent, lead.start) {
		t.Error("Promotion did not queue the exact pending cleanup before inventory or sweep.")
	}
	f.requireLead(t, lead, "failed", "", 0, "start_timed_out", true, true, 2)
	f.requireCheckout(t, lead, true, nil)
}

// replayCleanupIntentDouble leaves an existing exact intent for the later promotion.
func replayCleanupIntentDouble(service *Service, lead reportLead) func(context.Context, *store.Tx, string, *linkv1.Event) error {
	requestedAt := time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)
	return func(ctx context.Context, tx *store.Tx, machine string, event *linkv1.Event) error {
		if event.GetNumber() != 1 {
			return nil
		}
		return service.putStopIntent(ctx, tx, machine, lead.agent, lead.start, false, nil, requestedAt)
	}
}

func testStopReplacementSameRun(t *testing.T) {
	t.Parallel()
	f := newSettlementFixture(t)
	machine := f.machine(t)
	run := recordsID(t)
	lead := f.lead(t, machine, "working", true)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE agents SET run_id = $2 WHERE id = $1", lead.agent, run)
		return err
	})
	lead.run = run
	intent := f.intent(t, lead, false, true)
	// This overlapping unknown pair must keep its own pointer and must not acquire owner attribution.
	overlap := lead
	overlap.agent = recordsID(t)
	otherIntent := f.intent(t, overlap, true, false)

	state, oldStream := settlementLink(t, f, machine, run, link.PartHooks{StreamAdmitted: f.service.StreamAdmitted})
	presence := &stopPresenceDouble{State: state, machine: machine, stream: oldStream}
	f.service.commands = presence
	now := intent.at.Add(time.Minute)
	requireRecordsWrite(t, f.service.Sweep(t.Context(), now), "The offline sweep failed.")
	f.requireIntent(t, intent, true)
	f.requireIntent(t, otherIntent, true)
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StreamAdmitted(ctx, tx, link.Admission{MachineID: machine, StreamID: oldStream, RunID: run, Ready: false})
	})
	f.requireIntent(t, intent, true)

	// A new stream for the same run is admitted while Presence still has no held stream.
	newStream := recordsID(t)
	head := recordsFeedHead(t, f.observer)
	_, err := state.BecomeCurrent(t.Context(), machine, newStream, "127.0.0.1", link.RunAnnouncement{ID: run, FirstEventNumber: 1})
	requireRecordsWrite(t, err, "Link could not admit the same-run replacement.")
	first := requireStopAttempt(t, f, intent)
	otherIntent.command = new(requireStopAttempt(t, f, otherIntent))
	if count := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM feed WHERE position > $1 AND topic = 'machine_outbox' AND key = $2 AND change = 'saved'
`, head, machine); count != 1 {
		t.Errorf("Same-run admission recorded %d outbox wakes, want one.", count)
	}
	presence.stream, presence.held = newStream, true
	// Repeat eligible admission and run a sweep before settling any command.
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.StreamAdmitted(ctx, tx, link.Admission{MachineID: machine, StreamID: newStream, RunID: run, Ready: true})
	})
	requireRecordsWrite(t, f.service.Sweep(t.Context(), now), "The online sweep with an outstanding stop failed.")
	if got := requireStopAttempt(t, f, intent); got != first {
		t.Error("Admission or sweep replaced a stop that was still outstanding.")
	}

	previous := first
	for _, outcome := range []link.SettlementOutcome{link.OutcomeExpired, link.OutcomeHistoryRestored, link.OutcomeDone} {
		t.Run(string(outcome), func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			result := agentSettlement(t, lead, link.CommandStopAgent, outcome, 0)
			result.Command.Id = previous
			// Link owns the ledger write. This double delivers the exact attempt it settled.
			f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, `
UPDATE link_commands SET outcome = $2, finished_at = transaction_timestamp(),
    payload = NULL, sent_stream_id = $3, dispatched = true, handoff_started = true WHERE id = $1
`, previous, outcome, newStream)
				if err != nil {
					return err
				}
				return f.service.SettleCommand(ctx, tx, result)
			})
			f.requireIntent(t, intent, true)
			f.requireIntent(t, otherIntent, true)
			f.requireLead(t, lead, "working", run, 1, "", false, true, 1)
			f.requireCheckout(t, lead, true, nil)

			requireRecordsWrite(t, f.service.Sweep(t.Context(), now), "The replacement sweep failed.")
			next := requireStopAttempt(t, f, intent)
			if next == previous {
				t.Error("A settled stop was reused instead of queuing a fresh attempt.")
			}
			settleAgentDouble(t, f, result)
			if got := requireStopAttempt(t, f, intent); got != next {
				t.Error("A stale result retired the replacement stop.")
			}
			requireSettlementLedger(t, f, result)
			previous = next
		})
	}

	wrong := lead
	wrong.start = recordsID(t)
	releaseSettlementLead(t, f, wrong, run)
	f.requireCheckout(t, lead, true, nil)
	if got := requireStopAttempt(t, f, intent); got != previous {
		t.Error("A different start's confirmation retired the current stop.")
	}
	releaseSettlementLead(t, f, lead, run)
	f.requireLead(t, lead, "stopped", run, 0, "", false, false, 2)
	f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN)
	f.requireCheckout(t, lead, false, nil)
	f.requireIntent(t, intent, false)
	f.requireIntent(t, otherIntent, true)
}

var stopPresenceFault = errors.New("The scripted presence lookup failed.")

type stopPresenceDouble struct {
	*link.State
	machine, stream, unavailable string
	held                         bool
}

func (d *stopPresenceDouble) Presence(_ context.Context, _ machines.Querier, ids []string) (map[string]machines.Presence, error) {
	found := make(map[string]machines.Presence)
	for _, id := range ids {
		if id == d.unavailable {
			return nil, stopPresenceFault
		}
		if id == d.machine && d.stream != "" {
			found[id] = machines.Presence{StreamID: d.stream, Held: d.held, FactsReceived: true, HarnessesReceived: true}
		}
	}
	return found, nil
}

func requireStopAttempt(t *testing.T, f *leadReportsFixture, intent reportIntent) string {
	t.Helper()
	lead := intent.lead
	id := storetest.Scalar[string](t, f.observer, `
SELECT coalesce(command_id, '') FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
`, lead.machine, lead.agent, lead.start)
	if id == "" {
		t.Fatal("The exact intent has no outstanding stop attempt.")
	}
	intent.command = &id
	f.requireIntent(t, intent, true)
	if count := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'stop_agent' AND outcome IS NULL
`, lead.machine); count != 2 {
		t.Errorf("The machine has %d unsettled stop commands, want one per exact intent.", count)
	}
	payload := storetest.Scalar[[]byte](t, f.observer, `
SELECT payload FROM link_commands WHERE machine_id = $1 AND id = $2
    AND action = 'stop_agent' AND outcome IS NULL AND expires_at - created_at = interval '2 minutes'
`, lead.machine, id)
	command := new(linkv1.Command)
	if err := proto.Unmarshal(payload, command); err != nil ||
		command.GetStopAgent().GetAgentId() != lead.agent || command.GetStopAgent().GetStartId() != lead.start {
		t.Error("The stop command does not carry the exact held start.")
	}
	return id
}
