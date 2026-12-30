package agents

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// TestStartFailureReasonCoversTheInbox checks that every reason that the Link inbox admits for
// AgentStartFailed (validAgentStartFailed in link/inbox.go) has a stored reason that the agents
// watch publishes as its own failure reason. A reason without a case was dropped, and the agent
// stayed starting until the sweep: a lead whose worktree could not be made did on 2026-12-02.
func TestStartFailureReasonCoversTheInbox(t *testing.T) {
	t.Parallel()
	for _, reason := range []linkv1.AgentReportReason{
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_SIGNED_OUT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_CHOICE_REFUSED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHANGED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ACCOUNT_CHECK_DIED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_MACHINE_RESTARTED,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER,
	} {
		stored := startFailureReason(reason)
		if stored == "" {
			t.Errorf("The start failure %s has no stored reason.", reason)
			continue
		}
		if _, ok := webv1.AgentFailureReason_value["AGENT_FAILURE_REASON_"+strings.ToUpper(stored)]; !ok {
			t.Errorf("The stored reason %q of %s names no public failure reason.", stored, reason)
		}
	}
}
