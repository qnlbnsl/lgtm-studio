package agents

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

// The two tools that sprint C of the build loop gives a lead (item s1-loop-C-C1).
var wantSprintCLeadTools = []string{"start_review_round", "close_review_round"}

// TestSprintCToolRequests checks that the review rounds' tools and the findings of finish_task turn
// their arguments into the typed requests of the contract.
func TestSprintCToolRequests(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		arguments string
		want      *linkv1.CallToolRequest
	}{
		{"start_review_round", `{"sprint_id":"s-1","kind":"plan"}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartReviewRound{StartReviewRound: &linkv1.StartReviewRoundRequest{
				SprintId: "s-1", Kind: linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PLAN}}}},
		{"start_review_round", `{"sprint_id":"s-1","kind":"product","scope_change":"The owner dropped E4."}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartReviewRound{StartReviewRound: &linkv1.StartReviewRoundRequest{
				SprintId: "s-1", Kind: linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT, ScopeChange: proto.String("The owner dropped E4.")}}}},
		{"close_review_round", `{"series_id":"r-1","round":2,"repeats":[{"finding_ids":["f-1","f-4"]},{"finding_ids":["f-2","f-3","f-5"]}]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CloseReviewRound{CloseReviewRound: &linkv1.CloseReviewRoundRequest{
				SeriesId: "r-1", Round: 2, Repeats: []*linkv1.FindingGroup{
					{FindingIds: []string{"f-1", "f-4"}}, {FindingIds: []string{"f-2", "f-3", "f-5"}}}}}}},
		{"close_review_round", `{"series_id":"r-1","round":1}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CloseReviewRound{CloseReviewRound: &linkv1.CloseReviewRoundRequest{
				SeriesId: "r-1", Round: 1}}}},
		{"wait_for_work", `{"task_id":"t-4","reason":"It needs the parser.","for_sprint_id":"s-2","for_task_id":""}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_WaitForWork{WaitForWork: &linkv1.WaitForWorkRequest{
				TaskId: proto.String("t-4"), Reason: "It needs the parser.", ForSprintId: proto.String("s-2")}}}},
		{"wait_for_work", `{"sprint_id":"s-1","end":true}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_WaitForWork{WaitForWork: &linkv1.WaitForWorkRequest{SprintId: proto.String("s-1"), End: true}}}},
		{"pause_team", `{}`, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_PauseTeam{PauseTeam: &linkv1.PauseTeamRequest{}}}},
		{"pause_team", `{"worker_id":"a-2","resume":true}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_PauseTeam{PauseTeam: &linkv1.PauseTeamRequest{WorkerId: proto.String("a-2"), Resume: true}}}},
		{"finish_task", `{"task_id":"t-4","outcome":"complete","summary":"Two faults.","verdict":"changes","grade":5,` +
			`"findings":[{"statement":"E2","severity":"blocker","text":"Sign-in is not planned."},` +
			`{"statement":"","severity":"minor","text":"A typo."},{"statement":"P12","risk_score":400,"text":"The lexer drops input."}]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: &linkv1.FinishTaskRequest{
				TaskId: "t-4", Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Two faults.",
				Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Grade: proto.Uint32(5),
				Findings: []*linkv1.Finding{
					{Statement: "E2", Severity: linkv1.FindingSeverity_FINDING_SEVERITY_BLOCKER, Text: "Sign-in is not planned."},
					{Severity: linkv1.FindingSeverity_FINDING_SEVERITY_MINOR, Text: "A typo."},
					{Statement: "P12", RiskScore: proto.Uint32(400), Text: "The lexer drops input."},
				}}}}},
		{"finish_task", `{"task_id":"t-4","outcome":"complete","summary":"Clean.","verdict":"pass","findings":[]}`,
			&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: &linkv1.FinishTaskRequest{
				TaskId: "t-4", Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Clean.",
				Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS}}}},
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
		{"start_review_round", `{"sprint_id":"s-1","kind":"code"}`},        // Not a word of the enumeration.
		{"start_review_round", `{"sprint_id":"s-1","kind":"unspecified"}`}, // The zero value is no word.
		{"start_review_round", `{"sprint_id":"s-1","kind":"plan","round":2}`},
		{"close_review_round", `{"series_id":"r-1","round":-1}`},
		{"close_review_round", `{"series_id":"r-1","round":1,"repeats":["f-1","f-2"]}`},
		{"close_review_round", `{"series_id":"r-1","round":1,"repeats":[{"finding_ids":"f-1"}]}`},
		{"close_review_round", `{"series_id":"r-1","round":1,"repeats":[{"finding_ids":["f-1"],"kept":"f-1"}]}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","findings":[{"severity":"critical","text":"x"}]}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","findings":[{"risk_score":1.5,"text":"x"}]}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","findings":[{"text":"x","points":9}]}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","findings":{"text":"x"}}`},
		{"finish_task", `{"task_id":"t-1","outcome":"complete","summary":"x","findings":[{"statement":"E\u0000","text":"x"}]}`},
	}
	for _, tc := range refused {
		if request, refusal := toolRequest(tc.name, json.RawMessage(tc.arguments)); refusal == "" {
			t.Fatalf("%s %s was not refused, it became %v", tc.name, tc.arguments, request)
		}
	}
}

