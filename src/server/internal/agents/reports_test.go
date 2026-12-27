package agents

import (
	"context"
	"crypto/ed25519"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link/machinetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

func TestLeadReportLifecycle(t *testing.T) {
	t.Parallel()
	t.Run("StartAndImmediateFinish", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		machine := f.machine(t)
		lead := f.lead(t, machine, "starting", true)
		report := lead.started(recordsID(t))
		report.CheckedOutBranch = proto.String("work")
		report.ModelId = proto.String("reported-model")
		report.EffortId = proto.String("reported-effort")
		report.ModeId = proto.String("auto")

		other := f.machine(t)
		f.unchangedOn(t, other, lead, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, other, report)
		})
		f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
			wrong := proto.CloneOf(report)
			wrong.StartId = recordsID(t)
			return f.service.ApplyAgentStarted(ctx, tx, machine, wrong)
		})

		// The keeper of an earlier start read these back from its terminal.
		storetest.Exec(t, f.observer, "UPDATE agents SET observed_model_id = 'read-model', observed_effort_id = 'read-effort' WHERE id = $1", lead.agent)
		before := recordsFeedHead(t, f.observer)
		var lower, upper time.Time
		f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
			if err := tx.QueryRow(ctx, "SELECT transaction_timestamp()").Scan(&lower); err != nil {
				return err
			}
			if err := f.service.ApplyAgentStarted(ctx, tx, machine, report); err != nil {
				return err
			}
			return tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&upper)
		})
		f.requireLead(t, lead, "working", report.RunId, 1, "", false, true, 1)
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agents WHERE id = $1 AND started_at BETWEEN $2 AND $3
    AND session_id = $4 AND model_id = $5 AND effort_id = $6 AND mode_id = $7
    AND observed_model_id IS NULL AND observed_effort_id IS NULL
    AND last_output_at IS NULL)`, lead.agent, lower, upper, report.SessionId, *report.ModelId, *report.EffortId, *report.ModeId) {
			t.Error("The start did not save the server timestamp, session and reported choices, or it kept the choices read from an earlier terminal.")
		}
		f.requireBranch(t, lead, report.CheckedOutBranch)
		f.requireAgentReferences(t, before, "agents//"+lead.agent)

		f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
			repeat := proto.CloneOf(report)
			repeat.CheckedOutBranch = proto.String("duplicate")
			repeat.SessionId = "different-scripted-session"
			return f.service.ApplyAgentStarted(ctx, tx, machine, repeat)
		})

		f.turnEnd(t, lead, report.RunId, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
		f.requireLead(t, lead, "idle", report.RunId, 0, "", false, true, 1)
		f.requireGoal(t, lead)
	})

	t.Run("AbsentStartChoices", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		lead := f.lead(t, f.machine(t), "starting", true)
		report := lead.started(recordsID(t))
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, lead.machine, report)
		})
		f.requireLead(t, lead, "working", report.RunId, 1, "", false, true, 1)
		f.requireBranch(t, lead, nil)
		if f.projects.branchCalls.Load() != 1 {
			t.Error("The start did not call Projects with the absent branch.")
		}
	})

	for _, tc := range []struct {
		name    string
		outcome linkv1.TurnOutcome
		note    webv1.ThreadNoteKind
	}{
		{"Cancelled", linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED},
		{"Refused", linkv1.TurnOutcome_TURN_OUTCOME_REFUSED, webv1.ThreadNoteKind_THREAD_NOTE_KIND_REFUSED},
		{"NoUsageLeft", linkv1.TurnOutcome_TURN_OUTCOME_NO_USAGE_LEFT, webv1.ThreadNoteKind_THREAD_NOTE_KIND_NO_USAGE_LEFT},
		{"SignedOut", linkv1.TurnOutcome_TURN_OUTCOME_SIGNED_OUT, webv1.ThreadNoteKind_THREAD_NOTE_KIND_SIGNED_OUT},
		{"Failed", linkv1.TurnOutcome_TURN_OUTCOME_FAILED, webv1.ThreadNoteKind_THREAD_NOTE_KIND_TURN_FAILED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLeadReportsFixture(t)
			lead := f.lead(t, f.machine(t), "working", true)
			intent := f.intent(t, lead, false, true)
			before := recordsFeedHead(t, f.observer)
			f.turnEnd(t, lead, lead.run, 1, tc.outcome)
			f.requireLead(t, lead, "idle", lead.run, 0, "", false, true, 2)
			f.requireGoal(t, lead)
			f.requireNote(t, lead, 2, 1, 2, tc.note)
			f.requireIntent(t, intent, true)
			f.requireAgentReferences(t, before, "agents//"+lead.agent, "agent_thread/"+lead.agent+"/2/2")
		})
	}

	t.Run("StaleReportsAfterNewTurn", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		lead := f.lead(t, f.machine(t), "working", true)
		other := f.machine(t)
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			if err := insertUserItem(ctx, tx, lead.agent, 2, 2, "The next scripted message.", nil); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `
UPDATE agents SET active_turn = 2, last_turn = 2, last_item_number = 2,
    thread_revision = 2, state_thread_revision = 2 WHERE id = $1`, lead.agent)
			return err
		})
		intent := f.installIntentCommand(t, f.intent(t, lead, false, true))
		for _, tc := range []struct {
			machine, agent, start, run string
			turn                       uint64
		}{
			{lead.machine, lead.agent, lead.start, lead.run, 1},
			{lead.machine, lead.agent, lead.start, recordsID(t), 2},
			{lead.machine, lead.agent, recordsID(t), lead.run, 2},
			{lead.machine, recordsID(t), lead.start, lead.run, 2},
			{other, lead.agent, lead.start, lead.run, 2},
		} {
			f.unchangedOn(t, tc.machine, lead, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyTurnEnded(ctx, tx, tc.machine, &linkv1.TurnEnded{
					AgentId: tc.agent, StartId: tc.start, RunId: tc.run, Turn: tc.turn,
					Outcome: linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED,
				})
			})
		}
		f.requireIntent(t, intent, true)
		f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_CANCELLED)
		f.requireLead(t, lead, "idle", lead.run, 0, "", false, true, 3)
		f.requireNote(t, lead, 3, 2, 3, webv1.ThreadNoteKind_THREAD_NOTE_KIND_CANCELLED)
	})

	t.Run("LateStartAfterTimeout", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		lead := f.lead(t, f.machine(t), "starting", true)
		f.timeoutStarting(t, lead)
		intent := f.intent(t, lead, false, false)
		start := lead.started(recordsID(t))
		start.CheckedOutBranch = proto.String("late")
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStarted(ctx, tx, lead.machine, start)
		})
		f.requireLead(t, lead, "failed", start.RunId, 0, "start_timed_out", true, true, 2)
		f.requireBranch(t, lead, nil)
		f.requireIntent(t, intent, true)
		f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
		f.requireGoal(t, lead)
		if f.projects.branchCalls.Load() != 0 {
			t.Error("A historical start visited the branch callback.")
		}
		for _, run := range []string{start.RunId, recordsID(t)} {
			f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
				repeat := lead.started(run)
				repeat.CheckedOutBranch = proto.String("conflict")
				return f.service.ApplyAgentStarted(ctx, tx, lead.machine, repeat)
			})
		}
	})
}

func TestLeadReleaseTransaction(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, state, wantState, wantReason string
		reason                             linkv1.AgentReportReason
		startFailed, owner, beforeStart    bool
		note                               webv1.ThreadNoteKind
	}{
		{"PreStartRefusal", "starting", "failed", "choice_refused", linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED, true, false, true, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED},
		{"OwnerStopBeforeSpawn", "starting", "stopped", "", linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED, false, true, false, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED},
		{"SameRunEnd", "working", "failed", "process_ended", linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED, false, false, false, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED},
		{"UnrequestedStop", "working", "failed", "process_ended", linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED, false, false, false, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED},
		{"CancelIgnored", "working", "failed", "cancel_ignored", linkv1.AgentReportReason_AGENT_REPORT_REASON_CANCEL_IGNORED, false, false, false, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED},
		{"RestartedEnd", "working", "failed", "runner_restarted", linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED, false, false, false, webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_RESTARTED},
		{"OwnerStopWhileIdle", "idle", "stopped", "", linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED, false, true, false, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLeadReportsFixture(t)
			lead := f.lead(t, f.machine(t), tc.state, true)
			intent := f.intent(t, lead, false, tc.owner)
			run := lead.run
			if run == "" {
				run = recordsID(t)
			}
			firstCommit := proto.String(strings.Repeat("a", 40))
			apply := func(ctx context.Context, tx *store.Tx) error {
				if tc.startFailed {
					report := &linkv1.AgentStartFailed{AgentId: lead.agent, StartId: lead.start, RunId: run, Reason: tc.reason, FirstCommit: firstCommit}
					return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, report)
				}
				report := lead.ended(run, tc.reason)
				report.FirstCommit = firstCommit
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine, report)
			}
			if got := f.count(t, lead.machine); got != 1 {
				t.Fatal("The fixture did not begin with one occupied slot.")
			}
			f.apply(t, lead.machine, apply)
			f.requireLead(t, lead, tc.wantState, lead.run, 0, tc.wantReason, tc.beforeStart, false, 2)
			f.requireNote(t, lead, 2, 1, 2, tc.note)
			f.requireIntent(t, intent, false)
			f.requireCheckout(t, lead, false, firstCommit)
			if got := f.count(t, lead.machine); got != 0 {
				t.Error("The exact cleanup did not return the occupied slot.")
			}
			f.unchanged(t, lead, apply)
		})
	}

	t.Run("WrongTupleAndInvalidEvidence", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		lead := f.lead(t, f.machine(t), "working", true)
		other := f.machine(t)
		f.intent(t, lead, false, true)
		end := lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
		f.unchangedOn(t, other, lead, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, other, end)
		})
		for _, change := range []func(*linkv1.AgentEnded){
			func(r *linkv1.AgentEnded) { r.StartId = recordsID(t) },
			func(r *linkv1.AgentEnded) { r.AgentId = recordsID(t) },
			func(r *linkv1.AgentEnded) { r.Reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED },
			func(r *linkv1.AgentEnded) { r.FirstCommit = proto.String(strings.Repeat("a", 129)) },
			func(r *linkv1.AgentEnded) { r.FirstCommit = proto.String("") },
		} {
			report := proto.CloneOf(end)
			change(report)
			f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine, report)
			})
		}
		f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
				AgentId: lead.agent, StartId: lead.start, RunId: lead.run,
				Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED,
			})
		})
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(context.WithValue(ctx, reportContextWitness{}, true), tx, lead.machine, end)
		})
		f.requireLead(t, lead, "stopped", lead.run, 0, "", false, false, 2)
		if !f.projects.releaseContext.Load() {
			t.Error("The report dropped its hook context before calling Projects release.")
		}
	})

	t.Run("FirstCommitConflictPreservesSavedIdentity", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		lead := f.lead(t, f.machine(t), "working", true)
		firstCommit := strings.Repeat("a", 40)
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			// The saved identity is the set of root commits (issue 2033).
			if _, err := tx.Exec(ctx, "UPDATE repository_folders SET first_commit = $2, root_commits = ARRAY[$2] WHERE id = $1", lead.folder, firstCommit); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "UPDATE repositories SET first_commit = $2, root_commits = ARRAY[$2] WHERE id = $1", lead.repository, firstCommit)
			return err
		})
		end := lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED)
		end.FirstCommit = proto.String(strings.Repeat("b", 40))
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentEnded(ctx, tx, lead.machine, end)
		})
		f.requireCheckout(t, lead, false, &firstCommit)
		f.requireLead(t, lead, "failed", lead.run, 0, "process_ended", false, false, 2)
	})

	t.Run("ExactStopIntentLookup", testLeadExactStopIntentLookup)
	t.Run("FinalStartFailureOnlyReleases", testLeadFinalStartFailureOnlyReleases)
	t.Run("ReplayedInterveningRunRollsBackAndKeepsProducer", testLeadReplayedCleanup)
	t.Run("StartupStopBeforeInterruptedSettlement", testLeadStartupStopWatermark)
	t.Run("ReplayAfterRunPromotionKeepsProducer", func(t *testing.T) {
		t.Parallel()
		testLeadCleanupReplay(t, true)
	})
	t.Run("OwnerStopOnLaterTurn", testLeadStopOnLaterTurn)
}

func testLeadStopOnLaterTurn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		idle bool
	}{
		{"Active", false},
		{"Idle", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLeadReportsFixture(t)
			lead := f.lead(t, f.machine(t), "working", true)
			f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				if err := insertUserItem(ctx, tx, lead.agent, 2, 2, "The next scripted message.", nil); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `
