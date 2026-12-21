package api_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	linkrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
)

func TestLinkOpenLargerFramesOnlyForInventory(t *testing.T) {
	t.Parallel()
	probe := installReportProbe{received: make(chan *linkv1.Event, 1)}
	server := startHTTP2(t, api.NewHandler(api.Options{Link: probe}))
	client := linkrpc.NewLinkServiceClient(server.Client(), server.URL, connect.WithGRPC())
	send := func(event *linkv1.Event) error {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		stream := client.Open(ctx)
		defer stream.CloseResponse()
		if err := stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}); err != nil {
			return err
		}
		if err := stream.CloseRequest(); err != nil {
			return err
		}
		_, err := stream.Receive()
		return err
	}
	inventory := &linkv1.AgentStarts{}
	for i := range agentcapacity.Max {
		inventory.Starts = append(inventory.Starts, &linkv1.HeldAgentStart{
			AgentId: fmt.Sprintf("019abcde-0010-7000-8000-%012x", i),
			StartId: fmt.Sprintf("019abcde-0020-7000-8000-%012x", i),
			RunId:   "019abcde-0030-7000-8000-000000000001",
		})
	}
	event := &linkv1.Event{Number: 1, Report: &linkv1.Event_AgentStarts{AgentStarts: inventory}}
	err := send(event)
	select {
	case got := <-probe.received:
		if !proto.Equal(got, event) {
			t.Fatal("the large inventory changed on the link")
		}
	default:
		t.Fatalf("the large inventory failed to arrive: %v", err)
	}
	event.Report = &linkv1.Event_HarnessInstallOutput{HarnessInstallOutput: &linkv1.HarnessInstallOutput{Output: make([]byte, 64<<10)}}
	if err := send(event); err == nil || len(probe.received) != 0 {
		t.Fatal("the receiver accepted a non-inventory message over 64 KiB")
	}
}
