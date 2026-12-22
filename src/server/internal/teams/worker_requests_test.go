package teams

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// linkReplyLimit is the Link's bound of one reply, which link.replyLimit enforces.
const linkReplyLimit = 65536

// manyWaitingWorkers are 256 workers with long names, each with 24 open requests of the longest
// text, which is more than any reply can hold.
func manyWaitingWorkers() []agents.Worker {
	asked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	workers := make([]agents.Worker, 0, 256)
	for w := range 256 {
		open := make([]agents.RequestWait, 0, 24)
		for r := range 24 {
			open = append(open, agents.RequestWait{ID: fmt.Sprintf("01a24456-3663-7eca-aa00-%012d", w*100+r), Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE,
				Text: strings.Repeat("t", 256), AskedAt: asked, Open: 24, Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER})
		}
		workers = append(workers, agents.Worker{ID: fmt.Sprintf("01a24456-3663-7eca-bb00-%012d", w), Name: strings.Repeat("n", 128),
			Role: webv1.AgentRole_AGENT_ROLE_BUILDER, State: webv1.AgentState_AGENT_STATE_WORKING, Wait: &open[0], Requests: open})
	}
	return workers
}

// TestWorkerListFitsTheLink checks review finding 3 of issue 1904: the reply of list_workers stays
// under the Link's bound however many requests wait.
func TestWorkerListFitsTheLink(t *testing.T) {
	t.Parallel()
	reply := &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListWorkers{ListWorkers: workerList(manyWaitingWorkers())}}
	if size := proto.Size(reply); size > linkReplyLimit {
		t.Fatalf("The reply of list_workers is %d bytes, above the Link's bound of %d.", size, linkReplyLimit)
	}
}

// TestWorkerListCountsWhatItLeavesOut checks that a bounded list lists the workers' requests in
// rounds, the oldest of each worker before the second of any, at most 16 of one worker, and counts
// for each worker the requests that it leaves out.
func TestWorkerListCountsWhatItLeavesOut(t *testing.T) {
	t.Parallel()
	workers := manyWaitingWorkers()
	list := workerList(workers)
	most, least := 0, workerRequestsEach
	for i, summary := range list.GetWorkers() {
		requests := summary.GetRequests()
		if len(requests) > 0 && requests[0].GetRequestId() != workers[i].Requests[0].ID {
			t.Fatalf("The worker %d lists %s first, want its oldest request.", i, requests[0].GetRequestId())
		}
		if len(requests) > workerRequestsEach || len(requests)+int(summary.GetRequestsLeftOut()) != len(workers[i].Requests) {
			t.Fatalf("The worker %d lists %d requests and leaves out %d of %d.", i, len(requests), summary.GetRequestsLeftOut(), len(workers[i].Requests))
		}
		most, least = max(most, len(requests)), min(least, len(requests))
	}
	if most == 0 || most-least > 1 {
		t.Fatalf("The workers list between %d and %d requests, want the requests in rounds.", least, most)
	}
	few := workerList(workers[:2])
	if got := few.GetWorkers()[0]; len(got.GetRequests()) != workerRequestsEach || got.GetRequestsLeftOut() != 8 {
		t.Fatalf("A short list lists %d requests of a worker and leaves out %d, want 16 and 8.", len(got.GetRequests()), got.GetRequestsLeftOut())
	}
	requests, left := workerRequests(workers[0].Requests, 0)
	if len(requests) != workerRequestsEach || left != 8 {
		t.Fatalf("read_worker lists %d requests and leaves out %d, want 16 and 8.", len(requests), left)
	}
}
