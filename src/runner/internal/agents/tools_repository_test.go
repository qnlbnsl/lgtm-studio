package agents

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

// The tools of the agent of a repository, in the order of the tool server's list (item
// s1-repo-C3).
var wantProjectTools = []string{"start_project", "list_projects", "read_project", "stop_project",
	"merge_project", "archive_project", "restore_project", "delete_project", "list_plan", "set_plan_goal", "remove_plan_goal", "set_read_up"}

func TestRepositoryChatPostSchema(t *testing.T) {
	chat := startToolScope(withTools(&linkv1.StartAgent{ChatId: "chat", ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY}))
	for _, d := range chat.definitions() {
		if d["name"] != "post" {
			continue
		}
		schema := d["inputSchema"].(map[string]any)
		props := schema["properties"].(map[string]any)
		if props["to_project_id"] == nil || !slices.Contains(schema["required"].([]string), "to_project_id") {
			t.Fatal("Repository chat must address a project")
		}
		for key := range props {
			if strings.HasPrefix(key, "to_") && key != "to_project_id" {
				t.Fatal(key)
			}
		}
		return
	}
	t.Fatal("Repository chat cannot post")
}

// TestRepositoryToolSet checks that the agent of a repository lists the tools of a lead and the
// tools for projects, the plan and chats. No other set lists these tools.
func TestRepositoryToolSet(t *testing.T) {
	t.Parallel()
	names := func(set linkv1.AgentToolSet) []string {
		list := []string{}
		for _, definition := range toolsOfSet(set) {
			name, _ := definition["name"].(string)
			list = append(list, name)
		}
		return list
	}
	if got := names(linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY); !slices.Equal(got, wantRepositoryTools) {
		t.Fatalf("the agent of a repository lists %q, want %q", got, wantRepositoryTools)
	}
	for _, set := range []linkv1.AgentToolSet{linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD, linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER} {
		for _, name := range names(set) {
			if slices.Contains(wantProjectTools, name) {
				t.Fatalf("the set %s lists %s", set, name)
			}
		}
	}
}

