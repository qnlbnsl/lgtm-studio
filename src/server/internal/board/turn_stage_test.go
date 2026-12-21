package board

import (
	"context"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// TestTurnStage covers finding M2 of review s1-conform-account-usage. A turn begins in the phase of
// the sprint whose task its agent holds, or else in the phase of the agent's project. A project
// has its phase from the write that created it, so the first turns begin in 1 Define (issue 1894).
func TestTurnStage(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	stage := func(agentID string) string {
		t.Helper()
		var got string
		f.write("The stage could not be read", func(ctx context.Context, tx *store.Tx) error {
			var err error
			got, err = TurnStage(ctx, tx, agentID, "start-of-"+agentID, 2)
			return err
		})
		return got
	}
	if got := stage(builder1); got != "define" {
		t.Errorf("A turn before the project's first write begins in %q, want define.", got)
	}

	sprint := f.plan(lead, "Stages").GetSprintId()
	var project stageRow
	f.write("The project's phase could not be read", func(ctx context.Context, tx *store.Tx) error {
		var err error
		project, _, err = readStage(ctx, tx, "p1")
		return err
	})
	if project.PhaseID == "" {
		t.Fatal("The project has no phase after planning.")
	}
	if got := stage(lead); got != project.PhaseID {
		t.Errorf("The lead's turn begins in %q, want the project's phase %q.", got, project.PhaseID)
	}
	task := f.add(sprint, build("the stage", []string{"stage.go"}))[0].GetTaskId()
	if err := f.leadMove(sprint, "build", false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.claim(builder1, &task); err != nil {
		t.Fatal(err)
	}
	if got := stage(builder1); got != "build" {
		t.Errorf("The turn of a builder that holds a task of a sprint in 4 Build begins in %q, want build.", got)
	}
	if got := stage("builder-2"); got != project.PhaseID {
		t.Errorf("The turn of a builder without a task begins in %q, want the project's phase %q.", got, project.PhaseID)
	}
}
