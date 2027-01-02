package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// The tools of a set, in the order of the tool server's list (item s1-loop-A-C1).
var (
	wantLeadToolsBeforeMockups = []string{"start_worker", "read_worker", "stop_worker", "list_workers", "answer_worker",
		"plan_sprint", "update_sprint", "move_sprint", "wait_for_work", "pause_team", "add_tasks", "update_task", "assign_task",
		"list_tasks", "read_task", "post", "read_posts", "write_end_result", "move_project",
		"start_review_round", "close_review_round", "run_tests", "read_test_run", "submit_session_report", "save_handoff", "ask_owner", "request_personal_file"}
	wantLeadTools   = slices.Concat([]string{"read_promoted_chat", "repair_checkout"}, wantLeadToolsBeforeMockups, []string{"record_mocks", "read_design_record", "reply_on_mockup", "openpencil", "run_action", "read_action_run", "browser_tab"})
	wantWorkerTools = []string{"list_tasks", "read_task", "claim_task", "finish_task", "post", "read_posts",
		"run_tests", "read_test_run", "submit_session_report", "save_handoff", "ask_owner", "request_personal_file", "read_design_record", "run_action", "read_action_run", "browser_tab"}
	wantRepositoryTools = slices.Concat(wantLeadToolsBeforeMockups, wantProjectTools, []string{"record_mocks", "read_design_record", "reply_on_mockup", "record_design", "openpencil", "run_action", "read_action_run", "browser_tab"})
)

func requireToolDefinition(t *testing.T, name string) map[string]any {
	t.Helper()
	for _, definition := range toolDefinitions() {
		if definition["name"] == name {
			return definition
		}
	}
	t.Fatalf("The tool server does not define %s.", name)
	return nil
}

// listToolNames asks the tool server of one start for its list and returns the names.
func listToolNames(t *testing.T, server *acpToolServer) ([]string, string) {
	t.Helper()
	names, failure, _ := listAndCall(t, startFixtureTool(t, server), "", nil)
	return names, failure
}

// startFixtureTool starts one child per grant, as a harness does.
func startFixtureTool(t *testing.T, server *acpToolServer) *mcpHarness {
	t.Helper()
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	exited := make(chan int, 1)
	go func() {
		code := ToolsMain(t.Context(), server.Args[1], inputReader, outputWriter, func(name string) string {
			if name == toolsTicketVariable {
				return server.Ticket
			}
			return ""
		})
		_ = inputReader.Close()
		_ = outputWriter.Close()
		exited <- code
	}()
	t.Cleanup(func() {
		_ = inputWriter.Close()
		_ = outputReader.Close()
		<-exited
	})
	return &mcpHarness{t: t, input: inputWriter, output: bufio.NewReader(outputReader)}
}

// listAndCall asks a child for its tools, then calls tool when it is named.
func listAndCall(t *testing.T, h *mcpHarness, tool string, arguments map[string]any) ([]string, string, string) {
	t.Helper()
	h.next++
	data, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": h.next, "method": "tools/list", "params": map[string]any{}})
	if _, err := h.input.Write(append(data, '\n')); err != nil {
		t.Fatal(err)
	}
	line, err := h.output.ReadBytes('\n')
	if err != nil {
		t.Fatalf("the tool server did not answer tools/list: %v", err)
	}
	var answer struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &answer) != nil {
		t.Fatalf("the answer to tools/list could not be read: %s", line)
	}
	if answer.Error != nil {
		return nil, answer.Error.Message, ""
	}
	names := []string{}
	for _, listed := range answer.Result.Tools {
		names = append(names, listed.Name)
	}
	text := ""
	if tool != "" {
		var isError bool
		if text, isError = h.call(tool, arguments); isError {
			t.Fatalf("the call of %s returned the error %q", tool, text)
		}
	}
	return names, "", text
}

