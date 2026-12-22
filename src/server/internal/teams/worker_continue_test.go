package teams_test

import (
	"fmt"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// TestReadWorkerContinues checks review round 2 of issue 1904: read_worker reads every open
// request of a worker in parts of at most 16, from the position that requests_from names, and
// counts the requests after each part.
func TestReadWorkerContinues(t *testing.T) {
	t.Parallel()
	asked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	var open []agents.RequestWait
	for r := range 24 {
		open = append(open, agents.RequestWait{ID: fmt.Sprintf("01a24456-3663-7eca-aa00-%012d", r),
			Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", AskedAt: asked.Add(time.Duration(r) * time.Second)})
	}
	worker := agents.Worker{ID: testWorker, Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		State: webv1.AgentState_AGENT_STATE_WORKING, Wait: &open[0], Requests: open}
	f := newToolsFixture(t, "teams_read_continue", &fakeWorkers{worker: worker})
	read := func(call string, from uint32) *linkv1.ReadWorkerResult {
		t.Helper()
		reply, err := f.call(t, toolCall(testStart, call, &linkv1.ReadWorkerRequest{WorkerId: worker.ID, RequestsFrom: from}))
		if err != nil {
			t.Fatal(err)
		}
		return reply.GetReadWorker()
	}
	first := read("0190a000-0000-7000-8000-0000000000c1", 0)
	if len(first.GetRequests()) != 16 || first.GetRequestsLeftOut() != 8 || first.GetRequests()[0].GetRequestId() != open[0].ID {
		t.Fatalf("The first part lists %d requests and leaves out %d, want 16 and 8.", len(first.GetRequests()), first.GetRequestsLeftOut())
	}
	next := read("0190a000-0000-7000-8000-0000000000c2", 16)
	if len(next.GetRequests()) != 8 || next.GetRequestsLeftOut() != 0 || next.GetRequests()[0].GetRequestId() != open[16].ID {
		t.Fatalf("The next part lists %d requests and leaves out %d, want the last 8 from the 17th.", len(next.GetRequests()), next.GetRequestsLeftOut())
	}
	if past := read("0190a000-0000-7000-8000-0000000000c3", 100); len(past.GetRequests()) != 0 || past.GetRequestsLeftOut() != 0 {
		t.Fatalf("A part past the end lists %d requests, want none.", len(past.GetRequests()))
	}
}
