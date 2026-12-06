package linktest

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// The paired checks of sprint A of stage 1, part 3: tasks and the board. They run the real server
// and the real client against a real PostgreSQL, with the stand-in for the harness and a real Git,
// as the checks of sprint 7 do. A stand-in lead and its stand-in workers call the tools of the
// board through the real tool process that the client gives each session.
//
// The checks choose these readings of the design:
//   - A new project starts in 1 Define, where plan_sprint is refused (sprint B). Each case first has
//     the owner agree the end result at revision 0, and only then releases the lead's planning.
//   - The arguments of a tool are the fields of its request in tools.proto, by their names in the
//     proto file, and an enumeration is its lowercase word, as s1-loop-A-C1 built them. A result
//     reaches the agent as JSON under the same names.
//   - The kind of a refusal is read from the reply that the relay forwarded, because the agent reads
//     only the server's sentence.

const (
	// partThreeAAgreed is the marker that releases a lead's first call of the board.
	partThreeAAgreed = "agreed"
	// partThreeAModel and partThreeAEffort are the choices of a worker whose seat a task records.
	partThreeAModel  = "fixture-model"
	partThreeAEffort = "high"
)

// partThreeALeadTools are the tools of a lead in sprint A: the five of sprint 7 and ten of the
// board.
var partThreeALeadTools = []string{
	"start_worker", "message_worker", "read_worker", "stop_worker", "list_workers",
	"plan_sprint", "update_sprint", "move_sprint", "add_tasks", "update_task", "assign_task",
	"list_tasks", "read_task", "post", "read_posts",
}

// partThreeAWorkerTools are the fourteen tools of a worker: the six of the board, the two of test runs
// (stage 2, part 11), ask_owner and request_personal_file (stage 2, part 9), record_mocks and
// reply_on_mockup of the mockups (sprint H of the rest of the website), and run_action and
// read_action_run of the actions (sprint F and the move), which every set lists.
var partThreeAWorkerTools = []string{"list_tasks", "read_task", "claim_task", "finish_task", "post", "read_posts",
	"run_tests", "read_test_run", "ask_owner", "request_personal_file", "record_mocks", "reply_on_mockup", "run_action",
	"read_action_run"}

// partThreeAFixture is the fixture of sprint 7 with a client of WorkService.
type partThreeAFixture struct {
	*sprintSevenFixture
	work lgtmv1connect.WorkServiceClient
}

func newPartThreeAFixture(t *testing.T) *partThreeAFixture {
	t.Helper()
	f := newSprintSevenFixture(t, lifecycleOptions{})
	return &partThreeAFixture{sprintSevenFixture: f,
		work: lgtmv1connect.NewWorkServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}
}

// partThreeAList is a call action of the stand-in that lists the tools of the server lgtm.
func partThreeAList(result string) sprintSevenAction {
	return sevenCall(sprintSevenCall{Tool: "tools/list", Result: result})
}

func partThreeANoScreenChanges() sprintSevenAction {
	return sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "no-screen-changes",
		Arguments: map[string]any{"screens_change": false}})
}

// partThreeAListRecord is what a listing of the stand-in found.
type partThreeAListRecord struct {
	Given  bool            `json:"given"`
	Status string          `json:"status"`
	Tools  []string        `json:"tools"`
	Error  json.RawMessage `json:"error"`
}

// listed waits for a listing of the stand-in of a start, and returns the listed names.
func (f *partThreeAFixture) listed(t *testing.T, startID, name string) []string {
	t.Helper()
	f.waitMarker(t, startID, name)
	record := readSprintSevenFile[partThreeAListRecord](t, f.marker(startID, name))
	if !record.Given || record.Status != "connected" {
		t.Fatal("The session was given no connected MCP server lgtm, so its tools could not be listed.")
	}
	if record.Error != nil {
		t.Fatalf("The listing of the server lgtm failed: %s", record.Error)
	}
	return record.Tools
}

// agree has the owner agree the project's end result at revision 0, which moves the project out of
// 1 Define, and then releases the lead's planning.
func (f *partThreeAFixture) agree(t *testing.T, projectID, leadStart string) {
	t.Helper()
	req := connect.NewRequest(&webv1.AgreeEndResultRequest{ProjectId: projectID, Revision: 0})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.work.AgreeEndResult(t.Context(), req); err != nil {
		t.Fatalf("The owner could not agree the new project's end result (%s).", connect.CodeOf(err))
	}
	f.release(t, leadStart, partThreeAAgreed)
}

// called waits for a call of the stand-in that reached the server lgtm, and returns its record.
func (f *partThreeAFixture) called(t *testing.T, startID, name string) sprintSevenRecord {
	t.Helper()
	record := f.record(t, startID, name)
	requireSprintSevenGiven(t, record)
	return record
}

