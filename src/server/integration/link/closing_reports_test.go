package linktest

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The closing reports, with the real server and the real runner. A lead stops a finished worker, and
// the worker's session closes only after its report or a recorded reason.
func TestClosingReports(t *testing.T) {
	t.Parallel()
	edit := sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "edit-1", Kind: "edit", Title: "Edit a file", Path: "a.txt", Status: "completed"}}}
	report := func(arguments map[string]any) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: arguments})
	}
	early := sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "early", Arguments: map[string]any{"no_lesson": "Nobody asked."}})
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
		// Studio asked for no report yet, so it takes none, and the worker still owes its own.
		{name: "FiledUnasked", turns: [][]sprintSevenAction{{edit, early, sevenText("done")}, {report(lesson)}},
			prompts: 2, reports: []string{"The fixture needed two attempts."}},
		// The assignment owes the report, whatever the worker did with it.
		{name: "NothingDone", turns: [][]sprintSevenAction{{early, sevenText("There was nothing to do.")}, {report(map[string]any{"no_lesson": "Nothing was done."})}},
			prompts: 2, reports: []string{"No new lesson: Nothing was done."}},
		{name: "NotFiled", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenText("I have nothing to say.")}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_NOT_FILED},
		{name: "Crashed", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {{sprintSixAction: sprintSixAction{Exit: &crash}}}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_FAILED, state: webv1.AgentState_AGENT_STATE_FAILED},
		{name: "SwitchedOff", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenMark("asked"), sevenWait("never"), report(lesson)}}, prompts: 2},
		// Stop now ends the worker in the turn of its request, without an answer.
		{name: "StopNow", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenMark("asked"), sevenWait("never")}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_STOPPED},
		// The removal of the machine settles the request in the same write.
		{name: "Removed", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {sevenMark("asked"), sevenWait("never")}},
			prompts: 2, unfiled: webv1.UnfiledReason_UNFILED_REASON_MACHINE_REMOVED, state: webv1.AgentState_AGENT_STATE_FAILED},
		{name: "RemovedAfterTheReport", turns: [][]sprintSevenAction{{edit, sevenText("done")}, {report(lesson), sevenMark("asked"), sevenWait("never")}},
			prompts: 2, reports: []string{"The fixture needed two attempts."}, state: webv1.AgentState_AGENT_STATE_FAILED},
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
			if test.name == "StopNow" {
				f.waitMarker(t, workerStart, "asked")
				if _, err := f.agents.StopAgent(t.Context(), s1RepoKeyed(&webv1.StopAgentRequest{AgentId: worker.GetId()})); err != nil {
					t.Fatal(err)
				}
			}
			removed := strings.HasPrefix(test.name, "Removed")
			if removed {
				f.waitMarker(t, workerStart, "asked")
				remove(t, f.page, f.id)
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
			if n := scalar[int](t, f.db, "SELECT count(*) FROM session_closings WHERE deadline IS NOT NULL"); removed && n != 0 {
				t.Fatalf("The removal left %d deadlines.", n)
			}
			if test.prompts == 2 && !removed {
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
			if test.name == "FiledUnasked" || test.name == "NothingDone" {
				if record := f.record(t, workerStart, "early"); !record.refused() || !strings.Contains(record.text(), "did not ask") {
					t.Fatalf("The report that nobody asked for was answered with %s", record.text())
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

// A read-only reviewer without a task on the board has an assignment, so its session closes with a
// report too. The reviewer runs on another harness than the builder.
func TestReadOnlyReviewerClosingReport(t *testing.T) {
	t.Parallel()
	f := newRestDStallFixture(t)
	configureGovernedLead(t, f.sprintSixFixture, true)
	if _, err := f.settings.ConfigureSessionReports(t.Context(), s1RepoKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: true})); err != nil {
		t.Fatal(err)
	}
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		switch n {
		case 0:
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "builder", Arguments: sprintSevenStartArguments("builder", "the change", map[string]any{"in_lead_checkout": true})}),
				sevenCall(sprintSevenCall{Tool: "start_worker", Result: "reviewer", ArgumentsFile: "review-arguments"}),
				sevenCall(sprintSevenCall{Tool: "stop_worker", Result: "stopped", ArgumentsFile: "stop-arguments"}),
				sevenText("the lead stopped its reviewer"),
			}}
		case 1:
			config.Turns = [][]sprintSevenAction{{sevenText("the builder is done")}}
		default:
			config.Turns = [][]sprintSevenAction{{
				{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "read-1", Kind: "read", Title: "Read a.txt", Path: "a.txt", Status: "completed"}}},
				sevenText("The change is clean."),
			}, {sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: "report", Arguments: map[string]any{"no_lesson": "A clean review."}})}}
		}
		return config
	}
	lead, leadStart, _ := f.createLead(t, "read-only review goal")
	f.started(t, leadStart, "builder")
	builder := f.workerWithTask(t, lead, "the change")
	f.log.wait(t, sprintSixWait, "the builder to finish", builder.GetId(), sprintFiveIdle)
	f.writeArguments(t, leadStart, "review-arguments", sprintSevenStartArguments("reviewer", "the review", map[string]any{
		"in_lead_checkout": true, "permission_level": "read_only",
		"reviewed_subject_id": scalar[string](t, f.db, "SELECT id FROM model_policy_assignments WHERE agent_id=$1", builder.GetId())}))
	if record := f.record(t, leadStart, "reviewer"); !record.succeeded() {
		t.Fatalf("start_worker was refused: %s", record.text())
	}
	reviewer := f.workerWithTask(t, lead, "the review")
	reviewerStart, command := f.startAgentOf(t, reviewer.GetId())
	if _, first := f.startAgentOf(t, builder.GetId()); command.GetHarness() == first.GetHarness() {
		t.Fatal("The reviewer runs on the harness of the builder.")
	}
	f.log.wait(t, sprintSixWait, "the reviewer to finish", reviewer.GetId(), sprintFiveIdle)
	f.writeArguments(t, leadStart, "stop-arguments", map[string]any{"worker_id": reviewer.GetId()})
	if record := f.record(t, reviewerStart, "report"); !record.succeeded() {
		t.Fatalf("The report was refused: %s", record.text())
	}
	f.log.wait(t, sprintSixWait, "the reviewer to end", reviewer.GetId(), func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED
	})
	if state := scalar[string](t, f.db, "SELECT state FROM session_closings WHERE agent_id=$1", reviewer.GetId()); state != "no_lesson" {
		t.Fatalf("The reviewer's request is %q.", state)
	}
}

