package previews

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// productVariable makes the test binary the stand-in product of a preview.
const productVariable = "LGTM_PREVIEW_TEST_PRODUCT"

func TestMain(m *testing.M) {
	switch os.Getenv(productVariable) {
	case "memory":
		data := make([]byte, 24<<20)
		for i := 0; i < len(data); i += os.Getpagesize() {
			data[i] = 1
		}
		serveProduct()
		runtime.KeepAlive(data)
		return
	case "serve", "serve6", "dual":
		serveProduct()
		return
	}
	os.Exit(m.Run())
}

// serveProduct answers on 127.0.0.1 at $PORT. /echo returns what it received as JSON, /big returns
// a long body, and every other path returns a page.
func serveProduct() {
	host := "127.0.0.1"
	if os.Getenv(productVariable) == "serve6" {
		host = "::1"
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, os.Getenv("PORT")))
	if err != nil {
		fmt.Fprintln(os.Stderr, "listen:", err)
		os.Exit(2)
	}
	watchParent()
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
			"label": os.Getenv("PREVIEW_LABEL"),
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><script src=\"/app.js\"></script></html>")
	})
	if os.Getenv(productVariable) == "dual" {
		second, err := net.Listen("tcp6", net.JoinHostPort("::1", os.Getenv("PORT")))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		go http.Serve(second, mux)
	}
	_ = http.Serve(listener, mux)
}

// productCommand runs the stand-in product.
func productCommand(t *testing.T) string {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return `set "` + productVariable + `=serve" && "` + executable + `"`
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
	portReleased(t, uint32(port))
	return uint32(port)
}

// portReleased waits until nothing answers on a port whose listener closed. A process that a parallel
// test starts holds a copy of the listener between its fork and its exec.
func portReleased(t *testing.T, port uint32) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); answers(port); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("port %d still answers after its listener closed", port)
		}
	}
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
	runner, err := New(Options{Scripted: true, StateDir: stateDir, Env: os.Environ(), ReadyLimit: 15 * time.Second, StopGrace: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

const previewOne = "0190a1b2-c3d4-7e5f-8a9b-000000000001"

func TestPreviewRepeatedStopCannotFollowRestart(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		runner := newRunner(t, t.TempDir())
		defer runner.Shutdown()
		got := newReports()
		stop := &linkv1.StopPreviewCommand{PreviewId: previewOne}
		p := &preview{id: previewOne, stopped: make(chan struct{})}
		runner.previews[p.id] = p
		runner.Stop(stop, got.emit)
		runner.finish(p, got.emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{})
		synctest.Wait()

		// A second command can arrive after the first report was numbered. Hold
		// any duplicate until the replacement has reported running.
		release := make(chan struct{})
		runner.Stop(stop, func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			<-release
			return got.emit(ctx, event)
		})
		synctest.Wait()
		runner.report(got.emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, failure{})
		runner.report(got.emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, failure{})
		close(release)
		runner.wait.Wait()
		if len(got.events) != 3 || got.events[0].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED ||
			got.events[2].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING {
			t.Fatalf("The repeated stop left the replacement with reports %v.", states(got.events))
		}
	})
}

func TestPreviewMissingStopPrecedesNextStartFailure(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		runner := newRunner(t, t.TempDir())
		defer runner.Shutdown()
		got := newReports()
		release := make(chan struct{})
		stop := &linkv1.StopPreviewCommand{PreviewId: previewOne}
		runner.Stop(stop, func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			<-release
			return got.emit(ctx, event)
		})
		runner.Stop(stop, got.emit)
		// A missing folder target refuses the start without opening a port.
		runner.Run(&linkv1.RunPreview{PreviewId: previewOne}, got.emit)
		synctest.Wait()
		if len(got.events) != 0 {
			t.Errorf("Reports overtook the pending stop: %v.", states(got.events))
		}
		close(release)
		runner.wait.Wait()
		if len(got.events) != 2 || got.events[0].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED ||
			got.events[1].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED || got.events[1].FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT {
			t.Fatalf("The reports were %v, want stopped then failed.", states(got.events))
		}
	})
}

func TestPreviewRecoveryWaitsForCleanup(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		runner := newRunner(t, t.TempDir())
		defer runner.Shutdown()
		got := newReports()
		line := record{ID: previewOne, Group: 123}
		if err := runner.remember(line); err != nil {
			t.Fatal(err)
		}
		release := make(chan struct{})
		runner.recover(line, func(context.Context, record, time.Duration) { <-release })
		runner.Bind(t.Context(), got.emit)
		runner.Stop(&linkv1.StopPreviewCommand{PreviewId: previewOne}, got.emit)
		synctest.Wait()
		if len(got.events) != 0 {
			t.Errorf("Reports preceded cleanup: %v.", states(got.events))
		}
		if records, err := runner.readState(); err != nil || len(records) != 1 || records[0] != line {
			t.Errorf("During cleanup the records were %v, error %v.", records, err)
		}
		close(release)
		runner.wait.Wait()
		if len(got.events) != 1 || got.events[0].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED {
			t.Fatalf("Recovery reported %v, want one stop.", states(got.events))
		}
		if records, err := runner.readState(); err != nil || len(records) != 0 {
			t.Fatalf("After cleanup the records were %v, error %v.", records, err)
		}
	})
}

