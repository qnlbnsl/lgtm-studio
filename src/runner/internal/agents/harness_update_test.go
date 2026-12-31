package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestHarnessUpdateWaitsForTool(t *testing.T) {
	f := newRunnerFixture(t, buildACPFixture(t), 2)
	dir := f.repo(t, "lead")
	finish := acpFields{"method": "session/update", "params": json.RawMessage(`{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"tool_call_update","toolCallId":"fixture-held-tool","status":"completed"}}`)}
	f.script(t, runnerStart, acpAutoScript().turn(runnerGoal).toolCall().wait("finish").frame(finish).wait("stay"), false)
	f.start(t, runnerAgent, runnerStart, dir, nil).require(t, runnerDone)
	stop := func(id string) *runnerAction {
		return f.admit(t, &linkv1.Command{Id: id, Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart, HarnessUpdate: true, MayRefuse: true, KeepCheckout: true}}}, nil)
	}
	status := func(want linkv1.ToolStatus) {
		f.waitReport(t, func(e *linkv1.Event) bool { return e.GetThreadOutput().GetTool().GetStatus() == want })
	}
	status(linkv1.ToolStatus_TOOL_STATUS_PENDING)
	stop("during").require(t, actionFailed)
	f.requireNoRelease(t, runnerStart)
	f.release(t, dir, "finish")
	status(linkv1.ToolStatus_TOOL_STATUS_COMPLETED)
	stop("after").require(t, runnerDone)
}

func TestHarnessUpdateProgress(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "8")
		io.WriteString(w, "12345678")
	}))
	defer server.Close()
	var events []*linkv1.HarnessInstallOutput
	old, last := filepath.Join(t.TempDir(), "old"), filepath.Join(t.TempDir(), "last")
	since := time.Now().Add(-time.Hour).Truncate(time.Second)
	for path, at := range map[string]time.Time{old: since.Add(-time.Hour), last: since} {
		if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	ctx := WithInstallOutput(t.Context(), func([]byte) {})
	ctx = WithInstallProgress(ctx, func(e *linkv1.HarnessInstallOutput) { events = append(events, e) })
	d := describer{harness: "codex", resolve: func(ctx context.Context, _ bool) (adapterLaunch, error) {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
		body, err := openHarnessDownload(server.Client(), req, time.Second)
		if err != nil {
			return adapterLaunch{}, err
		}
		defer body.Close()
		if _, err = io.ReadFull(body, make([]byte, 2)); err != nil {
			return adapterLaunch{}, err
		}
		_, err = io.Copy(io.Discard, body)
		return adapterLaunch{Members: map[string][32]byte{old: {}, last: {}}}, err
	}}
	d.installing(ctx, &linkv1.DescribeHarness{Install: true})
	if _, err := d.resolve(ctx, true); err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Version != codexRelease || events[1].GetDownloadPercent() != 25/uint32(len(PinnedParts("codex"))) || !events[2].Downloaded.AsTime().Equal(since) {
		t.Fatalf("Unexpected progress %v", events)
	}
}
