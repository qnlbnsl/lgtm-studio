package agents

import (
	"encoding/json"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// start_worker takes a complexity of low, medium or high, refuses any other word before the
// link, and its answer names the model and the effort that the worker starts with.
func TestStartWorkerComplexity(t *testing.T) {
	t.Parallel()
	for word, want := range map[string]linkv1.WorkerComplexity{
		"low": linkv1.WorkerComplexity_WORKER_COMPLEXITY_LOW, "medium": linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
		"high": linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH, "": linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED,
	} {
		arguments := map[string]any{"role": "reviewer", "task": "Review it.", "harness": "codex"}
		if word != "" {
			arguments["complexity"] = word
		}
		raw, _ := json.Marshal(arguments)
		request, refusal := toolRequest("start_worker", raw)
		if refusal != "" || request.GetStartWorker().GetComplexity() != want {
			t.Errorf("The complexity %q became %v (%q), want %v.", word, request.GetStartWorker().GetComplexity(), refusal, want)
		}
	}
	if _, refusal := toolRequest("start_worker", json.RawMessage(`{"role": "builder", "task": "x", "harness": "claude", "complexity": "extreme"}`)); refusal == "" {
		t.Error("An unknown complexity reached the link.")
	}

	var schema struct {
		InputSchema struct {
			Properties map[string]struct {
				Enum        []string `json:"enum"`
				Description string   `json:"description"`
			} `json:"properties"`
		} `json:"inputSchema"`
	}
	data, _ := json.Marshal(requireToolDefinition(t, "start_worker"))
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	complexity := schema.InputSchema.Properties["complexity"]
	if len(complexity.Enum) != 3 || complexity.Enum[0] != "low" || complexity.Enum[1] != "medium" || complexity.Enum[2] != "high" ||
		complexity.Description == "" {
		t.Fatalf("The schema of start_worker offers the complexity %+v.", complexity)
	}

	answer := func(result *linkv1.StartWorkerResult) map[string]any {
		t.Helper()
		reply := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: result}})
		var fields map[string]any
		text := reply["content"].([]map[string]string)[0]["text"]
		if err := json.Unmarshal([]byte(text), &fields); err != nil {
			t.Fatalf("The answer %q is not an object.", text)
		}
		return fields
	}
	fields := answer(&linkv1.StartWorkerResult{WorkerId: "w", Name: "Reviewer 1", ModelId: "gpt-6.2-sol", EffortId: "xhigh"})
	if fields["model_id"] != "gpt-6.2-sol" || fields["effort_id"] != "xhigh" {
		t.Fatalf("The answer %v does not name the model and the effort.", fields)
	}
	fields = answer(&linkv1.StartWorkerResult{WorkerId: "w", Name: "Reviewer 1"})
	if model, ok := fields["model_id"]; !ok || model != "" {
		t.Fatalf("The answer %v does not show the harness's default model as empty.", fields)
	}
	if effort, ok := fields["effort_id"]; !ok || effort != "" {
		t.Fatalf("The answer %v does not show the harness's default effort as empty.", fields)
	}
}
