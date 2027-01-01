package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

const (
	revisionFourAgent = "019abcde-0001-7000-8000-000000000001"
	revisionFourStart = "019abcde-0002-7000-8000-000000000002"
	revisionFourRun   = "019abcde-0003-7000-8000-000000000003"
	revisionFourItem  = "019abcde-0004-7000-8000-000000000004"
)

func TestRevisionFourCommands(t *testing.T) {
	t.Parallel()
	t.Run("StartFieldsSurviveCleaning", func(t *testing.T) {
		t.Parallel()
		start := &linkv1.StartAgent{
			AgentId: revisionFourAgent, Harness: "claude", ResolvedPath: "/fixture/checkout",
			Goal: "Continue the work.", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			ResumeSessionId: proto.String("saved-session"), ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
			InstructionsSha256: bytes.Repeat([]byte{42}, sha256.Size),
			SharedClaimAgentId: proto.String(revisionFourItem),
		}
		for _, start := range []*linkv1.StartAgent{start, {
			AgentId: revisionFourAgent, Harness: "claude", ResolvedPath: "/fixture/checkout",
			Goal: "Work on the branch.", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
			WorktreeBranch: proto.String("work/topic"),
		}} {
			action := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
			_, clean, err := commandAction(sprintFiveActionInput(action))
			if err != nil || !proto.Equal(clean, action) {
				t.Fatalf("The outbox lost revision 4 start fields: %v.", err)
			}
		}
		start.InstructionsSha256 = []byte{42}
		_, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}})
		if !errors.Is(err, ErrInvalidMessage) {
			t.Error("The outbox accepted an invalid instructions hash.")
		}
	})
	t.Run("StartPointAndToolSetAreChecked", func(t *testing.T) {
		t.Parallel()
		worktree := func() *linkv1.StartAgent {
			return &linkv1.StartAgent{
				AgentId: revisionFourAgent, Harness: "claude", ResolvedPath: "/fixture/checkout",
				Goal: "Work on the branch.", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
				WorktreeBranch: proto.String("work/topic"), WorktreeStartPoint: proto.String("release/1"),
				ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY,
			}
		}
		for _, point := range []string{"release/1", "0123456789abcdef0123456789abcdef01234567"} {
			start := worktree()
			start.WorktreeStartPoint = proto.String(point)
			action := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
			if _, clean, err := commandAction(sprintFiveActionInput(action)); err != nil || !proto.Equal(clean, action) {
				t.Fatalf("The outbox refused or changed the start point %q: %v.", point, err)
			}
		}
		for _, point := range []string{"", "a..b", "-main", "main.lock", "has space", strings.Repeat("b", 256)} {
			start := worktree()
			start.WorktreeStartPoint = proto.String(point)
			if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}); !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("The outbox accepted the start point %q.", point)
			}
		}
		for _, set := range []linkv1.AgentToolSet{-1, linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT + 1} {
			start := worktree()
			start.ToolSet = set
			if _, _, err := commandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}); !errors.Is(err, ErrInvalidMessage) {
				t.Errorf("The outbox accepted the tool set %d.", set)
			}
		}
	})
	t.Run("SteerKeepsItsTarget", func(t *testing.T) {
		t.Parallel()
		steer := &linkv1.Steer{AgentId: revisionFourAgent, StartId: revisionFourStart, Turn: 3, Item: 5, Text: " Keep this text. "}
		action := &linkv1.Command{Action: &linkv1.Command_Steer{Steer: steer}}
		kind, clean, err := commandAction(sprintFiveActionInput(action))
		if err != nil || kind != "steer" || !proto.Equal(clean, action) {
			t.Fatalf("The outbox changed or refused a valid steering command: %v.", err)
		}
		steer.Item = 0
		if _, _, err := commandAction(action); !errors.Is(err, ErrInvalidMessage) {
			t.Error("The outbox accepted a steering command without an item number.")
		}
	})
}

