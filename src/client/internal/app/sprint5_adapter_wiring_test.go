package app

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/client/internal/runner"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestSprint5NormalStartUsesAdapterCache(t *testing.T) {
	opts, _ := appOptions(t)
	if os.Mkdir(opts.StateDir, 0o700) != nil {
		t.Fatal("could not prepare a private state directory")
	}
	checkout := sprint5AppCheckout(t, filepath.Dir(opts.StateDir), "lead")
	settings := link.RunOptions{Filter: link.NewOutgoingFilter(), Settings: config.Settings{AgentLimit: 1}}
	if configureRunner(&settings, opts, opts.StateDir) != nil || settings.NewRunner == nil {
		t.Fatal("normal client configuration did not compose the runner")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var probes, installs, fetches atomic.Int32
	ctx = runner.WithAdapterCacheHooks(ctx, func(context.Context, string) (io.ReadCloser, error) {
		fetches.Add(1)
		return nil, errors.New("the fixture transport has no archive")
	}, func(install bool) {
		probes.Add(1)
		if install {
			installs.Add(1)
		}
	})

	var r *runner.Runner
	reports := make(chan *linkv1.Event, 1)
	const runID = "fixture-run"
	r, err := settings.NewRunner(ctx, runner.Runtime{
		RunID: runID,
		Emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			if event.GetAgentStartFailed() == nil {
				return 0, errors.New("unexpected report from a start with an empty adapter cache")
			}
			return r.CommitRelease(event, func() (uint64, error) {
				select {
				case reports <- event:
					return 1, nil
				case <-ctx.Done():
					return 0, ctx.Err()
				}
			})
		},
	})
	if err != nil {
		t.Fatal("could not open the normally configured runner")
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if r.Shutdown(ctx) != nil {
			t.Error("the normally configured runner did not shut down")
		}
	})

	start := sprint5AppStart(1793, 1794, checkout)
	before := probes.Load()
	outcome, err := r.Start(ctx, start.GetId(), start.GetStartAgent(), func() bool { return true })
	if probes.Load() <= before {
		t.Error("opening a start on the normal client did not reach the adapter cache")
	}
	if installs.Load() != 0 || fetches.Load() != 0 {
		t.Error("opening a start on the normal client enabled installation or tried to fetch an archive")
	}
	if err != nil || outcome != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatal("the start with an empty adapter cache did not settle as failed")
	}
	select {
	case event := <-reports:
		failed := event.GetAgentStartFailed()
		if failed.GetStartId() != start.GetId() || failed.GetAgentId() != start.GetStartAgent().GetAgentId() ||
			failed.GetRunId() != runID || failed.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING {
			t.Fatal("the failed start did not carry the expected identifiers and adapter missing reason")
		}
	default:
		t.Fatal("the failed start returned before its release report was numbered")
	}
}
