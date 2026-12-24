package agents

import (
	"context"
	"slices"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestAgentCommandOutcomeMatrix(t *testing.T) {
	t.Parallel()
	f := newSettlementFixture(t)
	machine, otherMachine := f.machine(t), f.machine(t)
	failedNote := webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	deliveryNote := webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED
	cancelNote := webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED
	outcomes := []link.SettlementOutcome{
		link.OutcomeDone, link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported,
		link.OutcomeInterrupted, link.OutcomeTimedOut, link.OutcomeRemoved,
	}
	for _, outcome := range outcomes {
		t.Run("Start/"+string(outcome), func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			lead := f.lead(t, machine, "starting", true)
			if outcome == link.OutcomeRemoved {
				f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
					return f.service.SettleCommand(ctx, tx, agentSettlement(t, lead, link.CommandStartAgent, outcome, 0))
				})
				requireSettlementIntent(t, f, lead, false)
				return
			}
			reasons := map[link.SettlementOutcome]string{
				link.OutcomeDone: "other", link.OutcomeFailed: "other",
				link.OutcomeExpired: "start_not_delivered", link.OutcomeUnsupported: "start_not_delivered",
				link.OutcomeInterrupted: "start_interrupted", link.OutcomeTimedOut: "start_timed_out",
			}
			settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandStartAgent, outcome, 0))
			f.requireLead(t, lead, "failed", "", 0, reasons[outcome], true, true, 2)
			f.requireNote(t, lead, 2, 1, 2, failedNote)
			f.requireCheckout(t, lead, true, nil)
			requireSettlementIntent(t, f, lead, true)
			if outcome == link.OutcomeInterrupted {
				releaseSettlementLead(t, f, lead, recordsID(t))
				f.requireLead(t, lead, "failed", "", 0, "start_interrupted", true, false, 2)
				f.requireCheckout(t, lead, false, nil)
				requireSettlementIntent(t, f, lead, false)
			}
		})
		t.Run("Prompt/"+string(outcome), func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			// The active turn is above 1, so a note with a constant turn fails (issue 1763).
			lead := f.lead(t, machine, "working", true)
			settlementLaterTurnDouble(t, f, lead, lead.run, 3)
			before := f.snapshot(t, lead)
			settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandPrompt, outcome, 3))
			switch outcome {
			case link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported:
				f.requireLead(t, lead, "idle", lead.run, 0, "", false, true, 4)
				f.requireNote(t, lead, 4, 3, 4, deliveryNote)
				requireSettlementIntent(t, f, lead, false)
			case link.OutcomeTimedOut:
				f.requireLead(t, lead, "failed", lead.run, 0, "machine_did_not_answer", false, true, 4)
				f.requireNote(t, lead, 4, 3, 4, failedNote)
				requireSettlementIntent(t, f, lead, true)
			default:
				f.requireSnapshot(t, lead, before)
				requireSettlementIntent(t, f, lead, false)
			}
			f.requireCheckout(t, lead, true, nil)
		})
		t.Run("Cancel/"+string(outcome), func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			lead := f.lead(t, machine, "working", true)
			before := f.snapshot(t, lead)
			settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandCancelTurn, outcome, 1))
			switch outcome {
			case link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported, link.OutcomeTimedOut:
				requireSettlementNotes(t, f, lead, 1, 1, cancelNote)
				after := f.snapshot(t, lead)
				settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandCancelTurn, outcome, 1))
				f.requireSnapshot(t, lead, after)
			default:
				f.requireSnapshot(t, lead, before)
			}
			requireSettlementIntent(t, f, lead, false)
			f.requireCheckout(t, lead, true, nil)
		})
	}

	choice := f.saveChoice(t, machine)
	for _, outcome := range append(outcomes, link.OutcomeHistoryRestored) {
		t.Run("Stop/"+string(outcome), func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			lead := f.lead(t, machine, "working", true)
			intent := f.installIntentCommand(t, f.intent(t, lead, false, true))
			before := f.snapshot(t, lead)
			result := agentSettlement(t, lead, link.CommandStopAgent, outcome, 0)
			settleAgentDouble(t, f, result)
			f.requireIntent(t, intent, true)
			result.Command.Id = *intent.command
			settleAgentDouble(t, f, result)
			if outcome != link.OutcomeRemoved {
				intent.command = nil
			}
			f.requireIntent(t, intent, true)
			f.requireSnapshot(t, lead, before)
		})
		t.Run("Describe/"+string(outcome), func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			result := agentSettlement(t, reportLead{machine: machine}, link.CommandDescribeHarness, outcome, 0)
			f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE harness_choices SET describe_command_id = $2 WHERE id = $1", choice.GetId(), result.Command.GetId())
				return err
			})
			query := "SELECT to_jsonb(harness_choices)::text FROM harness_choices WHERE id = $1"
			before := storetest.Scalar[string](t, f.observer, query, choice.GetId())
			head := recordsFeedHead(t, f.observer)
			settleAgentDouble(t, f, result)
			if storetest.Scalar[string](t, f.observer, query, choice.GetId()) != before || recordsFeedHead(t, f.observer) != head {
				t.Error("The description settlement changed a choice without a matching report.")
			}
		})
	}

	t.Run("CorrelationAndAppliedReports", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		lead := f.lead(t, machine, "starting", true)
		stale := lead
		stale.start = recordsID(t)
		before := f.snapshot(t, lead)
		settleAgentDouble(t, f, agentSettlement(t, stale, link.CommandStartAgent, link.OutcomeFailed, 0))
		stale = lead
		stale.machine = otherMachine
		settleAgentDouble(t, f, agentSettlement(t, stale, link.CommandStartAgent, link.OutcomeFailed, 0))
		f.requireSnapshot(t, lead, before)
		requireSettlementIntent(t, f, lead, false)

		run := recordsID(t)
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, machine, lead.started(run))
		})
		before = f.snapshot(t, lead)
		for _, outcome := range outcomes {
			settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandStartAgent, outcome, 0))
		}
		f.requireSnapshot(t, lead, before)
		requireSettlementIntent(t, f, lead, false)

		f.turnEnd(t, lead, run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		before = f.snapshot(t, lead)
		settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandPrompt, link.OutcomeTimedOut, 1))
		f.requireSnapshot(t, lead, before)

		settlementLaterTurnDouble(t, f, lead, run, 2)
		before = f.snapshot(t, lead)
		for _, kind := range []link.CommandKind{link.CommandPrompt, link.CommandCancelTurn} {
			settleAgentDouble(t, f, agentSettlement(t, lead, kind, link.OutcomeFailed, 1))
			stale = lead
			stale.start = recordsID(t)
			settleAgentDouble(t, f, agentSettlement(t, stale, kind, link.OutcomeFailed, 2))
			stale = lead
			stale.machine = otherMachine
			settleAgentDouble(t, f, agentSettlement(t, stale, kind, link.OutcomeFailed, 2))
			settleAgentDouble(t, f, agentSettlement(t, lead, kind, link.OutcomeFailed, 3))
		}
		f.requireSnapshot(t, lead, before)
	})

	t.Run("TerminalEvidenceBeforeCoveredFailure", func(t *testing.T) {
		// Serial. The cases share the agent fixture and its state.
		for _, ownerStop := range []bool{true, false} {
			testSettlementTerminalPrecedence(t, f, ownerStop)
		}
	})
}

