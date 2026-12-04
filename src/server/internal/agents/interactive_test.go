package agents

import (
	"context"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
)

func TestInteractiveControlMovesOneSavedSession(t *testing.T) {
	f, client, acp := newInteractiveAgent(t)
	key := actionKey(t)
	request := &webv1.TakeOverAgentRequest{AgentId: acp.agent}
	first, err := callAction(t, f.actionsFixture, client.TakeOverAgent, request, key)
	if err != nil {
		t.Fatal(err)
	}
	f.requireControl(t, acp, controlTakingOver, modeACP)
	if len(f.agentCommands(t, acp, link.CommandCancelTurn)) != 1 || len(f.agentCommands(t, acp, link.CommandStopAgent)) != 1 ||
		len(f.resumeStarts(t, acp.machine)) != 0 {
		t.Fatal("Takeover must cancel and stop the old writer before it starts a new one.")
	}
	retry, err := callAction(t, f.actionsFixture, client.TakeOverAgent, request, key)
	if err != nil || retry.GetControlRevision() != first.GetControlRevision() {
		t.Fatalf("Takeover replay = %v, %v", retry, err)
	}
	_, err = callAction(t, f.actionsFixture, client.TakeOverAgent, request, actionKey(t))
	requireActionRefusal(t, err, connect.CodeFailedPrecondition, "The agent changed.")

	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	native, start := interactiveStart(t, f, acp, 1)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.GetTerminalId() == "" ||
		start.GetWriterFence() != first.GetControlRevision() || start.GetResumeSessionId() != "scripted-session" ||
		start.GetGoal() != "" || start.GetOpeningTurn() != 0 {
		t.Fatalf("The native replacement did not resume the exact session and fence without a turn: %v", start)
	}
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, native.machine, native.started(native.run))
	})
	stale := start.GetWriterFence() + 1
	reportTerminal(t, f, native, start.GetTerminalId(), stale, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	f.requireControl(t, native, controlTakingOver, modeACP)
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY)
	revision := f.requireControl(t, native, controlOwner, modeInteractive)
	if got := storetest.Scalar[string](t, f.observer, "SELECT agent_id FROM terminals WHERE id = $1", start.GetTerminalId()); got != native.agent {
		t.Fatalf("The terminal belongs to %q, want %q.", got, native.agent)
	}

	postID := recordsID(t)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		sent, err := f.service.WakeAgent(ctx, tx, native.machine, native.agent, "", postID, "The post arrived first.")
		if sent || err != nil {
			t.Fatalf("The post should have waited: sent = %t, err = %v", sent, err)
		}
		return nil
	})
	msg, err := callAction(t, f.actionsFixture, client.SendMessage, &webv1.SendMessageRequest{AgentId: native.agent, Text: "The message arrived second."}, actionKey(t))
	if err != nil || msg.GetItem() == 0 || len(f.agentCommands(t, native, link.CommandPrompt)) != 0 {
		t.Fatalf("The owner-held message should wait: %v, %v", msg, err)
	}

	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING)
	back, err := callAction(t, f.actionsFixture, client.GiveBackAgent,
		&webv1.GiveBackAgentRequest{AgentId: native.agent, ControlRevision: revision, RunMode: modeACP}, actionKey(t))
	if err != nil {
		t.Fatal(err)
	}
	f.requireControl(t, native, controlGivingBack, modeInteractive)
	if len(f.agentCommands(t, native, link.CommandStopAgent)) != 1 {
		t.Fatal("Give-back should wait for the owner to finish working.")
	}
	if grant := storetest.Scalar[int64](t, f.observer, "SELECT owner_revision FROM terminals WHERE id = $1", start.GetTerminalId()); grant >= 0 {
		t.Fatal("Give-back left the owner's input grant in place.")
	}
	reportTerminal(t, f, native, start.GetTerminalId(), start.GetWriterFence(), linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE)
	if len(f.resumeStarts(t, native.machine)) != 1 || len(f.agentCommands(t, native, link.CommandStopAgent)) != 2 {
		t.Fatal("Give-back must close the native writer before enqueuing the ACP start.")
	}
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, native.machine, native.ended(native.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	returned, start := interactiveStart(t, f, native, 2)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_ACP || start.GetTerminalId() != "" ||
		start.GetWriterFence() != back.GetControlRevision() || start.GetResumeSessionId() != "scripted-session" ||
		start.GetGoal() != "" || start.GetOpeningTurn() != 0 {
		t.Fatalf("The ACP replacement did not resume the exact session without a turn: %v", start)
	}
	f.apply(t, returned.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, returned.machine, returned.started(returned.run))
	})
	f.requireControl(t, returned, controlAgent, modeACP)
	prompts := f.agentCommands(t, returned, link.CommandPrompt)
	if len(prompts) != 1 || prompts[0].GetPrompt().GetText() != "The post arrived first." {
		t.Fatalf("The queue did not send its first post after give-back: %v", prompts)
	}
	f.turnEnd(t, returned, returned.run, prompts[0].GetPrompt().GetTurn(), linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	prompts = f.agentCommands(t, returned, link.CommandPrompt)
	if len(prompts) != 2 || prompts[1].GetPrompt().GetTurn() != msg.GetItem() {
		t.Fatalf("The queue did not deliver the next message in order: %v", prompts)
	}
}