UPDATE agents SET state = 'working', active_turn = 2, last_turn = 2, last_item_number = 2,
    thread_revision = 2, state_thread_revision = 2 WHERE id = $1`, lead.agent)
				return err
			})
			if tc.idle {
				f.turnEnd(t, lead, lead.run, 2, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
				f.requireLead(t, lead, "idle", lead.run, 0, "", false, true, 2)
			} else {
				f.requireLead(t, lead, "working", lead.run, 2, "", false, true, 2)
			}
			intent := f.intent(t, lead, false, true)
			const earlierItems = `
SELECT jsonb_agg(to_jsonb(i) ORDER BY number)::text
FROM thread_items i WHERE agent_id = $1 AND number <= 2`
			before := storetest.Scalar[string](t, f.observer, earlierItems, lead.agent)

			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine,
					lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			f.requireLead(t, lead, "stopped", lead.run, 0, "", false, false, 3)
			wantNote := webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
			if !tc.idle {
				wantNote = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN
			}
			f.requireNote(t, lead, 3, 2, 3, wantNote)
			if storetest.Scalar[string](t, f.observer, earlierItems, lead.agent) != before {
				t.Error("The attributed stop changed an earlier thread item.")
			}
			f.requireCheckout(t, lead, false, nil)
			f.requireIntent(t, intent, false)
		})
	}
}

func testLeadExactStopIntentLookup(t *testing.T) {
	t.Parallel()
	for _, dimension := range []string{"SameAgent", "SameStart", "CrossMachine"} {
		t.Run(dimension, func(t *testing.T) {
			t.Parallel()
			f := newLeadReportsFixture(t)
			lead := f.lead(t, f.machine(t), "working", true)
			neighbor := lead
			switch dimension {
			case "SameAgent":
				neighbor.start = recordsID(t)
			case "SameStart":
				neighbor.agent = recordsID(t)
			case "CrossMachine":
				neighbor.machine = f.machine(t)
			}
			// A lookup missing any tuple field can see this owner's unknown intent.
			intent := f.installIntentCommand(t, f.intent(t, neighbor, true, true))
			report := lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine, report)
			})
			f.requireLead(t, lead, "failed", lead.run, 0, "process_ended", false, false, 2)
			f.requireIntent(t, intent, true)
			f.requireCheckout(t, lead, false, nil)
		})
	}

	for _, kind := range []string{"AgentEnded", "AgentStartFailed"} {
		t.Run("Unknown"+kind, func(t *testing.T) {
			t.Parallel()
			f := newLeadReportsFixture(t)
			lead := f.lead(t, f.machine(t), "working", true)
			known := f.installIntentCommand(t, f.intent(t, lead, false, true))
			unknown := lead
			unknown.start = recordsID(t)
			intent := f.installIntentCommand(t, f.intent(t, unknown, true, false))
			f.unchanged(t, lead, func(ctx context.Context, tx *store.Tx) error {
				if kind == "AgentEnded" {
					return f.service.ApplyAgentEnded(ctx, tx, lead.machine, unknown.ended(recordsID(t), linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
				}
				return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
					AgentId: unknown.agent, StartId: unknown.start, RunId: recordsID(t),
					Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED,
				})
			})
			f.requireIntent(t, intent, false)
			f.requireIntent(t, known, true)
			f.requireCheckout(t, lead, true, nil)
		})
	}

	t.Run("UnknownAlreadyReleasedPair", func(t *testing.T) {
		t.Parallel()
		f := newLeadReportsFixture(t)
		lead := f.lead(t, f.machine(t), "failed", false)
		intent := f.intent(t, lead, true, false)
		before := f.snapshot(t, lead)
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
				AgentId: lead.agent, StartId: lead.start, RunId: recordsID(t),
				Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED,
			})
		})
		f.requireIntent(t, intent, false)
		f.requireLead(t, lead, "failed", lead.run, 0, "other", false, false, 1)
		f.requireCheckout(t, lead, false, nil)
		// From sprint 6 the end of an unknown start's cleanup may open the machine's start gate, which
		// the agents watch shows as can_resume, so the lead is saved on the watch. Nothing else changes.
		if f.projects.releaseCalls.Load() != 0 || before.rows != f.snapshot(t, lead).rows {
			t.Error("Closing an unknown intent visited Projects or changed stored records.")
		}
	})
}

func testLeadFinalStartFailureOnlyReleases(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	lead := f.lead(t, f.machine(t), "starting", true)
	f.timeoutStarting(t, lead)
	intent := f.intent(t, lead, false, true)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
			AgentId: lead.agent, StartId: lead.start, RunId: recordsID(t),
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
		})
	})
	f.requireLead(t, lead, "failed", "", 0, "start_timed_out", true, false, 2)
	f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED)
	f.requireIntent(t, intent, false)
	f.requireCheckout(t, lead, false, nil)
}

func testLeadReplayedCleanup(t *testing.T) {
	t.Parallel()
	testLeadCleanupReplay(t, false)
}

func testLeadCleanupReplay(t *testing.T, promote bool) {
	f := newLeadReportsFixture(t)
	peer, serverKey := f.signedMachine(t)
	lead := f.lead(t, peer.ID, "starting", true)
	initialRun, cleanupRun, replayRun := peer.RunID, recordsID(t), recordsID(t)
	cleanup := lead.ended(cleanupRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED)
	cleanup.FirstCommit = proto.String(strings.Repeat("c", 40))
	start := lead.started(initialRun)
	start.CheckedOutBranch = proto.String("first-run")
	wire, state := f.reportWire(t, serverKey, func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
		switch event.GetNumber() {
		case 1:
			return f.service.ApplyAgentStarted(ctx, tx, machineID, start)
		case 2:
			return f.service.ApplyAgentEnded(ctx, tx, machineID, cleanup)
		}
		return nil
	}, nil)
	if promote {
		requireRecordsWrite(t, state.RegisterPart(link.PartHooks{RunChanged: f.service.RunChanged}),
			"The fixture could not register the Agents run-change callback.")
	}

	original := connectLeadReportPeer(t, peer, wire, 0)
	sendLeadReportEvent(t, original, lead.reportCarrier(1))
	requireLeadReportAck(t, original, 1)
	f.requireLead(t, lead, "working", initialRun, 1, "", false, true, 1)
	f.requireBranch(t, lead, start.CheckedOutBranch)

	var intent reportIntent
	if promote {
		intent = f.intent(t, lead, false, false)
	}
	peer.RunID, peer.FirstEventNumber = cleanupRun, 2
	peer.AcknowledgedEventNumber, peer.LastEventNumber = 1, 1
	connectLeadReportPeer(t, peer, wire, 1)
	staleStream := f.streamID(t, peer.ID)
	if promote {
		// The promotion fails nothing. The retained cleanup report decides the lead's end.
		f.requireLead(t, lead, "working", initialRun, 1, "", false, true, 1)
		f.requireCheckout(t, lead, true, nil)
	}

	// The scripted peer retains report 2 from the intervening run and replays it before run 3's boundary.
	peer.RunID, peer.FirstEventNumber, peer.LastEventNumber = replayRun, 3, 2
	replacement := connectLeadReportPeer(t, peer, wire, 1)
	if !promote {
		intent = f.intent(t, lead, false, false)
	}
	intent = f.installIntentCommand(t, intent)
	before := f.snapshot(t, lead)
	if _, err := state.ApplyEvent(t.Context(), peer.ID, staleStream, lead.reportCarrier(2)); !errors.Is(err, link.ErrNotCurrent) {
		t.Fatal("The replaced stream could still apply the retained cleanup.")
	}
	f.requireSnapshot(t, lead, before)
	f.requireMark(t, peer.ID, 1)

	f.projects.failRelease.Store(true)
	sendLeadReportEvent(t, replacement, lead.reportCarrier(2))
	if reply, err := replacement.Receive(); connect.CodeOf(err) != connect.CodeUnavailable || reply.GetEventAck() != nil {
		t.Fatal("The release fault did not abort the signed stream without an acknowledgement.")
	}
	if f.projects.failRelease.Load() {
		t.Fatal("The signed report did not reach the Projects release fault.")
	}
	f.requireSnapshot(t, lead, before)
	f.requireCheckout(t, lead, true, nil)
	f.requireIntent(t, intent, true)
	f.requireMark(t, peer.ID, 1)

	reconnected := connectLeadReportPeer(t, peer, wire, 1)
	sendLeadReportEvent(t, reconnected, lead.reportCarrier(2))
	requireLeadReportAck(t, reconnected, 2)
	f.requireMark(t, peer.ID, 2)
	if !storetest.Scalar[bool](t, f.observer, "SELECT ready_run_id = $2 FROM link_machines WHERE machine_id = $1", peer.ID, replayRun) {
		t.Error("Link did not promote run 3 after committing its retained prefix.")
	}
	f.requireLead(t, lead, "failed", initialRun, 0, "runner_restarted", false, false, 2)
	f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_RESTARTED)
	if promote && storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM thread_items WHERE agent_id = $1 AND kind = 'note' AND note_kind = $2`,
		lead.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_RUNNER_RESTARTED) != 1 {
		t.Error("The thread did not keep exactly one restart note after the release.")
	}
	f.requireBranch(t, lead, start.CheckedOutBranch)
	f.requireCheckout(t, lead, false, cleanup.FirstCommit)
	f.requireIntent(t, intent, false)

	after := f.snapshot(t, lead)
	sendLeadReportEvent(t, reconnected, lead.reportCarrier(2))
	requireLeadReportAck(t, reconnected, 2)
	f.requireSnapshot(t, lead, after)
	if f.projects.releaseCalls.Load() != 2 {
		t.Error("The release callback did not run exactly once per applying attempt.")
	}
}

