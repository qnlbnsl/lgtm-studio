package link

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestInboxAcceptsTheWaitForATool(t *testing.T) {
	t.Parallel()
	event := func(start, tool string) *linkv1.Event {
		return &linkv1.Event{Report: &linkv1.Event_AgentStartInstalling{AgentStartInstalling: &linkv1.AgentStartInstalling{
			AgentId: resumeAgent, StartId: start, RunId: resumeRun, Tool: tool,
		}}}
	}
	for name, tool := range map[string]string{"an installation": "node", "the end of the wait": ""} {
		if got := ordinaryReportKind(event(resumeStart, tool)); got != ReportAgentStartInstalling {
			t.Errorf("The inbox read %s as %q.", name, got)
		}
	}
	for name, refused := range map[string]*linkv1.Event{
		"no start": event("", "node"), "a long tool": event(resumeStart, strings.Repeat("t", 65)), "a zero byte": event(resumeStart, "no\x00de"),
	} {
		if got := ordinaryReportKind(refused); got != "" {
			t.Errorf("The inbox accepted %s as %q.", name, got)
		}
	}
	if !validAgentStartFailed(&linkv1.AgentStartFailed{AgentId: resumeAgent, StartId: resumeStart, RunId: resumeRun,
		Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED}) {
		t.Error("The inbox refused a start whose harness died during the account check.")
	}
}
