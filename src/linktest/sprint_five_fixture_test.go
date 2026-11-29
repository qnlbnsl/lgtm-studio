package linktest

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

func TestSprintFiveFixtureControl(t *testing.T) {
	t.Run("Script", testSprintFiveScript)
	t.Run("RelayRelease", func(t *testing.T) { testSprintFiveRelayHold(t, false) })
	t.Run("RelayCancel", func(t *testing.T) { testSprintFiveRelayHold(t, true) })
}

func writeSprintFiveA1Scenario(t *testing.T, path, checkout string) {
	t.Helper()
	cwd, err := json.Marshal(checkout)
	if err != nil {
		t.Fatal("Could not encode the fixture checkout.")
	}
	scenario := fmt.Sprintf(`{"steps":[
		{"expect_method":"initialize"},
		{"mark_file":"initialized"},
		{"write_frame":{"jsonrpc":"2.0","result":{"protocolVersion":1}},"reply_to_last_request":true},
		{"expect_method":"session/new","expect_params":{"cwd":%s,"mcpServers":[]}},
		{"mark_file":"session-open"},
		{"write_frame":{"jsonrpc":"2.0","result":{"sessionId":"fixture-session","configOptions":[
			{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"auto","options":[{"value":"auto","name":"Auto"},{"value":"plan","name":"Plan"}]},
			{"id":"model","name":"Model","category":"model","type":"select","currentValue":"standard","options":[{"value":"standard","name":"Standard"},{"value":"fixture-model","name":"Fixture model"}]},
			{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}
		]}},"reply_to_last_request":true},
		{"expect_method":"session/set_config_option","expect_params":{"sessionId":"fixture-session","configId":"mode","value":"plan"}},
		{"mark_file":"mode-set"},
		{"write_frame":{"jsonrpc":"2.0","result":{"configOptions":[
			{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"plan","options":[{"value":"auto","name":"Auto"},{"value":"plan","name":"Plan"}]},
			{"id":"model","name":"Model","category":"model","type":"select","currentValue":"standard","options":[{"value":"standard","name":"Standard"},{"value":"fixture-model","name":"Fixture model"}]},
			{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}
		]}},"reply_to_last_request":true},
		{"expect_method":"session/set_config_option","expect_params":{"sessionId":"fixture-session","configId":"model","value":"fixture-model"}},
		{"mark_file":"model-set"},
		{"write_frame":{"jsonrpc":"2.0","result":{"configOptions":[
			{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"plan","options":[{"value":"auto","name":"Auto"},{"value":"plan","name":"Plan"}]},
			{"id":"model","name":"Model","category":"model","type":"select","currentValue":"fixture-model","options":[{"value":"standard","name":"Standard"},{"value":"fixture-model","name":"Fixture model"}]},
			{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}
		]}},"reply_to_last_request":true},
		{"expect_method":"session/set_config_option","expect_params":{"sessionId":"fixture-session","configId":"effort","value":"high"}},
		{"mark_file":"effort-set"},
		{"write_frame":{"jsonrpc":"2.0","result":{"configOptions":[
			{"id":"mode","name":"Mode","category":"mode","type":"select","currentValue":"plan","options":[{"value":"auto","name":"Auto"},{"value":"plan","name":"Plan"}]},
			{"id":"model","name":"Model","category":"model","type":"select","currentValue":"fixture-model","options":[{"value":"standard","name":"Standard"},{"value":"fixture-model","name":"Fixture model"}]},
			{"id":"effort","name":"Effort","category":"thought_level","type":"select","currentValue":"high","options":[{"value":"low","name":"Low"},{"value":"high","name":"High"}]}
		]}},"reply_to_last_request":true},
		{"expect_method":"session/prompt","expect_params":{"sessionId":"fixture-session","prompt":[{"type":"text","text":"paired first goal"}]}},
		{"mark_file":"goal-read"},
		{"wait_file":"release-first"},
		{"mark_file":"first-released"},
		{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"first"}}}}},
		{"wait_file":"release-second"},
		{"mark_file":"second-released"},
		{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" second"}}}}},
		{"write_frame":{"jsonrpc":"2.0","result":{"stopReason":"end_turn"}},"reply_to_last_request":true},
		{"mark_file":"turn-finished"},
		{"exit":0}
	]}`, cwd)
	if err := os.WriteFile(path, []byte(scenario), 0o600); err != nil {
		t.Fatal("Could not write the private agent scenario.")
	}
}

