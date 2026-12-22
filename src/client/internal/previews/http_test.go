package previews

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
)

// runningPreview starts the stand-in product and waits until it runs.
func runningPreview(t *testing.T) *Runner {
	t.Helper()
	runner := newRunner(t, t.TempDir())
	checkout := t.TempDir()
	t.Cleanup(runner.Shutdown)
	got := newReports()
	if outcome := runner.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: checkout, Command: productCommand(t), Port: freePort(t)}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome %v", outcome)
	}
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	return runner
}

// The server's request reaches the product on loopback with its method, target and body, without
// the headers that name a hop, and the response comes back without them either.
func TestExchangePassesARequestToLoopback(t *testing.T) {
	t.Parallel()
	runner := runningPreview(t)
	request := &linkv1.HttpExchange{PreviewId: previewOne, Method: "POST", Target: "/echo?a=1", Headers: []*linkv1.HttpHeader{
		{Name: "Host", Value: "display.example:8790"},
		{Name: "Content-Type", Value: "text/plain"},
		{Name: "Connection", Value: "X-Secret-Hop"},
		{Name: "X-Secret-Hop", Value: "hidden"},
		{Name: "Keep-Alive", Value: "timeout=5"},
		{Name: "X-Kept", Value: "one"},
		{Name: "X-Kept", Value: "two"},
	}}
	head, body, refusal := runner.Exchange(context.Background(), request, []byte("hello product"))
	if refusal != nil {
		t.Fatalf("refused: %v", refusal)
	}
	defer body.Close()
	if head.GetStatus() != 200 {
		t.Fatalf("status %d", head.GetStatus())
	}
	for _, header := range head.GetHeaders() {
		switch strings.ToLower(header.GetName()) {
		case "connection", "keep-alive", "x-hop":
			t.Fatalf("the response kept the hop header %s", header.GetName())
		}
	}
	var echo struct {
		Method, Target, Host, Body string
		Header                     map[string][]string
	}
	data, _ := io.ReadAll(body)
	if err := json.Unmarshal(data, &echo); err != nil {
		t.Fatalf("%v: %s", err, data)
	}
	if echo.Method != "POST" || echo.Target != "/echo?a=1" || echo.Body != "hello product" || !strings.HasPrefix(echo.Host, "127.0.0.1:") {
		t.Fatalf("the product received %+v", echo)
	}
	if _, ok := echo.Header["X-Secret-Hop"]; ok {
		t.Fatal("a header that Connection names reached the product")
	}
	if _, ok := echo.Header["Keep-Alive"]; ok {
		t.Fatal("Keep-Alive reached the product")
	}
	if got := echo.Header["X-Kept"]; len(got) != 2 || echo.Header["X-Forwarded-Host"][0] != "display.example:8790" {
		t.Fatalf("headers %v", echo.Header)
	}
}

// A request for a preview that does not run, to another host, or with an upgrade is refused.
func TestExchangeRefusals(t *testing.T) {
	t.Parallel()
	runner := runningPreview(t)
	cases := []struct {
		name    string
		request *linkv1.HttpExchange
		kind    linkv1.CallErrorKind
	}{
		{"unknown preview", &linkv1.HttpExchange{PreviewId: "0190a1b2-c3d4-7e5f-8a9b-0000000000ff", Method: "GET", Target: "/"}, linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND},
		{"absolute target", &linkv1.HttpExchange{PreviewId: previewOne, Method: "GET", Target: "http://169.254.169.254/"}, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER},
		{"authority target", &linkv1.HttpExchange{PreviewId: previewOne, Method: "GET", Target: "//elsewhere/"}, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER},
		{"connect", &linkv1.HttpExchange{PreviewId: previewOne, Method: "CONNECT", Target: "/"}, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER},
		{"header with a line break", &linkv1.HttpExchange{PreviewId: previewOne, Method: "GET", Target: "/", Headers: []*linkv1.HttpHeader{{Name: "X-A", Value: "a\r\nX-B: b"}}}, linkv1.CallErrorKind_CALL_ERROR_KIND_OTHER},
		{"websocket", &linkv1.HttpExchange{PreviewId: previewOne, Method: "GET", Target: "/", Headers: []*linkv1.HttpHeader{{Name: "Connection", Value: "Upgrade"}, {Name: "Upgrade", Value: "websocket"}}}, linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED},
	}
	for _, c := range cases {
		head, body, refusal := runner.Exchange(context.Background(), c.request, nil)
		if body != nil {
			_ = body.Close()
		}
		if refusal.GetKind() != c.kind || head != nil {
			t.Errorf("%s: head %v, refusal %v", c.name, head, refusal)
		}
	}
}

