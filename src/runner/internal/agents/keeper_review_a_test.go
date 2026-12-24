package agents

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// The tests of this file prove the findings of the review client-runner that the keeper, its
// frames and its relay of tools had: findings 1, 3, 4, 5, 6, 8, 13 and 15.

// toolCallIDAt returns a call identifier of version 7 that a tool server made at a moment.
func toolCallIDAt(at time.Time) string {
	var id [16]byte
	millis := uint64(at.UnixMilli())
	binary.BigEndian.PutUint32(id[:4], uint32(millis>>16))
	binary.BigEndian.PutUint16(id[4:6], uint16(millis))
	id[6], id[8] = 0x70, 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

// readFrameWithin reads one frame of a connection, or reports that none arrived in time.
func readFrameWithin(t *testing.T, conn net.Conn, limit time.Duration) (*keeperv1.KeeperFrame, error) {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(limit))
	defer conn.SetReadDeadline(time.Time{})
	return readKeeperFrame(conn)
}

// largeAddTasks returns a call of add_tasks, as a lead makes it, whose encoded request is size bytes.
func largeAddTasks(t *testing.T, id string, size int) *linkv1.CallToolRequest {
	t.Helper()
	request := &linkv1.CallToolRequest{CallId: id, Tool: &linkv1.CallToolRequest_AddTasks{AddTasks: &linkv1.AddTasksRequest{
		SprintId: "sprint-1",
	}}}
	tasks := request.GetAddTasks()
	for range min(16, size/5000) {
		tasks.Tasks = append(tasks.Tasks, &linkv1.TaskSpec{Title: "A task", Brief: strings.Repeat("b", 4000)})
	}
	last := tasks.Tasks[len(tasks.Tasks)-1]
	for range 4 {
		grow := size - proto.Size(request)
		if grow == 0 {
			return request
		}
		last.Brief = strings.Repeat("b", len(last.Brief)+grow)
	}
	if proto.Size(request) != size {
		t.Fatalf("the call has %d bytes, want %d", proto.Size(request), size)
	}
	return request
}

// Finding 1: one frame that the writer refuses no longer closes the connection. The frames behind
// it still arrive, so the runner is not cut off from its keeper.
func TestKeeperConnDropsOneOversizeFrame(t *testing.T) {
	t.Parallel()
	client, keeperSide := net.Pipe()
	defer client.Close()
	conn := newKeeperConn(keeperSide)
	defer conn.close()
	go conn.write()
	conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_FilterSecrets{FilterSecrets: &keeperv1.FilterSecrets{
		Secrets: [][]byte{bytes.Repeat([]byte("x"), keeperFrameLimit)},
	}}})
	conn.push(&keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_ReportsTaken{ReportsTaken: &keeperv1.ReportsTaken{ThroughSequence: 7}}})
	frame, err := readFrameWithin(t, client, 5*time.Second)
	if err != nil || frame.GetReportsTaken().GetThroughSequence() != 7 {
		t.Fatalf("the frame behind an oversize frame did not arrive: %v", err)
	}
	if conn.done() {
		t.Fatal("an oversize frame closed the connection")
	}
}

// Finding 1: a tool call whose frame would exceed the limit is refused at once with a sentence the
// agent reads. It never waits in the keeper, so no attach pushes it again. The call fits a message
// of the link, and only the frame around it is too large.
func TestKeeperRefusesToolCallAboveTheFrameLimit(t *testing.T) {
	t.Parallel()
	k := &keeper{tools: make(map[string]*keeperWait[*keeperv1.ToolAnswer]), changed: make(chan struct{}, 1)}
	id := newToolCallID()
	request := largeAddTasks(t, id, 64<<10-8)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	response, err := k.CallTool(ctx, request)
	if err != nil {
		t.Fatalf("the call waited for a runner instead of being refused: %v", err)
	}
	if sentence := response.GetRefusal().GetSentence(); sentence != errToolsTooLarge.Error() {
		t.Fatalf("the agent read %q", sentence)
	}
	k.mu.Lock()
	held := len(k.tools) + len(k.toolOrder)
	k.mu.Unlock()
	if held != 0 {
		t.Fatal("the keeper holds the oversize call for the next runner")
	}

	// A call within the limit still waits for its runner.
	small := largeAddTasks(t, newToolCallID(), 32<<10)
	short, stop := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer stop()
	if _, err := k.CallTool(short, small); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a call within the limit did not wait for a runner: %v", err)
	}
}