// A folder shared by a long-running import can have more finished agents
// than the change feed allows in one write. The stop and the next event
// must both commit, including the board's references in the same write.
func TestStopWithLargeAgentHistory(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	peer, key := f.signedMachine(t)
	lead := f.lead(t, peer.ID, "idle", true)
	intent := f.intent(t, lead, false, true)
	f.apply(t, peer.ID, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents (id,project_id,machine_id,name,harness,permission_level,state,last_turn,holds_folder,
 last_item_number, thread_revision,state_thread_revision,role,started_by_agent_id,task)
 SELECT gen_random_uuid()::text,$1,$2,'Builder '||n,'claude',1,'stopped',1,false,1,1,1,'builder',$3,'Finished task'
 FROM generate_series(1,$4::int) AS n`, lead.project, peer.ID, lead.agent, store.MaxWriteChanges+1)
		return err
	})
	wire, _ := f.reportWire(t, key, func(ctx context.Context, tx *store.Tx, machine string, event *linkv1.Event) error {
		if event.Number == 1 {
			if err := f.service.ApplyAgentEnded(ctx, tx, machine, lead.ended(lead.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)); err != nil {
				return err
			}
			return tx.Record(store.ChangeRef{Topic: "tasks", Scope: lead.project, Key: lead.agent, Change: store.Saved})
		}
		if err := recordMachineFinalLeads(ctx, tx, machine); err != nil {
			return err
		}
		return recordResumableLeads(ctx, tx, machine, "claude")
	}, nil)
	stream := connectLeadReportPeer(t, peer, wire, 0)
	for _, number := range []uint64{1, 2} {
		head := recordsFeedHead(t, f.observer)
		sendLeadReportEvent(t, stream, lead.reportCarrier(number))
		requireLeadReportAck(t, stream, number)
		f.requireMark(t, peer.ID, int64(number))
		if number == 2 {
			f.requireAgentReferences(t, head, "agents//!refresh")
		}
		after := recordsFeedHead(t, f.observer)
		sendLeadReportEvent(t, stream, lead.reportCarrier(number))
		requireLeadReportAck(t, stream, number)
		if recordsFeedHead(t, f.observer) != after {
			t.Fatal("A duplicate report changed the feed.")
		}
	}
	f.requireIntent(t, intent, false)
	f.requireCheckout(t, lead, false, nil)
}

// The model order can give an ended lead another harness, so a page that is open hears of the login of each one.
func TestLoginOfAnotherHarnessReachesEndedLeads(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	peer, _ := f.signedMachine(t)
	lead := f.lead(t, peer.ID, "stopped", false)
	head := recordsFeedHead(t, f.observer)
	f.apply(t, peer.ID, func(ctx context.Context, tx *store.Tx) error {
		return recordResumableLeads(ctx, tx, peer.ID, "opencode")
	})
	f.requireAgentReferences(t, head, "agents//"+lead.agent)
}

func testLeadStartupStopWatermark(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	peer, serverKey := f.signedMachine(t)
	lead := f.lead(t, peer.ID, "starting", true)
	intent := f.intent(t, lead, false, true)
	report := lead.ended(peer.RunID, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED)
	observed := make(chan bool, 1)
	wire, state := f.reportWire(t, serverKey, func(ctx context.Context, tx *store.Tx, machineID string, _ *linkv1.Event) error {
		return f.service.ApplyAgentEnded(ctx, tx, machineID, report)
	}, startupStopSettlementDouble(lead, observed))
	stream := connectLeadReportPeer(t, peer, wire, 0)
	streamID := f.streamID(t, peer.ID)
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
		AgentId: lead.agent, Harness: "claude", ResolvedPath: "/checkout", Goal: initialRecordsGoal,
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
	}}}
	payload, err := proto.Marshal(command)
	if err != nil {
		t.Fatal("The scripted start command could not be encoded.")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO link_commands (id, machine_id, action, payload, created_at, expires_at, sent_stream_id, handoff_started, dispatched)
VALUES ($1, $2, 'start_agent', $3, transaction_timestamp(), transaction_timestamp() + interval '8 minutes', $4, true, true)`,
			lead.start, lead.machine, payload, streamID)
		return err
	})
	requireRecordsWrite(t, state.AcceptResult(t.Context(), lead.machine, streamID, &linkv1.CommandResult{
		CommandId: lead.start, Attempt: 1, LastEventNumber: 1, Outcome: linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED,
	}), "The scripted interrupted result could not be staged.")
	if !storetest.Scalar[bool](t, f.observer, `
SELECT outcome IS NULL AND staged_outcome = 'interrupted' AND staged_event_number = 1
FROM link_commands WHERE id = $1`, lead.start) {
		t.Fatal("The start result settled before its stop evidence.")
	}
	f.requireLead(t, lead, "starting", "", 0, "", false, true, 1)
	sendLeadReportEvent(t, stream, lead.reportCarrier(1))
	requireLeadReportAck(t, stream, 1)
	f.requireMark(t, peer.ID, 1)
	select {
	case stopped := <-observed:
		if !stopped {
			t.Error("The interrupted settlement ran before the stop and release.")
		}
	default:
		t.Error("The interrupted settlement callback did not run.")
	}
	f.requireLead(t, lead, "stopped", "", 0, "", false, false, 2)
	f.requireNote(t, lead, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED)
	f.requireIntent(t, intent, false)
	f.requireCheckout(t, lead, false, nil)
	if !storetest.Scalar[bool](t, f.observer, `
SELECT outcome = 'interrupted' AND staged_event_number IS NULL FROM link_commands WHERE id = $1`, lead.start) {
		t.Error("The ledger did not finish the interrupted start after applying its stop evidence.")
	}
}