// TestToolSetOfStart checks that the runner reads StartAgent.tool_set and that the tool server of
// the start lists only the tools of that set. A worker's call of a board tool reaches the link as
// its typed arm.
func TestToolSetOfStart(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_ClaimTask{ClaimTask: &linkv1.ClaimTaskResult{Task: &linkv1.ReadTaskResult{
			Task: &linkv1.TaskSummary{TaskId: "task-1", Label: "1.1", State: linkv1.TaskState_TASK_STATE_CLAIMED}}}}},
	}}
	f := newRunnerFixture(t, build, 1, func(opts *Options) {
		opts.Tools = caller
		opts.toolsSocket = shortRunnerSocket(t)
	})
	dir := f.repo(t, "worker")
	f.script(t, runnerStart, codexOpen(true).turn(runnerGoal).text("Working.").
		reply(acpFields{"stopReason": "end_turn"}).wait("stay"), false)
	f.mu.Lock()
	launch := f.launch[runnerStart]
	launch.Harness = codexHarness
	f.launch[runnerStart] = launch
	f.mu.Unlock()
	command := runnerStartCommand(runnerAgent, runnerStart, dir, nil)
	command.GetStartAgent().Harness = codexHarness
	command.GetStartAgent().ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER
	withTools(command.GetStartAgent())
	f.admit(t, command, nil).require(t, runnerDone)

	f.runner.mu.Lock()
	var server *acpToolServer
	if l := f.runner.leads[runnerStart]; l != nil && l.session != nil {
		server = l.session.setup.Tools
	}
	f.runner.mu.Unlock()
	if server == nil {
		t.Fatal("a start with the tool set of a worker got no tool server")
	}
	names, failure, text := listAndCall(t, startFixtureTool(t, server), "claim_task", map[string]any{"task_id": "task-1"})
	if failure != "" || !slices.Equal(names, wantWorkerTools) {
		t.Fatalf("the worker's tool server lists %q (error %q), want %q", names, failure, wantWorkerTools)
	}
	calls := caller.recorded()
	if len(calls) != 1 || calls[0].GetClaimTask().GetTaskId() != "task-1" || calls[0].GetAgentId() != runnerAgent ||
		calls[0].GetStartId() != runnerStart {
		t.Fatalf("the link received %v, want the worker's claim of task-1", calls)
	}
	if !strings.Contains(text, `"label":"1.1"`) || !strings.Contains(text, `"state":"claimed"`) {
		t.Fatalf("claim_task returned %q", text)
	}
	f.turnEnded(t, runnerStart, 1, runnerFinished)
}

// TestToolSetLists checks the list of each set through the runner's socket, and that a start
// that ended lists nothing.
func TestToolSetLists(t *testing.T) {
	t.Parallel()
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 4, Tools: &fakeToolCaller{},
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	cases := []struct {
		set  linkv1.AgentToolSet
		want []string
	}{
		{linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, wantLeadTools},
		{linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, wantWorkerTools},
		{linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY, wantRepositoryTools},
		{linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT, []string{"list_tasks", "read_task", "read_posts", "submit_session_report", "save_handoff", "browser_tab"}},
		// The dedicated Architecture agent has its eight tools and no other (decision of 2026-12-15).
		{linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE, wantArchitectureTools},
	}
	for i, tc := range cases {
		start := "start-" + string(rune('a'+i))
		l := newLead("agent-"+start, start, "run-1")
		l.toolScope = testScope{toolSet: tc.set}.scope()
		r.mu.Lock()
		r.leads[start] = l
		r.mu.Unlock()
		server, err := r.grantTools(l)
		if err != nil {
			t.Fatal(err)
		}
		names, failure := listToolNames(t, server)
		if failure != "" || !slices.Equal(names, tc.want) {
			t.Fatalf("the set %s lists %q (error %q), want %q", tc.set, names, failure, tc.want)
		}
		if i == 0 {
			r.mu.Lock()
			r.signalEndLocked(l, reasonStopped, false)
			r.mu.Unlock()
			if _, err := dialToolTicket(t.Context(), server.Args[1], server.Ticket); err == nil {
				t.Fatal("A start that ended still accepts its old ticket.")
			}
		}
	}
}

