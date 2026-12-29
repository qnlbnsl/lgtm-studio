package teams_test

import (
	"context"
	"fmt"
	"slices"

	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest/migrated"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
)

const (
	testMachine = "machine-1"
	testLead    = "0190a000-0000-7000-8000-000000000001"
	testStart   = "0190a000-0000-7000-8000-000000000002"
	testRun     = "0190a000-0000-7000-8000-000000000003"
	testWorker  = "0190a000-0000-7000-8000-000000000004"
)

// fakeWorkers stands in for the Agents part and counts what the tools asked of it.
type fakeWorkers struct {
	callerErr  error
	startErr   error
	starts     []agents.WorkerStart
	messageErr error
	delivered  agents.DeliveredMessage
	messages   []string
	worker     agents.Worker
	answer     string
	answerCut  bool
	stops      []string
	closing    bool
	workers    []agents.Worker
}

func (f *fakeWorkers) CheckCaller(context.Context, *store.Tx, string, string) error {
	return f.callerErr
}

func (f *fakeWorkers) StartWorker(_ context.Context, _ *store.Tx, _ string, request agents.WorkerStart) (agents.StartedWorker, error) {
	if f.startErr != nil {
		return agents.StartedWorker{}, f.startErr
	}
	f.starts = append(f.starts, request)
	return agents.StartedWorker{ID: testWorker, Name: "Builder 1"}, nil
}

func (f *fakeWorkers) DeliverAssignment(_ context.Context, _ *store.Tx, _, _, _, _, text string) (agents.DeliveredMessage, error) {
	if f.messageErr != nil {
		return agents.DeliveredMessage{}, f.messageErr
	}
	f.messages = append(f.messages, text)
	return f.delivered, nil
}

func (f *fakeWorkers) ReadWorker(_ context.Context, _ *store.Tx, _, _ string) (agents.Worker, error) {
	return f.worker, nil
}

func (f *fakeWorkers) LastAnswer(context.Context, *store.Tx, string, int) (string, bool, error) {
	return f.answer, f.answerCut, nil
}

func (f *fakeWorkers) StopWorker(_ context.Context, _ *store.Tx, _, _, workerID string) (bool, error) {
	f.stops = append(f.stops, workerID)
	return f.closing, nil
}

func (f *fakeWorkers) ListWorkers(context.Context, *store.Tx, string) ([]agents.Worker, error) {
	return f.workers, nil
}

func (f *fakeWorkers) PauseTeams(_ context.Context, _ *store.Tx, _, workerID string, resume bool) ([]string, error) {
	return []string{fmt.Sprintf("%s %t", workerID, resume)}, nil
}

type toolsFixture struct {
	db   *store.Store
	part *teams.Part
}

func newToolsFixture(t *testing.T, name string, workers teams.Workers) toolsFixture {
	t.Helper()
	db := migrated.NewStore(t, name, teams.Migrations(), workflow.Migrations())
	workflowtest.RoleTexts(t, db)
	return toolsFixture{db: db, part: teams.NewWithWorkers(workers)}
}

// call runs one tool call in a write, as Link does, and keeps the part's own error, which the
// store would otherwise replace.
func (f toolsFixture) call(t *testing.T, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	t.Helper()
	workflowtest.Caller(t, f.db, req.GetAgentId())
	for _, worker := range []string{req.GetReadWorker().GetWorkerId(), req.GetStopWorker().GetWorkerId(), req.GetRepairCheckout().GetWorkerId(), req.GetAssignTask().GetWorkerId()} {
		if worker != "" {
			workflowtest.Worker(t, f.db, worker)
		}
	}
	var reply *linkv1.CallToolResponse
	var callErr error
	err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		reply, callErr = f.part.CallTool(ctx, tx, testMachine, req)
		return callErr
	})
	if callErr != nil {
		return nil, callErr
	}
	if err != nil {
		t.Fatalf("The write of the call failed: %v", err)
	}
	return reply, nil
}

func toolCall(start, callID string, tool any) *linkv1.CallToolRequest {
	req := &linkv1.CallToolRequest{AgentId: testLead, StartId: start, RunId: testRun, CallId: callID}
	switch tool := tool.(type) {
	case *linkv1.StartWorkerRequest:
		req.Tool = &linkv1.CallToolRequest_StartWorker{StartWorker: tool}
	case *linkv1.MessageWorkerRequest:
		req.Tool = &linkv1.CallToolRequest_MessageWorker{MessageWorker: tool}
	case *linkv1.ReadWorkerRequest:
		req.Tool = &linkv1.CallToolRequest_ReadWorker{ReadWorker: tool}
	case *linkv1.StopWorkerRequest:
		req.Tool = &linkv1.CallToolRequest_StopWorker{StopWorker: tool}
	case *linkv1.PauseTeamRequest:
		req.Tool = &linkv1.CallToolRequest_PauseTeam{PauseTeam: tool}
	case *linkv1.ListWorkersRequest:
		req.Tool = &linkv1.CallToolRequest_ListWorkers{ListWorkers: tool}
	}
	return req
}

