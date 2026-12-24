package teams_test

import (
	"context"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// recordedAnswers stands in for the Requests part's answer_worker and counts its calls.
type recordedAnswers struct{ calls int }

func (r *recordedAnswers) AnswerWorker(context.Context, *store.Tx, string, string, *linkv1.AnswerWorkerRequest) (*linkv1.AnswerWorkerResult, error) {
	r.calls++
	return &linkv1.AnswerWorkerResult{}, nil
}

// TestWorkerDialogIsListedAndRefused checks decision 3 of issue 1931: list_workers names a worker
// that waits at a dialog of its program with the dialog's text and the statement that it is
// answered in the worker's terminal, for the owner, under the worker's identifier, and
// answer_worker refuses that identifier with one sentence.
func TestWorkerDialogIsListedAndRefused(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	wait := agents.RequestWait{ID: testWorker, Dialog: true, Question: true, AskedAt: since, Open: 1,
		Text: `It is answered in the worker's terminal. The worker's program shows: "Do you trust the files in this folder?".`, Answerer: linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER}
	worker := agents.Worker{ID: testWorker, Name: "Builder 1", Role: webv1.AgentRole_AGENT_ROLE_BUILDER,
		State: webv1.AgentState_AGENT_STATE_WORKING, Wait: &wait, Requests: []agents.RequestWait{wait}}
	workers := &fakeWorkers{worker: worker, workers: []agents.Worker{worker}}
	f := newToolsFixture(t, "teams_worker_dialog", workers)
	workflowtest.Exec(t, f.db, "CREATE TABLE requests (id text PRIMARY KEY, agent_id text)")
	answers := new(recordedAnswers)
	f.part.SetWorkerAnswers(answers)

	listed, err := f.call(t, toolCall(testStart, "list", &linkv1.ListWorkersRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	summary := listed.GetListWorkers().GetWorkers()[0]
	if got := summary.GetRequests(); summary.GetState() != linkv1.WorkerState_WORKER_STATE_WAITING || len(got) != 1 ||
		got[0].GetRequestId() != testWorker || got[0].GetAnswerer() != linkv1.WorkerWaitAnswerer_WORKER_WAIT_ANSWERER_OWNER ||
		!strings.HasPrefix(got[0].GetText(), "It is answered in the worker's terminal. ") {
		t.Fatalf("The worker at its dialog is listed as %v.", summary)
	}

	answer := &linkv1.CallToolRequest{AgentId: testLead, StartId: testStart, RunId: testRun, CallId: "answer",
		Tool: &linkv1.CallToolRequest_AnswerWorker{AnswerWorker: &linkv1.AnswerWorkerRequest{
			RequestId: testWorker, Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW}}}
	refused, err := f.call(t, answer)
	if err != nil || refused.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_REQUEST_FOR_OWNER ||
		refused.GetRefusal().GetSentence() != agents.DialogAnswerRefusal || answers.calls != 0 {
		t.Fatalf("answer_worker of the dialog returned %v, %v after %d answers, want the refusal for the owner.", refused, err, answers.calls)
	}

	// An idle worker at its dialog is listed as waiting and refused as well (review round 1, finding 5).
	idle := worker
	idle.State = webv1.AgentState_AGENT_STATE_IDLE
	workers.worker, workers.workers = idle, []agents.Worker{idle}
	listed, err = f.call(t, toolCall(testStart, "list-idle", &linkv1.ListWorkersRequest{}))
	if err != nil || listed.GetListWorkers().GetWorkers()[0].GetState() != linkv1.WorkerState_WORKER_STATE_WAITING {
		t.Fatalf("The idle worker at its dialog is listed as %v (%v), want waiting.", listed.GetListWorkers().GetWorkers(), err)
	}
	answer.CallId = "answer-idle"
	if refused, err := f.call(t, answer); err != nil || refused.GetRefusal().GetSentence() != agents.DialogAnswerRefusal || answers.calls != 0 {
		t.Fatalf("answer_worker of the idle worker's dialog returned %v, %v, want the refusal.", refused, err)
	}

	// A worker that waits for a request reaches the Requests part.
	workers.worker = agents.Worker{ID: testWorker, State: webv1.AgentState_AGENT_STATE_WORKING}
	answer.CallId = "answer-2"
	if _, err := f.call(t, answer); err != nil || answers.calls != 1 {
		t.Fatalf("answer_worker of a request returned %v after %d answers, want the Requests part's answer.", err, answers.calls)
	}
}