// startupStopSettlementDouble observes the ordering that the item 5 settlement will rely on.
func startupStopSettlementDouble(lead reportLead, observed chan<- bool) func(context.Context, *store.Tx, link.Settlement) error {
	return func(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
		if settlement.MachineID != lead.machine || settlement.Command.GetId() != lead.start ||
			settlement.Outcome != link.OutcomeInterrupted || settlement.LastEventNumber == nil || *settlement.LastEventNumber != 1 {
			return store.NewDomainError("The startup settlement received different command evidence.")
		}
		var stopped bool
		if err := tx.QueryRow(ctx, `
SELECT state = 'stopped' AND NOT holds_folder
    AND NOT EXISTS (SELECT FROM repository_folders WHERE id = $2 AND held_by_agent_id IS NOT NULL)
FROM agents WHERE id = $1`, lead.agent, lead.folder).Scan(&stopped); err != nil {
			return err
		}
		observed <- stopped
		return nil
	}
}

func TestLeadRunPromotion(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	machine, other := f.machine(t), f.machine(t)
	working := f.lead(t, machine, "working", true)
	idle := f.lead(t, machine, "idle", true)
	starting := f.lead(t, machine, "starting", true)
	final := f.lead(t, machine, "failed", true)
	unaffected := f.lead(t, other, "working", true)
	commands := &runPromotionCommandDouble{machine: machine, stream: recordsID(t)}
	f.service = NewService(f.db, nil, f.registry, commands, f.projects, nil, t.Context())
	owner := f.intent(t, working, false, true)
	existingFinal := f.installIntentCommand(t, f.intent(t, final, false, false))
	// A run change fails no lead. The inventory of the new run decides on each of them.
	beforeStaying := []reportLead{working, idle, starting, final, unaffected}
	staying := make([]reportSnapshot, len(beforeStaying))
	for i, lead := range beforeStaying {
		staying[i] = f.snapshot(t, lead)
	}
	f.unchanged(t, working, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: working.run, RunID: working.run, FirstEventNumber: 1})
	})
	nextRun := recordsID(t)
	promote := func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: idle.run, RunID: nextRun, FirstEventNumber: 10})
	}
	f.apply(t, machine, promote)
	for i, lead := range beforeStaying {
		if f.snapshot(t, lead).rows != staying[i].rows {
			t.Error("The run change affected a lead.")
		}
	}
	f.requireIntent(t, existingFinal, true)
	// Only the owner's stop, which waited for a stream that can receive it, is queued.
	if len(commands.stops) != 1 {
		t.Errorf("The promotion enqueued %d stop attempts, want 1.", len(commands.stops))
	}
	for _, attempt := range commands.stops {
		if attempt.stop.GetAgentId() == working.agent && attempt.stop.GetStartId() == working.start {
			owner.command = &attempt.id
		}
		if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3
    AND NOT unknown_start AND command_id = $4)`, machine, attempt.stop.GetAgentId(), attempt.stop.GetStartId(), attempt.id) {
			t.Error("The actual stop command was not tied to its exact intent.")
		}
	}
	if owner.command == nil {
		t.Error("Promotion made no stop attempt for the exact owner intent.")
	}
	f.requireIntent(t, owner, true)
	if storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3)`,
		idle.machine, idle.agent, idle.start) {
		t.Error("Promotion stopped a lead that the inventory has not decided on.")
	}
	attemptsBeforeReconnect := len(commands.stops)
	f.unchanged(t, working, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{MachineID: machine, PreviousRunID: nextRun, RunID: nextRun, FirstEventNumber: 10})
	})
	if len(commands.stops) != attemptsBeforeReconnect {
		t.Error("A same-run reconnect duplicated an open stop attempt.")
	}
	f.unchanged(t, working, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, machine, &linkv1.AgentStartFailed{
			AgentId: working.agent, StartId: working.start, RunId: nextRun,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
		})
	})
	f.requireIntent(t, owner, true)

	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, machine, working.ended(nextRun, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	f.requireLead(t, working, "stopped", working.run, 0, "", false, false, 2)
	f.requireNote(t, working, 2, 1, 2, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN)
	f.requireCheckout(t, working, false, nil)
	f.requireIntent(t, owner, false)

	t.Run("KeepsInstalledOwnerStop", testLeadPromotionKeepsOwnerStop)
}

