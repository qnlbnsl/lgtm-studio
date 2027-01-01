package app

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

// Preview changes keep the import's lower budget and a machine can share
// its default without allowing a higher level on one project.
func TestImportResourceSelection(t *testing.T) {
	t.Parallel()
	const now, later = webv1.ImportExtraChoice_TIMING_NOW, webv1.ImportExtraChoice_TIMING_AS_YOU_GO
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.mapped()
		i.products()
		i.resourceUsage = "high"
		if _, err := i.finishExtras(now, false); connect.CodeOf(err) == connect.CodeUnknown || err == nil {
			t.Fatalf("accepted high above balanced: %v", err)
		}
		i.resourceUsage = "low"
		if got := i.extras(now, false).ResourceUsage; got != "low" {
			t.Fatal(got)
		}
		i.ask(&linkv1.AskOwnerRequest{Question: "May Studio start the site?", ImportChoice: "environment"}, skipPreviews)
		i.resourceUsage = ""
		i.extras(later, true)
		read := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadImportExtras{ReadImportExtras: &linkv1.ReadImportExtrasRequest{}}}).GetReadImportExtras()
		if read.GetExtras().GetResourceUsage() != "low" {
			t.Fatalf("Lost import budget: %v", read)
		}
	})
}

// pages gives a machine a measured admission window and three ready tasks.
func (i *wholeImport) pages(window uint32, more ...*linkv1.StatementSpec) (team *linkv1.Command, tasks []*linkv1.TaskRef) {
	i.t.Helper()
	i.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: window * 2, AgentLimit: 798}}})
	i.write("UPDATE link_connections SET resource_window=$2,load_at=clock_timestamp(),cpu_percent=1,memory_percent=1 WHERE machine_id=$1", i.machine.ID, window)
	i.write("UPDATE machines SET runs_agents=true,runs_previews=true WHERE id=$1", i.machine.ID)
	i.mapped()
	i.define(preparePreviews)
	i.approved(append([]*linkv1.StatementSpec{i.delivers("The guide describes the repository."), {Text: "The drawing shows the pages of the site.\n- [design-edit:design/import-interface.fig] The drawing holds each page.",
		Scope: &linkv1.StatementScope{Cells: []*linkv1.StatementCell{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE}}}}}, more...)...)
	i.guided()
	var sprint string
	i.read("SELECT id FROM sprints WHERE project_id=$1 AND number=2", []any{i.project}, &sprint)
	team = i.worker(&linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_TEAM_LEAD, SprintId: &sprint, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Task: "Import the interface."}, proto.String("/work/team"))
	call := func(request *linkv1.CallToolRequest) *linkv1.CallToolResponse {
		i.t.Helper()
		reply := i.tool(team, request)
		if refusal := reply.GetRefusal(); refusal != nil {
			i.t.Fatalf("%T was refused: %s", request.Tool, refusal.Sentence)
		}
		return reply
	}
	move := func(phase, output string) {
		i.t.Helper()
		call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_MoveSprint{MoveSprint: &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: phase, Output: output}}})
	}
	move("decompose", "The site has three pages.\nScreens: page-00, page-01, page-02\nScreen path: * = web")
	var specs []*linkv1.TaskSpec
	for n := range 3 {
		specs = append(specs, &linkv1.TaskSpec{Title: "Capture " + siteRoute(n), Brief: "Capture the page.", DoneWhen: "The drawing holds the page.", Kind: linkv1.TaskKind_TASK_KIND_BUILD,
			Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "It is one page."})
	}
	tasks = call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_AddTasks{AddTasks: &linkv1.AddTasksRequest{SprintId: sprint, Tasks: specs}}}).GetAddTasks().GetTasks()
	move("execute", "Each page is one task.")
	return team, tasks
}

func buildTask(task *linkv1.TaskRef) *linkv1.CallToolRequest {
	return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_StartWorker{StartWorker: &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, TaskId: &task.TaskId}}}
}

// begin asks for an agent. The command is nil and the text is the reason when the start waits.
func (i *wholeImport) begin(team *linkv1.Command, request *linkv1.CallToolRequest) (*linkv1.Command, string) {
	i.t.Helper()
	reply := i.tool(team, request)
	started := reply.GetStartWorker()
	if started.GetQueuedStartId() != "" {
		return nil, started.QueuedReason
	}
	if started.GetWorkerId() == "" {
		i.t.Fatalf("The start gave %v.", reply)
	}
	command := i.arrives()
	if command.GetStartAgent().AgentId != started.WorkerId {
		i.t.Fatal("Another agent started.")
	}
	return command, ""
}

