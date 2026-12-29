package agents

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// answerWorkerTool is the lead's tool that allows or denies, once, a waiting permission request of
// one of its workers. Its request and result are written field by field under the contract's
// names, like those of the board. Issue 1904.
const answerWorkerTool = "answer_worker"

// answerWorkerDefinition returns the schema of answer_worker. str and object are the helpers of
// toolDefinitions.
func answerWorkerDefinition(str func(string) map[string]any,
	object func(string, map[string]any, ...string) map[string]any) toolSchema {
	return toolSchema{answerWorkerTool, object("Allow or deny, once, a waiting permission request of one of your workers. "+
		"list_workers and read_worker name each request with its request_id and its answerer. You may allow a request "+
		"whose answerer is lead, because your own level would do the same without asking. You may deny any permission "+
		"request of reading, changing files, running a command, reaching a host or calling a tool. A question, and a "+
		"request to change the mode or to widen the sandbox, wait for the owner. The owner may answer first, and the "+
		"first answer counts. The answer makes no standing rule.", map[string]any{
		"request_id": str("The identifier of the request, as request_id in list_workers or read_worker."),
		"decision": map[string]any{"type": "string", "enum": []string{"allow", "deny"},
			"description": "allow or deny, once."},
	}, "request_id", "decision")}
}

// addWorkerRest says why a stopped worker is no fault: its lead or a person paused it, or its work is done.
func addWorkerRest(fields map[string]any, paused, finished bool) {
	if paused {
		fields["paused"] = true
	}
	if finished {
		fields["finished"] = true
	}
}

// addWorkerRequests writes each open request of a waiting worker, oldest first, and how many the
// server's reply left out. Issue 1904.
func addWorkerRequests(fields map[string]any, requests []*linkv1.WorkerWait, leftOut uint32) {
	if len(requests) > 0 {
		values := make([]map[string]any, 0, len(requests))
		for _, request := range requests {
			values = append(values, workerWaitValue(request))
		}
		fields["requests"] = values
	}
	if leftOut > 0 {
		fields["requests_left_out"] = leftOut
	}
}
