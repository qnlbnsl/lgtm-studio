package board

import (
	"context"
	"errors"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

func (f *fixture) leadMove(sprintID, to string, usersCannotSee bool) error {
	f.t.Helper()
	_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.MoveSprintResult, error) {
		return f.board.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: sprintID, ToPhaseId: to, UsersCannotSee: usersCannotSee})
	})
	return err
}

func (f *fixture) lastTold() string {
	f.t.Helper()
	if len(f.told) == 0 {
		f.t.Fatal("The lead was told nothing.")
	}
	return f.told[len(f.told)-1]
}

func (f *fixture) sprint(projectID, id string) *webv1.Sprint {
	f.t.Helper()
	for _, s := range f.sprints(projectID) {
		if s.GetId() == id {
			return s
		}
	}
	f.t.Fatalf("The sprint %s was not found.", id)
	return nil
}

func gateRefusal(err error) string {
	var refusal *Refusal
	if errors.As(err, &refusal) && refusal.Kind == linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET {
		return refusal.Sentence
	}
	return ""
}

// LB1 and LB2 on the server: the lead's move out of 4 Build waits for every task, and its move
// from 7 Hand over to Done needs a fix sprint and the lead's statement. The owner moves past an
// unmet gate only with the override, which the output records. Each phase that a sprint enters
// sends the lead the steps of that phase.
func TestGatedMoves(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	sprint := f.plan(lead, "Gates").GetSprintId()
	if told := f.lastTold(); !strings.Contains(told, "Sprint 1, Gates, was planned in 3 Plan.") ||
		!strings.Contains(told, "Teams started -> Plan read: Read the plan") {
		t.Errorf("The lead was told on planning:\n%s", told)
	}
	gate := build("the gate", []string{"gate.go"})
	gate.Kind = linkv1.TaskKind_TASK_KIND_OTHER
	task := f.add(sprint, gate)[0].GetTaskId()
	if err := f.leadMove(sprint, "build", false); err != nil {
		t.Fatalf("The move to 4 Build failed: %v", err)
	}
	if told := f.lastTold(); !strings.Contains(told, "Sprint 1, Gates, entered 4 Build.") ||
		!strings.Contains(told, "Block: Build subitems") || strings.Contains(told, "Teams started -> Plan read") {
		t.Errorf("The lead was told on entering 4 Build:\n%s", told)
	}

	if _, err := f.claim(builder1, nil); err != nil {
		t.Fatal(err)
	}
	if sentence := gateRefusal(f.leadMove(sprint, "verify", false)); !strings.Contains(sentence, "1 task of the sprint is not done") {
		t.Errorf("The move out of 4 Build with a claimed task was refused with %q, want \"gate not met\".", sentence)
	}
	var toVerify *webv1.GateState
	for _, move := range f.sprint("p1", sprint).GetNextMoves() {
		if move.GetToPhaseId() == "verify" {
			toVerify = move
		}
	}
	if toVerify.GetGate() != workflow.GateTasksDone || toVerify.GetMet() || toVerify.GetSentence() == "" {
		t.Errorf("The next move to 5 Verify shows %v, want the unmet gate tasks_done with a sentence.", toVerify)
	}
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built."})
	if sentence := gateRefusal(f.leadMove(sprint, "verify", false)); sentence == "" {
		t.Fatal("The sprint left Build before the other task passed review.")
	}
	f.passReview(task)
	for _, to := range []string{"verify", "review", "handover"} {
		if err := f.leadMove(sprint, to, false); err != nil {
			t.Fatalf("The lead's move to %s failed: %v", to, err)
		}
	}
	if sentence := gateRefusal(f.leadMove(sprint, "done", true)); !strings.Contains(sentence, "not a fix sprint") {
		t.Errorf("The lead's move to Done of a sprint that is not a fix sprint was refused with %q.", sentence)
	}

	// A fix sprint needs a reason, and its lead moves it to Done by stating that no person using the
	// product would notice the change.
	refused(f, "A fix sprint without a reason", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
			return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Fix", Goal: "Fix it.", Fix: true})
		})
	reason := "The label is off by one."
	fix := must(f, "plan_sprint of a fix sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Fix", Goal: "Fix it.", Fix: true, FixReason: &reason})
	}).GetSprintId()
	if s := f.sprint("p1", fix); !s.GetFix() || s.GetFixReason() != reason {
		t.Errorf("The fix sprint shows fix %t and reason %q.", s.GetFix(), s.GetFixReason())
	}
	for _, to := range []string{"build", "verify", "review", "handover"} {
		if err := f.leadMove(fix, to, false); err != nil {
			t.Fatalf("The fix sprint's move to %s failed: %v", to, err)
		}
	}
	if sentence := gateRefusal(f.leadMove(fix, "done", false)); !strings.Contains(sentence, "must state") {
		t.Errorf("The fix sprint's move to Done without the statement was refused with %q.", sentence)
	}
	if err := f.leadMove(fix, "done", true); err != nil {
		t.Errorf("The fix sprint's move to Done with the statement failed: %v", err)
	}

	// The owner's move past an unmet gate needs the override, and the output records it.
	owned := f.plan(lead, "Owned").GetSprintId()
	f.add(owned, build("the owner's part", []string{"owned.go"}))
	ownerMove := func(to string, override bool) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerMoveSprint(ctx, tx, owned, to, override)
		})
		return err
	}
	if err := ownerMove("build", false); err != nil {
		t.Fatalf("The owner's move to 4 Build failed: %v", err)
	}
	var refusal ownerError
	if err := ownerMove("verify", false); !errors.As(err, &refusal) || refusal.code != connect.CodeFailedPrecondition ||
		!strings.Contains(refusal.sentence, "not done or dropped") {
		t.Errorf("The owner's move past an unmet gate without the override returned %v.", err)
	}
	if err := ownerMove("verify", true); err != nil {
		t.Fatalf("The owner's move with the override failed: %v", err)
	}
	outputs := f.sprint("p1", owned).GetOutputs()
	if len(outputs) != 1 || !outputs[0].GetGateOverridden() || !outputs[0].GetByOwner() || outputs[0].GetPhaseId() != "build" {
		t.Errorf("The overridden move recorded the outputs %v.", outputs)
	}
	if told := f.lastTold(); !strings.Contains(told, "The owner moved sprint 3, Owned, from 4 Build to 5 Verify.") ||
		!strings.Contains(told, "moved past a gate that was not met") || !strings.Contains(told, "Teams merged -> Tests on?") {
		t.Errorf("The lead was told on the owner's override:\n%s", told)
	}
}