// fakeTools is the link's caller of tools in a test.
type fakeTools struct {
	mu        sync.Mutex
	calls     int
	deadlines []time.Time
	call      func(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error)
}

func (f *fakeTools) CallTool(ctx context.Context, request *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	f.mu.Lock()
	f.calls++
	deadline, _ := ctx.Deadline()
	f.deadlines = append(f.deadlines, deadline)
	f.mu.Unlock()
	return f.call(ctx, request)
}

// keeperToolClient is a runner's agent supervisor with one kept start, whose keeper is the other end of a
// pipe.
func keeperToolClient(t *testing.T, ctx context.Context, tools ToolCaller) (*Runner, *lead, *keeperLink, net.Conn) {
	t.Helper()
	keeperSide, runnerSide := net.Pipe()
	t.Cleanup(func() { _ = keeperSide.Close() })
	link := newKeeperLink(newKeeperConn(runnerSide), &keeperv1.Attached{}, 0)
	t.Cleanup(link.conn.close)
	go link.conn.write()
	l := newLead("agent-tools", "start-tools", "run-tools")
	l.keeper = link
	r := &Runner{ctx: ctx, opts: Options{Tools: tools}, leads: map[string]*lead{l.id: l}}
	return r, l, link, keeperSide
}

// answerOnce relays one call of the keeper and returns the answer that the keeper receives.
func answerOnce(t *testing.T, r *Runner, l *lead, link *keeperLink, keeperSide net.Conn, id string) *keeperv1.ToolAnswer {
	t.Helper()
	link.mu.Lock()
	link.tools++
	link.mu.Unlock()
	go r.answerKeeperTool(l, link, &keeperv1.ToolCall{CallId: id, Request: &linkv1.CallToolRequest{
		CallId: id, Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}},
	}})
	frame, err := readFrameWithin(t, keeperSide, 5*time.Second)
	if err != nil || frame.GetToolAnswer() == nil {
		t.Fatalf("the keeper received no answer: %v", err)
	}
	return frame.GetToolAnswer()
}

// Finding 6: a final refusal of the link reaches the agent as a refusal with the sentence of the
// path without a keeper. Only a server that stayed away is answered as unavailable, and its
// sentence names the call's real budget of 10 minutes.
func TestKeeperToolRefusalKeepsItsMeaning(t *testing.T) {
	t.Parallel()
	var result func() (*linkv1.CallToolResponse, error)
	tools := &fakeTools{call: func(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) { return result() }}
	r, l, link, keeperSide := keeperToolClient(t, t.Context(), tools)

	// The link refuses a call that holds a known secret, finally.
	result = func() (*linkv1.CallToolResponse, error) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the call holds a known secret"))
	}
	answer := answerOnce(t, r, l, link, keeperSide, newToolCallID())
	if answer.GetUnavailable() != nil || !strings.Contains(answer.GetResponse().GetRefusal().GetSentence(), "arguments") {
		t.Fatalf("a final refusal reached the keeper as %v", answer)
	}

	// The server stayed away for the whole budget.
	result = func() (*linkv1.CallToolResponse, error) {
		return nil, errors.Join(errors.New("unavailable"), context.DeadlineExceeded)
	}
	if answer := answerOnce(t, r, l, link, keeperSide, newToolCallID()); answer.GetUnavailable() == nil {
		t.Fatalf("a server that stayed away reached the keeper as %v", answer)
	}

	// The keeper turns unavailable into the sentence of the real budget.
	k := &keeper{tools: make(map[string]*keeperWait[*keeperv1.ToolAnswer]), changed: make(chan struct{}, 1)}
	id := newToolCallID()
	errs := make(chan error, 1)
	go func() {
		_, err := k.CallTool(t.Context(), &linkv1.CallToolRequest{CallId: id, Tool: &linkv1.CallToolRequest_ListWorkers{
			ListWorkers: &linkv1.ListWorkersRequest{},
		}})
		errs <- err
	}()
	if !guardFixtureWait(t.Context(), func() bool {
		k.mu.Lock()
		defer k.mu.Unlock()
		return k.tools[id] != nil
	}) {
		t.Fatal("the keeper did not hold the call")
	}
	k.answerTool(&keeperv1.ToolAnswer{CallId: id, Answer: &keeperv1.ToolAnswer_Unavailable{Unavailable: &keeperv1.ToolUnavailable{}}})
	if err := <-errs; !errors.Is(err, errToolsNoAnswer) || !strings.Contains(err.Error(), "within 10 minutes") {
		t.Fatalf("the agent read %v", err)
	}
	if link.quiet() != true {
		t.Fatal("the runner still counts a tool call that it answered")
	}
}