func testLeadPromotionKeepsOwnerStop(t *testing.T) {
	t.Parallel()
	f := newLeadReportsFixture(t)
	lead := f.lead(t, f.machine(t), "working", true)
	state := link.NewState(f.db, f.registry, link.NewHub())
	f.service = NewService(f.db, nil, f.registry, state, f.projects, nil, t.Context())
	intent := f.intent(t, lead, false, true)
	var commandID string
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		command := &linkv1.Command{Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
			AgentId: lead.agent, StartId: lead.start,
		}}}
		var err error
		commandID, err = state.EnqueueCommand(ctx, tx, lead.machine, command, 2*time.Minute)
		if err != nil {
			return err
		}
		return f.service.installStopCommand(ctx, tx, lead.machine, lead.agent, lead.start, commandID)
	})
	intent.command = &commandID
	f.requireIntent(t, intent, true)
	const unsettledCommand = `
SELECT to_jsonb(c)::text FROM link_commands c WHERE id = $1 AND outcome IS NULL`
	original := storetest.Scalar[string](t, f.observer, unsettledCommand, commandID)

	nextRun := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.RunChanged(ctx, tx, link.RunChange{
			MachineID: lead.machine, PreviousRunID: lead.run, RunID: nextRun, FirstEventNumber: 2,
		})
	})
	// The run change fails nothing, and it keeps the owner's installed stop as it is.
	f.requireLead(t, lead, "working", lead.run, 1, "", false, true, 1)
	f.requireCheckout(t, lead, true, nil)
	f.requireIntent(t, intent, true)
	if storetest.Scalar[string](t, f.observer, unsettledCommand, commandID) != original {
		t.Error("Promotion changed the installed unsettled stop command.")
	}
	if got := storetest.Scalar[int64](t, f.observer, `
SELECT count(*) FROM link_commands WHERE machine_id = $1 AND action = $2`,
		lead.machine, link.CommandStopAgent); got != 1 {
		t.Errorf("The only lead's machine has %d stop commands after promotion, want 1.", got)
	}
}