// LB2: a sprint keeps the copy of the workflow of the moment it was planned. With a server file
// whose build steps differ, a new sprint's lead receives those steps, and an older sprint keeps
// the shipped steps.
func TestStepsFollowTheSprintsCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	old := f.plan(lead, "Old").GetSprintId()

	custom := proto.CloneOf(workflow.Shipped().Workflow)
	workflow.Phase(custom, "build").Steps = "Build it the owner's way.\n"
	workflowtest.Run(t, f.db, "p1", custom)
	f.board = New(f.db, nil, workflow.NewService(f.db))
	f.board.SetLeadMessages(func(_ context.Context, _ *store.Tx, _, leadID, text string) error {
		f.told = append(f.told, leadID+": "+text)
		return nil
	})
	fresh := f.plan(lead, "New").GetSprintId()

	if err := f.leadMove(fresh, "build", false); err != nil {
		t.Fatal(err)
	}
	if told := f.lastTold(); !strings.Contains(told, "Build it the owner's way.") || strings.Contains(told, "Block: Build subitems") {
		t.Errorf("The new sprint's lead was told:\n%s", told)
	}
	if err := f.leadMove(old, "build", false); err != nil {
		t.Fatal(err)
	}
	if told := f.lastTold(); strings.Contains(told, "Build it the owner's way.") || !strings.Contains(told, "Block: Build subitems") {
		t.Errorf("The old sprint's lead was told:\n%s", told)
	}
}

