package agents

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// The two tools that sprint B of the build loop gives a lead (item s1-loop-B-C1).
var wantSprintBLeadTools = []string{"write_end_result", "move_project"}

// TestSprintBToolRequests checks that the new tools and the new fields of sprint B turn their
// arguments into the typed requests of the contract.
func TestSprintBToolRequests(t *testing.T) {
	t.Parallel()
	number := func(value uint32) *uint32 { return &value }
	fix := true
	cases := []struct {
		name      string
		arguments string
		want      *linkv1.CallToolRequest
	}{
		{"write_end_result", `{"statements":[{"text":"A user signs in."},{"number":2,"text":"No admin page.","exclusion":true}],"remove_numbers":[3],"next_steps":"Plan the sign-in."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_WriteEndResult{WriteEndResult: &linkv1.WriteEndResultRequest{
				Statements:    []*linkv1.StatementSpec{{Text: "A user signs in."}, {Number: number(2), Text: "No admin page.", Exclusion: true}},
				RemoveNumbers: []uint32{3}, NextSteps: proto.String("Plan the sign-in.")}}}},
		{"write_end_result", `{"screens_change":false}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_WriteEndResult{WriteEndResult: &linkv1.WriteEndResultRequest{
				ScreensChange: proto.Bool(false)}}}},
		{"write_end_result", `{"statements":[{"text":"The owner approves each sign-in.","proposed":true,` +
			`"failure_prevented":"A stranger signs in.","owner_work":"Check each request.","can_defer":false}]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_WriteEndResult{WriteEndResult: &linkv1.WriteEndResultRequest{
				Statements: []*linkv1.StatementSpec{{Text: "The owner approves each sign-in.", Proposed: true,
					FailurePrevented: "A stranger signs in.", OwnerWork: "Check each request.", CanDefer: proto.Bool(false)}}}}}},
		{"move_project", `{"to_phase_id":"design","output":"The end result is agreed.","output_url":"https://example.com/end"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveProject{MoveProject: &linkv1.MoveProjectRequest{
				ToPhaseId: "design", Output: "The end result is agreed.", OutputUrl: proto.String("https://example.com/end")}}}},
		{"start_worker", `{"role":"team_lead","sprint_id":"s-1","task":"Run sprint 1."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{
				Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, Task: "Run sprint 1.", SprintId: proto.String("s-1")}}}},
		{"start_worker", `{"role":"reviewer","task_id":"t-2"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{
				Role: linkv1.WorkerRole_WORKER_ROLE_REVIEWER, TaskId: proto.String("t-2")}}}},
		{"plan_sprint", `{"name":"Fix","goal":"Fix the crash.","statements":[1,4],"fix":true,"fix_reason":"The parser crashes."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_PlanSprint{PlanSprint: &linkv1.PlanSprintRequest{
				Name: "Fix", Goal: "Fix the crash.", Statements: []uint32{1, 4}, Fix: true, FixReason: proto.String("The parser crashes.")}}}},
		{"update_sprint", `{"sprint_id":"s-1","statements":[2],"fix":true,"fix_reason":"A crash."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_UpdateSprint{UpdateSprint: &linkv1.UpdateSprintRequest{
				SprintId: "s-1", Statements: &linkv1.StatementNumbers{Numbers: []uint32{2}}, Fix: &fix, FixReason: proto.String("A crash.")}}}},
		{"update_sprint", `{"sprint_id":"s-1","statements":[]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_UpdateSprint{UpdateSprint: &linkv1.UpdateSprintRequest{
				SprintId: "s-1", Statements: &linkv1.StatementNumbers{}}}}},
		{"add_tasks", `{"sprint_id":"s-1","tasks":[{"title":"Tests","brief":"Write them.","kind":"tests"},{"title":"Build","brief":"Build it.","kind":"build","tests_task_id":"#1"}]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AddTasks{AddTasks: &linkv1.AddTasksRequest{SprintId: "s-1", Tasks: []*linkv1.TaskSpec{
				{Title: "Tests", Brief: "Write them.", Kind: linkv1.TaskKind_TASK_KIND_TESTS},
				{Title: "Build", Brief: "Build it.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, TestsTaskId: proto.String("#1")},
			}}}}},
		{"update_task", `{"task_id":"t-2","tests_task_id":""}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_UpdateTask{UpdateTask: &linkv1.UpdateTaskRequest{
				TaskId: "t-2", TestsTaskId: proto.String("")}}}},
		{"move_sprint", `{"sprint_id":"s-1","to_phase_id":"done","users_cannot_see":true}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveSprint{MoveSprint: &linkv1.MoveSprintRequest{
				SprintId: "s-1", ToPhaseId: "done", UsersCannotSee: true}}}},
		{"finish_task", `{"task_id":"t-3","outcome":"complete","summary":"One fault.","verdict":"changes","grade":6,"flags":["unverified_claim","stub"]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: &linkv1.FinishTaskRequest{
				TaskId: "t-3", Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "One fault.",
				Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Grade: number(6),
				Flags: []linkv1.LedgerFlag{linkv1.LedgerFlag_LEDGER_FLAG_UNVERIFIED_CLAIM, linkv1.LedgerFlag_LEDGER_FLAG_STUB}}}}},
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
		{"start_worker", `{"role":"project_lead","task":"x"}`},
		{"start_worker", `{"role":"team_lead","sprint_id":"s\u0000"}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","verdict":"fail"}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","flags":["lazy"]}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","grade":-1}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","findings":[{"text":"x","grade":3}]}`}, // Not a field of a finding.
		{"write_end_result", `{"statements":[{"text":"x","owner":"me"}]}`},
		{"write_end_result", `{"statements":[{"number":1.5,"text":"x"}]}`},
		{"write_end_result", `{"statements":[{"text":"x","can_defer":"false"}]}`},
		{"write_end_result", `{"statements":[{"text":"x","proposed":1}]}`},
		{"write_end_result", `{"statements":[{"text":"x","owner_approved":true}]}`},
		{"write_end_result", `{"statements":[{"text":"x","proposed":true,"owner_work":"None.","can_defer":true}]}`},
		{"write_end_result", `{"statements":[{"text":"x","proposed":true,"failure_prevented":"Lost data.","owner_work":" ","can_defer":false}]}`},
		{"write_end_result", `{"statements":[{"text":"x","proposed":true,"failure_prevented":"Lost data.","owner_work":"None."}]}`},
		{"plan_sprint", `{"name":"x","goal":"y","statements":["E1"]}`},
		{"move_project", `{"to_phase_id":"design","users_cannot_see":true}`},
	}
	for _, tc := range refused {
		if request, refusal := toolRequest(tc.name, json.RawMessage(tc.arguments)); refusal == "" {
			t.Fatalf("%s %s was not refused, it became %v", tc.name, tc.arguments, request)
		}
	}
}

// TestSprintBToolSchemas checks that the schemas offer the arguments of sprint B under the
// contract's names, and that start_worker no longer requires a harness.
func TestSprintBToolSchemas(t *testing.T) {
	t.Parallel()
	offered := map[string][]string{
		"write_end_result": {"statements", "remove_numbers", "next_steps", "screens_change"},
		"move_project":     {"to_phase_id", "output", "output_url"},
		"start_worker":     {"sprint_id"},
		"plan_sprint":      {"statements", "fix", "fix_reason"},
		"update_sprint":    {"statements", "fix", "fix_reason"},
		"update_task":      {"tests_task_id"},
		"move_sprint":      {"users_cannot_see"},
		"finish_task":      {"verdict", "grade", "flags"},
	}
	schemas := map[string]map[string]any{}
	for _, definition := range toolDefinitions() {
		name, _ := definition["name"].(string)
		schemas[name], _ = definition["inputSchema"].(map[string]any)
	}
	for tool, keys := range offered {
		properties, _ := schemas[tool]["properties"].(map[string]any)
		for _, key := range keys {
			if properties[key] == nil {
				t.Fatalf("the schema of %s does not offer %s", tool, key)
			}
		}
	}
	statement := schemas["write_end_result"]["properties"].(map[string]any)["statements"].(map[string]any)["items"].(map[string]any)
	if required, _ := statement["required"].([]string); !slices.Equal(required, []string{"text"}) || statement["additionalProperties"] != false {
		t.Fatalf("A requested statement must still accept just its text in a closed object, got %v", statement)
	}
	fields := statement["properties"].(map[string]any)
	for _, key := range []string{"proposed", "can_defer"} {
		if field, _ := fields[key].(map[string]any); field["type"] != "boolean" {
			t.Errorf("A statement must offer %s as a boolean, got %v", key, field)
		}
	}
	for _, key := range []string{"failure_prevented", "owner_work"} {
		if field, _ := fields[key].(map[string]any); field["type"] != "string" || field["maxLength"] != 512 {
			t.Errorf("A statement must offer %s as text of at most 512 bytes, got %v", key, field)
		}
	}
	spec, _ := schemas["add_tasks"]["properties"].(map[string]any)["tasks"].(map[string]any)["items"].(map[string]any)
	if properties, _ := spec["properties"].(map[string]any); properties["tests_task_id"] == nil {
		t.Fatal("a task of add_tasks does not offer tests_task_id")
	}
	required, _ := schemas["start_worker"]["required"].([]string)
	if slices.Contains(required, "harness") {
		t.Fatal("start_worker still requires a harness, which LGTM Studio may now choose")
	}
	role, _ := schemas["start_worker"]["properties"].(map[string]any)["role"].(map[string]any)
	if words, _ := role["enum"].([]string); !slices.Contains(words, "team_lead") {
		t.Fatalf("start_worker offers the roles %v, without team_lead", words)
	}
}

// TestSprintBToolSets checks that a lead and the agent of a repository list the two new tools,
// that a worker does not, and that a lead's call of each reaches the link as its typed arm.
func TestSprintBToolSets(t *testing.T) {
	t.Parallel()
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_WriteEndResult{WriteEndResult: &linkv1.WriteEndResultResult{Revision: 2, Numbers: []uint32{1, 2}}}},
		{Result: &linkv1.CallToolResponse_MoveProject{MoveProject: &linkv1.MoveProjectResult{PhaseId: "design"}}},
	}}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 4, Tools: caller,
		Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	grant := func(start string, set linkv1.AgentToolSet) *acpToolServer {
		t.Helper()
		l := newLead("agent-"+start, start, "run-1")
		l.toolScope = testScope{toolSet: set}.scope()
		r.mu.Lock()
		r.leads[start] = l
		r.mu.Unlock()
		server, err := r.grantTools(l)
		if err != nil {
			t.Fatal(err)
		}
		return server
	}

	lead := startFixtureTool(t, grant("start-lead", linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD))
	names, failure, text := listAndCall(t, lead, "write_end_result", map[string]any{
		"statements": []any{
			map[string]any{"text": "A user signs in."},
			map[string]any{"text": "The owner approves each sign-in.", "proposed": true,
				"failure_prevented": "A stranger signs in.", "owner_work": "Check each request.", "can_defer": true},
		}})
	if failure != "" {
		t.Fatalf("the lead's tool server did not list its tools: %s", failure)
	}
	for _, tool := range wantSprintBLeadTools {
		if !slices.Contains(names, tool) {
			t.Fatalf("the lead's tool server lists %q, without %s", names, tool)
		}
	}
	if text != `{"approved_by_extras":false,"numbers":[1,2],"owner_decides":[],"revision":2}` {
		t.Fatalf("write_end_result reached the agent as %s", text)
	}
	if _, _, text = listAndCall(t, lead, "move_project", map[string]any{"to_phase_id": "design"}); text != `{"phase_id":"design"}` {
		t.Fatalf("move_project reached the agent as %s", text)
	}
	recorded := caller.recorded()
	if len(recorded) != 2 || len(recorded[0].GetWriteEndResult().GetStatements()) != 2 ||
		recorded[1].GetMoveProject().GetToPhaseId() != "design" || recorded[1].GetAgentId() != "agent-start-lead" {
		t.Fatalf("the link received %v", recorded)
	}
	statements := recorded[0].GetWriteEndResult().GetStatements()
	if statements[0].Text != "A user signs in." || statements[0].Proposed || statements[0].CanDefer != nil ||
		!statements[1].Proposed || !statements[1].GetCanDefer() || statements[1].OwnerWork != "Check each request." {
		t.Fatalf("the link lost the distinction between the request and the proposal: %v", statements)
	}

	names, _ = listToolNames(t, grant("start-repository", linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY))
	for _, tool := range wantSprintBLeadTools {
		if !slices.Contains(names, tool) {
			t.Fatalf("the repository's tool server lists %q, without %s", names, tool)
		}
	}
	names, _ = listToolNames(t, grant("start-worker", linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER))
	if !slices.Equal(names, wantWorkerTools) {
		t.Fatalf("the worker's tool server lists %q, want %q", names, wantWorkerTools)
	}
}

// TestSprintBStartWorkerResult checks that start_worker's answer says when a review runs on the
// vendor of its subject.
func TestSprintBStartWorkerResult(t *testing.T) {
	t.Parallel()
	result := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{
		WorkerId: "w-2", Name: "Reviewer 1", Harness: "claude", TaskLabel: proto.String("1.2"), SameVendor: true}}})
	content, _ := result["content"].([]map[string]string)
	want := `{"effort_id":"","harness":"claude","model_id":"","name":"Reviewer 1","same_vendor":true,"task_label":"1.2","worker_id":"w-2"}`
	if result["isError"] != false || len(content) != 1 || content[0]["text"] != want {
		t.Fatalf("the result reached the agent as %v, want %s", result, want)
	}
}

// TestCodexApprovesSprintBTools checks that a Codex lead's call of a new tool is approved.
func TestCodexApprovesSprintBTools(t *testing.T) {
	t.Parallel()
	for _, tool := range wantSprintBLeadTools {
		calls := &codexCalls{}
		calls.observe(&toolFrame{id: "call-1", start: true, mcp: true, server: toolsServerName, tool: tool, status: "in_progress"})
		if !calls.approves(acpPermission{mcpApproval: true, callID: "call-1"}, leadToolNames) {
			t.Fatalf("a Codex call of %s was not approved", tool)
		}
	}
}

// TestSprintBReviewerWorktreeStartPoint checks the reviewer's start point of sprint B: a reviewer's
// new branch starts from the reviewed commit, or from the head of a named branch, while the
// holder's worktree still holds that branch.
func TestSprintBReviewerWorktreeStartPoint(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	builder, reason := openWorktree(t.Context(), f.workspace, "builder-1", f.request("lgtm/builder-aaaaaa"))
	if builder == nil {
		t.Fatalf("the builder's worktree was refused, reason %d", reason)
	}
	_ = builder.Dir.Close()
	f.run(t, builder.Path, "commit", "--quiet", "--allow-empty", "-m", "the builder's work")
	subject := f.run(t, builder.Path, "rev-parse", "HEAD")
	f.run(t, builder.Path, "commit", "--quiet", "--allow-empty", "-m", "the builder's later work")
	tip := f.run(t, builder.Path, "rev-parse", "HEAD")

	for _, tc := range []struct{ agent, branch, point, want string }{
		{"reviewer-1", "lgtm/review-bbbbbb", subject, subject},
		{"reviewer-2", "lgtm/review-cccccc", "lgtm/builder-aaaaaa", tip},
	} {
		request := f.request(tc.branch)
		request.AgentId, request.WorktreeStartPoint = tc.agent, proto.String(tc.point)
		checkout, reason := openWorktree(t.Context(), f.workspace, tc.agent, request)
		if checkout == nil {
			t.Fatalf("the reviewer's worktree from %s was refused, reason %d", tc.point, reason)
		}
		_ = checkout.Dir.Close()
		if got := f.run(t, checkout.Path, "rev-parse", "HEAD"); got != tc.want {
			t.Fatalf("the reviewer's worktree from %s starts at %s, want %s", tc.point, got, tc.want)
		}
	}
	if f.run(t, builder.Path, "rev-parse", "HEAD") != tip {
		t.Fatal("the builder's branch must not move")
	}
}
