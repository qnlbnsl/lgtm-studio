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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

// The checks of the first review of item X4 of the interactive parity design.

// TestFirstRunModeChangeShowsOnTheWatch checks that the agents watch shows the first change of an
// ACP agent, whose writer fence is still zero, while it runs and when its stop fails.
func TestFirstRunModeChangeShowsOnTheWatch(t *testing.T) {
	t.Parallel()
	f, client, acp := newInteractiveAgent(t)
	watched := func() *webv1.Agent {
		t.Helper()
		record, err := scanAgentCollectionRecord(f.observer.QueryRow(t.Context(), agentCollectionSelect+" WHERE a.id = $1", acp.agent))
		if err != nil {
			t.Fatal(err)
		}
		return record
	}
	if fence := storetest.Scalar[int64](t, f.observer, "SELECT writer_fence FROM agents WHERE id = $1", acp.agent); fence != 0 {
		t.Fatalf("The fixture's ACP agent has the writer fence %d, want 0.", fence)
	}
	if got := watched().GetRunModeChange(); got != webv1.RunModeChangeState_RUN_MODE_CHANGE_STATE_UNSPECIFIED {
		t.Fatalf("An ACP agent that never changed shows the change %v.", got)
	}
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	if got := watched().GetRunModeChange(); got != changeChanging {
		t.Fatalf("The watch shows the first change as %v, want changing.", got)
	}
	stops, ids := f.agentCommandIDs(t, acp, link.CommandStopAgent)
	if len(stops) != 1 {
		t.Fatalf("Got %d stops, want 1.", len(stops))
	}
	stop := stops[0]
	stop.Id, stop.Attempt = ids[0], 1
	settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: acp.machine, Command: stop, Outcome: link.OutcomeExpired})
	record := watched()
	if record.GetRunModeChange() != changeFailed || record.GetRunModeChangeCause() != causeCloseFailed {
		t.Fatalf("The watch shows the failed first change as %v with the cause %q.", record.GetRunModeChange(), record.GetRunModeChangeCause())
	}
	if record.GetRunMode() == modeInteractive {
		t.Fatal("The watch shows the agent in the mode that it failed to reach.")
	}
}

// TestRunModeChangeStartsWhenTheLastUnknownStartIsReleased checks that a change whose writer
// closed while an unknown start kept the machine's start gate shut starts its replacement as soon
// as the cleanup of that start opens the gate, as an ordinary restart does.
func TestRunModeChangeStartsWhenTheLastUnknownStartIsReleased(t *testing.T) {
	t.Parallel()
	f, client, acp := newInteractiveAgent(t)
	f.service.commands = gatedStartCommands{resumeCommandFixture{f.commands}, f.service}
	unknown := reportLead{machine: acp.machine, agent: recordsID(t), start: recordsID(t)}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE link_connections SET agent_starts_received = true WHERE machine_id = $1", acp.machine); err != nil {
			return err
		}
		return f.service.putStopIntent(ctx, tx, acp.machine, unknown.agent, unknown.start, true, nil, time.Now())
	})
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if len(f.resumeStarts(t, acp.machine)) != 0 {
		t.Fatal("The replacement started while an unknown start kept the gate shut.")
	}
	f.requireMode(t, acp, changeChanging, modeACP, "")
	f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, acp.machine, unknown.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	_, start := interactiveStart(t, f, acp, 1)
	if start.GetRunMode() != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || start.GetResumeSessionId() != "scripted-session" {
		t.Fatalf("The release of the unknown start did not start the change's replacement: %v", start)
	}
}

// TestRunModeChangeOfOneAgentThatCannotStart checks that an error of the start in the new mode, and of
// the start in the earlier mode after it, ends the change of that agent alone. The write that the
// changes of all agents share goes on.
func TestRunModeChangeOfOneAgentThatCannotStart(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		err   error
		cause string
	}{
		"refused":    {refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED, "The profile lacks a permission."), "The profile lacks a permission."},
		"unexpected": {errors.New("a stored value cannot be read"), "Studio could not start the agent again because of an unexpected error."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, client, acp := newInteractiveAgent(t)
			if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
				&webv1.ChangeAgentRunModeRequest{AgentId: acp.agent, RunMode: modeInteractive}, actionKey(t)); err != nil {
				t.Fatal(err)
			}
			f.service.commands = brokenStartCommands{resumeCommandFixture{f.commands}, c.err}
			f.apply(t, acp.machine, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentEnded(ctx, tx, acp.machine, acp.ended(acp.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
			})
			f.requireMode(t, acp, changeFailed, modeACP, c.cause)
			if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", acp.agent); state != "failed" {
				t.Fatalf("The agent is %s, want failed.", state)
			}
		})
	}
}