// A repeated call identifier returns the first reply and acts once. The same identifier with
// another request is refused with already_exists. A refusal is a reply and is kept as the receipt.
// A closed start gate is unavailable and keeps no receipt. A later start's call removes the
// receipts of the earlier start.
func TestToolReceipts(t *testing.T) {
	t.Parallel()
	workers := &fakeWorkers{}
	f := newToolsFixture(t, "teams_receipts", workers)
	builder := &linkv1.StartWorkerRequest{
		Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Build the parser.", Harness: "claude",
		ModelId: proto.String("model"), PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING.Enum(),
		Branch: proto.String("feature/parser"),
	}
	const firstCall = "0190a000-0000-7000-8000-0000000000a1"

	first, err := f.call(t, toolCall(testStart, firstCall, builder))
	if err != nil || first.GetStartWorker().GetWorkerId() != testWorker || first.GetStartWorker().GetName() != "Builder 1" {
		t.Fatalf("start_worker returned %v, %v; want the started worker.", first, err)
	}
	if len(workers.starts) != 1 {
		t.Fatalf("The Agents part was asked for %d workers, want one.", len(workers.starts))
	}
	got := workers.starts[0]
	if got.LeadID != testLead || got.Role != webv1.AgentRole_AGENT_ROLE_BUILDER || got.Task != builder.Task ||
		got.Harness != "claude" || got.GetModelID() != "model" || got.EffortID != nil ||
		got.PermissionLevel != webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING ||
		got.Branch == nil || *got.Branch != "feature/parser" {
		t.Fatalf("The Agents part received %+v, which is not the lead's request.", got)
	}

	repeated, err := f.call(t, toolCall(testStart, firstCall, proto.Clone(builder)))
	if err != nil || !proto.Equal(repeated, first) || len(workers.starts) != 1 {
		t.Fatalf("A repeated call returned %v, %v after %d starts; want the first reply and one start.", repeated, err, len(workers.starts))
	}
	changed := proto.Clone(builder).(*linkv1.StartWorkerRequest)
	changed.Task = "Another task."
	if _, err := f.call(t, toolCall(testStart, firstCall, changed)); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("The same call identifier with another request returned %v, want already_exists.", err)
	}

	workers.startErr = link.ErrAgentStartsNotReady
	const gateCall = "0190a000-0000-7000-8000-0000000000a2"
	if _, err := f.call(t, toolCall(testStart, gateCall, builder)); connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("A closed start gate returned %v, want unavailable.", err)
	}
	workers.startErr = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, Sentence: "The machine is full."}
	refused, err := f.call(t, toolCall(testStart, gateCall, builder))
	if err != nil || refused.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL ||
		refused.GetRefusal().GetSentence() != "The machine is full." {
		t.Fatalf("A refusal of the Agents part returned %v, %v; want the refusal as the reply.", refused, err)
	}
	workers.startErr = nil
	again, err := f.call(t, toolCall(testStart, gateCall, builder))
	if err != nil || !proto.Equal(again, refused) || len(workers.starts) != 1 {
		t.Fatalf("A repeated refused call returned %v, %v; want the stored refusal and no start.", again, err)
	}

	const laterStart = "0190a000-0000-7000-8000-0000000000b2"
	if _, err := f.call(t, toolCall(laterStart, "0190a000-0000-7000-8000-0000000000a3", &linkv1.ListWorkersRequest{})); err != nil {
		t.Fatalf("A call of a later start failed: %v", err)
	}
	var earlier int
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM tool_call_receipts WHERE start_id = $1", testStart).Scan(&earlier)
	}); err != nil || earlier != 0 {
		t.Fatalf("%d receipts of the earlier start remain (%v), want none.", earlier, err)
	}
}

