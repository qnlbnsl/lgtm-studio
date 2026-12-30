package linktest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

// The relay of the paired checks forwards the two calls beside the stream of revision 4 to the
// server, with the runner's connection token, and keeps each call for the checks of sprint 7.
// Before sprint 7 the relay answered both calls itself with `unimplemented`, through its embedded
// handler. The server answers `unimplemented` too while no part registers for a call, so the
// checks of earlier sprints see the same code.

const sprintSevenTokenHeader = "Lgtm-Link-Token"

// sprintSevenSideCall is one call beside the stream as the relay forwarded it.
type sprintSevenSideCall struct {
	method  string
	token   string
	request proto.Message
	reply   proto.Message
	code    connect.Code
	message string
	failed  bool
}

type sprintSevenSideLog struct {
	mu    sync.Mutex
	calls []sprintSevenSideCall
	// hold may keep a tool call back before the server receives it.
	hold func(*linkv1.CallToolRequest)
	// lose reports whether the runner loses the server's reply to a tool call.
	lose func(*linkv1.CallToolRequest) bool
}

// sprintSevenSides keeps the log of each relay. The relay's own fields belong to the relay's file.
var sprintSevenSides sync.Map

func (r *relay) sideLog() *sprintSevenSideLog {
	log, _ := sprintSevenSides.LoadOrStore(r, new(sprintSevenSideLog))
	return log.(*sprintSevenSideLog)
}

func (r *relay) sideCalls() []sprintSevenSideCall {
	log := r.sideLog()
	log.mu.Lock()
	defer log.mu.Unlock()
	return slices.Clone(log.calls)
}

func (r *relay) keepSideCall(method, token string, request, reply proto.Message, err error) {
	call := sprintSevenSideCall{method: method, token: token, request: proto.Clone(request)}
	if err != nil {
		call.failed, call.code = true, connect.CodeOf(err)
		var rpc *connect.Error
		if errors.As(err, &rpc) {
			call.message = rpc.Message()
		}
	} else {
		call.reply = proto.Clone(reply)
	}
	log := r.sideLog()
	log.mu.Lock()
	log.calls = append(log.calls, call)
	log.mu.Unlock()
}

func (r *relay) GetStartInstructions(ctx context.Context, call *connect.Request[linkv1.GetStartInstructionsRequest]) (*connect.Response[linkv1.GetStartInstructionsResponse], error) {
	token := call.Header().Get(sprintSevenTokenHeader)
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, token)
	reply, err := r.upstream.GetStartInstructions(ctx, forward)
	if err != nil {
		r.keepSideCall("GetStartInstructions", token, call.Msg, nil, err)
		return nil, err
	}
	r.keepSideCall("GetStartInstructions", token, call.Msg, reply.Msg, nil)
	return connect.NewResponse(reply.Msg), nil
}

func (r *relay) CallTool(ctx context.Context, call *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
	token := call.Header().Get(sprintSevenTokenHeader)
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, token)
	log := r.sideLog()
	log.mu.Lock()
	hold, lose := log.hold, log.lose
	log.mu.Unlock()
	if hold != nil {
		// A call that is already on its way reaches the server also when the runner gave it up.
		hold(call.Msg)
		ctx = context.WithoutCancel(ctx)
	}
	reply, err := r.upstream.CallTool(ctx, forward)
	if err != nil {
		r.keepSideCall("CallTool", token, call.Msg, nil, err)
		return nil, err
	}
	r.keepSideCall("CallTool", token, call.Msg, reply.Msg, nil)
	if lose != nil && lose(call.Msg) {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("The reply was lost."))
	}
	return connect.NewResponse(reply.Msg), nil
}

// sprintSevenSidePeer stands for the server behind the relay. It answers each call beside the
// stream and keeps the token that it received.
type sprintSevenSidePeer struct {
	linkv1connect.UnimplementedLinkServiceHandler
	mu     sync.Mutex
	tokens []string
}

func (p *sprintSevenSidePeer) GetStartInstructions(_ context.Context, call *connect.Request[linkv1.GetStartInstructionsRequest]) (*connect.Response[linkv1.GetStartInstructionsResponse], error) {
	p.mu.Lock()
	p.tokens = append(p.tokens, call.Header().Get(sprintSevenTokenHeader))
	p.mu.Unlock()
	return connect.NewResponse(&linkv1.GetStartInstructionsResponse{Text: "instructions of " + call.Msg.GetStartId()}), nil
}

func (p *sprintSevenSidePeer) CallTool(_ context.Context, call *connect.Request[linkv1.CallToolRequest]) (*connect.Response[linkv1.CallToolResponse], error) {
	p.mu.Lock()
	p.tokens = append(p.tokens, call.Header().Get(sprintSevenTokenHeader))
	p.mu.Unlock()
	return nil, connect.NewError(connect.CodeUnauthenticated, errors.New("the token is not current"))
}

// TestSprintSevenRelaySideCalls proves that the relay of the paired checks forwards both calls
// beside the stream with the runner's token, returns the server's answer and code, and keeps each
// call. It needs no database.
func TestSprintSevenRelaySideCalls(t *testing.T) {
	t.Parallel()
	peer := new(sprintSevenSidePeer)
	_, handler := linkv1connect.NewLinkServiceHandler(peer)
	upstream := httptest.NewUnstartedServer(handler)
	upstream.Config.Protocols = new(http.Protocols)
	upstream.Config.Protocols.SetUnencryptedHTTP2(true)
	upstream.Start()
	t.Cleanup(upstream.Close)
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	client := &http.Client{Transport: &http.Transport{Protocols: protocols}}
	r := startRelay(t, linkv1connect.NewLinkServiceClient(client, upstream.URL))
	link := linkv1connect.NewLinkServiceClient(client, r.address)

	instructions := connect.NewRequest(&linkv1.GetStartInstructionsRequest{AgentId: "agent", StartId: "start"})
	instructions.Header().Set(sprintSevenTokenHeader, "first-token")
	reply, err := link.GetStartInstructions(t.Context(), instructions)
	if err != nil || reply.Msg.GetText() != "instructions of start" {
		t.Fatalf("The relay did not return the server's instructions (%s).", sprintSevenErr(err))
	}
	tool := connect.NewRequest(&linkv1.CallToolRequest{AgentId: "agent", CallId: "call",
		Tool: &linkv1.CallToolRequest_ListWorkers{ListWorkers: &linkv1.ListWorkersRequest{}}})
	tool.Header().Set(sprintSevenTokenHeader, "second-token")
	if _, err := link.CallTool(t.Context(), tool); connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("The relay returned %s for a refused tool call, want the server's unauthenticated.", sprintSevenErr(err))
	}
	peer.mu.Lock()
	tokens := slices.Clone(peer.tokens)
	peer.mu.Unlock()
	if !slices.Equal(tokens, []string{"first-token", "second-token"}) {
		t.Fatalf("The server received the tokens %v.", tokens)
	}
	calls := r.sideCalls()
	if len(calls) != 2 || calls[0].method != "GetStartInstructions" || calls[0].failed || calls[0].token != "first-token" ||
		calls[1].method != "CallTool" || !calls[1].failed || calls[1].code != connect.CodeUnauthenticated ||
		calls[1].message != "the token is not current" || calls[1].request.(*linkv1.CallToolRequest).GetCallId() != "call" {
		t.Fatal("The relay did not keep both calls with their tokens and outcomes.")
	}
}