// A repository agent is asked for its report once after its work, when it was quiet for a while. An
// answer that is still on its way when recording goes off, and that reaches Studio after new work,
// is refused, and the new work gets its own request. An answer without work gets none.
func TestRepositoryAgentClosingReport(t *testing.T) {
	t.Parallel()
	const goal = "Keep this repository in order"
	f := newS1RepoFixture(t, lifecycleOptions{server: func(o *servertest.Options) { o.Limits.AgentSweep = restDSweep }})
	settings := lgtmv1connect.NewSettingsServiceClient(f.server.HTTPClient, f.server.URL)
	record := func(enabled bool) {
		t.Helper()
		if _, err := settings.ConfigureSessionReports(t.Context(), s1RepoKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: enabled})); err != nil {
			t.Fatal(err)
		}
	}
	reports := func() []*webv1.SessionReport {
		t.Helper()
		reply, err := settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return slices.DeleteFunc(reply.Msg.GetReports(), func(r *webv1.SessionReport) bool { return !r.GetAgentSubmitted() })
	}
	record(true)
	// The relay keeps the first report back until the test lets it go.
	arrived, letGo := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(letGo) })
	t.Cleanup(release)
	var once sync.Once
	log := f.relay.sideLog()
	log.mu.Lock()
	log.hold = func(call *linkv1.CallToolRequest) {
		if call.GetSubmitSessionReport().GetNoLesson() == "The first work." {
			once.Do(func() { close(arrived) })
			<-letGo
		}
	}
	log.mu.Unlock()

	tool := func(id, kind, title string) sprintNineAction {
		return nine(sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: id, Kind: kind, Title: title, Status: "completed"}}})
	}
	report := func(name, reason string) sprintNineAction {
		return nineCall(sprintSevenCall{Tool: "submit_session_report", Result: name, Arguments: map[string]any{"no_lesson": reason}})
	}
	f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
		if again || openingGoal(start) != goal {
			return nil
		}
		return [][]sprintNineAction{
			{tool("question", "read", "Read notes"), nineText("The repository is from May.")},
			// The command counts as it stands. Nobody looks for what it changed.
			{tool("work-1", "execute", "make generate"), {Write: &sprintNineWrite{Path: "generated.txt", Text: "generated"}}, nineText("Generated.")},
			{report("first-report", "The first work.")},
			{tool("work-2", "edit", "Edit notes"), nineText("Edited.")},
			{report("second-report", "The second work.")},
			{tool("question-2", "read", "Read notes"), nineText("The notes are short.")},
		}
	})
	agent, _, start := f.repositoryAgent(t, goal)
	prompts := func() int { return len(sprintSixCalls(f.journal(t, start), "session/prompt")) }
	idle := func(turns int) {
		t.Helper()
		waitFor(t, sprintSixWait, fmt.Sprintf("the repository agent to be idle after message %d", turns), func() bool {
			return prompts() == turns && scalar[string](t, f.db, "SELECT state FROM agents WHERE id=$1", agent) == "idle"
		})
	}
	say := func(text string) {
		t.Helper()
		if _, err := f.agents.SendMessage(t.Context(), s1RepoKeyed(&webv1.SendMessageRequest{AgentId: agent, Text: text})); err != nil {
			t.Fatal(err)
		}
	}
	quiet := func() {
		t.Helper()
		execute(t, f.db, "UPDATE agents SET created_at=created_at-interval '1 hour', last_output_at=last_output_at-interval '1 hour' WHERE id=$1", agent)
		restDAwaitSweep(t)
	}
	f.log.wait(t, sprintSixWait, "the repository agent to answer", agent, sprintFiveIdle)
	quiet()
	idle(1)
	say("Generate the files.")
	idle(2)
	restDAwaitSweep(t)
	idle(2)
	quiet()
	select {
	case <-arrived:
	case <-time.After(sprintSixWait):
		t.Fatal("The repository agent was not asked for its report.")
	}
	record(false)
	idle(3)
	record(true)
	say("Edit the notes.")
	idle(4)
	release()
	var refused bool
	waitFor(t, sprintSixWait, "the server's answer to the late report", func() bool {
		for _, call := range f.relay.sideCalls() {
			request, _ := call.request.(*linkv1.CallToolRequest)
			reply, _ := call.reply.(*linkv1.CallToolResponse)
			if request.GetSubmitSessionReport() != nil && reply != nil {
				if request.GetClosingRequestId() == "" {
					t.Fatal("The report does not name its request.")
				}
				refused = strings.Contains(reply.GetRefusal().GetSentence(), "no longer waits")
				return true
			}
		}
		return false
	})
	if !refused || len(reports()) != 0 {
		t.Fatalf("The server took the late report: refused %t, saved %v.", refused, reports())
	}
	quiet()
	idle(5)
	if second := f.record(t, start, "second-report"); !second.succeeded() {
		t.Fatalf("The report of the new work was refused: %s", second.text())
	}
	say("Are the notes long?")
	idle(6)
	quiet()
	restDAwaitSweep(t)
	idle(6)
	if saved := reports(); len(saved) != 1 || saved[0].GetOutcome() != "No new lesson: The second work." {
		t.Fatalf("The saved reports are %v.", saved)
	}
}

