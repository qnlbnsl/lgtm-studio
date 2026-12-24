package agents

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestListWorkersShowsTheWait checks that list_workers and read_worker give the agent a waiting
// worker's state, what it asked and who must answer it, issue 1904, and leave the wait out for a
// worker that does not wait.
func TestListWorkersShowsTheWait(t *testing.T) {
	t.Parallel()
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

	turn, changed, ahead := uint64(1), uint32(94), uint32(0)
	read := text(toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadWorker{ReadWorker: &linkv1.ReadWorkerResult{
		ActiveTurn: &turn, ActiveTool: linkv1.ToolKind_TOOL_KIND_EXECUTE, ActiveToolStatus: linkv1.ToolStatus_TOOL_STATUS_IN_PROGRESS, Progress: "Captured the pages.", ProgressAt: timestamppb.New(asked), LastOutputAt: timestamppb.New(asked.Add(time.Second)), TurnStartedAt: timestamppb.New(asked.Add(-time.Minute)), ObservedAt: timestamppb.New(asked.Add(time.Minute)), ChangedPaths: &changed, CommitsAhead: &ahead,
		State: linkv1.WorkerState_WORKER_STATE_WAITING, Requests: []*linkv1.WorkerWait{wait}}}}))
	if read["active_tool"] != "execute" || read["active_tool_status"] != "in_progress" || read["progress"] != "Captured the pages." || read["last_answer"] != "" || read["turn_elapsed_seconds"] != float64(120) || read["seconds_since_output"] != float64(59) || read["commits_ahead"] != float64(0) || read["changed_paths"] != float64(94) {
		t.Fatalf("Incomplete live progress: %v", read)
	}
	if _, left := read["requests_left_out"]; read["state"] != "waiting" || !sameWait(firstWait(read)) || left {
		t.Fatalf("read_worker wrote %v.", read)
	}
}

// TestReadWorkerTakesRequestsFrom checks review round 2 of issue 1904: read_worker takes the
// position requests_from, so that a lead reads every open request of a worker, and list_workers
// sends the lead there when a worker leaves requests out.
func TestReadWorkerTakesRequestsFrom(t *testing.T) {
	t.Parallel()
	request, refusal := toolRequest("read_worker", json.RawMessage(`{"worker_id":"w1","requests_from":16}`))
	if refusal != "" || request.GetReadWorker().GetRequestsFrom() != 16 || request.GetReadWorker().GetWorkerId() != "w1" {
		t.Fatalf("read_worker with requests_from became %v, %q, want the position 16.", request, refusal)
	}
	if _, refusal := toolRequest("read_worker", json.RawMessage(`{"worker_id":"w1","requests_from":-1}`)); refusal == "" {
		t.Fatal("read_worker took a negative position.")
	}
	if description, _ := requireToolDefinition(t, "list_workers")["description"].(string); !strings.Contains(description, "read_worker") {
		t.Fatalf("list_workers says %q, which does not send the lead to read_worker.", description)
	}
	if description, _ := requireToolDefinition(t, "read_worker")["description"].(string); !strings.Contains(description, "requests_from") {
		t.Fatalf("read_worker says %q, which does not name requests_from.", description)
	}
}
