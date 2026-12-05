package board

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Issue 1894. A new project enters the first project phase of its workflow in the write that
// creates it, and its lead's first prompt is the goal and then the steps of that phase, in the
// message that a move into the phase sends. The lead is told nothing more, and its first write
// finds the project in that phase.
func TestNewProjectEntersItsFirstPhase(t *testing.T) {
	f := newFixture(t)
	shipped := workflow.Shipped().Workflow
	define := workflow.FirstPhase(shipped, webv1.PhaseScope_PHASE_SCOPE_PROJECT)
	steps := workflow.StepsMessage(shipped, define.GetId(), "The project entered "+define.GetName()+".")
	if got := f.prompts["p1"]; got != "The goal of p1.\n\n"+steps {
		t.Fatalf("The first prompt of p1's lead is %q, want the goal and then the steps of %s.", got, define.GetName())
	}
	var stage stageRow
	var found bool
	f.write("The stage could not be read", func(ctx context.Context, tx *store.Tx) error {
		var err error
		stage, found, err = readStage(ctx, tx, "p1")
		return err
	})
	if !found || stage.PhaseID != define.GetId() || stage.Agreed {
		t.Fatalf("The new project's stage is %+v (found %t), want %s without an agreement.", stage, found, define.GetId())
	}
	statement := &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "The owner signs in."}}}
	if _, err := f.writeEndResult(lead, statement); err != nil {
		t.Fatalf("The first end result was refused: %v", err)
	}
	if len(f.told) != 0 {
		t.Fatalf("The lead was told %q, want nothing beyond its first prompt.", f.told)
	}
}