// Finding 13: a runner that takes a call late, after a restart, ends it when the keeper stops
// waiting for it, which the call's identifier dates. A call whose wait is over never reaches the
// server, so it cannot run after the agent read that it did not. A runner that stops answers
// nothing, and the keeper keeps the call for the next runner.
func TestKeeperToolCallEndsWithTheKeepersWait(t *testing.T) {
	t.Parallel()
	tools := &fakeTools{call: func(context.Context, *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListWorkers{ListWorkers: &linkv1.ListWorkersResult{}}}, nil
	}}
	r, l, link, keeperSide := keeperToolClient(t, t.Context(), tools)

	// The call began ten minutes ago: the keeper has given up on it.
	if answer := answerOnce(t, r, l, link, keeperSide, toolCallIDAt(time.Now().Add(-toolsRelayBudget-time.Second))); answer.GetUnavailable() == nil {
		t.Fatalf("a call past the keeper's wait reached the keeper as %v", answer)
	}
	tools.mu.Lock()
	calls := tools.calls
	tools.mu.Unlock()
	if calls != 0 {
		t.Fatal("a call past the keeper's wait reached the server")
	}

	// The call began nine minutes ago: the runner tries for the rest of the keeper's wait only.
	began := time.Now().Add(-9 * time.Minute)
	if answer := answerOnce(t, r, l, link, keeperSide, toolCallIDAt(began)); answer.GetResponse().GetListWorkers() == nil {
		t.Fatalf("a call within the keeper's wait reached the keeper as %v", answer)
	}
	tools.mu.Lock()
	deadline := tools.deadlines[len(tools.deadlines)-1]
	tools.mu.Unlock()
	if want := began.Add(toolsRelayBudget - keeperToolMargin); deadline.Sub(want).Abs() > time.Second {
		t.Fatalf("the runner tried until %s, want %s", deadline.Format(time.TimeOnly), want.Format(time.TimeOnly))
	}

	// The runner stops while the server is away.
	ctx, stop := context.WithCancel(t.Context())
	tools.call = func(ctx context.Context, _ *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
		<-ctx.Done()
		return nil, errors.Join(errors.New("unavailable"), ctx.Err())
	}
	r.ctx = ctx
	link.mu.Lock()
	link.tools++
	link.mu.Unlock()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.answerKeeperTool(l, link, &keeperv1.ToolCall{CallId: newToolCallID(), Request: &linkv1.CallToolRequest{
			Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}},
		}})
	}()
	stop()
	<-done
	if frame, err := readFrameWithin(t, keeperSide, 300*time.Millisecond); err == nil {
		t.Fatalf("a runner that stops answered %v", frame)
	}
	if !link.quiet() {
		t.Fatal("the runner still counts the call that it left to the keeper")
	}
}

// attachInProcess attaches a runner to a keeper that serves the other end of a pipe, and returns
// the runner's end after the Attached frame.
func attachInProcess(t *testing.T, k *keeper, taken uint64) (net.Conn, *keeperv1.Attached) {
	t.Helper()
	client, keeperSide := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	go k.serve(keeperSide)
	_ = client.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := writeKeeperFrame(client, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_Attach{Attach: &keeperv1.Attach{
		ProtocolVersion: keeperProtocolVersion, Secret: k.secret, ReportsTaken: taken,
	}}}); err != nil {
		t.Fatalf("the runner could not attach: %v", err)
	}
	frame, err := readFrameWithin(t, client, 5*time.Second)
	if err != nil || frame.GetAttached() == nil {
		t.Fatalf("the keeper did not answer the attach: %v", err)
	}
	return client, frame.GetAttached()
}