// Each tool maps the Agents part's records to its result, and a caller that is no working lead is
// refused before any tool runs.
func TestToolResults(t *testing.T) {
	t.Parallel()
	failure := "process_ended"
	branch := "feature/parser"
	turn := int64(7)
	workers := &fakeWorkers{
		delivered: agents.DeliveredMessage{Turn: 5, Item: 9},
		worker: agents.Worker{
			ID: testWorker, State: webv1.AgentState_AGENT_STATE_FAILED, FailureReason: &failure,
			Branch: &branch, Folder: "/work/parser", ActiveTurn: &turn,
		},
		answer: "The parser is built.", answerCut: true,
		workers: []agents.Worker{{ID: testWorker, Name: "Reviewer 1", Role: webv1.AgentRole_AGENT_ROLE_REVIEWER, State: webv1.AgentState_AGENT_STATE_IDLE}},
	}
	f := newToolsFixture(t, "teams_results", workers)
	callID := func(n int) string {
		return "0190a000-0000-7000-8000-0000000001" + string(rune('0'+n/10)) + string(rune('0'+n%10))
	}

	steered, err := f.call(t, toolCall(testStart, callID(1), &linkv1.MessageWorkerRequest{WorkerId: testWorker, Text: "Also add tests."}))
	if err != nil || steered.GetRefusal() == nil || len(workers.messages) != 0 {
		t.Fatalf("Legacy message bypassed the board: %v, %v", steered, err)
	}

	read, err := f.call(t, toolCall(testStart, callID(3), &linkv1.ReadWorkerRequest{WorkerId: testWorker}))
	result := read.GetReadWorker()
	if err != nil || result.GetState() != linkv1.WorkerState_WORKER_STATE_FAILED || result.GetFailure() != teams.FailureSentence(failure) ||
		result.GetFailure() == teams.FailureSentence("") || result.GetBranch() != branch || result.GetFolder() != "/work/parser" ||
		result.GetActiveTurn() != 7 || result.GetLastAnswer() != "The parser is built." || !result.GetLastAnswerCut() {
		t.Fatalf("read_worker returned %v, %v; want the worker's record and last answer.", read, err)
	}

	listed, err := f.call(t, toolCall(testStart, callID(4), &linkv1.ListWorkersRequest{}))
	summaries := listed.GetListWorkers().GetWorkers()
	if err != nil || len(summaries) != 1 || summaries[0].GetWorkerId() != testWorker || summaries[0].GetName() != "Reviewer 1" ||
		summaries[0].GetRole() != linkv1.WorkerRole_WORKER_ROLE_REVIEWER || summaries[0].GetState() != linkv1.WorkerState_WORKER_STATE_IDLE {
		t.Fatalf("list_workers returned %v, %v; want the reviewer.", listed, err)
	}

	paused, err := f.call(t, toolCall(testStart, callID(9), &linkv1.PauseTeamRequest{WorkerId: proto.String(testWorker), Resume: true}))
	if err != nil || !slices.Equal(paused.GetPauseTeam().GetTeams(), []string{testWorker + " true"}) {
		t.Fatalf("pause_team returned %v, %v; want the changed team.", paused, err)
	}

	stopped, err := f.call(t, toolCall(testStart, callID(5), &linkv1.StopWorkerRequest{WorkerId: testWorker}))
	if err != nil || stopped.GetStopWorker() == nil || len(workers.stops) != 1 || workers.stops[0] != testWorker {
		t.Fatalf("stop_worker returned %v, %v; want the stop asked of the worker.", stopped, err)
	}

	if stopped.GetStopWorker().GetClosing() {
		t.Fatal("stop_worker says that a stopped worker still files its report.")
	}
	workers.closing = true
	if closing, err := f.call(t, toolCall(testStart, callID(7), &linkv1.StopWorkerRequest{WorkerId: testWorker})); err != nil || !closing.GetStopWorker().GetClosing() {
		t.Fatalf("stop_worker returned %v, %v; want a worker that files its report first.", closing, err)
	}

	// A lead that finds no place waits for the next one on that machine.
	workers.startErr = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL, Sentence: "Full.", MachineID: "machine-2"}
	var waits []string
	f.part.AwaitPlace = func(_ context.Context, _ *store.Tx, refusal *agents.WorkerRefusal, leadID string) error {
		waits = append(waits, refusal.MachineID+"/"+leadID)
		return nil
	}
	full, err := f.call(t, toolCall(testStart, callID(8), &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Build it.", Harness: "claude"}))
	if err != nil || !slices.Equal(waits, []string{"machine-2/" + testLead}) || full.GetRefusal().GetSentence() != "Full. A message tells you when a place there is free." {
		t.Fatalf("start_worker returned %v, %v; want the refusal with the coming message.", full, err)
	}
	stops := len(workers.stops)

	workers.callerErr = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING, Sentence: "Not in a turn."}
	refused, err := f.call(t, toolCall(testStart, callID(6), &linkv1.StopWorkerRequest{WorkerId: testWorker}))
	if err != nil || refused.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING || len(workers.stops) != stops {
		t.Fatalf("A caller outside its turn got %v, %v after %d stops; want the refusal and no stop.", refused, err, len(workers.stops))
	}
}