// runPromotionCommandDouble supplies an approved stream and captures stops before item 9 composes Link.
type runPromotionCommandDouble struct {
	machine, stream string
	stops           []runPromotionStopAttempt
}

type runPromotionStopAttempt struct {
	id   string
	stop *linkv1.StopAgent
}

func (d *runPromotionCommandDouble) EnqueueCommand(_ context.Context, _ *store.Tx, machineID string, command *linkv1.Command, _ time.Duration) (string, error) {
	if machineID != d.machine || command.GetStopAgent() == nil {
		return "", store.NewDomainError("Promotion queued an unexpected command.")
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	d.stops = append(d.stops, runPromotionStopAttempt{id: id, stop: proto.CloneOf(command.GetStopAgent())})
	return id, nil
}

func (d *runPromotionCommandDouble) Presence(_ context.Context, _ machines.Querier, _ []string) (map[string]machines.Presence, error) {
	return map[string]machines.Presence{d.machine: {StreamID: d.stream, Held: true, FactsReceived: true, HarnessesReceived: true}}, nil
}

type leadReportsFixture struct {
	*leadRecordsFixture
	projects *reportProjectsFault
}

type reportProjectsFault struct {
	*projects.Service
	branchCalls, releaseCalls   atomic.Int32
	failRelease, releaseContext atomic.Bool
}

func (p *reportProjectsFault) RecordLeadBranch(ctx context.Context, tx *store.Tx, agentID string, branch *string) error {
	p.branchCalls.Add(1)
	return p.Service.RecordLeadBranch(ctx, tx, agentID, branch)
}

type reportContextWitness struct{}

func (p *reportProjectsFault) ReleaseLeadFolder(ctx context.Context, tx *store.Tx, agentID string, firstCommit *string) error {
	p.releaseCalls.Add(1)
	if ctx.Value(reportContextWitness{}) == true {
		p.releaseContext.Store(true)
	}
	if err := p.Service.ReleaseLeadFolder(ctx, tx, agentID, firstCommit); err != nil {
		return err
	}
	if p.failRelease.CompareAndSwap(true, false) {
		return store.NewDomainError("The scripted Projects release failed.")
	}
	return nil
}

var reportTemplate = migrated.Template(machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations())

func newLeadReportsFixture(t *testing.T) *leadReportsFixture {
	t.Helper()
	config := reportTemplate.NewDatabase(t)
	db := openRecordsStore(t, config)
	f := &leadRecordsFixture{config: config, db: db, observer: openRecordsObserver(t, config), registry: machines.NewRegistry()}
	p := &reportProjectsFault{Service: projects.NewService(f.db, nil, f.registry, nil, nil, t.Context())}
	f.service = NewService(f.db, nil, f.registry, nil, p, nil, t.Context())
	return &leadReportsFixture{leadRecordsFixture: f, projects: p}
}

type reportLead struct {
	machine, agent, start, run, project, repository, folder string
}

func (f *leadReportsFixture) lead(t *testing.T, machine, state string, held bool) reportLead {
	t.Helper()
	agent := f.seedCountLead(t, machine, state, held)
	lead := reportLead{
		machine: machine, agent: agent, repository: recordsID(t), folder: recordsID(t),
		project: storetest.Scalar[string](t, f.observer, "SELECT project_id FROM agents WHERE id = $1", agent),
		start:   storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", agent),
		run:     storetest.Scalar[string](t, f.observer, "SELECT coalesce(run_id, '') FROM agents WHERE id = $1", agent),
	}
	f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO repositories (id, name, main_branch, remote_omitted) VALUES ($1, 'Scripted repository', 'main', false)", lead.repository); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO repository_folders (id, repository_id, machine_id, resolved_path, held_by_agent_id)
VALUES ($1, $2, $3, $4, CASE WHEN $5 THEN $6::text END)`, lead.folder, lead.repository, machine, "/checkout/"+lead.folder, held, agent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, 'Scripted project', $6)`, lead.project, lead.repository, lead.folder, machine, agent, initialRecordsGoal)
		return err
	})
	return lead
}

func (lead reportLead) started(run string) *linkv1.AgentStarted {
	return &linkv1.AgentStarted{AgentId: lead.agent, StartId: lead.start, RunId: run, SessionId: "scripted-session"}
}

func (lead reportLead) ended(run string, reason linkv1.AgentReportReason) *linkv1.AgentEnded {
	return &linkv1.AgentEnded{AgentId: lead.agent, StartId: lead.start, RunId: run, Reason: reason}
}