// The project moves between the project's phases: the owner's move out of 1 Define waits for the
// agreed end result, the project lead makes the moves that the workflow gives the lead, and the
// lead receives the steps of each phase that the project enters.
func TestProjectMoves(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	moveProject := func(callerID, to, out string) (*linkv1.MoveProjectResult, error) {
		return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.MoveProjectResult, error) {
			return f.board.MoveProject(ctx, tx, callerID, &linkv1.MoveProjectRequest{ToPhaseId: to, Output: out})
		})
	}
	ownerMove := func(to string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerMoveProject(ctx, tx, "p1", to)
		})
		return err
	}
	if _, err := moveProject(builder1, "design", ""); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD) {
		t.Errorf("A builder's move_project returned %v, want \"not the project lead\".", err)
	}
	if _, err := moveProject(lead, "design", ""); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_BY_OWNER) {
		t.Errorf("The lead's move out of 1 Define returned %v, want \"move by owner\".", err)
	}
	var refusal ownerError
	if err := ownerMove("design"); !errors.As(err, &refusal) || refusal.code != connect.CodeFailedPrecondition ||
		!strings.Contains(refusal.sentence, "not agreed the end result") {
		t.Errorf("The owner's move out of 1 Define before the agreement returned %v.", err)
	}
	f.write("The end result could not be agreed", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE project_stages SET end_result_agreed = true WHERE project_id = 'p1'")
		return err
	})
	if err := ownerMove("design"); err != nil {
		t.Fatalf("The owner's move after the agreement failed: %v", err)
	}
	if told := f.lastTold(); !strings.Contains(told, "The owner moved the project from 1 Define to 2 Design and teams.") ||
		!strings.Contains(told, "Change approved -> Screens change?") {
		t.Errorf("The lead was told on the owner's move:\n%s", told)
	}
	if _, err := moveProject(lead, "plan", ""); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_UNKNOWN) {
		t.Errorf("A move to a sprint phase returned %v, want \"move unknown\".", err)
	}
	result, err := moveProject(lead, "running", "No more sprints.")
	if err != nil || result.GetPhaseId() != "running" {
		t.Fatalf("The lead's move to 8 Keep running returned %v (%v).", result, err)
	}
	if told := f.lastTold(); !strings.Contains(told, "The project entered 8 Keep running.") || !strings.Contains(told, "Nightly run done") {
		t.Errorf("The lead was told on its own move:\n%s", told)
	}
	var stage *webv1.ProjectStage
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		stage, _, err = loadStage(ctx, tx, "p1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if stage.GetPhaseId() != "running" || len(stage.GetOutputs()) != 1 || stage.GetOutputs()[0].GetPhaseId() != "design" ||
		stage.GetOutputs()[0].GetText() != "No more sprints." || stage.GetOutputs()[0].GetByOwner() {
		t.Errorf("The project's stage is %v.", stage)
	}
}

func TestReviewClosedNeedsThisSprintsProductReview(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
		{Text: "A person can see the report."}, {Text: "No export.", Exclusion: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.write("Agree to the statements", func(ctx context.Context, tx *store.Tx) error {
		return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
	})
	f.leaveDefine(lead)
	plan := func(name string, number uint32) string {
		t.Helper()
		id := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
			return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: name, Goal: name, Statements: []uint32{number}})
		}).GetSprintId()
		for _, to := range []string{"build", "verify", "review"} {
			if err := f.leadMove(id, to, false); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	excluded := plan("Exclusion only", 2)
	if err := f.leadMove(excluded, "handover", false); err != nil {
		t.Fatal(err)
	}
	clean := plan("Clean", 1)
	waiting := plan("Waiting", 1)
	f.write("Record a product review and a plan review", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO review_series (id, project_id, sprint_id, kind, state)
VALUES ('clean', 'p1', $1, 2, 2), ('plan', 'p1', $2, 1, 2)`, clean, waiting)
		if err != nil {
			return err
		}
		candidate, err := ProductCandidate(ctx, tx, clean)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO review_rounds (series_id, number, mode, candidate_sha256, closed_at)
VALUES ('clean',1,1,$1,transaction_timestamp())`, candidate)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO tasks (id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner,series_id,round,verdict,completed_by_agent_id,summary)
VALUES ('verdict','p1',$1,1,'Review','Review reports.',3,'{}','{}','',1,'done',false,'clean',1,1,'reviewer-1','I opened the report.')`, clean)
		if err != nil {
			return err
		}
		// The reviewer received the current wording with the assignment.
		return recordWording(ctx, tx, "verdict", nil)
	})
	if err := f.leadMove(clean, "handover", false); err != nil {
		t.Fatal(err)
	}
	checks := f.sprint("p1", clean).GetAcceptance()
	if len(checks) != 1 || checks[0].GetVerifierAgentId() != "reviewer-1" || checks[0].GetState() != "verified" || checks[0].GetEvidence() != "I opened the report." {
		t.Fatalf("The product review lost its evidence on the sprint: %v", checks)
	}
	sentence := gateRefusal(f.leadMove(waiting, "handover", true))
	if !strings.Contains(sentence, "product review") {
		t.Fatalf("A plan review and another sprint's product review gave %q.", sentence)
	}
	var preview *webv1.GateState
	for _, move := range f.sprint("p1", waiting).GetNextMoves() {
		if move.GetGate() == workflow.GateReviewClosed {
			preview = move
		}
	}
	if preview.GetMet() || preview.GetSentence() != sentence {
		t.Fatalf("The preview %v disagrees with the refusal %q.", preview, sentence)
	}
	f.write("Accept the product review", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO review_series (id, project_id, sprint_id, kind, state)
VALUES ('accepted', 'p1', $1, 2, 5)`, waiting)
		if err != nil {
			return err
		}
		candidate, err := ProductCandidate(ctx, tx, waiting)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO review_rounds (series_id, number, mode, candidate_sha256, closed_at)
