package link

import (
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestAgentTerminalReportLeavesTheRunner checks that the state of an interactive agent's program
// passes the runner's screening and its store, as the server's inbox accepts it. Before, the
// screening refused every such report, and the agent supervisor ended the interactive agent at its first.
func TestAgentTerminalReportLeavesTheRunner(t *testing.T) {
	t.Parallel()
	report := func(change func(*linkv1.AgentTerminalReport)) *linkv1.Event {
		terminal := &linkv1.AgentTerminalReport{
			AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: sprint5ID(22), TerminalId: sprint5ID(20),
			WriterFence: 1, State: linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY,
		}
		if change != nil {
			change(terminal)
		}
		return &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_AgentTerminal{AgentTerminal: terminal}}
	}
	filter := NewOutgoingFilter()
	for _, state := range []linkv1.AgentTerminalState{
		linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_READY, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING,
		linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_IDLE, linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_EXITED,
	} {
		event := report(func(r *linkv1.AgentTerminalReport) { r.State = state })
		if _, err := filter.encodeFilteredReport(event); err != nil {
			t.Fatalf("the report of %v was refused: %v", state, err)
		}
	}
	for name, change := range map[string]func(*linkv1.AgentTerminalReport){
		"no state":       func(r *linkv1.AgentTerminalReport) { r.State = 0 },
		"unknown state":  func(r *linkv1.AgentTerminalReport) { r.State = 99 },
		"no fence":       func(r *linkv1.AgentTerminalReport) { r.WriterFence = 0 },
		"huge fence":     func(r *linkv1.AgentTerminalReport) { r.WriterFence = 1 << 63 },
		"short terminal": func(r *linkv1.AgentTerminalReport) { r.TerminalId = "t-1" },
		"no run":         func(r *linkv1.AgentTerminalReport) { r.RunId = "" },
	} {
		if _, err := filter.encodeFilteredReport(report(change)); err == nil {
			t.Errorf("the report with %s was accepted", name)
		}
	}
	filter.AddSecrets(sprint5ID(20))
	if _, err := filter.encodeFilteredReport(report(nil)); err == nil {
		t.Error("a report that holds a secret was accepted")
	}
}