// inProcessKeeper is a keeper without an agent, for the frames of its protocol.
func inProcessKeeper() *keeper {
	return &keeper{
		secret: bytes.Repeat([]byte{7}, keeperSecretBytes), request: &linkv1.StartAgent{AgentId: "agent-kept"},
		handoff: keeperHandoff{StartID: "start-kept"}, space: make(chan struct{}),
		byCommand: make(map[string]*keeperv1.TakenCommand), changed: make(chan struct{}, 1),
		tools: make(map[string]*keeperWait[*keeperv1.ToolAnswer]),
	}
}

// Finding 5: a command that the keeper finished while no runner took the reports before its
// outcome is named as running when the next runner attaches. The runner hands it again, and the
// keeper answers it behind those reports, so the link's result follows the events before it. A
// runner that took the reports gets the outcome at the attach.
func TestKeeperAttachedNamesAnOutcomeAfterItsReports(t *testing.T) {
	t.Parallel()
	k := inProcessKeeper()
	output := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: "agent-kept", StartId: "start-kept", Turn: 2, ItemId: "item-1",
		Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "The answer of the prompt."}},
	}}}
	if sequence, err := k.emit(t.Context(), output); err != nil || sequence != 1 {
		t.Fatalf("the keeper did not keep the turn's output: %d, %v", sequence, err)
	}
	taken := &keeperv1.TakenCommand{CommandId: "prompt-kept"}
	k.byCommand[taken.GetCommandId()], k.commands = taken, append(k.commands, taken)
	k.settle(taken, actionDone)

	client, attached := attachInProcess(t, k, 0)
	if len(attached.GetCommands()) != 1 || attached.GetCommands()[0].GetCommandId() != "prompt-kept" {
		t.Fatalf("the keeper named %v", attached.GetCommands())
	}
	if attached.GetCommands()[0].Outcome != nil {
		t.Fatal("the keeper named the command's outcome before the runner took the reports before it")
	}
	if frame, err := readFrameWithin(t, client, 5*time.Second); err != nil || frame.GetReport().GetSequence() != 1 {
		t.Fatalf("the keeper did not push the held report: %v", err)
	}
	_ = client.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := writeKeeperFrame(client, &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_AgentCommand{
		AgentCommand: &keeperv1.AgentCommand{CommandId: "prompt-kept"},
	}}); err != nil {
		t.Fatalf("the runner could not hand the command again: %v", err)
	}
	frame, err := readFrameWithin(t, client, 5*time.Second)
	if err != nil || frame.GetCommandDone().GetCommandId() != "prompt-kept" || frame.GetCommandDone().GetOutcome() != actionDone {
		t.Fatalf("the keeper answered the command again with %v, %v", frame, err)
	}

	_, attached = attachInProcess(t, k, 1)
	if commands := attached.GetCommands(); len(commands) != 1 || commands[0].Outcome == nil || commands[0].GetOutcome() != actionDone {
		t.Fatalf("a runner that took the reports was not given the outcome: %v", commands)
	}
}