type sprintFiveScriptFrame struct {
	Version string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
	Params  struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind    string `json:"sessionUpdate"`
			Content struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
		} `json:"update"`
	} `json:"params"`
}

func testSprintFiveScript(t *testing.T) {
	dir := t.TempDir()
	agent := filepath.Join(dir, "scripted-agent")
	buildCtx, stopBuild := context.WithTimeout(t.Context(), 2*time.Minute)
	defer stopBuild()
	build := exec.CommandContext(buildCtx, "go", "build", "-o", agent, "../client/clienttest/testdata/scripted-agent")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if build.Run() != nil {
		t.Fatal("Could not build the scripted agent.")
	}
	checkout := filepath.Join(dir, "checkout")
	if os.Mkdir(checkout, 0o700) != nil {
		t.Fatal("Could not create the fixture checkout.")
	}
	path := filepath.Join(dir, "fixture-start.json")
	writeSprintFiveA1Scenario(t, path, checkout)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := exec.CommandContext(ctx, agent, path)
	cmd.Dir = checkout
	cmd.Env = []string{}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent input.")
	}
	defer stdin.Close()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent output.")
	}
	if cmd.Start() != nil {
		t.Fatal("Could not start the scripted agent.")
	}
	frames := make(chan []byte, 16)
	done := make(chan struct{})
	var processErr error
	go func() {
		scan := bufio.NewScanner(stdout)
		for scan.Scan() {
			select {
			case frames <- slices.Clone(scan.Bytes()):
			case <-ctx.Done():
			}
		}
		// Closing the pipe also lets a malformed oversized frame end the process.
		_ = stdout.Close()
		processErr = cmd.Wait()
		if processErr == nil {
			processErr = scan.Err()
		}
		close(frames)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		receive(t, done, "the scripted agent to exit")
	})
	next := func(t *testing.T) sprintFiveScriptFrame {
		t.Helper()
		var frame sprintFiveScriptFrame
		if raw := receive(t, frames, "the next scripted frame"); json.Unmarshal(raw, &frame) != nil ||
			frame.Version != "2.0" || frame.Error != nil {
			t.Fatal("The agent did not emit a valid scripted frame.")
		}
		return frame
	}

	encodedCheckout, err := json.Marshal(checkout)
	if err != nil {
		t.Fatal("Could not encode the fixture checkout input.")
	}
	for i, call := range []struct{ method, params, marker string }{
		{"initialize", `{"protocolVersion":1}`, "initialized"},
		{"session/new", `{"cwd":` + string(encodedCheckout) + `,"mcpServers":[]}`, "session-open"},
		{"session/set_config_option", `{"sessionId":"fixture-session","configId":"mode","value":"plan"}`, "mode-set"},
		{"session/set_config_option", `{"sessionId":"fixture-session","configId":"model","value":"fixture-model"}`, "model-set"},
		{"session/set_config_option", `{"sessionId":"fixture-session","configId":"effort","value":"high"}`, "effort-set"},
		{"session/prompt", `{"sessionId":"fixture-session","prompt":[{"type":"text","text":"paired first goal"}]}`, "goal-read"},
	} {
		id := fmt.Sprintf("request-%d", i+1)
		if _, err := fmt.Fprintf(stdin, "{\"jsonrpc\":\"2.0\",\"id\":%q,\"method\":%q,\"params\":%s}\n", id, call.method, call.params); err != nil {
			t.Fatal("Could not write the scripted request.")
		}
		waitForSprintFiveMarker(t, checkout, call.marker, done)
		if call.method != "session/prompt" {
			reply := next(t)
			requireSprintFiveScriptReply(t, reply, id)
			if call.method == "initialize" {
				var result struct {
					ProtocolVersion int `json:"protocolVersion"`
				}
				if json.Unmarshal(reply.Result, &result) != nil || result.ProtocolVersion != 1 {
					t.Fatal("The scripted agent did not negotiate protocol version 1.")
				}
			}
		}
	}
	if stdin.Close() != nil {
		t.Fatal("Could not close the scripted agent input after its one goal.")
	}

	for _, stage := range []struct{ release, marker, text string }{
		{"release-first", "first-released", "first"},
		{"release-second", "second-released", " second"},
	} {
		requireSprintFiveBarrier(t, frames, checkout, stage.marker)
		if os.WriteFile(filepath.Join(checkout, stage.release), nil, 0o600) != nil {
			t.Fatal("Could not release the scripted answer stage.")
		}
		waitForSprintFiveMarker(t, checkout, stage.marker, done)
		frame := next(t)
		if frame.Method != "session/update" || frame.ID != nil || frame.Result != nil ||
			frame.Params.SessionID != "fixture-session" || frame.Params.Update.Kind != "agent_message_chunk" ||
			frame.Params.Update.Content.Type != "text" || frame.Params.Update.Content.Text != stage.text {
			t.Fatalf("The agent did not emit the exact answer piece after %s.", stage.release)
		}
	}
	reply := next(t)
	requireSprintFiveScriptReply(t, reply, "request-6")
	var result struct {
		StopReason string `json:"stopReason"`
	}
	if json.Unmarshal(reply.Result, &result) != nil || result.StopReason != "end_turn" {
		t.Fatal("The scripted turn did not end after its second answer piece.")
	}
	waitForSprintFiveMarker(t, checkout, "turn-finished", done)
	receive(t, done, "the scripted agent to finish")
	if processErr != nil {
		t.Fatal("The scripted agent did not exit successfully.")
	}
	if _, more := <-frames; more {
		t.Fatal("The scripted agent emitted another frame after its terminal reply.")
	}
}

