package agents

import (
	"encoding/json"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// The tests of ask_owner, the asking tool of stage 2, part 9, sprint I (item s2-rest-I-C).

// TestAskOwnerInEverySet checks that a lead, a worker and the agent of a repository each list
// ask_owner with the arguments of sprint I, and that Codex approves its calls.
func TestAskOwnerInEverySet(t *testing.T) {
	t.Parallel()
	for _, set := range []linkv1.AgentToolSet{linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
		linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY} {
		var properties map[string]any
		var required []string
		for _, definition := range toolsOfSet(set) {
			if definition["name"] == "ask_owner" {
				schema, _ := definition["inputSchema"].(map[string]any)
				properties, _ = schema["properties"].(map[string]any)
				required, _ = schema["required"].([]string)
			}
		}
		if properties == nil {
			t.Fatalf("the set %s does not list ask_owner", set)
		}
		for _, argument := range []string{"question", "header", "options", "multiple", "recommendation", "rationale",
			"references", "task_id", "statement", "grant", "same_vendor_review",
			"reviewed_subject_id", "work_area", "complexity", "required_capabilities"} {
			if properties[argument] == nil {
				t.Fatalf("ask_owner of the set %s has no argument %s", set, argument)
			}
		}
		if len(required) != 1 || required[0] != "question" {
			t.Fatalf("ask_owner requires %q, want only the question", required)
		}
		// Every argument, and every key of an option, is a field of the contract with a description.
		fields := (&linkv1.AskOwnerRequest{}).ProtoReflect().Descriptor().Fields()
		for key, value := range properties {
			node, _ := value.(map[string]any)
			if fields.ByName(protoreflect.Name(key)) == nil || node["description"] == nil {
				t.Fatalf("the argument %s of ask_owner is no field of the contract or has no description", key)
			}
		}
		options, _ := properties["options"].(map[string]any)
		item, _ := options["items"].(map[string]any)
		keys, _ := item["properties"].(map[string]any)
		optionFields := (&linkv1.QuestionOption{}).ProtoReflect().Descriptor().Fields()
		if len(keys) != optionFields.Len() {
			t.Fatalf("an option of ask_owner offers %d keys, want the %d fields of QuestionOption", len(keys), optionFields.Len())
		}
		for key, value := range keys {
			node, _ := value.(map[string]any)
			if optionFields.ByName(protoreflect.Name(key)) == nil || node["description"] == nil {
				t.Fatalf("the key %s of an option is no field of QuestionOption or has no description", key)
			}
		}
	}
	none := toolsOfSet(linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED)
	if len(none) != 0 {
		t.Fatalf("a start without tools lists %d tools", len(none))
	}
	calls := codexCalls{open: map[string]string{"ask": "ask_owner"}}
	for _, offered := range [][]string{leadToolNames, workerToolNames, repositoryToolNames} {
		if !calls.approves(acpPermission{callID: "ask", mcpApproval: true}, offered) {
			t.Fatal("Codex does not approve a call of ask_owner")
		}
	}
}

// TestAskOwnerRequest checks that ask_owner turns its arguments into the typed request of the
// contract, that an empty optional text is absent, and that a wrong argument is refused before it
// reaches the server.
func TestAskOwnerRequest(t *testing.T) {
	t.Parallel()
	optional := func(value string) *string { return &value }
	statement := uint32(3)
	cases := []struct {
		arguments string
		want      *linkv1.AskOwnerRequest
	}{
		{`{"question":"Which store keeps the sessions?","header":"Store",` +
			`"options":[{"label":"PostgreSQL","description":"The database of the stack."},{"label":"Files"}],` +
			`"multiple":false,"recommendation":"PostgreSQL","rationale":"It is already running.",` +
			`"references":["docs/specs/store.md","a1b2c3d"],"task_id":"task-1","statement":3}`,
			&linkv1.AskOwnerRequest{Question: "Which store keeps the sessions?", Header: "Store",
				Options: []*linkv1.QuestionOption{{Label: "PostgreSQL", Description: "The database of the stack."},
					{Label: "Files"}},
				Recommendation: optional("PostgreSQL"), Rationale: optional("It is already running."),
				References: []string{"docs/specs/store.md", "a1b2c3d"}, TaskId: optional("task-1"), Statement: &statement}},
		// A lead offers to stop an agent.
		{`{"question":"Who finishes task 1.2?","options":[{"label":"Stop it","stop_agent_id":"agent-3"},{"label":"Keep it"}]}`,
			&linkv1.AskOwnerRequest{Question: "Who finishes task 1.2?",
				Options: []*linkv1.QuestionOption{{Label: "Stop it", StopAgentId: "agent-3"}, {Label: "Keep it"}}}},
		// A lead asks for a grant of its project.
		{`{"question":"May I start the workers of sprint 2?","grant":"start_work"}`,
			&linkv1.AskOwnerRequest{Question: "May I start the workers of sprint 2?",
				Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_START_WORK}},
		{`{"question":"May I plan the sprints?","grant":"plan","multiple":true}`,
			&linkv1.AskOwnerRequest{Question: "May I plan the sprints?", Multiple: true,
				Grant: linkv1.LeadGrantKind_LEAD_GRANT_KIND_PLAN}},
		{`{"question":"May the same vendor review task 1.2?","task_id":"task-2","same_vendor_review":true}`,
			&linkv1.AskOwnerRequest{Question: "May the same vendor review task 1.2?", TaskId: optional("task-2"), SameVendorReview: true}},
		{`{"question":"May the same vendor review the import?","reviewed_subject_id":"team-1","work_area":"backend","complexity":"medium",` +
			`"required_capabilities":["reviews"],"same_vendor_review":true}`,
			&linkv1.AskOwnerRequest{Question: "May the same vendor review the import?", ReviewedSubjectId: "team-1",
				WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
				RequiredCapabilities: []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_REVIEWS}, SameVendorReview: true}},
		// An empty optional text is absent, and null is an absent argument.
		{`{"question":"Go on?","recommendation":"","rationale":"","task_id":"","statement":null,"references":[]}`,
			&linkv1.AskOwnerRequest{Question: "Go on?"}},
	}
	for _, c := range cases {
		request, refusal := toolRequest("ask_owner", json.RawMessage(c.arguments))
		if refusal != "" {
			t.Fatalf("ask_owner with %s was refused: %s", c.arguments, refusal)
		}
		want := &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AskOwner{AskOwner: c.want}}
		if !proto.Equal(request, want) {
			t.Fatalf("ask_owner with %s made %v, want %v", c.arguments, request, want)
		}
	}

	for arguments, want := range map[string]string{
		`{"question":"Go on?","grant":"unspecified"}`:             "The argument grant must be plan or start_work.",
		`{"question":"Go on?","grant":"merge"}`:                   "The argument grant must be plan or start_work.",
		`{"question":"Go on?","statement":-1}`:                    "The argument statement must be a whole number that is not negative.",
		`{"question":"Go on?","references":"docs/a.md"}`:          "The argument references must be a list.",
		`{"question":"Go on?","options":[{"label":"Yes","x":1}]}`: "The tool ask_owner has no argument options[1].x.",
		`{"question":"Go on?","sprint_id":"sprint-1"}`:            "The tool ask_owner has no argument sprint_id.",
		`{"question":"Go on?","rationale":"a\u0000b"}`:            "An argument holds a zero byte.",
	} {
		if _, refusal := toolRequest("ask_owner", json.RawMessage(arguments)); refusal != want {
			t.Fatalf("ask_owner with %s was refused with %q, want %q", arguments, refusal, want)
		}
	}
}

// TestAskOwnerResult checks that the agent reads the request's identifier.
func TestAskOwnerResult(t *testing.T) {
	t.Parallel()
	result := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_AskOwner{
		AskOwner: &linkv1.AskOwnerResult{RequestId: "request-7"}}})
	content, _ := result["content"].([]map[string]string)
	if result["isError"] != false || len(content) != 1 || content[0]["text"] != `{"request_id":"request-7"}` {
		t.Fatalf("the result of ask_owner reads %v", result)
	}
}
