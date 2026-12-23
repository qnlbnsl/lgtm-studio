package agents

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestOfflineOwnerAnswerRequiresSameSession(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"saved session resumes", "saved session is missing"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := newSurvivalFixture(t)
			lead := f.leadReport
			requestID := recordsID(t)
			const answer = "Use SQLite."
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				_, err := AppendRequestItem(ctx, tx, lead.agent, 1, requestID)
				return err
			})
			f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			f.commands.disconnect(lead.machine)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.SendOwnerAnswer(ctx, tx, lead.machine, lead.agent, requestID, answer)
			})
			queued := func() bool {
				return storetest.Scalar[bool](t, f.observer, "SELECT EXISTS (SELECT FROM agent_waiting_notices WHERE lead_id=$1 AND answered_request_id=$2)", lead.agent, requestID)
			}
			currentStart := func() string {
				return storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", lead.agent)
			}
			if !queued() {
				t.Fatal("The offline answer did not wait.")
			}

			_, run := f.restartRunner(t)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
			})
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.AgentStartsApplied(ctx, tx, lead.machine, &linkv1.AgentStarts{})
			})
			starts := f.resumeStarts(t, lead.machine)
			if len(starts) != 1 || starts[0].GetStartAgent().GetResumeSessionId() != "scripted-session" || !queued() {
				t.Fatal("The answer did not wait for the saved session's writer.")
			}
			resumed := lead
			resumed.start, resumed.run = currentStart(), run
			if name == "saved session resumes" {
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(run))
				})
				prompts := f.agentCommands(t, resumed, link.CommandPrompt)
				if len(prompts) != 1 || prompts[0].GetPrompt().GetStartId() != resumed.start || prompts[0].GetPrompt().GetText() != answer || queued() {
					t.Fatalf("Expected one answer for the resumed session, got %v.", prompts)
				}
				return
			}

			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
					AgentId: lead.agent, StartId: resumed.start, RunId: run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING,
				})
			})
			const notice = "A worker finished its task."
			storetest.Exec(t, f.observer, `INSERT INTO agent_waiting_notices (machine_id, lead_id, origin, text)
VALUES ($1, $2, 'lgtm_studio', $3)`, lead.machine, lead.agent, notice)
			f.gate.closed.Store(true)
			if _, err := f.resume(t, lead.agent, ""); !errors.Is(err, errResumeNotReady) || !queued() {
				t.Fatalf("A refused fresh start changed the waiting answer: %v", err)
			}
			f.gate.closed.Store(false)
			if _, err := f.resume(t, lead.agent, ""); err != nil {
				t.Fatal(err)
			}
			starts = f.resumeStarts(t, lead.machine)
			if len(starts) != 2 || starts[1].GetStartAgent().GetResumeSessionId() != "" || queued() {
				t.Fatal("The new session kept the old answer waiting.")
			}
			oldStart := resumed.start
			resumed.start = currentStart()
			started := resumed.started(run)
			started.SessionId = "replacement-session"
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStarted(ctx, tx, lead.machine, started)
			})
			steers := storetest.Rows[[]byte](t, f.observer, "SELECT payload FROM link_commands WHERE machine_id=$1 AND action='steer'", lead.machine)
			command := new(linkv1.Command)
			if len(steers) != 1 || proto.Unmarshal(steers[0], command) != nil || command.GetSteer().GetStartId() != resumed.start || command.GetSteer().GetText() != notice {
				t.Fatal("The worker notice did not reach the new session on its own.")
			}
			if !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 1 AND bool_and(turn = 1 AND text = $3 AND delivery = 'not_delivered' AND start_id = $4)
FROM thread_items WHERE agent_id = $1 AND answered_request_id = $2`, lead.agent, requestID, answer, oldStart) {
				t.Fatal("The old question did not retain its undelivered answer.")
			}
		})
	}
}

func TestAutomaticResumeKeepsAnswerReceipt(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		idle, delivered bool
	}{
		{"pending steer", false, false},
		{"pending prompt", true, false},
		{"acknowledged prompt", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, _ := newSurvivalFixture(t)
			lead := f.leadReport
			requestID := recordsID(t)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				_, err := AppendRequestItem(ctx, tx, lead.agent, 1, requestID)
				return err
			})
			if tc.idle {
				f.turnEnd(t, lead, lead.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			}
			const answer = "Use SQLite."
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.SendOwnerAnswer(ctx, tx, lead.machine, lead.agent, requestID, answer)
			})
			item := storetest.Scalar[int64](t, f.observer, "SELECT number FROM thread_items WHERE answered_request_id = $1", requestID)
			receipt := func(start, run string) {
				t.Helper()
				f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
					return f.service.ApplyMessageDelivered(ctx, tx, lead.machine, &linkv1.MessageDelivered{
						AgentId: lead.agent, StartId: start, RunId: run, Item: uint64(item),
						Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN})
				})
			}
			if tc.delivered {
				receipt(lead.start, lead.run)
			}
			_, run := f.restartRunner(t)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
			})
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.AgentStartsApplied(ctx, tx, lead.machine, &linkv1.AgentStarts{})
			})
			starts := f.resumeStarts(t, lead.machine)
			if len(starts) != 1 || starts[0].GetStartAgent().GetGoal() != restartMessage {
				t.Fatal("Expected a single restart without an embedded copy of the answer.")
			}
			resumed := lead
			resumed.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", lead.agent)
			f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStarted(ctx, tx, lead.machine, resumed.started(run))
			})
			receipt(lead.start, lead.run)
			f.turnEnd(t, resumed, run, starts[0].GetStartAgent().GetOpeningTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
			var retry []*linkv1.Prompt
			for _, cmd := range f.agentCommands(t, resumed, link.CommandPrompt) {
				if p := cmd.GetPrompt(); p.StartId == resumed.start {
					retry = append(retry, p)
				}
			}
			if tc.delivered {
				if len(retry) != 0 {
					t.Fatal("An acknowledged answer woke the agent again.")
				}
			} else {
				if len(retry) != 1 || retry[0].Turn != uint64(item) || retry[0].Text != sentRepeatLine+"\n"+answer ||
					!storetest.Scalar[bool](t, f.observer, `