// brokenStartCommands ends every start with an error.
type brokenStartCommands struct {
	resumeCommandFixture
	err error
}

func (b brokenStartCommands) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetStartAgent() != nil {
		return "", b.err
	}
	return b.resumeCommandFixture.EnqueueCommand(ctx, tx, machine, command, ttl)
}

// gatedStartCommands refuses a StartAgent while the machine's start gate is shut, as the link does.
type gatedStartCommands struct {
	resumeCommandFixture
	service *Service
}

func (g gatedStartCommands) EnqueueCommand(ctx context.Context, tx *store.Tx, machine string, command *linkv1.Command, ttl time.Duration) (string, error) {
	if command.GetStartAgent() != nil {
		open, err := g.service.AllowAgentStart(ctx, tx, machine)
		if err != nil {
			return "", err
		}
		if !open {
			return "", link.ErrAgentStartsNotReady
		}
	}
	return g.resumeCommandFixture.EnqueueCommand(ctx, tx, machine, command, ttl)
}

// TestClosingProgramHasADeadline checks that a change whose program reported CLOSING and never
// released is bounded: a failed close command does not fail it, the sweep sends the exact start a
// stop that keeps its checkout once the deadline passes and again at each later deadline, and the
// replacement starts only on the release report.
func TestClosingProgramHasADeadline(t *testing.T) {
	t.Parallel()
	f, client, native, start := newChangedInteractiveAgent(t)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: native.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	idleClose(t, f, native, start.GetWriterFence(), linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING)
	closes, ids := f.closeCommandIDs(t, native)
	closes[0].Id, closes[0].Attempt = ids[0], 1
	settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: native.machine, Command: closes[0], Outcome: link.OutcomeFailed})
	f.requireMode(t, native, changeChanging, modeInteractive, "")

	deadline := storetest.Scalar[time.Time](t, f.observer, "SELECT handoff_release_by FROM agents WHERE id = $1", native.agent)
	stops := func() []*linkv1.StopAgent {
		var found []*linkv1.StopAgent
		for _, command := range f.agentCommands(t, native, link.CommandStopAgent) {
			if command.GetStopAgent().GetStartId() == native.start {
				found = append(found, command.GetStopAgent())
			}
		}
		return found
	}
	requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(-time.Second)), "The sweep before the deadline failed.")
	if len(stops()) != 0 {
		t.Fatal("The sweep stopped the closing program before its deadline.")
	}
	requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(time.Second)), "The sweep after the deadline failed.")
	first := stops()
	if len(first) != 1 || first[0].GetStartId() != native.start || !first[0].GetKeepCheckout() {
		t.Fatalf("The sweep did not send the closing start a stop that keeps its checkout: %v", first)
	}
	stopCommands, stopIDs := f.agentCommandIDs(t, native, link.CommandStopAgent)
	for i, command := range stopCommands {
		if command.GetStopAgent().GetStartId() == native.start {
			command.Id, command.Attempt = stopIDs[i], 1
			settleAgentDouble(t, f.leadReportsFixture, link.Settlement{MachineID: native.machine, Command: command, Outcome: link.OutcomeExpired})
		}
	}
	f.requireMode(t, native, changeChanging, modeInteractive, "")
	if len(f.resumeStarts(t, native.machine)) != 1 {
		t.Fatal("A replacement started without the release of the closing program.")
	}
	requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(3*time.Minute)), "The sweep after the next deadline failed.")
	// The settlement double leaves the first stop's row, so the retry is the second.
	if again := stops(); len(again) != 2 || again[1].GetStartId() != native.start || !again[1].GetKeepCheckout() {
		t.Fatalf("The sweep did not stop the closing start again after the next deadline: %v", again)
	}

	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, native.machine, native.ended(native.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	_, acp := interactiveStart(t, f, native, 2)
	if acp.GetRunMode() == linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE || acp.GetResumeSessionId() != "scripted-session" {
		t.Fatalf("The release did not start the ACP replacement: %v", acp)
	}
}

