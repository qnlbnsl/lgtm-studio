package teams

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
)

// TestWaitNoticeNamesAWorkerAtItsDialog checks the notice of decision 3 of issue 1931: a worker
// that waits at a dialog of its program is named with the dialog and the statement that only the
// owner answers it, in the worker's terminal, beside the requests that the lead can answer.
func TestWaitNoticeNamesAWorkerAtItsDialog(t *testing.T) {
	got := waitNotice(&agents.WaitingWorkers{Workers: []agents.WaitingWorker{
		{ID: "w1", Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
			Wait: agents.RequestWait{ID: "r1", Action: linkv1.RequestAction_REQUEST_ACTION_EXECUTE, Text: "make release", Open: 1,
				Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_LEAD}},
		{ID: "w2", Name: "Builder 2", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
			Wait: agents.RequestWait{ID: "w2", Dialog: true, Question: true, Open: 1,
				Text:     `It is answered in the worker's terminal. The worker's program shows: "Do you trust the files in this folder?".`,
				Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}},
	}})
	if want := "1 of your workers waits for an answer that you can give. " +
		"1 of your workers waits at a dialog that the owner answers in its terminal.\n" +
		"- Builder 1 (builder) asks to run a command: make release. Your level allows you to answer it with answer_worker. " +
		"The request is r1.\n" +
		"- Builder 2 (builder) waits at a dialog of its program. It is answered in the worker's terminal. " +
		"The worker's program shows: \"Do you trust the files in this folder?\". Only the owner can answer it."; got != want {
		t.Fatalf("The notice is\n%s\nwant\n%s", got, want)
	}
}
