package agents

import (
	"context"
	"encoding/json"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestWorkerStartResult(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, state string
		result      *linkv1.StartWorkerResult
	}{
		{"queued", "waiting", &linkv1.StartWorkerResult{State: "waiting", QueuedStartId: "queue", QueuedReason: "No place."}},
		{"dispatched", "waiting", &linkv1.StartWorkerResult{State: "waiting", WorkerId: "worker"}},
		{"active", "started", &linkv1.StartWorkerResult{State: "started", WorkerId: "worker"}},
		{"refused", "failed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &mcpToolServer{relay: func(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
				if tc.result == nil {
					return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_Refusal{Refusal: &linkv1.ToolRefusal{Sentence: "No repository."}}}, nil
				}
				return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartWorker{StartWorker: tc.result}}, nil
			}}
			answer := m.call(t.Context(), json.RawMessage(`{"name":"start_worker","arguments":{"role":"reviewer","task":"Review it."}}`))
			text := answer["content"].([]map[string]string)[0]["text"]
			var fields map[string]any
			if json.Unmarshal([]byte(text), &fields) != nil || fields["state"] != tc.state || (answer["isError"] == true) != (tc.state == "failed") {
				t.Fatalf("Expected %s, got %v.", tc.state, answer)
			}
			if tc.state == "failed" && fields["reason"] != "No repository." || tc.name == "queued" && fields["queued_start_id"] != "queue" || tc.name == "dispatched" && fields["worker_id"] != "worker" {
				t.Fatalf("Wrong start detail: %v", fields)
			}
		})
	}
}
