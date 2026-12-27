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
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

// The number of agents goes up to the limit of the machine. Without a number the import takes four, or as
// many as the machine runs. The lead reads the number, and a later decision about the previews keeps it.
func TestImportSavesItsNumberOfAgents(t *testing.T) {
	t.Parallel()
	const now, later = webv1.ImportExtraChoice_TIMING_NOW, webv1.ImportExtraChoice_TIMING_AS_YOU_GO
	for _, c := range []struct{ limit, chosen, saved uint32 }{{limit: 3, saved: 3}, {limit: 0, saved: 1}, {limit: 798, saved: 4}, {limit: 6, chosen: 6, saved: 6}, {limit: 0, chosen: 1, saved: 1}} {
		t.Run(fmt.Sprintf("%d of %d", c.chosen, c.limit), func(t *testing.T) {
			t.Parallel()
			wholeServers(t, func(t *testing.T, w wholeServer) {
				i := startWholeImport(t, w)
				i.mapped()
				i.products()
				i.event(&linkv1.Event{Report: &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "Fixture", Cores: 8, AgentLimit: c.limit}}})
				i.agents = max(c.limit, 1) + 1
				if _, err := i.finishExtras(now, false); connect.CodeOf(err) == connect.CodeUnknown || err == nil {
					t.Fatalf("A machine with room for %d agents took %d: %v", c.limit, i.agents, err)
				}
				i.agents = c.chosen
				if saved := i.extras(now, false); saved.Agents != c.saved {
					t.Fatalf("The import saved %d agents, want %d.", saved.Agents, c.saved)
				}
				i.agents = 0
				i.extras(now, false)
				i.ask(&linkv1.AskOwnerRequest{Question: "May Studio start the site?", ImportChoice: "environment"}, skipPreviews)
				i.agents = 2
				i.extras(later, true)
				read := i.call(&linkv1.CallToolRequest{Tool: &linkv1.CallToolRequest_ReadImportExtras{ReadImportExtras: &linkv1.ReadImportExtrasRequest{}}}).GetReadImportExtras()
				if read.GetExtras().GetAgents() != c.saved {
					t.Fatalf("The lead reads %v.", read)
				}
			})
		})
	}
}

// pages starts an import with two agents and an interface team, whose three pages are three build tasks.
func (i *wholeImport) pages() (team *linkv1.Command, tasks []*linkv1.TaskRef) {
	i.t.Helper()
	i.agents = 2
	i.write("UPDATE machines SET runs_agents=true,runs_previews=true WHERE id=$1", i.machine.ID)
	i.mapped()
	i.define(preparePreviews)
	i.approved(i.delivers("The guide describes the repository."), &linkv1.StatementSpec{Text: "The drawing shows the pages of the site.\n- [design-edit:design/import-interface.fig] The drawing holds each page.",
		Scope: &linkv1.StatementScope{Cells: []*linkv1.StatementCell{{Component: "web", Part: webv1.ImportPart_IMPORT_PART_INTERFACE}}}})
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

// The owner lets two agents of the import work side by side on a machine with much more room. The Import
// lead and the team lead work without a place. Of three builders that start at the same moment the third
// one waits, and it starts when another one has ended its turn. The team lead hears about it.
func TestImportStartsAsManyAgentsAsChosen(t *testing.T) {
	t.Parallel()
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		team, tasks := i.pages()
		replies := make([]*linkv1.CallToolResponse, len(tasks))
		var all sync.WaitGroup
		for n, task := range tasks {
			all.Go(func() { replies[n] = i.tool(team, buildTask(task)) })
		}
		all.Wait()
		var ids []string
		var queued string
		for _, reply := range replies {
			started := reply.GetStartWorker()
			if id := started.GetWorkerId(); id != "" {
				ids = append(ids, id)
			} else if queued = started.GetQueuedStartId(); queued == "" {
				t.Fatalf("The start of a builder gave %v.", reply)
			}
		}
		var state, reason string
		waiting := func() bool {
			t.Helper()
			i.read("SELECT state,reason FROM workflow_queued_starts WHERE id=$1", []any{queued}, &state, &reason)
			return state == "waiting" && strings.Contains(reason, "side by side as the owner chose")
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
		if !i.rest(builders[0]) {
			t.Fatal("The first builder had no turn to end.")
		}
		third := i.start()
		if slices.Contains(ids, third.GetStartAgent().AgentId) {
			t.Fatal("A running builder started again.")
		}
		i.started(third, proto.String("/work/"+third.Id))
		i.read("SELECT state,reason FROM workflow_queued_starts WHERE id=$1", []any{queued}, &state, &reason)
		if state != "started" {
			t.Fatalf("The waiting start is %q: %s", state, reason)
		}
		for deadline := time.Now().Add(testtime.Wait(t, 20*time.Second)); ; time.Sleep(50 * time.Millisecond) {
			i.rest(team)
			var heard int
			i.read("SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND text LIKE '%The start that waited began.%'", []any{team.GetStartAgent().AgentId}, &heard)
			if heard > 0 {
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
	picture := standInTools(t)
	wholeServers(t, func(t *testing.T, w wholeServer) {
		i := startWholeImport(t, w)
		site := &importSite{picture: picture}
		i.checkouts.site = site
		team, tasks := i.pages()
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
		foreign := declare(i.lead, 2)
		var builders []*linkv1.Command
		for _, task := range tasks[:2] {
			id := i.tool(team, buildTask(task)).GetStartWorker().GetWorkerId()
			builder := i.next(func(c *linkv1.Command) bool { return id != "" && c.GetStartAgent().GetAgentId() == id })
			i.started(builder, proto.String("/work/"+builder.Id))
			builders = append(builders, builder)
		}
		for name, call := range map[string]*linkv1.CallToolRequest{
			"captures the page of another team": capture(foreign, 2),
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
	})
}