func requireSprintFiveScriptReply(t *testing.T, frame sprintFiveScriptFrame, id string) {
	t.Helper()
	var got string
	if json.Unmarshal(frame.ID, &got) != nil || got != id || frame.Method != "" || frame.Result == nil {
		t.Fatal("The scripted agent did not echo the request identifier in its reply.")
	}
}

func waitForSprintFiveMarker(t *testing.T, directory, marker string, done <-chan struct{}) {
	t.Helper()
	waitFor(t, 5*time.Second, "the scripted marker "+marker, func() bool {
		_, err := os.Stat(filepath.Join(directory, marker))
		if err == nil {
			return true
		}
		select {
		case <-done:
			t.Fatalf("The scripted agent exited before writing %s.", marker)
		default:
		}
		return false
	})
}

func requireSprintFiveBarrier(t *testing.T, frames <-chan []byte, directory, marker string) {
	t.Helper()
	// Let an early frame or process exit end the observation immediately.
	deadline := time.NewTimer(150 * time.Millisecond)
	defer deadline.Stop()
	select {
	case <-frames:
		t.Fatalf("The scripted agent emitted a frame or exited before the release for %s.", marker)
	case <-deadline.C:
	}
	if _, err := os.Stat(filepath.Join(directory, marker)); !os.IsNotExist(err) {
		t.Fatalf("The script acknowledged %s before its release.", marker)
	}
}

// The Sprint 5 trace records only correlation fields. The existing trace supplies
// the Hello, command outcomes, watermarks and the separate send order.
type sprintFiveRelayObservation struct {
	welcomeRevision uint32
	commands        []sprintFiveRelayCommand
	reports         []sprintFiveRelayReport
}

type sprintFiveRelayCommand struct {
	kind             string
	commandID        string
	attempt          uint32
	agentID, startID string
	turn             uint64
}

type sprintFiveRelayReport struct {
	kind             string
	number           uint64
	agentID, startID string
	runID, sessionID string
	turn             uint64
	itemID           string
	turnOutcome      linkv1.TurnOutcome
}