func TestProjectChatToolRelay(t *testing.T) {
	t.Parallel()
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_ListTasks{ListTasks: &linkv1.ListTasksResult{}}},
		{Result: &linkv1.CallToolResponse_BrowserTab{BrowserTab: &linkv1.BrowserTabResult{Result: "page"}}},
		{Result: &linkv1.CallToolResponse_SubmitSessionReport{SubmitSessionReport: &linkv1.SubmitSessionReportResult{}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 1, Tools: caller, toolsSocket: shortRunnerSocket(t),
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	l := newLead("chat", "start", "run-1")
	l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT}.scope()
	r.mu.Lock()
	r.leads[l.id] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := dialToolTicket(t.Context(), server.Args[1], server.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	bad := &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RunTests{RunTests: &linkv1.RunTestsRequest{}}}
	if _, err := r.relayTool(t.Context(), secret, bad); err != errToolScope || len(caller.recorded()) != 0 {
		t.Fatalf("The relay did not refuse a test run locally: %v", err)
	}
	read := &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ListTasks{ListTasks: &linkv1.ListTasksRequest{}}}
	if result, err := r.relayTool(t.Context(), secret, read); err != nil || result.GetListTasks() == nil {
		t.Fatalf("The relay failed to read project tasks: %v", err)
	}
	tab, refusal := toolRequest(browserTabTool, json.RawMessage(`{"action":"read"}`))
	if refusal != "" {
		t.Fatal(refusal)
	}
	tab.AgentId, tab.StartId, tab.RunId = "other", "other", "other"
	if reply, err := r.relayTool(t.Context(), secret, tab); err != nil || reply.GetBrowserTab().GetResult() != "page" {
		t.Fatalf("The browser relay failed: %v", err)
	}
	if call := caller.recorded()[1]; call.AgentId != "chat" || call.StartId != "start" || call.RunId != "run-1" || call.GetBrowserTab().GetAction() != "read" {
		t.Fatalf("The browser relay lost the authenticated caller or action: %v", call)
	}
	report, refusal := toolRequest("submit_session_report", json.RawMessage(`{"outcome":"A timeout","improvement":"Set a deadline","category":"rule"}`))
	if refusal != "" {
		t.Fatal(refusal)
	}
	// The turn of the request names it, whatever the call says.
	r.mu.Lock()
	l.turn = newRunnerTurn(7)
	l.turn.closing = "request-1"
	r.mu.Unlock()
	report.AgentId, report.StartId, report.ClosingRequestId = "someone-else", "other", "forged"
	if reply, err := r.relayTool(t.Context(), secret, report); err != nil || reply.GetSubmitSessionReport() == nil || toolResult(reply)["isError"] != false {
		t.Fatalf("report relay: %v %v", err, reply)
	}
	if sent := caller.recorded()[2]; sent.AgentId != "chat" || sent.StartId != "start" || sent.ClosingRequestId != "request-1" || sent.GetSubmitSessionReport().GetImprovement() != "Set a deadline" {
		t.Fatal(sent)
	}
	for _, field := range []string{"repository_id", "closing_request_id"} {
		if _, refusal := toolRequest("submit_session_report", json.RawMessage(`{"outcome":"A timeout","improvement":"Set a deadline","`+field+`":"other"}`)); refusal == "" {
			t.Fatal("accepted caller-chosen " + field)
		}
	}
}

// Every try of a report names the turn that made the call, also when a later turn runs by then.
func TestDiscoveryReportNamesItsTurn(t *testing.T) {
	t.Parallel()
	saved := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SubmitDiscoveryReport{SubmitDiscoveryReport: &linkv1.SubmitDiscoveryReportResult{}}}
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{saved, saved, saved}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 1, Tools: caller, toolsSocket: shortRunnerSocket(t),
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	l := newLead("explorer", "start", "run-1")
	l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, explorer: true}.scope()
	r.mu.Lock()
	r.leads["start"] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := r.redeemToolTicket(server.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	for i, call := range []struct {
		id           string
		during, want uint64
	}{{"first", 1, 1}, {"first", 5, 1}, {"second", 5, 5}} {
		r.mu.Lock()
		l.turn = newRunnerTurn(call.during)
		r.mu.Unlock()
		request, refusal := toolRequest(discoveryReportTool, json.RawMessage(`{"report":"One suite."}`))
		if refusal != "" {
			t.Fatal(refusal)
		}
		request.CallId, request.Turn = call.id, 99
		if _, err := r.relayTool(t.Context(), secret, request); err != nil {
			t.Fatal(err)
		}
		if sent := caller.recorded()[i]; sent.GetTurn() != call.want || sent.GetSubmitDiscoveryReport().GetReport() != "One suite." {
			t.Fatalf("The call %s in turn %d reached the server as %v.", call.id, call.during, sent)
		}
	}
}