func TestRevisionFourReportRoutes(t *testing.T) {
	t.Parallel()
	delivery := &linkv1.Event{Report: &linkv1.Event_MessageDelivered{MessageDelivered: &linkv1.MessageDelivered{
		AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun, Item: 5,
		Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN,
	}}}
	piece := &linkv1.OutputToolOutput{Position: (1 << 20) - 3, Text: "end"}
	output := &linkv1.Event{Report: &linkv1.Event_ThreadOutput{ThreadOutput: &linkv1.ThreadOutput{
		AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun, ItemId: revisionFourItem, Turn: 3,
		Kind: linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOL_OUTPUT,
		Part: &linkv1.ThreadOutput_ToolOutput{ToolOutput: piece},
	}}}
	ended := &linkv1.AgentEnded{AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun}
	failed := &linkv1.AgentStartFailed{AgentId: revisionFourAgent, StartId: revisionFourStart, RunId: revisionFourRun}
	for _, reason := range []linkv1.AgentReportReason{
		linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED,
	} {
		ended.Reason = reason
		if got := ordinaryReportKind(&linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: ended}}); got != ReportAgentEnded {
			t.Errorf("An end with reason %s was routed to %q.", reason, got)
		}
	}
	for _, reason := range []linkv1.AgentReportReason{
		linkv1.AgentReportReason_AGENT_REPORT_REASON_SESSION_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_INSTRUCTIONS_MISSING,
		linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED,
	} {
		failed.Reason = reason
		if got := ordinaryReportKind(&linkv1.Event{Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: failed}}); got != ReportAgentStartFailed {
			t.Errorf("A start failure with reason %s was routed to %q.", reason, got)
		}
	}
	if got := ordinaryReportKind(delivery); got != "message_delivered" {
		t.Errorf("MessageDelivered was routed to %q.", got)
	}
	delivery.GetMessageDelivered().Outcome = 0
	if ordinaryReportKind(delivery) != "" {
		t.Error("A message delivery without an outcome would reach Agents.")
	}
	if got := ordinaryReportKind(output); got != ReportThreadOutput {
		t.Errorf("The final tool output piece was routed to %q.", got)
	}
	piece.Text += "!"
	if ordinaryReportKind(output) != "" {
		t.Error("A piece past the one mebibyte output limit would reach Agents.")
	}
	tool := &linkv1.OutputTool{Revision: 1, Status: linkv1.ToolStatus_TOOL_STATUS_COMPLETED, Preview: strings.Repeat("a", 2049)}
	output.GetThreadOutput().Kind = linkv1.ThreadOutputKind_THREAD_OUTPUT_KIND_TOOLS
	output.GetThreadOutput().Part = &linkv1.ThreadOutput_Tool{Tool: tool}
	if ordinaryReportKind(output) != "" {
		t.Error("A tool revision with a preview above its byte limit would reach Agents.")
	}
}

func TestRevisionFourUnaryCalls(t *testing.T) {
	t.Parallel()
	f := newHandshakeFixture(t, handshakeFixtureOptions{})
	unary := f.route()
	client := f.wire(t, handshakeWireOptions{wrap: func(open http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == linkv1connect.LinkServiceOpenProcedure {
				open.ServeHTTP(w, req)
				return
			}
			unary.ServeHTTP(w, req)
		})
	}})
	machine, key := f.register(t, "unary fixture")
	f.approve(t, machine.ID)
	const instructionText = "Write the requested change."
	registerSprintFiveTestParts(t, f.state, PartHooks{
		GetStartInstructions: func(_ context.Context, _ *store.Tx, machineID string, request *linkv1.GetStartInstructionsRequest) (*linkv1.GetStartInstructionsResponse, error) {
			if machineID != machine.ID || request.GetStartId() != revisionFourStart {
				return nil, connect.NewError(connect.CodeInternal, errors.New("The instructions handler received the wrong start."))
			}
			return &linkv1.GetStartInstructionsResponse{Text: instructionText}, nil
		},
	})
	open := func(nonce byte) string {
		peer := startHandshake(t, client, nil)
		hello := helloFrame(machine.ID, LinkRevision, nonce)
		sendHandshake(t, peer, hello)
		challenge := requireChallenge(t, peer, f.serverKey, hello.GetHello())
		sendHandshake(t, peer, proofFrame(key, hello.GetHello(), challenge))
		welcome := requireWelcome(t, peer)
		if welcome.GetLinkRevision() != 10 {
			t.Errorf("Welcome announced revision %d. Want 10.", welcome.GetLinkRevision())
		}
		if !validConnectionToken(welcome.GetConnectionToken()) {
			t.Fatal("The approved machine received no valid connection token.")
		}
		return welcome.GetConnectionToken()
	}
	tool := func(token, agentID, runID string) error {
		req := connect.NewRequest(&linkv1.CallToolRequest{
			AgentId: agentID, StartId: revisionFourStart, RunId: runID, CallId: revisionFourItem,
			Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}},
		})
		req.Header().Set("Lgtm-Link-Token", token)
		_, err := client.CallTool(t.Context(), req)
		return err
	}
	instructions := func(token string) (string, error) {
		req := connect.NewRequest(&linkv1.GetStartInstructionsRequest{AgentId: revisionFourAgent, StartId: revisionFourStart})
		req.Header().Set("Lgtm-Link-Token", token)
		reply, err := client.GetStartInstructions(t.Context(), req)
		if err != nil {
			return "", err
		}
		return reply.Msg.GetText(), nil
	}
	requireCode := func(err error, want connect.Code) {
		t.Helper()
		if got := connect.CodeOf(err); got != want {
			t.Errorf("The unary call returned %v. Want %v.", err, want)
		}
	}
	token := open(1)
	run := storetest.Scalar[string](t, f.obs, "SELECT admitted_run_id FROM link_machines WHERE machine_id = $1", machine.ID)
	storetest.Exec(t, f.obs, "CREATE TABLE agents (id text PRIMARY KEY, machine_id text, state text, start_id text, run_id text)")
	storetest.Exec(t, f.obs, "INSERT INTO agents VALUES ($1, $2, 'starting', $3, NULL)", revisionFourAgent, machine.ID, revisionFourStart)
	requireCode(tool("", "", run), connect.CodeUnauthenticated)
	requireCode(tool(token, "", run), connect.CodeInvalidArgument)
	requireCode(tool(token, revisionFourItem, run), connect.CodeFailedPrecondition)
	requireCode(tool(token, revisionFourAgent, revisionFourRun), connect.CodeFailedPrecondition)
	requireCode(tool(token, revisionFourAgent, run), connect.CodeUnavailable)
	_, err := instructions(token)
	requireCode(err, connect.CodeFailedPrecondition)
	hash := sha256.Sum256([]byte(instructionText))
	storetest.Exec(t, f.obs, "INSERT INTO link_start_instructions VALUES ($1, $2, $3, $4)", machine.ID, revisionFourAgent, revisionFourStart, hash[:])
	if text, err := instructions(token); err != nil || text != instructionText {
		t.Fatalf("The current start could not fetch its instructions before AgentStarted: %v.", err)
	}
	storetest.Exec(t, f.obs, "UPDATE agents SET state = 'working', run_id = $1", run)
	requireCode(tool(token, revisionFourAgent, run), connect.CodeUnimplemented)
	storetest.Exec(t, f.obs, "UPDATE agents SET state = 'failed'")
	requireCode(tool(token, revisionFourAgent, run), connect.CodeFailedPrecondition)
	fresh := open(1)
	requireCode(tool(token, revisionFourAgent, run), connect.CodeUnauthenticated)
	_, err = instructions(token)
	requireCode(err, connect.CodeUnauthenticated)
	_, err = instructions(fresh)
	requireCode(err, connect.CodeFailedPrecondition)
}

