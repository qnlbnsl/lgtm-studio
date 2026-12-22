package api_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	webrpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Issue 1656, point 1: a procedure without a handler checks the session within the call's time limit,
// so a held lookup answers `deadline_exceeded` and not a late `unimplemented`.
func TestFallbackSessionLookupHonoursProtocolDeadline(t *testing.T) {
	t.Parallel()
	millis := strconv.FormatInt(sessionLookupTimeout.Milliseconds(), 10)
	for _, protocol := range []deadlineProtocol{
		{"Connect", "Connect-Timeout-Ms", millis, connect.WithProtoJSON()},
		{"gRPC", "Grpc-Timeout", millis + "m", connect.WithGRPC()},
	} {
		t.Run(protocol.name, func(t *testing.T) {
			t.Parallel()
			fixture := newSessionDatabase(t)
			token := issueTestSession(t, fixture.sessions)
			// The Client service is absent, so ApproveClient takes the router's fallback.
			server := startHTTP2(t, api.NewHandler(api.Options{
				Sessions: fixture.sessions,
				Origins:  testOriginPolicy(t, loopbackOrigin),
			}))
			server.Client().Timeout = 0
			client := webrpc.NewClientServiceClient(server.Client(), server.URL, protocol.option)
			req := connect.NewRequest(&webv1.ApproveClientRequest{})
			protocol.setHeaders(req.Header(), token)

			err := callWithSessionTableLocked(t, fixture.observer, func(ctx context.Context) error {
				_, err := client.ApproveClient(ctx, req)
				return err
			})
			requireRPCError(t, err, connect.CodeDeadlineExceeded, "The request timed out.")
		})
	}
}

// countingBody records every read of a request body.
type countingBody struct {
	reads atomic.Int32
	data  io.Reader
}

func (b *countingBody) Read(p []byte) (int, error) {
	b.reads.Add(1)
	return b.data.Read(p)
}

func (b *countingBody) Close() error { return nil }

// Issue 1656, point 2: a refused origin reaches no read of the body, on a registered route and on the fallback.
func TestRefusedOriginReadsNoBody(t *testing.T) {
	t.Parallel()
	for _, route := range []struct {
		name    string
		clients webrpc.ClientServiceHandler
	}{
		{"Registered", &clientProbe{}},
		{"Fallback", nil},
	} {
		t.Run(route.name, func(t *testing.T) {
			t.Parallel()
			handler := api.NewHandler(api.Options{
				Origins: testOriginPolicy(t, loopbackOrigin),
				Clients: route.clients,
			})
			body := &countingBody{data: bytes.NewReader([]byte("{}"))}
			req := httptest.NewRequest(http.MethodPost, webrpc.ClientServiceApproveClientProcedure, body)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Connect-Protocol-Version", "1")
			req.Header.Set("Origin", projectDeniedOrigin)
			reply := httptest.NewRecorder()
			handler.ServeHTTP(reply, req)
			if reply.Code != http.StatusForbidden {
				t.Errorf("The refused origin got HTTP %d, want HTTP 403.", reply.Code)
			}
			if reads := body.reads.Load(); reads != 0 {
				t.Errorf("The router read the body of a refused origin %d times, want none.", reads)
			}
		})
	}
}

// Issue 1708, point 3: a signed-in sender that pauses after the read limit gets the refusal at once,
// before it has finished the body.
func TestOversizedBodyRefusedBeforeItEnds(t *testing.T) {
	t.Parallel()
	fixture := newSessionDatabase(t)
	token := issueTestSession(t, fixture.sessions)
	probe := &projectRouterProbe{}
	server := startHTTP2(t, projectRouter(t, fixture, probe))
	// The sender declares and sends more than the limit, then holds the rest of the body back.
	const sent = projectReadLimit + 8<<10
	for _, route := range []projectRoute{projectRoutes[0], projectRoutes[2]} {
		t.Run(route.name, func(t *testing.T) {
			// Serial. The cases share the handler and its request state.
			payload := make([]byte, sent)
			contentType := "application/proto"
			if route.watch {
				frame := make([]byte, 5)
				binary.BigEndian.PutUint32(frame[1:], uint32(sent+64<<10))
				payload = append(frame, payload...)
				contentType = "application/connect+proto"
			}
			reader, writer := io.Pipe()
			t.Cleanup(func() { _ = writer.Close() })
			go func() { _, _ = writer.Write(payload) }()

			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+route.procedure, reader)
			if err != nil {
				t.Fatal("Building the oversized request failed.")
			}
			req.Header.Set("Content-Type", contentType)
			req.Header.Set("Connect-Protocol-Version", "1")
			if !route.watch {
				req.Header.Set(store.RequestKeyHeader, "oversized router request")
			}
			req.Header.Set("Origin", projectAllowedOrigin)
			req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: token})

			type outcome struct {
				reply projectReply
				err   error
			}
			done := make(chan outcome, 1)
			go func() {
				res, err := server.Client().Do(req)
				if err != nil {
					done <- outcome{err: err}
					return
				}
				defer res.Body.Close()
				raw, err := io.ReadAll(res.Body)
				done <- outcome{projectReply{res.StatusCode, raw, res.Header, res.Trailer}, err}
			}()
			// The refusal needs no more than a round trip. Five seconds is far above it on a loaded host.
			select {
			case got := <-done:
				if got.err != nil {
					t.Fatalf("The oversized request failed in transport: %v", got.err)
				}
				got.reply.requireError(t, route, connect.CodeResourceExhausted, "")
			case <-time.After(5 * time.Second):
				_ = writer.Close()
				t.Fatal("The server waited for the rest of an oversized body before it refused it.")
			}
			if probe.calls.Load() != 0 {
				t.Error("An oversized request reached the Projects handler.")
			}
		})
	}
}
