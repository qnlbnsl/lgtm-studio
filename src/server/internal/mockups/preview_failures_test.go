package mockups

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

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
		frame, _ := s.previewPage("flows/empty.html", mockRevision{place: place{machine: "flow-machine", checkout: "/checkout"}, record: &linkv1.RecordMocksRequest{Commit: strings.Repeat("a", 40)}})
		w := httptest.NewRecorder()
		frame.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if m.calls != test.calls || w.Code != test.status {
			t.Fatal(m.calls, w.Code)
		}
	}
}

func TestSavedPageFilesAreReadOnce(t *testing.T) {
	t.Parallel()
	m := &interruptedPreview{calls: 1}
	s := New(Options{Machines: m})
	open := func(commit string) int {
		frame, _ := s.previewPage("flows/empty.html", mockRevision{place: place{machine: "flow-machine", checkout: "/checkout"}, record: &linkv1.RecordMocksRequest{Commit: commit}})
		w := httptest.NewRecorder()
		frame.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		return w.Code
	}
	full := strings.Repeat("a", 40)
	if open(full) != 200 || open(full) != 200 || m.calls != 2 {
		t.Fatal("a saved file was read again", m.calls)
	}
	// Another commit never gets these bytes, and a refusal is not kept.
	if open(strings.Repeat("b", 40)) == 200 || open(strings.Repeat("b", 40)) == 200 || m.calls != 4 {
		t.Fatal("the commit does not separate saved files", m.calls)
	}
	s.saved.drop()
	if open(full) != 200 || m.calls != 5 {
		t.Fatal("dropped files are still served", m.calls)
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
	if _, ok := files.get(key(0)); !ok || files.bytes != savedFilesBytes {
		t.Fatal("the file in use was dropped", files.bytes)
	}
	if _, ok := files.get(key(1)); ok {
		t.Fatal("the oldest file stayed")
	}
	files.put(key(10), make([]byte, savedFileLimit+1))
	if _, ok := files.get(key(10)); ok {
		t.Fatal("a file over the limit was kept")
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
