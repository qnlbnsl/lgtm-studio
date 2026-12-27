package agents

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The checks of rules 1 to 8 and 10 of docs/specs/2026-12-04-interactive-parity-design.md on the
// server.

// TestRunModeChangeToInteractive checks rules 2, 3 and 5: one call cancels the running turn, stops
// the ACP writer with its checkout kept, and resumes the same session in the program with a grown
// fence. A message during the change is refused, and the agent's terminal takes keys at once.
func TestRunModeChangeToInteractive(t *testing.T) {
	t.Parallel()
	f, client, acp := newInteractiveAgent(t)
	key := actionKey(t)
	request := &webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode, request, key); err != nil {
		t.Fatal(err)
	}
	f.requireMode(t, acp, changeChanging, modeACP, "")
	stops := f.agentCommands(t, acp, link.CommandStopAgent)
	if len(f.agentCommands(t, acp, link.CommandCancelTurn)) != 1 || len(stops) != 1 || len(f.resumeStarts(t, acp.machine)) != 0 {
		t.Fatal("The change must cancel the turn and stop the ACP writer before it starts the program.")
	}
	if !stops[0].GetStopAgent().GetKeepCheckout() {
		t.Fatal("The stop of a change did not keep the checkout (rule 5).")
	}
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode, request, key); err != nil {
		t.Fatalf("The replay of the change was refused: %v", err)
	}
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode, request, actionKey(t)); err != nil {
		t.Fatalf("A second call for the same mode was refused: %v", err)
	}
	if len(f.agentCommands(t, acp, link.CommandStopAgent)) != 1 {
		t.Fatal("A repeated call stopped the writer again.")
	}
	_, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeACP}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The agent's run mode is changing.")
	_, err = callAction(t, f.actionsFixture, client.SendMessage, &webv1.SendMessageRequest{AgentId: acp.agent, Text: "Too early."}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The agent's run mode is changing.")

	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	native, start := interactiveStart(t, f, acp, 1)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.GetTerminalId() == "" ||
		start.GetWriterFence() != 1 || start.GetResumeSessionId() != "scripted-session" ||
		start.GetGoal() != "" || start.GetOpeningTurn() != 0 {
		t.Fatalf("The program did not resume the exact session with a grown fence and without a turn: %v", start)
	}
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, native.machine, native.started(native.run))
	})
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence()+1, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	f.requireMode(t, native, changeChanging, modeACP, "")
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	f.requireMode(t, native, changeNone, modeInteractive, "")
	if got := storetest.Scalar[int64](t, f.observer, "SELECT owner_revision FROM terminals WHERE id = $1 AND agent_id = $2",
		start.GetTerminalId(), native.agent); got <= 0 {
		t.Fatal("The terminal of the interactive agent does not take keys (rule 1).")
	}
}

// TestClosedDialogRestartsTheStallClock checks rule 19 beside the stall watch's exemption: the
// silence of a turn counts from the moment at which a dialog of the program closes, and not from
// the last progress before it.
func TestClosedDialogRestartsTheStallClock(t *testing.T) {
	t.Parallel()
	f, _, native, start := newChangedInteractiveAgent(t)
	before := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	storetest.Exec(t, f.observer, "UPDATE agents SET state = 'working', active_turn = last_turn, last_output_at = $2 WHERE id = $1",
		native.agent, before)
	clock := func() time.Time {
		return storetest.Scalar[time.Time](t, f.observer, "SELECT last_output_at FROM agents WHERE id = $1", native.agent)
	}
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING)
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING)
	if !clock().Equal(before) {
		t.Fatal("A report that closed no dialog moved the stall clock.")
	}
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING)
	if !clock().After(before) {
		t.Fatal("The closed dialog did not restart the stall clock.")
	}
}

