package link

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// writeProgram writes a program that the test runs next. No other test starts a process meanwhile: such a
// process would hold the file open for writing until its own program begins, and the system refuses to
// run a file that is open for writing.
func writeProgram(t *testing.T, path, text string) {
	t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestScanReportsRestoredIsolationBeforeHarnesses(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the test uses a stand-in for bubblewrap")
	}
	home := t.TempDir()
	program := filepath.Join(home, "bwrap")
	writeProgram(t, program, "#!/bin/sh\nexit 1\n")
	isolation := agents.NewIsolation(t.Context(), agents.IsolationOptions{
		StateFolder: filepath.Join(home, "state"), Home: home, Bubblewrap: program,
		Pasta: filepath.Join(home, "missing-pasta"),
	})
	probes := fixtureReportProbes()
	scan := probes.scan
	const works = linkv1.IsolationState_ISOLATION_STATE_WORKS
	probes.scan = func(ctx context.Context, opts harness.ScanOptions) []harness.Found {
		if got := isolation.Facts().GetState(); got != works {
			t.Errorf("sandbox state when scanning harnesses = %s, want Works", got)
		}
		return scan(ctx, opts)
	}
	var reports []*linkv1.Event
	r := newReporter(config.Settings{}, "v", harness.ScanOptions{},
		func(payload []byte) (uint64, error) {
			event, err := decodeReport(payload)
			if err != nil {
				return 0, err
			}
			reports = append(reports, event)
			return uint64(len(reports)), nil
		}, nil, probes)
	r.useIsolation(isolation)
	if err := r.captureFacts(); err != nil {
		t.Fatal(err)
	}
	if len(reports) != 1 {
		t.Fatalf("initial report count = %d, want 1", len(reports))
	}
	if got := reports[0].GetFacts().GetIsolation().GetState(); got != linkv1.IsolationState_ISOLATION_STATE_REFUSED {
		t.Fatalf("initial sandbox state = %s, want Refused", got)
	}

	// The replacement supplies the version and the result of the probe subprocess.
	const restoredProgram = `#!/bin/sh
if [ "$1" = --version ]; then
  echo 'bubblewrap 0.11.0'
else
  echo 'sandbox-probe ok'
fi
`
	writeProgram(t, program, restoredProgram)
	if committed, err := r.scanHarnesses(t.Context(), true); err != nil || !committed {
		t.Fatalf("requested scan committed = %t, error = %v", committed, err)
	}
	if len(reports) != 3 {
		t.Fatalf("report count after the restore = %d, want 3", len(reports))
	}
	restored, inventory := reports[1], reports[2]
	if got := restored.GetFacts().GetIsolation().GetState(); got != works {
		t.Errorf("first report after the restore is %T with isolation %s, want Facts with Works", restored.GetReport(), got)
	}
	if inventory.GetHarnessesFound() == nil {
		t.Errorf("second report after the restore is %T, want HarnessesFound", inventory.GetReport())
	}
}

func TestIsolationRefusalCanBeEncodedAndReplayed(t *testing.T) {
	t.Parallel()
	const reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_ISOLATION_UNAVAILABLE
	event := &linkv1.Event{
		HappenedAt: timestamppb.New(tNow),
		Report: &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
			AgentId: sprint5ID(1), StartId: sprint5ID(2), RunId: sprint5ID(3), Reason: reason,
		}},
	}
	payload, err := (*OutgoingFilter)(nil).encodeFilteredReport(event)
	if err != nil {
		t.Fatalf("encoding the isolation start refusal for the outbox: %v", err)
	}
	replayed, err := decodeNumberedReport(1, payload)
	if err != nil {
		t.Fatalf("decoding the isolation start refusal for replay: %v", err)
	}
	if got := replayed.GetAgentStartFailed().GetReason(); got != reason {
		t.Errorf("replayed start failure reason = %s, want %s", got, reason)
	}
}

func TestCodexExternalSandboxFactReplay(t *testing.T) {
	t.Parallel()
	probe := sandbox.Result{Kind: sandbox.KindSeatbelt, State: sandbox.StateWorks, CodexExternalSandbox: true}
	event := &linkv1.Event{
		HappenedAt: timestamppb.New(tNow),
		Report:     &linkv1.Event_Facts{Facts: &linkv1.Facts{Os: "macOS", Cores: 2, Isolation: probe.Proto()}},
	}
	payload, err := (*OutgoingFilter)(nil).encodeFilteredReport(event)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := decodeNumberedReport(1, payload)
	if err != nil {
		t.Fatal(err)
	}
	got := replayed.GetFacts().GetIsolation()
	if !got.GetCodexExternalSandbox() || len(got.GetNestedHarnesses()) != 0 {
		t.Fatalf("Expected external isolation without nesting, got %v.", got)
	}
	got.State = linkv1.IsolationState_ISOLATION_STATE_REFUSED
	if validIsolation(got) {
		t.Error("A refused Seatbelt probe cannot report external isolation for Codex.")
	}
	got.State = linkv1.IsolationState_ISOLATION_STATE_WORKS
	got.Kind = linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP
	if validIsolation(got) {
		t.Error("A bubblewrap probe cannot report external isolation for Codex.")
	}
}
