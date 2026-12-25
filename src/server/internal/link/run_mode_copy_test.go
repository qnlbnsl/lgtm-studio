package link

import (
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestRunModeCommandsSurviveTheCopy checks that the commands of a change of run mode keep every
// field through the Link service's copy before delivery: the replacement and restoring starts with
// keep_checkout, the stop that keeps the checkout, and CloseWhenIdle. Second review of item X4 of
// the interactive parity design, finding 1.
func TestRunModeCommandsSurviveTheCopy(t *testing.T) {
	t.Parallel()
	const agent, start = "019ae900-0000-7aba-8000-000000000001", "019ae900-0000-7aba-8000-000000000002"
	session, terminal := "019ae900-0000-7aba-8000-000000000003", "019ae900-0000-7aba-8000-000000000004"
	for name, command := range map[string]*linkv1.Command{
		"InteractiveReplacement": {Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
			AgentId: agent, Harness: "claude", ResolvedPath: "/work/sample",
			PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, ResumeSessionId: &session,
			RunMode: linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE, TerminalId: &terminal, WriterFence: 2, KeepCheckout: true,
		}}},
		"RestoringACPStart": {Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
			AgentId: agent, Harness: "claude", ResolvedPath: "/work/sample",
			PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, ResumeSessionId: &session,
			RunMode: linkv1.AgentRunMode_AGENT_RUN_MODE_ACP, WriterFence: 3, KeepCheckout: true,
		}}},
		"StopOfAChange": {Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
			AgentId: agent, StartId: start, KeepCheckout: true,
		}}},
		"StopOfAFinishedAgent": {Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
			AgentId: agent, StartId: start, KeepCheckout: true, MayRefuse: true,
		}}},
		"CloseWhenIdle": {Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{
			AgentId: agent, StartId: start,
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, copied, err := agentCommandAction(command)
			if err != nil {
				t.Fatalf("The Link service refused the command: %v", err)
			}
			if !proto.Equal(copied, command) {
				t.Fatalf("The Link service's copy is %v, want %v.", copied, command)
			}
		})
	}
}

// TestIdleCloseReportNamesItsCause checks that the inbox takes NOT_IDLE with the keeper's cause, and
// refuses a cause on CLOSING or one longer than 1024 bytes.
func TestIdleCloseReportNamesItsCause(t *testing.T) {
	t.Parallel()
	const agent, start, run = "019ae900-0000-7aba-8000-000000000001", "019ae900-0000-7aba-8000-000000000002", "019ae900-0000-7aba-8000-000000000005"
	report := func(outcome linkv1.IdleCloseOutcome, cause string) *linkv1.Event {
		return &linkv1.Event{Report: &linkv1.Event_AgentIdleClose{AgentIdleClose: &linkv1.AgentIdleClose{
			AgentId: agent, StartId: start, RunId: run, WriterFence: 2, Outcome: outcome, Cause: cause,
		}}}
	}
	const unsaved = "The machine could not save the decision to keep the checkout."
	if ordinaryReportKind(report(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, unsaved)) != ReportAgentIdleClose {
		t.Fatal("The inbox refused NOT_IDLE with the keeper's cause.")
	}
	for name, refused := range map[string]*linkv1.Event{
		"CausedClosing": report(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING, unsaved),
		"LongCause":     report(linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE, string(make([]byte, 1025))),
	} {
		if ordinaryReportKind(refused) == ReportAgentIdleClose {
			t.Errorf("The inbox took the report %s.", name)
		}
	}
}