// arrives waits for the next start and reports it as running. An agent that the server ends meanwhile ends.
func (i *wholeImport) arrives() *linkv1.Command {
	i.t.Helper()
	start := i.next(func(c *linkv1.Command) bool {
		if stop := c.GetStopAgent(); stop != nil {
			i.event(&linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{AgentId: stop.AgentId, StartId: stop.StartId, RunId: i.machine.RunID,
				WorktreeRemoved: true, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED}}})
		}
		return c.GetStartAgent() != nil
	})
	i.started(start, proto.String("/work/"+start.Id))
	return start
}

// submit finishes a task and ends the turn.
func (i *wholeImport) submit(start *linkv1.Command, task string) {
	i.t.Helper()
	head := strings.Repeat("b", 40)
	finish := &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The drawing holds the page.", HeadCommit: &head}
	if refusal := i.tool(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: finish}}).GetRefusal(); refusal != nil {
		i.t.Fatalf("The task was not finished: %s", refusal.Sentence)
	}
	i.quiet(start)
}

// quiet ends the turn of an agent, and the turns that waiting messages open after it.
func (i *wholeImport) quiet(start *linkv1.Command) {
	i.t.Helper()
	for i.rest(start) {
	}
}

// The shared resource budget still limits active work. A submission
// releases its slot without scheduling a separate reviewer per builder.
func TestImportKeepsOnlyActiveBuilderSlots(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(1)
		first, _ := i.begin(team, buildTask(tasks[0]))
		if second, reason := i.begin(team, buildTask(tasks[1])); second != nil || !strings.Contains(reason, "resource budget") {
			t.Fatal("second builder exceeded the budget", reason)
		}
		i.submit(first, tasks[0].TaskId)
		second := i.arrives()
		i.submit(second, tasks[1].TaskId)
		var done, reviews int
		i.read("SELECT count(*) FILTER (WHERE state='done'),count(*) FILTER (WHERE subject_task_id IS NOT NULL) FROM tasks WHERE project_id=$1", []any{i.project}, &done, &reviews)
		if done != 2 || reviews != 0 {
			t.Fatal("submission scheduled a task reviewer", done, reviews)
		}
	})
}

func TestImportKeepsLastSlotForUsefulWork(t *testing.T) {
	t.Parallel()
	wholeServersWith(t, Limits{AgentSweep: time.Second}, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(4)
		i.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 8, AgentLimit: 4}}})
		first, reason := i.begin(team, buildTask(tasks[0]))
		if first == nil {
			t.Fatal(reason)
		}
		second, reason := i.begin(team, buildTask(tasks[1]))
		if second == nil {
			t.Fatal("last slot withheld for a task review", reason)
		}
		i.submit(first, tasks[0].TaskId)
		i.submit(second, tasks[1].TaskId)
	})
}

// A builder that hands its task back stays idle on the machine without work. No review follows, so the
// builder that continues the task can take the last place.
func TestImportGivesTheLastPlaceAfterAHandoff(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(4)
		i.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 8, AgentLimit: 4}}})
		first, reason := i.begin(team, buildTask(tasks[0]))
		if first == nil {
			t.Fatalf("The first builder waits: %s", reason)
		}
		if refusal := i.tool(first, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: &linkv1.FinishTaskRequest{
			TaskId: tasks[0].TaskId, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "The page needs another builder."}}}).GetRefusal(); refusal != nil {
			t.Fatalf("The handoff was refused: %s", refusal.Sentence)
		}
		i.quiet(first)
		if next, reason := i.begin(team, buildTask(tasks[0])); next == nil {
			t.Fatalf("The next builder waits for a review that never comes: %s", reason)
		}
	})
}