func TestRepositoryChatToolSet(t *testing.T) {
	t.Parallel()
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 1, Tools: &fakeToolCaller{}, toolsSocket: shortRunnerSocket(t),
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	l := newLead("chat", "start", "run-1")
	l.toolScope = startToolScope(withTools(&linkv1.StartAgent{ChatId: "chat", ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY}))
	r.mu.Lock()
	r.leads[l.id] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}
	names, failure := listToolNames(t, server)
	if failure != "" {
		t.Fatal(failure)
	}
	for _, name := range wantRepositoryTools {
		want := true
		switch name {
		case "start_worker", "read_worker", "stop_worker", "list_workers", "answer_worker",
			"plan_sprint", "update_sprint", "move_sprint", "wait_for_work", "pause_team", "add_tasks", "update_task", "assign_task",
			"write_end_result", "move_project", "start_review_round", "close_review_round":
			want = false
		}
		if slices.Contains(names, name) != want {
			t.Errorf("The chat should list %q = %t, got %v", name, want, names)
		}
	}
}

// TestBoardToolRequests checks that the twelve tools of the board turn their arguments into the
// typed requests of the contract, with words for enumerations and lists for the wrapped lists.
func TestBoardToolRequests(t *testing.T) {
	t.Parallel()
	optional := func(value string) *string { return &value }
	cases := []struct {
		name      string
		arguments string
		want      *linkv1.CallToolRequest
	}{
		{"plan_sprint", `{"name":"Parser","goal":"Parse the input.","epic":"Front","priority":"high","depends_on_sprint_ids":["s-0"],"plan":"Steps.","plan_path":"docs/plan.md"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_PlanSprint{PlanSprint: &linkv1.PlanSprintRequest{
				Name: "Parser", Goal: "Parse the input.", Epic: optional("Front"), Priority: linkv1.SprintPriority_SPRINT_PRIORITY_HIGH,
				DependsOnSprintIds: []string{"s-0"}, Plan: "Steps.", PlanPath: optional("docs/plan.md")}}}},
		{"update_sprint", `{"sprint_id":"s-1","goal":"New goal.","priority":"low","depends_on":["s-0","s-2"]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_UpdateSprint{UpdateSprint: &linkv1.UpdateSprintRequest{
				SprintId: "s-1", Goal: optional("New goal."), Priority: linkv1.SprintPriority_SPRINT_PRIORITY_LOW.Enum(),
				DependsOn: &linkv1.SprintIds{Ids: []string{"s-0", "s-2"}}}}}},
		{"move_sprint", `{"sprint_id":"s-1","to_phase_id":"build","output":"The plan.","output_url":"https://example.com/plan"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveSprint{MoveSprint: &linkv1.MoveSprintRequest{
				SprintId: "s-1", ToPhaseId: "build", Output: "The plan.", OutputUrl: optional("https://example.com/plan")}}}},
		{"add_tasks", `{"sprint_id":"s-1","tasks":[{"title":"Lexer","brief":"Write it.","kind":"build","files":["lex.go"],"done_when":"Tests pass.","complexity":"high"},` +
			`{"title":"Parser","brief":"Parse.","kind":"tests","depends_on":["#1"],"plan_section":"2","complexity":"medium"}]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AddTasks{AddTasks: &linkv1.AddTasksRequest{SprintId: "s-1", Tasks: []*linkv1.TaskSpec{
				{Title: "Lexer", Brief: "Write it.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Files: []string{"lex.go"}, DoneWhen: "Tests pass.",
					Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH},
				{Title: "Parser", Brief: "Parse.", Kind: linkv1.TaskKind_TASK_KIND_TESTS, DependsOn: []string{"#1"}, PlanSection: optional("2"),
					Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
			}}}}},
		{"update_task", `{"task_id":"t-1","title":"Lexer 2","complexity":"low","files":["a.go","b.go"],"depends_on":[],"drop":true}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_UpdateTask{UpdateTask: &linkv1.UpdateTaskRequest{
				TaskId: "t-1", Title: optional("Lexer 2"), Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW.Enum(),
				Files: &linkv1.TaskPaths{Paths: []string{"a.go", "b.go"}}, DependsOn: &linkv1.TaskIds{}, Drop: true}}}},
		{"assign_task", `{"task_id":"t-1","worker_id":"w-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AssignTask{AssignTask: &linkv1.AssignTaskRequest{TaskId: "t-1", WorkerId: "w-1"}}}},
		{"list_tasks", `{"sprint_id":"s-1","states":["queued","claimed"]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ListTasks{ListTasks: &linkv1.ListTasksRequest{SprintId: optional("s-1"),
				States: []linkv1.TaskState{linkv1.TaskState_TASK_STATE_QUEUED, linkv1.TaskState_TASK_STATE_CLAIMED}}}}},
		{"list_tasks", `{}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ListTasks{ListTasks: &linkv1.ListTasksRequest{}}}},
		{"read_task", `{"task_id":"t-1","status_only":true}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadTask{ReadTask: &linkv1.ReadTaskRequest{TaskId: "t-1", StatusOnly: true}}}},
		{"read_task", `{"task_id":"t-1"}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadTask{ReadTask: &linkv1.ReadTaskRequest{TaskId: "t-1"}}}},
		{"read_task", `{"task_id":"t-1","scope_after":0}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadTask{ReadTask: &linkv1.ReadTaskRequest{TaskId: "t-1", ScopeAfter: proto.Uint32(0)}}}},
		{"read_task", `{"task_id":"t-1","scope_after":4}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadTask{ReadTask: &linkv1.ReadTaskRequest{TaskId: "t-1", ScopeAfter: proto.Uint32(4)}}}},
		{"claim_task", `{}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ClaimTask{ClaimTask: &linkv1.ClaimTaskRequest{}}}},
		{"claim_task", `{"task_id":"t-1"}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ClaimTask{ClaimTask: &linkv1.ClaimTaskRequest{TaskId: optional("t-1")}}}},
		{"finish_task", `{"task_id":"t-1","outcome":"handoff","summary":"Half done.","commit":"0123456789abcdef0123456789abcdef01234567","files_changed":["lex.go"]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: &linkv1.FinishTaskRequest{
				TaskId: "t-1", Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "Half done.",
				Commit: optional("0123456789abcdef0123456789abcdef01234567"), FilesChanged: []string{"lex.go"}}}}},
		{"post", `{"to_agent_ids":["a-2"],"to_lead":true,"to_owner":true,"kind":"question","text":"Which file?","needs_reply":true,"reply_to_post_id":"p-1","task_id":"t-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_Post{Post: &linkv1.PostRequest{
				ToAgentIds: []string{"a-2"}, ToLead: true, ToOwner: true, Kind: linkv1.PostKind_POST_KIND_QUESTION, Text: "Which file?",
				NeedsReply: true, ReplyToPostId: optional("p-1"), TaskId: optional("t-1")}}}},
		{"read_posts", `{"include_read":true,"limit":8}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadPosts{ReadPosts: &linkv1.ReadPostsRequest{IncludeRead: true, Limit: 8}}}},
		{"start_worker", `{"role":"builder","task":"","harness":"claude","task_id":"t-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{
				Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Harness: "claude", TaskId: optional("t-1")}}}},
	}
	for _, tc := range cases {
		request, refusal := toolRequest(tc.name, json.RawMessage(tc.arguments))
		if refusal != "" {
			t.Fatalf("%s %s was refused: %s", tc.name, tc.arguments, refusal)
		}
		if !proto.Equal(request, tc.want) {
			t.Fatalf("%s %s became %v, want %v", tc.name, tc.arguments, request, tc.want)
		}
	}

	refused := []struct{ name, arguments string }{
		{"plan_sprint", `{"name":"Parser","goal":"x","statement":[1]}`},     // Not an argument.
		{"plan_sprint", `{"name":"Parser","goal":"x","priority":"urgent"}`}, // Not a word of the enumeration.
		{"plan_sprint", `{"name":"Parser","goal":"x","priority":"unspecified"}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","finding":[]}`}, // Not an argument.
		{"add_tasks", `{"sprint_id":"s-1","tasks":[{"title":"x","brief":"y","owner":"me"}]}`},
		{"add_tasks", `{"sprint_id":"s-1","tasks":{"title":"x"}}`},
		{"read_posts", `{"limit":-1}`},
		{"read_posts", `{"limit":1.5}`},
		{"read_posts", `{"limit":"8"}`},
		{"read_task", `{"task_id":"t-1","scope_after":-1}`},
		{"post", `{"text":"a\u0000b","kind":"note"}`},
		{"post", `{"to_lead":"yes","kind":"note","text":"x"}`},
		{"list_tasks", `[]`},
		// A task has no points since the owner's decision of 2026-12-06 (issue 1635).
		{"update_task", `{"task_id":"t-1","points":5}`},
		{"add_tasks", `{"sprint_id":"s-1","tasks":[{"title":"x","brief":"y","kind":"build","complexity":"low","points":3}]}`},
	}
	for _, tc := range refused {
		if request, refusal := toolRequest(tc.name, json.RawMessage(tc.arguments)); refusal == "" {
			t.Fatalf("%s %s was not refused, it became %v", tc.name, tc.arguments, request)
		}
	}
}