// recordSprintFiveRequest is a stub of the test writer.
func (l *relayLeg) recordSprintFiveRequest(frame *linkv1.OpenRequest) {
	event := frame.GetEvent()
	if event == nil {
		return
	}

	report := sprintFiveRelayReport{number: event.GetNumber()}
	switch payload := event.GetReport().(type) {
	case *linkv1.Event_AgentStarted:
		started := payload.AgentStarted
		report.kind = "agent_started"
		report.agentID, report.startID, report.runID = started.GetAgentId(), started.GetStartId(), started.GetRunId()
		report.sessionID = started.GetSessionId()
	case *linkv1.Event_AgentStartFailed:
		failed := payload.AgentStartFailed
		report.kind = "agent_start_failed"
		report.agentID, report.startID, report.runID = failed.GetAgentId(), failed.GetStartId(), failed.GetRunId()
	case *linkv1.Event_ThreadOutput:
		output := payload.ThreadOutput
		report.kind = "thread_output"
		report.agentID, report.startID, report.runID = output.GetAgentId(), output.GetStartId(), output.GetRunId()
		report.turn, report.itemID = output.GetTurn(), output.GetItemId()
	case *linkv1.Event_TurnEnded:
		ended := payload.TurnEnded
		report.kind = "turn_ended"
		report.agentID, report.startID, report.runID = ended.GetAgentId(), ended.GetStartId(), ended.GetRunId()
		report.turn, report.turnOutcome = ended.GetTurn(), ended.GetOutcome()
	case *linkv1.Event_AgentEnded:
		ended := payload.AgentEnded
		report.kind = "agent_ended"
		report.agentID, report.startID, report.runID = ended.GetAgentId(), ended.GetStartId(), ended.GetRunId()
	case *linkv1.Event_AgentStarts:
		report.kind = "agent_starts"
	default:
		return
	}
	l.sprintFiveTrace.reports = append(l.sprintFiveTrace.reports, report)
}

// recordSprintFiveReply is a stub of the test writer.
func (l *relayLeg) recordSprintFiveReply(frame *linkv1.OpenResponse) {
	if welcome := frame.GetWelcome(); welcome != nil {
		l.sprintFiveTrace.welcomeRevision = welcome.GetLinkRevision()
		return
	}
	command := frame.GetCommand()
	if command == nil {
		return
	}

	delivery := sprintFiveRelayCommand{commandID: command.GetId(), attempt: command.GetAttempt()}
	switch action := command.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		delivery.kind = "start_agent"
		delivery.agentID, delivery.startID = action.StartAgent.GetAgentId(), delivery.commandID
	case *linkv1.Command_Prompt:
		delivery.kind = "prompt"
		delivery.agentID, delivery.startID = action.Prompt.GetAgentId(), action.Prompt.GetStartId()
		delivery.turn = action.Prompt.GetTurn()
	case *linkv1.Command_CancelTurn:
		delivery.kind = "cancel_turn"
		delivery.agentID, delivery.startID = action.CancelTurn.GetAgentId(), action.CancelTurn.GetStartId()
		delivery.turn = action.CancelTurn.GetTurn()
	case *linkv1.Command_StopAgent:
		delivery.kind = "stop_agent"
		delivery.agentID, delivery.startID = action.StopAgent.GetAgentId(), action.StopAgent.GetStartId()
	default:
		return
	}
	l.sprintFiveTrace.commands = append(l.sprintFiveTrace.commands, delivery)
}

// observeSprintFive is a stub of the test writer.
func (l *relayLeg) observeSprintFive() sprintFiveRelayObservation {
	l.mu.Lock()
	defer l.mu.Unlock()
	trace := l.sprintFiveTrace
	trace.commands = slices.Clone(trace.commands)
	trace.reports = slices.Clone(trace.reports)
	return trace
}

type sprintFiveFixturePeer struct {
	relayControlPeer
	welcome *linkv1.Welcome
}

func (p *sprintFiveFixturePeer) Open(ctx context.Context, stream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
	// The loopback peer supplies frames for the relay. It does no link admission.
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	select {
	case p.arrived <- first:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Welcome{Welcome: p.welcome}}); err != nil {
		return err
	}
	if err := stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Command{Command: p.command}}); err != nil {
		return err
	}
	return p.relayControlPeer.Open(ctx, stream)
}