// TestRunModeChangeToACP checks rule 4: the server asks the keeper to close the program when it is
// idle and sends no stop, and only the program's end opens the ACP start, idle and without a turn.
// Rule 10: a post and a message reach the interactive agent as they reach an ACP agent.
func TestRunModeChangeToACP(t *testing.T) {
	t.Parallel()
	f, client, native, start := newChangedInteractiveAgent(t)
	postID := recordsID(t)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		sent, err := f.service.enqueueWake(ctx, tx, native.machine, native.agent, "", postID, "The post reaches the program.")
		if !sent || err != nil {
			t.Fatalf("The post to an idle interactive agent waited: sent = %t, err = %v", sent, err)
		}
		return nil
	})
	prompts := f.agentCommands(t, native, link.CommandPrompt)
	if len(prompts) != 1 || prompts[0].GetPrompt().GetText() != "The post reaches the program." {
		t.Fatalf("The post did not go to the interactive agent at once (rule 10): %v", prompts)
	}
	f.turnEnd(t, native, native.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)

	stops := len(f.agentCommands(t, native, link.CommandStopAgent))
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: native.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.requireMode(t, native, changeChanging, modeInteractive, "")
	closes := f.closeCommands(t, native)
	if len(closes) != 1 || closes[0].GetStartId() != native.start || len(f.agentCommands(t, native, link.CommandStopAgent)) != stops {
		t.Fatalf("The change to ACP did not ask the keeper to close the program when idle: %v", closes)
	}
	if len(f.resumeStarts(t, native.machine)) != 1 {
		t.Fatal("The ACP start was sent before the program closed.")
	}
	idleClose(t, f, native, start.GetWriterFence(), linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING)
	f.requireMode(t, native, changeChanging, modeInteractive, "")
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, native.machine, native.ended(native.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	returned, acpStart := interactiveStart(t, f, native, 2)
	if acpStart.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_ACP || acpStart.GetTerminalId() != "" ||
		acpStart.GetWriterFence() != start.GetWriterFence()+1 || acpStart.GetResumeSessionId() != "scripted-session" ||
		acpStart.GetGoal() != "" || acpStart.GetOpeningTurn() != 0 {
		t.Fatalf("The ACP start did not resume the session idle, without a turn, with a grown fence: %v", acpStart)
	}
	f.apply(t, returned.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, returned.machine, returned.started(returned.run))
	})
	f.requireMode(t, returned, changeNone, modeACP, "")
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", returned.agent); state != "idle" {
		t.Fatalf("The agent is %s after the change to ACP, want idle.", state)
	}
}

// TestRunModeChangeKeepsTheProgramWhenItIsNotIdle checks rule 6: a program that does not become
// idle keeps running, the change fails with its cause, and the agent takes messages and another
// change.
func TestRunModeChangeKeepsTheProgramWhenItIsNotIdle(t *testing.T) {
	t.Parallel()
	f, client, native, start := newChangedInteractiveAgent(t)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: native.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	idleClose(t, f, native, start.GetWriterFence(), linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE)
	f.requireMode(t, native, changeFailed, modeInteractive, causeNotIdle)
	if len(f.resumeStarts(t, native.machine)) != 1 {
		t.Fatal("A program that did not close was replaced.")
	}
	if _, err := callAction(t, f.actionsFixture, client.SendMessage,
		&webv1.SendMessageRequest{AgentId: native.agent, Text: "Still here."}, actionKey(t)); err != nil {
		t.Fatalf("The agent refused a message after a failed change: %v", err)
	}
	if len(f.agentCommands(t, native, link.CommandPrompt)) != 1 {
		t.Fatal("The message did not go to the program that kept running.")
	}
	f.turnEnd(t, native, native.run, f.agentCommands(t, native, link.CommandPrompt)[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: native.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatalf("A new change after a failed one was refused: %v", err)
	}
	f.requireMode(t, native, changeChanging, modeInteractive, "")
	if len(f.closeCommands(t, native)) != 2 {
		t.Fatal("The new change did not ask the keeper again.")
	}
}

// TestRunModeChangeStartsTheEarlierModeAgain checks rule 6 when the start in the new mode fails:
// the earlier mode starts again on the session, and when that start fails too, the agent fails.
func TestRunModeChangeStartsTheEarlierModeAgain(t *testing.T) {
	t.Parallel()
	f, client, acp := newInteractiveAgent(t)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	native, replacement := interactiveStart(t, f, acp, 1)
	// Rule 5: the replacement keeps the checkout that the earlier start left, a failed start too.
	if !replacement.GetKeepCheckout() {
		t.Fatal("The replacement start of a change does not keep the checkout.")
	}
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, native.machine, &linkv1.AgentStartFailed{
			AgentId: native.agent, StartId: native.start, RunId: native.run,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER, ErrorMessage: "The program refused the session.",
		})
	})
	restored, start := interactiveStart(t, f, native, 2)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_ACP || start.GetResumeSessionId() != "scripted-session" ||
		start.GetGoal() != "" || start.GetWriterFence() != 2 || !start.GetKeepCheckout() {
		t.Fatalf("The earlier mode did not start again on the session: %v", start)
	}
	f.requireMode(t, restored, changeFailed, modeACP, "The program refused the session.")
	f.apply(t, restored.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, restored.machine, restored.started(restored.run))
	})
	f.requireMode(t, restored, changeFailed, modeACP, "The program refused the session.")
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", restored.agent); state != "idle" {
		t.Fatalf("The agent is %s in its earlier mode, want idle.", state)
	}

	// A second change whose start fails, and whose earlier mode fails to start too.
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: restored.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.requireMode(t, restored, changeChanging, modeACP, "")
	f.apply(t, restored.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, restored.machine, restored.ended(restored.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	failing, _ := interactiveStart(t, f, restored, 3)
	startFailed := func(lead reportLead) {
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyAgentStartFailed(ctx, tx, lead.machine, &linkv1.AgentStartFailed{
				AgentId: lead.agent, StartId: lead.start, RunId: lead.run, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER,
			})
		})
	}
	startFailed(failing)
	again, _ := interactiveStart(t, f, failing, 4)
	f.requireMode(t, again, changeFailed, modeACP, "The start in the new run mode errored.")
	startFailed(again)
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", again.agent); state != "failed" {
		t.Fatalf("The agent is %s after both modes failed to start, want failed.", state)
	}
	if len(f.resumeStarts(t, again.machine)) != 4 {
		t.Fatal("A failed restart of the earlier mode started again.")
	}
}