// Finding 3: an AnswerRequest that expires before it runs leaves no request waiting in the adapter.
// The server closes the request as not delivered, and the runner denies it, on the path without a
// keeper and through the keeper.
func TestExpiredAnswerDeniesTheHeldRequest(t *testing.T) {
	t.Parallel()
	expired := func() bool { return false }
	answer := func(id string) *linkv1.Command {
		return &linkv1.Command{Id: id, Action: &linkv1.Command_AnswerRequest{AnswerRequest: &linkv1.AnswerRequest{
			AgentId: "fixture-agent", StartId: "fixture-start", Request: 1,
			Answer: &linkv1.AnswerRequest_Decision{Decision: linkv1.RequestDecision_REQUEST_DECISION_ALLOW},
		}}}
	}

	t.Run("without a keeper", func(t *testing.T) {
		t.Parallel()
		build := buildACPFixture(t)
		request := acpFields{"id": 41, "method": "session/request_permission", "params": acpFields{
			"sessionId": acpFixtureSession,
			"options":   []acpFields{acpPermissionOption("allow_once", "allow_once"), acpPermissionOption("decline", "reject_once")},
			"toolCall": acpFields{"toolCallId": "call-make", "title": "make all",
				"rawInput": acpFields{"command": "make all", "cwd": "/work/repo"}},
		}}
		script := acpAutoScript().turn(acpFixtureGoal).frame(request).permissionReply("decline").mark("answered").
			reply(acpFields{"stopReason": "end_turn"})
		f := build.start(t, script)
		session := f.autoSession(t)
		reports := make(chan *linkv1.Event, 4)
		session.requests.beginTurn(requestTurn{agent: "fixture-agent", start: "fixture-start", run: "fixture-run", number: 1,
			emit: func(_ context.Context, event *linkv1.Event) error {
				reports <- event
				return nil
			}})
		terminal := requireACPPrompt(t, f, session, acpFixtureGoal, acpPermissionOutput(new(outputEventRecorder)))
		select {
		case event := <-reports:
			if event.GetRequestAsked().GetRequest() != 1 {
				t.Fatalf("the runner reported %v", event)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the runner reported no request")
		}
		l := newLead("fixture-agent", "fixture-start", "fixture-run")
		l.session = session
		r := &Runner{ctx: f.ctx, leads: map[string]*lead{l.id: l}}
		run, err := r.Admit(answer("answer-late"), expired)
		if err != nil || run == nil {
			t.Fatal("the runner did not admit the answer")
		}
		if outcome, err := run(f.ctx); outcome != actionExpired || err != nil {
			t.Fatalf("the late answer ended with %s, %v", outcome, err)
		}
		f.requirePermissionReply(t, "41", "decline")
		f.requireMarker(t, "answered")
		requireACPOutcome(t, f.ctx, terminal, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	})

	t.Run("through the keeper", func(t *testing.T) {
		t.Parallel()
		link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{AgentId: "fixture-agent", StartId: "fixture-start"}, 0)
		l := newLead("fixture-agent", "fixture-start", "fixture-run")
		l.keeper, l.kept = link, true
		r := &Runner{opts: Options{Keepers: true}, ctx: t.Context(), leads: map[string]*lead{l.id: l}}
		run, err := r.Admit(answer("answer-late"), expired)
		if err != nil || run == nil {
			t.Fatal("the runner did not admit the answer")
		}
		if outcome, err := run(t.Context()); outcome != actionExpired || err != nil {
			t.Fatalf("the late answer ended with %s, %v", outcome, err)
		}
		link.conn.mu.Lock()
		defer link.conn.mu.Unlock()
		var denial *keeperv1.AgentCommand
		for _, frame := range link.conn.queue {
			if command := frame.GetAgentCommand(); command != nil {
				if denial != nil || command.GetCommandId() == "answer-late" {
					t.Fatalf("the runner handed the keeper %v", link.conn.queue)
				}
				denial = command
			}
		}
		decision := denial.GetAnswerRequest()
		if decision.GetRequest() != 1 || decision.GetDecision() != linkv1.RequestDecision_REQUEST_DECISION_DENY ||
			decision.GetStartId() != "fixture-start" {
			t.Fatalf("the keeper was not told to deny the request: %v", denial)
		}
	})
}

// Finding 4: an agent that ends while no runner is attached keeps its held reports and its real
// end. Its keeper lets go of the lease and waits for a runner; the next runner attaches it, numbers
// the rest of the turn with its own run, and reports the end with the keeper's reason instead of
// "runner restarted". The keeper then ends.
func TestKeeperEndWithoutRunnerReachesTheNextRunner(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("go").
		frame(runnerText("written while no runner was attached")).reply(acpFields{"stopReason": "end_turn"})
	f := newKeeperFixture(t, script)
	first, cancelFirst := f.open(t, "runner-run-one")
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	record := f.record(t, first)
	path := first.journalPath(runnerStart)
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
	done()
	cancelFirst()

	// The agent finishes its turn and exits while no runner is attached.
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	if !guardFixtureWait(f.ctx, func() bool {
		held, err := keeperLeaseHeld(path)
		return err == nil && !held
	}) || !keeperAlive(record) {
		t.Fatal("the keeper did not hold the agent's end for the next runner")
	}

	second, cancelSecond := f.open(t, "runner-run-two")
	defer cancelSecond()
	end := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool {
		return e.GetAgentEnded() != nil || e.GetAgentStartFailed() != nil
	}).GetAgentEnded()
	if end.GetReason() != reasonExited || end.GetRunId() != "runner-run-two" {
		t.Fatalf("the next runner reported the end as %v", end)
	}
	turn := f.buffer.find(func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil }).GetTurnEnded()
	f.buffer.mu.Lock()
	text := runnerTurnText(f.buffer.rows, turn.GetTurn())
	f.buffer.mu.Unlock()
	if turn.GetRunId() != "runner-run-two" || !strings.Contains(text, "written while no runner was attached") {
		t.Fatalf("the held reports did not arrive with the next runner's run: %v, %q", turn, text)
	}
	if !guardFixtureWait(f.ctx, func() bool { return !keeperAlive(record) }) {
		t.Fatal("the keeper did not end after the next runner took the end")
	}
	shutdown, done = context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := second.Shutdown(shutdown); err != nil {
		t.Fatalf("the second client did not end: %v", err)
	}
}