// A command counts for its agent as soon as Studio records it. The repository agent and a chat work in
// the same checkout. The program of one writes a file and ends with an error right after its command.
// This leaves the record of an interruption, and the other one owes nothing.
func TestClosingReportCommandBeforeACrash(t *testing.T) {
	t.Parallel()
	const goal, question = "Keep this repository in order", "How old is this repository?"
	for _, chatRuns := range []bool{false, true} {
		t.Run(fmt.Sprintf("chat runs it %t", chatRuns), func(t *testing.T) {
			t.Parallel()
			f := newS1RepoFixture(t, lifecycleOptions{server: func(o *servertest.Options) { o.Limits.AgentSweep = restDSweep }})
			settings := lgtmv1connect.NewSettingsServiceClient(f.server.HTTPClient, f.server.URL)
			if _, err := settings.ConfigureSessionReports(t.Context(), s1RepoKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: true})); err != nil {
				t.Fatal(err)
			}
			crash := 1
			f.setTurns(func(start *linkv1.StartAgent, again bool) [][]sprintNineAction {
				if again {
					return nil
				}
				return [][]sprintNineAction{
					{nine(sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "read", Kind: "read", Title: "Read notes", Status: "completed"}}}), nineText("It is from May.")},
					{
						nine(sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "work", Kind: "execute", Title: "make generate", Status: "completed"}}}),
						{Write: &sprintNineWrite{Path: "generated.txt", Text: "generated"}},
						nine(sprintSevenAction{sprintSixAction: sprintSixAction{Exit: &crash}}),
					},
				}
			})
			works, project, repositoryStart := f.repositoryAgent(t, goal)
			f.log.wait(t, sprintSixWait, "the repository agent to answer", works, sprintFiveIdle)
			repository := scalar[string](t, f.db, "SELECT repository_id FROM projects WHERE id=$1", project)
			chats := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			created, err := chats.CreateChat(t.Context(), s1RepoKeyed(&webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: repository, Text: question}))
			if err != nil {
				t.Fatal(err)
			}
			reads := created.Msg.GetChat().GetAgentId()
			chatStart, start := f.startAgentOf(t, reads)
			f.log.wait(t, sprintSixWait, "the chat to answer", reads, sprintFiveIdle)
			if sprintSevenRealPath(t, start.GetResolvedPath()) != sprintSevenRealPath(t, f.checkout) {
				t.Fatal("The chat does not share the checkout of the repository agent.")
			}
			readsStart := chatStart
			if chatRuns {
				works, reads, readsStart = reads, works, repositoryStart
			}
			if _, err := f.agents.SendMessage(t.Context(), s1RepoKeyed(&webv1.SendMessageRequest{AgentId: works, Text: "Generate the files."})); err != nil {
				t.Fatal(err)
			}
			var unfiled []*webv1.UnfiledSessionReport
			waitFor(t, sprintSixWait, "the interrupted report", func() bool {
				reply, err := settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
				if err != nil {
					t.Fatal(err)
				}
				unfiled = reply.Msg.GetUnfiled()
				return len(unfiled) > 0
			})
			execute(t, f.db, "UPDATE agents SET created_at=created_at-interval '2 hours', last_output_at=last_output_at-interval '2 hours' WHERE id=$1", reads)
			for range 3 {
				restDAwaitSweep(t)
			}
			if len(unfiled) != 1 || unfiled[0].GetAgentId() != works || unfiled[0].GetReason() != webv1.UnfiledReason_UNFILED_REASON_FAILED {
				t.Fatalf("The missing reports are %v.", unfiled)
			}
			if n := scalar[int](t, f.db, "SELECT count(*) FROM session_closings"); n != 1 {
				t.Fatalf("Studio keeps %d records, want only the one of the agent that ran the command.", n)
			}
			if n := len(sprintSixCalls(f.journal(t, readsStart), "session/prompt")); n != 1 {
				t.Fatalf("The agent that only read received %d messages, want 1.", n)
			}
		})
	}
}