// TestAgentSettlementQueuesStopAtOnce requires the stop that the settling write itself queues
// when a held start or a prompt settles as failed, without waiting for the sweep (issue 1762).
func TestAgentSettlementQueuesStopAtOnce(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name               string
		approved, attached bool
	}{
		{"ApprovedAndConnected", true, true},
		{"MachineAbsent", true, false},
		{"MachineNotApproved", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newSettlementFixture(t)
			var machine string
			if tc.approved {
				machine = f.machine(t)
			} else {
				requireRecordsWrite(t, f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
					waiting, err := f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
						PublicKey: make([]byte, 32), HostName: "Waiting scripted machine", TokenID: recordsID(t),
					})
					machine = waiting.ID
					return err
				}), "The unapproved fixture machine could not be created.")
			}
			presence := &stopPresenceDouble{State: link.NewState(f.db, f.registry, link.NewHub())}
			if tc.attached {
				presence.machine, presence.stream, presence.held = machine, recordsID(t), true
			}
			f.service.commands = presence

			start := f.lead(t, machine, "starting", true)
			settleAgentDouble(t, f, agentSettlement(t, start, link.CommandStartAgent, link.OutcomeExpired, 0))
			f.requireLead(t, start, "failed", "", 0, "start_not_delivered", true, true, 2)
			requireImmediateStop(t, f, start, tc.approved && tc.attached, 1)

			prompt := f.lead(t, machine, "working", true)
			settleAgentDouble(t, f, agentSettlement(t, prompt, link.CommandPrompt, link.OutcomeTimedOut, 1))
			f.requireLead(t, prompt, "failed", prompt.run, 0, "machine_did_not_answer", false, true, 2)
			requireImmediateStop(t, f, prompt, tc.approved && tc.attached, 2)
		})
	}
}

