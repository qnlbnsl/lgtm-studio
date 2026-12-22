package app

import (
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/debuglog"
	"github.com/qnlbnsl/lgtm-studio/src/internal/testtime"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDebugObserverRetainsReportDuringSecretContention(t *testing.T) {
	t.Parallel()
	entered, release := make(chan struct{}), make(chan struct{})
	filter := link.NewCheckedOutgoingFilter(func() ([]string, error) { close(entered); <-release; return []string{"registered-secret"}, nil })
	refreshed := make(chan struct{})
	go func() { defer close(refreshed); _ = filter.Refresh() }()
	<-entered
	collector, err := debuglog.NewCollector(filepath.Join(t.TempDir(), "logs"), map[string]string{"sender": "test-token"}, debuglog.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	defer collector.Close()
	server := httptest.NewTLSServer(collector)
	defer server.Close()
	credential := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(credential, []byte("test-token"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := debuglog.StartProcess(&debuglog.ProcessConfig{HelperConfig: debuglog.HelperConfig{Destination: strings.TrimPrefix(server.URL, "https://"), Pin: debuglog.CertificatePin(server.Certificate()), CredentialFile: credential, Session: "0123456789abcdef0123456789abcdef"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	delivered := make(chan *linkv1.Event, 1)
	attempted := make(chan struct{}, 1)
	observe := debugObserver(func(e *linkv1.Event, snapshot func() ([]string, bool)) {
		p.CaptureDeferred(64, func() func() ([]debuglog.Input, []string, bool) {
			return func() ([]debuglog.Input, []string, bool) {
				values, ok := snapshot()
				select {
				case attempted <- struct{}{}:
				default:
				}
				if !ok {
					return nil, nil, false
				}
				if len(values) != 1 || values[0] != "registered-secret" {
					return nil, nil, false
				}
				delivered <- e
				return []debuglog.Input{{Component: "adapter", Message: "registered-secret ordinary output", Final: true}}, values, true
			}
		})
	}, filter)
	event := &linkv1.Event{}
	observe(event, nil)
	select {
	case <-attempted:
	case <-time.After(testtime.Prompt(t, time.Second)):
		close(release)
		t.Fatal("observer did not queue the report for background snapshot")
	}
	close(release)
	<-refreshed
	select {
	case got := <-delivered:
		if got != event {
			t.Fatal("observer changed report")
		}
	case <-time.After(testtime.Prompt(t, time.Second)):
		t.Fatal("busy snapshot silently dropped an accepted report")
	}
	p.Close()
	if s := p.Stats(); s.InputChunks != 0 {
		t.Fatalf("contention lost the report: %+v", s)
	}
}
