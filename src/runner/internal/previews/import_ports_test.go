//go:build !windows

package previews

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func importProduct(t *testing.T, n int, port uint32) *link.RunPreview {
	t.Helper()
	arg := []string{"--port $PORT", `--port="${PORT}"`, `--port "$PORT"`, "--port=${PORT}", "$PORT"}[n]
	return &link.RunPreview{
		PreviewId:    fmt.Sprintf("0190a1b2-c3d4-7e5f-8a9b-%012d", n+1),
		FolderTarget: inWorktree(), CheckoutPath: t.TempDir(), ComponentPath: ".",
		Command: fmt.Sprintf("PREVIEW_LABEL=%d %s %s", n, productCommand(t), arg), Port: port,
	}
}

func readImportProduct(t *testing.T, runner *Runner, id string, n int) uint32 {
	t.Helper()
	_, body, err := runner.Exchange(t.Context(), &link.HttpExchange{PreviewId: id, Method: "GET", Target: "/echo"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer body.Close()
	var echo struct{ Host, Label string }
	if err := json.NewDecoder(body).Decode(&echo); err != nil {
		t.Fatal(err)
	}
	host, number, errPort := net.SplitHostPort(echo.Host)
	port, errNumber := strconv.ParseUint(number, 10, 16)
	if errPort != nil || errNumber != nil || host != "127.0.0.1" && host != "::1" || port == 0 || echo.Label != strconv.Itoa(n) {
		t.Fatalf("preview %d reached %+v", n, echo)
	}
	return uint32(port)
}

func TestImportPreviewConcurrentPorts(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	got := newReports()
	requested := freePort(t)
	var runs []*link.RunPreview
	outcomes := make(chan link.CommandOutcome, 5)
	for i := range 5 {
		req := importProduct(t, i, requested)
		start, outcome := runner.Admit(req, got.emit, func() bool { return true })
		if start == nil {
			t.Fatalf("admission %d: %v", i, outcome)
		}
		runs = append(runs, req)
		go func() { out, _ := start(t.Context()); outcomes <- out }()
	}
	for range runs {
		if out := <-outcomes; out != link.CommandOutcome_COMMAND_OUTCOME_DONE {
			t.Fatal(out)
		}
	}
	assigned := map[uint32]bool{}
	for i, req := range runs {
		got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
		actual := readImportProduct(t, runner, req.PreviewId, i)
		if assigned[actual] || i == 0 && actual != requested || req.Port != requested {
			t.Fatalf("preview %d assigned %d with request %d", i, actual, req.Port)
		}
		assigned[actual] = true
	}
	runner.Stop(&link.StopPreviewCommand{PreviewId: runs[1].PreviewId}, got.emit)
	got.wait(t, runs[1].PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
	if readImportProduct(t, runner, runs[0].PreviewId, 0) != requested {
		t.Fatal("stopping the second preview disturbed the first")
	}
}

func TestImportPreviewOccupiedPort(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	var hits atomic.Int32
	external := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); io.WriteString(w, "original") }))
	defer external.Close()
	port := uint32(external.Listener.Addr().(*net.TCPAddr).Port)
	got := newReports()
	req := importProduct(t, 1, port)
	if runner.Run(req, got.emit) != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("refused occupied port")
	}
	got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	if readImportProduct(t, runner, req.PreviewId, 1) == port || hits.Load() != 0 {
		t.Fatal("forwarded to external listener")
	}
	runner.Stop(&link.StopPreviewCommand{PreviewId: req.PreviewId}, got.emit)
	got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
	resp, err := external.Client().Get(external.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if string(b) != "original" {
		t.Fatal("external listener lost")
	}
}

func TestImportPreviewKeepsFixedPorts(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	port := freePort(t)
	got := newReports()
	first := importProduct(t, 0, port)
	if runner.Run(first, got.emit) != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("first preview failed")
	}
	for i, tc := range []struct {
		command         string
		owner, external bool
	}{
		{"server --port 4392", false, false},
		{"server --port '$PORT'", false, false},
		{"server --port \\$PORT", false, false},
		{"server --port $PORT_OTHER", false, false},
		{"server --port 4392 # $PORT", false, false},
		{"server --port $PORT", true, false},
		{"server --port ${PORT}", false, true},
		{"echo $PORT && server --port 4392", false, false},
	} {
		command := tc.command
		req := importProduct(t, 1, port)
		req.PreviewId = fmt.Sprintf("other-%d", i)
		req.Command = command
		if tc.owner {
			req.ComponentPath = ""
		}
		req.UseRunningSite = tc.external
		if runner.Run(req, got.emit) != link.CommandOutcome_COMMAND_OUTCOME_FAILED {
			t.Errorf("unexpected fallback for %q", command)
			continue
		}
		events := got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
		if events[0].FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE {
			t.Errorf("wrong rejection for %q: %v", command, events)
		}
	}
}