// requireImmediateStop requires the lead's stop intent and, when want holds, one unsettled stop
// command that its intent points to and that carries its exact start; total counts the
// machine's unsettled stop commands so far.
func requireImmediateStop(t *testing.T, f *leadReportsFixture, lead reportLead, want bool, total int) {
	t.Helper()
	requireSettlementIntent(t, f, lead, true)
	id := storetest.Scalar[string](t, f.observer, `
SELECT coalesce(command_id, '') FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
`, lead.machine, lead.agent, lead.start)
	count := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = 'stop_agent' AND outcome IS NULL`, lead.machine)
	if !want {
		if id != "" || count != 0 {
			t.Fatalf("The settlement queued a stop on a machine that is absent or not approved: %d unsettled stop commands.", count)
		}
		return
	}
	if id == "" || count != total {
		t.Fatalf("The settling write left %d unsettled stop commands and an intent without a command (%t). Want %d and a command.",
			count, id == "", total)
	}
	payload := storetest.Scalar[[]byte](t, f.observer, `
SELECT payload FROM link_commands WHERE machine_id = $1 AND id = $2 AND action = 'stop_agent' AND outcome IS NULL`, lead.machine, id)
	command := new(linkv1.Command)
	if err := proto.Unmarshal(payload, command); err != nil ||
		command.GetStopAgent().GetAgentId() != lead.agent || command.GetStopAgent().GetStartId() != lead.start {
		t.Fatal("The queued stop command does not carry the exact failed start.")
	}
}

func testSettlementTerminalPrecedence(t *testing.T, f *leadReportsFixture, ownerStop bool) {
	t.Helper()
	peer, serverKey := f.signedMachine(t)
	machine, run := peer.ID, peer.RunID
	lead := f.lead(t, machine, "starting", true)
	wire, state := f.reportWire(t, serverKey, nil, f.service.SettleCommand)
	requireRecordsWrite(t, state.RegisterPart(link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportAgentEnded: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return f.service.ApplyAgentEnded(ctx, tx, machineID, event.GetAgentEnded())
			},
			link.ReportAgentStartFailed: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return f.service.ApplyAgentStartFailed(ctx, tx, machineID, event.GetAgentStartFailed())
			},
		},
	}), "The scripted Link could not register the terminal report callbacks.")
	stream := connectLeadReportPeer(t, peer, wire, 0)
	streamID := f.streamID(t, machine)
	result := agentSettlement(t, lead, link.CommandStartAgent, link.OutcomeFailed, 0)
	stageSettlementResult(t, f, state, streamID, result, 1)
	f.requireLead(t, lead, "starting", "", 0, "", false, true, 1)
	wantState, wantReason, beforeStart := "failed", "signed_out", true
	note := webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED
	event := &linkv1.Event{Number: 1, Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
		AgentId: lead.agent, StartId: lead.start, RunId: run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
	}}}
	if ownerStop {
		f.intent(t, lead, false, true)
		wantState, wantReason, beforeStart = "stopped", "", false
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
		event.Report = &linkv1.Event_AgentEnded{AgentEnded: lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)}
	}
	if ownerStop {
		testSettlementReleaseRollback(t, f, lead, state, streamID, event)
	}
	releases := f.projects.releaseCalls.Load()
	sendLeadReportEvent(t, stream, event)
	requireLeadReportAck(t, stream, 1)
	f.requireMark(t, machine, 1)
	requireSettlementEvent(t, state, machine, streamID, event, false)
	f.requireLead(t, lead, wantState, "", 0, wantReason, beforeStart, false, 2)
	f.requireNote(t, lead, 2, 1, 2, note)
	f.requireCheckout(t, lead, false, nil)
	requireSettlementIntent(t, f, lead, false)
	requireSettlementLedger(t, f, result)
	if f.projects.releaseCalls.Load() != releases+1 {
		t.Error("The report and covered failure did not produce exactly one Projects release.")
	}
}

func testSettlementReleaseRollback(t *testing.T, f *leadReportsFixture, lead reportLead, state *link.State, streamID string, event *linkv1.Event) {
	t.Helper()
	before := f.snapshot(t, lead)
	releases := f.projects.releaseCalls.Load()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE FUNCTION fixture_reject_settlement_feed() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'The fixture refused publication after the release.';
END;
$$;
CREATE TRIGGER fixture_reject_settlement_feed BEFORE INSERT ON feed
FOR EACH ROW EXECUTE FUNCTION fixture_reject_settlement_feed()`)
		return err
	})
	result, err := state.ApplyEvent(t.Context(), lead.machine, streamID, event)
	if err == nil || result.Applied || result.Mark != 0 || f.projects.releaseCalls.Load() != releases+1 {
		t.Error("The write did not reach Projects release and then roll back publication.")
	}
	f.requireMark(t, lead.machine, 0)
	f.requireSnapshot(t, lead, before)
	f.requireCheckout(t, lead, true, nil)
	requireSettlementIntent(t, f, lead, true)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT outcome IS NULL AND staged_outcome = 'failed' AND staged_event_number = 1
