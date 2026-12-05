package previews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// productVariable makes the test binary the stand-in product of a preview.
const productVariable = "LGTM_PREVIEW_TEST_PRODUCT"

func TestMain(m *testing.M) {
	if os.Getenv(productVariable) == "serve" {
		serveProduct()
		return
	}
	os.Exit(m.Run())
}

// serveProduct answers on 127.0.0.1 at $PORT. /echo returns what it received as JSON, /big returns
// a long body, and every other path returns a page.
func serveProduct() {
	listener, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(2)
	}
	// The test runner owns the only reader of this pipe. Its exit closes the pipe even when
	// it cannot run cleanup, such as when the test binary times out.
	go func() {
		pipe := []unix.PollFd{{Fd: int32(os.Stderr.Fd())}}
		for {
			if _, err := unix.Poll(pipe, -1); !errors.Is(err, unix.EINTR) {
				os.Exit(0)
			}
		}
	}()
	fmt.Fprintln(os.Stderr, "product listening")
	mux := http.NewServeMux()
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Connection", "X-Hop")
		w.Header().Set("X-Hop", "hidden")
		w.Header().Set("Keep-Alive", "timeout=5")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"method": r.Method, "target": r.RequestURI, "host": r.Host, "body": string(body), "header": r.Header,
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><script src=\"/app.js\"></script></html>")
	})
	_ = http.Serve(listener, mux)
}

// productCommand runs the stand-in product.
func productCommand(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return productVariable + "=serve exec '" + executable + "'"
}

// freePort returns a port of 127.0.0.1 that nothing listens on.
func freePort(t *testing.T) uint32 {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return uint32(port)
}

// reports gathers the reports of the previews.
type reports struct {
	mu     sync.Mutex
	events []*linkv1.PreviewObserved
	added  chan struct{}
}

func newReports() *reports { return &reports{added: make(chan struct{}, 64)} }

func (r *reports) emit(_ context.Context, event *linkv1.Event) (uint64, error) {
	r.mu.Lock()
	r.events = append(r.events, event.GetPreviewObserved())
	number := uint64(len(r.events))
	r.mu.Unlock()
	select {
	case r.added <- struct{}{}:
	default:
	}
	return number, nil
}

// wait returns the reports of a preview once one of them has the state, and fails after 20 seconds.
func (r *reports) wait(t *testing.T, id string, state linkv1.PreviewRunState) []*linkv1.PreviewObserved {
	t.Helper()
	deadline := time.After(20 * time.Second)
	for {
		r.mu.Lock()
		var mine []*linkv1.PreviewObserved
		found := false
		for _, event := range r.events {
			if event.GetPreviewId() == id {
				mine = append(mine, event)
				found = found || event.GetState() == state
			}
		}
		r.mu.Unlock()
		if found {
			return mine
		}
		select {
		case <-r.added:
		case <-deadline:
			t.Fatalf("no report %v of %s; reports %v", state, id, mine)
		}
	}
}

func states(events []*linkv1.PreviewObserved) []linkv1.PreviewRunState {
	var out []linkv1.PreviewRunState
	for _, event := range events {
		out = append(out, event.GetState())
	}
	return out
}

func newRunner(t *testing.T, stateDir string) *Runner {
	t.Helper()
	runner, err := New(Options{StateDir: stateDir, Env: os.Environ(), ReadyLimit: 15 * time.Second, StopGrace: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

const previewOne = "0190a1b2-c3d4-7e5f-8a9b-000000000001"

// groupAlive says whether a process of the group remains.
func groupAlive(group int) bool { return !errors.Is(syscall.Kill(-group, 0), syscall.ESRCH) }

// G2, the client's half: a preview goes from starting to running, answers on loopback, and its stop
// ends its process group and reports it stopped.
func TestPreviewRunsAndStops(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	port := freePort(t)
	// The product runs as a child of the shell, so that the stop must reach the whole group.
	command := "sleep 300 & " + productCommand(t)
	outcome := runner.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: command, Port: port}, got.emit)
	if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome %v", outcome)
	}
	running := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	if want := []linkv1.PreviewRunState{linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING}; fmt.Sprint(states(running)) != fmt.Sprint(want) {
		t.Fatalf("states %v", states(running))
	}
	runner.mu.Lock()
	group := runner.previews[previewOne].group
	runner.mu.Unlock()
	if outcome := runner.Stop(&linkv1.StopPreviewCommand{PreviewId: previewOne}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("stop %v", outcome)
	}
	stopped := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
	if last := stopped[len(stopped)-1]; last.GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED || last.GetError() != "" {
		t.Fatalf("last report %v", last)
	}
	if groupAlive(group) {
		t.Fatal("a process of the preview's group still runs")
	}
	if _, ok := runner.port(previewOne); ok {
		t.Fatal("a stopped preview still takes requests")
	}
}

