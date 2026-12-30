package reviews

import (
	"context"
	"errors"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const lead = "lead-1"

var reviewers = []string{"reviewer-1", "reviewer-2", "reviewer-3"}

type fixture struct {
	t       *testing.T
	db      *store.Store
	work    *board.Board
	reviews *Reviews
	told    []string
	added   int
}

// newFixture migrates the Workflow and Board parts over stand-ins of the tables of the Projects
// and Agents parts. Project p1 has a lead and three reviewers. The lead wrote an end result of four
// statements, and the owner agreed it.
func newFixture(t *testing.T) *fixture {
	return newFixtureAt(t, board.Migrations())
}

func newFixtureAt(t *testing.T, migrations store.Migrations) *fixture {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "reviews"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	return fixtureWithDatabase(t, db, migrations)
}

func fixtureWithDatabase(t *testing.T, db *store.Store, migrations store.Migrations) *fixture {
	t.Helper()
	t.Cleanup(db.Close)
	f := &fixture{t: t, db: db}
	f.write("The stand-in tables could not be made", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    goal text NOT NULL DEFAULT 'The goal of the project.', deleted boolean NOT NULL DEFAULT false, import_request_id text, kind text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL);
INSERT INTO projects (id, repository_id, machine_id, lead_agent_id) VALUES ('p1', 'r1', 'm1', 'lead-1');
INSERT INTO agents VALUES
    ('lead-1', 'p1', 'm1', 'Project lead', 'lead', NULL, 'claude', 'opus', 'high', 'working'),
    ('reviewer-1', 'p1', 'm1', 'Reviewer 1', 'reviewer', 'lead-1', 'codex', 'gpt', 'high', 'working'),
    ('reviewer-2', 'p1', 'm1', 'Reviewer 2', 'reviewer', 'lead-1', 'claude', 'opus', 'high', 'working'),
    ('reviewer-3', 'p1', 'm1', 'Reviewer 3', 'reviewer', 'lead-1', 'codex', 'gpt', 'high', 'working');
ALTER TABLE agents ADD COLUMN resume_mark text;
ALTER TABLE agents ADD COLUMN observed_model_id text;
ALTER TABLE agents ADD COLUMN finished_start text;
ALTER TABLE agents ADD COLUMN sign_in_renewal text;
CREATE TABLE project_pauses (project_id text, team_id text, paused_at timestamptz, by_agent_id text)`)
		return err
	})
	if err := db.Migrate(t.Context(), workflow.Migrations(), roles.Migrations(), migrations); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	f.work = board.New(db, nil, workflow.NewService(db))
	f.work.SetLeadMessages(func(_ context.Context, _ *store.Tx, _, leadID, text string) error {
		f.told = append(f.told, leadID+": "+text)
		return nil
	})
	f.reviews = New(db, f.work)
	// The project enters 1 Define as the write that creates a project makes it enter (issue 1894).
	f.write("The project could not enter 1 Define", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.work.EnterFirstPhase(ctx, tx, "p1")
		return err
	})
	must(f, "The end result could not be written", func(ctx context.Context, tx *store.Tx) (*linkv1.WriteEndResultResult, error) {
		return f.work.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
			{Text: "The owner signs in with a password."}, {Text: "The board shows every sprint."},
			{Text: "A review stops when a statement is stuck."}, {Text: "The website works on a phone."},
		}})
	})
	f.write("The end result could not be agreed", func(ctx context.Context, tx *store.Tx) error {
		return f.work.AgreeEndResult(ctx, tx, "p1", 1)
	})
	return f
}

func (f *fixture) write(what string, run func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), run); err != nil {
		f.t.Fatalf("%s: %v", what, err)
	}
}

// call runs one call of a tool in its own write. A refusal commits, as a tool's refusal does.
func call[T any](f *fixture, run func(context.Context, *store.Tx) (T, error)) (T, error) {
	f.t.Helper()
	var result T
	var callErr error
	err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		result, callErr = run(ctx, tx)
		var refusal *board.Refusal
		if errors.As(callErr, &refusal) {
			return nil
		}
		return callErr
	})
	if callErr == nil && err != nil {
		f.t.Fatalf("The write failed: %v", err)
	}
	return result, callErr
}

func must[T any](f *fixture, what string, run func(context.Context, *store.Tx) (T, error)) T {
	f.t.Helper()
	result, err := call(f, run)
	if err != nil {
		f.t.Fatalf("%s: %v", what, err)
	}
	return result
}

func refused[T any](f *fixture, what string, kind linkv1.ToolRefusalKind, run func(context.Context, *store.Tx) (T, error)) string {
	f.t.Helper()
	_, err := call(f, run)
	var refusal *board.Refusal
	if !errors.As(err, &refusal) || refusal.Kind != kind || refusal.Sentence == "" {
		f.t.Fatalf("%s: got %v, want the refusal %s.", what, err, kind)
	}
	return refusal.Sentence
}

func (f *fixture) plan() string {
	f.t.Helper()
	planned := must(f, "plan_sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		if _, err := f.work.WriteEndResult(ctx, tx, lead, &linkv1.WriteEndResultRequest{ScreensChange: new(bool)}); err != nil {
			return nil, err
		}
		return f.work.PlanSprint(ctx, tx, lead, &linkv1.PlanSprintRequest{
			Name: "Reviews", Goal: "Review the work.", Plan: "Build the reviews.\nShow the stuck card.",
		})
	})
	return planned.GetSprintId()
}

func (f *fixture) start(sprintID string, kind linkv1.ReviewSeriesKind) *linkv1.StartReviewRoundResult {
	f.t.Helper()
	return must(f, "start_review_round", func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
		return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprintID, Kind: kind})
	})
}

// addReview adds a review task to the sprint, as the Teams part does for add_tasks, and gives it to
// a reviewer.
func (f *fixture) addReview(sprintID, reviewer string) string {
	f.t.Helper()
	f.added++
	added := must(f, "add_tasks", func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		result, err := f.work.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprintID, Tasks: []*linkv1.TaskSpec{{
			Title: "Lens " + reviewer, Brief: "Review the plan through one lens.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		}}})
		if err != nil {
			return nil, err
		}
		return result, JoinOpenRound(ctx, tx, []string{result.GetTasks()[0].GetTaskId()})
	})
	taskID := added.GetTasks()[0].GetTaskId()
	must(f, "assign_task", func(ctx context.Context, tx *store.Tx) (board.Assigned, error) {
		return f.work.AssignTask(ctx, tx, lead, &linkv1.AssignTaskRequest{TaskId: taskID, WorkerId: reviewer})
	})
	return taskID
}

// evidence returns a line for each check that the brief of a review names. A plan review names none.
func (f *fixture) evidence(taskID string) string {
	f.t.Helper()
	brief := must(f, "read the brief", func(ctx context.Context, tx *store.Tx) (string, error) { return board.Brief(ctx, tx, taskID) })
	lines := ""
	for line := range strings.Lines(brief) {
		if check, _, ok := strings.Cut(line, ": "+acceptance.Placeholder); ok && check != "<identifier>" {
			lines += "\n" + check + ": Observed the expected result."
		}
	}
	return lines
}

// finish finishes a review task with findings, as the Teams part does for finish_task.
func (f *fixture) finish(reviewer, taskID string, findings ...*linkv1.Finding) error {
	f.t.Helper()
	evidence := f.evidence(taskID)
	_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		req := &linkv1.FinishTaskRequest{TaskId: taskID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
			Summary: "Reviewed." + evidence, Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Findings: findings}
		finish, err := CheckFinish(ctx, tx, reviewer, req)
		if err != nil {
			return nil, err
		}
		result, err := f.work.FinishTask(ctx, tx, reviewer, req)
		if err != nil {
			return nil, err
		}
		return result, finish.Save(ctx, tx)
	})
	return err
}

// round runs one round: each reviewer gets a review task of the round and finishes it with its
// findings.
func (f *fixture) round(sprintID string, findings ...[]*linkv1.Finding) {
	f.t.Helper()
	for i, found := range findings {
		taskID := f.addReview(sprintID, reviewers[i])
		if err := f.finish(reviewers[i], taskID, found...); err != nil {
			f.t.Fatalf("The review of %s could not finish: %v", reviewers[i], err)
		}
	}
}

func (f *fixture) close(seriesID string, round uint32, repeats ...[]string) *linkv1.CloseReviewRoundResult {
	f.t.Helper()
	req := &linkv1.CloseReviewRoundRequest{SeriesId: seriesID, Round: round}
	for _, group := range repeats {
		req.Repeats = append(req.Repeats, &linkv1.FindingGroup{FindingIds: group})
	}
	return must(f, "close_review_round", func(ctx context.Context, tx *store.Tx) (*linkv1.CloseReviewRoundResult, error) {
		return f.reviews.CloseRound(ctx, tx, lead, req)
	})
}

func (f *fixture) series(id string) *webv1.ReviewSeries {
	f.t.Helper()
	var record *webv1.ReviewSeries
	err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		record, _, err = loadSeries(ctx, tx, id)
		return err
	})
	if err != nil || record == nil {
		f.t.Fatalf("The series could not be read: %v", err)
	}
	return record
}

func plan(statement string, severity linkv1.FindingSeverity) *linkv1.Finding {
	return &linkv1.Finding{Statement: statement, Severity: severity, Text: "A finding about " + statement + "."}
}

func product(statement string, risk uint32) *linkv1.Finding {
	return &linkv1.Finding{Statement: statement, RiskScore: proto.Uint32(risk), Text: "A risk in " + statement + "."}
}

const (
	minor   = linkv1.FindingSeverity_FINDING_SEVERITY_MINOR
	major   = linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR
	blocker = linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER
	planK   = linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN
	prodK   = linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT
)

func (f *fixture) moveSprint(sprintID, to string) error {
	_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.MoveSprintResult, error) {
		return f.work.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: sprintID, ToPhaseId: to})
	})
	return err
}

// LC1: product rounds 1 to 3 open as full reviews. Round 4 is refused while no blocker or major is open,
// and opens for blockers and majors when one is. Round 5 is refused until the owner approves it.
// The owner's "stop and go on" ends the series as accepted, and review_closed is met.
func TestRoundsFollowTheBuildLoop(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()

	// A major remains visible but does not trigger another plan review.
	first := f.start(sprintID, planK)
	if first.GetRound() != 1 || first.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL {
		t.Fatalf("The plan review opened as %v, want a full round 1.", first)
	}
	f.round(sprintID, []*linkv1.Finding{plan("E1", major)})
	if state := f.close(first.GetSeriesId(), 1).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN {
		t.Fatalf("The plan review closed as %s, want clean.", state)
	}
	f.startRefused(sprintID, planK, nil, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN, "a major alone")
	f.startRefused(sprintID, planK, proto.String("Reword E1."), linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REVIEW_CLEAN, "a wording change")

	// The sprint goes to 6 Review, where its product review keeps majors open into round 4.
	for _, to := range []string{"build", "verify", "review"} {
		if err := f.moveSprint(sprintID, to); err != nil {
			t.Fatalf("The move to %s was refused: %v", to, err)
		}
	}
	var seriesID string
	for i, statement := range []string{"E1", "E2", "E3"} {
		opened := f.start(sprintID, prodK)
		if opened.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL || opened.PlanBytes != nil || opened.PlanGrowthWarning != nil {
			t.Fatalf("Product round %d opened as %v, want a full review without a plan measurement.", i+1, opened)
		}
		seriesID = opened.GetSeriesId()
		f.round(sprintID, []*linkv1.Finding{product(statement, 200), product("E4", 20)})
		if state := f.close(seriesID, uint32(i+1)).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_OPEN {
			t.Fatalf("Product round %d closed as %s, want open.", i+1, state)
		}
	}
	fourth := f.start(sprintID, prodK)
	if fourth.GetRound() != 4 || fourth.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_AND_MAJORS {
		t.Fatalf("Round 4 opened as %v, want blockers and majors.", fourth)
	}
	f.round(sprintID, []*linkv1.Finding{product("E4", 450)})
	if state := f.close(seriesID, 4).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL {
		t.Fatalf("Round 4 closed as %s, want waiting for approval.", state)
	}
	refused(f, "round 5 without approval", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ROUND_NEEDS_APPROVAL,
		func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
			return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprintID, Kind: prodK})
		})
	sentence := refused(f, "the move out of 6 Review", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET,
		func(ctx context.Context, tx *store.Tx) (*linkv1.MoveSprintResult, error) {
			return f.work.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: sprintID, ToPhaseId: "handover"})
		})
	if !strings.Contains(sentence, "product review") {
		t.Errorf("The gate's sentence is %q, want the product review named.", sentence)
	}

	// The owner approves round 5, which opens with the mark; its close waits again for round 6.
	f.told = nil
	f.write("The owner could not approve round 5", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.approve(ctx, tx, &webv1.ApproveReviewRoundRequest{SeriesId: seriesID, Round: 5, Approve: true})
		return err
	})
	if len(f.told) != 1 || !strings.Contains(f.told[0], "approved round 5") {
		t.Errorf("The lead was told %q, want the approval of round 5.", f.told)
	}
	fifth := f.start(sprintID, prodK)
	f.round(sprintID, []*linkv1.Finding{product("E4", 160)})
	f.close(seriesID, fifth.GetRound())
	record := f.series(seriesID)
	if !record.GetRounds()[4].GetApprovedByOwner() || record.GetState() != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_WAITING_FOR_APPROVAL {
		t.Fatalf("After round 5 the series is %s with round 5 approved %t.", record.GetState(), record.GetRounds()[4].GetApprovedByOwner())
	}

	// The owner tells the lead to stop and go on: the series is accepted, and the gate is met.
	f.told = nil
	f.write("The owner could not stop the review", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.approve(ctx, tx, &webv1.ApproveReviewRoundRequest{SeriesId: seriesID, Round: 6, Note: "Ship it."})
		return err
	})
	if got := f.series(seriesID).GetState(); got != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_ACCEPTED {
		t.Fatalf("The series is %s, want accepted.", got)
	}
	if len(f.told) != 1 || !strings.Contains(f.told[0], "go on with the work") || !strings.Contains(f.told[0], "Ship it.") {
		t.Errorf("The lead was told %q, want the stop with the owner's note.", f.told)
	}
	if err := f.moveSprint(sprintID, "handover"); err != nil {
		t.Fatalf("The move out of 6 Review was refused after the owner accepted the review: %v", err)
	}
}

// LC2 and LC3: three reviewers give E2 one blocker and one major, 12 points of 30. The round
// closes as stuck, and start_review_round is refused. Two findings marked as repeats count once.
// The owner changes E2: the end result keeps the earlier wording, the lead receives the decision,
// and the next round opens. A statement with a blocker in three rounds is stuck as well.
func TestStuckStatement(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	opened := f.start(sprintID, planK)
	seriesID := opened.GetSeriesId()
	f.round(sprintID,
		[]*linkv1.Finding{plan("E2", blocker), plan("E1", blocker), plan("E3", major)},
		[]*linkv1.Finding{plan("E2", major), plan("E3", major), plan("E4", major)},
		[]*linkv1.Finding{plan("", blocker), plan("E4", major)},
	)
	findings := f.series(seriesID).GetRounds()[0].GetFindings()
	// The third reviewer's E4 repeats the second reviewer's E4, so it counts once.
	repeat := []string{findings[5].GetId(), findings[7].GetId()}
	closed := f.close(seriesID, 1, repeat)
	if closed.GetState() != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK {
		t.Fatalf("The round closed as %s, want stuck.", closed.GetState())
	}
	scores := map[string]*linkv1.StatementScore{}
	for _, score := range closed.GetScores() {
		scores[score.GetStatement()] = score
	}
	if e2 := scores["E2"]; e2.GetPoints() != 12 || e2.GetSharePercent() != 40 || !e2.GetStuck() {
		t.Errorf("E2 scored %v, want 12 points, 40%% and stuck.", e2)
	}
	if e4 := scores["E4"]; e4.GetPoints() != 3 || e4.GetStuck() {
		t.Errorf("E4 scored %v, want 3 points: the repeat counts once.", e4)
	}
	if e1 := scores["E1"]; e1.GetPoints() != 9 || e1.GetStuck() {
		t.Errorf("E1 scored %v, want 9 points and not stuck.", e1)
	}
	refused(f, "a round while E2 waits", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STATEMENT_STUCK,
		func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
			return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{SprintId: sprintID, Kind: planK})
		})
	record := f.series(seriesID)
	if len(record.GetStuck()) != 1 || record.GetStuck()[0].GetText() != "The board shows every sprint." ||
		!strings.Contains(record.GetStuck()[0].GetReason(), "12 points") {
		t.Fatalf("The stuck statements are %v, want E2 with its text and points.", record.GetStuck())
	}

	// The owner changes E2.
	f.told = nil
	f.write("The owner could not decide E2", func(ctx context.Context, tx *store.Tx) error {
		_, err := f.reviews.decide(ctx, tx, &webv1.DecideStatementRequest{SeriesId: seriesID, Statement: "E2",
			Decision: webv1.StatementDecision_STATEMENT_DECISION_CHANGE, Text: proto.String("The board shows open sprints."),
			Note: "Done sprints live in the archive."})
		return err
	})
	var text, earlier string
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		if err := tx.QueryRow(ctx, "SELECT text FROM end_result_statements WHERE project_id = 'p1' AND number = 2").Scan(&text); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT text FROM end_result_wordings WHERE project_id = 'p1' AND number = 2").Scan(&earlier)
	}); err != nil {
		t.Fatal(err)
	}
	if text != "The board shows open sprints." || earlier != "The board shows every sprint." {
		t.Errorf("Statement 2 reads %q with the earlier wording %q.", text, earlier)
	}
	if len(f.told) != 1 || !strings.Contains(f.told[0], "changed E2") || !strings.Contains(f.told[0], "starts again") {
		t.Errorf("The lead was told %q, want the decision about E2.", f.told)
	}
	decided := f.series(seriesID)
	if decided.GetState() != webv1.ReviewSeriesState_REVIEW_SERIES_STATE_OPEN ||
		decided.GetStuck()[0].GetDecision() != webv1.StatementDecision_STATEMENT_DECISION_CHANGE {
		t.Fatalf("After the decision the series is %s with %v.", decided.GetState(), decided.GetStuck())
	}

	// E1 remains blocked across three rounds. Scope notes do not restart its count.
	for round := uint32(2); round <= 3; round++ {
		if round == 3 {
			f.approveRound(seriesID, round)
		}
		opened := must(f, "start_review_round with a note", func(ctx context.Context, tx *store.Tx) (*linkv1.StartReviewRoundResult, error) {
			return f.reviews.StartRound(ctx, tx, lead, &linkv1.StartReviewRoundRequest{
				SprintId: sprintID, Kind: planK, ScopeChange: proto.String("Reword E1."),
			})
		})
		if opened.GetRound() != round || opened.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY {
			t.Fatalf("Round %d opened as %v, want blockers only.", round, opened)
		}
		f.round(sprintID, []*linkv1.Finding{plan("E1", blocker)})
		closed := f.close(seriesID, round)
		stuck := closed.GetState() == linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK
		if stuck != (round == 3) {
			t.Fatalf("Round %d closed as %s.", round, closed.GetState())
		}
	}
	last := f.series(seriesID).GetStuck()
	if len(last) != 2 || last[1].GetStatement() != "E1" || !strings.Contains(last[1].GetReason(), "rounds 1, 2 and 3") {
		t.Errorf("The stuck statements are %v, want E1 after three rounds with a blocker.", last)
	}
}

// The checks of a finish's findings and of a round's close.
func TestFindingsAndCloseChecks(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprintID := f.plan()
	opened := f.start(sprintID, planK)
	taskID := f.addReview(sprintID, reviewers[0])
	cases := []struct {
		name    string
		finding *linkv1.Finding
	}{
		{"a risk score in a plan review", product("E1", 300)},
		{"no severity in a plan review", &linkv1.Finding{Statement: "E1", Text: "No severity."}},
		{"a statement that is not in the end result", plan("E9", minor)},
		{"an answer that the owner never gave", plan("O1", minor)},
		{"a statement of another form", plan("X1", minor)},
	}
	for _, c := range cases {
		err := f.finish(reviewers[0], taskID, c.finding)
		var refusal *board.Refusal
		if !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
			t.Errorf("%s: got %v, want an invalid request.", c.name, err)
		}
	}
	refused(f, "a close while a review task is claimed", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE,
		func(ctx context.Context, tx *store.Tx) (*linkv1.CloseReviewRoundResult, error) {
			return f.reviews.CloseRound(ctx, tx, lead, &linkv1.CloseReviewRoundRequest{SeriesId: opened.GetSeriesId(), Round: 1})
		})
	if err := f.finish(reviewers[0], taskID, plan("E1", minor), plan("P2", major)); err != nil {
		t.Fatalf("The review could not finish: %v", err)
	}
	var seriesID *string
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, "SELECT series_id FROM tasks WHERE id = $1", taskID).Scan(&seriesID)
	}); err != nil || seriesID == nil || *seriesID != opened.GetSeriesId() {
		t.Errorf("The review task belongs to series %v, want %s.", seriesID, opened.GetSeriesId())
	}
	refused(f, "a repeat group of one finding", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.CloseReviewRoundResult, error) {
			return f.reviews.CloseRound(ctx, tx, lead, &linkv1.CloseReviewRoundRequest{SeriesId: opened.GetSeriesId(), Round: 1,
				Repeats: []*linkv1.FindingGroup{{FindingIds: []string{"one"}}}})
		})
	refused(f, "a round that does not exist", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_SERIES_UNKNOWN,
		func(ctx context.Context, tx *store.Tx) (*linkv1.CloseReviewRoundResult, error) {
			return f.reviews.CloseRound(ctx, tx, lead, &linkv1.CloseReviewRoundRequest{SeriesId: opened.GetSeriesId(), Round: 7})
		})
	if state := f.close(opened.GetSeriesId(), 1).GetState(); state != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_CLEAN {
		t.Errorf("A round with a major on P2 closed as %s, want clean.", state)
	}
	// The snapshot of the watch holds the series with its round, findings and scores.
	var all []*webv1.ReviewSeries
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		all, err = listSeries(ctx, tx, "p1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 || len(all[0].GetRounds()) != 1 || len(all[0].GetRounds()[0].GetFindings()) != 2 ||
		all[0].GetRounds()[0].GetClosedAt() == nil || len(all[0].GetRounds()[0].GetScores()) != 2 {
		t.Errorf("The snapshot of reviews is %v.", all)
	}
}