FROM link_commands WHERE id = $1`, lead.start) {
		t.Error("The aborted release changed the staged ledger outcome.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "DROP TRIGGER fixture_reject_settlement_feed ON feed")
		return err
	})
}

func newSettlementFixture(t *testing.T) *leadReportsFixture {
	t.Helper()
	f := newLeadReportsFixture(t)
	f.service.commands = &stopPresenceDouble{State: link.NewState(f.db, f.registry, link.NewHub())}
	return f
}

// The server refuses to send the start of a renewal once another secret replaced the one that it was
// to receive. The start ends as the renewal's own stop and not as a failure of the agent (issue 2577).
func TestSettlementOfAnOvertakenRenewal(t *testing.T) {
	t.Parallel()
	f := newSettlementFixture(t)
	machine := f.machine(t)
	for _, test := range []struct {
		what, set string
		stops     bool
	}{
		{"a renewal on a saved conversation", "sign_in_id='01a2a920-7e6c-7380-b801-cc164ed8bf29', sign_in_revision=1, sign_in_renewal='waiting', start_without_turn=true, session_id='session'", true},
		{"a start with the current secret", "start_without_turn=true, session_id='session'", false},
		{"a start with a message", "sign_in_id='01a2a920-7e6c-7380-b801-cc164ed8bf29', sign_in_revision=1, sign_in_renewal='waiting', session_id='session'", false},
		{"a first start", "sign_in_id='01a2a920-7e6c-7380-b801-cc164ed8bf29', sign_in_revision=1, sign_in_renewal='waiting', start_without_turn=true", false},
	} {
		t.Run(test.what, func(t *testing.T) {
			// Serial. The cases share the agent fixture and its state.
			lead := f.lead(t, machine, "starting", true)
			storetest.Exec(t, f.observer, "UPDATE agents SET "+test.set+" WHERE id=$1", lead.agent)
			settleAgentDouble(t, f, agentSettlement(t, lead, link.CommandStartAgent, link.OutcomeFailed, 0))
			got := storetest.Scalar[string](t, f.observer, `
