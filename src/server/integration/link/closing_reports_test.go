package linktest

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The closing reports, with the real server and the real runner. A lead stops a finished worker, and
// the worker's session closes only after its report or a recorded reason.
func TestClosingReports(t *testing.T) {
	t.Parallel()
	edit := sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "edit-1", Kind: "edit", Title: "Edit a file", Path: "a.txt", Status: "completed"}}}
	report := func(arguments map[string]any) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: arguments})
	}
	lesson := map[string]any{"outcome": "The fixture needed two attempts.", "improvement": "Check the fixture first.", "category": "workflow"}
	crash := 1
	for _, test := range []struct {
		name string
		// off leaves session recording off.
		off   bool
		turns [][]sprintSevenAction
		// prompts is how many messages the worker receives.
		prompts int
		reports []string
		unfiled webv1.UnfiledReason
		state   webv1.AgentState
	}{
		{name: "Filed", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {report(lesson), sevenText("reported")}},
			prompts: 2, reports: []string{"The fixture needed two attempts."}},
		{name: "NoLesson", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {report(map[string]any{"no_lesson": "A routine edit."})}},
			prompts: 2, reports: []string{"No new lesson: A routine edit."}},
		{name: "FiledEarly", turns: [][]sprintSevenAction{{edit, report(lesson), sevenText("done")}},
			prompts: 1, reports: []string{"The fixture needed two attempts."}},
		{name: "NotFiled", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenText("I have nothing to say.")}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_NOT_FILED},
		{name: "Crashed", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {{sprintSixAction: sprintSixAction{Exit: &crash}}}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_FAILED, state: webv1.AgentState_AGENT_STATE_FAILED},
		{name: "RecordingOff", off: true, turns: [][]sprintSevenAction{{edit, report(lesson), sevenText("done")}}, prompts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newRestDStallFixture(t)
			if !test.off {
				req := connect.NewRequest(&webv1.ConfigureSessionReportsRequest{Enabled: true})
				req.Header().Set("Lgtm-Request-Key", newPairedID())
				if _, err := f.settings.ConfigureSessionReports(t.Context(), req); err != nil {
					t.Fatal(err)
				}
			}
			f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				if n == 0 {
					config.Turns = [][]sprintSevenAction{{
						sevenCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask,
							map[string]any{"in_lead_checkout": true})}),
						sevenCall(sprintSevenCall{Tool: "stop_worker", Result: "stopped", ArgumentsFile: "stop-arguments"}),
						sevenText("the lead stopped its builder"),
					}}
					return config
				}
				config.Turns = test.turns
				return config
			}
			lead, leadStart, project := f.createLead(t, "closing reports goal")
			f.started(t, leadStart, "started")
			worker := f.worker(t, lead)
			workerStart, _ := f.startAgentOf(t, worker.GetId())
			f.log.wait(t, sprintSixWait, "the worker to finish its task", worker.GetId(), sprintFiveIdle)
			f.writeArguments(t, leadStart, "stop-arguments", map[string]any{"worker_id": worker.GetId()})
			if record := f.record(t, leadStart, "stopped"); !record.succeeded() {
				t.Fatalf("stop_worker was refused: %s", record.text())
			}
			state := test.state
			if state == 0 {
				state = webv1.AgentState_AGENT_STATE_STOPPED
			}
			f.log.wait(t, sprintSixWait, "the worker to end", worker.GetId(), func(agent *webv1.Agent) bool { return agent.GetState() == state })

			prompts := sprintSixCalls(f.journal(t, workerStart), "session/prompt")
			if len(prompts) != test.prompts {
				t.Fatalf("The worker received %d messages, want %d.", len(prompts), test.prompts)
			}
			if test.prompts == 2 && !strings.Contains(prompts[1].text(t), "submit_session_report") {
				t.Fatal("The second message did not ask for the closing report.")
			}
			if len(test.reports) > 0 || test.off {
				if record := f.record(t, workerStart, "report"); record.succeeded() == test.off {
					t.Fatalf("The report's call answered %s", record.text())
				}
			}
			var filed []string
			var unfiled []*webv1.UnfiledSessionReport
			waitFor(t, 10*time.Second, "the closing report's record", func() bool {
				reply, err := f.settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
				if err != nil {
					t.Fatal(err)
				}
				filed, unfiled = nil, reply.Msg.GetUnfiled()
				for _, r := range reply.Msg.GetReports() {
					if r.GetAgentSubmitted() {
						if r.GetAgentId() != worker.GetId() || r.GetProjectId() != project {
							t.Fatal("The report names another agent or project.")
						}
						filed = append(filed, r.GetOutcome())
					}
				}
				return test.unfiled == 0 || len(unfiled) > 0
			})
			if !slices.Equal(filed, test.reports) {
				t.Fatalf("The saved reports are %q, want %q.", filed, test.reports)
			}
			if test.unfiled == 0 && len(unfiled) != 0 || test.unfiled != 0 && (len(unfiled) != 1 || unfiled[0].GetReason() != test.unfiled || unfiled[0].GetAgentId() != worker.GetId()) {
				t.Fatalf("The missing reports are %v, want the reason %v.", unfiled, test.unfiled)
			}
		})
	}
}
