package app

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

const (
	credentialAgent = "019ad200-0000-7000-8000-000000000001"
	credentialStart = "019ad200-0000-7000-8000-000000000002"
	credentialRun   = "019ad200-0000-7000-8000-000000000003"
)

func TestSprint5CredentialRefresh(t *testing.T) {
	t.Parallel()
	t.Run("rotate pause stop and recover", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, ".credentials.json")
		common := strings.Join([]string{"planted", "rotation", "fixture", ""}, "-")
		previous, next := common+"previous", common+"replacement"
		previousRefresh := strings.Join([]string{"planted", "earlier", "refresh", "fixture"}, "-")
		nextRefresh := strings.Join([]string{"planted", "later", "refresh", "fixture"}, "-")
		requireSprint5CredentialFile(t, path, previous, previousRefresh)
		filter := link.NewCheckedOutgoingFilter(claudeRunnerSignInReader(func(string) string { return "" }, path, false))

		synctest.Test(t, func(t *testing.T) {
			if err := filter.Refresh(); err != nil || !filter.ContainsSecret(previous) || !filter.ContainsSecret(previousRefresh) {
				t.Error("priming did not register both readable sign-in values")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			reader, script := io.Pipe()
			defer script.Close()

			ready, stop := make(chan struct{}, 1), make(chan *linkv1.StopAgent, 1)
			var wire []*linkv1.Event
			var log bytes.Buffer
			logger := newOutgoingLogger(&log, filter)
			opts := sprint5CredentialOptions(filter, &wire)
			opts.Ready, opts.Stop = ready, stop
			opts.Diagnostic = func(message string) { logger.Warn(message) }
			stopped := false
			peak := 0
			opts.Credit = func(n int) {
				peak = max(peak, n)
				if n < 0 || n > 65_536 {
					t.Error("credential pause charged more than the shared byte budget")
				}
			}
			opts.StopGroup = func(context.Context) error {
				stopped = true
				return script.Close()
			}
			opts.End = func(_ context.Context, reason linkv1.AgentReportReason) error {
				if !stopped || reason != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
					t.Error("release preceded confirmation of the stopped group")
				}
				wire = append(wire, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
					AgentId: credentialAgent, StartId: credentialStart, RunId: credentialRun, Reason: reason,
				}}})
				return nil
			}
			done := make(chan error, 1)
			go func() { done <- runner.RunOutput(ctx, bufio.NewReaderSize(reader, 16), opts) }()
			writeCredentialScript(t, script, credentialFrame("before "+common))
			time.Sleep(300 * time.Millisecond)
			synctest.Wait()
			if len(wire) != 1 || wire[0].GetThreadOutput().GetText().GetText() != "before " {
				t.Fatal("the first timer did not retain the sign-in tail and emit the safe prefix")
			}

			requireSprint5CredentialFile(t, path, next, nextRefresh)
			ready <- struct{}{}
			writeCredentialScript(t, script, credentialFrame("replacement "+previous+" "+previousRefresh+" "+nextRefresh+" tail "+common))
			if err := os.Remove(path); err != nil {
				t.Fatal("could not remove the expected synthetic credential file")
			}
			if filter.Refresh() == nil {
				t.Error("absence of an expected credential source did not pause screening")
			}
			time.Sleep(600 * time.Millisecond)
			synctest.Wait()
			if len(wire) != 1 || peak == 0 {
				t.Error("screening passed affected output or held it outside of measured credit")
			}

			stop <- &linkv1.StopAgent{AgentId: credentialAgent, StartId: credentialStart}
			synctest.Wait()
			if !stopped || len(wire) != 1 {
				t.Fatal("the group did not stop independently of the paused output and release")
			}
			requireSprint5CredentialFile(t, path, next, nextRefresh)
			select {
			case ready <- struct{}{}:
			default:
			}
			time.Sleep(300 * time.Millisecond)
			requireSprint5CredentialDone(t, done)
			if len(wire) != 3 || wire[2].GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
				t.Fatal("safe refresh did not drain the held text before release")
			}
			recovered := wire[1].GetThreadOutput().GetText()
			if recovered.GetText() != "[redacted] [redacted] [redacted] [redacted] tail "+common ||
				recovered.GetPosition() != uint32(len("before ")) ||
				wire[1].GetThreadOutput().GetItemId() != wire[0].GetThreadOutput().GetItemId() {
				t.Error("refresh lost or exposed accepted text, or changed its committed offset")
			}
			logger.Warn("screened fixture diagnostic", "detail", previous+" "+next+" "+previousRefresh+" "+nextRefresh)
			requireOutgoingSafe(t, "diagnostics", log.Bytes(), previous, next, previousRefresh, nextRefresh)
			for _, event := range wire {
				encoded, err := proto.Marshal(event)
				if err != nil {
					t.Fatal("could not encode the screened event")
				}
				requireOutgoingSafe(t, "event bytes", encoded, previous, next, previousRefresh, nextRefresh)
			}
		})
	})

	t.Run("keychain only source", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		path := filepath.Join(dir, ".credentials.json")
		env := func(key string) string {
			if key == "HOME" {
				return dir
			}
			return ""
		}
		filter := link.NewCheckedOutgoingFilter(claudeRunnerSignInReader(env, path, true))
		if err := filter.Refresh(); err != nil {
			t.Error("a keychain-only source was treated as an unavailable expected file")
		}
		synctest.Test(t, func(t *testing.T) {
			var wire []*linkv1.Event
			done := make(chan error, 1)
			go func() {
				done <- runner.RunOutput(t.Context(), bufio.NewReader(strings.NewReader(credentialFrame("safe output 雪"))),
					sprint5CredentialOptions(filter, &wire))
			}()
			requireSprint5CredentialDone(t, done)
			if len(wire) != 1 || wire[0].GetThreadOutput().GetText().GetText() != "safe output 雪" {
				t.Error("the keychain-only fixture did not preserve safe output")
			}
		})
	})

	t.Run("malformed expected source", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), ".credentials.json")
		if err := os.WriteFile(path, []byte("{incomplete"), 0o600); err != nil {
			t.Fatal("could not write the malformed credential fixture")
		}
		filter := link.NewCheckedOutgoingFilter(claudeRunnerSignInReader(func(string) string { return "" }, path, false))
		if filter.Refresh() == nil {
			t.Error("an unreadable expected sign-in value was accepted as ordinary absence")
		}
	})
}