// Questions that join the turn of the request are answered. Studio asks once more with the same
// request and then lists the report as missing, so questions never make further prompts.
func TestClosingReportQuestions(t *testing.T) {
	t.Parallel()
	f := newRestDStallFixture(t)
	if _, err := f.settings.ConfigureSessionReports(t.Context(), s1RepoKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: true})); err != nil {
		t.Fatal(err)
	}
	answer := func(n int) []sprintSevenAction {
		return []sprintSevenAction{sevenMark(fmt.Sprintf("asked-%d", n)), sevenSteered(1), sevenText("Yes, it is done.")}
	}
	f.plan7 = func(_ int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		edit := sprintSevenAction{sprintSixAction: sprintSixAction{Tool: &sprintSixTool{ID: "edit-1", Kind: "edit", Title: "Edit a file", Path: "a.txt", Status: "completed"}}}
		config.Turns = [][]sprintSevenAction{{edit, sevenText("The project is done.")}, answer(1), answer(2), answer(3)}
		return config
	}
	lead, start, project := f.createLead(t, "closing report questions goal")
	f.log.wait(t, sprintSixWait, "the lead to finish", lead, sprintFiveIdle)
	execute(t, f.db, "UPDATE project_stages SET phase_id='done', phase_entered_at=clock_timestamp() WHERE project_id=$1", project)
	for n := 1; n <= 2; n++ {
		f.waitMarker(t, start, fmt.Sprintf("asked-%d", n))
		if _, err := f.agents.SendMessage(t.Context(), s1RepoKeyed(&webv1.SendMessageRequest{AgentId: lead, Text: "Is it done?"})); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, sprintSixWait, "the missing report", func() bool {
		return scalar[string](t, f.db, "SELECT coalesce(max(state||'/'||reason),'') FROM session_closings WHERE agent_id=$1", lead) == "missing/not_filed"
	})
	for range 4 {
		restDAwaitSweep(t)
	}
	if n := len(sprintSixCalls(f.journal(t, start), "session/prompt")); n != 3 {
		t.Errorf("The lead received %d prompts, want its goal and two requests.", n)
	}
	if n := scalar[int](t, f.db, "SELECT count(*) FROM session_closings WHERE agent_id=$1 AND attempts=2", lead); n != 1 {
		t.Errorf("Studio keeps %d requests, want one with two prompts.", n)
	}
}