SELECT a.state || ' ' || coalesce(a.sign_in_renewal, 'none') || ' ' || coalesce(i.owner_requested_by, 'none')
FROM agents a JOIN agent_stop_intents i ON i.agent_id = a.id AND i.start_id = a.start_id WHERE a.id=$1`, lead.agent)
			if want := "starting stopping " + stopOwnerSignInRenewal; (got == want) != test.stops {
				t.Fatalf("The refused start left %q; a renewal is %t.", got, test.stops)
			}
		})
	}
}

func agentSettlement(t *testing.T, lead reportLead, kind link.CommandKind, outcome link.SettlementOutcome, turn uint64) link.Settlement {
	t.Helper()
	command := &linkv1.Command{Id: recordsID(t), Attempt: 1}
	switch kind {
	case link.CommandStartAgent:
		command.Id = lead.start
		command.Action = &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
			AgentId: lead.agent, Harness: "claude", ResolvedPath: "/checkout/" + lead.folder, Goal: initialRecordsGoal,
			PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		}}
	case link.CommandPrompt:
		command.Action = &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
			AgentId: lead.agent, StartId: lead.start, Turn: turn, Text: "Scripted follow-up",
		}}
	case link.CommandCancelTurn:
		command.Action = &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
			AgentId: lead.agent, StartId: lead.start, Turn: turn,
		}}
	case link.CommandStopAgent:
		command.Action = &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: lead.agent, StartId: lead.start}}
	case link.CommandDescribeHarness:
		command.Action = &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{Harness: "claude"}}
	default:
		t.Fatal("The settlement fixture received an unknown action.")
	}
	return link.Settlement{MachineID: lead.machine, Command: command, Outcome: outcome}
}

// settleAgentDouble supplies a machine-locked Link callback without the Link outbox.
func settleAgentDouble(t *testing.T, f *leadReportsFixture, settlement link.Settlement) {
	t.Helper()
	f.apply(t, settlement.MachineID, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleCommand(ctx, tx, settlement)
	})
}

func requireSettlementIntent(t *testing.T, f *leadReportsFixture, lead reportLead, want bool) {
	t.Helper()
	got := storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3)
`, lead.machine, lead.agent, lead.start)
	if got != want {
		t.Errorf("Expected exact cleanup intent presence %t.", want)
	}
}

func releaseSettlementLead(t *testing.T, f *leadReportsFixture, lead reportLead, run string) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
}

func settlementLaterTurnDouble(t *testing.T, f *leadReportsFixture, lead reportLead, run string, turn int64) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
SELECT $1, n, n, transaction_timestamp(), n, 'user', 'Scripted follow-up'
FROM generate_series(2::bigint, $2::bigint) AS n`, lead.agent, turn); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
UPDATE agents SET state = 'working', active_turn = $2, last_turn = $2, last_item_number = $2,
    thread_revision = $2, state_thread_revision = $2, run_id = $3
WHERE id = $1`, lead.agent, turn, run)
		return err
	})
}