// TestRepositoryToolRequests checks that the repository tools turn their arguments into the typed
// requests of the contract, that an empty optional text is absent, and that a wrong argument is
// refused before it reaches the server.
func TestRepositoryToolRequests(t *testing.T) {
	t.Parallel()
	optional := func(value string) *string { return &value }
	cases := []struct {
		name      string
		arguments string
		want      *linkv1.CallToolRequest
	}{
		{"start_project", `{"goal":"Import the data.","harness":"codex","complexity":"high","model_id":"gpt-6.2-sol","effort_id":"high",` +
			`"permission_level":"edit_without_asking","merge_target":"lgtm/work","plan_goal_id":"g-1","work_area":"backend","user_model_grant_id":"grant-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartProject{StartProject: &linkv1.StartProjectRequest{
				Goal: "Import the data.", Harness: "codex", WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, UserModelGrantId: optional("grant-1"), Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH,
				ModelId: optional("gpt-6.2-sol"), EffortId: optional("high"),
				PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING.Enum(),
				MergeTarget:     optional("lgtm/work"), PlanGoalId: optional("g-1")}}}},
		// An empty optional text is the server's default, as for start_worker.
		{"start_project", `{"goal":"Import the data.","harness":"claude","complexity":"low","model_id":"","effort_id":"","merge_target":"","plan_goal_id":""}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartProject{StartProject: &linkv1.StartProjectRequest{
				Goal: "Import the data.", Harness: "claude", Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW}}}},
		{"list_projects", `{"include_archived":true}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ListProjects{ListProjects: &linkv1.ListProjectsRequest{IncludeArchived: true}}}},
		{"list_projects", `{}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ListProjects{ListProjects: &linkv1.ListProjectsRequest{}}}},
		{"read_project", `{"project_id":"p-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadProject{ReadProject: &linkv1.ReadProjectRequest{ProjectId: "p-1"}}}},
		{"message_project", `{"project_id":"p-1","text":"Bring the branch up to date."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MessageProject{MessageProject: &linkv1.MessageProjectRequest{
				ProjectId: "p-1", Text: "Bring the branch up to date."}}}},
		{"stop_project", `{"project_id":"p-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StopProject{StopProject: &linkv1.StopProjectRequest{ProjectId: "p-1"}}}},
		{"merge_project", `{"project_id":"p-1","message":"Merge the import."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MergeProject{MergeProject: &linkv1.MergeProjectRequest{
				ProjectId: "p-1", Message: optional("Merge the import.")}}}},
		{"merge_project", `{"project_id":"p-1","message":""}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MergeProject{MergeProject: &linkv1.MergeProjectRequest{ProjectId: "p-1"}}}},
		{"archive_project", `{"project_id":"p-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ArchiveProject{ArchiveProject: &linkv1.ArchiveProjectRequest{ProjectId: "p-1"}}}},
		{"restore_project", `{"project_id":"p-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RestoreProject{RestoreProject: &linkv1.RestoreProjectRequest{ProjectId: "p-1"}}}},
		{"delete_project", `{"project_id":"p-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_DeleteProject{DeleteProject: &linkv1.DeleteProjectRequest{ProjectId: "p-1"}}}},
		{"list_plan", `{}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ListPlan{ListPlan: &linkv1.ListPlanRequest{}}}},
		{"set_plan_goal", `{"title":"Import the data","state":"open","note":"After the parser."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_SetPlanGoal{SetPlanGoal: &linkv1.SetPlanGoalRequest{
				Title: "Import the data", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_OPEN, Note: optional("After the parser.")}}}},
		{"set_plan_goal", `{"goal_id":"g-1","title":"Import the data","state":"done"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_SetPlanGoal{SetPlanGoal: &linkv1.SetPlanGoalRequest{
				GoalId: optional("g-1"), Title: "Import the data", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE}}}},
		{"set_plan_goal", `{"goal_id":"","title":"Import the data"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_SetPlanGoal{SetPlanGoal: &linkv1.SetPlanGoalRequest{Title: "Import the data"}}}},
		{"remove_plan_goal", `{"goal_id":"g-1"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RemovePlanGoal{RemovePlanGoal: &linkv1.RemovePlanGoalRequest{GoalId: "g-1"}}}},
		{"propose_promotion", `{"goal":"Import the data."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ProposePromotion{ProposePromotion: &linkv1.ProposePromotionRequest{Goal: "Import the data."}}}},
		{"set_read_up", `{"text":"The importer reads CSV files."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_SetReadUp{SetReadUp: &linkv1.SetReadUpRequest{Text: "The importer reads CSV files."}}}},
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
		{"start_project", `{"goal":"x","harness":"claude","complexity":"extreme"}`},
		{"start_project", `{"goal":"x","harness":"claude","complexity":"unspecified"}`},
		{"start_project", `{"goal":"x","harness":"claude","permission_level":"root"}`},
		{"start_project", `{"goal":"x","harness":"claude","worktree":"/tmp"}`}, // Not an argument of the tool.
		{"start_project", `{"goal":"a\u0000b","harness":"claude"}`},
		{"start_project", `{"goal":7,"harness":"claude"}`},
		{"list_projects", `{"archived":true}`},
		{"read_project", `{"project_id":["p-1"]}`},
		{"merge_project", `{"project_id":"p-1","target":"main"}`},
		{"set_plan_goal", `{"title":"x","state":"closed"}`},
		{"set_plan_goal", `{"title":"x","project_id":"p-1"}`}, // A line's project is linked by start_project.
		{"remove_plan_goal", `[]`},
		{"propose_promotion", `{"goal":"Import","chat_id":"other"}`},
		{"propose_promotion", `{"goal":"Import","accept":true}`},
		{"set_read_up", `{"text":"Update","repository_id":"other"}`},
		{"set_read_up", `{"text":true}`},
	}
	for _, tc := range refused {
		if request, refusal := toolRequest(tc.name, json.RawMessage(tc.arguments)); refusal == "" {
			t.Fatalf("%s %s was not refused, it became %v", tc.name, tc.arguments, request)
		}
	}
}

// TestRepositoryToolSchemas checks that every argument of the repository schemas names a field of its
// request, every word names a value of its enumeration, the required arguments are those of the
// design, and the limits are the contract's.
func TestRepositoryToolSchemas(t *testing.T) {
	t.Parallel()
	request := (&linkv1.CallToolRequest{}).ProtoReflect().Descriptor()
	required := map[string][]string{
		"start_project": {"goal"}, "list_projects": nil, "read_project": {"project_id"},
		"stop_project": {"project_id"}, "merge_project": {"project_id"},
		"archive_project": {"project_id"}, "restore_project": {"project_id"}, "delete_project": {"project_id"}, "list_plan": nil, "set_plan_goal": {"title"}, "remove_plan_goal": {"goal_id"},
		"propose_promotion": {"goal"}, "set_read_up": {"text"},
	}
	limits := map[string]int{"start_project.goal": 32768, "merge_project.message": 4096,
		"set_plan_goal.title": 256, "set_plan_goal.note": 512, "propose_promotion.goal": 32768, "set_read_up.text": 16384}
	found := 0
	for _, definition := range toolDefinitions() {
		name, _ := definition["name"].(string)
		want, isProjectTool := required[name]
		if !isProjectTool {
			continue
		}
		found++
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
		got, _ := schema["required"].([]string)
		if !slices.Equal(got, want) {
			t.Fatalf("the schema of %s requires %q, want %q", name, got, want)
		}
		properties, _ := schema["properties"].(map[string]any)
		fields := field.Message().Fields()
		advertised := 0
		for i := range fields.Len() {
			if !fields.Get(i).Options().(*descriptorpb.FieldOptions).GetDeprecated() {
				advertised++
			}
		}
		if len(properties) != advertised {
			t.Fatalf("the schema of %s offers %d arguments, and its request has %d current fields", name, len(properties), advertised)
		}
		for key, value := range properties {
			node, _ := value.(map[string]any)
			argument := field.Message().Fields().ByName(protoreflect.Name(key))
			if argument == nil {
				t.Fatalf("the argument %s of %s is no field of %s", key, name, field.Message().FullName())
			}
			if description, _ := node["description"].(string); description == "" {
				t.Fatalf("the argument %s of %s has no description", key, name)
			}
			if limit, has := limits[name+"."+key]; has && node["maxLength"] != limit {
				t.Fatalf("the argument %s of %s has the limit %v, want %d", key, name, node["maxLength"], limit)
			}
			if argument.Enum() != nil {
				words, _ := node["enum"].([]string)
				if len(words) == 0 {
					t.Fatalf("the argument %s of %s lists no words", key, name)
				}
				for _, word := range words {
					if argument.Enum().Values().ByName(protoreflect.Name(enumPrefix(argument.Enum())+strings.ToUpper(word))) == nil {
						t.Fatalf("the word %s of %s.%s names no value of %s", word, name, key, argument.Enum().FullName())
					}
				}
			}
		}
	}
	if found != len(required) {
		t.Fatalf("the tool server defines %d of the expected repository tools", found)
	}
}

// TestRepositoryToolResults checks that the results of the repository tools reach the agent as JSON with
// words for enumerations and without absent optional fields, and that an empty result says what
// happened.
func TestRepositoryToolResults(t *testing.T) {
	t.Parallel()
	turn := uint64(4)
	cases := []struct {
		response *linkv1.CallToolResponse
		want     string
	}{
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartProject{StartProject: &linkv1.StartProjectResult{
			ProjectId: "p-1", Name: "Import the data", LeadId: "a-1", Branch: "lgtm/import-the-data-abc123", ModelId: "opus", EffortId: "high"}}},
			`{"branch":"lgtm/import-the-data-abc123","effort_id":"high","lead_id":"a-1","model_id":"opus","name":"Import the data","project_id":"p-1"}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListProjects{ListProjects: &linkv1.ListProjectsResult{Projects: []*linkv1.ProjectSummary{{
			ProjectId: "p-1", Name: "Import", LeadState: linkv1.WorkerState_WORKER_STATE_IDLE, Branch: "lgtm/import-abc123",
			MergeState: linkv1.ProjectMergeState_PROJECT_MERGE_STATE_WAITING_FOR_OWNER, StartedByCaller: true, Archived: true}}}}},
			`{"projects":[{"archived":true,"branch":"lgtm/import-abc123","lead_state":"idle","merge_state":"waiting_for_owner","name":"Import",` +
				`"project_id":"p-1","started_by_caller":true}]}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListProjects{ListProjects: &linkv1.ListProjectsResult{}}},
			`{"projects":[]}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadProject{ReadProject: &linkv1.ReadProjectResult{
			Name: "Import", LeadState: linkv1.WorkerState_WORKER_STATE_WORKING, ActiveTurn: &turn, Branch: "lgtm/import-abc123",
			Folder: "worktrees/a-1", MergeTarget: "main", MergeState: linkv1.ProjectMergeState_PROJECT_MERGE_STATE_REFUSED,
			ConflictedPaths: []string{"a.go"}, LastAnswer: "Done.",
			Workers: []*linkv1.WorkerSummary{{WorkerId: "w-1", Name: "Builder 1", Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER,
				State: linkv1.WorkerState_WORKER_STATE_STOPPED}}}}},
			`{"active_turn":4,"branch":"lgtm/import-abc123","conflicted_paths":["a.go"],"folder":"worktrees/a-1","last_answer":"Done.",` +
				`"last_answer_cut":false,"lead_state":"working","merge_state":"refused","merge_target":"main","name":"Import",` +
				`"workers":[{"name":"Builder 1","requests":[],"requests_left_out":0,"role":"builder","state":"stopped","worker_id":"w-1"}]}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_MessageProject{MessageProject: &linkv1.MessageProjectResult{
			Delivery: linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_STEERED, Turn: 2}}},
			`{"delivery":"steered","turn":2}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StopProject{StopProject: &linkv1.StopProjectResult{}}},
			`{"stop":"asked"}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_MergeProject{MergeProject: &linkv1.MergeProjectResult{
			Outcome: linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_WAITING_FOR_OWNER}}},
			`{"outcome":"waiting_for_owner"}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ArchiveProject{ArchiveProject: &linkv1.ArchiveProjectResult{}}},
			`{"archived":true}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RestoreProject{RestoreProject: &linkv1.RestoreProjectResult{}}},
			`{"restored":true}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_DeleteProject{DeleteProject: &linkv1.DeleteProjectResult{}}},
			`{"deleted":true}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListPlan{ListPlan: &linkv1.ListPlanResult{Lines: []*linkv1.PlanLine{
			{GoalId: "g-1", Title: "Import", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_OPEN, ProjectId: proto.String("p-1")},
			{GoalId: "g-2", Title: "Export", State: linkv1.PlanGoalState_PLAN_GOAL_STATE_DONE, Note: proto.String("Shipped.")}}}}},
			`{"lines":[{"goal_id":"g-1","project_id":"p-1","state":"open","title":"Import"},` +
				`{"goal_id":"g-2","note":"Shipped.","state":"done","title":"Export"}]}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SetPlanGoal{SetPlanGoal: &linkv1.SetPlanGoalResult{GoalId: "g-3"}}},
			`{"goal_id":"g-3"}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RemovePlanGoal{RemovePlanGoal: &linkv1.RemovePlanGoalResult{}}},
			`{"removed":true}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ProposePromotion{ProposePromotion: &linkv1.ProposePromotionResult{PromotionId: "proposal"}}},
			`{"promotion_id":"proposal"}`},
		{&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SetReadUp{SetReadUp: &linkv1.SetReadUpResult{}}},
			`{"saved":true}`},
	}
	for _, tc := range cases {
		result := toolResult(tc.response)
		content, _ := result["content"].([]map[string]string)
		if result["isError"] != false || len(content) != 1 || content[0]["text"] != tc.want {
			t.Fatalf("the result %v reached the agent as %v, want %s", tc.response, result, tc.want)
		}
	}
}

