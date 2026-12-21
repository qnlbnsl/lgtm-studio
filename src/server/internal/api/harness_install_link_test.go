package api_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	linkrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
)

type installReportProbe struct {
	linkrpc.UnimplementedLinkServiceHandler
	received chan *linkv1.Event
}

func (p installReportProbe) Open(ctx context.Context, stream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
	msg, err := stream.Receive()
	if err != nil {
		return err
	}
	p.received <- msg.GetEvent()
	return nil
}

func TestLinkOpenCarriesAFullHarnessInstallPiece(t *testing.T) {
	t.Parallel()
	probe := installReportProbe{received: make(chan *linkv1.Event, 1)}
	server := startHTTP2(t, api.NewHandler(api.Options{Link: probe}))
	client := linkrpc.NewLinkServiceClient(server.Client(), server.URL, connect.WithGRPC())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stream := client.Open(ctx)
	defer stream.CloseResponse()
	const size = 32 << 10
	event := &linkv1.Event{Number: 1, Report: &linkv1.Event_HarnessInstallOutput{
		HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: "codex", Output: make([]byte, size)},
	}}
	if err := stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}); err != nil {
		t.Fatal(err)
	}
	if err := stream.CloseRequest(); err != nil {
		t.Fatal(err)
	}
	_, err := stream.Receive()
	select {
	case got := <-probe.received:
		if n := len(got.GetHarnessInstallOutput().GetOutput()); n != size {
			t.Fatalf("Link Open received %d output bytes, want %d.", n, size)
		}
	default:
		t.Fatalf("Link Open did not receive the install event: %v.", err)
	}
}