// TestSprintCToolSchemas checks that the schemas offer the arguments of sprint C under the
// contract's names, with the design's limits on a finding.
func TestSprintCToolSchemas(t *testing.T) {
	t.Parallel()
	schemas := map[string]map[string]any{}
	for _, definition := range toolDefinitions() {
		name, _ := definition["name"].(string)
		schemas[name], _ = definition["inputSchema"].(map[string]any)
	}
	required := map[string][]string{
		"start_review_round": {"sprint_id", "kind"},
		"close_review_round": {"series_id", "round"},
	}
	for tool, want := range required {
		got, _ := schemas[tool]["required"].([]string)
		if !slices.Equal(got, want) {
			t.Fatalf("%s requires %v, want %v", tool, got, want)
		}
	}
	findings, _ := schemas["finish_task"]["properties"].(map[string]any)["findings"].(map[string]any)
	if findings == nil || findings["maxItems"] != 48 {
		t.Fatalf("finish_task offers the findings %v, want a list of at most 48", findings)
	}
	finding, _ := findings["items"].(map[string]any)
	properties, _ := finding["properties"].(map[string]any)
	statement, _ := properties["statement"].(map[string]any)
	text, _ := properties["text"].(map[string]any)
	severity, _ := properties["severity"].(map[string]any)
	if statement["maxLength"] != 16 || text["maxLength"] != 384 || properties["risk_score"] == nil {
		t.Fatalf("a finding offers %v, want a statement of 16 bytes, a text of 384 bytes and a risk score", properties)
	}
	if rule, _ := severity["description"].(string); !strings.Contains(rule, "Every finding needs a severity or a risk score") {
		t.Fatalf("a finding's severity says %q", rule)
	}
	if words, _ := severity["enum"].([]string); !slices.Equal(words, []string{"minor", "major", "blocker"}) {
		t.Fatalf("a finding's severity offers %v", words)
	}
	if want, _ := finding["required"].([]string); !slices.Equal(want, []string{"text"}) || finding["additionalProperties"] != false {
		t.Fatalf("a finding's schema is %v, want a closed object that requires its text", finding)
	}
	scope, _ := schemas["start_review_round"]["properties"].(map[string]any)["scope_change"].(map[string]any)
	if scope["maxLength"] != 1024 {
		t.Fatalf("start_review_round offers the scope change %v, want at most 1,024 bytes", scope)
	}
}

