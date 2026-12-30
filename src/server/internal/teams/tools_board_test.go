package teams_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// boardWorkers stands in for the Agents part like fakeWorkers, and also stores each started worker
// in the stand-in table of agents, as the Agents part does in the write of the start.
type boardWorkers struct{ *fakeWorkers }

func (b boardWorkers) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request agents.WorkerStart) (agents.StartedWorker, error) {
	started, err := b.fakeWorkers.StartWorker(ctx, tx, machineID, request)
	if err != nil {
		return started, err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state)
VALUES ($1, 'p1', $2, 'Builder 1', 'builder', $3, 'claude', 'sonnet', 'medium', 'working')`, started.ID, machineID, request.LeadID)
	return started, err
}

// newBoardToolsFixture migrates the Teams, Workflow and Board parts over stand-ins of the tables of
// the Projects and Agents parts. The working lead testLead leads project p1, and the Board is
// installed in the Teams part as the application installs it.
func newBoardToolsFixture(t *testing.T, workers *fakeWorkers) toolsFixture {
	t.Helper()
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "teams_board_tools"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	t.Cleanup(db.Close)
	return boardToolsFixtureOn(t, db, workers)
}

func boardToolsFixtureOn(t *testing.T, db *store.Store, workers *fakeWorkers) toolsFixture {
	t.Helper()
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    deleted boolean NOT NULL DEFAULT false, import_request_id text, kind text);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, observed_model_id text, effort_id text, state text NOT NULL, active_turn bigint, finished_start text, resume_mark text, sign_in_renewal text);
CREATE TABLE project_pauses(project_id text,team_id text,paused_at timestamptz,by_agent_id text);
CREATE TABLE thread_items (agent_id text, number bigint, turn bigint, kind text)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO projects (id, repository_id, machine_id, lead_agent_id) VALUES ('p1', 'r1', $1, $2)", testMachine, testLead); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES ($2, 'p1', $1, 'Project lead', 'lead', NULL, 'claude', 'opus', 'high', 'working')`, testMachine, testLead)
		return err
	}); err != nil {
		t.Fatalf("The stand-in tables could not be made: %v", err)
	}
	if err := db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), settings.Migrations()); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}
	part := teams.NewWithWorkers(boardWorkers{workers})
	work := board.New(db, nil, workflow.NewService(db))
	part.SetBoard(work)
	// The project enters 1 Define as the write that creates a project makes it enter (issue 1894).
	// The owner agrees the end result, so that the project leaves 1 Define and its lead may plan.
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := work.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		if err := work.AgreeEndResult(ctx, tx, "p1", 0); err != nil {
			return err
		}
		_, err := work.WriteEndResult(ctx, tx, testLead, &linkv1.WriteEndResultRequest{ScreensChange: new(bool)})
		return err
	}); err != nil {
		t.Fatalf("The end result could not be agreed: %v", err)
	}
	return toolsFixture{db: db, part: part}
}

// boardCall builds a tool call of an agent with the board's tools.
func boardCall(agentID, callID string, tool any) *linkv1.CallToolRequest {
	req := &linkv1.CallToolRequest{AgentId: agentID, StartId: testStart, RunId: testRun, CallId: callID}
	switch tool := tool.(type) {
	case *linkv1.StartWorkerRequest:
		req.Tool = &linkv1.CallToolRequest_StartWorker{StartWorker: tool}
	case *linkv1.PlanSprintRequest:
		req.Tool = &linkv1.CallToolRequest_PlanSprint{PlanSprint: tool}
	case *linkv1.AddTasksRequest:
		req.Tool = &linkv1.CallToolRequest_AddTasks{AddTasks: tool}
	case *linkv1.AssignTaskRequest:
		req.Tool = &linkv1.CallToolRequest_AssignTask{AssignTask: tool}
	case *linkv1.ReadTaskRequest:
		req.Tool = &linkv1.CallToolRequest_ReadTask{ReadTask: tool}
	case *linkv1.ListTasksRequest:
		req.Tool = &linkv1.CallToolRequest_ListTasks{ListTasks: tool}
	case *linkv1.ClaimTaskRequest:
		req.Tool = &linkv1.CallToolRequest_ClaimTask{ClaimTask: tool}
	case *linkv1.FinishTaskRequest:
		req.Tool = &linkv1.CallToolRequest_FinishTask{FinishTask: tool}
	case *linkv1.PostRequest:
		req.Tool = &linkv1.CallToolRequest_Post{Post: tool}
	case *linkv1.ReadPostsRequest:
		req.Tool = &linkv1.CallToolRequest_ReadPosts{ReadPosts: tool}
	}
	return req
}

