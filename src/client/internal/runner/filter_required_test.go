package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"testing/synctest"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Issue 1781: a describer without the output filter refuses to start its harness, so nothing that
// the harness says can skip the screening.
func TestDescriberWithoutFilterRefuses(t *testing.T) {
	t.Parallel()
	started := false
	d := describer{
		stateDir: t.TempDir(),
		resolve:  func(context.Context, bool) (adapterLaunch, error) { return adapterLaunch{}, nil },
		start: func(context.Context, guardSpec) (*guardProcess, error) {
			started = true
			return nil, errors.New("the fixture starts no harness")
		},
	}
	report, err := d.Describe(t.Context(), "fixture-command", &linkv1.DescribeHarness{Harness: "claude"})
	if err != nil {
		t.Fatalf("the description returned %v", err)
	}
	if started {
		t.Error("a describer without the output filter started its harness")
	}
	if report.GetFailure() != linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER {
		t.Errorf("the description's result is %v, want the failure other", report.GetResult())
	}
}

// Issue 1781: a live session without the output filter refuses its configuration before it writes
// anything to the adapter.
func TestSessionWithoutFilterRefuses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		inputReader, inputWriter := io.Pipe()
		outputReader, outputWriter := io.Pipe()
		s := &acpSession{
			process: &guardProcess{Input: inputWriter, Output: outputReader},
			harness: codexHarness, id: outputSession,
			writer: make(chan struct{}, 1), done: make(chan struct{}), drained: make(chan struct{}),
		}
		go s.read()
		wrote := make(chan struct{}, 1)
		go func() {
			var buf [1]byte
			if n, _ := inputReader.Read(buf[:]); n > 0 {
				wrote <- struct{}{}
			}
		}()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := s.configure(ctx, &linkv1.StartAgent{PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW})
		if !errors.Is(err, acpSetupFailed) {
			t.Errorf("the configuration returned %v, want the setup failure", err)
		}
		select {
		case <-wrote:
			t.Error("a session without the output filter wrote to its adapter")
		default:
		}
		_ = outputWriter.Close()
		_ = inputReader.Close()
		<-s.drained
	})
}

// fixtureFilter passes every text and key. It serves the tests that do not test the screening,
// because a describer and a live session refuse to start without a filter (issue 1781).
func fixtureFilter() OutputFilter {
	return OutputFilter{
		NewText: func() TextStream { return &outputMaskStream{} },
		Display: outputDisplay,
		SafeKey: func(string) bool { return true },
	}
}

// openSession opens a session of Claude Code with the filter of fixtureFilter, as the runner gives
// a live session its filter.
func openSession(ctx context.Context, process *guardProcess, directory *os.File) (*acpSession, error) {
	session, err := openHarnessSession(ctx, process, directory, "", "")
	if session != nil {
		session.filter = fixtureFilter()
	}
	return session, err
}
