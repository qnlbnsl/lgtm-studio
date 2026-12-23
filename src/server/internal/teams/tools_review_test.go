package teams_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// reviewWorkers stands in for the Agents part: it stores each started worker with its own
// identifier, its role and the branch of a builder, and starts a reviewer on Codex. It marks the
// same vendor for a review of Anthropic's work, so that the test sees the mark reach the answer.
type reviewWorkers struct {
	*fakeWorkers
	count int
}

func (r *reviewWorkers) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request agents.WorkerStart) (agents.StartedWorker, error) {
	r.starts = append(r.starts, request)
	if request.PreviousReviewer != "" {
		return agents.StartedWorker{ID: request.PreviousReviewer, Name: "Reviewer 1", Harness: "codex", Continuing: true}, nil
	}
	r.count++
	id := fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x900+r.count)
	role, harness, branch := "builder", "claude", proto.String("lgtm/builder-1-abcdef")
	started := agents.StartedWorker{ID: id, Name: "Builder 1", Harness: harness}
	if request.Role == webv1.AgentRole_AGENT_ROLE_REVIEWER {
		role, harness, branch = "reviewer", "codex", nil
		started = agents.StartedWorker{ID: id, Name: "Reviewer 1", Harness: harness,
			SameVendor: request.Review != nil && request.Review.SubjectVendor == "anthropic"}
	}
	_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state, branch)
VALUES ($1, 'p1', $2, $3, $4, $5, $6, NULL, NULL, 'working', $7)`, id, machineID, started.Name, role, request.LeadID, harness, branch)
	return started, err
}

// LB5 through the tools: a builder's complete build task goes to review, and start_worker for the
// review task without a harness passes the reviewed work's vendor, the workflow's rule and the
// builder's commit to the Agents part, and answers the harness and the mark that it chose. A
// reviewer started without a review task gets no review choice.
func TestStartReviewerThroughTools(t *testing.T) {
	t.Parallel()
	workers := &reviewWorkers{fakeWorkers: &fakeWorkers{}}
	f := newBoardToolsFixture(t, workers.fakeWorkers)
	// The Teams part over this stand-in, with a Board over the fixture's store.
	f.part = teams.NewWithWorkers(workers)
	f.part.SetBoard(board.New(f.db, nil, workflow.NewService(f.db, workflow.New("", nil))))
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "ALTER TABLE agents ADD COLUMN branch text")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	mustCall := func(agentID string, tool any) *linkv1.CallToolResponse {
		t.Helper()
		calls++
		reply, err := f.call(t, boardCall(agentID, fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x200+calls), tool))
		if err != nil || reply.GetRefusal() != nil {
			t.Fatalf("The call %T failed: %v %v", tool, err, reply.GetRefusal())
		}
		return reply
	}
	sprint := mustCall(testLead, &linkv1.PlanSprintRequest{Name: "Reviews", Goal: "Review the work."}).GetPlanSprint()
	task := mustCall(testLead, &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: []*linkv1.TaskSpec{
		{Title: "Lexer", Brief: "Write the lexer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Files: []string{"lexer.go"}},
	}}).GetAddTasks().GetTasks()[0].GetTaskId()
	builder := mustCall(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, TaskId: proto.String(task)}).
		GetStartWorker().GetWorkerId()
	commit := strings.Repeat("d", 40)
	if state := mustCall(builder, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "The lexer is built.", Commit: proto.String(commit), TreeId: proto.String(strings.Repeat("c", 40))}).GetFinishTask().GetState(); state != linkv1.TaskState_TASK_STATE_REVIEW {
		t.Fatalf("The finished build task is %v, want review.", state)
	}
	var review string
	for _, listed := range mustCall(testLead, &linkv1.ListTasksRequest{}).GetListTasks().GetTasks() {
		if listed.GetKind() == linkv1.TaskKind_TASK_KIND_REVIEW {
			review = listed.GetTaskId()
		}
	}
	if review == "" {
		t.Fatal("No review task was added.")
	}
	started := mustCall(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, TaskId: proto.String(review)}).GetStartWorker()
	choice := workers.starts[len(workers.starts)-1].Review
	if choice == nil || choice.SubjectVendor != "anthropic" || choice.StartPoint != commit ||
		choice.Rule != webv1.ReviewVendorRule_REVIEW_VENDOR_RULE_OTHER_PREFERRED {
		t.Fatalf("The reviewer's start got the review choice %+v, want anthropic, other preferred and the builder's commit.", choice)
	}
	if started.GetHarness() != "codex" || !started.GetSameVendor() || started.GetTaskLabel() != "1.2" {
		t.Fatalf("start_worker answered %v, want the stand-in's codex with its mark, on task 1.2.", started)
	}
	// Recheck the first repair in the existing conversation. A second
	// rejection by the same reviewer must get an independent replacement.
	original := started.WorkerId
	for i, revision := range []string{"e", "f"} {
		mustCall(started.WorkerId, &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Handle incomplete input.", Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Grade: proto.Uint32(4)})
		commit = strings.Repeat(revision, 40)
		mustCall(builder, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Repaired the parser.", Commit: proto.String(commit), TreeId: proto.String(strings.Repeat("c", 40))})
		review = ""
		for _, listed := range mustCall(testLead, &linkv1.ListTasksRequest{}).GetListTasks().GetTasks() {
			if listed.GetKind() == linkv1.TaskKind_TASK_KIND_REVIEW && listed.GetState() == linkv1.TaskState_TASK_STATE_QUEUED {
				review = listed.GetTaskId()
			}
		}
		if review == "" {
			t.Fatal("Missing new review assignment")
		}
		started = mustCall(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, TaskId: proto.String(review), InLeadCheckout: true}).GetStartWorker()
		if (started.WorkerId == original) != (i == 0) || workers.starts[len(workers.starts)-1].Review.StartPoint != commit || len(workers.messages) != 1 || !strings.Contains(workers.messages[0], "fresh evidence") {
			t.Fatalf("Wrong reviewer, revision or repair message in round %d", i+1)
		}
	}
	mustCall(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, Task: "Read the plan."})
	if choice := workers.starts[len(workers.starts)-1].Review; choice != nil {
		t.Fatalf("A reviewer without a review task got the review choice %+v.", choice)
	}
}