func (f *leadReportsFixture) apply(t *testing.T, machine string, op func(context.Context, *store.Tx) error) {
	t.Helper()
	if f.service.Closings != nil {
		// The profile of an agent's assignment decides about its closing report.
		workflowtest.Adopt(t, f.db)
	}
	err := f.write(t, machine, func(ctx context.Context, tx *store.Tx, _ projects.AgentLifecycle) error {
		return op(ctx, tx)
	})
	requireRecordsWrite(t, err, "The machine-locked report write did not commit.")
}

func (f *leadReportsFixture) turnEnd(t *testing.T, lead reportLead, run string, turn uint64, outcome linkv1.TurnOutcome) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyTurnEnded(ctx, tx, lead.machine, &linkv1.TurnEnded{
			AgentId: lead.agent, StartId: lead.start, RunId: run, Turn: turn, Outcome: outcome,
		})
	})
}

// timeoutStarting seeds the final transition that the start deadline sweep in item 5 will write.
func (f *leadReportsFixture) timeoutStarting(t *testing.T, lead reportLead) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, note_kind)
VALUES ($1, 2, 1, transaction_timestamp(), 2, 'note', $2)`,
			lead.agent, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_FAILED); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
UPDATE agents SET state = 'failed', failure_reason = 'start_timed_out', failure_before_start = true,
    last_item_number = 2, thread_revision = 2, state_thread_revision = 2 WHERE id = $1`, lead.agent)
		return err
	})
}

type reportIntent struct {
	lead    reportLead
	unknown bool
	owner   *string
	at      time.Time
	command *string
}

func (f *leadReportsFixture) intent(t *testing.T, lead reportLead, unknown, owner bool) reportIntent {
	t.Helper()
	intent := reportIntent{lead: lead, unknown: unknown, at: time.Date(2026, time.November, 28, 12, 0, 0, 0, time.UTC)}
	if owner {
		intent.owner = proto.String("owner")
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.putStopIntent(ctx, tx, lead.machine, lead.agent, lead.start, unknown, intent.owner, intent.at)
	})
	return intent
}

func (f *leadReportsFixture) installIntentCommand(t *testing.T, intent reportIntent) reportIntent {
	t.Helper()
	command := recordsID(t)
	lead := intent.lead
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.installStopCommand(ctx, tx, lead.machine, lead.agent, lead.start, command)
	})
	intent.command = &command
	return intent
}

func (f *leadReportsFixture) requireIntent(t *testing.T, intent reportIntent, present bool) {
	t.Helper()
	lead := intent.lead
	candidate := `SELECT FROM agent_stop_intents WHERE machine_id = $1 AND agent_id = $2 AND start_id = $3`
	values := []any{lead.machine, lead.agent, lead.start}
	if present {
		candidate += ` AND unknown_start = $4 AND owner_requested_by IS NOT DISTINCT FROM $5
    AND requested_at = $6 AND command_id IS NOT DISTINCT FROM $7`
		values = append(values, intent.unknown, intent.owner, intent.at, intent.command)
	}
	if storetest.Scalar[bool](t, f.observer, "SELECT EXISTS ("+candidate+")", values...) != present {
		t.Errorf("The exact stop intent has the wrong existence or saved attributes. Want present: %t.", present)
	}
}

func (f *leadReportsFixture) requireLead(t *testing.T, lead reportLead, state, run string, active int64, reason string, beforeStart, held bool, revision int64) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM agents WHERE id = $1 AND machine_id = $2 AND project_id = $3 AND start_id = $4
    AND state = $5 AND coalesce(run_id, '') = $6 AND coalesce(active_turn, 0) = $7
    AND coalesce(failure_reason, '') = $8 AND failure_before_start = $9 AND holds_folder = $10
    AND thread_revision = $11 AND state_thread_revision = $11 AND last_item_number = $11
)`, lead.agent, lead.machine, lead.project, lead.start, state, run, active, reason, beforeStart, held, revision) {
		t.Errorf("The lead did not retain its identity and reach %s with active turn %d, hold %t, reason %q, before-start %t and barrier %d.",
			state, active, held, reason, beforeStart, revision)
	}
}

func (f *leadReportsFixture) requireBranch(t *testing.T, lead reportLead, branch *string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, "SELECT branch IS NOT DISTINCT FROM $2 FROM projects WHERE id = $1", lead.project, branch) {
		t.Error("Projects did not retain the branch justified by the applied start.")
	}
}

func (f *leadReportsFixture) requireCheckout(t *testing.T, lead reportLead, held bool, firstCommit *string) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (
    SELECT FROM repository_folders f JOIN repositories r ON r.id = f.repository_id
    WHERE f.id = $1 AND r.id = $2 AND f.machine_id = $3
    AND f.held_by_agent_id IS NOT DISTINCT FROM CASE WHEN $4 THEN $5::text END
    AND f.first_commit IS NOT DISTINCT FROM $6 AND r.first_commit IS NOT DISTINCT FROM $6
)`, lead.folder, lead.repository, lead.machine, held, lead.agent, firstCommit) {
		t.Errorf("Projects saved the wrong hold or first-commit evidence. Want held: %t.", held)
	}
}

func (f *leadReportsFixture) requireGoal(t *testing.T, lead reportLead) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND kind = 'user'
    AND number = 1 AND turn = 1 AND revision = 1 AND text = $2)`, lead.agent, initialRecordsGoal) {
		t.Error("The original turn-opening user item changed.")
	}
}

func (f *leadReportsFixture) requireNote(t *testing.T, lead reportLead, number, turn, revision int64, kind webv1.ThreadNoteKind) {
	t.Helper()
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND turn = $3
    AND revision = $4 AND kind = 'note' AND note_kind = $5 AND note_subject IS NULL)`,
		lead.agent, number, turn, revision, kind) {
		t.Errorf("The thread lacks note kind %s at item %d, turn %d, revision %d.", kind, number, turn, revision)
	}
}

func (f *leadReportsFixture) requireAgentReferences(t *testing.T, before int64, want ...string) {
	t.Helper()
	got := storetest.Rows[string](t, f.observer, `
SELECT topic || '/' || scope || '/' || key || '/' || change FROM feed
WHERE position > $1 AND topic IN ('agents', 'agent_thread', 'harness_choices')`, before)
	if len(got) != len(want) {
		t.Errorf("The write published %d Agents references, want %d.", len(got), len(want))
	}
	for _, ref := range want {
		matches := 0
		for _, actual := range got {
			if actual == ref+"/saved" {
				matches++
			}
		}
		if matches != 1 {
			t.Error("The write did not publish exactly one expected Agents save.")
		}
	}
}

