package linktest

import (
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// waitWork waits until the server has the agent's first tool call. Studio refuses the report of an
// agent whose work it has not seen.
func (f *lifecycleFixture) waitWork(t *testing.T, agentID string) {
	t.Helper()
	waitFor(t, sprintSixWait, "the agent's work", func() bool {
		return scalar[int](t, f.db, "SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='tools'", agentID) > 0
	})
}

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
		{name: "FiledEarly", turns: [][]sprintSevenAction{{edit, sevenWait("file"), report(lesson), sevenText("done")}},
			prompts: 1, reports: []string{"The fixture needed two attempts."}},
		{name: "NotFiled", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenText("I have nothing to say.")}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_NOT_FILED},
		{name: "Crashed", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {{sprintSixAction: sprintSixAction{Exit: &crash}}}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_FAILED, state: webv1.AgentState_AGENT_STATE_FAILED},
		{name: "SwitchedOff", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenMark("asked"), sevenWait("never"), report(lesson)}}, prompts: 2},
		{name: "RecordingOff", off: true, turns: [][]sprintSevenAction{{edit, report(lesson), sevenText("done")}}, prompts: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newRestDStallFixture(t)
			record := func(enabled bool) {
				t.Helper()
				req := connect.NewRequest(&webv1.ConfigureSessionReportsRequest{Enabled: enabled})
				req.Header().Set("Lgtm-Request-Key", newPairedID())
				if _, err := f.settings.ConfigureSessionReports(t.Context(), req); err != nil {
					t.Fatal(err)
				}
			}
			if !test.off {
				record(true)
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
			if test.name == "FiledEarly" {
				f.waitWork(t, worker.GetId())
				f.release(t, workerStart, "file")
			}
			f.log.wait(t, sprintSixWait, "the worker to finish its task", worker.GetId(), sprintFiveIdle)
			f.writeArguments(t, leadStart, "stop-arguments", map[string]any{"worker_id": worker.GetId()})
			if record := f.record(t, leadStart, "stopped"); !record.succeeded() {
				t.Fatalf("stop_worker was refused: %s", record.text())
			} else if strings.Contains(record.text(), "closing") != (test.prompts == 2) {
				t.Fatalf("stop_worker did not say whether the worker files its report first: %s", record.text())
			}
			if test.name == "SwitchedOff" {
				f.waitMarker(t, workerStart, "asked")
				record(false)
				record(true)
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
			if test.prompts == 2 {
				// The lead was told that the place is not free yet, and hears when it is.
				waitFor(t, sprintSixWait, "the lead to hear of the free place", func() bool {
					return slices.ContainsFunc(sprintSixCalls(f.journal(t, leadStart), "session/prompt"), func(call sprintSixFrame) bool {
						return strings.Contains(call.text(t), "Its place is free.")
					})
				})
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

// A restart of the runner or of the server between the request and its answer keeps the request: the
// worker is asked once, its report is saved once, and its session then closes.
func TestClosingReportSurvivesRestart(t *testing.T) {
	t.Parallel()
	for _, what := range []string{"runner", "server"} {
		t.Run(what, func(t *testing.T) {
			t.Parallel()
			f := newSprintNineFixture(t, lifecycleOptions{process: true, server: func(o *servertest.Options) { o.Limits.AgentSweep = restDSweep }})
			settings := lgtmv1connect.NewSettingsServiceClient(f.server.HTTPClient, f.server.URL)
			req := connect.NewRequest(&webv1.ConfigureSessionReportsRequest{Enabled: true})
			req.Header().Set("Lgtm-Request-Key", newPairedID())
			if _, err := settings.ConfigureSessionReports(t.Context(), req); err != nil {
				t.Fatal(err)
			}
			f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
				c := f.base(id, start)
				if openingGoal(start) == "closing reports restart goal" {
					c.Turns = [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, map[string]any{"in_lead_checkout": true})}), nineCall(sprintSevenCall{Tool: "stop_worker", Result: "stopped", ArgumentsFile: "stop-args"}), nineText("waiting")}}
				} else {
					edit := nine(sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "edit", Kind: "edit", Title: "Edit", Path: "a.txt", Status: "completed"}}})
					c.Turns = [][]sprintNineAction{{edit, nineText("done")}, {nineMark("asked"), nineWait("continue"), nineCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: map[string]any{"no_lesson": "Routine edit."}}), nineText("filed")}}
				}
				return c
			}
			lead, first, _ := f.createLead(t, "closing reports restart goal")
			f.started(t, first, "started")
			worker := f.workerWithTask(t, lead, sprintSevenTask).GetId()
			start, _ := f.startAgentOf(t, worker)
			f.log.wait(t, sprintSixWait, "idle builder", worker, sprintFiveIdle)
			f.writeArguments(t, first, "stop-args", map[string]any{"worker_id": worker})
			f.waitMarker(t, start, "asked")
			if what == "server" {
				f.server.Restart(t)
				f.leg = f.nextWelcomed(t, "after server restart")
			} else {
				if f.proc.terminate(t) != 0 {
					t.Fatal("The runner did not end cleanly.")
				}
				receive(t, f.leg.done, "disconnected")
				f.proc = f.startProcess(t, nil)
				f.leg = f.nextWelcomed(t, "after runner restart")
				waitFor(t, sprintSixWait, "adopt worker", func() bool { return f.survivalRun(t, worker) == f.leg.observe().hello.runID })
			}
			f.release(t, start, "continue")
			if !f.record(t, start, "report").succeeded() {
				t.Error("The report was refused after the restart.")
			}
			waitFor(t, sprintSixWait, "worker stopped", func() bool {
				return scalar[string](t, f.db, "select state from agents where id=$1", worker) == "stopped"
			})
			if n := scalar[int](t, f.db, "select count(*) from session_reports where agent_id=$1 and agent_submitted", worker); n != 1 {
				t.Errorf("Studio saved %d reports, want 1.", n)
			}
			if n := len(sprintSixCalls(f.journal(t, start), "session/prompt")); n != 2 {
				t.Errorf("The worker received %d messages, want 2.", n)
			}
		})
	}
}
