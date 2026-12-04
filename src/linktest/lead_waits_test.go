package linktest

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

const (
	// leadWaitsFirst shortens the two minutes between the beginning of a worker's wait and the
	// first notice to its lead, through the field WorkerWaitFirst of app.Limits.
	leadWaitsFirst = 3 * time.Second
	leadWaitsSweep = 250 * time.Millisecond
)

// TestLeadReadsItsWaitingWorker is the paired check of issue 1904, first part. A worker asks to run
// a command and waits for the owner. The idle lead gets one notice that names the worker and what it
// asked, no sooner than the first interval after the worker asked, and the turn that the notice
// begins reads the worker in list_workers as waiting, with what it asked and the owner as the one
// who must answer. The first interval is shortened, so the case waits for no limit of the product.
func TestLeadReadsItsWaitingWorker(t *testing.T) {
	const goal = "lead waits goal"
	const task = "lead waits builder task"
	f := newStageOnePermissionsFixture(t, lifecycleOptions{server: func(o *servertest.Options) {
		o.Limits.AgentSweep = leadWaitsSweep
		o.Limits.WorkerWaitFirst = leadWaitsFirst
	}})
	f.plan7 = func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.permissionConfig(id, start)
		switch start.GetGoal() {
		case goal:
			config.Turns = [][]sprintSevenAction{
				{
					sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", task, nil)}),
					sevenText("the lead started its builder"),
				},
				{
					sevenCall(sprintSevenCall{Tool: "list_workers", Result: "waiting-list"}),
					sevenText("the lead read its waiting builder"),
				},
			}
		case task:
			config.Turns = [][]sprintSevenAction{{
				sevenText("the builder begins"),
				stageOneAsk("waits", stageOneClaudeCommand("toolu_release", "make release")),
				sevenText("never written"),
			}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, goal)
	f.started(t, leadStart, "started")
	worker := f.workerWithTask(t, lead, task)

	asked := f.waitRequest(t, "the builder's open request for make release", stageOneOpen(stageOneCommand(worker.GetId(), "make release")))
	notices := f.notices(t, lead, worker.GetId(), "the lead's notice of its waiting builder")
	if len(notices) != 1 {
		t.Fatalf("The lead got %d notices about its waiting builder, want 1.", len(notices))
	}
	text := notices[0].GetText()
	for _, part := range []string{"1 of your workers waits for an answer to a request.", worker.GetName() + " (builder) asks to run a command: make release.",
		"Only the owner can answer it."} {
		if !strings.Contains(text, part) {
			t.Fatalf("The notice %q lacks %q.", text, part)
		}
	}
	if told, began := notices[0].GetBeganAt().AsTime(), asked.GetAskedAt().AsTime(); told.Before(began.Add(leadWaitsFirst)) {
		t.Fatalf("The notice came %s after the builder asked, before the first interval of %s.", told.Sub(began), leadWaitsFirst)
	}

	// The turn that the notice began reads the builder as waiting.
	record := f.record(t, leadStart, "waiting-list")
	requireSprintSevenGiven(t, record)
	var listed struct {
		Workers []struct {
			WorkerID string `json:"worker_id"`
			State    string `json:"state"`
			Wait     struct {
				Kind, Action, Text, Answerer string
				OpenRequests                 int `json:"open_requests"`
			} `json:"wait"`
		} `json:"workers"`
	}
	if !record.succeeded() || json.Unmarshal([]byte(record.text()), &listed) != nil || len(listed.Workers) != 1 {
		t.Fatalf("list_workers returned %s %s, want the one builder.", record.Result, record.Error)
	}
	if got := listed.Workers[0]; got.WorkerID != worker.GetId() || got.State != "waiting" || got.Wait.Kind != "permission" ||
		got.Wait.Action != "execute" || got.Wait.Text != "make release" || got.Wait.Answerer != "owner" || got.Wait.OpenRequests != 1 {
		t.Fatalf("list_workers listed the builder as %+v, want it waiting for the owner's answer to make release.", got)
	}

	// While the builder still waits, no second notice comes before the repeat of 15 minutes.
	time.Sleep(4 * leadWaitsSweep)
	if again := f.notices(t, lead, worker.GetId(), "the lead's notices"); len(again) != 1 {
		t.Fatalf("The lead got %d notices about its waiting builder, want 1.", len(again))
	}
}