// One request covers every assignment since the last report and names them. Later work gets a request
// of its own, and an agent that ends before the request leaves one missing report for all of them.
func TestClosingReportCoversAssignments(t *testing.T) {
	t.Parallel()
	crash := 1
	report := func(reason string) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "submit_session_report", Result: reason, Arguments: map[string]any{"no_lesson": reason}})
	}
	finish := func(n int) sprintSevenAction {
		return sevenCall(sprintSevenCall{Tool: "finish_task", Result: fmt.Sprintf("finished-%d", n), ArgumentsFile: fmt.Sprintf("finish-%d", n)})
	}
	lexer, parser, printer := "1.1 Lexer", "1.2 Parser", "1.3 Printer"
	for _, test := range []struct {
		name string
		// turns are the turns of the builder after its first two assignments.
		turns [][]sprintSevenAction
		// second is what follows the second assignment in its turn.
		second  sprintSevenAction
		state   webv1.AgentState
		reports [][]string
		unfiled []string
	}{
		{name: "AfterTheRequest", second: sevenText("done"), state: webv1.AgentState_AGENT_STATE_STOPPED,
			turns:   [][]sprintSevenAction{{sevenMark("asked"), sevenSteered(1), report("two"), finish(3), sevenText("done")}, {report("one")}},
			reports: [][]string{{printer}, {lexer, parser}}},
		{name: "OffAndOn", second: sevenText("done"), state: webv1.AgentState_AGENT_STATE_STOPPED,
			turns:   [][]sprintSevenAction{{finish(3), sevenText("done")}, {report("one")}},
			reports: [][]string{{printer}}},
		{name: "Stopped", second: sevenText("done"), state: webv1.AgentState_AGENT_STATE_STOPPED, unfiled: []string{lexer, parser}},
		{name: "Crashed", second: sprintSevenAction{sprintSixAction: sprintSixAction{Exit: &crash}}, state: webv1.AgentState_AGENT_STATE_FAILED, unfiled: []string{lexer, parser}},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			f := newSweepFixture(t, time.Hour)
			configureGovernedLead(t, f.sprintSixFixture, false)
			record := func(enabled bool) {
				t.Helper()
				if _, err := f.settings.ConfigureSessionReports(t.Context(), s1RepoKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: enabled})); err != nil {
					t.Fatal(err)
				}
			}
			record(true)
			call := func(tool, name string) sprintSevenAction {
				return sevenCall(sprintSevenCall{Tool: tool, Result: name, ArgumentsFile: name + "-args"})
			}
			f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
				config := f.config(id)
				if n == 0 {
					turn := []sprintSevenAction{sevenWait(partThreeAAgreed), partThreeANoScreenChanges(),
						sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{"name": "Parser", "goal": "Parse the language."}}),
						call("add_tasks", "added"), call("start_worker", "started"), call("assign_task", "assigned-2")}
					if test.name == "AfterTheRequest" {
						turn = append(turn, call("stop_worker", "stopped-1"))
					}
					if len(test.turns) > 0 {
						turn = append(turn, call("assign_task", "assigned-3"), call("stop_worker", "stopped-2"))
					}
					config.Turns = [][]sprintSevenAction{append(turn, sevenText("the lead gave three tasks"))}
					return config
				}
				config.Turns = append([][]sprintSevenAction{{finish(1), sevenText("done")}, {finish(2), test.second}}, test.turns...)
				return config
			}
			_, leadStart, project := f.createLead(t, "closing report assignments goal")
			f.agree(t, project, leadStart)
			sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
			f.keepChangedCopy(t, sprintID, func(workflow map[string]any) {
				settings := workflow["settings"].(map[string]any)
				settings["tests"], settings["agent_review"] = false, false
			})
			f.writeArguments(t, leadStart, "added-args", map[string]any{"sprint_id": sprintID, "tasks": []any{
				partThreeATask("Lexer", "other", []string{"lexer.go"}), partThreeATask("Parser", "other", []string{"parser.go"}),
				partThreeATask("Printer", "other", []string{"printer.go"}),
			}})
			ids := partThreeATaskIDs(t, f.succeeded(t, leadStart, "added"))
			f.writeArguments(t, leadStart, "started-args", partThreeAStartOnTask(ids["1.1"]))
			worker := partThreeAText(f.succeeded(t, leadStart, "started"), "worker_id")
			workerStart, _ := f.startAgentOf(t, worker)
			finished := func(n int) {
				t.Helper()
				name := fmt.Sprintf("finish-%d", n)
				f.writeArguments(t, workerStart, name, map[string]any{"task_id": ids[fmt.Sprintf("1.%d", n)], "outcome": "complete", "summary": "Done."})
				f.succeeded(t, workerStart, fmt.Sprintf("finished-%d", n))
			}
			assigned := func(n int) {
				t.Helper()
				f.writeArguments(t, leadStart, fmt.Sprintf("assigned-%d-args", n), map[string]any{"task_id": ids[fmt.Sprintf("1.%d", n)], "worker_id": worker})
				f.succeeded(t, leadStart, fmt.Sprintf("assigned-%d", n))
			}
			stop := func(name string) {
				t.Helper()
				f.writeArguments(t, leadStart, name+"-args", map[string]any{"worker_id": worker})
				f.succeeded(t, leadStart, name)
			}
			finished(1)
			f.idle(t, worker)
			assigned(2)
			finished(2)
			if test.name != "Crashed" {
				f.idle(t, worker)
			}
			// The prompts of the builder that ask for a report, each with the work that it names.
			asks := [][]string{{lexer, parser}, {printer}}
			switch test.name {
			case "AfterTheRequest":
				stop("stopped-1")
				f.waitMarker(t, workerStart, "asked")
				assigned(3)
				finished(3)
				f.idle(t, worker)
				stop("stopped-2")
			case "OffAndOn":
				record(false)
				record(true)
				assigned(3)
				finished(3)
				f.idle(t, worker)
				stop("stopped-2")
				asks = asks[1:]
			case "Stopped":
				if _, err := f.agents.StopAgent(t.Context(), s1RepoKeyed(&webv1.StopAgentRequest{AgentId: worker})); err != nil {
					t.Fatal(err)
				}
				asks = nil
			default:
				asks = nil
			}
			f.log.wait(t, sprintSixWait, "the builder to end", worker, func(agent *webv1.Agent) bool { return agent.GetState() == test.state })
			var named [][]string
			for _, prompt := range sprintSixCalls(f.journal(t, workerStart), "session/prompt") {
				if text := prompt.text(t); strings.Contains(text, "submit_session_report") && strings.Contains(text, "about to close") {
					names := []string{}
					for _, name := range []string{lexer, parser, printer} {
						if strings.Contains(text, "- "+name) {
							names = append(names, name)
						}
					}
					named = append(named, names)
				}
			}
			if fmt.Sprint(named) != fmt.Sprint(asks) {
				t.Fatalf("The requests name %q, want %q.", named, asks)
			}
			var filed [][]string
			var unfiled []*webv1.UnfiledSessionReport
			waitFor(t, 10*time.Second, "the records of the assignments", func() bool {
				reply, err := f.settings.ListSessionReports(t.Context(), connect.NewRequest(&webv1.ListSessionReportsRequest{}))
				if err != nil {
					t.Fatal(err)
				}
				filed, unfiled = nil, reply.Msg.GetUnfiled()
				for _, r := range reply.Msg.GetReports() {
					if r.GetAgentSubmitted() {
						filed = append(filed, r.GetAssignments())
					}
				}
				return test.unfiled == nil || len(unfiled) > 0
			})
			if fmt.Sprint(filed) != fmt.Sprint(test.reports) {
				t.Fatalf("The saved reports cover %q, want %q.", filed, test.reports)
			}
			if test.unfiled == nil && len(unfiled) != 0 || test.unfiled != nil && (len(unfiled) != 1 || !slices.Equal(unfiled[0].GetAssignments(), test.unfiled)) {
				t.Fatalf("The missing reports are %v, want one for %q.", unfiled, test.unfiled)
			}
		})
	}
}