func TestPreviewStopRetriesAfterReportError(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	line := record{ID: previewOne}
	if err := runner.remember(line); err != nil {
		t.Fatal(err)
	}
	runner.recover(line, recoverGroup)
	runner.Bind(t.Context(), func(context.Context, *linkv1.Event) (uint64, error) {
		return 0, context.Canceled
	})
	runner.wait.Wait()
	if records, err := runner.readState(); err != nil || len(records) != 1 || records[0] != line {
		t.Fatalf("The failed report left records %v, error %v.", records, err)
	}
	got := newReports()
	runner.Stop(&linkv1.StopPreviewCommand{PreviewId: previewOne}, got.emit)
	runner.wait.Wait()
	if len(got.events) != 1 || got.events[0].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED {
		t.Fatalf("The retry reported %v, want one stop.", states(got.events))
	}
	if records, err := runner.readState(); err != nil || len(records) != 0 {
		t.Fatalf("The successful retry left records %v, error %v.", records, err)
	}
}

func TestPreviewStopRetainsIdenticalRestartRecord(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	defer runner.Shutdown()
	// A Windows job has no saved process group. Both runs have the same record.
	line := record{ID: previewOne}
	if err := runner.remember(line); err != nil {
		t.Fatal(err)
	}
	runner.recover(line, recoverGroup)
	runner.Bind(t.Context(), func(context.Context, *linkv1.Event) (uint64, error) {
		// The replacement can start as soon as the stop is numbered.
		runner.mu.Lock()
		runner.previews[line.ID] = &preview{id: line.ID, processRecord: line}
		delete(runner.ended, line.ID)
		runner.mu.Unlock()
		if err := runner.remember(line); err != nil {
			t.Errorf("Saving the replacement failed: %v.", err)
		}
		return 1, nil
	})
	runner.wait.Wait()
	if records, err := runner.readState(); err != nil || len(records) != 1 || records[0] != line {
		t.Fatalf("The old stop left records %v, error %v, want the replacement.", records, err)
	}
}

func TestPreviewStartRefusesWhileStopCleansUp(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	stop := &linkv1.StopPreviewCommand{PreviewId: previewOne}
	run := &linkv1.RunPreview{PreviewId: previewOne, FolderTarget: inWorktree()}
	cleanupStarted := make(chan struct{})
	finishCleanup := make(chan struct{})
	exited := make(chan struct{})
	oldRecord := record{ID: previewOne, Group: 123}
	newRecord := record{ID: previewOne, Group: 456}
	if err := runner.remember(oldRecord); err != nil {
		t.Fatal(err)
	}
	p := &preview{
		id: previewOne, stopped: make(chan struct{}), exited: exited, processRecord: oldRecord,
		stopTree: func(time.Duration) {
			close(cleanupStarted)
			<-finishCleanup
			close(exited)
		},
	}
	runner.previews[p.id] = p
	if outcome := runner.Run(run, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("Start while the preview is already held returned %v.", outcome)
	}
	if outcome := runner.Stop(stop, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("Stop returned %v.", outcome)
	}
	runner.wait.Add(1)
	go func() {
		defer runner.wait.Done()
		runner.endGroup(p)
		runner.finish(p, func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			// A new start can persist its process as soon as the stop report is sent.
			if err := runner.remember(newRecord); err != nil {
				return 0, err
			}
			return got.emit(ctx, event)
		}, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{})
	}()
	<-cleanupStarted
	outcome := runner.Run(run, got.emit)
	close(finishCleanup)
	if outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatalf("Start during cleanup returned %v, want failed.", outcome)
	}
	runner.wait.Wait()
	if len(got.events) != 1 || got.events[0].GetState() != linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED {
		t.Fatalf("The refused start and finished stop reported %v, want only stopped.", got.events)
	}
	if records, err := runner.readState(); err != nil || len(records) != 1 || records[0] != newRecord {
		t.Fatalf("The old preview's cleanup left records %v, error %v, want the new process's record.", records, err)
	}
}

