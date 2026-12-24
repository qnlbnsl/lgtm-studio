package link

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWaitingTerminalReportScreensTheDialog(t *testing.T) {
	t.Parallel()
	filter := NewOutgoingFilter()
	filter.AddSecrets("fixture-secret")
	waiting := &linkv1.AgentTerminalReport{AgentId: sprint5ID(20), StartId: sprint5ID(21), RunId: sprint5ID(22),
		TerminalId: sprint5ID(23), WriterFence: 1, State: linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WAITING, DialogText: "Choose a fixture-secret"}
	event := &linkv1.Event{HappenedAt: timestamppb.New(tNow), Report: &linkv1.Event_AgentTerminal{AgentTerminal: waiting}}
	bytes, err := filter.encodeFilteredReport(event)
	if err != nil {
		t.Fatalf("waiting report was refused: %v", err)
	}
	stored, err := decodeReport(bytes)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored.GetAgentTerminal().GetDialogText(); !strings.HasPrefix(got, "Choose a ") || strings.Contains(got, "fixture-secret") {
		t.Fatalf("screened dialog = %q", got)
	}
	for _, text := range []string{"", strings.Repeat("x", 2049)} {
		waiting.DialogText = text
		if validAgentReport(event) {
			t.Fatalf("the store accepted a waiting report with %d dialog bytes", len(text))
		}
	}
	waiting.State = linkv1.AgentTerminalState_AGENT_TERMINAL_STATE_WORKING
	waiting.DialogText = "unexpected"
	if validAgentReport(event) {
		t.Fatal("the store accepted dialog text on a working report")
	}
}