// The machine has room for two more workers. The Import
// lead and the team lead work without a place. Of three builders that start at the same moment the third
// one waits, and it starts when another one has submitted its task. The team lead hears about it.
func TestImportStartsWithinResourceWindow(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(2)
		replies := make([]*linkv1.CallToolResponse, len(tasks))
		var all sync.WaitGroup
		for n, task := range tasks {
			all.Go(func() { replies[n] = i.tool(team, buildTask(task)) })
		}
		all.Wait()
		var ids []string
		var queued string
		held := map[string]*linkv1.TaskRef{}
		for n, reply := range replies {
			started := reply.GetStartWorker()
			if started.GetState() != "waiting" {
				t.Errorf("The runner has yet to acknowledge the worker. Got state %q.", started.GetState())
			}
			if id := started.GetWorkerId(); id != "" {
				ids = append(ids, id)
				held[id] = tasks[n]
			} else if queued = started.GetQueuedStartId(); queued == "" {
				t.Fatalf("The start of a builder gave %v.", reply)
			}
		}
		var state, reason string
		waiting := func() bool {
			t.Helper()
			i.read("SELECT state,reason FROM workflow_queued_starts WHERE id=$1", []any{queued}, &state, &reason)
			return state == "waiting" && strings.Contains(reason, "resource budget")
		}
		if len(ids) != 2 || !waiting() {
			t.Fatalf("%d builders started, and the other start is %q: %s", len(ids), state, reason)
		}
		var builders []*linkv1.Command
		for range ids {
			builder := i.next(func(c *linkv1.Command) bool { return slices.Contains(ids, c.GetStartAgent().GetAgentId()) })
			i.started(builder, proto.String("/work/"+builder.Id))
			builders = append(builders, builder)
		}
		// The queue looks every three seconds. It finds no place while both work.
		time.Sleep(4 * time.Second)
		if !waiting() {
			t.Fatalf("The third start is %q while two builders work: %s", state, reason)
		}
		i.submit(builders[0], held[builders[0].GetStartAgent().AgentId].TaskId)
		third := i.start()
		if slices.Contains(ids, third.GetStartAgent().AgentId) {
			t.Fatal("A running builder started again.")
		}
		var premature int
		i.read("SELECT count(*) FROM posts WHERE event_key=$1", []any{"worker-started/" + third.Id}, &premature)
		if premature != 0 {
			t.Fatal("The lead heard about the start before the runner acknowledged it.")
		}
		i.started(third, proto.String("/work/"+third.Id))
		// An acknowledgement replay after reconnect is the same launch.
		start := third.GetStartAgent()
		i.event(&linkv1.Event{Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{AgentId: start.AgentId, StartId: third.Id, RunId: i.machine.RunID, SessionId: "session-" + start.AgentId}}})
		i.read("SELECT state,reason FROM workflow_queued_starts WHERE id=$1", []any{queued}, &state, &reason)
		if state != "started" {
			t.Fatalf("The waiting start is %q: %s", state, reason)
		}
		for deadline := time.Now().Add(testtime.Wait(t, 20*time.Second)); ; time.Sleep(50 * time.Millisecond) {
			i.rest(team)
			var heard int
			i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND text LIKE '%started.%' AND text LIKE $2 AND text LIKE $3", []any{team.GetStartAgent().AgentId, "%" + queued + "%", "%" + start.AgentId + "%"}, &heard)
			if heard > 1 {
				t.Fatal("The lead got a duplicate wake.")
			}
			if heard == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("The team lead never heard about the start.")
			}
		}
	})
}

