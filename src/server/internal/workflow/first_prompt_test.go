package workflow

import (
	"strings"
	"testing"
)

// Issue 1894. The first input of a project's lead is the goal, a blank line and the steps of the
// project's phase. Nothing is cut: the largest goal whose whole input fits the limit of a start's
// goal is accepted, and a goal one byte longer is refused.
func TestFirstPrompt(t *testing.T) {
	t.Parallel()
	if got, ok := FirstPrompt("Goal.", "Steps."); !ok || got != "Goal.\n\nSteps." {
		t.Fatalf("The first prompt is %q (%t), want the goal, a blank line and the steps.", got, ok)
	}
	const steps = "The project entered 1 Define.\n\nThe steps of 1 Define:\nWrite the end result."
	largest := strings.Repeat("g", MaxStepsMessageBytes-len(steps)-2)
	if got, ok := FirstPrompt(largest, steps); !ok || len(got) != MaxStepsMessageBytes || !strings.HasSuffix(got, steps) {
		t.Fatalf("The largest goal that fits gave %d bytes (%t), want the whole input of %d bytes.", len(got), ok, MaxStepsMessageBytes)
	}
	if _, ok := FirstPrompt(largest+"g", steps); ok {
		t.Fatal("A goal one byte longer than the largest that fits was accepted.")
	}
}