// LA1 to LA4 through the tools: a lead plans a sprint with tasks, starts a worker on a task whose
// brief becomes the first message, and gives the next task with assign_task. The worker finishes
// its task and posts to its lead, who reads the post. A tool of the other set is refused as "not a
// lead" or "not a worker", and a rule of the Board comes back as the tool's refusal.
func TestBoardTools(t *testing.T) {
	t.Parallel()
	workers := &fakeWorkers{delivered: agents.DeliveredMessage{Turn: 3, Item: 3}}
	f := newBoardToolsFixture(t, workers)
	// Only a call that changed the board is work of its caller.
	var worked, given []string
	f.part.ChangedBoard = func(_ context.Context, _ *store.Tx, agentID string) error {
		worked = append(worked, agentID)
		return nil
	}
	f.part.Assigned = func(_ context.Context, _ *store.Tx, workerID, taskID string) error {
		given = append(given, workerID+" "+taskID)
		return nil
	}
	calls := 0
	next := func() string {
		calls++
		return fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x100+calls)
	}
	mustCall := func(agentID string, tool any) *linkv1.CallToolResponse {
		t.Helper()
		reply, err := f.call(t, boardCall(agentID, next(), tool))
		if err != nil {
			t.Fatalf("The call %T failed: %v", tool, err)
		}
		if reply.GetRefusal() != nil {
			t.Fatalf("The call %T was refused: %s", tool, reply.GetRefusal().GetSentence())
		}
		return reply
	}
	refused := func(agentID string, tool any, kind linkv1.ToolRefusalKind) {
		t.Helper()
		reply, err := f.call(t, boardCall(agentID, next(), tool))
		if err != nil || reply.GetRefusal().GetKind() != kind || reply.GetRefusal().GetSentence() == "" {
			t.Fatalf("The call %T returned %v, %v; want the refusal %s with a sentence.", tool, reply, err, kind)
		}
	}

	planned := mustCall(testLead, &linkv1.PlanSprintRequest{Name: "Parser", Goal: "Parse the files."}).GetPlanSprint()
	if planned.GetLabel() != "1" || planned.GetSprintId() == "" {
		t.Fatalf("plan_sprint returned %v, want sprint 1.", planned)
	}
	added := mustCall(testLead, &linkv1.AddTasksRequest{SprintId: planned.GetSprintId(), Tasks: []*linkv1.TaskSpec{
		{Title: "Lexer", Brief: "Write the lexer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Files: []string{"lexer.go"}, DoneWhen: "go test passes."},
		{Title: "Parser", Brief: "Write the parser.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Files: []string{"parser.go"}},
	}}).GetAddTasks().GetTasks()
	if len(added) != 2 || added[0].GetLabel() != "1.1" || added[1].GetLabel() != "1.2" {
		t.Fatalf("add_tasks returned %v, want the tasks 1.1 and 1.2.", added)
	}

	// A worker started on a task holds it from its start, and its first message is the brief.
	started := mustCall(testLead, &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Harness: "claude", TaskId: proto.String(added[0].GetTaskId()),
		Task: "Keep the lexer small.",
	}).GetStartWorker()
	if started.GetWorkerId() != testWorker || started.GetTaskLabel() != "1.1" {
		t.Fatalf("start_worker returned %v, want the worker with the task label 1.1.", started)
	}
	first := workers.starts[len(workers.starts)-1].Task
	for _, part := range []string{"1.1", "Lexer", "lexer.go", "go test passes.", "Write the lexer.", "Keep the lexer small."} {
		if !strings.Contains(first, part) {
			t.Errorf("The worker's first message lacks %q:\n%s", part, first)
		}
	}
	read := mustCall(testLead, &linkv1.ReadTaskRequest{TaskId: added[0].GetTaskId()}).GetReadTask()
	if read.GetTask().GetState() != linkv1.TaskState_TASK_STATE_CLAIMED || read.GetTask().GetHolderAgentId() != testWorker {
		t.Fatalf("read_task returned %v, want task 1.1 claimed by the new worker.", read.GetTask())
	}

	// Each set of tools is refused to the other role, by kind.
	refused(testLead, &linkv1.ClaimTaskRequest{}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED)
	refused(testLead, &linkv1.FinishTaskRequest{TaskId: added[0].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Done."},
		linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED)
	refused(testWorker, &linkv1.PlanSprintRequest{Name: "Another", Goal: "Another goal."}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED)
	refused(testWorker, &linkv1.AssignTaskRequest{TaskId: added[1].GetTaskId(), WorkerId: testWorker}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED)
	// A rule of the Board: the worker holds a task, so it cannot claim another.
	refused(testWorker, &linkv1.ClaimTaskRequest{TaskId: proto.String(added[1].GetTaskId())},
		linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ALREADY_HELD_BY_CALLER)

	// The worker lists, finishes and posts with the tools of a worker.
	listed := mustCall(testWorker, &linkv1.ListTasksRequest{}).GetListTasks()
	if len(listed.GetTasks()) != 2 {
		t.Fatalf("list_tasks of the worker returned %v, want both tasks.", listed)
	}
	commit := strings.Repeat("a", 40)
	finished := mustCall(testWorker, &linkv1.FinishTaskRequest{
		TaskId: added[0].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The lexer is done.", TreeId: proto.String(strings.Repeat("c", 40)), Commit: &commit,
	}).GetFinishTask()
	// From sprint B a complete build task goes to review, and its worker may take another task.
	if finished.GetState() != linkv1.TaskState_TASK_STATE_REVIEW {
		t.Fatalf("finish_task returned %v, want review.", finished)
	}
	posted := mustCall(testWorker, &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION,
		Text: "Which parser style?", NeedsReply: true}).GetPost()
	if posted.GetPostId() == "" {
		t.Fatalf("post returned %v, want a post.", posted)
	}
	posts := mustCall(testLead, &linkv1.ReadPostsRequest{}).GetReadPosts().GetPosts()
	if len(posts) != 2 || !posts[0].ActionRequired || posts[0].GetTaskId() != added[0].GetTaskId() || posts[1].GetText() != "Which parser style?" || posts[1].GetAuthorAgentId() != testWorker {
		t.Fatalf("read_posts of the lead returned %v, want the worker's question.", posts)
	}

	// assign_task delivers the brief as a message and gives the task to the worker.
	assigned := mustCall(testLead, &linkv1.AssignTaskRequest{TaskId: added[1].GetTaskId(), WorkerId: testWorker}).GetAssignTask()
	if assigned.GetDelivery() != linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_BEGAN_TURN || assigned.GetTurn() != 3 {
		t.Fatalf("assign_task returned %v, want the turn that the brief began.", assigned)
	}
	if len(workers.messages) != 1 || !strings.Contains(workers.messages[0], "1.2") || !strings.Contains(workers.messages[0], "Write the parser.") {
		t.Fatalf("assign_task delivered %q, want the brief of task 1.2.", workers.messages)
	}
	read = mustCall(testWorker, &linkv1.ReadTaskRequest{TaskId: added[1].GetTaskId()}).GetReadTask()
	if read.GetTask().GetState() != linkv1.TaskState_TASK_STATE_CLAIMED || read.GetTask().GetHolderAgentId() != testWorker {
		t.Fatalf("read_task returned %v, want task 1.2 claimed by the worker.", read.GetTask())
	}
	// The lead planned, added and assigned, and the worker finished its task.
	if want := []string{testLead, testLead, testWorker, testLead}; !slices.Equal(worked, want) {
		t.Fatalf("The work of %v was recorded, want %v.", worked, want)
	}
	// start_worker and assign_task gave the worker one assignment each.
	if want := []string{testWorker + " " + added[0].GetTaskId(), testWorker + " " + added[1].GetTaskId()}; !slices.Equal(given, want) {
		t.Fatalf("The assignments of %v were recorded, want %v.", given, want)
	}
}