// G2, the runner's half: a preview goes from starting to running, answers on loopback, and its stop
// ends its process group and reports it stopped.
func TestPreviewRunsAndStops(t *testing.T) {
	// Serial. Stopping the preview signals the server and its whole process group.
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	port := freePort(t)
	// The product runs as a child of the shell, so that the stop must reach the whole group.
	command := productCommand(t)
	if runtime.GOOS != "windows" {
		command = "sleep 300 & " + command
	}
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
	if _, ok := runner.endpoint(previewOne); ok {
		t.Fatal("a stopped preview still takes requests")
	}
}

func TestPreviewMemoryLimit(t *testing.T) {
	// The shell stays small. Only the child serving the product exceeds the test limit.
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	runner.memoryLimit = 16 << 20
	command := strings.Replace(productCommand(t), "=serve", "=memory", 1)
	if runtime.GOOS != "windows" {
		command = strings.Replace(command, " exec ", " ", 1) + "; wait"
	}
	req := &linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: command, Port: freePort(t)}
	got := newReports()
	runner.Run(req, got.emit)
	got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
	events := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	last := events[len(events)-1]
	if last.FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || !strings.Contains(last.Error, "memory limit") || strings.Contains(last.Error, "product listening") {
		t.Fatalf("The agent received %v.", last)
	}
	portReleased(t, req.Port)
	req.Command = productCommand(t)
	retry := newReports()
	runner.Run(req, retry.emit)
	retry.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
}

// A product that exits shows failed with its output, and the PORT of the preview reaches it.
func TestPreviewThatExitsFailsWithItsOutput(t *testing.T) {
	t.Parallel()
	runner := newRunner(t, t.TempDir())
	t.Cleanup(runner.Shutdown)
	got := newReports()
	port := freePort(t)
	command := `echo "port $PORT is mine" >&2; echo "cannot find module" ; exit 3`
	if runtime.GOOS == "windows" {
		command = `echo port %PORT% is mine & echo cannot find module & exit /b 3`
	}
	if outcome := runner.Run(&linkv1.RunPreview{FolderTarget: inWorktree(), PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: command, Port: port}, got.emit); outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatalf("outcome %v", outcome)
	}
	events := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	failed := events[len(events)-1]
	if failed.FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED || !strings.Contains(failed.GetError(), "port "+strconv.Itoa(int(port))+" is mine") || !strings.Contains(failed.GetError(), "cannot find module") {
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
	t.Parallel()
	output := newRing(outputKept)
	_, _ = output.Write([]byte(strings.Repeat("a", 100<<10) + "the end"))
	text := output.tail(errorBytes)
	if len(text) != errorBytes || !strings.HasSuffix(text, "the end") {
		t.Fatalf("the error has %d bytes and ends %q", len(text), text[len(text)-10:])
	}
}

// A port on which something answers already is refused, because the preview would look running.
func TestPreviewOnATakenPortFails(t *testing.T) {
	t.Parallel()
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
	if events := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED); events[0].FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE || events[0].GetError() != detailPortTaken {
		t.Fatalf("reports %v", events)
	}
}

// None of these failures needs a process, port, or installed sandbox.
func TestPreviewPreflightReasons(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reason web.PreviewFailureReason
	}{
		{"checkout", web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT},
		{"packages", web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES},
		{"sandbox", web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SANDBOX},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runner, err := New(Options{StateDir: t.TempDir(), SandboxProgram: func(context.Context) (string, error) { return "", fmt.Errorf("port in use") }})
			if err != nil {
				t.Fatal(err)
			}
			defer runner.Shutdown()
			req := &linkv1.RunPreview{PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "exit 0", FolderTarget: inWorktree()}
			switch tc.name {
			case "checkout":
				req.FolderTarget = nil
			case "packages":
				req.PreparePackages = true
				req.ComponentPath = "."
				if err := os.WriteFile(req.CheckoutPath+"/package.json", []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			got := newReports()
			if runner.Run(req, got.emit) != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
				t.Fatal("unexpected start")
			}
			reports := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
			if len(reports) != 1 || reports[0].FailureReason != tc.reason {
				t.Fatal(reports)
			}
		})
	}
}

func TestManagedPreviewChecksTheFolderWithoutInstalling(t *testing.T) {
	t.Parallel()
	r, err := New(Options{StateDir: t.TempDir(), SandboxProgram: func(context.Context) (string, error) { return "", fmt.Errorf("unexpected sandbox") }})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Shutdown()
	req := &linkv1.RunPreview{PreviewId: previewOne, CheckoutPath: t.TempDir(), Command: "exit 0", FolderTarget: inWorktree(), ComponentPath: "missing"}
	got := newReports()
	r.Run(req, got.emit)
	reports := got.wait(t, previewOne, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED)
	if reports[0].FailureReason != web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT {
		t.Fatal(reports)
	}
}