func TestRevisionFourSteerSettlement(t *testing.T) {
	t.Parallel()
	f := newServerStreamFixture(t, handshakeFixtureOptions{})
	f.svc.streaming.options.Commands = f.state
	agents, projects := sprintFiveRegistrationParts()
	steer := &linkv1.Steer{AgentId: revisionFourAgent, StartId: revisionFourStart, Turn: 3, Item: 5, Text: "Keep this message."}
	settled := make(chan Settlement, 1)
	agents.CommandSettled["steer"] = func(_ context.Context, _ *store.Tx, result Settlement) error {
		settled <- result
		return nil
	}
	applied := make(chan *linkv1.MessageDelivered, 1)
	agents.ReportApplied["message_delivered"] = func(_ context.Context, _ *store.Tx, _ string, event *linkv1.Event) error {
		applied <- event.GetMessageDelivered()
		return nil
	}
	registerSprintFiveTestParts(t, f.state, agents, projects)
	machine, peer := openSprintFiveActionPeer(t, f)
	id := enqueueSprintFiveAction(t, f, machine.ID, sprintFiveActionCase{
		label: "steer", ttl: time.Minute, action: &linkv1.Command{Action: &linkv1.Command_Steer{Steer: steer}},
	})
	frame, err := peer.Receive()
	command := frame.GetCommand()
	if err != nil || command.GetId() != id || !proto.Equal(command.GetSteer(), steer) {
		t.Fatalf("The stream did not deliver the stored steering command: %v.", err)
	}
	waitIntegrationDispatch(t, f.presenceFixture, claimFixtureRow{id: id}, f.current(t, machine.ID).StreamID, int(command.GetAttempt()))
	result := commandResult(id, command.GetAttempt(), linkv1.CommandOutcome_COMMAND_OUTCOME_DONE)
	result.LastEventNumber = 2
	sendJoinedResult(t, peer, result)
	delivery := &linkv1.MessageDelivered{
		AgentId: steer.AgentId, StartId: steer.StartId, RunId: machine.ID, Item: steer.Item,
		Outcome: linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED,
	}
	sendHandshake(t, peer, eventFrame(&linkv1.Event{
		Number: 2, HappenedAt: timestamppb.Now(),
		Report: &linkv1.Event_MessageDelivered{MessageDelivered: delivery},
	}))
	requireEventAck(t, peer, 2)
	select {
	case report := <-applied:
		if !proto.Equal(report, delivery) {
			t.Fatal("The report owner did not receive the original message delivery.")
		}
	default:
		t.Fatal("The server acknowledged message delivery before its owner applied it.")
	}
	select {
	case observed := <-settled:
		if observed.Outcome != OutcomeDone || !proto.Equal(observed.Command.GetSteer(), steer) {
			t.Fatal("The settlement owner did not receive the original command and result.")
		}
	default:
		t.Fatal("The server acknowledged the report without applying its covered command result.")
	}
}