// Finding 4: the inventory names a kept start whose keeper holds the end as living, so that the
// server adopts it and applies the held reports and the end, instead of failing the agent first.
func TestInventoryNamesAKeptStartWithAHeldEnd(t *testing.T) {
	t.Parallel()
	link := newKeeperLink(newKeeperConn(nil), &keeperv1.Attached{}, 0)
	link.end = &keeperv1.GroupGone{Reason: reasonExited}
	l := newLead("agent-kept", "start-kept", "run-two")
	l.held, l.kept, l.keeper = true, true, link
	l.record.KeeperDir = t.TempDir()
	r := &Runner{dir: t.TempDir(), leads: map[string]*lead{l.id: l}}
	var starts []*linkv1.HeldAgentStart
	if err := r.WithInventory(func(inventory *linkv1.AgentStarts) error { starts = inventory.GetStarts(); return nil }); err != nil {
		t.Fatalf("the inventory failed: %v", err)
	}
	if len(starts) != 1 || !starts[0].GetProcessAlive() || !starts[0].GetKept() || starts[0].GetRunId() != "run-two" {
		t.Fatalf("the inventory named %v", starts)
	}
}

// Finding 15: the removal of the machine during a handover leaves no agent running. A keeper that
// was told to end while its adapter's input was closed reports the end and hands nothing over. The
// runner marks every agent, including one in its handover, before it waits for the keepers, and it
// starts no keeper of the current build for an agent that was stopped.
func TestRemovalDuringHandoverStartsNoKeeper(t *testing.T) {
	t.Parallel()
	t.Run("the keeper reports the end", func(t *testing.T) {
		t.Parallel()
		k := inProcessKeeper()
		k.handoff.JournalPath = filepath.Join(t.TempDir(), "start.json")
		if writeGuardJournal(k.handoff.JournalPath, guardJournal{AgentID: "agent-kept", StartID: "start-kept"}) != nil {
			t.Fatal("could not write the start's journal")
		}
		// The keeper closed the input for a handover, and then EndNow arrived: endNow marks the end
		// and stops the agent, whose adapter exits.
		k.inputClosed, k.handSession = true, "session-kept"
		k.acknowledged, k.ending = true, true
		k.ended(reasonExited, false, "")
		k.mu.Lock()
		defer k.mu.Unlock()
		if k.handed != nil || k.gone.GetReason() != reasonStopped {
			t.Fatalf("the keeper handed over %v and reported %v", k.handed, k.gone)
		}
	})

	newClient := func(t *testing.T, launches *int) *Runner {
		t.Helper()
		var mu sync.Mutex
		r, err := New(t.Context(), Options{
			StateDir: t.TempDir(), Limit: 4, RunID: "runner-run", Keepers: true,
			Emit: func(context.Context, *linkv1.Event) (uint64, error) { return 1, nil },
			Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) {
				mu.Lock()
				defer mu.Unlock()
				*launches++
				return adapterLaunch{}, errGuardAdapter
			},
		})
		if err != nil {
			t.Fatalf("the runner's runner did not open: %v", err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = r.Shutdown(ctx)
		})
		return r
	}
	// inHandover is a lead whose keeper of the older build handed its session over and ended.
	inHandover := func(t *testing.T, r *Runner) (*lead, *keeperLink) {
		t.Helper()
		keeperSide, runnerSide := net.Pipe()
		t.Cleanup(func() { _ = keeperSide.Close() })
		old := newKeeperLink(newKeeperConn(runnerSide), &keeperv1.Attached{AgentId: "agent-moving", StartId: "start-moving"}, 0)
		session := "session-moving"
		old.handed, old.handover, old.older = &session, make(chan struct{}), true
		close(old.gone)
		old.conn.close()
		l := newLead("agent-moving", "start-moving", "runner-run")
		l.held, l.kept, l.keeper = true, true, old
		done := &releaseJob{done: make(chan struct{})}
		close(done.done)
		l.release = done
		r.mu.Lock()
		r.leads[l.id] = l
		r.mu.Unlock()
		return l, old
	}

	t.Run("the runner marks an agent in its handover", func(t *testing.T) {
		t.Parallel()
		var launches int
		r := newClient(t, &launches)
		l, _ := inHandover(t, r)
		// A second agent whose keeper still runs makes the removal wait.
		holder := exec.Command("sleep", "30")
		if holder.Start() != nil {
			t.Fatal("could not start the stand-in of a keeper")
		}
		t.Cleanup(func() { _ = holder.Process.Kill(); _ = holder.Wait() })
		process, err := nativeGuardProcess(holder.Process.Pid)
		boot, bootErr := nativeGuardBoot()
		if err != nil || bootErr != nil {
			t.Fatal("could not read the stand-in's identity")
		}
		keeperSide, runnerSide := net.Pipe()
		t.Cleanup(func() { _ = keeperSide.Close() })
		other := newLead("agent-other", "start-other", "runner-run")
		other.held, other.kept = true, true
		other.keeper = newKeeperLink(newKeeperConn(runnerSide), &keeperv1.Attached{}, 0)
		other.record = guardJournal{AgentID: "agent-other", StartID: "start-other", KeeperPID: holder.Process.Pid,
			KeeperStartTime: process.start, KeeperBoot: boot, KeeperDir: "/k", KeeperSocket: "/k/k.sock"}
		r.mu.Lock()
		r.leads[other.id] = other
		r.mu.Unlock()

		ended := make(chan error, 1)
		go func() { ended <- r.EndAgents(t.Context()) }()
		bounded, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		marked := guardFixtureWait(bounded, func() bool {
			r.mu.Lock()
			defer r.mu.Unlock()
			return l.endReason == reasonStopped
		})
		_ = holder.Process.Kill()
		<-ended
		if !marked {
			t.Fatal("the removal did not mark the agent in its handover before it waited for the keepers")
		}
	})

	t.Run("the runner resumes no stopped agent", func(t *testing.T) {
		t.Parallel()
		var launches int
		r := newClient(t, &launches)
		l, old := inHandover(t, r)
		// Everything that a resume needs is in place: the journal of the ended keeper, the start's
		// command and the folder.
		encoded, err := proto.Marshal(runnerStartCommand(l.agent, l.id, t.TempDir(), nil).GetStartAgent())
		if err != nil || r.writeStartRequest(l.id, encoded) != nil ||
			writeGuardJournal(r.journalPath(l.id), guardJournal{AgentID: l.agent, StartID: l.id, RunID: l.run, KeeperPID: 1 << 30}) != nil {
			t.Fatal("could not write the start's files")
		}
		folder, err := os.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = folder.Close() })
		r.mu.Lock()
		l.checkout = &folders.Reserved{Dir: folder, Path: folder.Name()}
		l.record = guardJournal{AgentID: l.agent, StartID: l.id, RunID: l.run, KeeperPID: 1 << 30}
		// The removal marked the agent while its keeper handed over.
		l.endReason = reasonStopped
		r.mu.Unlock()
		r.resumeHandover(l, old)
		if launches != 0 {
			t.Fatal("the runner started a keeper of the current build for a stopped agent")
		}
		r.mu.Lock()
		reason := l.endReason
		r.mu.Unlock()
		if reason != reasonStopped {
			t.Fatalf("the agent ends with %s", reason)
		}
	})
}

