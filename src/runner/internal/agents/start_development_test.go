package agents

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// The server learns which tool a start waits for, so that it does not end the start in the meantime. A
// handover to another keeper has no time limit on the server, and reports nothing.
func TestStartReportsTheToolItInstalls(t *testing.T) {
	// Serial. This case replaces the transport of the default client.
	asked := blockToolDownloads(t)
	for name, starting := range map[string]bool{"a start": true, "a handover": false} {
		t.Run(name, func(t *testing.T) {
			r, _ := newSignInRunner(t, &signInFetcherDouble{})
			reports := make(chan *linkv1.Event, 4)
			r.opts.Emit = func(_ context.Context, event *linkv1.Event) (uint64, error) { reports <- event; return 1, nil }
			folder, err := os.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer folder.Close()
			needTool(t, r, folder.Name())
			l := newLead(signInTestAgent, signInTestStart, runnerRun)
			l.preparing, l.checkout = starting, &folders.Reserved{Dir: folder, Path: folder.Name()}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			ended := make(chan error, 1)
			go func() { _, err := r.prepareStartDevelopment(ctx, l); ended <- err }()
			select {
			case <-asked:
			case err := <-ended:
				t.Fatalf("the start ended before the installation: %v", err)
			}
			cancel()
			if err := <-ended; err == nil {
				t.Fatal("the start went on without its tool")
			}
			close(reports)
			var tools []string
			for event := range reports {
				report := event.GetAgentStartInstalling()
				if report.GetAgentId() != l.agent || report.GetStartId() != l.id || report.GetRunId() != l.run || !event.GetHappenedAt().IsValid() {
					t.Errorf("the report names another start or no time: %v", event)
				}
				tools = append(tools, report.GetTool())
			}
			want := []string{"node"}
			if !starting {
				want = nil
			}
			if !slices.Equal(tools, want) {
				t.Errorf("the runner reported %q, want %q", tools, want)
			}
		})
	}
}
