package runner

import (
	"encoding/json"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestListWorkersShowsTheWait checks that list_workers and read_worker give the agent a waiting
// worker's state, what it asked and who must answer it, issue 1904, and leave the wait out for a
// worker that does not wait.
func TestListWorkersShowsTheWait(t *testing.T) {
	asked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	wait := &linkv1.WorkerWait{
		Kind: linkv1.WorkerWaitKind_WORKER_WAIT_KIND_PERMISSION, Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
		Text: "make release", Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER,
		AskedAt: timestamppb.New(asked), OpenRequests: 2,
	}
	want := map[string]any{"kind": "permission", "action": "execute", "text": "make release", "answerer": "owner",
		"asked_at": "2026-12-04T10:00:00Z", "open_requests": float64(2)}
	text := func(result map[string]any) map[string]any {
		t.Helper()
		content, _ := result["content"].([]map[string]string)
		if len(content) != 1 || result["isError"] != false {
			t.Fatalf("The tool's result is %v.", result)
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(content[0]["text"]), &fields); err != nil {
			t.Fatal(err)
		}
		return fields
	}
	sameWait := func(got any) bool {
		fields, _ := got.(map[string]any)
		if len(fields) != len(want) {
			return false
		}
		for key, value := range want {
			if fields[key] != value {
				return false
			}
		}
		return true
	}

	listed := text(toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListWorkers{ListWorkers: &linkv1.ListWorkersResult{
		Workers: []*linkv1.WorkerSummary{
			{WorkerId: "w1", Name: "Builder 1", Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, State: linkv1.WorkerState_WORKER_STATE_WAITING,
				Requests: []*linkv1.WorkerWait{wait}, RequestsLeftOut: 1},
			{WorkerId: "w2", Name: "Builder 2", Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, State: linkv1.WorkerState_WORKER_STATE_WORKING},
		}}}}))
	workers, _ := listed["workers"].([]any)
	if len(workers) != 2 {
		t.Fatalf("list_workers wrote %v.", listed)
	}
	first, _ := workers[0].(map[string]any)
	second, _ := workers[1].(map[string]any)
	firstWait := func(fields map[string]any) any {
		requests, _ := fields["requests"].([]any)
		if len(requests) != 1 {
			return nil
		}
		return requests[0]
	}
	if first["state"] != "waiting" || !sameWait(firstWait(first)) || first["requests_left_out"] != float64(1) {
		t.Fatalf("The waiting worker is written as %v, want the state waiting, the wait %v and one request left out.", first, want)
	}
	if _, ok := second["requests"]; ok || second["state"] != "working" {
		t.Fatalf("A worker that does not wait is written as %v.", second)
	}

	read := text(toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadWorker{ReadWorker: &linkv1.ReadWorkerResult{
		State: linkv1.WorkerState_WORKER_STATE_WAITING, Requests: []*linkv1.WorkerWait{wait}}}}))
	if _, left := read["requests_left_out"]; read["state"] != "waiting" || !sameWait(firstWait(read)) || left {
		t.Fatalf("read_worker wrote %v.", read)
	}
}