func testSprintFiveRelayHold(t *testing.T, cancel bool) {
	const (
		machineID = "10000000-0000-4000-8000-000000000001"
		runID     = "10000000-0000-4000-8000-000000000002"
		startID   = "10000000-0000-4000-8000-000000000003"
		agentID   = "10000000-0000-4000-8000-000000000004"
		sessionID = "fixture-session"
		itemID    = "fixture-item"
	)
	const finished = linkv1.TurnOutcome_TURN_OUTCOME_FINISHED
	revision := uint32(2)
	if cancel {
		revision = 3
	}
	fixtureTime := time.Unix(1_800_000_000, 0)
	hello := pairedHello(&linkv1.Hello{MachineId: machineID, RunId: runID, LinkRevision: revision,
		FirstEventNumber: 8, AcknowledgedEventNumber: 7, LastEventNumber: 10})
	welcome := &linkv1.Welcome{LinkRevision: revision, LastEventNumber: 7, State: &linkv1.MachineState{Revision: 19}, ServerTime: timestamppb.New(fixtureTime)}
	command := &linkv1.Command{Id: startID, Attempt: 3, ExpiresAt: timestamppb.New(fixtureTime.Add(5 * time.Minute)),
		Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
			AgentId: agentID, Harness: "claude", ResolvedPath: t.TempDir(), Goal: "paired first goal",
		}}}
	events := []*linkv1.Event{
		{Number: 8, HappenedAt: timestamppb.New(fixtureTime), Report: &linkv1.Event_AgentStarted{AgentStarted: &linkv1.AgentStarted{
			AgentId: agentID, StartId: startID, RunId: runID, SessionId: sessionID,
		}}},
		{Number: 9, HappenedAt: timestamppb.New(fixtureTime), Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
			AgentId: agentID, StartId: startID, RunId: runID, Turn: 1, ItemId: itemID,
			Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_AGENT,
			Part: &linkv1.ThreadOutput_Text{Text: &linkv1.OutputText{Text: "first"}},
		}}},
		{Number: 10, HappenedAt: timestamppb.New(fixtureTime), Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
			AgentId: agentID, StartId: startID, RunId: runID, Turn: 1, Outcome: finished,
		}}},
		{Number: 11, HappenedAt: timestamppb.New(fixtureTime), Report: &linkv1.Event_AgentStarts{AgentStarts: &linkv1.AgentStarts{
			Starts: []*linkv1.HeldAgentStart{{AgentId: agentID, StartId: startID, RunId: runID, ProcessAlive: true}},
		}}},
	}
	release, held := make(chan struct{}), make(chan struct{})
	var selected atomic.Bool
	peer := &sprintFiveFixturePeer{
		relayControlPeer: relayControlPeer{command: command, arrived: make(chan *linkv1.OpenRequest, 16)},
		welcome:          welcome,
	}
	_, handler := linkv1connect.NewLinkServiceHandler(peer)
	upstream := httptest.NewUnstartedServer(handler)
	upstream.Config.Protocols = new(http.Protocols)
	upstream.Config.Protocols.SetUnencryptedHTTP2(true)
	upstream.Start()
	t.Cleanup(upstream.Close)
	transport := &http.Transport{Protocols: upstream.Config.Protocols}
	t.Cleanup(transport.CloseIdleConnections)
	httpClient := &http.Client{Transport: transport}
	r := startRelayWithControls(t, linkv1connect.NewLinkServiceClient(httpClient, upstream.URL), relayControls{
		holdEvent: func(number uint64) <-chan struct{} {
			if number != 8 || selected.Swap(true) {
				return nil
			}
			close(held)
			return release
		},
	})
	client := linkv1connect.NewLinkServiceClient(httpClient, r.address)
	open := func(t *testing.T) (*connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse], *relayLeg) {
		t.Helper()
		stream := openPairedStream(t, client)
		sendPairedFrame(t, stream, hello)
		leg := receive(t, r.legs, "the relay leg")
		if !proto.Equal(receive(t, peer.arrived, "the upstream Hello"), hello) {
			t.Fatal("The upstream peer did not receive the exact Hello.")
		}
		if !proto.Equal(receivePairedFrame(t, stream).GetWelcome(), welcome) ||
			!proto.Equal(receivePairedFrame(t, stream).GetCommand(), command) {
			t.Fatal("The downstream peer did not receive the expected Welcome and start command.")
		}
		return stream, leg
	}
	heartbeat := func(t *testing.T, stream *connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse]) {
		t.Helper()
		sendPairedFrame(t, stream, &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Heartbeat{Heartbeat: &linkv1.Heartbeat{}}})
		if receive(t, peer.arrived, "the upstream heartbeat").GetHeartbeat() == nil ||
			receivePairedFrame(t, stream).GetHeartbeatAck() == nil {
			t.Fatal("A numbered report crossed the relay before the heartbeat fence.")
		}
	}
	readEvents := func(t *testing.T, stream *connect.BidiStreamForClient[linkv1.OpenRequest, linkv1.OpenResponse]) {
		t.Helper()
		for _, event := range events {
			got := receive(t, peer.arrived, "the next upstream numbered report").GetEvent()
			if !proto.Equal(got, event) {
				t.Fatalf("The upstream relay sent the wrong report or order at event %d.", event.GetNumber())
			}
			if receivePairedFrame(t, stream).GetEventAck().GetThrough() != event.GetNumber() {
				t.Fatalf("The downstream relay missed the acknowledgement of event %d.", event.GetNumber())
			}
		}
		heartbeat(t, stream)
	}

	stream, leg := open(t)
	sendPairedFrame(t, stream, pairedEvent(events[0]))
	receive(t, held, "the selected numbered event to reach its hold")
	for _, event := range events[1:] {
		sendPairedFrame(t, stream, pairedEvent(event))
	}
	result := pairedResult(startID, 3, 10)
	sendPairedFrame(t, stream, result)
	if !proto.Equal(receive(t, peer.arrived, "the upstream result while the reports are held"), result) {
		t.Fatal("The held report or its numbered suffix crossed ahead of the result.")
	}
	heartbeat(t, stream)

	if cancel {
		leg.cut()
		receive(t, leg.requestsDone, "the cancelled request relay to stop with its gate closed")
		receive(t, leg.repliesDone, "the cancelled reply relay to stop")
		close(release)
		next, _ := open(t)
		for _, event := range events {
			sendPairedFrame(t, next, pairedEvent(event))
		}
		readEvents(t, next)
		if slices.ContainsFunc(leg.observe().sends, func(send frameSend) bool { return send.kind == "event" }) {
			t.Fatal("The cancelled relay attempted to send a held report.")
		}
	} else {
		close(release)
		readEvents(t, stream)
		forwarded := slices.DeleteFunc(leg.observe().sends, func(send frameSend) bool {
			return send.kind != "event" && send.kind != "result"
		})
		if want := []frameSend{
			{kind: "result", number: 10, commandID: startID, attempt: 3},
			{kind: "event", number: 8}, {kind: "event", number: 9}, {kind: "event", number: 10}, {kind: "event", number: 11},
		}; !slices.Equal(forwarded, want) {
			t.Fatal("The relay send trace lost the result or the ordered numbered suffix.")
		}
	}

	trace := leg.observe()
	if trace.hello != (helloObservation{machineID, runID, revision, 8}) ||
		trace.acknowledgedEventNumber != 7 || trace.lastEventNumber != 10 || trace.mark != 7 ||
		!slices.Equal(trace.results, []noticeResult{{startID, 3, commandDone, 10}}) {
		t.Fatal("The relay lost the actual Hello range, Welcome mark or command result watermark.")
	}
	observed := leg.observeSprintFive()
	if !slices.Equal(observed.reports, []sprintFiveRelayReport{
		{kind: "agent_started", number: 8, agentID: agentID, startID: startID, runID: runID, sessionID: sessionID},
		{kind: "thread_output", number: 9, agentID: agentID, startID: startID, runID: runID, turn: 1, itemID: itemID},
		{kind: "turn_ended", number: 10, agentID: agentID, startID: startID, runID: runID, turn: 1, turnOutcome: finished},
		{kind: "agent_starts", number: 11},
	}) {
		t.Error("The relay did not observe the matching AgentStarted, ThreadOutput, TurnEnded and AgentStarts receipts in wire order.")
	}
	if observed.welcomeRevision != revision || !slices.Equal(observed.commands, []sprintFiveRelayCommand{
		{kind: "start_agent", commandID: startID, attempt: 3, agentID: agentID, startID: startID},
	}) {
		t.Error("The relay lost the Welcome link revision or the exact start command identity.")
	}
}
