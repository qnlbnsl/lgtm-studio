package board

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Issue 1894. A new project enters the first project phase of its workflow in the write that
// creates it, and EnterFirstPhase returns the message of that phase's steps, which a move into the
// phase sends too. The lead is told nothing more, and its first write finds the project in that
// phase.
func TestNewProjectEntersItsFirstPhase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	shipped := workflow.Shipped().Workflow
	define := workflow.FirstPhase(shipped, webv1.PhaseScope_PHASE_SCOPE_PROJECT)
	steps := workflow.StepsMessage(shipped, define.GetId(), "The project entered "+define.GetName()+".")
	if got := f.steps["p1"]; got != steps {
		t.Fatalf("p1's lead hears %q, want the steps of %s.", got, define.GetName())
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
		t.Fatalf("The lead was told %q, want nothing beyond its first input.", f.told)
	}
}

// addProject stores a project of a repository with its lead, as the Projects part does.
func (f *fixture) addProject(projectID, repositoryID, leadID string) {
	f.t.Helper()
	f.write("The project could not be stored", func(ctx context.Context, tx *store.Tx) error {
		// The repository has its letters and the project its code, as the Projects part assigns them.
		if _, err := tx.Exec(ctx, "INSERT INTO repositories VALUES ($1, 'NW') ON CONFLICT (id) DO NOTHING", repositoryID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, machine_id, lead_agent_id, code) VALUES ($1, $2, 'm1', $3, 'C07')`,
			projectID, repositoryID, leadID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO agents VALUES ($1, $2, 'm1', 'Project lead', 'lead', NULL, 'claude-code', 'opus', 'high', 'idle')`, leadID, projectID)
		return err
	})
}

// stageFeed counts the changes of a project's stage that the feed holds.
func (f *fixture) stageFeed(projectID string) int {
	f.t.Helper()
	var count int
	f.write("The feed could not be read", func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM feed WHERE topic IN ($1, $2) AND key = $3",
			topicProjectStages, topicEveryProjectStage, projectID).Scan(&count)
	})
	return count
}

// Issue 1894, review round 1, finding 8. The entry into the first phase records no change of the
// feed, so a start that is refused after it publishes nothing. FirstStartQueued records both
// changes of the stage, and the phase of the start's opening turn.
func TestStageChangesFollowTheQueuedStart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.addProject("p3", "r1", "lead-3")
	f.write("The project could not enter its first phase", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.board.EnterFirstPhase(ctx, tx, "p3")
		return err
	})
	if got := f.stageFeed("p3"); got != 0 {
		t.Fatalf("The entry into the first phase recorded %d changes of the stage, want none before the start is queued.", got)
	}
	f.write("The start could not be queued", func(ctx context.Context, tx *store.Tx) error {
		return f.board.FirstStartQueued(ctx, tx, "p3", "lead-3", "start-3", 1)
	})
	if got := f.stageFeed("p3"); got != 2 {
		t.Fatalf("The queued start recorded %d changes of the stage, want one for each watch of stages.", got)
	}
}

// Issue 1894, review round 1, finding 5. The opening turn of a lead's first start counts in the
// phase that was current when the start was queued, also when the project moved before the start
// reported. A later turn counts in the project's phase as it is then.
func TestOpeningTurnKeepsItsQueuedPhase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("The start could not be queued", func(ctx context.Context, tx *store.Tx) error {
		return f.board.FirstStartQueued(ctx, tx, "p1", lead, "start-1", 1)
	})
	f.leaveDefine(lead)
	stage := func(startID string, turn int64) string {
		t.Helper()
		var got string
		f.write("The turn's stage could not be read", func(ctx context.Context, tx *store.Tx) error {
			var err error
			got, err = TurnStage(ctx, tx, lead, startID, turn)
			return err
		})
		return got
	}
	if got := stage("start-1", 1); got != "define" {
		t.Errorf("The opening turn of the first start begins in %q, want define, where it was queued.", got)
	}
	if got := stage("start-1", 2); got != "design" {
		t.Errorf("A later turn of the first start begins in %q, want the project's phase design.", got)
	}
	if got := stage("start-2", 1); got != "design" {
		t.Errorf("The opening turn of another start begins in %q, want the project's phase design.", got)
	}
}

