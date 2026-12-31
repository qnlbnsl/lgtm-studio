package mockups

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"connectrpc.com/connect"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
)

func TestPreviewLoadFailureScope(t *testing.T) {
	t.Parallel()
	var guard previewFailures
	key := previewAttempt{"team", 4, 12}
	if guard.record(key, true) != 1 || guard.record(key, true) != 2 {
		t.Fatal("paused early")
	}
	guard.record(key, false)
	if guard.record(key, true) != 1 || guard.record(key, true) != 2 || guard.record(key, true) != 3 {
		t.Fatal("expected three consecutive failures")
	}
	if !guard.paused(key) {
		t.Fatal("next load would repeat")
	}
	for _, other := range []previewAttempt{{"other", 4, 12}, {"team", 5, 12}, {"team", 4, 13}} {
		if guard.paused(other) {
			t.Fatal("pause crossed scope")
		}
	}
	// A late completion of a parallel call must not reopen the batch.
	guard.record(key, false)
	if !guard.paused(key) {
		t.Fatal("late completion reset a stopped batch")
	}
	response, err := (&Service{previewLoads: previewFailures{failures: map[previewAttempt]int{key: 3}}}).inspectSavedPreview(t.Context(), key, target{}, nil, "", mockRevision{})
	if err != nil || response.GetRefusal().GetSentence() != pausedMessage {
		t.Fatal(response, err)
	}
}

func TestPreviewFailureUsesNetworkEvidence(t *testing.T) {
	t.Parallel()
	if err := loadError([]byte(`{"before":{"text":"","elements":0},"errors":["script failed to load"]}`)); err != nil {
		t.Fatal(err)
	}
	err := loadError([]byte(`{"loadFailure":{"type":"script","status":502}}`))
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatal(err)
	}
}

type interruptedPreview struct {
	calls   int
	failure error
}

func (m *interruptedPreview) Call(ctx context.Context, id string, r machinecalls.Request) (machinecalls.Result, error) {
	m.calls++
	if m.calls == 1 {
		return machinecalls.Result{}, m.failure
	}
	return (flowMachine{}).Call(ctx, id, r)
}
func TestPreviewRetriesOnlyUnavailableCommittedAsset(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		failure error
		calls   int
		status  int
	}{{machinecalls.NotConnected(), 2, 200}, {connect.NewError(connect.CodeNotFound, errNotFound), 1, 404}} {
		m := &interruptedPreview{failure: test.failure}
		s := New(Options{Machines: m})
		frame, _ := s.previewPage("flows/empty.html", mockRevision{place: place{machine: "flow-machine", checkout: "/checkout"}, record: &linkv1.RecordMocksRequest{Commit: strings.Repeat("a", 40)}}, new(previewInputs))
		w := httptest.NewRecorder()
		frame.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if m.calls != test.calls || w.Code != test.status {
			t.Fatal(m.calls, w.Code)
		}
	}
}

// fileMachine holds the same files in every commit, until it goes away.
type fileMachine struct {
	reads map[string]int
	gone  bool
}

func (m *fileMachine) Call(_ context.Context, _ string, r machinecalls.Request) (machinecalls.Result, error) {
	file := r.Call.GetReadFile()
	m.reads[file.GetCommit()[:1]+file.GetPath()]++
	if m.gone {
		return machinecalls.Result{}, connect.NewError(connect.CodeNotFound, errNotFound)
	}
	body := []byte(file.GetCommit())
	return machinecalls.Result{Data: body, Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: uint64(len(body))}}}}, nil
}

// slowMachine answers once the test lets it, and counts the reads.
type slowMachine struct {
	reads  atomic.Int32
	answer chan struct{}
}

func (m *slowMachine) Call(ctx context.Context, _ string, _ machinecalls.Request) (machinecalls.Result, error) {
	m.reads.Add(1)
	select {
	case <-m.answer:
	case <-ctx.Done():
		return machinecalls.Result{}, ctx.Err()
	}
	return machinecalls.Result{Data: []byte("file"), Reply: &linkv1.CallReply{Result: &linkv1.CallReply_ReadFile{ReadFile: &linkv1.FileInfo{Size: 4}}}}, nil
}

// Several requests wait for one read, and it goes on when the first of them leaves.
func TestParallelRequestsReadAPageFileOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		m := &slowMachine{answer: make(chan struct{})}
		s := New(Options{Machines: m})
		frame, _ := s.previewPage("site/page.html", mockRevision{place: place{machine: "one", checkout: "/checkout"}, record: &linkv1.RecordMocksRequest{Commit: strings.Repeat("a", 40)}}, nil)
		leaving, leave := context.WithCancel(t.Context())
		get := func(ctx context.Context) chan string {
			done := make(chan string, 1)
			go func() {
				w := httptest.NewRecorder()
				frame.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/app.js", nil))
				done <- w.Body.String()
			}()
			synctest.Wait()
			return done
		}
		first, second, third := get(leaving), get(t.Context()), get(t.Context())
		leave()
		<-first
		close(m.answer)
		if a, b := <-second, <-third; a != "file" || b != "file" || m.reads.Load() != 1 {
			t.Fatal(a, b, m.reads.Load())
		}
		s.saved.drop()
		synctest.Wait()
	})
}

