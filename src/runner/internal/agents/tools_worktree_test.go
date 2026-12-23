package agents

import (
	"encoding/json"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestSprint9StartWorkerLeadCheckout checks item C9-1's tool: start_worker offers the choice
// in_lead_checkout, passes it to the server, and answers with the worker's branch.
func TestSprint9StartWorkerLeadCheckout(t *testing.T) {
	t.Parallel()
	var start map[string]any
	for _, tool := range toolDefinitions() {
		if tool["name"] == "start_worker" {
			start = tool
		}
	}
	schema, _ := start["inputSchema"].(map[string]any)
	properties, _ := schema["properties"].(map[string]any)
	choice, _ := properties["in_lead_checkout"].(map[string]any)
	if choice["type"] != "boolean" || choice["description"] == "" {
		t.Fatalf("start_worker must offer the boolean in_lead_checkout, got %v", choice)
	}

	request, refusal := toolRequest("start_worker", json.RawMessage(
		`{"role":"builder","task":"build it","harness":"claude","in_lead_checkout":true}`))
	if refusal != "" || !request.GetStartWorker().GetInLeadCheckout() || request.GetStartWorker().Branch != nil {
		t.Fatalf("the choice in_lead_checkout did not reach the typed request, refusal %q", refusal)
	}
	request, refusal = toolRequest("start_worker", json.RawMessage(`{"role":"builder","task":"build it","harness":"claude"}`))
	if refusal != "" || request.GetStartWorker().GetInLeadCheckout() {
		t.Fatal("a call without the choice must ask for a worktree")
	}
	if _, refusal := toolRequest("start_worker", json.RawMessage(
		`{"role":"builder","task":"build it","harness":"claude","in_lead_checkout":"yes"}`)); refusal == "" {
		t.Fatal("a choice that is not true or false must be refused")
	}

	branch := "lgtm/builder-1-3fa9c2"
	text := toolResultText(t, &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{
		StartWorker: &linkv1.StartWorkerResult{WorkerId: "worker-1", Name: "Builder 1", Branch: &branch}}})
	if !strings.Contains(text, `"branch":"lgtm/builder-1-3fa9c2"`) {
		t.Fatalf("the answer of start_worker must name the branch, got %s", text)
	}
	text = toolResultText(t, &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{
		StartWorker: &linkv1.StartWorkerResult{WorkerId: "worker-2", Name: "Builder 2"}}})
	if strings.Contains(text, "branch") {
		t.Fatalf("a worker in the lead's checkout has no branch, got %s", text)
	}
}

func toolResultText(t *testing.T, response *linkv1.CallToolResponse) string {
	t.Helper()
	result := toolResult(response)
	content, _ := result["content"].([]map[string]string)
	if result["isError"] != false || len(content) != 1 {
		t.Fatalf("the tool's answer is an error: %v", result)
	}
	return content[0]["text"]
}

func TestExplorerAndNamedTeamArguments(t *testing.T) {
	t.Parallel()
	r, refusal := toolRequest("start_worker", json.RawMessage(`{"role":"explorer","discovery_part":"tests","task":"Read manifests","read_only_boundary":true,"required_capabilities":["read_only_scouting"],"in_lead_checkout":true,"permission_level":"read_only"}`))
	if refusal != "" || r.GetStartWorker().GetRole() != linkv1.WorkerRole_WORKER_ROLE_EXPLORER || r.GetStartWorker().DiscoveryPart != "tests" {
		t.Fatal(refusal, r)
	}
	r, refusal = toolRequest("start_worker", json.RawMessage(`{"role":"team_lead","sprint_id":"sprint","team_name":"Component demos"}`))
	if refusal != "" || r.GetStartWorker().GetTeamName() != "Component demos" {
		t.Fatal(refusal, r)
	}
}
