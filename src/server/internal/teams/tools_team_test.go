package teams_test

import (
	"context"
	"fmt"
	"strconv"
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

// teamWorkers stands in for the Agents part like boardWorkers, and stores each started agent with
// its own identifier, its role and the name that the Agents part gives it.
type teamWorkers struct {
	*fakeWorkers
	made int
}

func (w *teamWorkers) StartWorker(ctx context.Context, tx *store.Tx, machineID string, request agents.WorkerStart) (agents.StartedWorker, error) {
	w.starts = append(w.starts, request)
	role, label := "builder", "Builder"
	if request.Role == webv1.AgentRole_AGENT_ROLE_TEAM_LEAD {
		role, label = "team_lead", "Team lead"
	}
	var number int
	if err := tx.QueryRow(ctx, "SELECT count(*) + 1 FROM agents WHERE project_id = 'p1' AND role = $1", role).Scan(&number); err != nil {
		return agents.StartedWorker{}, err
	}
	w.made++
	id := fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x900+w.made)
	name := label + " " + strconv.Itoa(number)
	_, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state)
VALUES ($1, 'p1', $2, $3, $4, $5, 'claude', 'sonnet', 'medium', 'working')`, id, machineID, name, role, request.LeadID)
	return agents.StartedWorker{ID: id, Name: name, Harness: "claude"}, err
}

// teamCall builds a tool call of an agent, with the tools that boardCall does not build.
func teamCall(agentID, callID string, tool any) *linkv1.CallToolRequest {
	req := boardCall(agentID, callID, tool)
	switch tool := tool.(type) {
	case *linkv1.MoveSprintRequest:
		req.Tool = &linkv1.CallToolRequest_MoveSprint{MoveSprint: tool}
	case *linkv1.UpdateTaskRequest:
		req.Tool = &linkv1.CallToolRequest_UpdateTask{UpdateTask: tool}
	case *linkv1.WriteEndResultRequest:
		req.Tool = &linkv1.CallToolRequest_WriteEndResult{WriteEndResult: tool}
	case *linkv1.MoveProjectRequest:
		req.Tool = &linkv1.CallToolRequest_MoveProject{MoveProject: tool}
	}
	return req
}

// Stage 1, part 3, sprint B (LB4 through the tools): the project lead starts a team lead for a
// sprint. The team lead adds tasks, moves the phases and starts workers for its own sprint only,
// plans no sprint, writes no end result and starts no team lead. Its workers take the tasks of its
// sprint, and the project lead's workers the tasks of the other sprints. The team lead receives the
// steps of its sprint's phases, and posts to its lead in the project's Leads channel. The project
// lead's write_end_result and move_project reach the Board.
func TestTeamLeadTools(t *testing.T) {
	workers := &teamWorkers{fakeWorkers: &fakeWorkers{delivered: agents.DeliveredMessage{Turn: 2, Item: 2}}}
	f := newBoardToolsFixture(t, workers.fakeWorkers)
	f.part = teams.NewWithWorkers(workers)
	work := board.New(f.db, nil, workflow.NewService(f.db, workflow.New("", nil)))
	var told []string
	work.SetLeadMessages(func(_ context.Context, _ *store.Tx, _, leadID, text string) error {
		told = append(told, leadID+": "+text)
		return nil
	})
	f.part.SetBoard(work)

	calls := 0
	call := func(agentID string, tool any) (*linkv1.CallToolResponse, error) {
		calls++
		return f.call(t, teamCall(agentID, fmt.Sprintf("0190a000-0000-7000-8000-%012x", 0x500+calls), tool))
	}
	mustCall := func(agentID string, tool any) *linkv1.CallToolResponse {
		t.Helper()
		reply, err := call(agentID, tool)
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
		reply, err := call(agentID, tool)
		if err != nil || reply.GetRefusal().GetKind() != kind || reply.GetRefusal().GetSentence() == "" {
			t.Fatalf("The call %T returned %v, %v; want the refusal %s with a sentence.", tool, reply, err, kind)
		}
	}

	one := mustCall(testLead, &linkv1.PlanSprintRequest{Name: "One", Goal: "Parse the files."}).GetPlanSprint().GetSprintId()
	two := mustCall(testLead, &linkv1.PlanSprintRequest{Name: "Two", Goal: "Print the files."}).GetPlanSprint().GetSprintId()

	// The project lead starts a team lead for sprint 1. Its first message names the sprint.
	started := mustCall(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, Harness: "claude",
		SprintId: proto.String(one), Task: "Keep the sprint small."}).GetStartWorker()
	teamLead := started.GetWorkerId()
	if started.GetName() != "Team lead 1" || teamLead == "" {
		t.Fatalf("start_worker returned %v, want Team lead 1.", started)
	}
	request := workers.starts[len(workers.starts)-1]
	for _, part := range []string{"Sprint 1", "One", "Parse the files.", "Keep the sprint small."} {
		if request.Role != webv1.AgentRole_AGENT_ROLE_TEAM_LEAD || !strings.Contains(request.Task, part) {
			t.Errorf("The team lead's start had the role %s and a first message without %q:\n%s", request.Role, part, request.Task)
		}
	}
	refused(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, Harness: "claude", Task: "Lead."},
		linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	refused(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, Harness: "claude", Task: "Lead.",
		SprintId: proto.String(one)}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)
	refused(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Harness: "claude", Task: "Build.",
		SprintId: proto.String(two)}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST)

	// The team lead works on its own sprint only, and the project lead's own tools are refused.
	refused(teamLead, &linkv1.PlanSprintRequest{Name: "Three", Goal: "Another goal."}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)
	refused(teamLead, &linkv1.AddTasksRequest{SprintId: two, Tasks: []*linkv1.TaskSpec{
		{Title: "Printer", Brief: "Write the printer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
	}}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)
	refused(teamLead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "A parser exists."}}},
		linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)
	refused(teamLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, Harness: "claude", Task: "Lead.",
		SprintId: proto.String(two)}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)
	own := mustCall(teamLead, &linkv1.AddTasksRequest{SprintId: one, Tasks: []*linkv1.TaskSpec{
		{Title: "Lexer", Brief: "Write the lexer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Files: []string{"lexer.go"}},
		{Title: "Parser", Brief: "Write the parser.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Files: []string{"parser.go"}},
	}}).GetAddTasks().GetTasks()
	told = nil
	mustCall(teamLead, &linkv1.MoveSprintRequest{SprintId: one, ToPhaseId: "build"})
	if len(told) != 1 || !strings.HasPrefix(told[0], teamLead+": ") || !strings.Contains(told[0], "4 Build") {
		t.Fatalf("The move into 4 Build told %q, want the steps to the team lead.", told)
	}
	teamBuilder := mustCall(teamLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Harness: "claude",
		TaskId: proto.String(own[0].GetTaskId())}).GetStartWorker()
	if teamBuilder.GetTaskLabel() != "1.1" {
		t.Fatalf("The team lead's start_worker returned %v, want the builder on task 1.1.", teamBuilder)
	}

	// The project lead's workers take the tasks of the project lead's sprints only.
	printer := mustCall(testLead, &linkv1.AddTasksRequest{SprintId: two, Tasks: []*linkv1.TaskSpec{
		{Title: "Printer", Brief: "Write the printer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, Files: []string{"printer.go"}},
	}}).GetAddTasks().GetTasks()
	refused(teamLead, &linkv1.UpdateTaskRequest{TaskId: printer[0].GetTaskId(), Title: proto.String("Pretty printer")},
		linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD)
	builder := mustCall(testLead, &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Harness: "claude",
		Task: "Take the next task."}).GetStartWorker().GetWorkerId()
	refused(builder, &linkv1.ClaimTaskRequest{TaskId: proto.String(own[1].GetTaskId())}, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_UNKNOWN)
	claimed := mustCall(builder, &linkv1.ClaimTaskRequest{}).GetClaimTask().GetTask().GetTask()
	if claimed.GetLabel() != "2.1" {
		t.Fatalf("The project lead's builder claimed %v, want task 2.1 of the project lead's sprint.", claimed)
	}

	// The team lead asks its lead in the Leads channel.
	mustCall(teamLead, &linkv1.PostRequest{ToLead: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "May I split task 1.2?", NeedsReply: true})
	posts := mustCall(testLead, &linkv1.ReadPostsRequest{}).GetReadPosts().GetPosts()
	if len(posts) != 1 || posts[0].GetAuthorAgentId() != teamLead || posts[0].GetChannelName() != "Leads" {
		t.Fatalf("read_posts of the project lead returned %v, want the team lead's question in the Leads channel.", posts)
	}
	if others := mustCall(builder, &linkv1.ReadPostsRequest{}).GetReadPosts().GetPosts(); len(others) != 0 {
		t.Fatalf("read_posts of a builder returned %v, want no post of the Leads channel.", others)
	}

	// write_end_result and move_project reach the Board. The owner agreed the end result already.
	refused(testLead, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{{Text: "A parser exists."}}},
		linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_END_RESULT_AGREED)
	if moved := mustCall(testLead, &linkv1.MoveProjectRequest{ToPhaseId: "running"}).GetMoveProject(); moved.GetPhaseId() != "running" {
		t.Fatalf("move_project returned %v, want the project in 8 Keep running.", moved)
	}
}