// Two builders of one team capture two pages at the same time, and the shared drawing keeps both. A builder
// captures only the pages that its own team declared. The checks and the links stay with the team lead.
func TestImportBuildersCaptureSideBySide(t *testing.T) {
	picture := sitePicture(t)
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		site := &importSite{picture: picture}
		i.checkouts.site = site
		team, tasks := i.pages(2)
		preview := i.site(team, 4311)
		declare := func(start *linkv1.Command, n int) string {
			t.Helper()
			reply := i.tool(start, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordUiInventory{RecordUiInventory: &linkv1.RecordUiInventoryRequest{Cell: "web",
				Screens: []*linkv1.UiScreen{{Route: siteRoute(n), SourcePath: "web/routes.ts", States: []string{"Default"}, ScreenIds: []string{fmt.Sprintf("page-%02d", n)}}}}}})
			for _, item := range reply.GetRecordUiInventory().GetItems() {
				if item.Route == siteRoute(n) {
					return item.Key
				}
			}
			t.Fatalf("The page %d was not declared: %v", n, reply)
			return ""
		}
		capture := func(key string, n int) *linkv1.CallToolRequest {
			return &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CaptureUiPage{CaptureUiPage: &linkv1.CaptureUiPageRequest{
				Key: key, PreviewId: preview, Script: &linkv1.UiPageScript{Route: siteRoute(n)}}}}
		}
		keys := []string{declare(team, 0), declare(team, 1)}
		var part string
		reply := i.tool(team, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_RecordUiInventory{RecordUiInventory: &linkv1.RecordUiInventoryRequest{Cell: "web",
			Components: []*linkv1.UiComponent{{SourcePath: "web/routes.ts", Name: "Button", States: []string{"Default"}}}}}})
		for _, item := range reply.GetRecordUiInventory().GetItems() {
			if item.Name == "Button" {
				part = item.Key
			}
		}
		if part == "" {
			t.Fatalf("The component was not declared: %v", reply)
		}
		foreign := declare(i.lead, 2)
		var builders []*linkv1.Command
		for _, task := range tasks[:2] {
			id := i.tool(team, buildTask(task)).GetStartWorker().GetWorkerId()
			builder := i.next(func(c *linkv1.Command) bool { return id != "" && c.GetStartAgent().GetAgentId() == id })
			i.started(builder, proto.String("/work/"+builder.Id))
			builders = append(builders, builder)
		}
		master := capture(part, 0)
		master.GetCaptureUiPage().Script.Selector = "button"
		for name, call := range map[string]*linkv1.CallToolRequest{
			"captures the page of another team": capture(foreign, 2),
			"captures a component":              master,
			"checks a page":                     {Tool: &linkv1.CallToolRequest_CheckUiItem{CheckUiItem: &linkv1.CheckUiItemRequest{Key: keys[0], PreviewId: preview}}},
			"declares a page": {Tool: &linkv1.CallToolRequest_RecordUiInventory{RecordUiInventory: &linkv1.RecordUiInventoryRequest{Cell: "web",
				Screens: []*linkv1.UiScreen{{Route: siteRoute(2), SourcePath: "web/routes.ts", States: []string{"Default"}}}}}},
		} {
			if reply := i.tool(builders[0], call); reply.GetRefusal() == nil {
				t.Fatalf("A builder %s: %v", name, reply)
			}
		}

		// Each capture ends only after the other one has begun.
		met, alone := make(chan struct{}), errors.New("one capture waited for the end of the other one")
		var failed sync.Map
		site.meet = func() {
			select {
			case met <- struct{}{}:
			case <-met:
			case <-time.After(testtime.Wait(t, 15*time.Second)):
				failed.Store("alone", alone)
			}
		}
		replies := make([]*linkv1.CallToolResponse, 2)
		var all sync.WaitGroup
		for n, builder := range builders {
			all.Go(func() { replies[n] = i.tool(builder, capture(keys[n], n)) })
		}
		all.Wait()
		site.meet = nil
		if _, serial := failed.Load("alone"); serial {
			t.Fatal(alone)
		}
		for n, reply := range replies {
			if refusal := reply.GetRefusal(); refusal != nil {
				t.Fatalf("The capture of page %d was refused: %s", n, refusal.Sentence)
			}
			if count := bytes.Count(site.saved(), []byte(siteRoute(n)+"\n")); count != 1 {
				t.Fatalf("The drawing holds page %d %d times.", n, count)
			}
		}
		for _, key := range keys {
			reply := i.tool(team, &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_CheckUiItem{CheckUiItem: &linkv1.CheckUiItemRequest{Key: key, PreviewId: preview}}})
			if result := reply.GetCheckUiItem(); !result.GetPlacementOk() || !result.GetVisualOk() {
				t.Fatalf("The team lead cannot check the page: %v", reply)
			}
		}

		// The first page belongs to the task of the first builder. Another builder cannot replace it, and the
		// next holder of the task can.
		before := string(site.saved())
		if refusal := i.tool(builders[1], capture(keys[0], 0)).GetRefusal(); refusal == nil || !strings.Contains(refusal.Sentence, "Another open task") || string(site.saved()) != before {
			t.Fatalf("A builder replaced the page of another task: %v", refusal)
		}
		if refusal := i.tool(team, capture(keys[0], 0)).GetRefusal(); refusal != nil {
			t.Fatalf("The team lead cannot capture the page: %s", refusal.Sentence)
		}
		if refusal := i.tool(builders[1], capture(keys[0], 0)).GetRefusal(); refusal == nil {
			t.Fatal("A capture of the team lead gave the page to another task.")
		}
		if refusal := i.tool(builders[0], &linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_FinishTask{FinishTask: &linkv1.FinishTaskRequest{
			TaskId: tasks[0].TaskId, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "The page needs its dialog."}}}).GetRefusal(); refusal != nil {
			t.Fatalf("The builder cannot release its task: %s", refusal.Sentence)
		}
		i.rest(builders[0])
		next, reason := i.begin(team, buildTask(tasks[0]))
		if next == nil {
			t.Fatalf("The released task waits: %s", reason)
		}
		if refusal := i.tool(next, capture(keys[0], 0)).GetRefusal(); refusal != nil {
			t.Fatalf("The next holder cannot capture the page: %s", refusal.Sentence)
		}

		// The owner ends the import while the browser works, so the capture is not saved.
		before = string(site.saved())
		site.meet = func() {
			shown, err := i.work.EndImport(i.t.Context(), projectRequest(&webv1.EndImportRequest{ProjectId: i.project}, i.key()))
			if err == nil {
				_, err = i.work.EndImport(i.t.Context(), projectRequest(&webv1.EndImportRequest{ProjectId: i.project, Confirmation: shown.Msg.Confirmation}, i.key()))
			}
			if err != nil {
				failed.Store("end", err)
			}
		}
		refusal := i.tool(next, capture(keys[0], 0)).GetRefusal()
		site.meet = nil
		if err, broken := failed.Load("end"); broken {
			t.Fatal(err)
		}
		if refusal == nil || !strings.Contains(refusal.Sentence, "The owner must approve the work") || string(site.saved()) != before {
			t.Fatalf("The ended import saved a capture: %v", refusal)
		}
	})
}

