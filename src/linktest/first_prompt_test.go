package linktest

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// firstPhaseHeading begins the part of a new lead's first prompt that holds the steps of the
// project's first phase. The server writes the goal, a blank line, and then that message.
const firstPhaseHeading = "\n\nThe project entered "

// goalPart returns the goal's part of a first prompt. A new project's lead hears its goal and the
// steps of the project's first phase in one input (issue 1894). Every other prompt is returned
// whole.
func goalPart(prompt string) string {
	goal, _, _ := strings.Cut(prompt, firstPhaseHeading)
	return goal
}

// startGoal returns the goal's part of a start's goal field.
func startGoal(start *linkv1.StartAgent) string { return goalPart(start.GetGoal()) }

// requireFirstPhaseSteps fails unless a new lead's first prompt is its goal, a blank line, and the
// message that the project entered the phase, which holds the phase's steps once.
func requireFirstPhaseSteps(t *testing.T, prompt, goal, phaseName, steps string) {
	t.Helper()
	rest, found := strings.CutPrefix(prompt, goal+firstPhaseHeading+phaseName+".")
	if !found || strings.Count(prompt, firstPhaseHeading) != 1 || strings.Count(rest, steps) != 1 {
		t.Fatalf("The lead's first prompt is %q, want the goal %q and then the steps of %s once.", prompt, goal, phaseName)
	}
}
