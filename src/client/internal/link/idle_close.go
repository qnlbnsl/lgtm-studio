package link

import linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"

// validAgentIdleClose checks the keeper's answer to CloseWhenIdle in the shape that the server's
// inbox accepts (item X4 of the interactive parity design).
func validAgentIdleClose(report *linkv1.AgentIdleClose) bool {
	return report != nil && validAgentIdentity(report.GetAgentId(), report.GetStartId(), report.GetRunId()) &&
		report.GetWriterFence() != 0 && report.GetWriterFence() <= 1<<63-1 &&
		(report.GetOutcome() == linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_CLOSING ||
			report.GetOutcome() == linkv1.IdleCloseOutcome_IDLE_CLOSE_OUTCOME_NOT_IDLE)
}