func requireSettlementNotes(t *testing.T, f *leadReportsFixture, lead reportLead, turn, barrier int64, notes ...webv1.ThreadNoteKind) {
	t.Helper()
	got := storetest.Rows[webv1.ThreadNoteKind](t, f.observer, `
SELECT note_kind FROM thread_items WHERE agent_id = $1 AND kind = 'note' ORDER BY number`, lead.agent)
	if !slices.Equal(got, notes) {
		t.Errorf("The ordered notes are %v, want %v.", got, notes)
	}
	for i, note := range notes {
		number := barrier + int64(i) + 1
		f.requireNote(t, lead, number, turn, number, note)
	}
	revision := barrier + int64(len(notes))
	if !storetest.Scalar[bool](t, f.observer, `
SELECT state = 'working' AND active_turn = $2 AND holds_folder AND run_id = $3
    AND failure_reason IS NULL AND NOT failure_before_start
    AND state_thread_revision = $4 AND thread_revision = $5 AND last_item_number = $5
FROM agents WHERE id = $1`, lead.agent, turn, lead.run, barrier, revision) {
		t.Error("The notes did not preserve the active lead or advance the thread revisions.")
	}
}

func settlementLink(t *testing.T, f *leadReportsFixture, machine, run string, hooks link.PartHooks) (*link.State, string) {
	t.Helper()
	state := link.NewState(f.db, f.registry, link.NewHub())
	streamID := recordsID(t)
	_, err := state.BecomeCurrent(t.Context(), machine, streamID, "127.0.0.1", link.RunAnnouncement{ID: run, FirstEventNumber: 1})
	requireRecordsWrite(t, err, "Link could not admit the scripted stream.")
	requireRecordsWrite(t, state.RegisterPart(hooks), "Link could not register the settlement fixture hooks.")
	return state, streamID
}

func stageSettlementResult(t *testing.T, f *leadReportsFixture, state *link.State, streamID string, settlement link.Settlement, mark uint64) {
	t.Helper()
	var kind link.CommandKind
	switch settlement.Command.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		kind = link.CommandStartAgent
	case *linkv1.Command_CancelTurn:
		kind = link.CommandCancelTurn
	default:
		t.Fatal("The staged fixture received an unsupported action.")
	}
	payload, err := proto.Marshal(settlement.Command)
	if err != nil {
		t.Fatal("The scripted command could not be encoded.")
	}
	f.apply(t, settlement.MachineID, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, sent_stream_id, handoff_started, dispatched)
VALUES ($1, $2, $3, $4, transaction_timestamp(), transaction_timestamp() + interval '2 minutes', $5, true, true)
`, settlement.Command.GetId(), settlement.MachineID, kind, payload, streamID)
		return err
	})
	requireRecordsWrite(t, state.AcceptResult(t.Context(), settlement.MachineID, streamID, &linkv1.CommandResult{
		CommandId: settlement.Command.GetId(), Attempt: 1, LastEventNumber: mark,
		Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED,
	}), "Link could not stage the scripted result.")
}

func requireSettlementLedger(t *testing.T, f *leadReportsFixture, settlement link.Settlement) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT outcome = $3 AND staged_outcome IS NULL AND staged_event_number IS NULL AND finished_at IS NOT NULL AND payload IS NULL
FROM link_commands WHERE machine_id = $1 AND id = $2`, settlement.MachineID, settlement.Command.GetId(), settlement.Outcome) {
		t.Error("The ledger did not preserve the original terminal outcome.")
	}
}

func requireSettlementEvent(t *testing.T, state *link.State, machine, streamID string, event *linkv1.Event, applied bool) {
	t.Helper()
	result, err := state.ApplyEvent(t.Context(), machine, streamID, event)
	requireRecordsWrite(t, err, "The watermark write could not commit.")
	if result.Mark != event.GetNumber() || result.Applied != applied {
		t.Errorf("The watermark returned mark %d and applied %t. Want mark %d and applied %t.",
			result.Mark, result.Applied, event.GetNumber(), applied)
	}
}

