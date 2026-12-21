package api_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

type sharedLoopbackOriginProbe struct {
	webrpc.UnimplementedClientServiceHandler
}

func (sharedLoopbackOriginProbe) WatchClients(ctx context.Context, _ *connect.Request[webv1.WatchClientsRequest], stream *connect.ServerStream[webv1.WatchClientsResponse]) error {
	origin, _ := api.LoopbackPageOrigin(ctx)
	return transport.Send(ctx, func() error {
		return stream.Send(&webv1.WatchClientsResponse{Change: &webv1.WatchClientsResponse_RemovedId{RemovedId: origin}})
	})
}

func TestSharedStreamKeepsTheSecureLoopbackOrigin(t *testing.T) {
	t.Parallel()
	const host = "127.0.0.1:19443"
	const origin = "https://" + host
	client, cookie := newOriginStreamClient(t, host, auth.SecureCookieName, api.Options{
		Origins: testOriginPolicy(t, origin),
		Clients: sharedLoopbackOriginProbe{},
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, tc := range []struct{ name, open, start string }{
		{"Start supplies an origin", "", origin},
		{"Start supplies no origin", origin, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The parent cancels the shared stream context when it returns.
			stream := openOriginStream(t, ctx, client, tc.open, cookie)
			if _, err := client.StartStream(ctx, originWatchStart(stream.id, tc.start, cookie)); err != nil {
				t.Fatalf("StartStream failed: %v", err)
			}
			requireOriginWatchFrame(t, stream.responses, tc.start)
		})
	}
}