// A start that reaches the machine can fail before it ever opens a turn.
// Replaying that report must neither lose nor repeat the one wake for the lead.
func TestImportWaitsForWorkerRuntime(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		i.checkouts.site = &importSite{}
		team, tasks := i.pages(1)
		lead := team.GetStartAgent().AgentId
		first := i.tool(team, buildTask(tasks[0])).GetStartWorker()
		if first.GetWorkerId() == "" {
			t.Fatalf("Missing first worker: %v", first)
		}
		command := i.start()
		second := i.tool(team, buildTask(tasks[1])).GetStartWorker()
		if second.GetQueuedStartId() == "" {
			t.Fatalf("Missing queued start: %v", second)
		}
		cancelled := i.tool(team, buildTask(tasks[2])).GetStartWorker().GetQueuedStartId()
		if cancelled == "" {
			t.Fatal("Third builder did not queue.")
		}
		workflows := lgtmv1connect.NewWorkflowServiceClient(w.http, w.cfg.PublicURL)
		key := i.key()
		for range 2 {
			_, err := workflows.CancelQueuedStart(t.Context(), projectRequest(&webv1.CancelQueuedStartRequest{Id: cancelled}, key))
			sqliteCheck(t, err)
		}
		var notices int
		i.read("SELECT (SELECT count(*) FROM thread_items WHERE agent_id=$1 AND text LIKE $2)+(SELECT count(*) FROM agent_waiting_notices WHERE lead_id=$1 AND text LIKE $2)", []any{lead, "%" + cancelled + "%"}, &notices)
		if notices != 1 {
			t.Errorf("The owner cancellation sent %d notices.", notices)
		}
		i.started(command, proto.String("/work/"+command.Id))
		i.read("SELECT count(*) FROM agent_worker_starts WHERE agent_id=$1", []any{first.GetWorkerId()}, &notices)
		if notices != 0 {
			t.Error("The acknowledged worker can still send a failed-start notice.")
		}
		i.submit(command, tasks[0].TaskId)
		next := i.start()
		worker := next.GetStartAgent().AgentId
		i.quiet(team)
		for range 2 {
			i.event(&linkv1.Event{Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
				AgentId: worker, StartId: next.Id, RunId: i.machine.RunID, Reason: linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_MISSING,
			}}})
		}
		i.done(next)
		i.read("SELECT count(*) FROM agent_worker_starts WHERE agent_id=$1", []any{worker}, &notices)
		if notices != 0 {
			t.Error("The failed worker can send another notice.")
		}
		var count int
		i.read("SELECT count(*) FROM posts WHERE event_key=$1 AND text LIKE '%failed%' AND text LIKE '%folder is missing%' AND text LIKE $2 AND text LIKE $3",
			[]any{"worker-failed/" + next.Id, "%" + second.GetQueuedStartId() + "%", "%" + worker + "%"}, &count)
		if count != 1 {
			t.Fatalf("Expected one failure with the waiting start, worker and reason. Got %d.", count)
		}
		i.read("SELECT count(*) FROM posts WHERE event_key=$1", []any{"worker-started/" + next.Id}, &count)
		if count != 0 {
			t.Fatal("A failed start reported success.")
		}
		for deadline := time.Now().Add(testtime.Wait(t, 15*time.Second)); ; time.Sleep(50 * time.Millisecond) {
			i.rest(team)
			i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND text LIKE '%folder is missing%' AND text LIKE $2", []any{lead, "%" + worker + "%"}, &count)
			if count == 1 {
				break
			}
			if count > 1 || time.Now().After(deadline) {
				t.Fatalf("Expected one failure wake, received %d.", count)
			}
		}
	})
}

// working counts active import workers against the resource budget.
func (i *wholeImport) working() (count int) {
	i.t.Helper()
	i.read("SELECT count(*) FROM agents WHERE project_id=$1 AND role IN ('builder','reviewer') AND state IN ('starting','working')", []any{i.project}, &count)
	return count
}
