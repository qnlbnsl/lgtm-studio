package agents

import (
	"context"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	acpResumeMethod = "session/resume"
	acpLoadMethod   = "session/load"
	// acpResourceNotFound is the error of an adapter that cannot find the named session.
	acpResourceNotFound = -32002
	// acpResumedSessionLimit is the longest session identifier that StartAgent may name.
	acpResumedSessionLimit = 256
)

const acpSessionMissing = acpStartError(linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING)

// resumeWithoutTurn reports whether a start resumes a saved session without a message: the server's
// resume of an idle agent, or a keeper of the runner's current build after a handover. The agent supervisor
// resumes the session, writes nothing, and reports the start once the session is configured.
func resumeWithoutTurn(request *linkv1.StartAgent) bool {
	return request.GetResumeSessionId() != "" && strings.TrimSpace(request.GetGoal()) == "" ||
		request.ImportLead && request.WorktreeStartPoint != nil && !request.KeepCheckout && request.OpeningTurn == 0 && request.Goal == ""
}

// finishedTurn stands for the turn before the first message of a start that resumed without a turn.
// It has the number zero, it is finished, and its terminal report counts as numbered.
func finishedTurn() *runnerTurn {
	t := newRunnerTurn(0)
	t.finished = true
	close(t.numbered)
	return t
}

// reopen continues the saved session resume in directory, after initialize has read the
// adapter's capabilities. It uses session/resume when the adapter offers it, because a resume
// replays nothing. Otherwise it uses session/load. The session reader drops every update that
// arrives while no prompt waits, so the conversation that a load replays never reaches the
// thread, which the server already holds. An adapter that offers neither fails the start with
// other, and an adapter that cannot find the session fails it with session missing.
//
// The opening request asks for the same options as session/new, so that every later turn of a
// Claude Code session begins with its start report.
func (s *acpSession) reopen(ctx context.Context, harness, directory, resume string, choices *acpOpenedChoices) error {
	if !acpIdentifier(resume, acpResumedSessionLimit) {
		return acpSetupFailed
	}
	method := acpResumeMethod
	switch {
	case s.capabilities.Resume:
	case s.capabilities.Load:
		method = acpLoadMethod
	default:
		return acpSetupFailed
	}
	params, ok := s.sessionParams(directory).(map[string]any)
	if !ok {
		return acpSetupFailed
	}
	params["sessionId"] = resume
	// The answer holds the session's choices in either shape (acp_choices.go).
	return s.call(ctx, method, params, choices, s.checkDirectory)
}