func TestAgentWatermarkFanout(t *testing.T) {
	t.Parallel()
	for _, scenario := range []string{"SameRun", "PromotedRun"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			f := newSettlementFixture(t)
			machine := f.machine(t)
			oldRun := recordsID(t)
			state, streamID := settlementLink(t, f, machine, oldRun, link.PartHooks{
				CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
					link.CommandCancelTurn: f.service.SettleCommand,
				},
				RunChanged: f.service.RunChanged,
			})
			f.service.commands = &stopPresenceDouble{State: state}
			activeRun := oldRun
			promote := scenario == "PromotedRun"
			if promote {
				activeRun, streamID = recordsID(t), recordsID(t)
				_, err := state.BecomeCurrent(t.Context(), machine, streamID, "127.0.0.1", link.RunAnnouncement{
					ID: activeRun, FirstEventNumber: 2, LastEventNumber: 1,
				})
				requireRecordsWrite(t, err, "Link could not admit the replacement at the replay boundary.")
			}

			var leads []reportLead
			var staged []link.Settlement
			for i := range 64 {
				lead := f.lead(t, machine, "working", true)
				lead.run = activeRun
				if promote && i == 0 {
					lead.run = oldRun
				}
				active := fanoutActiveTurn(i)
				settlementLaterTurnDouble(t, f, lead, lead.run, active)
				leads = append(leads, lead)
				for turn := int64(1); turn <= active; turn++ {
					staged = append(staged, agentSettlement(t, lead, link.CommandCancelTurn, link.OutcomeFailed, uint64(turn)))
				}
			}
			// These two commands repeat one already targeted active turn at the same watermark.
			for range 2 {
				staged = append(staged, agentSettlement(t, leads[0], link.CommandCancelTurn, link.OutcomeFailed, 5))
			}
			for _, result := range staged {
				stageSettlementResult(t, f, state, streamID, result, 1)
			}
			if got := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1
    AND outcome IS NULL AND staged_outcome = 'failed' AND staged_event_number = 1`, machine); got != len(staged) {
				t.Fatalf("Link staged %d results, want %d.", got, len(staged))
			}
			f.requireMark(t, machine, 0)
			head := recordsFeedHead(t, f.observer)
			event := leads[0].reportCarrier(1)
			requireSettlementEvent(t, state, machine, streamID, event, true)
			f.requireMark(t, machine, 1)
			if !storetest.Scalar[bool](t, f.observer, "SELECT ready_run_id = $2 FROM link_machines WHERE machine_id = $1", machine, activeRun) {
				t.Error("The applying write did not leave the expected run ready.")
			}
			replayHead := recordsFeedHead(t, f.observer)
			requireSettlementEvent(t, state, machine, streamID, event, false)
			if recordsFeedHead(t, f.observer) != replayHead {
				t.Error("Replaying the committed watermark published another change.")
			}
			if got := storetest.Scalar[int](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1
    AND outcome = 'failed' AND finished_at IS NOT NULL AND payload IS NULL
    AND staged_outcome IS NULL AND staged_event_number IS NULL`, machine); got != len(staged) {
				t.Errorf("The one mark settled %d original results, want %d.", got, len(staged))
			}

			ordinary := webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLATION_NOT_DELIVERED
			// The promotion fails no lead, also not the lead of the older run. The inventory of
			// the new run decides on it.
			for i, lead := range leads {
				turn := fanoutActiveTurn(i)
				requireSettlementNotes(t, f, lead, turn, turn, ordinary)
				requireSettlementIntent(t, f, lead, false)
			}
			if promote && !storetest.Scalar[bool](t, f.observer,
				"SELECT state = 'working' AND run_id = $2 FROM agents WHERE id = $1", leads[0].agent, oldRun) {
				t.Error("The promotion changed the lead of the older run.")
			}
			f.requireAgentReferences(t, head, "agent_thread//!refresh")
			requireSettlementFeedBound(t, f, head)
		})
	}
}

func fanoutActiveTurn(index int) int64 {
	if index == 0 {
		return 5
	}
	return 4
}

func requireSettlementFeedBound(t *testing.T, f *leadReportsFixture, head int64) {
	t.Helper()
	if count := storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM feed WHERE position > $1", head); count > 7 {
		t.Errorf("The applying write published %d references, above the seven-reference bound.", count)
	}
}