// closeCommandIDs returns the agent's unsettled CloseWhenIdle commands with their identifiers.
func (f interactiveActionsFixture) closeCommandIDs(t *testing.T, lead reportLead) ([]*linkv1.Command, []string) {
	t.Helper()
	const unsettled = `FROM link_commands WHERE machine_id = $1 AND action = 'close_when_idle' AND outcome IS NULL ORDER BY seq`
	ids := storetest.Rows[string](t, f.observer, "SELECT id "+unsettled, lead.machine)
	payloads := storetest.Rows[[]byte](t, f.observer, "SELECT payload "+unsettled, lead.machine)
	commands := make([]*linkv1.Command, len(payloads))
	for i, payload := range payloads {
		commands[i] = new(linkv1.Command)
		if err := proto.Unmarshal(payload, commands[i]); err != nil {
			t.Fatal(err)
		}
	}
	return commands, ids
}

// TestClosingProgramErrorsAfterThreeStops checks the second review's finding 4: a closing start
// whose release never arrives gets three stops, and after the deadline of the third the change
// errors with its cause, keeps the writer fence and sends nothing more. The start stays the agent's
// start, and its later release ends the agent without a replacement.
func TestClosingProgramErrorsAfterThreeStops(t *testing.T) {
	t.Parallel()
	f, client, native, start := newChangedInteractiveAgent(t)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: native.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	idleClose(t, f, native, start.GetWriterFence(), linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING)
	deadline := storetest.Scalar[time.Time](t, f.observer, "SELECT handoff_release_by FROM agents WHERE id = $1", native.agent)
	fence := storetest.Scalar[int64](t, f.observer, "SELECT writer_fence FROM agents WHERE id = $1", native.agent)
	stops := func() int {
		count := 0
		for _, command := range f.agentCommands(t, native, link.CommandStopAgent) {
			if command.GetStopAgent().GetStartId() == native.start {
				count++
			}
		}
		return count
	}
	for i := 1; i <= 3; i++ {
		requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(time.Duration(i)*10*time.Minute)), "The sweep failed.")
		if got := stops(); got != i {
			t.Fatalf("After sweep %d the closing start had %d stops.", i, got)
		}
		f.requireMode(t, native, changeChanging, modeInteractive, "")
	}
	requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(40*time.Minute)), "The sweep after the last deadline failed.")
	f.requireMode(t, native, changeFailed, modeInteractive, "The earlier program did not confirm its release.")
	requireRecordsWrite(t, f.service.Sweep(t.Context(), deadline.Add(80*time.Minute)), "A later sweep failed.")
	if got := stops(); got != 3 {
		t.Fatalf("The closing start had %d stops after the limit, want 3.", got)
	}
	if got := storetest.Scalar[int64](t, f.observer, "SELECT writer_fence FROM agents WHERE id = $1", native.agent); got != fence {
		t.Fatalf("The writer fence moved from %d to %d.", fence, got)
	}
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, native.machine, native.ended(native.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	if len(f.resumeStarts(t, native.machine)) != 1 {
		t.Fatal("The late release of an errored change started a replacement.")
	}
	// The server did not ask for this end any more, so it is an ordinary end of the agent.
	if state := storetest.Scalar[string](t, f.observer, "SELECT state FROM agents WHERE id = $1", native.agent); state != "stopped" && state != "failed" {
		t.Fatalf("The late release left the agent %s, want it ended.", state)
	}
}

// TestNotIdleAfterClosingKeepsTheProgram checks the server's half of finding 3 and the cause of
// finding 2: a keeper that reports NOT_IDLE after CLOSING keeps the program in the interactive mode,
// the change errors with the keeper's cause, and no deadline stays behind.
func TestNotIdleAfterClosingKeepsTheProgram(t *testing.T) {
	t.Parallel()
	f, client, native, start := newChangedInteractiveAgent(t)
	if _, err := callAction(t, f.actionsFixture, client.ChangeAgentRunMode,
		&webv1.ChangeAgentRunModeRequest{AgentId: native.agent, RunMode: modeACP}, actionKey(t)); err != nil {
		t.Fatal(err)
	}
	idleClose(t, f, native, start.GetWriterFence(), linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING)
	const cause = "The machine could not save the decision to keep the checkout."
	f.apply(t, native.machine, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentIdleClose(ctx, tx, native.machine, &linkv1.AgentIdleClose{
			AgentId: native.agent, StartId: native.start, RunId: native.run, WriterFence: start.GetWriterFence(),
			Outcome: linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, Cause: cause,
		})
	})
	f.requireMode(t, native, changeFailed, modeInteractive, cause)
	if storetest.Scalar[bool](t, f.observer, "SELECT handoff_release_start IS NOT NULL FROM agents WHERE id = $1", native.agent) {
		t.Fatal("The deadline of the release stayed after NOT_IDLE.")
	}
}