// memoryTaken stands in for the link's store of taken reports. emit records the mark of a report in
// the same call that numbers it, as the link's write does.
type memoryTaken struct {
	mu    sync.Mutex
	taken map[string]uint64
}

func (m *memoryTaken) KeeperTaken(key string) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.taken[key], nil
}

func (m *memoryTaken) ForgetKeeperTaken(key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.taken, key)
	return nil
}

func (m *memoryTaken) emit(buffer *keeperBuffer) func(context.Context, *linkv1.Event) (uint64, error) {
	return func(ctx context.Context, event *linkv1.Event) (uint64, error) {
		number, err := buffer.emit(ctx, event)
		if key, sequence, ok := KeeperTakenOf(ctx); ok && err == nil && number != 0 {
			m.mu.Lock()
			if m.taken == nil {
				m.taken = make(map[string]uint64)
			}
			m.taken[key] = sequence
			m.mu.Unlock()
		}
		return number, err
	}
}

// Finding 8: a runner that ends after it numbered a keeper's report, but before any later write of
// its own, never numbers that report again. The keeper's sequence is in the write of the report.
func TestKeeperReportNumberedOnceAcrossAnEndBetweenWrites(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("go").
		frame(runnerText("numbered once")).reply(acpFields{"stopReason": "end_turn"}).wait("stay")
	f := newKeeperFixture(t, script)
	store := &memoryTaken{}
	open := func(run string, checkpoint func(context.Context, string, string, string, uint64) error) (*Runner, context.CancelFunc) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		r, err := New(ctx, Options{
			StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
			Limit: 4, HelperExecutable: f.build.helper, RunID: run, Keepers: true,
			Filter: outputFixtureOptions(&outputEventRecorder{}).Filter,
			Launch: func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
			Emit:   store.emit(f.buffer), KeeperTaken: store, Checkpoint: checkpoint,
		})
		if err != nil {
			cancel()
			t.Fatal("the runner's runner did not open")
		}
		f.buffer.mu.Lock()
		f.buffer.runner = r
		f.buffer.mu.Unlock()
		if err := r.Recover(f.ctx); err != nil {
			cancel()
			t.Fatalf("the runner's runner did not recover: %v", err)
		}
		return r, cancel
	}

	// The first runner stops right after it numbered the turn's text, before it writes anything
	// else: the checkpoint holds it there until its end.
	accepted := make(chan struct{})
	var once sync.Once
	first, cancelFirst := open("runner-run-one", func(ctx context.Context, name, _, _ string, _ uint64) error {
		if name != "output-accepted" {
			return nil
		}
		once.Do(func() { close(accepted) })
		<-ctx.Done()
		return ctx.Err()
	})
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	select {
	case <-accepted:
	case <-f.ctx.Done():
		t.Fatal("the runner did not number the turn's text")
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
	done()
	cancelFirst()

	second, cancelSecond := open("runner-run-two", nil)
	defer cancelSecond()
	f.buffer.wait(t, f.ctx, "the end of the turn", func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil })
	f.buffer.mu.Lock()
	texts := 0
	for _, row := range f.buffer.rows {
		if strings.Contains(row.GetThreadOutput().GetText().GetText(), "numbered once") {
			texts++
		}
	}
	f.buffer.mu.Unlock()
	if texts != 1 {
		t.Fatalf("the turn's text was numbered %d times", texts)
	}
	shutdown, done = context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := second.Shutdown(shutdown); err != nil {
		t.Fatalf("the second client did not end: %v", err)
	}
}

func TestToolDiagnosticsDoNotEchoTransportText(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, code := range []connect.Code{connect.CodeInvalidArgument, connect.CodeInternal, connect.CodePermissionDenied, connect.CodeFailedPrecondition, connect.CodeResourceExhausted, connect.CodeNotFound, connect.CodeUnimplemented, connect.CodeAlreadyExists} {
		cause := connect.NewError(code, errors.New("private handler output"))
		msg := toolRelayError(fmt.Errorf("wrapped: %w", cause)).Error()
		if strings.Contains(msg, "private") || seen[msg] || msg == errToolsRefused.Error() {
			t.Fatalf("ambiguous or unsafe diagnostic for %v: %s", code, msg)
		}
		seen[msg] = true
	}
	for _, cause := range []error{ErrToolFilterBlocked, ErrToolFilterUnavailable, ErrToolLinkLimit} {
		if got := toolRelayError(fmt.Errorf("private: %w", cause)); got != cause {
			t.Errorf("got %v for %v", got, cause)
		}
	}
}
