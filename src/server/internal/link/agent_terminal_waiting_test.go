package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWaitingTerminalDialogIsAdmittedOnTheLink(t *testing.T) {
	t.Parallel()
	const id = "12eb61ac-6c93-7e1c-982f-7eae90c1f815"
	report := &linkv1.AgentTerminalReport{AgentId: id, StartId: id, RunId: id, TerminalId: id, WriterFence: 1,
		State: linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, DialogText: "Choose an option."}
	event := &linkv1.Event{Report: &linkv1.Event_AgentTerminal{AgentTerminal: report}}
	if got := ordinaryReportKind(event); got != ReportAgentTerminal {
		t.Fatalf("waiting report routed as %q", got)
	}
	for _, bad := range []string{"", "a\x00b", strings.Repeat("a", 2049)} {
		report.DialogText = bad
		if got := ordinaryReportKind(event); got != "" {
			t.Fatalf("invalid dialog of %d bytes routed as %q", len(bad), got)
		}
	}
}