VALUES ('accepted',1,1,$1,transaction_timestamp())`, candidate)
		return err
	})
	// The owner ended the review. That is no evidence for a sprint without work.
	if sentence := gateRefusal(f.leadMove(waiting, "handover", false)); !strings.Contains(sentence, "E1") {
		t.Fatalf("A review that ended without a verdict moved a sprint without work: %q", sentence)
	}
	f.write("Finish the work, then end its review", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
INSERT INTO tasks (id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,complexity,state,added_by_owner)
VALUES ('work','p1',$1,1,'Report','Show the report.',4,'{}','{}','',1,'done',false)`, waiting); err != nil {
			return err
		}
		if err := recordWording(ctx, tx, "work", nil); err != nil {
			return err
		}
		candidate, err := ProductCandidate(ctx, tx, waiting)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE review_rounds SET candidate_sha256 = $1 WHERE series_id = 'accepted'", candidate)
		return err
	})
	if err := f.leadMove(waiting, "handover", false); err != nil {
		t.Fatal(err)
	}
}

func TestProjectCompletionNeedsCurrentDelivery(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
		return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
	})
	written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
		{Text: "Index every report."}, {Text: "Exclude exports.", Exclusion: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	f.write("Agree to the statements", func(ctx context.Context, tx *store.Tx) error {
		return f.board.AgreeEndResult(ctx, tx, "p1", written.GetRevision())
	})
	f.leaveDefine(lead)
	move := func(to string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.MoveProjectResult, error) {
			return f.board.MoveProject(ctx, tx, lead, &linkv1.MoveProjectRequest{ToPhaseId: to})
		})
		return err
	}
	if reason := gateRefusal(move("running")); !strings.Contains(reason, "E1") {
		t.Fatalf("An uncovered requirement returned %q.", reason)
	}
	_, err = call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
		return f.board.ownerMoveProject(ctx, tx, "p1", "running")
	})
	var owner ownerError
	if !errors.As(err, &owner) || owner.code != codeFailedPrecondition || !strings.Contains(owner.sentence, "E1") {
		t.Fatalf("An owner move past an uncovered requirement returned %v.", err)
	}
	id := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Reports", Goal: "Index reports.", Statements: []uint32{1}})
	}).GetSprintId()
	if reason := gateRefusal(move("running")); !strings.Contains(reason, "sprint 1") {
		t.Fatalf("An unfinished sprint returned %q.", reason)
	}
	spec := build("index", []string{"index.go"})
	spec.Kind = linkv1.TaskKind_TASK_KIND_OTHER
	task := f.add(id, spec)[0].GetTaskId()
	if _, err := f.claim(builder1, nil); err != nil {
		t.Fatal(err)
	}
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Indexed every report."})
	for _, to := range []string{"build", "verify", "review", "handover"} {
		if err := f.leadMove(id, to, false); err != nil {
			t.Fatal(err)
		}
	}
	must(f, "Complete the sprint", func(ctx context.Context, tx *store.Tx) (string, error) {
		if current, err := ProductReviewCurrent(ctx, tx, id); err != nil || current {
			t.Fatalf("The disabled review showed as verified (%t, %v).", current, err)
		}
		return f.board.ownerMoveSprint(ctx, tx, id, "done", false)
	})
	if err := move("running"); err != nil {
		t.Fatal(err)
	}
	if err := move("design"); err != nil {
		t.Fatal(err)
	}
	f.write("Change the requirement", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE end_result_statements SET revision=revision+1 WHERE project_id='p1' AND number=1")
		return err
	})
	if reason := gateRefusal(move("running")); !strings.Contains(reason, "E1") {
		t.Fatalf("A changed requirement reused the previous delivery (%q).", reason)
	}
}

