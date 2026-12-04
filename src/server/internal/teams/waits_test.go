package teams

import (
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// TestWaitNoticeNamesEveryWaitingWorker checks the one notice of a lead's waiting workers, issue
// 1904: the count, then each worker with what it asked and who must answer.
func TestWaitNoticeNamesEveryWaitingWorker(t *testing.T) {
	owner := linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER
	if got := waitNotice(nil); got != "" {
		t.Fatalf("A notice without waiting workers is %q, want none.", got)
	}
	one := waitNotice(&agents.WaitingWorkers{Workers: []agents.WaitingWorker{{
		ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		Wait: agents.RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", Open: 1, Answerer: owner},
	}}})
	if want := "1 of your workers waits for an answer to a request.\n" +
		"- Builder 1 (builder) asks to run a command: make release. Only the owner can answer it."; one != want {
		t.Fatalf("The notice of one worker is\n%s\nwant\n%s", one, want)
	}
	two := waitNotice(&agents.WaitingWorkers{Workers: []agents.WaitingWorker{
		{ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
			Wait: agents.RequestWait{Action: linkv1.RequestAction_REQUEST_ACTION_EDIT, Text: "Edit main.go", Open: 3, Answerer: owner}},
		{ID: "w2", Name: "Reviewer 1", Role: webv1.AgentRole_AGENT_ROLE_REVIEWER,
			Wait: agents.RequestWait{Question: true, Text: "Which branch?", Open: 1, Answerer: owner}},
	}})
	if want := "2 of your workers wait for an answer to a request.\n" +
		"- Builder 1 (builder) asks to change files: Edit main.go. Only the owner can answer it. It has 3 open requests.\n" +
		"- Reviewer 1 (reviewer) asks a question: Which branch? Only the owner can answer it."; two != want {
		t.Fatalf("The notice of two workers is\n%s\nwant\n%s", two, want)
	}
}

// TestWorkerSummaryShowsTheWait checks that list_workers lists a working worker with an open
// request as waiting, with its wait, and every other worker by its stored state.
func TestWorkerSummaryShowsTheWait(t *testing.T) {
	asked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
	waiting := workerSummary(agents.Worker{ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		State: webv1.AgentState_AGENT_STATE_WORKING, Wait: &agents.RequestWait{Question: true, Text: "Which branch?", AskedAt: asked,
			Open: 2, Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}})
	if waiting.GetState() != linkv1.WorkerState_WORKER_STATE_WAITING || waiting.GetWait().GetKind() != linkv1.WorkerWaitKind_WORKER_WAIT_KIND_QUESTION ||
		waiting.GetWait().GetText() != "Which branch?" || waiting.GetWait().GetOpenRequests() != 2 ||
		waiting.GetWait().GetAnswerer() != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER || !waiting.GetWait().GetAskedAt().AsTime().Equal(asked) {
		t.Fatalf("The waiting worker is listed as %v.", waiting)
	}
	working := workerSummary(agents.Worker{ID: "w2", State: webv1.AgentState_AGENT_STATE_WORKING})
	if working.GetState() != linkv1.WorkerState_WORKER_STATE_WORKING || working.GetWait() != nil {
		t.Fatalf("A worker without a wait is listed as %v.", working)
	}
}
