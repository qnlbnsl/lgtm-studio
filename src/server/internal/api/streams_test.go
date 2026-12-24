package api_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
)

// sharedRunnersProbe answers WatchRunners with one response and then holds the watch open.
type sharedRunnersProbe struct {
	webrpc.UnimplementedRunnerServiceHandler
	open  atomic.Int32
	ended chan struct{}
}

func (p *sharedRunnersProbe) WatchRunners(ctx context.Context, _ *connect.Request[webv1.WatchRunnersRequest], stream *connect.ServerStream[webv1.WatchRunnersResponse]) error {
	p.open.Add(1)
	defer func() {
		p.open.Add(-1)
		p.ended <- struct{}{}
	}()
	if err := transport.Send(ctx, func() error {
		return stream.Send(&webv1.WatchRunnersResponse{Change: &webv1.WatchRunnersResponse_RemovedId{RemovedId: "shared probe"}})
	}); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

// sharedRefusingProjects refuses WatchRepositories, so that a watch ends with an error.
type sharedRefusingProjects struct {
	webrpc.UnimplementedProjectServiceHandler
}

func (sharedRefusingProjects) WatchRepositories(context.Context, *connect.Request[webv1.WatchRepositoriesRequest], *connect.ServerStream[webv1.WatchRepositoriesResponse]) error {
	return connect.NewError(connect.CodePermissionDenied, errors.New("The probe refuses this watch."))
}

// TestStreamServiceCarriesManyWatchesOverOneConnection covers issue 1864. A browser keeps six
// HTTP/1.1 connections to a server, so this runner keeps two: one carries the shared stream with
// eight watches, and the other carries every call beside it.
func TestStreamServiceCarriesManyWatchesOverOneConnection(t *testing.T) {
	t.Parallel()
	fixture := newSessionDatabase(t)
	token, err := fixture.sessions.Issue(t.Context())
	if err != nil {
		t.Fatalf("Issuing the probe session failed: %v", err)
	}
	other, err := fixture.sessions.Issue(t.Context())
	if err != nil {
		t.Fatalf("Issuing the second session failed: %v", err)
	}
	clients := &sharedRunnersProbe{ended: make(chan struct{}, 64)}
	server := httptest.NewServer(api.NewHandler(api.Options{
		Sessions: fixture.sessions,
		Origins:  testOriginPolicy(t, loopbackOrigin),
		Session:  api.NewSessionService(fixture.password, fixture.sessions),
		Clients:  clients,
		Projects: sharedRefusingProjects{},
		Streams:  true,
	}))
	t.Cleanup(server.Close)
	httpClient := &http.Client{Transport: &http.Transport{MaxConnsPerHost: 2}}
	t.Cleanup(httpClient.CloseIdleConnections)
	cookie := func(value string) string { return (&http.Cookie{Name: auth.CookieName, Value: value}).String() }
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	discovery, err := webrpc.NewSessionServiceClient(httpClient, server.URL).GetServer(ctx, connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(discovery.Msg.GetServices(), webrpc.StreamServiceName) {
		t.Fatalf("GetServer listed %v with %v, want %s.", discovery.Msg.GetServices(), err, webrpc.StreamServiceName)
	}

	streams := webrpc.NewStreamServiceClient(httpClient, server.URL)
	open := connect.NewRequest(&webv1.OpenStreamsRequest{})
	open.Header().Set("Cookie", cookie(token))
	streamCtx, closeStream := context.WithCancel(ctx)
	defer closeStream()
	shared, err := streams.OpenStreams(streamCtx, open)
	if err != nil {
		t.Fatalf("OpenStreams failed: %v", err)
	}
	defer shared.Close()
	if !shared.Receive() || shared.Msg().GetOpenedId() == "" {
		t.Fatalf("The first response of OpenStreams was %v with %v, want the stream's name.", shared.Msg(), shared.Err())
	}
	streamID := shared.Msg().GetOpenedId()
	frames := make(chan *webv1.OpenStreamsResponse, 64)
	go func() {
		defer close(frames)
		for shared.Receive() {
			frames <- shared.Msg()
		}
	}()
	next := func(what string) *webv1.OpenStreamsResponse {
		t.Helper()
		select {
		case msg, ok := <-frames:
			if !ok {
				t.Fatalf("The shared stream ended while waiting for %s: %v", what, shared.Err())
			}
			return msg
		case <-ctx.Done():
			t.Fatalf("No response arrived for %s.", what)
		}
		return nil
	}
	start := func(value string, streamID string, watchID uint32, procedure string, msg proto.Message) error {
		t.Helper()
		raw, err := proto.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		req := connect.NewRequest(&webv1.StartStreamRequest{StreamId: streamID, WatchId: watchID, Procedure: procedure, Request: raw})
		req.Header().Set("Cookie", cookie(value))
		_, err = streams.StartStream(ctx, req)
		return err
	}

	const watches = 8
	for id := uint32(1); id <= watches; id++ {
		if err := start(token, streamID, id, webrpc.RunnerServiceWatchRunnersProcedure, &webv1.WatchRunnersRequest{}); err != nil {
			t.Fatalf("StartStream of watch %d failed: %v", id, err)
		}
	}
	seen := map[uint32]bool{}
	for len(seen) < watches {
		msg := next("the first response of each watch")
		frame := msg.GetFrame()
		if frame == nil {
			t.Fatalf("The shared stream sent %v, want a watch's response.", msg)
		}
		var res webv1.WatchRunnersResponse
		if err := proto.Unmarshal(frame.GetMessage(), &res); err != nil || res.GetRemovedId() != "shared probe" {
			t.Fatalf("Watch %d sent %v with %v, want the probe's response.", frame.GetWatchId(), &res, err)
		}
		seen[frame.GetWatchId()] = true
	}
	if got := clients.open.Load(); got != watches {
		t.Fatalf("%d watches are open on the server, want %d.", got, watches)
	}

	// A call beside eight live watches is answered.
	if _, err := webrpc.NewSessionServiceClient(httpClient, server.URL).GetServer(ctx, connect.NewRequest(&webv1.GetServerRequest{})); err != nil {
		t.Fatalf("A call beside the shared stream failed: %v", err)
	}

	t.Run("StopStream ends one watch", func(t *testing.T) {
		// Serial. The cases share a stream and its cancellation context.
		stop := connect.NewRequest(&webv1.StopStreamRequest{StreamId: streamID, WatchId: 3})
		stop.Header().Set("Cookie", cookie(token))
		if _, err := streams.StopStream(ctx, stop); err != nil {
			t.Fatalf("StopStream failed: %v", err)
		}
		select {
		case <-clients.ended:
		case <-ctx.Done():
			t.Fatal("The stopped watch did not end on the server.")
		}
		if got := clients.open.Load(); got != watches-1 {
			t.Errorf("%d watches are open after one stop, want %d.", got, watches-1)
		}
	})

	t.Run("A refused watch ends with its code", func(t *testing.T) {
		// Serial. The cases share a stream and its cancellation context.
		if err := start(token, streamID, 20, webrpc.ProjectServiceWatchRepositoriesProcedure, &webv1.WatchRepositoriesRequest{}); err != nil {
			t.Fatalf("StartStream of the refused watch failed: %v", err)
		}
		end := next("the end of the refused watch").GetEnd()
		if end == nil || end.GetWatchId() != 20 || end.GetCode() != connect.CodePermissionDenied.String() {
			t.Fatalf("The refused watch ended with %v, want permission_denied for watch 20.", end)
		}
	})

	t.Run("Refusals", func(t *testing.T) {
		// Serial. The cases share a stream and its cancellation context.
		for _, tc := range []struct {
			name      string
			token     string
			streamID  string
			watchID   uint32
			procedure string
			want      connect.Code
		}{
			{"A call that is not a watch", token, streamID, 30, webrpc.RunnerServiceCreateRunnerTokenProcedure, connect.CodeInvalidArgument},
			{"The shared stream itself", token, streamID, 31, webrpc.StreamServiceOpenStreamsProcedure, connect.CodeInvalidArgument},
			{"A watch number in use", token, streamID, 1, webrpc.RunnerServiceWatchRunnersProcedure, connect.CodeInvalidArgument},
			{"An unknown shared stream", token, "unknown", 32, webrpc.RunnerServiceWatchRunnersProcedure, connect.CodeNotFound},
			{"The shared stream of another session", other, streamID, 33, webrpc.RunnerServiceWatchRunnersProcedure, connect.CodeNotFound},
			{"No session", "", streamID, 34, webrpc.RunnerServiceWatchRunnersProcedure, connect.CodeUnauthenticated},
		} {
			t.Run(tc.name, func(t *testing.T) {
				// Serial. The cases share a stream and its cancellation context.
				if err := start(tc.token, tc.streamID, tc.watchID, tc.procedure, &webv1.WatchRunnersRequest{}); connect.CodeOf(err) != tc.want {
					t.Errorf("StartStream returned %v, want %s.", err, tc.want)
				}
			})
		}
	})

	t.Run("Closing the shared stream ends its watches", func(t *testing.T) {
		// Serial. The cases share a stream and its cancellation context.
		closeStream()
		for clients.open.Load() > 0 {
			select {
			case <-clients.ended:
			case <-ctx.Done():
				t.Fatalf("%d watches stayed open after the shared stream closed.", clients.open.Load())
			}
		}
	})
}