// TestBoardToolSchemas checks that every argument that a schema of the board offers names a field
// of its request in the contract, and every word of an enumeration names a value.
func TestBoardToolSchemas(t *testing.T) {
	t.Parallel()
	request := (&linkv1.CallToolRequest{}).ProtoReflect().Descriptor()
	var check func(tool string, message protoreflect.MessageDescriptor, schema map[string]any)
	check = func(tool string, message protoreflect.MessageDescriptor, schema map[string]any) {
		properties, _ := schema["properties"].(map[string]any)
		if len(properties) == 0 && tool != "claim_task" {
			if message.Fields().Len() > 0 && tool != "list_tasks" && tool != "read_posts" {
				t.Fatalf("the schema of %s offers no arguments", tool)
			}
		}
		for key, value := range properties {
			node, _ := value.(map[string]any)
			field := message.Fields().ByName(protoreflect.Name(key))
			if field == nil {
				t.Fatalf("the argument %s of %s is no field of %s", key, tool, message.FullName())
			}
			if node["description"] == "" || node["description"] == nil {
				t.Fatalf("the argument %s of %s has no description", key, tool)
			}
			if field.Enum() != nil {
				words, _ := node["enum"].([]string)
				if field.IsList() {
					items, _ := node["items"].(map[string]any)
					words, _ = items["enum"].([]string)
				}
				if len(words) == 0 {
					t.Fatalf("the argument %s of %s lists no words", key, tool)
				}
				for _, word := range words {
					if field.Enum().Values().ByName(protoreflect.Name(enumPrefix(field.Enum())+strings.ToUpper(word))) == nil {
						t.Fatalf("the word %s of %s.%s names no value of %s", word, tool, key, field.Enum().FullName())
					}
				}
			}
			if field.Message() != nil && field.IsList() {
				items, _ := node["items"].(map[string]any)
				check(tool, field.Message(), items)
			}
		}
	}
	want := make(map[string]bool)
	for _, names := range [][]string{wantLeadTools, wantWorkerTools, wantRepositoryTools, wantArchitectureTools, mapToolNames, wantUIImportTools, {"start_import_preview", "defer_import_baseline", "read_import_extras", "finish_import", "propose_promotion", "propose_starter"}, {"return_result", "decide_step", discoveryReportTool, "submit_import_review"}} {
		for _, name := range names {
			want[name] = true
		}
	}
	for _, definition := range toolDefinitions() {
		name, _ := definition["name"].(string)
		if !want[name] {
			t.Fatalf("the tool server defines an unexpected or duplicate tool %q", name)
		}
		delete(want, name)
		// The eight Architecture tools share one arm of the contract, so no arm has their names.
		// TestArchitectureToolSchemas checks their definitions.
		if slices.Contains(wantProjectTools, name) || slices.Contains(wantArchitectureTools, name) || slices.Contains(mapToolNames, name) {
			continue
		}
		field := request.Fields().ByName(protoreflect.Name(name))
		if field == nil || field.ContainingOneof() == nil || field.ContainingOneof().Name() != "tool" {
			t.Fatalf("the tool %s is no arm of CallToolRequest.tool", name)
		}
		if description, _ := definition["description"].(string); description == "" {
			t.Fatalf("the tool %s has no description", name)
		}
		schema, _ := definition["inputSchema"].(map[string]any)
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Fatalf("the schema of %s is not a closed object", name)
		}
		if name == "capture_ui_page" || name == "check_ui_item" {
			// The named OpenPencil operations share the list schema.
			fields := schema["properties"].(map[string]any)
			if len(fields) != 9 || fields["cursor"] == nil || fields["cancel"] == nil || fields["list_queued"] == nil || fields["agent_id"] == nil || fields["list_id"] == nil || fields["detail_key"] == nil || fields["offset"] == nil || fields["preview_id"] == nil {
				t.Fatal(name, fields)
			}
			states := fields["states"].(map[string]any)
			item := states["items"].(map[string]any)["properties"].(map[string]any)
			if states["maxItems"] != 128 || item["key"] == nil || (item["script"] != nil) != (name == "capture_ui_page") {
				t.Fatal(name, states)
			}
			if script, ok := item["script"].(map[string]any); ok {
				check(name, (&linkv1.UiPageScript{}).ProtoReflect().Descriptor(), script)
			}
			continue
		}
		check(name, field.Message(), schema)
	}
	for name := range want {
		t.Errorf("the tool server is missing the definition for %q", name)
	}
}

