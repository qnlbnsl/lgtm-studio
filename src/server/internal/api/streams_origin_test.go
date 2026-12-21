package api_test

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
)

func TestSharedStreamOnAPlainNetworkOrigin(t *testing.T) {
	t.Parallel()
	const host = "studio.example.test:8080"
	const origin = "http://" + host
	const other = "http://other.example.test:8080"
	probe := &sharedClientsProbe{ended: make(chan struct{}, 2)}
	client, cookie := newOriginStreamClient(t, host, auth.CookieName, api.Options{
		Origins: testOriginPolicy(t, loopbackOrigin),
		Clients: probe,
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stream := openOriginStream(t, ctx, client, origin, cookie)

	for _, tc := range []struct {
		name, origin, suppliedHost string
		wantRefusal                bool
	}{
		{name: "Same host", origin: origin},
		{name: "Different host", origin: other, wantRefusal: true},
		{name: "Different host with the internal header", origin: other, suppliedHost: "other.example.test:8080", wantRefusal: true},
		{name: "Same host with an unrelated internal header", origin: origin, suppliedHost: "other.example.test:8080"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The parent closes the shared stream when it returns.
			start := originWatchStart(stream.id, tc.origin, cookie)
			if tc.suppliedHost != "" {
				start.Header().Set("X-Lgtm-Stream-Host", tc.suppliedHost)
			}
			_, err := client.StartStream(ctx, start)
			if tc.wantRefusal {
				var refusal *connect.Error
				if !errors.As(err, &refusal) || refusal.Code() != connect.CodePermissionDenied ||
					refusal.Message() != "This website origin is not allowed." {
					t.Fatalf("StartStream answered %v, want the origin refusal.", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("StartStream failed: %v", err)
			}
			requireOriginWatchFrame(t, stream.responses, "shared probe")
			stop := connect.NewRequest(&webv1.StopStreamRequest{StreamId: stream.id, WatchId: 1})
			stop.Header().Set("Origin", origin)
			stop.Header().Set("Cookie", cookie)
			if _, err := client.StopStream(ctx, stop); err != nil {
				t.Fatalf("StopStream failed: %v", err)
			}
		})
	}
}

func newOriginStreamClient(t *testing.T, host, cookieName string, opts api.Options) (webrpc.StreamServiceClient, string) {
	t.Helper()
	fixture := newSessionDatabase(t)
	token, err := fixture.sessions.Issue(t.Context())
	if err != nil {
		t.Fatalf("Issuing the probe session failed: %v", err)
	}
	opts.Sessions = fixture.sessions
	opts.Streams = true
	server := httptest.NewServer(api.NewHandler(opts))
	t.Cleanup(server.Close)
	// Connect to the fixture while leaving the request's host as the page names it.
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
		},
	}
	t.Cleanup(transport.CloseIdleConnections)
	cookie := (&http.Cookie{Name: cookieName, Value: token}).String()
	return webrpc.NewStreamServiceClient(&http.Client{Transport: transport}, "http://"+host), cookie
}

type originStream struct {
	id        string
	responses *connect.ServerStreamForClient[webv1.OpenStreamsResponse]
}

func openOriginStream(t *testing.T, ctx context.Context, client webrpc.StreamServiceClient, origin, cookie string) originStream {
	t.Helper()
	open := connect.NewRequest(&webv1.OpenStreamsRequest{})
	if origin != "" {
		open.Header().Set("Origin", origin)
	}
	open.Header().Set("Cookie", cookie)
	stream, err := client.OpenStreams(ctx, open)
	if err != nil {
		t.Fatalf("OpenStreams failed: %v", err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if !stream.Receive() || stream.Msg().GetOpenedId() == "" {
		t.Fatalf("OpenStreams sent %v with %v, want the stream's name.", stream.Msg(), stream.Err())
	}
	return originStream{id: stream.Msg().GetOpenedId(), responses: stream}
}

func originWatchStart(streamID, origin, cookie string) *connect.Request[webv1.StartStreamRequest] {
	start := connect.NewRequest(&webv1.StartStreamRequest{
		StreamId: streamID, WatchId: 1, Procedure: webrpc.ClientServiceWatchClientsProcedure,
	})
	if origin != "" {
		start.Header().Set("Origin", origin)
	}
	start.Header().Set("Cookie", cookie)
	return start
}

func requireOriginWatchFrame(t *testing.T, stream *connect.ServerStreamForClient[webv1.OpenStreamsResponse], want string) {
	t.Helper()
	if !stream.Receive() {
		t.Fatalf("The shared stream ended before the watch sent its frame: %v", stream.Err())
	}
	frame := stream.Msg().GetFrame()
	if frame == nil || frame.GetWatchId() != 1 {
		t.Fatalf("The shared stream sent %v, want a frame from watch 1.", stream.Msg())
	}
	var row webv1.WatchClientsResponse
	if err := proto.Unmarshal(frame.GetMessage(), &row); err != nil || row.GetRemovedId() != want {
		t.Fatalf("The watch sent %v with %v, want %q.", &row, err, want)
	}
}