func requireSprint5CredentialFile(t *testing.T, path, access, refresh string) {
	t.Helper()
	if err := replaceOutgoingCredentials(path, access, refresh); err != nil {
		t.Fatal("could not replace the synthetic sign-in file")
	}
}

func sprint5CredentialOptions(filter *link.OutgoingFilter, wire *[]*linkv1.Event) runner.OutputOptions {
	return runner.OutputOptions{
		AgentID: credentialAgent, StartID: credentialStart, RunID: credentialRun, SessionID: "fixture-session", Turn: 1,
		Filter: runner.OutputFilter{
			NewText: func() runner.TextStream { return filter.NewTextStream() },
			Display: func(text string, _ int) string { return filter.MaskText(text) },
			SafeKey: func(key string) bool { return !filter.ContainsSecret(key) },
		},
		Refresh: filter.Refresh,
		TryEmit: func(_ context.Context, event *linkv1.Event) (bool, error) {
			*wire = append(*wire, proto.CloneOf(event))
			return true, nil
		},
	}
}

func credentialFrame(text string) string {
	encoded, _ := json.Marshal(text)
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fixture-session","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` +
		string(encoded) + "}}}}\n"
}

func writeCredentialScript(t *testing.T, script *io.PipeWriter, frame string) {
	t.Helper()
	written := make(chan error, 1)
	go func() { _, err := io.WriteString(script, frame); written <- err }()
	synctest.Wait()
	select {
	case err := <-written:
		if err != nil {
			t.Fatal("the scripted credential frame could not be written")
		}
	default:
		t.Fatal("the output reader did not receive the scripted credential frame")
	}
}

func requireSprint5CredentialDone(t *testing.T, done <-chan error) {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal("credential output shutdown returned an error")
		}
	default:
		t.Fatal("credential output did not finish after safe refresh")
	}
}