SELECT dispatched AND sends = 2 FROM agent_waiting_messages WHERE agent_id = $1 AND start_id = $2 AND item = $3`, lead.agent, resumed.start, item) {
					t.Fatalf("Expected one marked retry on the answer's original item, got %v.", retry)
				}
				receipt(resumed.start, run)
				receipt(resumed.start, run)
			}
			if f.messageWaits(t, lead, item) || !storetest.Scalar[bool](t, f.observer, `
SELECT count(*) = 1 AND bool_and(number = $2 AND delivery = 'began_turn') FROM thread_items WHERE answered_request_id = $1`, requestID, item) {
				t.Fatal("The receipt did not settle the original answer exactly once.")
			}
		})
	}
}

func TestFailedRecoveryClosesRestartQuestions(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	var reasons []string
	f.service.RegisterRequestHooks(RequestHooks{StartEnded: func(_ context.Context, _ *store.Tx, agent, start, reason string) error {
		if agent != lead.agent || start != lead.start {
			t.Fatal("The request hook named another conversation.")
		}
		reasons = append(reasons, reason)
		return nil
	}})
	_, run := f.restartRunner(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, lead.machine, lead.ended(run, linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED))
	})
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.refuseAutomaticResume(ctx, tx, lead.agent, errResumeSignedOut)
	})
	if len(reasons) != 2 || reasons[0] != "machine_restarted" || reasons[1] != "agent_ended" {
		t.Fatalf("Failed recovery left an open question on the interrupted start. Got %v.", reasons)
	}
}

func TestWaitingAnswerRequiresSameConversation(t *testing.T) {
	t.Parallel()
	f, _ := newSurvivalFixture(t)
	lead := f.leadReport
	id := recordsID(t)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := AppendRequestItem(ctx, tx, lead.agent, 1, id); err != nil {
			return err
		}
		return f.service.SendOwnerAnswer(ctx, tx, lead.machine, lead.agent, id, "Proceed.")
	})
	item := storetest.Scalar[int64](t, f.observer, "SELECT number FROM thread_items WHERE answered_request_id=$1", id)
	other := f.waitingMessage(t, lead)
	for _, keep := range []bool{true, false} {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.retireWaitingMessages(ctx, tx, lead.agent, waitingRetirement{answers: !keep, otherMessages: true})
		})
		if f.messageWaits(t, lead, item) != keep || f.messageWaits(t, lead, other) {
			t.Fatalf("The assignment change did not isolate the linked answer with keep=%t.", keep)
		}
	}
	if storetest.Scalar[string](t, f.observer, "SELECT delivery FROM thread_items WHERE answered_request_id=$1", id) != "not_delivered" {
		t.Fatal("The answer did not record failed delivery after a session replacement.")
	}
}

func TestRunModeChangeRoutesOwnerAnswerToReadyWriter(t *testing.T) {
	t.Parallel()
	f, client, old := newInteractiveAgent(t)
	requestID := recordsID(t)
	f.apply(t, old.machine, func(ctx context.Context, tx *store.Tx) error {
		_, err := AppendRequestItem(ctx, tx, old.agent, 1, requestID)
		return err
	})
	var releases []string
	f.service.RegisterRequestHooks(RequestHooks{StartEnded: func(_ context.Context, _ *store.Tx, agent, start, reason string) error {
		if agent != old.agent || start != old.start {
			t.Error("The mode change released another writer's requests.")
		}
		releases = append(releases, reason)
		return nil
	}})
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: old.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.apply(t, old.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, old.machine, old.ended(old.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if len(releases) != 1 || releases[0] != StartEndedForModeChange {
		t.Fatalf("The mode change reported the wrong request lifecycle: %v.", releases)
	}
	next, start := interactiveStart(t, f, old, 1)
	f.apply(t, next.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.SendOwnerAnswer(ctx, tx, next.machine, next.agent, requestID, "Proceed.")
	})
	f.apply(t, next.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, next.machine, next.started(next.run))
	})
	if len(f.agentCommands(t, next, link.CommandPrompt)) != 0 {
		t.Fatal("The answer was dispatched before the replacement was ready.")
	}
	reportTerminal(t, f, next, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	prompts := f.agentCommands(t, next, link.CommandPrompt)
	if len(prompts) != 1 || prompts[0].GetPrompt().GetStartId() != next.start || !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT FROM thread_items WHERE agent_id = $1 AND start_id = $2 AND number = $3 AND answered_request_id = $4)`,
		next.agent, next.start, prompts[0].GetPrompt().GetTurn(), requestID) {
		t.Fatal("The replacement did not receive one prompt linked to the original question.")
	}
}
