package agents

import (
	"encoding/json"
	"testing"

	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestModelToolClassificationAndContinuation(t *testing.T) {
	t.Parallel()
	r, refusal := toolRequest("start_worker", json.RawMessage(`{"role":"builder","task":"Inspect the interface.","work_area":"backend","complexity":"low","complexity_reason":"A bounded inspection.","required_capabilities":["read_only_scouting"],"user_model_grant_id":"grant"}`))
	if refusal != "" || r.GetStartWorker().GetWorkArea() != v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND || r.GetStartWorker().GetComplexityReason() == "" || len(r.GetStartWorker().GetRequiredCapabilities()) != 1 || r.GetStartWorker().GetUserModelGrantId() != "grant" {
		t.Fatalf("classification was dropped: %v, %s", r, refusal)
	}
	r, refusal = toolRequest("message_worker", json.RawMessage(`{"worker_id":"worker","text":"Continue.","continuation":{"recipient_agent_id":"worker","assignment_id":"assignment","classification_revision":2,"assignment_resolution_id":"resolution","active_launch_id":"start"}}`))
	if refusal != "" || r.GetMessageWorker().GetContinuation().GetActiveLaunchId() != "start" {
		t.Fatalf("continuation was dropped: %v, %s", r, refusal)
	}
	_, refusal = toolRequest("message_worker", json.RawMessage(`{"worker_id":"worker","text":"Continue.","continuation":{"invented":"authority"}}`))
	if refusal == "" {
		t.Fatal("unknown binding field was accepted")
	}
}

func TestModelToolsDoNotAdvertiseAgentOverrides(t *testing.T) {
	t.Parallel()
	for _, d := range toolDefinitions() {
		if d["name"] != "start_worker" && d["name"] != "start_project" {
			continue
		}
		fields := d["inputSchema"].(map[string]any)["properties"].(map[string]any)
		for _, field := range []string{"harness", "model_id", "effort_id", "fallback_harnesses"} {
			if _, exists := fields[field]; exists {
				t.Fatalf("%s advertises agent-selected %s", d["name"], field)
			}
		}
		if fields["work_area"] == nil {
			t.Fatalf("%s omits the governed classification", d["name"])
		}
		// The owner's grant allows one reviewer of the author's vendor, so only a worker's start takes it.
		if (fields["user_model_grant_id"] != nil) != (d["name"] == "start_worker") {
			t.Fatalf("%s names the owner's grant wrongly", d["name"])
		}
	}
}