func TestImportPreviewRejectsReplacementListener(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux listener identity")
	}
	runner := newRunner(t, t.TempDir())
	runner.opts.ReadyLimit = 2 * time.Second
	defer runner.Shutdown()
	got := newReports()
	// The preview delays listening after the runner released the reserved port.
	req := importProduct(t, 0, freePort(t))
	req.Command = `echo "$PORT" > port && sleep 30 "$PORT"`
	if runner.Run(req, got.emit) != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("could not start delayed preview")
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	var port string
	for ctx.Err() == nil && port == "" {
		b, _ := os.ReadFile(filepath.Join(req.CheckoutPath, "port"))
		port = strings.TrimSpace(string(b))
		time.Sleep(time.Millisecond)
	}
	if port == "" {
		t.Fatal("missing PORT")
	}
	l, err := net.Listen("tcp4", "127.0.0.1:"+port)
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(http.StatusOK) })}
	go srv.Serve(l)
	defer srv.Close()
	time.Sleep(500 * time.Millisecond)
	if _, ok := runner.endpoint(req.PreviewId); ok {
		t.Fatal("accepted unrelated replacement listener")
	}
	got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	if hits.Load() != 0 {
		t.Fatal("sent a request to a listener outside the preview process group")
	}
}

func TestImportPreviewIPv6(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux listener identity")
	}
	other, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		t.Skip("IPv6 loopback unavailable")
	}
	defer other.Close()
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	port := uint32(other.Addr().(*net.TCPAddr).Port)
	got := newReports()
	req := importProduct(t, 2, port)
	req.Command = strings.Replace(req.Command, "=serve ", "=serve6 ", 1)
	if runner.Run(req, got.emit) != link.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("failed to start on IPv6")
	}
	runner.mu.Lock()
	assigned := runner.previews[req.PreviewId].port
	runner.mu.Unlock()
	if assigned == port {
		t.Fatal("attempted to use an existing IPv6 listener")
	}
	got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	if readImportProduct(t, runner, req.PreviewId, 2) != assigned {
		t.Fatal("connection did not use the assigned port")
	}
	ep, ok := runner.endpoint(req.PreviewId)
	if !ok || !strings.HasPrefix(ep.origin, "http://[::1]:") {
		t.Fatal("lost the IPv6 origin")
	}
	// Reopening a connection must keep the pinned IPv6 socket, even
	// when an unrelated IPv4 listener appears on that port.
	extra, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(assigned)})
	if err != nil {
		t.Fatal(err)
	}
	defer extra.Close()
	ep.transport.CloseIdleConnections()
	if readImportProduct(t, runner, req.PreviewId, 2) != assigned {
		t.Fatal("changed the pinned socket")
	}
}

func TestImportPreviewListenerOwnership(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux listener identity")
	}
	for _, mode := range []string{"dual", "group"} {
		t.Run(mode, func(t *testing.T) {
			runner := newRunner(t, t.TempDir())
			defer runner.Shutdown()
			runner.opts.ReadyLimit = 3 * time.Second
			req := importProduct(t, 0, freePort(t))
			if mode == "dual" {
				req.Command = strings.Replace(req.Command, "=serve ", "=dual ", 1)
			} else {
				binary, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				script := `setsid "$1" "$2" & child=$!; echo "$child" > child; wait "$child"`
				if err := os.WriteFile(filepath.Join(req.CheckoutPath, "start.sh"), []byte(script), 0600); err != nil {
					t.Fatal(err)
				}
				req.Command = "PREVIEW_LABEL=0 " + productVariable + "=serve exec sh start.sh '" + binary + "' \"$PORT\""
			}
			got := newReports()
			ready := make(chan bool, 1)
			emit := func(ctx context.Context, e *link.Event) (uint64, error) {
				state := e.GetPreviewObserved().GetState()
				if state == link.PreviewRunState_PREVIEW_RUN_STATE_FAILED || state == link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING {
					ready <- state == link.PreviewRunState_PREVIEW_RUN_STATE_RUNNING
				}
				return got.emit(ctx, e)
			}
			if runner.Run(req, emit) != link.CommandOutcome_COMMAND_OUTCOME_DONE {
				t.Fatal("start refused")
			}
			if !<-ready {
				t.Fatal("own listener rejected")
			}
			port := readImportProduct(t, runner, req.PreviewId, 0)
			var pid int
			if mode == "group" {
				data, err := os.ReadFile(filepath.Join(req.CheckoutPath, "child"))
				if err != nil {
					t.Fatal(err)
				}
				pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
				if err != nil || pid <= 1 || processStart(pid) == 0 {
					t.Fatal("missing child", pid, err)
				}
			}
			if mode == "dual" {
				ep, _ := runner.endpoint(req.PreviewId)
				if !strings.HasPrefix(ep.origin, "http://127.0.0.1:") {
					t.Fatal("did not prefer IPv4", ep.origin)
				}
				if RegisterSite(t.TempDir(), req.PreviewId, port) == nil {
					t.Fatal("registered ambiguous listeners")
				}
			}
			runner.Stop(&link.StopPreviewCommand{PreviewId: req.PreviewId}, got.emit)
			got.wait(t, req.PreviewId, link.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
			if answers(port) {
				t.Fatal("listener survived stop")
			}
			if pid > 1 {
				for deadline := time.Now().Add(time.Second); processStart(pid) != 0; time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatal("child survived stop", pid)
					}
				}
			}
		})
	}
}