// TestSprintCToolSets checks that a lead and the agent of a repository list the two new tools, that
// a worker does not, and that a lead's call of each reaches the link as its typed arm and its result
// reaches the agent under the contract's names with words for the enumerations.
func TestSprintCToolSets(t *testing.T) {
	t.Parallel()
	caller := &fakeToolCaller{replies: []*linkv1.CallToolResponse{
		{Result: &linkv1.CallToolResponse_StartReviewRound{StartReviewRound: &linkv1.StartReviewRoundResult{
			SeriesId: "r-1", Round: 4, Mode: linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_AND_MAJORS}}},
		{Result: &linkv1.CallToolResponse_CloseReviewRound{CloseReviewRound: &linkv1.CloseReviewRoundResult{
			State: linkv1.ReviewSeriesState_REVIEW_SERIES_STATE_STUCK, Scores: []*linkv1.StatementScore{
				{Statement: "E2", Points: 12, SharePercent: 40, Stuck: true}, {Statement: "P3", Points: 1, SharePercent: 3}}}}},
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
	names, failure, text := listAndCall(t, lead, "start_review_round", map[string]any{"sprint_id": "s-1", "kind": "product"})
	if failure != "" {
		t.Fatalf("the lead's tool server did not list its tools: %s", failure)
	}
	for _, tool := range wantSprintCLeadTools {
		if !slices.Contains(names, tool) {
			t.Fatalf("the lead's tool server lists %q, without %s", names, tool)
		}
	}
	if text != `{"mode":"blockers_and_majors","round":4,"series_id":"r-1"}` {
		t.Fatalf("start_review_round reached the agent as %s", text)
	}
	_, _, text = listAndCall(t, lead, "close_review_round", map[string]any{"series_id": "r-1", "round": 4,
		"repeats": []any{map[string]any{"finding_ids": []any{"f-1", "f-2"}}}})
	if text != `{"scores":[{"points":12,"share_percent":40,"statement":"E2","stuck":true},`+
		`{"points":1,"share_percent":3,"statement":"P3","stuck":false}],"state":"stuck"}` {
		t.Fatalf("close_review_round reached the agent as %s", text)
	}
	recorded := caller.recorded()
	if len(recorded) != 2 || recorded[0].GetStartReviewRound().GetKind() != linkv1.ReviewSeriesKind_REVIEW_SERIES_KIND_PRODUCT ||
		recorded[1].GetCloseReviewRound().GetRound() != 4 ||
		!slices.Equal(recorded[1].GetCloseReviewRound().GetRepeats()[0].GetFindingIds(), []string{"f-1", "f-2"}) ||
		recorded[1].GetAgentId() != "agent-start-lead" {
		t.Fatalf("the link received %v", recorded)
	}

	names, _ = listToolNames(t, grant("start-repository", linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY))
	for _, tool := range wantSprintCLeadTools {
		if !slices.Contains(names, tool) {
			t.Fatalf("the repository's tool server lists %q, without %s", names, tool)
		}
	}
	names, _ = listToolNames(t, grant("start-worker", linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER))
	if !slices.Equal(names, wantWorkerTools) {
		t.Fatalf("the worker's tool server lists %q, want %q", names, wantWorkerTools)
	}
}

func TestPlanReviewToolResult(t *testing.T) {
	t.Parallel()
	round := &linkv1.StartReviewRoundResult{
		SeriesId: "r-2", Round: 2, Mode: linkv1.ReviewRoundMode_REVIEW_ROUND_MODE_BLOCKERS_ONLY,
		PlanBytes: proto.Uint32(2049), PlanGrowthWarning: proto.Bool(true),
	}
	reply := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartReviewRound{StartReviewRound: round}}
	check := func(want string) {
		t.Helper()
		result := toolResult(reply)
		content, _ := result["content"].([]map[string]string)
		if result["isError"] != false || len(content) != 1 || content[0]["text"] != want {
			t.Errorf("start_review_round reached the agent as %v, want %s", result, want)
		}
	}
	check(`{"mode":"blockers_only","plan_bytes":2049,"plan_growth_warning":true,"round":2,"series_id":"r-2"}`)
	// A path alone gives no measurement.
	round.PlanBytes, round.PlanGrowthWarning = nil, nil
	check(`{"mode":"blockers_only","round":2,"series_id":"r-2"}`)
}