// A product that exits shows failed with its output, and the PORT of the preview reaches it.
func TestPreviewThatExitsFailsWithItsOutput(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	port := freePort(t)
	command := `echo "port $PORT is mine" >&2; echo "cannot find module" ; exit 3`
	if outcome := runner.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: command, Port: port}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome %v", outcome)
	}
	events := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	failed := events[len(events)-1]
	if !strings.Contains(failed.GetError(), "port "+strconv.Itoa(int(port))+" is mine") || !strings.Contains(failed.GetError(), "cannot find module") {
		t.Fatalf("error %q", failed.GetError())
	}
	for _, event := range events {
		if event.GetState() == linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING {
			t.Fatal("a preview that never answered was reported running")
		}
	}
}

// The error of a failed preview holds only the last 2 KiB of its output.
func TestPreviewErrorIsTheLastOutput(t *testing.T) {
	output := newRing(outputKept)
	_, _ = output.Write([]byte(strings.Repeat("a", 100<<10) + "the end"))
	text := output.tail(errorBytes)
	if len(text) != errorBytes || !strings.HasSuffix(text, "the end") {
		t.Fatalf("the error has %d bytes and ends %q", len(text), text[len(text)-10:])
	}
}

// A port on which something answers already is refused, because the preview would look running.
func TestPreviewOnATakenPortFails(t *testing.T) {
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	got := newReports()
	port := uint32(listener.Addr().(*net.TCPAddr).Port)
	if outcome := runner.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "sleep 300", Port: port}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatalf("outcome %v", outcome)
	}
	if events := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED); events[0].GetError() != detailPortTaken {
		t.Fatalf("reports %v", events)
	}
}

// G2, the client's half: a client restart stops its previews, and the next client reports each one
// as stopped, also when the earlier client ended without its stop.
func TestRestartStopsPreviewsAndReportsThem(t *testing.T) {
	stateDir := t.TempDir()
	first := newRunner(t, stateDir)
	got := newReports()
	const previewTwo = "0190a1b2-c3d4-7e5f-8a9b-000000000002"
	for _, id := range []string{previewOne, previewTwo} {
		port := freePort(t)
		if outcome := first.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: id, CheckoutPath: t.TempDir(), Command: "sleep 300", Port: port}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
			t.Fatalf("outcome %v", outcome)
		}
	}
	first.mu.Lock()
	groupOne, groupTwo := first.previews[previewOne].group, first.previews[previewTwo].group
	first.mu.Unlock()

	// Both previews end with the client's end.
	first.Shutdown()
	if groupAlive(groupOne) || groupAlive(groupTwo) {
		t.Fatal("the client's end left a preview running")
	}

	// A crashed client: its preview's group is recorded and still running.
	crashedDir := t.TempDir()
	crashed := newRunner(t, crashedDir)
	if outcome := crashed.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "sleep 300", Port: freePort(t)}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome %v", outcome)
	}
	crashed.mu.Lock()
	crashedGroup := crashed.previews[previewOne].group
	crashed.mu.Unlock()
	t.Cleanup(func() { signalGroup(crashedGroup, syscall.SIGKILL); crashed.Shutdown() })

	for _, dir := range []string{stateDir, crashedDir} {
		next := newRunner(t, dir)
		after := newReports()
		next.Bind(context.Background(), after.emit)
		after.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
		if dir == stateDir {
			after.wait(t, previewTwo, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED)
		}
		next.Shutdown()
		if _, err := os.Stat(filepath.Join(dir, stateFile)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the reported previews stay in the state file: %v", err)
		}
	}
	if groupAlive(crashedGroup) {
		t.Fatal("the next client left the group of a crashed client's preview running")
	}
}
