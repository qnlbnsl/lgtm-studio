package workflow

import (
	"strings"
	"testing"
)

// Issue 1894. The first prompt of a new project's lead is the goal, a blank line and the steps of
// the project's first phase. A goal at the limit of a start's goal keeps all its text, and the
// steps are cut.
func TestFirstPrompt(t *testing.T) {
	if got := FirstPrompt("Goal.", "Steps."); got != "Goal.\n\nSteps." {
		t.Fatalf("The first prompt is %q, want the goal, a blank line and the steps.", got)
	}
	goal := strings.Repeat("é", MaxStepsMessageBytes/2)
	if got := FirstPrompt(goal, "The project entered 1 Define."); got != goal {
		t.Fatalf("The first prompt of a goal at the limit has %d bytes, want the goal's %d.", len(got), len(goal))
	}
}