func TestInteractiveStartFailureRetainsTheSession(t *testing.T) {
	f, client, acp := newInteractiveAgent(t)
	_, err := callAction(t, f.actionsFixture, client.TakeOverAgent, &webv1.TakeOverAgentRequest{AgentId: acp.agent}, actionKey(t))
	if err != nil {
		t.Fatal(err)
	}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	native, start := interactiveStart(t, f, acp, 1)
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStartFailed(ctx, tx, native.machine, &linkv1.AgentStartFailed{
			AgentId: native.agent, StartId: native.start, RunId: native.run,
			Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING,
		})
	})
	revision := f.requireControl(t, native, controlTakeOverFailed, modeACP)
	if revision != start.GetWriterFence() {
		t.Fatal("The failed handoff advanced its fence.")
	}
	reply, err := callAction(t, f.actionsFixture, client.TakeOverAgent,
		&webv1.TakeOverAgentRequest{AgentId: native.agent, ControlRevision: revision}, actionKey(t))
	if err != nil {
		t.Fatal(err)
	}
	_, retried := interactiveStart(t, f, native, 2)
	if retried.GetResumeSessionId() != "scripted-session" || retried.GetTerminalId() == start.GetTerminalId() ||
		retried.GetWriterFence() != reply.GetControlRevision() || retried.GetWriterFence() <= start.GetWriterFence() {
		t.Fatalf("The retry forgot the saved session or reused an earlier writer: %v", retried)
	}
}

func TestInteractiveGiveBackCanKeepTheNativeWriter(t *testing.T) {
	f, client, acp := newInteractiveAgent(t)
	_, err := callAction(t, f.actionsFixture, client.TakeOverAgent, &webv1.TakeOverAgentRequest{AgentId: acp.agent}, actionKey(t))
	if err != nil {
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
	revision := f.requireControl(t, native, controlOwner, modeInteractive)
	back, err := callAction(t, f.actionsFixture, client.GiveBackAgent,
		&webv1.GiveBackAgentRequest{AgentId: native.agent, ControlRevision: revision, RunMode: modeInteractive}, actionKey(t))
	if err != nil || back.GetControlRevision() != f.requireControl(t, native, controlAgent, modeInteractive) {
		t.Fatalf("Giving back to the native writer returned %v, %v.", back, err)
	}
	_, err = callAction(t, f.actionsFixture, client.TakeOverAgent,
		&webv1.TakeOverAgentRequest{AgentId: native.agent, ControlRevision: back.GetControlRevision()}, actionKey(t))
	if err != nil {
		t.Fatal(err)
	}
	f.requireControl(t, native, controlOwner, modeInteractive)
	if len(f.resumeStarts(t, native.machine)) != 1 || len(f.agentCommands(t, native, link.CommandStopAgent)) != 1 {
		t.Fatal("Moving input control restarted the native writer.")
	}
}

type interactiveActionsFixture struct{ *actionsFixture }

func newInteractiveAgent(t *testing.T) (interactiveActionsFixture, lgtmv1connect.AgentServiceClient, reportLead) {
	t.Helper()
	f := newActionsFixture(t)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), terminals.Migrations()); err != nil {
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

func (f interactiveActionsFixture) requireControl(t *testing.T, lead reportLead, control webv1.AgentControl, mode webv1.RunMode) uint64 {
	t.Helper()
	var c webv1.AgentControl
	var m webv1.RunMode
	var revision uint64
	err := f.observer.QueryRow(t.Context(), "SELECT control, run_mode, control_revision FROM agents WHERE id = $1", lead.agent).Scan(&c, &m, &revision)
	if err != nil || c != control || m != mode {
		t.Fatalf("Agent control = %v, mode = %v, err = %v, want %v and %v.", c, m, err, control, mode)
	}
	return revision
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