// TestRepositoryToolRelay checks the repository tools end to end inside the runner: the tool server of
// the agent of a repository relays each call over the agent supervisor's socket, and the agent supervisor sends it to
// the link as its typed arm with the start's agent, start and run.
func TestRepositoryToolRelay(t *testing.T) {
	t.Parallel()
	const agent, start = "agent-repository", "start-repository"
	calls := map[string]map[string]any{
		"start_project":    {"goal": "Import the data.", "harness": "claude", "complexity": "medium"},
		"list_projects":    {"include_archived": true},
		"read_project":     {"project_id": "p-1"},
		"stop_project":     {"project_id": "p-1"},
		"merge_project":    {"project_id": "p-1"},
		"archive_project":  {"project_id": "p-1"},
		"restore_project":  {"project_id": "p-1"},
		"delete_project":   {"project_id": "p-1"},
		"list_plan":        {},
		"set_plan_goal":    {"title": "Import the data"},
		"remove_plan_goal": {"goal_id": "g-1"},
		"set_read_up":      {"text": "The importer reads CSV files."},
	}
	replies := []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_StartProject{StartProject: &linkv1.StartProjectResult{ProjectId: "p-1", LeadId: "a-1"}}},
		{Result: &linkv1.CallToolResponse_ListProjects{ListProjects: &linkv1.ListProjectsResult{}}},
		{Result: &linkv1.CallToolResponse_ReadProject{ReadProject: &linkv1.ReadProjectResult{Name: "Import"}}},
		{Result: &linkv1.CallToolResponse_StopProject{StopProject: &linkv1.StopProjectResult{}}},
		{Result: &linkv1.CallToolResponse_MergeProject{MergeProject: &linkv1.MergeProjectResult{
			Outcome: linkv1.MergeProjectOutcome_MERGE_PROJECT_OUTCOME_SENT}}},
		{Result: &linkv1.CallToolResponse_ArchiveProject{ArchiveProject: &linkv1.ArchiveProjectResult{}}},
		{Result: &linkv1.CallToolResponse_RestoreProject{RestoreProject: &linkv1.RestoreProjectResult{}}},
		{Result: &linkv1.CallToolResponse_DeleteProject{DeleteProject: &linkv1.DeleteProjectResult{}}},
		{Result: &linkv1.CallToolResponse_ListPlan{ListPlan: &linkv1.ListPlanResult{}}},
		{Result: &linkv1.CallToolResponse_SetPlanGoal{SetPlanGoal: &linkv1.SetPlanGoalResult{GoalId: "g-1"}}},
		{Result: &linkv1.CallToolResponse_RemovePlanGoal{RemovePlanGoal: &linkv1.RemovePlanGoalResult{}}},
		{Result: &linkv1.CallToolResponse_SetReadUp{SetReadUp: &linkv1.SetReadUpResult{}}},
	}
	caller := &fakeToolCaller{replies: replies}
	r, err := New(t.Context(), Options{
		StateDir: t.TempDir(), RunID: "run-1", Limit: 4, Tools: caller,
		toolsSocket: shortRunnerSocket(t),
		Emit:        func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		r.stop()
		r.workers.Wait()
	}()
	l := newLead(agent, start, "run-1")
	l.toolScope = testScope{toolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY}.scope()
	r.mu.Lock()
	r.leads[start] = l
	r.mu.Unlock()
	server, err := r.grantTools(l)
	if err != nil {
		t.Fatal(err)
	}

	getenv := func(name string) string {
		if name == toolsTicketVariable {
			return server.Ticket
		}
		return ""
	}
	inputReader, inputWriter := io.Pipe()
	outputReader, outputWriter := io.Pipe()
	exited := make(chan int, 1)
	go func() { exited <- ToolsMain(t.Context(), server.Args[1], inputReader, outputWriter, getenv) }()
	defer func() {
		_ = inputWriter.Close()
		go func() { _, _ = io.Copy(io.Discard, outputReader) }()
		<-exited
	}()
	h := &mcpHarness{t: t, input: inputWriter, output: bufio.NewReader(outputReader)}
	for _, tool := range wantProjectTools {
		if text, isError := h.call(tool, calls[tool]); isError {
			t.Fatalf("the call of %s returned the error %q", tool, text)
		}
	}
	recorded := caller.recorded()
	if len(recorded) != len(wantProjectTools) {
		t.Fatalf("the link received %d calls, want %d", len(recorded), len(wantProjectTools))
	}
	for i, call := range recorded {
		arm := call.ProtoReflect().WhichOneof(call.ProtoReflect().Descriptor().Oneofs().ByName("tool"))
		if arm == nil || string(arm.Name()) != wantProjectTools[i] || call.GetAgentId() != agent || call.GetStartId() != start ||
			call.GetRunId() != "run-1" || call.GetCallId() == "" {
			t.Fatalf("the call of %s reached the link as %v", wantProjectTools[i], call)
		}
	}
	if recorded[0].GetStartProject().GetGoal() != "Import the data." ||
		recorded[0].GetStartProject().GetComplexity() != linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM {
		t.Fatalf("start_project reached the link as %v", recorded[0])
	}
}

// TestCodexApprovesRepositoryTools checks that a Codex call of a tool of the agent of a
// repository is approved like a lead's tool.
func TestCodexApprovesRepositoryTools(t *testing.T) {
	t.Parallel()
	for _, tool := range wantProjectTools {
		calls := &codexCalls{}
		calls.observe(&toolFrame{id: "call-1", start: true, mcp: true, server: toolsServerName, tool: tool, status: "in_progress"})
		if !calls.approves(acpPermission{mcpApproval: true, callID: "call-1"}, repositoryToolNames) {
			t.Fatalf("a Codex call of %s was not approved", tool)
		}
	}
}
