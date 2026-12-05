package previews

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