func TestHTTPSPreviewPinsTheLocalServerAndNeverReplaysARequest(t *testing.T) {
	t.Parallel()
	var probes, posts atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method {
		case "HEAD":
			probes.Add(1)
			if req.RequestURI != "/" || req.Header.Get("Authorization") != "" {
				t.Errorf("unexpected probe %q", req.RequestURI)
			}
			w.WriteHeader(http.StatusMethodNotAllowed)
		case "POST":
			posts.Add(1)
			body, err := io.ReadAll(req.Body)
			if err != nil || string(body) != "body" || req.TLS == nil || req.RequestURI != "/echo?demo=1" {
				t.Error("the request changed")
			}
			w.Header().Set("Location", "http://example.invalid")
			w.WriteHeader(http.StatusTemporaryRedirect)
		default:
			t.Errorf("unexpected request %v", req.Method)
		}
	}))
	defer srv.Close()
	port := uint32(srv.Listener.Addr().(*net.TCPAddr).Port)
	ep := probe(t.Context(), port)
	if ep == nil || ep.origin != srv.URL {
		t.Fatalf("HTTPS discovery failed: %v", ep)
	}
	defer ep.transport.CloseIdleConnections()
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	runner.previews[previewOne] = &preview{port: port, endpoint: ep}
	request := &linkv1.HttpExchange{PreviewId: previewOne, Method: "POST", Target: "/echo?demo=1"}
	head, body, bad := runner.Exchange(t.Context(), request, []byte("body"))
	if bad != nil {
		t.Fatal(bad)
	}
	_ = body.Close()
	if head.Status != http.StatusTemporaryRedirect || probes.Load() != 1 || posts.Load() != 1 {
		t.Fatalf("status %d, %d probes, %d posts", head.Status, probes.Load(), posts.Load())
	}
	// A new server taking over a run's port cannot present another certificate.
	if err := ep.transport.TLSClientConfig.VerifyConnection(tls.ConnectionState{PeerCertificates: []*x509.Certificate{{Raw: []byte("different")}}}); err == nil {
		t.Fatal("accepted a different preview certificate")
	}
	srv.Close()
	portReleased(t, port)
	ln, err := net.Listen("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var downgraded atomic.Bool
	replacement := &http.Server{Handler: http.HandlerFunc(func(http.ResponseWriter, *http.Request) { downgraded.Store(true) })}
	defer replacement.Close()
	go replacement.Serve(ln)
	_, _, bad = runner.Exchange(t.Context(), request, []byte("body"))
	if bad == nil || downgraded.Load() {
		t.Fatalf("the exchange fell back to HTTP: %v", bad)
	}
}

func TestPreviewReadinessRequiresAWebResponse(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	if probe(t.Context(), uint32(srv.Listener.Addr().(*net.TCPAddr).Port)) != nil {
		t.Fatal("accepted unavailable server")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	p := &preview{port: uint32(ln.Addr().(*net.TCPAddr).Port), exited: make(chan struct{}), stopped: make(chan struct{})}
	result := make(chan *endpoint, 1)
	go func() { result <- runner.waitReady(p) }()
	_ = ln.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	close(p.stopped)
	select {
	case ep := <-result:
		if ep != nil {
			t.Fatal("accepted a silent listener")
		}
	case <-time.After(testtime.Prompt(t, time.Second)):
		t.Fatal("a slow handshake blocked stop")
	}
}

func TestPreviewDiscoveryBeforeWebProbe(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, reply string
		ready       bool
	}{
		{"silent close", "", true},
		{"Python legacy error", "<!DOCTYPE HTML>", true},
		{"TLS alert", "\x15\x03\x03\x00\x02\x02\x28", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				if req.Method != "HEAD" || req.RequestURI != "/" || req.ContentLength != 0 {
					t.Errorf("unexpected discovery request %v", req)
				}
				w.WriteHeader(http.StatusOK)
			})}
			defer server.Close()
			go func() {
				first, err := ln.Accept()
				if err != nil {
					return
				}
				_ = first.SetReadDeadline(time.Now().Add(time.Second))
				var hello [4096]byte
				_, _ = first.Read(hello[:])
				if tc.reply != "" {
					_, _ = io.WriteString(first, tc.reply)
				}
				_ = first.Close()
				_ = server.Serve(ln)
			}()
			ep := probe(t.Context(), uint32(ln.Addr().(*net.TCPAddr).Port))
			if !tc.ready {
				if ep != nil {
					t.Fatal("fell back after TLS alert")
				}
				return
			}
			if ep == nil || ep.origin != "http://"+ln.Addr().String() {
				t.Fatalf("plain discovery failed: %v", ep)
			}
			defer ep.transport.CloseIdleConnections()
		})
	}
}
