package teams

import (
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// TestWaitNoticeNamesEveryWaitingWorker checks the one notice of a lead's waiting workers, issue
// 1904: the count, then each worker with the oldest request that the lead can answer, its
// identifier, and the count of such requests.
func TestWaitNoticeNamesEveryWaitingWorker(t *testing.T) {
	lead := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD
	if got := waitNotice(nil); got != "" {
		t.Fatalf("A notice without waiting workers is %q, want none.", got)
	}
	one := waitNotice(&agents.WaitingWorkers{Workers: []agents.WaitingWorker{{
		ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		Wait: agents.RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", Open: 1, Answerer: lead},
	}}})
	if want := "1 of your workers waits for an answer that you can give.\n" +
		"- Builder 1 (builder) asks to run a command: make release. Your level allows you to answer it with answer_worker. " +
		"The request is r1."; one != want {
		t.Fatalf("The notice of one worker is\n%s\nwant\n%s", one, want)
	}
	two := waitNotice(&agents.WaitingWorkers{Workers: []agents.WaitingWorker{
		{ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
			Wait: agents.RequestWait{ID: "r2", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "Edit main.go", Open: 3, Answerer: lead}},
		{ID: "w2", Name: "Reviewer 1", Role: webv1.AgentRole_AGENT_ROLE_REVIEWER,
			Wait: agents.RequestWait{ID: "r3", Action: linkv1.RequestAction_REQUEST_ACTION_READ, Text: "Read notes.md", Open: 1, Answerer: lead}},
	}})
	if want := "2 of your workers wait for an answer that you can give.\n" +
		"- Builder 1 (builder) asks to change files: Edit main.go. Your level allows you to answer it with answer_worker. " +
		"The request is r2. It has 3 requests that you can answer.\n" +
		"- Reviewer 1 (reviewer) asks to read files: Read notes.md. Your level allows you to answer it with answer_worker. " +
		"The request is r3."; two != want {
		t.Fatalf("The notice of two workers is\n%s\nwant\n%s", two, want)
	}
}

// TestWorkerSummaryShowsTheWait checks that list_workers lists a working worker with an open
// request as waiting, with its wait, and every other worker by its stored state.
func TestWorkerSummaryShowsTheWait(t *testing.T) {
	asked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	open := []agents.RequestWait{{Question: true, Text: "Which branch?", AskedAt: asked,
		Open: 1, Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}}
	list := workerList([]agents.Worker{{ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		State: webv1.AgentState_AGENT_STATE_WORKING, Wait: &open[0], Requests: open}, {ID: "w2", State: webv1.AgentState_AGENT_STATE_WORKING}})
	waiting, working := list.GetWorkers()[0], list.GetWorkers()[1]
	if wait := waiting.GetRequests(); waiting.GetState() != linkv1.WorkerState_WORKER_STATE_WAITING || len(wait) != 1 ||
		wait[0].GetKind() != linkv1.WorkerWaitKind_WORKER_WAIT_KIND_QUESTION || wait[0].GetText() != "Which branch?" || wait[0].GetOpenRequests() != 1 ||
		wait[0].GetAnswerer() != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER || !wait[0].GetAskedAt().AsTime().Equal(asked) {
		t.Fatalf("The waiting worker is listed as %v.", waiting)
	}
	if working.GetState() != linkv1.WorkerState_WORKER_STATE_WORKING || len(working.GetRequests()) != 0 {
		t.Fatalf("A worker without a wait is listed as %v.", working)
	}
}

// TestWorkerSummaryListsEveryRequest checks that list_workers names each open request of a waiting
// worker with its identifier and who may answer it.
func TestWorkerSummaryListsEveryRequest(t *testing.T) {
	asked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	open := []agents.RequestWait{
		{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", AskedAt: asked, Open: 2,
			Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER},
		{ID: "r2", Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "Edit main.go", AskedAt: asked.Add(time.Second), Open: 2,
			Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD},
	}
	summary := workerList([]agents.Worker{{ID: "w1", State: webv1.AgentState_AGENT_STATE_WORKING, Wait: &open[0], Requests: open}}).GetWorkers()[0]
	requests := summary.GetRequests()
	if summary.GetRequestsLeftOut() != 0 || len(requests) != 2 || requests[0].GetRequestId() != "r1" ||
		requests[1].GetRequestId() != "r2" || requests[1].GetAnswerer() != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD ||
		requests[1].GetOpenRequests() != 2 {
		t.Fatalf("The waiting worker is listed as %v.", summary)
	}
}
