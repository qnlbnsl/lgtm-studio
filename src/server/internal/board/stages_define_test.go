package board

import (
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// A new project enters the first project phase of its workflow when the server makes its stage,
// and the project lead receives the steps of that phase then, once (finding m1 of the review of
// stage 1, part 3). Before the fix the lead heard the steps of a phase only after a move.
func TestNewProjectTellsTheStepsOfDefine(t *testing.T) {
	f := newFixture(t)
	define := workflow.Phase(workflow.Shipped().Workflow, "define")
	firstStep, _, _ := strings.Cut(define.GetSteps(), "\n")
	statement := &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "The owner signs in."}}}
	if _, err := f.writeEndResult(lead, statement); err != nil {
		t.Fatalf("The first end result was refused: %v", err)
	}
	if len(f.told) != 1 || !strings.HasPrefix(f.told[0], lead+": The project entered "+define.GetName()+".") ||
		!strings.Contains(f.told[0], firstStep) {
		t.Fatalf("After the project's first write the lead was told %q, want the steps of %s once.", f.told, define.GetName())
	}
	if _, err := f.writeEndResult(lead, statement); err != nil {
		t.Fatalf("The second end result was refused: %v", err)
	}
	if len(f.told) != 1 {
		t.Fatalf("After the second write the lead was told %d messages, want the one of %s.", len(f.told), define.GetName())
	}
}