// TestRunModeChangeOnlyWhereProven checks rule 8 and the shape of the call.
func TestRunModeChangeOnlyWhereProven(t *testing.T) {
	t.Parallel()
	f, client, acp := newInteractiveAgent(t)
	_, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyHarnesses(ctx, tx, acp.machine, &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
			{Name: "claude", Version: proto.String("2.1.331")},
		}})
	})
	_, err = callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "Interactive is not available on this machine.")
	f.requireMode(t, acp, changeNone, modeACP, "")
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatalf("A change to the agent's own mode was refused: %v", err)
	}
	if len(f.agentCommands(t, acp, link.CommandStopAgent)) != 0 {
		t.Fatal("A change to the agent's own mode stopped it.")
	}
}

// TestNewLeadRunMode checks rule 7 for a lead: the requested mode wins, an absent one reads the
// saved run mode of the harness, and the interactive mode needs a proven machine.
func TestNewLeadRunMode(t *testing.T) {
	t.Parallel()
	f, _, lead := newInteractiveAgent(t)
	mode := func(requested webv1.RunMode) (webv1.RunMode, error) {
		var got webv1.RunMode
		var refused error
		f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
			var err error
			got, err = leadRunMode(ctx, tx, lead.machine, "claude", requested)
			if errors.Is(err, harnesssettings.ErrInteractiveUnavailable) {
				refused = err
				return nil
			}
			return err
		})
		return got, refused
	}
	if got, err := mode(modeInteractive); got != modeInteractive || err != nil {
		t.Fatalf("A requested interactive lead runs in %v (%v).", got, err)
	}
	if got, err := mode(modeACP); got != modeACP || err != nil {
		t.Fatalf("A requested ACP lead runs in %v (%v).", got, err)
	}
	if got, err := mode(webv1.RunMode_RUN_MODE_UNSPECIFIED); got != modeACP || err != nil {
		t.Fatalf("A lead without a request runs in %v (%v), want the saved default ACP.", got, err)
	}
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyHarnesses(ctx, tx, lead.machine, &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
			{Name: "claude", Version: proto.String("2.1.331")},
		}})
	})
	if _, err := mode(modeInteractive); !errors.Is(err, harnesssettings.ErrInteractiveUnavailable) {
		t.Fatalf("An interactive lead on an unproven machine was accepted: %v", err)
	}
}

// TestNewWorkerStartsInACP checks rule 7 for a worker: it starts in the ACP mode even when the
// saved run mode of its harness is interactive.
func TestNewWorkerStartsInACP(t *testing.T) {
	t.Parallel()
	f := newWorkersFixture(t, 4)
	settings, err := proto.Marshal(&webv1.HarnessSettings{Harnesses: []*webv1.HarnessDefault{
		{Harness: "claude", RunMode: modeInteractive},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		if err := f.registry.ApplyHarnesses(ctx, tx, f.connected, &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
			{Name: "claude", Version: proto.String("2.1.331"), Interactive: true},
		}}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE IF NOT EXISTS harness_settings (id smallint PRIMARY KEY, settings bytea NOT NULL)"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO harness_settings (id, settings) VALUES (1, $1) ON CONFLICT (id) DO UPDATE SET settings = $1", settings)
		return err
	})
	if got, err := f.savedLeadMode(t); got != modeInteractive || err != nil {
		t.Fatalf("The saved default of the fixture is %v (%v), want interactive.", got, err)
	}
	worker, err := f.start(t, WorkerStart{LeadID: f.leadReport.agent, Role: webv1.AgentRole_AGENT_ROLE_BUILDER, Task: workerTestTask, Harness: "claude", InLeadCheckout: true})
	if err != nil {
		t.Fatal(err)
	}
	start := f.lastStart(t)
	if start.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.TerminalId != nil {
		t.Fatalf("The worker starts in the interactive mode: %v", start)
	}
	if mode := storetest.Scalar[webv1.RunMode](t, f.observer, "SELECT run_mode FROM agents WHERE id = $1", worker.ID); mode != modeACP {
		t.Fatalf("The worker is stored in %v, want ACP.", mode)
	}
}

