package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// firstPhaseHeading begins the part of a new lead's first prompt that holds the steps of the
// project's first phase. The server writes the goal, a blank line, and then that message.
const firstPhaseHeading = "\n\nThe project entered "

// currentPhaseHeading begins the part of a fresh session's first input that holds the steps of
// the phase that the lead's project is in now (issue 1894, review round 1).
const currentPhaseHeading = "\n\nThe project is in "

// goalPart returns the goal's part of a project lead's opening input: a new lead's first prompt,
// or the first input of a fresh session. The lead hears its goal and the steps of its project's
// phase in that one input. It is used only where such an opening input is checked; every other
// prompt, item and task is compared whole.
func goalPart(prompt string) string {
	for _, heading := range []string{firstPhaseHeading, currentPhaseHeading} {
		if goal, _, found := strings.Cut(prompt, heading); found {
			return goal
		}
	}
	return prompt
}

// openingGoal returns the goal's part of a project lead's start that opens a session, and the
// whole goal of any other start: a worker's task, a team lead's task, and a start that resumes a
// saved session.
func openingGoal(start *linkv1.StartAgent) string {
	if start.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD || start.ResumeSessionId != nil {
		return start.GetGoal()
	}
	return goalPart(start.GetGoal())
}

// openingPrompts returns the prompts of a start that opened a project lead's session: the goal's
// part of its opening input, and every later prompt whole.
func openingPrompts(t *testing.T, journal []sprintSixFrame) []string {
	t.Helper()
	var prompts []string
	for i, frame := range sprintSixCalls(journal, "session/prompt") {
		if text := frame.text(t); i > 0 {
			prompts = append(prompts, text)
		} else {
			prompts = append(prompts, goalPart(text))
		}
	}
	return prompts
}

// requireFirstPhaseSteps fails unless a new lead's first prompt is its goal, a blank line, and the
// message that the project entered the phase, which holds the phase's steps once.
func requireFirstPhaseSteps(t *testing.T, prompt, goal, phaseName, steps string) {
	t.Helper()
	rest, found := strings.CutPrefix(prompt, goal+firstPhaseHeading+phaseName+".")
	if !found || strings.Count(prompt, firstPhaseHeading) != 1 || strings.Count(rest, steps) != 1 {
		t.Fatalf("The lead's first prompt is %q, want the goal %q and then the steps of %s once.", prompt, goal, phaseName)
	}
}
