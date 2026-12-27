package teams_test

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
)

func TestChatToolBoundaries(t *testing.T) {
	t.Parallel()
	const (
		project = "0190a000-0000-7000-8000-000000000021"
		repo    = "0190a000-0000-7000-8000-000000000022"
		global  = "0190a000-0000-7000-8000-000000000023"
	)
	f := newBoardToolsFixture(t, &fakeWorkers{})
	f.part.SetRepositories(&fakeRepositories{})
	asks := &fakeAsker{}
	f.part.SetRequests(asks)
	exec := func(query string, args ...any) {
		t.Helper()
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, query, args...)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Enabling repository tools also checks for an archived Import lead before dispatch.
	exec(`
ALTER TABLE projects ADD COLUMN archived boolean NOT NULL DEFAULT false,
    ADD COLUMN import_status smallint NOT NULL DEFAULT 1, ADD COLUMN import_end_requested boolean DEFAULT false;
ALTER TABLE agents ADD COLUMN chat_id text, ADD COLUMN chat_retired boolean NOT NULL DEFAULT false,
    ADD COLUMN permission_level integer NOT NULL DEFAULT 2, ADD COLUMN requested_level integer,
    ADD COLUMN architecture_chat boolean NOT NULL DEFAULT false, ADD COLUMN session_id text;
INSERT INTO projects (id, repository_id, machine_id, lead_agent_id, kind)
SELECT 'repo', repository_id, machine_id, 'repository-agent', 'repository' FROM projects WHERE id = 'p1';`)
	exec(`
INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, state, chat_id) VALUES
    ($1, 'p1', $4, 'Side chat', 'project_chat', $5, 'claude', 'working', 'chat1'),
    ($2, 'repo', $4, 'Repo chat', 'repository_chat', 'repository-agent', 'claude', 'working', 'chat2'),
    ($3, '', $4, 'Studio chat', 'global_chat', NULL, 'claude', 'working', 'chat3')`,
		project, repo, global, testMachine, testLead)

	call := func(req *linkv1.CallToolRequest, allowed bool) *linkv1.CallToolResponse {
		t.Helper()
		reply, err := f.call(t, req)
		if err != nil || reply == nil || (reply.GetRefusal() == nil) != allowed {
			t.Fatalf("Agent %s, %T, expected allowed=%t, got %v, %v", req.AgentId, req.Tool, allowed, reply, err)
		}
		return reply
	}
	sprint := call(boardCall(testLead, "plan", &linkv1.PlanSprintRequest{Name: "Parse", Goal: "Parse files."}), true).GetPlanSprint()
	task := call(boardCall(testLead, "add", &linkv1.AddTasksRequest{
		SprintId: sprint.SprintId, Tasks: []*linkv1.TaskSpec{{
			Title: "Parser", Brief: "Write a parser.", Kind: linkv1.TaskKind_TASK_KIND_OTHER,
			Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		}},
	}), true).GetAddTasks().GetTasks()[0]
	call(boardCall(testLead, "post", &linkv1.PostRequest{
		ToTeam: true, ToOwner: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, Text: "Which grammar?",
	}), true)
	call(boardCall(testLead, "private", &linkv1.PostRequest{
		ToOwner: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, NeedsReply: true, Text: "Private question",
	}), true)
	if got := call(boardCall(project, "list", &linkv1.ListTasksRequest{}), true).GetListTasks().Tasks; len(got) != 1 || got[0].TaskId != task.TaskId {
		t.Fatal("The chat could not list its project's task.")
	}
	read := &linkv1.ReadTaskRequest{TaskId: task.TaskId}
	if got := call(boardCall(project, "read", read), true).GetReadTask().Brief; got != "Write a parser." {
		t.Fatalf("Unexpected task brief %q", got)
	}
	if got := call(boardCall(project, "posts", &linkv1.ReadPostsRequest{}), true).GetReadPosts().Posts; len(got) != 1 || got[0].Text != "Which grammar?" {
		t.Fatal("The chat could not read its project's team post.")
	}
	call(boardCall(repo, "foreign", read), false)
	call(boardCall(global, "foreign", read), false)
	call(boardCall(global, "list", &linkv1.ListTasksRequest{}), false)
	call(boardCall(testLead, "assign", &linkv1.AssignTaskRequest{WorkerId: project, TaskId: task.TaskId}), false)
	for _, agent := range []string{project, repo, global} {
		call(boardCall(agent, "claim", &linkv1.ClaimTaskRequest{}), false)
		call(boardCall(agent, "finish", &linkv1.FinishTaskRequest{}), false)
		call(boardCall(agent, "plan", &linkv1.PlanSprintRequest{}), false)
		call(boardCall(agent, "write", &linkv1.PostRequest{ToTeam: true, Text: "Write"}), false)
		call(repositoryCall(agent, 1, &linkv1.ListProjectsRequest{}), agent == repo)
		ask := boardCall(agent, "ask", nil)
		ask.Tool = &linkv1.CallToolRequest_AskOwner{AskOwner: &linkv1.AskOwnerRequest{Question: "Which grammar?"}}
		call(ask, agent == repo)
	}
	if len(asks.asked) != 1 {
		t.Fatalf("Expected only the repository chat's question, got %v", asks.asked)
	}
	exec("UPDATE agents SET chat_retired = true WHERE id = $1", repo)
	call(repositoryCall(repo, 2, &linkv1.ListProjectsRequest{}), false)
	exec("UPDATE agents SET project_id = '' WHERE id = $1", project)
	call(boardCall(project, "empty-scope", read), false)

	// Use the real worker authorization check for calls that bypass the runner list.
	f.part = teams.New(nil)
	for _, agent := range []string{project, repo, global} {
		req := toolCall(testStart, "worker", &linkv1.StartWorkerRequest{})
		req.AgentId = agent
		reply := call(req, false)
		if reply.GetRefusal().Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_ASSIGNED {
			t.Fatalf("A chat reached worker management: %v", reply)
		}
	}
}