func TestSavedPageFilesAreReadOnce(t *testing.T) {
	t.Parallel()
	m := &fileMachine{reads: map[string]int{}}
	s := New(Options{Machines: m})
	get := func(commit, name string, inspection bool) (int, string) {
		var inputs *previewInputs
		if inspection {
			inputs = new(previewInputs)
		}
		frame, _ := s.previewPage("site/page.html", mockRevision{place: place{machine: "one", checkout: "/checkout"}, record: &linkv1.RecordMocksRequest{Commit: commit}}, inputs)
		w := httptest.NewRecorder()
		frame.ServeHTTP(w, httptest.NewRequest("GET", "/"+name, nil))
		return w.Code, w.Body.String()
	}
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for range 2 {
		for _, commit := range []string{a, b} {
			for _, name := range []string{"", "app.js"} {
				if code, body := get(commit, name, true); code != 200 || body != commit {
					t.Fatal(name, code, body)
				}
			}
		}
	}
	// The page itself is read each time, so the machine still decides.
	if m.reads["asite/page.html"] != 2 || m.reads["asite/app.js"] != 1 || m.reads["bsite/app.js"] != 1 {
		t.Fatal(m.reads)
	}
	// The owner's frame uses the kept files, also for the page, because opening it checked the access.
	for range 2 {
		for _, name := range []string{"", "app.js"} {
			if code, body := get(a, name, false); code != 200 || body != a {
				t.Fatal(name, code, body)
			}
		}
	}
	if m.reads["asite/page.html"] != 3 || m.reads["asite/app.js"] != 1 {
		t.Fatal("the owner's frame read a kept file again", m.reads)
	}
	m.gone = true
	if code, _ := get(a, "", true); code != 404 {
		t.Fatal("a page opened without its machine", code)
	}
	s.saved.drop()
	if code, _ := get(a, "app.js", true); code != 404 {
		t.Fatal("a dropped file is still served", code)
	}
}

func TestSavedFilesStayWithinTheirBudget(t *testing.T) {
	t.Parallel()
	var files savedFiles
	key := func(n int) savedFileKey { return savedFileKey{name: strconv.Itoa(n)} }
	block := make([]byte, savedFileLimit)
	for n := range 9 {
		files.put(key(n), block)
		files.get(key(0))
	}
	if _, ok := files.get(key(0)); !ok || files.bytes > savedFilesBytes {
		t.Fatal("the file in use was dropped", files.bytes)
	}
	if _, ok := files.get(key(1)); ok {
		t.Fatal("the oldest file stayed")
	}
	files.put(key(10), make([]byte, savedFileLimit+1))
	if _, ok := files.get(key(10)); ok {
		t.Fatal("a file over the limit was kept")
	}
	// A file read in pieces leaves a larger buffer, which counts or goes.
	files.drop()
	for n := range 40 {
		grown := make([]byte, savedFileLimit/4, savedFileLimit)
		files.put(key(n), grown)
	}
	held := 0
	for entry := files.order.Front(); entry != nil; entry = entry.Next() {
		held += cap(entry.Value.(savedFile).data)
	}
	if held == 0 || held > savedFilesBytes {
		t.Fatal("the kept buffers are over the budget", held)
	}
	// Empty files count too, also when several reviews store them at once.
	var group sync.WaitGroup
	for worker := range 4 {
		group.Go(func() {
			for n := range savedFilesBytes / savedFileEntry / 2 {
				files.put(key(100+worker<<20+n), nil)
				files.get(key(100 + n))
			}
		})
	}
	group.Wait()
	if len(files.files) > savedFilesBytes/savedFileEntry || len(files.files) != files.order.Len() || files.bytes > savedFilesBytes {
		t.Fatal(len(files.files), files.order.Len(), files.bytes)
	}
}

func TestRepeatedBrokenPreviewsStopLaunchingBrowser(t *testing.T) {
	t.Parallel()
	listener := display.New(display.Options{Ports: []int{0}, BindHost: "127.0.0.1"})
	defer listener.Close()
	var requests atomic.Int32
	browser := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(`{"loadFailure":{"type":"script","status":502},"before":{"elements":1}}`))
	}))
	defer browser.Close()
	s := New(Options{Display: listener, ReviewBrowserURL: browser.URL})
	key := previewAttempt{"test", 5, 8}
	saved := mockRevision{number: 8, record: &linkv1.RecordMocksRequest{Commit: strings.Repeat("a", 40)}}
	check := func(want string) {
		t.Helper()
		response, err := s.inspectSavedPreview(t.Context(), key, target{projectID: "test"}, &linkv1.ReadDesignRecordRequest{}, "design/mockups/screens/test.html", saved)
		if err != nil || response.GetReadDesignRecord() != nil || !strings.Contains(response.GetRefusal().GetSentence(), want) {
			t.Fatal(response, err)
		}
	}
	check("HTTP 502")
	check("Stop the batch")
	check(pausedMessage)
	check(pausedMessage)
	if requests.Load() != 3 {
		t.Fatal(requests.Load())
	}
	key.turn++
	check("HTTP 502")
	if requests.Load() != 4 {
		t.Fatal(requests.Load())
	}
}

func TestLivePreviewFailures(t *testing.T) {
	for report, want := range map[string]web.PreviewFailureReason{
		`{"loadFailure":{"type":"document","status":404}}`:                            web.PreviewFailureReason_PREVIEW_FAILURE_REASON_DOCUMENT,
		`{"loadFailure":{"type":"script","status":502}}`:                              web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT,
		`{"loadFailure":{"type":"stylesheet"}}`:                                       web.PreviewFailureReason_PREVIEW_FAILURE_REASON_STYLESHEET,
		`{"runtimeFailure":true}`:                                                     0,
		`{"runtimeFailure":true,"loadFailure":{"type":"script"}}`:                     web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SCRIPT,
		`{"loadFailure":{"type":"image"}}`:                                            0,
		`{"before":{"text":"script failed"},"errors":["failed"],"consoleError":true}`: 0,
	} {
		if got := liveFailure([]byte(report)); got != want {
			t.Fatal(report, got)
		}
	}
}