func TestSQLiteBoardPreviewRefusal(t *testing.T) {
	db := migrated.OpenSQLite(t)
	f := boardToolsFixtureOn(t, db, &fakeWorkers{})
	if err := db.Migrate(t.Context(), teams.Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations(), previews.Migrations(), settings.Migrations()); err != nil {
		t.Fatal(err)
	}
	planned, err := f.call(t, boardCall(testLead, "plan", &linkv1.PlanSprintRequest{Name: "Home", Goal: "- [screen:home] Capture the home page."}))
	if err != nil || planned.GetPlanSprint() == nil {
		t.Fatal(planned, err)
	}
	sprint := planned.GetPlanSprint().SprintId
	const reason = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STOPPED
	if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE projects SET import_request_id='import';
 CREATE TABLE import_options(project_id text,setup_policy text);
 INSERT INTO import_options VALUES ('p1','manual');
 INSERT INTO previews(id,project_id,name,command,port,machine_id)
 VALUES ('01800000-0000-7000-8000-000000000001','p1','Home','start',3100,'machine-1')`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO import_preview_launches(preview_id,agent_id,checkout,launch_id,sprint_id,failure_reason)
 SELECT id,'team','/checkout','launch',$1,$2 FROM previews`, sprint, int32(reason))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	move := teamCall(testLead, "move", &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "build"})
	reply, err := f.call(t, move)
	refusal := reply.GetRefusal()
	failure := refusal.GetPreviewFailure()
	if err != nil || refusal.GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET ||
		failure.GetReason() != reason || failure.SprintId != sprint || refusal.Sentence != failure.Sentence {
		t.Fatal(reply, err)
	}
}