// A request that Studio cancels while its message is still unwritten never reaches the program. The
// agent that was closing stops, and the one that stays open goes on without the message.
func TestCancelledRequestIsNotWritten(t *testing.T) {
	t.Parallel()
	for _, closing := range []bool{false, true} {
		t.Run(fmt.Sprintf("closing %t", closing), func(t *testing.T) {
			t.Parallel()
			const goal = "cancelled report goal"
			f := newSprintNineFixture(t, lifecycleOptions{process: true, firstHolds: []string{lifecyclePromptWrite},
				server: func(o *servertest.Options) { o.Limits.AgentSweep = restDSweep }})
			settings := lgtmv1connect.NewSettingsServiceClient(f.server.HTTPClient, f.server.URL)
			record := func(enabled bool) {
				t.Helper()
				if _, err := settings.ConfigureSessionReports(t.Context(), s1RepoKeyed(&webv1.ConfigureSessionReportsRequest{Enabled: enabled})); err != nil {
					t.Fatal(err)
				}
			}
			record(true)
			f.plan9 = func(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
				c := f.base(id, start)
				c.Turns = [][]sprintNineAction{{nineText("done")}, {nineText("never")}}
				if closing && openingGoal(start) == goal {
					c.Turns = [][]sprintNineAction{{nineCall(sprintSevenCall{Tool: "start_worker", Result: "started", Arguments: sprintSevenStartArguments("builder", sprintSevenTask, map[string]any{"in_lead_checkout": true})}), nineCall(sprintSevenCall{Tool: "stop_worker", Result: "stopped", ArgumentsFile: "stop-args"}), nineText("waiting")}}
				}
				return c
			}
			agent, start, project := f.createLead(t, goal)
			held := 1
			next := func() {
				t.Helper()
				f.proc.waitHeld(t, lifecyclePromptWrite, held)
				f.proc.release(t, lifecyclePromptWrite, held)
				held++
			}
			next()
			lead := start
			if closing {
				agent = f.workerWithTask(t, agent, sprintSevenTask).GetId()
				start, _ = f.startAgentOf(t, agent)
				next()
			}
			f.log.wait(t, sprintSixWait, "the agent to be idle", agent, sprintFiveIdle)
			if closing {
				f.writeArguments(t, lead, "stop-args", map[string]any{"worker_id": agent})
			} else {
				execute(t, f.db, "UPDATE project_stages SET phase_id='done', phase_entered_at=clock_timestamp() WHERE project_id=$1", project)
			}
			if call := f.proc.waitHeld(t, lifecyclePromptWrite, held); call.Agent != agent {
				t.Fatal("Studio did not ask the agent.")
			}
			record(false)
			waitFor(t, sprintSixWait, "the runner to know of the cancellation", func() bool {
				if closing {
					return len(f.proc.calls(t, lifecycleBeforeRelease)) > 0
				}
				return scalar[bool](t, f.db, "SELECT EXISTS (SELECT 1 FROM link_commands WHERE action='cancel_turn' AND outcome IS NOT NULL)")
			})
			f.proc.release(t, lifecyclePromptWrite, held)
			state := webv1.AgentState_AGENT_STATE_IDLE
			if closing {
				state = webv1.AgentState_AGENT_STATE_STOPPED
			}
			f.log.wait(t, sprintSixWait, "the end of the request", agent, func(a *webv1.Agent) bool { return a.GetState() == state && a.ActiveTurn == nil })
			if n := len(sprintSixCalls(f.journal(t, start), "session/prompt")); n != 1 {
				t.Fatalf("The program received %d messages, want only its work.", n)
			}
		})
	}
}
