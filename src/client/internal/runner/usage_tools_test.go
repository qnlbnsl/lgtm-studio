package runner

import (
	"encoding/json"
	"slices"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// start_worker passes the lead's ordered fallback harnesses to the server, refuses a list that is
// not text before the link, offers the list in its schema, and its answer names the harness that
// the worker starts on.
func TestStartWorkerFallbackHarnesses(t *testing.T) {
	request, refusal := toolRequest("start_worker", json.RawMessage(
		`{"role":"builder","task":"Build it.","harness":"claude","fallback_harnesses":["codex","claude-next"]}`))
	if refusal != "" || !slices.Equal(request.GetStartWorker().GetFallbackHarnesses(), []string{"codex", "claude-next"}) {
		t.Fatalf("The fallbacks became %q (%q), want codex then claude-next in order.",
			request.GetStartWorker().GetFallbackHarnesses(), refusal)
	}
	request, refusal = toolRequest("start_worker", json.RawMessage(`{"role":"builder","task":"Build it.","harness":"claude"}`))
	if refusal != "" || request.GetStartWorker().GetFallbackHarnesses() != nil {
		t.Fatalf("A start without fallbacks carried %q (%q).", request.GetStartWorker().GetFallbackHarnesses(), refusal)
	}
	for _, arguments := range []string{
		`{"role":"builder","task":"x","harness":"claude","fallback_harnesses":"codex"}`,
		`{"role":"builder","task":"x","harness":"claude","fallback_harnesses":[1]}`,
		`{"role":"builder","task":"x","harness":"claude","fallback_harnesses":["co\u0000dex"]}`,
	} {
		if _, refusal := toolRequest("start_worker", json.RawMessage(arguments)); refusal == "" {
			t.Errorf("The arguments %s reached the link.", arguments)
		}
	}

	var schema struct {
		InputSchema struct {
			Properties map[string]struct {
				Type     string `json:"type"`
				MaxItems int    `json:"maxItems"`
				Items    struct {
					Type string `json:"type"`
				} `json:"items"`
			} `json:"properties"`
		} `json:"inputSchema"`
	}
	data, _ := json.Marshal(requireToolDefinition(t, "start_worker"))
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	fallbacks := schema.InputSchema.Properties["fallback_harnesses"]
	if fallbacks.Type != "array" || fallbacks.Items.Type != "string" || fallbacks.MaxItems != 8 {
		t.Fatalf("The schema of start_worker offers the fallbacks %+v.", fallbacks)
	}

	reply := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: &linkv1.StartWorkerResult{
		WorkerId: "w", Name: "Builder 1", Harness: "codex", ModelId: "gpt-6.2-sol", EffortId: "high",
	}}})
	var fields map[string]any
	text := reply["content"].([]map[string]string)[0]["text"]
	if err := json.Unmarshal([]byte(text), &fields); err != nil {
		t.Fatalf("The answer %q is not an object.", text)
	}
	if fields["harness"] != "codex" || fields["model_id"] != "gpt-6.2-sol" {
		t.Fatalf("The answer %q does not name the harness that the worker starts on.", text)
	}

	refused := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{
		Kind:     linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_ACCOUNT_USAGE_LIMIT,
		Sentence: "Every permitted harness, model and effort is close to a usage limit of its account.",
	}}})
	if refused["isError"] != true ||
		refused["content"].([]map[string]string)[0]["text"] != "Every permitted harness, model and effort is close to a usage limit of its account." {
		t.Fatalf("The usage refusal reached the agent as %v.", refused)
	}
}