// TestBoardToolResults checks that the results of the board reach the agent as JSON with words for
// enumerations, the time of a post, and without absent optional fields.
func TestBoardToolResults(t *testing.T) {
	t.Parallel()
	sent := time.Date(2026, 12, 1, 10, 30, 0, 0, time.UTC)
	cases := []struct {
		response *linkv1.CallToolResponse
		want     string
	}{
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadTask{ReadTask: &linkv1.ReadTaskResult{
			Task: &linkv1.TaskSummary{TaskId: "t-1", SprintId: "s-1", Label: "1.1", Title: "Lexer", Kind: linkv1.TaskKind_TASK_KIND_BUILD,
				State: linkv1.TaskState_TASK_STATE_CLAIMED, HolderName: "Builder 1",
				Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
			SprintLabel: "1", Brief: "Write it.", Files: []string{"lex.go"},
			AcceptedTestFailures: []*webv1.AcceptedTestFailure{{SuiteKey: "unit", Os: "linux", Tests: []string{"TestExisting"}, BaseCommit: "base", BaseRunId: "prior", RunId: "current"}},
			DependsOn:            []*linkv1.TaskRef{{TaskId: "t-0", Label: "1.0"}},
			Outcome:              linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF.Enum(), Summary: "Half.", HandoffNote: "Half."}}},
			`{"accepted_test_failures":[{"base_commit":"base","base_run_id":"prior","os":"linux","run_id":"current","suite_key":"unit","tests":["TestExisting"]}],` +
				`"brief":"Write it.","depends_on":[{"label":"1.0","task_id":"t-0"}],"done_when":"","files":["lex.go"],"handoff_note":"Half.",` +
				`"outcome":"handoff","sprint_label":"1","summary":"Half.","summary_cut":false,"task":{"classification_revision":0,"complexity":"medium","complexity_reason":"","holder_ended":false,"holder_name":"Builder 1","kind":"build",` +
				`"label":"1.1","last_event":0,"paired_assignment_id":"","read_only_boundary":false,"required_capabilities":[],"reviewed_subject_id":"","sprint_id":"s-1","state":"claimed","task_id":"t-1","title":"Lexer","whole_flow_review":false,"work_area":"unspecified"}}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadTask{ReadTask: &linkv1.ReadTaskResult{
			Scope: proto.String("E4 excluded by the owner."), NextScopeAfter: proto.Uint32(4)}}},
			`{"next_scope_after":4,"scope":"E4 excluded by the owner."}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadTask{ReadTask: &linkv1.ReadTaskResult{
			Scope: proto.String("")}}},
			`{"scope":""}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_MoveSprint{MoveSprint: &linkv1.MoveSprintResult{
			PhaseId: "build", Lane: linkv1.SprintLane_SPRINT_LANE_IN_PROGRESS}}},
			`{"lane":"in_progress","phase_id":"build"}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_AssignTask{AssignTask: &linkv1.AssignTaskResult{
			Delivery: linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_BEGAN_TURN, Turn: 7}}},
			`{"delivery":"began_turn","turn":7}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadPosts{ReadPosts: &linkv1.ReadPostsResult{Posts: []*linkv1.PostView{{
			PostId: "p-1", ChannelName: "Team of Project lead", AuthorName: "Owner", FromOwner: true, Kind: linkv1.PostKind_POST_KIND_ANSWER,
			Text: "Use lex.go.", SentAt: timestamppb.New(sent)}}, More: true}}},
			`{"more":true,"posts":[{"action_required":false,"author_name":"Owner","channel_name":"Team of Project lead","from_owner":true,"kind":"answer",` +
				`"needs_reply":false,"post_id":"p-1","sent_at":"2026-12-01T10:30:00Z","status":"unspecified","text":"Use lex.go.","to_agent_ids":[],"to_owner":false,"wake_outcomes":[]}]}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListTasks{ListTasks: &linkv1.ListTasksResult{}}},
			`{"more":false,"tasks":[]}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{
			State: "started", WorkerId: "w-1", Name: "Builder 1", Harness: "claude", TaskLabel: proto.String("1.1")}}},
			`{"effort_id":"","harness":"claude","model_id":"","name":"Builder 1","state":"started","task_label":"1.1","worker_id":"w-1"}`},
	}
	for _, tc := range cases {
		result := toolResult(tc.response)
		content, _ := result["content"].([]map[string]string)
		if result["isError"] != false || len(content) != 1 || content[0]["text"] != tc.want {
			t.Fatalf("the result %v reached the agent as %v, want %s", tc.response, result, tc.want)
		}
	}
}

// TestCodexApprovesBoardTools checks that a Codex agent's call of a board tool of the server lgtm
// is approved like the tools of sprint 7, and that a name outside the server's tools is not.
func TestCodexApprovesBoardTools(t *testing.T) {
	t.Parallel()
	for _, tool := range append(slices.Clone(wantLeadTools), "claim_task", "finish_task") {
		calls := &codexCalls{}
		calls.observe(&toolFrame{id: "call-1", start: true, mcp: true, server: toolsServerName, tool: tool, status: "in_progress"})
		if !calls.approves(acpPermission{mcpApproval: true, callID: "call-1"}, slices.Concat(leadToolNames, workerToolNames)) {
			t.Fatalf("a Codex call of %s was not approved", tool)
		}
	}
	calls := &codexCalls{}
	calls.observe(&toolFrame{id: "call-1", start: true, mcp: true, server: toolsServerName, tool: "decide_statement", status: "in_progress"})
	if calls.approves(acpPermission{mcpApproval: true, callID: "call-1"}, slices.Concat(leadToolNames, workerToolNames)) {
		t.Fatal("a Codex call of a tool that the server lgtm does not offer was approved")
	}
}