type reportSnapshot struct {
	rows string
	feed int64
}

func (f *leadReportsFixture) snapshot(t *testing.T, lead reportLead) reportSnapshot {
	t.Helper()
	return reportSnapshot{
		rows: storetest.Scalar[string](t, f.observer, `
SELECT jsonb_build_array(
    (SELECT to_jsonb(a) FROM agents a WHERE a.id = $1),
    (SELECT jsonb_agg(to_jsonb(i) ORDER BY i.number) FROM thread_items i WHERE i.agent_id = $1),
    (SELECT to_jsonb(p) FROM projects p WHERE p.id = $2),
    (SELECT to_jsonb(r) FROM repositories r WHERE r.id = $3),
    (SELECT to_jsonb(f) FROM repository_folders f WHERE f.id = $4)
)::text`, lead.agent, lead.project, lead.repository, lead.folder),
		feed: storetest.Scalar[int64](t, f.observer, `
SELECT coalesce(max(position), 0) FROM feed
WHERE topic IN ('agents', 'agent_thread', 'harness_choices', 'projects', 'repositories')`),
	}
}

func (f *leadReportsFixture) requireSnapshot(t *testing.T, lead reportLead, before reportSnapshot) {
	t.Helper()
	if after := f.snapshot(t, lead); after != before {
		t.Error("The write changed the lead, thread, project, checkout or feed.")
	}
}

func (f *leadReportsFixture) unchanged(t *testing.T, lead reportLead, op func(context.Context, *store.Tx) error) {
	t.Helper()
	f.unchangedOn(t, lead.machine, lead, op)
}

func (f *leadReportsFixture) unchangedOn(t *testing.T, machine string, lead reportLead, op func(context.Context, *store.Tx) error) {
	t.Helper()
	before := f.snapshot(t, lead)
	f.apply(t, machine, op)
	f.requireSnapshot(t, lead, before)
}

type leadReportStream = connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse]

func (f *leadReportsFixture) signedMachine(t *testing.T) (*machinetest.Machine, ed25519.PrivateKey) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal("The scripted machine could not create its signing identity.")
	}
	serverPublic, serverPrivate, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal("The Link fixture could not create its signing identity.")
	}
	tokenID := recordsID(t)
	var machine machines.Machine
	requireRecordsWrite(t, f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		var err error
		machine, err = f.registry.CreateWaiting(ctx, tx, machines.NewMachine{
			PublicKey: public, HostName: "Scripted report peer", TokenID: tokenID,
		})
		if err != nil {
			return err
		}
		if err := f.registry.SetApproved(ctx, tx, machine.ID, machine.ID); err != nil {
			return err
		}
		return f.registry.NoteReady(ctx, tx, machine.ID)
	}), "The fixture could not register the signed peer.")
	return &machinetest.Machine{
		ID: machine.ID, Key: private, ServerKey: serverPublic, RunID: recordsID(t), FirstEventNumber: 1,
	}, serverPrivate
}

func (f *leadReportsFixture) reportWire(t *testing.T, key ed25519.PrivateKey,
	report func(context.Context, *store.Tx, string, *linkv1.Event) error,
	settle func(context.Context, *store.Tx, link.Settlement) error,
) (linkv1connect.LinkServiceClient, *link.State) {
	t.Helper()
	hub := link.NewHub()
	state := link.NewState(f.db, f.registry, hub)
	hooks := link.PartHooks{ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
		link.ReportFolderSeen: report,
	}}
	if settle != nil {
		hooks.CommandSettled = map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{link.CommandStartAgent: settle}
	}
	requireRecordsWrite(t, state.RegisterPart(hooks), "The fixture could not register its report and settlement callbacks.")
	service := link.NewStreamingService(t.Context(), f.db, nil, f.registry, state, hub, key,
		link.Options{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	_, handler := linkv1connect.NewLinkServiceHandler(service)
	server := machinetest.NewServer(t, handler, 25*time.Second)
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: &http.Transport{Protocols: protocols}}
	t.Cleanup(client.CloseIdleConnections)
	return linkv1connect.NewLinkServiceClient(client, server.URL, connect.WithGRPC()), state
}

// reportCarrier is the revision 2 routing double. Link item 3 supplies the typed wire routes.
func (lead reportLead) reportCarrier(number uint64) *linkv1.Event {
	return &linkv1.Event{Number: number, Report: &linkv1.Event_FolderSeen{FolderSeen: &linkv1.FolderSeen{
		OperationId: lead.agent, CommandId: lead.start,
		Result: &linkv1.FolderSeen_Refusal{Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER},
	}}}
}

func connectLeadReportPeer(t *testing.T, peer *machinetest.Machine, wire linkv1connect.LinkServiceClient, mark uint64) *leadReportStream {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	t.Cleanup(cancel)
	stream, welcome, err := peer.Connect(ctx, wire)
	if err != nil || welcome.GetLastEventNumber() != mark {
		t.Fatalf("The scripted signed stream did not receive Welcome at mark %d. Status: %s.", mark, connect.CodeOf(err))
	}
	t.Cleanup(func() {
		cancel()
		_ = stream.CloseRequest()
		_ = stream.CloseResponse()
	})
	return stream
}

func sendLeadReportEvent(t *testing.T, stream *leadReportStream, event *linkv1.Event) {
	t.Helper()
	if err := stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}); err != nil {
		t.Fatal("The scripted stream could not send the event.")
	}
}

func requireLeadReportAck(t *testing.T, stream *leadReportStream, mark uint64) {
	t.Helper()
	frame, err := stream.Receive()
	if err != nil || frame.GetEventAck() == nil || frame.GetEventAck().GetThrough() != mark {
		t.Fatalf("The scripted stream did not acknowledge through mark %d.", mark)
	}
}

func (f *leadReportsFixture) streamID(t *testing.T, machine string) string {
	t.Helper()
	return storetest.Scalar[string](t, f.observer, "SELECT stream_id FROM link_connections WHERE machine_id = $1", machine)
}

func (f *leadReportsFixture) requireMark(t *testing.T, machine string, mark int64) {
	t.Helper()
	if got := storetest.Scalar[int64](t, f.observer, "SELECT event_mark FROM link_machines WHERE machine_id = $1", machine); got != mark {
		t.Errorf("The signed stream committed mark %d, want %d.", got, mark)
	}
}

func (*runPromotionCommandDouble) ReplaceCommand(context.Context, *store.Tx, string, string, bool) error {
	return nil
}