func TestHandoverAndDoneBothRecheckTasks(t *testing.T) {
	t.Parallel()
	for _, to := range []string{"handover", "done"} {
		t.Run(to, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			id := f.plan(lead, "Late task").GetSprintId()
			for _, phase := range []string{"build", "verify", "review", "handover"} {
				if phase == to {
					break
				}
				if err := f.leadMove(id, phase, false); err != nil {
					t.Fatal(err)
				}
			}
			f.add(id, build("late change", []string{"late.go"}))
			for _, m := range f.sprint("p1", id).GetNextMoves() {
				if m.ToPhaseId == to && m.GetMet() {
					t.Fatal("The board offered completion with a queued task.")
				}
			}
			_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
				return f.board.ownerMoveSprint(ctx, tx, id, to, true)
			})
			var refusal ownerError
			if !errors.As(err, &refusal) || refusal.code != codeFailedPrecondition || !strings.Contains(refusal.sentence, "not done") {
				t.Fatalf("The owner's move past a queued task returned %v.", err)
			}
			if to == "handover" && !strings.Contains(gateRefusal(f.leadMove(id, to, false)), "not done") {
				t.Fatal("The lead bypassed the late task.")
			}
		})
	}
}

func TestProductEvidenceRejectsStaleIdentifiers(t *testing.T) {
	t.Parallel()
	checks := productChecks(&webv1.Sprint{Id: "sprint", Goal: "Find every report."}, nil, nil)
	if err := productEvidence(checks, "0123456789abcdef-1: The previous result passed."); err == nil {
		t.Fatal("A stale product check counted as a single prose summary.")
	}
	for _, empty := range []string{"Grade: 9/10", "**Verdict:** pass\nGrade: 9 out of 10\nFlags: none", "<evidence>", "The result: <observed evidence>"} {
		if err := productEvidence(checks, empty); err == nil {
			t.Errorf("%q counted as the result of a check.", empty)
		}
	}
	if err := productEvidence(checks, "I confirmed the search returned every report."); err != nil {
		t.Fatalf("The single prose check was rejected. %v", err)
	}
}

func TestLongProductReviewBriefKeepsAllKeys(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var statements []*linkv1.StatementSpec
	var numbers []uint32
	for i := 1; i <= 20; i++ {
		statements = append(statements, &linkv1.StatementSpec{Text: strings.Repeat("Search the current project. ", 60)})
		numbers = append(numbers, uint32(i))
	}
	written, err := f.writeEndResult(lead, &linkv1.WriteEndResultRequest{Statements: statements})
	if err != nil {
		t.Fatal(err)
	}
	f.write("Agree to the statements", func(ctx context.Context, tx *store.Tx) error {
		return f.board.AgreeEndResult(ctx, tx, "p1", written.Revision)
	})
	f.leaveDefine(lead)
	sprint := must(f, "Plan the sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{Name: "Search", Goal: "Search reports.", Statements: numbers})
	}).GetSprintId()
	spec := build("review", nil)
	spec.Kind = linkv1.TaskKind_TASK_KIND_REVIEW
	task := f.add(sprint, spec)[0].GetTaskId()
	f.write("Link the product review", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "INSERT INTO review_series (id,project_id,sprint_id,kind,state) VALUES ('product','p1',$1,2,1)", sprint); err != nil {
			return err
		}
		return JoinRound(ctx, tx, task, "product", 1)
	})
	brief := must(f, "Read the product review", func(ctx context.Context, tx *store.Tx) (string, error) {
		return Brief(ctx, tx, task)
	})
	if !strings.Contains(brief, "scope_after 0") {
		t.Fatal("The reviewer did not receive paging instructions for long statements.")
	}
	checks := f.sprint("p1", sprint).GetAcceptance()
	if len(checks) != len(numbers) {
		t.Fatalf("The sprint displayed %d checks for %d statements.", len(checks), len(numbers))
	}
	for _, c := range checks {
		if !strings.Contains(brief, c.Id) {
			t.Fatalf("The brief omitted product check %q.", c.Id)
		}
	}
}
