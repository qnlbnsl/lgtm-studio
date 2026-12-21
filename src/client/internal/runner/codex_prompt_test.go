package runner

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// promptRaceInput is the adapter's input of a Codex session that answers a prompt before the write
// of the prompt returns, as a fast adapter on a loaded host does. When the prompt arrives, it sends
// the turn's first tool call and returns only once the turn's sender tries to number it.
type promptRaceInput struct {
	output  io.Writer
	frame   string
	emitted <-chan struct{}
}

func (w *promptRaceInput) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.output, w.frame); err != nil {
		return 0, err
	}
	<-w.emitted
	return len(p), nil
}

func (w *promptRaceInput) Close() error { return nil }

// Issue 1869: a Codex turn's first tool call can reach the turn's sender before the runner frees the
// room that a turn keeps for its proof. The sender then waits for the start's AgentStarted, which
// the runner numbers only after the prompt returns. The prompt must return without the sender.
func TestCodexPromptReturnsWhileTheFirstReportWaits(t *testing.T) {
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()

	synctest.Test(t, func(t *testing.T) {
		outputReader, outputWriter := io.Pipe()
		emitted := make(chan struct{})
		update := codexToolStart("call-a", "lgtm", "start_worker", true)
		update["jsonrpc"] = "2.0"
		line, err := json.Marshal(update)
		if err != nil {
			t.Fatal(err)
		}
		frame := string(line) + "\n"
		s := &acpSession{
			process: &guardProcess{Input: &promptRaceInput{output: outputWriter, frame: frame, emitted: emitted}, Output: outputReader},
			dir:     folder, harness: codexHarness, id: acpFixtureSession, ready: true,
			writer: make(chan struct{}, 1), done: make(chan struct{}), drained: make(chan struct{}),
		}
		go s.read()

		// The sender numbers a report only after the prompt returned, as turnReportReady waits for
		// the start's AgentStarted.
		returned := make(chan struct{})
		var once bool
		opts := OutputOptions{
			AgentID: runnerAgent, StartID: runnerStart, RunID: runnerRun, Turn: 1,
			TryEmit: func(ctx context.Context, _ *linkv1.Event) (bool, error) {
				if !once {
					once = true
					close(emitted)
				}
				select {
				case <-returned:
					return true, nil
				case <-ctx.Done():
					return false, ctx.Err()
				}
			},
		}
		prompted := make(chan error, 1)
		go func() {
			_, err := s.promptWithHooks(t.Context(), "Goal.", opts, acpPromptHooks{})
			prompted <- err
		}()
		select {
		case err := <-prompted:
			if err != nil {
				t.Errorf("the prompt failed: %v", err)
			}
		case <-time.After(time.Minute):
			t.Error("the prompt did not return while the turn's first report waited for it")
		}
		close(returned)

		_ = outputWriter.Close()
		_ = outputReader.Close()
		<-s.drained
		s.mu.Lock()
		pending := s.pending
		s.mu.Unlock()
		if pending != nil && pending.output != nil {
			pending.output.discard()
		}
	})
}