// succeeded waits for a call that must succeed, and returns its result's fields.
func (f *partThreeAFixture) succeeded(t *testing.T, startID, name string) map[string]any {
	t.Helper()
	record := f.called(t, startID, name)
	if !record.succeeded() {
		t.Fatalf("The call %s did not succeed: %s %s", name, record.Result, record.Error)
	}
	var fields map[string]any
	if json.Unmarshal([]byte(record.text()), &fields) != nil {
		t.Fatalf("The result of the call %s is not a JSON object: %s", name, record.text())
	}
	return fields
}

// refused waits for a call that must be refused, and returns the kind of the server's refusal.
func (f *partThreeAFixture) refused(t *testing.T, startID, agentID, name string, match func(*linkv1.CallToolRequest) bool) linkv1.ToolRefusalKind {
	t.Helper()
	record := f.called(t, startID, name)
	if !record.refused() {
		t.Fatalf("The call %s was not refused: %s", name, record.Result)
	}
	kind := linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNSPECIFIED
	for _, call := range f.relay.sideCalls() {
		request, ok := call.request.(*linkv1.CallToolRequest)
		reply, answered := call.reply.(*linkv1.CallToolResponse)
		if call.method == "CallTool" && !call.failed && ok && answered && request.GetAgentId() == agentID && match(request) {
			kind = reply.GetRefusal().GetKind()
		}
	}
	return kind
}

// field walks the nested objects of a tool's result by their keys, and returns the value there.
func partThreeAField(fields map[string]any, path ...string) any {
	var value any = fields
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}
	return value
}

// partThreeAText returns a text field of a tool's result, or an empty text.
func partThreeAText(fields map[string]any, path ...string) string {
	text, _ := partThreeAField(fields, path...).(string)
	return text
}

// partThreeATaskIDs returns the identifiers of add_tasks's result by their labels.
func partThreeATaskIDs(t *testing.T, fields map[string]any) map[string]string {
	t.Helper()
	list, _ := fields["tasks"].([]any)
	ids := make(map[string]string, len(list))
	for _, entry := range list {
		ref, _ := entry.(map[string]any)
		label, _ := ref["label"].(string)
		id, _ := ref["task_id"].(string)
		if label == "" || id == "" {
			t.Fatalf("A task of add_tasks's result has no label or identifier: %v", entry)
		}
		ids[label] = id
	}
	return ids
}

// partThreeAStartOnTask are the arguments of start_worker for a builder on a task of the board,
// with the model and the effort that the task's history records. The task text is left out.
func partThreeAStartOnTask(taskID string) map[string]any {
	return map[string]any{"role": "builder", "harness": "claude", "task_id": taskID,
		"model_id": partThreeAModel, "effort_id": partThreeAEffort}
}

// partThreeATask is one task of add_tasks's arguments. A file list or a dependency list may be
// empty.
func partThreeATask(title, kind string, files []string, dependsOn ...string) map[string]any {
	task := map[string]any{"title": title, "brief": "Build the " + strings.ToLower(title) + ".", "kind": kind,
		"files": files, "done_when": "The " + strings.ToLower(title) + " checks pass.", "points": 3, "complexity": "medium"}
	if len(dependsOn) > 0 {
		task["depends_on"] = dependsOn
	}
	return task
}

// snapshot opens a watch of WorkService and returns its first message.
func partThreeASnapshot[T any](t *testing.T, what string, open func(context.Context) (*connect.ServerStreamForClient[T], error)) *T {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	watch, err := open(ctx)
	if err != nil {
		t.Fatalf("The watch of %s could not be opened (%s).", what, connect.CodeOf(err))
	}
	defer watch.Close()
	if !watch.Receive() {
		t.Fatalf("The watch of %s sent no snapshot (%v).", what, watch.Err())
	}
	return watch.Msg()
}

func (f *partThreeAFixture) sprints(t *testing.T, projectID string) []*webv1.Sprint {
	t.Helper()
	return partThreeASnapshot(t, "sprints", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchSprintsResponse], error) {
		return f.work.WatchSprints(ctx, connect.NewRequest(&webv1.WatchSprintsRequest{
			Scope: &webv1.WatchSprintsRequest_ProjectId{ProjectId: projectID}}))
	}).GetAll().GetSprints()
}

func (f *partThreeAFixture) tasks(t *testing.T, projectID string) []*webv1.Task {
	t.Helper()
	return partThreeASnapshot(t, "tasks", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchTasksResponse], error) {
		return f.work.WatchTasks(ctx, connect.NewRequest(&webv1.WatchTasksRequest{ProjectId: projectID}))
	}).GetAll().GetTasks()
}