// savedLeadMode reads the saved run mode of the harness as a new lead would.
func (f *workersFixture) savedLeadMode(t *testing.T) (webv1.RunMode, error) {
	t.Helper()
	var mode webv1.RunMode
	var refused error
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		var err error
		mode, err = leadRunMode(ctx, tx, f.connected, "claude", webv1.RunMode_RUN_MODE_UNSPECIFIED)
		refused = err
		return nil
	})
	return mode, refused
}

type interactiveActionsFixture struct{ *actionsFixture }

func newInteractiveAgent(t *testing.T) (interactiveActionsFixture, lgtmv1connect.AgentServiceClient, reportLead) {
	t.Helper()
	f := newActionsFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), terminals.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.service.commands = resumeCommandFixture{f.commands}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	lead := f.lead(t, f.connected, "working", true)
	f.signedInChoice(t, lead)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.registry.ApplyHarnesses(ctx, tx, lead.machine, &linkv1.HarnessesFound{Harnesses: []*linkv1.Harness{
			{Name: "claude", Version: proto.String("2.1.331"), Interactive: true},
		}})
	})
	return interactiveActionsFixture{f}, client, lead
}

// newChangedInteractiveAgent changes a working ACP agent to the interactive mode and returns it
// idle, with its program ready.
func newChangedInteractiveAgent(t *testing.T) (interactiveActionsFixture, lgtmv1connect.AgentServiceClient, reportLead, *linkv1.StartAgent) {
	t.Helper()
	f, client, acp := newInteractiveAgent(t)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	native, start := interactiveStart(t, f, acp, 1)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, native.machine, native.started(native.run))
	})
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	f.requireMode(t, native, changeNone, modeInteractive, "")
	return f, client, native, start
}

func (f interactiveActionsFixture) requireMode(t *testing.T, lead reportLead, change webv1.RunModeChangeState, mode webv1.RunMode, cause string) {
	t.Helper()
	var c webv1.RunModeChangeState
	var m webv1.RunMode
	var got *string
	err := f.observer.QueryRow(t.Context(), "SELECT run_mode_change, run_mode, run_mode_change_cause FROM agents WHERE id = $1", lead.agent).Scan(&c, &m, &got)
	if err != nil || c != change || m != mode || (cause == "") != (got == nil) || got != nil && *got != cause {
		t.Fatalf("The change is %v, the mode %v, the cause %v (%v), want %v, %v and %q.", c, m, got, err, change, mode, cause)
	}
}

// closeCommands returns the CloseWhenIdle commands of the agent in their order.
func (f interactiveActionsFixture) closeCommands(t *testing.T, lead reportLead) []*linkv1.CloseWhenIdle {
	t.Helper()
	payloads := storetest.Rows[[]byte](t, f.observer, `
SELECT payload FROM link_commands WHERE machine_id = $1 AND action = 'close_when_idle' ORDER BY seq`, lead.machine)
	var found []*linkv1.CloseWhenIdle
	for _, payload := range payloads {
		command := new(linkv1.Command)
		if err := proto.Unmarshal(payload, command); err != nil {
			t.Fatal(err)
		}
		if command.GetCloseWhenIdle().GetAgentId() == lead.agent {
			found = append(found, command.GetCloseWhenIdle())
		}
	}
	return found
}

func interactiveStart(t *testing.T, f interactiveActionsFixture, previous reportLead, want int) (reportLead, *linkv1.StartAgent) {
	t.Helper()
	commands := f.resumeStarts(t, previous.machine)
	if len(commands) != want {
		t.Fatalf("Got %d replacement starts, want %d.", len(commands), want)
	}
	previous.start = storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id = $1", previous.agent)
	previous.run = recordsID(t)
	return previous, commands[want-1].GetStartAgent()
}

func reportTerminal(t *testing.T, f interactiveActionsFixture, lead reportLead, terminal string, fence uint64, state linkv1.AgentTerminalState) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentTerminal(ctx, tx, lead.machine, &linkv1.AgentTerminalReport{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, TerminalId: terminal, WriterFence: fence, State: state,
		})
	})
}

func idleClose(t *testing.T, f interactiveActionsFixture, lead reportLead, fence uint64, outcome linkv1.IdleCloseOutcome) {
	t.Helper()
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentIdleClose(ctx, tx, lead.machine, &linkv1.AgentIdleClose{
			AgentId: lead.agent, StartId: lead.start, RunId: lead.run, WriterFence: fence, Outcome: outcome,
		})
	})
}