func TestReadWorkerActiveProgress(t *testing.T) {
	t.Parallel()
	at := time.Now().UTC().Truncate(time.Second)
	w := &fakeWorkers{worker: agents.Worker{ID: testWorker, MachineID: testMachine, State: webv1.AgentState_AGENT_STATE_WORKING, ActiveTurn: proto.Int64(1), Branch: proto.String("team"), ParentBranch: proto.String("project"), Folder: "/team", Progress: "Capturing mockups.", ProgressAt: &at, LastOutputAt: &at, TurnStartedAt: &at}}
	f := newToolsFixture(t, "worker_progress", w)
	count := 0
	f.part.WorkerStatus = func(ctx context.Context, machine string, req machinecalls.Request) (machinecalls.Result, error) {
		count++
		if machine != testMachine || req.Call.GetCheckoutPath() != "/team" || req.Call.GetGitStatus().GetParentRef() != "project" {
			t.Fatal("Status did not use the recorded checkout and parent.")
		}
		if count == 2 {
			return machinecalls.Result{}, context.DeadlineExceeded
		}
		return machinecalls.Result{Reply: &linkv1.CallReply{Result: &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Branch: proto.String("team"), Ahead: proto.Uint32(0), Changes: []*linkv1.GitChange{{Path: "private.txt"}}, Truncated: true}}}}, nil
	}
	// A repeated read refreshes the snapshot without retaining the text as a receipt.
	const id = "0190a000-0000-7000-8000-0000000000a1"
	for i := range 3 {
		if i == 2 {
			w.worker.Branch = nil
		}
		r, err := f.call(t, toolCall(testStart, id, &linkv1.ReadWorkerRequest{WorkerId: testWorker}))
		got := r.GetReadWorker()
		if err != nil || got.GetProgress() != w.worker.Progress || got.GetLastAnswer() != "" || !got.GetProgressAt().AsTime().Equal(at) || got.GetObservedAt() == nil {
			t.Fatalf("progress: %v, %v", got, err)
		}
		if i == 0 {
			if got.GetChangedPaths() != 1 || !got.ChangedPathsTruncated || got.CommitsAhead == nil || got.GetCommitsAhead() != 0 {
				t.Fatal("Counts lost a zero or a truncation flag.")
			}
		} else if got.ChangedPaths != nil || got.CommitsAhead != nil {
			t.Fatal("An unavailable or shared checkout reported worker counts.")
		}
	}
	if count != 2 {
		t.Fatal("A shared checkout was inspected.")
	}
}

// A stopping agent still receives the reply of a call that the server carried out before the
// stop. A new call is refused, and the refusal does not depend on the state of the agent.
func TestStoppingAgentKeepsReceiptsOnly(t *testing.T) {
	t.Parallel()
	workers := &fakeWorkers{}
	f := newToolsFixture(t, "teams_stopping", workers)
	stopping := false
	f.part.Stopping = func(_ context.Context, _ *store.Tx, machineID, agentID, startID string) (bool, error) {
		return stopping && machineID == testMachine && agentID == testLead && startID == testStart, nil
	}
	builder := &linkv1.StartWorkerRequest{Role: linkv1.WorkerRole_WORKER_ROLE_BUILDER, Task: "Build the parser.", Harness: "claude"}
	const call = "0190a000-0000-7000-8000-0000000000c1"
	first, err := f.call(t, toolCall(testStart, call, builder))
	if err != nil || first.GetStartWorker() == nil {
		t.Fatalf("start_worker returned %v, %v.", first, err)
	}
	stopping = true
	if again, err := f.call(t, toolCall(testStart, call, builder)); err != nil || !proto.Equal(again, first) {
		t.Fatalf("The repeated call returned %v, %v; want the first reply.", again, err)
	}
	refused, err := f.call(t, toolCall(testStart, "0190a000-0000-7000-8000-0000000000c2", builder))
	if err != nil || refused.GetRefusal().GetKind() != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING || len(workers.starts) != 1 {
		t.Fatalf("A new call returned %v, %v after %d starts; want a refusal.", refused, err, len(workers.starts))
	}
}