func (f *partThreeAFixture) posts(t *testing.T, projectID string) []*webv1.Post {
	t.Helper()
	return partThreeASnapshot(t, "posts", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchPostsResponse], error) {
		return f.work.WatchPosts(ctx, connect.NewRequest(&webv1.WatchPostsRequest{ProjectId: projectID}))
	}).GetAll().GetPosts()
}

func (f *partThreeAFixture) channels(t *testing.T, projectID string) []*webv1.Channel {
	t.Helper()
	return partThreeASnapshot(t, "channels", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchChannelsResponse], error) {
		return f.work.WatchChannels(ctx, connect.NewRequest(&webv1.WatchChannelsRequest{ProjectId: projectID}))
	}).GetAll().GetChannels()
}

// task waits until the project's task of a label holds, and returns it.
func (f *partThreeAFixture) task(t *testing.T, projectID, label, what string, ready func(*webv1.Task) bool) *webv1.Task {
	t.Helper()
	var found *webv1.Task
	waitFor(t, sprintSixWait, what, func() bool {
		found = partThreeALabel(f.tasks(t, projectID), label)
		return found != nil && ready(found)
	})
	return found
}

// post waits until a post of the project holds, and returns it.
func (f *partThreeAFixture) post(t *testing.T, projectID, what string, ready func(*webv1.Post) bool) *webv1.Post {
	t.Helper()
	var found *webv1.Post
	waitFor(t, sprintSixWait, what, func() bool {
		posts := f.posts(t, projectID)
		if index := slices.IndexFunc(posts, ready); index >= 0 {
			found = posts[index]
		}
		return found != nil
	})
	return found
}

func partThreeALabel(tasks []*webv1.Task, label string) *webv1.Task {
	if index := slices.IndexFunc(tasks, func(task *webv1.Task) bool { return task.GetLabel() == label }); index >= 0 {
		return tasks[index]
	}
	return nil
}

// noticeWith waits until the lead's thread holds a notice whose origin is the agent and whose text
// holds every part, and returns it.
func (f *partThreeAFixture) noticeWith(t *testing.T, lead, origin, what string, parts ...string) *webv1.ThreadItem {
	t.Helper()
	match := func(item *webv1.ThreadItem) bool {
		if item.GetOrigin() != webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE || item.GetOriginAgentId() != origin {
			return false
		}
		for _, part := range parts {
			if !strings.Contains(item.GetText(), part) {
				return false
			}
		}
		return true
	}
	items := f.waitThread(t, lead, what, func(items []*webv1.ThreadItem) bool { return slices.ContainsFunc(items, match) })
	return items[slices.IndexFunc(items, match)]
}

// prompts returns the texts that reached a stand-in as a prompt or a steering message, in order.
func (f *partThreeAFixture) prompts(t *testing.T, startID string) []string {
	t.Helper()
	var texts []string
	for _, frame := range f.journal(t, startID) {
		if frame.Method == "session/prompt" || frame.Method == "_session/steering" {
			texts = append(texts, frame.text(t))
		}
	}
	return texts
}

// waitPrompt waits until a prompt or a steering message of a stand-in holds every part.
func (f *partThreeAFixture) waitPrompt(t *testing.T, startID, what string, parts ...string) {
	t.Helper()
	waitFor(t, sprintSixWait, what, func() bool {
		if _, err := os.Stat(f.marker(startID, "journal")); err != nil {
			return false
		}
		return slices.ContainsFunc(f.prompts(t, startID), func(text string) bool {
			for _, part := range parts {
				if !strings.Contains(text, part) {
					return false
				}
			}
			return true
		})
	})
}

// TestPartThreeAStandIn proves the stand-in's listing of a tool server's tools, so that a paired
// check that fails names the product and not the stand-in. It needs no database.
func TestPartThreeAStandIn(t *testing.T) {
	standIn := buildSprintSixStandIn(t, t.TempDir())
	config := sprintSevenControlConfig([]sprintSevenAction{partThreeAList("listed"), partThreeAList("absent")})
	config.Turns[0][1].Call.Server = "absent"
	d := startSprintSevenDriver(t, standIn, config, []string{"STAND_IN_SOURCE=secret"})
	d.openWithServers(t, standIn, "/", []string{"mcp__lgtm"})
	id := d.prompt("goal")
	d.startReportServers(t)
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The turn of the listings did not end.")
	}
	listed := readSprintSevenFile[partThreeAListRecord](t, d.marks+"listed")
	if !listed.Given || listed.Status != "connected" || listed.Error != nil || !slices.Equal(listed.Tools, []string{"echo"}) {
		t.Fatalf("The listing of the echo server found %v (%s), want the one tool echo.", listed.Tools, listed.Error)
	}
	absent := readSprintSevenFile[partThreeAListRecord](t, d.marks+"absent")
	if absent.Given || len(absent.Tools) != 0 {
		t.Fatal("The listing of a server that the session was not given found tools.")
	}
}
