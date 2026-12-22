package linktest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
)

type serveRelayPeer struct {
	linkv1connect.UnimplementedLinkServiceHandler
}

func (serveRelayPeer) Serve(_ context.Context, stream *connect.BidiStream[linkv1.ServeRequest, linkv1.ServeResponse]) error {
	if stream.RequestHeader().Get(sprintSevenTokenHeader) != "fixture-token" {
		return connect.NewError(connect.CodeUnauthenticated, errors.New("The relay did not forward the token."))
	}
	first, err := stream.Receive()
	if err != nil || first.GetOpen() == nil {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("The relay did not forward ServeOpen."))
	}
	if err := stream.Send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Call{Call: &linkv1.MachineCall{
		CallId: "git-status", Kind: &linkv1.MachineCall_GitStatus{GitStatus: &linkv1.GitStatus{}},
	}}}); err != nil {
		return err
	}
	reply, err := stream.Receive()
	if err != nil || reply.GetReply().GetCallId() != "git-status" || reply.GetReply().GetGitStatus().GetHead() != "fixture-head" {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("The relay did not forward the Git reply."))
	}
	return stream.Send(&linkv1.ServeResponse{Down: &linkv1.ServeResponse_Ready{Ready: &linkv1.ServeReady{}}})
}

func TestPairedRelayForwardsMachineCalls(t *testing.T) {
	t.Parallel()
	_, handler := linkv1connect.NewLinkServiceHandler(serveRelayPeer{})
	server := httptest.NewUnstartedServer(handler)
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	server.Config.Protocols = protocols
	server.Start()
	defer server.Close()
	transport := &http.Transport{Protocols: protocols}
	t.Cleanup(transport.CloseIdleConnections)
	httpClient := &http.Client{Transport: transport}
	relay := startRelay(t, linkv1connect.NewLinkServiceClient(httpClient, server.URL))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream := linkv1connect.NewLinkServiceClient(httpClient, relay.address).Serve(ctx)
	defer stream.CloseResponse()
	defer stream.CloseRequest()
	stream.RequestHeader().Set(sprintSevenTokenHeader, "fixture-token")
	if err := stream.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Open{Open: &linkv1.ServeOpen{}}}); err != nil {
		t.Fatal(err)
	}
	call, err := stream.Receive()
	if err != nil || call.GetCall().GetCallId() != "git-status" || call.GetCall().GetGitStatus() == nil {
		t.Fatalf("The client received %v, %v. Want the upstream Git call.", call, err)
	}
	if err := stream.Send(&linkv1.ServeRequest{Up: &linkv1.ServeRequest_Reply{Reply: &linkv1.CallReply{
		CallId: "git-status", Result: &linkv1.CallReply_GitStatus{GitStatus: &linkv1.GitStatusReply{Head: "fixture-head"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	if ready, err := stream.Receive(); err != nil || ready.GetReady() == nil {
		t.Fatalf("The upstream peer did not acknowledge the Git reply: %v, %v.", ready, err)
	}
}
