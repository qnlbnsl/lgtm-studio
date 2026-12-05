package runner

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// TestAnswerWorkerTool checks the lead's tool answer_worker, issue 1904: a lead and the agent of a
// repository list it and a worker does not, its arguments become the contract's request, a value
// outside the schema is refused before the server, and its result and the request identifiers of
// list_workers reach the agent.
func TestAnswerWorkerTool(t *testing.T) {
	lists := func(set linkv1.AgentToolSet) bool {
		return slices.ContainsFunc(toolsOfSet(set), func(tool map[string]any) bool { return tool["name"] == answerWorkerTool })
	}
	if !lists(linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD) || !lists(linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY) ||
		lists(linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER) {
		t.Fatal("answer_worker is not in the sets of a lead and a repository agent alone.")
	}

	request, refusal := toolRequest(answerWorkerTool, json.RawMessage(`{"request_id":"r1","decision":"allow"}`))
	want := &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AnswerWorker{AnswerWorker: &linkv1.AnswerWorkerRequest{
		RequestId: "r1", Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW}}}
	if refusal != "" || !proto.Equal(request, want) {
		t.Fatalf("answer_worker became %v, %q, want %v.", request, refusal, want)
	}
	for _, raw := range []string{`{"request_id":"r1","decision":"always"}`, `{"request_id":"r1","decision":"deny","rule":true}`} {
		if _, refusal := toolRequest(answerWorkerTool, json.RawMessage(raw)); refusal == "" {
			t.Errorf("answer_worker took %s.", raw)
		}
	}

	result := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_AnswerWorker{AnswerWorker: &linkv1.AnswerWorkerResult{
		WorkerId: "w1", RequestId: "r1", Decision: linkv1.RequestDecision_REQUEST_DECISION_DENY}}})
	content, _ := result["content"].([]map[string]string)
	if result["isError"] != false || len(content) != 1 || !strings.Contains(content[0]["text"], `"decision":"deny"`) ||
		!strings.Contains(content[0]["text"], `"request_id":"r1"`) {
		t.Fatalf("The result of answer_worker is %v.", result)
	}

	listed := toolResult(&linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListWorkers{ListWorkers: &linkv1.ListWorkersResult{
		Workers: []*linkv1.WorkerSummary{{WorkerId: "w1", State: linkv1.WorkerState_WORKER_STATE_WAITING,
			Wait: &linkv1.WorkerWait{RequestId: "r1", Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER, OpenRequests: 2},
			Requests: []*linkv1.WorkerWait{
				{RequestId: "r1", Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER, OpenRequests: 2},
				{RequestId: "r2", Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD, OpenRequests: 2},
			}}}}}})
	text, _ := listed["content"].([]map[string]string)
	var fields struct {
		Workers []struct {
			Wait     map[string]any   `json:"wait"`
			Requests []map[string]any `json:"requests"`
		} `json:"workers"`
	}
	if len(text) != 1 || json.Unmarshal([]byte(text[0]["text"]), &fields) != nil || len(fields.Workers) != 1 {
		t.Fatalf("list_workers wrote %v.", listed)
	}
	worker := fields.Workers[0]
	if worker.Wait["request_id"] != "r1" || len(worker.Requests) != 2 || worker.Requests[1]["request_id"] != "r2" ||
		worker.Requests[1]["answerer"] != "lead" {
		t.Fatalf("list_workers wrote the worker as %+v, want each request with its identifier and answerer.", worker)
	}
}
