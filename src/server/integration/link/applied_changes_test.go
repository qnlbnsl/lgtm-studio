package linktest

import (
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// An approved suggestion reaches the next run, with the real server and the real runner. A builder
// files a lesson when its lead stops it, the owner edits it and applies it to the builders of the repository, the next
// builder's session opens with it, and the page names that builder. The running lead's session is
// left alone, and a builder after the withdrawal gets nothing.
func TestAppliedChangeReachesTheNextRun(t *testing.T) {
	t.Parallel()
	const suggestion, applied = "Seed the fixture before the tests.", "Seed the fixture first, with make seed."
	f := newRestDStallFixture(t)
	key := func(h interface{ Set(string, string) }) { h.Set("Lgtm-Request-Key", newPairedID()) }
	enable := connect.NewRequest(&webv1.ConfigureSessionReportsRequest{Enabled: true})
	key(enable.Header())
	if _, err := f.settings.ConfigureSessionReports(t.Context(), enable); err != nil {
		t.Fatal(err)
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "first", Arguments: sprintSevenStartArguments("builder", "the first task", map[string]any{"in_lead_checkout": true})}),
				sevenCall(sprintSevenCall{Tool: "stop_worker", Result: "stopped", ArgumentsFile: "stop-arguments"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "second", ArgumentsFile: "second-arguments"}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "third", ArgumentsFile: "third-arguments"}),
				sevenText("the lead started its builders"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{
				{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "edit-1", Kind: "edit", Title: "Edit a file", Path: "a.txt", Status: "completed"}}},
				sevenText("the builder is done"),
			}, {
				sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report",
					Arguments: map[string]any{"outcome": "The tests failed twice.", "improvement": suggestion, "category": "rule"}}),
			}}
		default:
			config.Turns = [][]sprintSevenAction{{sevenText("the builder is done")}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "applied change goal")
	first := f.workerWithTask(t, lead, "the first task")
	firstStart, _ := f.startAgentOf(t, first.GetId())
	f.log.wait(t, sprintSixWait, "the first builder to finish", first.GetId(), sprintFiveIdle)
	f.writeArguments(t, leadStart, "stop-arguments", map[string]any{"worker_id": first.GetId()})
	if record := f.record(t, firstStart, "report"); !record.succeeded() {
		t.Fatalf("The report was refused: %s", record.text())
	}
	review := connect.NewRequest(&webv1.ReviewSessionReportsRequest{})
	key(review.Header())
	if _, err := f.settings.ReviewSessionReports(t.Context(), review); err != nil {
		t.Fatal(err)
	}
	reply, err := f.settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{SuggestionsOnly: true}))
	if err != nil || len(reply.Msg.GetSuggestions()) != 1 || reply.Msg.GetSuggestions()[0].GetRepositoryId() == "" {
		t.Fatalf("The review made no suggestion for the repository: %v, %v.", reply, err)
	}
	pending := reply.Msg.GetSuggestions()[0]
	approve := connect.NewRequest(&webv1.ApproveSessionSuggestionRequest{Id: pending.GetId(), Suggestion: pending.GetSuggestion(),
		Apply: &webv1.InstructionText{Text: applied, RepositoryId: pending.GetRepositoryId(), Profile: "builder"}})
	key(approve.Header())
	if _, err := f.settings.ApproveSessionSuggestion(t.Context(), approve); err != nil {
		t.Fatal(err)
	}
	change := func() *webv1.InstructionChange {
		t.Helper()
		reply, err := f.settings.ListInstructionChanges(t.Context(), connect.NewRequest(&webv1.ListInstructionChangesRequest{RepositoryId: pending.GetRepositoryId()}))
		if err != nil || len(reply.Msg.GetChanges()) != 1 {
			t.Fatalf("The applied changes are %v, %v.", reply, err)
		}
		return reply.Msg.GetChanges()[0]
	}
	if r := change().GetRevisions(); len(r) != 1 || r[0].GetReceived() != 0 || change().GetSuggestion() != suggestion {
		t.Fatalf("The change is %v before any run.", r)
	}

	// builder starts a builder with the task and returns it with the text that its session opened with.
	builder := func(arguments, task string) (*webv1.Agent, string) {
		t.Helper()
		f.writeArguments(t, leadStart, arguments+"-arguments", sprintSevenStartArguments("builder", task, map[string]any{"in_lead_checkout": true}))
		if record := f.record(t, leadStart, arguments); !record.succeeded() {
			t.Fatalf("start_worker was refused: %s", record.text())
		}
		worker := f.workerWithTask(t, lead, task)
		startID, start := f.startAgentOf(t, worker.GetId())
		f.log.wait(t, sprintSixWait, "the builder to finish", worker.GetId(), sprintFiveIdle)
		return worker, sprintSevenInstructions(t, sprintSevenOpening(t, f.journal(t, startID)), start.GetInstructionsSha256())
	}
	worker, told := builder("second", "the task after the approval")
	if !strings.Contains(told, "## Changes that the owner approved\n\n- "+applied) {
		t.Fatal("The next builder was not told the applied change.")
	}
	if opening := string(sprintSevenOpening(t, f.journal(t, leadStart)).Params); strings.Contains(opening, applied) {
		t.Fatal("The running lead was told the change.")
	}
	waitFor(t, 10*time.Second, "the receipt of the next run", func() bool {
		r := change().GetRevisions()[0]
		return r.GetReceived() == 1 && r.GetLastAgentId() == worker.GetId() && r.GetLastReceivedAt() != nil
	})

	withdraw := connect.NewRequest(&webv1.SaveInstructionChangeRequest{Id: change().GetId(), Revision: 1})
	key(withdraw.Header())
	if _, err := f.settings.SaveInstructionChange(t.Context(), withdraw); err != nil {
		t.Fatal(err)
	}
	if _, told = builder("third", "the task after the withdrawal"); told == "" || strings.Contains(told, "Changes that the owner approved") {
		t.Fatal("The builder after the withdrawal was still told the change.")
	}
}