// sprintOnlyWorkflow returns the shipped workflow without its project phases and their moves.
func sprintOnlyWorkflow(t *testing.T) []byte {
	t.Helper()
	w := proto.CloneOf(workflow.Shipped().Workflow)
	w.Name = "Sprints only"
	kept := map[string]bool{}
	var phases []*webv1.WorkflowPhase
	for _, phase := range w.GetPhases() {
		if phase.GetScope() == webv1.PhaseScope_PHASE_SCOPE_SPRINT {
			phases = append(phases, phase)
			kept[phase.GetId()] = true
		}
	}
	w.Phases = phases
	var moves []*webv1.WorkflowMove
	for _, move := range w.GetMoves() {
		if kept[move.GetFromPhaseId()] && kept[move.GetToPhaseId()] {
			moves = append(moves, move)
		}
	}
	w.Moves = moves
	body, err := protojson.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workflow.Parse(body); err != nil {
		t.Fatalf("The workflow with sprint phases only is not valid: %v", err)
	}
	return body
}

// Issue 1894, review round 1, finding 3. A project made under a workflow without a project phase
// has no stage, and that stays valid. When its workflow has a project phase later, because the
// repository's file was removed, the project enters that workflow's first project phase at its
// lead's next Board write, and the lead hears the phase's steps then.
func TestLateEntryAfterTheWorkflowGainsAProjectPhase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	file, _ := workflow.RepositoryFile("r3")
	path := filepath.Join(f.folder, file)
	if err := os.WriteFile(path, sprintOnlyWorkflow(t), 0o644); err != nil {
		t.Fatal(err)
	}
	f.addProject("p3", "r3", "lead-3")
	f.write("The project could not be created", func(ctx context.Context, tx *store.Tx) error {
		steps, err := f.board.EnterFirstPhase(ctx, tx, "p3")
		if err == nil && steps != nil {
			t.Errorf("A project under a workflow without a project phase hears %q, want no steps.", steps.GetText())
		}
		return err
	})
	statement := &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "The owner signs in."}}}
	refused(f, "An end result without a project phase", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
		func(ctx context.Context, tx *store.Tx) (*linkv1.WriteEndResultResult, error) {
			return f.board.WriteEndResult(ctx, tx, "lead-3", statement)
		})
	if got := f.stage("p3"); got != nil {
		t.Fatalf("The project has the stage %v under a workflow without a project phase, want none.", got)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, err := f.writeEndResult("lead-3", statement); err != nil {
		t.Fatalf("The end result under the shipped workflow was refused: %v", err)
	}
	if got := f.stage("p3"); got.GetPhaseId() != "define" {
		t.Fatalf("After the workflow gained a project phase the project's stage is %v, want define.", got)
	}
	if len(f.told) != 1 || !strings.HasPrefix(f.told[0], "lead-3: The project entered 1 Define.\n\nThe steps of 1 Define:") {
		t.Fatalf("The lead was told %q, want the steps of 1 Define once.", f.told)
	}
}

// Issue 1894, review round 1, finding 2. A project lead that opens a fresh session hears the steps
// of the phase that its project is in now, from the project's kept workflow. Any other agent hears
// none.
func TestOpeningStepsFollowTheProjectsPhase(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var phase string
	steps := func(agentID string) string {
		t.Helper()
		var got *webv1.PhaseSteps
		f.write("The opening steps could not be read", func(ctx context.Context, tx *store.Tx) error {
			var err error
			got, err = f.board.OpeningSteps(ctx, tx, agentID)
			return err
		})
		phase = got.GetPhaseName()
		return got.GetText()
	}
	shipped := workflow.Shipped().Workflow
	if got, want := steps(lead), workflow.StepsMessage(shipped, "define", "The project is in 1 Define."); got != want || phase != "1 Define" {
		t.Errorf("The lead in 1 Define hears %q of the phase %q, want %q of 1 Define.", got, phase, want)
	}
	if got := steps(builder1); got != "" {
		t.Errorf("A builder hears %q, want no steps.", got)
	}
	f.leaveDefine(lead)
	design := workflow.Phase(shipped, "design")
	if got, want := steps(lead), workflow.StepsMessage(shipped, "design", "The project is in "+design.GetName()+"."); got != want || phase != design.GetName() {
		t.Errorf("The lead in 2 Design hears %q of the phase %q, want %q.", got, phase, want)
	}
}
