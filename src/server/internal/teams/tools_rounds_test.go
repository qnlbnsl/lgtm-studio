package teams_test

import (
	"context"
	"fmt"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/reviews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The two tools of review rounds through the Teams part: the lead opens a round, a review task that
// the lead adds belongs to it, the reviewer finishes with findings, and the lead closes the round
// with its scores. A worker's start_review_round is refused as "not a lead", and a finding on a
// task of no round is refused.
func TestReviewRoundTools(t *testing.T) {
	t.Parallel()
	workers := &fakeWorkers{delivered: agents.DeliveredMessage{Turn: 2, Item: 2}}
	f := newBoardToolsFixture(t, workers)
	f.part.SetReviews(reviews.New(f.db, board.New(f.db, nil, workflow.NewService(f.db, workflow.New("", nil)))))
	const reviewer = "0190a000-0000-7000-8000-0000000000aa"
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES ($1, 'p1', $2, 'Reviewer 1', 'reviewer', $3, 'codex', 'gpt', 'high', 'working')`,
			reviewer, testMachine, testLead)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	send := func(agentID string, req *linkv1.CallToolRequest) *linkv1.CallToolResponse {
		t.Helper()
		calls++
		req.AgentId, req.StartId, req.RunId = agentID, testStart, testRun
		req.CallId = fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x200+calls)
		reply, err := f.call(t, req)
		if err != nil {
			t.Fatalf("The call %T failed: %v", req.GetTool(), err)
		}
		return reply
	}
	mustSend := func(agentID string, req *linkv1.CallToolRequest) *linkv1.CallToolResponse {
		t.Helper()
		reply := send(agentID, req)
		if reply.GetRefusal() != nil {
			t.Fatalf("The call %T was refused: %s", req.GetTool(), reply.GetRefusal().GetSentence())
		}
		return reply
	}

	sprintID := mustSend(testLead, boardCall(testLead, "", &linkv1.PlanSprintRequest{
		Name: "Reviews", Goal: "Review the plan.", Plan: "Build the rounds.",
	})).GetPlanSprint().GetSprintId()
	startRound := &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartReviewRound{StartReviewRound: &linkv1.StartReviewRoundRequest{
		SprintId: sprintID, Kind: linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN,
	}}}
	if kind := send(reviewer, startRound).GetRefusal().GetKind(); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD {
		t.Errorf("A reviewer's start_review_round got %s, want not a lead.", kind)
	}
	opened := mustSend(testLead, startRound).GetStartReviewRound()
	if opened.GetRound() != 1 || opened.GetMode() != linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_FULL {
		t.Fatalf("start_review_round returned %v, want a full round 1.", opened)
	}

	added := mustSend(testLead, boardCall(testLead, "", &linkv1.AddTasksRequest{SprintId: sprintID, Tasks: []*linkv1.TaskSpec{
		{Title: "Lens of the data", Brief: "Review the plan's data.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
		{Title: "Other work", Brief: "Not a review.", Kind: linkv1.TaskKind_TASK_KIND_OTHER, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
	}})).GetAddTasks().GetTasks()
	mustSend(reviewer, boardCall(reviewer, "", &linkv1.ClaimTaskRequest{TaskId: &added[0].TaskId}))
	finish := &linkv1.FinishTaskRequest{TaskId: added[0].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "Two findings.", Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Findings: []*linkv1.Finding{
			{Statement: "P1", Severity: linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER, Text: "The plan builds no rounds."},
			{Statement: "P1", Severity: linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR, Text: "The plan names no table."},
		}}
	if state := mustSend(reviewer, boardCall(reviewer, "", finish)).GetFinishTask().GetState(); state != linkv1.TaskState_TASK_STATE_DONE {
		t.Fatalf("finish_task returned %s, want done.", state)
	}

	closed := mustSend(testLead, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CloseReviewRound{
		CloseReviewRound: &linkv1.CloseReviewRoundRequest{SeriesId: opened.GetSeriesId(), Round: 1},
	}}).GetCloseReviewRound()
	if closed.GetState() != linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK || len(closed.GetScores()) != 1 ||
		closed.GetScores()[0].GetPoints() != 12 || !closed.GetScores()[0].GetStuck() {
		t.Fatalf("close_review_round returned %v, want P1 stuck at 12 points.", closed)
	}
	if kind := send(testLead, startRound).GetRefusal().GetKind(); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_STATEMENT_STUCK {
		t.Errorf("A round while P1 waits got %s, want statement stuck.", kind)
	}

	// A finding on a task of the kind other is refused, and the task stays claimed.
	mustSend(reviewer, boardCall(reviewer, "", &linkv1.ClaimTaskRequest{TaskId: &added[1].TaskId}))
	other := &linkv1.FinishTaskRequest{TaskId: added[1].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "Done.", Findings: finish.GetFindings()[:1]}
	if kind := send(reviewer, boardCall(reviewer, "", other)).GetRefusal().GetKind(); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST {
		t.Errorf("Findings on a task of the kind other got %s, want an invalid request.", kind)
	}
}
