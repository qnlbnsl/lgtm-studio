package app

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/link"
)

func TestSprint5NormalStartUsesAdapterCache(t *testing.T) {
	t.Parallel()
	opts, _ := appOptions(t)
	if os.Mkdir(opts.StateDir, 0o700) != nil {
		t.Fatal("could not prepare a private state directory")
	}
	endTestKeepers(t, opts.StateDir)
	checkout := sprint5AppCheckout(t, filepath.Dir(opts.StateDir), "lead")
	settings := link.RunOptions{Filter: link.NewOutgoingFilter(), Settings: config.Settings{AgentLimit: 1}}
	if configureRunner(&settings, opts, opts.StateDir) != nil || settings.NewRunner == nil {
		t.Fatal("normal runner configuration did not compose the runner")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var probes, installs, fetches atomic.Int32
	ctx = agents.WithAdapterCacheHooks(ctx, func(context.Context, string) (io.ReadCloser, error) {
		fetches.Add(1)
		return nil, errors.New("the fixture transport has no archive")
	}, func(install bool) {
		probes.Add(1)
		if install {
			installs.Add(1)
		}
	})

	var r *agents.Runner
	reports := make(chan *linkv1.Event, 1)
	const runID = "fixture-run"
	r, err := settings.NewRunner(ctx, agents.Runtime{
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
		t.Error("opening a start on the normal runner did not reach the adapter cache")
	}
	if installs.Load() != 0 || fetches.Load() != 0 {
		t.Error("opening a start on the normal runner enabled installation or tried to fetch an archive")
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

// TestSprint5NormalDescribeInstallsAdapter is the test of issue 1814. The normal runner installs
// the pinned adapter from a local archive during Describe, and a later Start through the same
// agent supervisor launches the installed entry without a second fetch.
func TestSprint5NormalDescribeInstallsAdapter(t *testing.T) {
	t.Parallel()
	opts, _ := appOptions(t)
	if os.Mkdir(opts.StateDir, 0o700) != nil {
		t.Fatal("could not prepare a private state directory")
	}
	endTestKeepers(t, opts.StateDir)
	home := filepath.Dir(opts.StateDir)
	checkout := sprint5AppCheckout(t, home, "lead")
	t.Cleanup(func() {
		// The installer publishes directories that are read-only to their owner.
		_ = filepath.WalkDir(home, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				return os.Chmod(path, 0o700)
			}
			return nil
		})
	})

	// Each launch of the installed adapter adds one byte to the marker and exits.
	marker := filepath.Join(home, "adapter-launches")
	adapter := []byte("#!/bin/sh\nprintf x >> '" + marker + "'\nexit 0\n")
	companion := []byte("#!/bin/sh\nexit 0\n")
	const asset = "claude-agent-acp-fixture.tar.gz"
	archive := sprint5AdapterArchive(t, map[string][]byte{"claude-agent-acp": adapter, "claude": companion})
	pin := agents.AdapterFixturePin{
		Asset: asset, Version: "0.113.0", ArchiveSHA256: sha256.Sum256(archive),
		AdapterSHA256: sha256.Sum256(adapter), CompanionSHA256: sha256.Sum256(companion),
		AdapterSize: int64(len(adapter)), CompanionSize: int64(len(companion)),
	}
	launches := func() int {
		data, err := os.ReadFile(marker)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal("could not read the launch marker of the fixture adapter")
		}
		return len(data)
	}

	settings := link.RunOptions{Filter: link.NewOutgoingFilter(), Settings: config.Settings{AgentLimit: 1}}
	if configureRunner(&settings, opts, opts.StateDir) != nil || settings.NewRunner == nil {
		t.Fatal("normal runner configuration did not compose the runner")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	var mu sync.Mutex
	var resolutions []bool
	var fetches atomic.Int32
	ctx = agents.WithAdapterCacheHooks(ctx, func(_ context.Context, requested string) (io.ReadCloser, error) {
		fetches.Add(1)
		if requested != asset {
			return nil, errors.New("the cache requested an asset other than the local pinned archive")
		}
		return io.NopCloser(bytes.NewReader(archive)), nil
	}, func(install bool) {
		mu.Lock()
		defer mu.Unlock()
		resolutions = append(resolutions, install)
	})
	ctx = agents.WithAdapterFixturePin(ctx, pin)
	resolved := func() []bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(resolutions)
	}

	var r *agents.Runner
	reports := make(chan *linkv1.Event, 4)
	r, err := settings.NewRunner(ctx, agents.Runtime{
		RunID: "fixture-run",
		Emit: func(ctx context.Context, event *linkv1.Event) (uint64, error) {
			if event.GetAgentStartFailed() == nil && event.GetAgentEnded() == nil {
				reports <- event
				return 1, nil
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

	if _, err := r.Describe(ctx, "fixture-describe", &linkv1.DescribeHarness{Harness: "claude"}); err != nil {
		t.Fatal("the normal description returned an error")
	}
	if got := resolved(); !slices.Equal(got, []bool{true}) || fetches.Load() != 1 {
		t.Fatalf("the normal description made resolutions %v and %d fetches, want one installing resolution and one fetch",
			got, fetches.Load())
	}
	if launches() != 1 {
		t.Fatal("the normal description did not launch the adapter that it installed")
	}

	start := sprint5AppStart(1814, 1815, checkout)
	if _, err := r.Start(ctx, start.GetId(), start.GetStartAgent(), func() bool { return true }); err != nil {
		t.Fatal("the start after the description returned an error")
	}
	if got := resolved(); !slices.Equal(got, []bool{true, false}) || fetches.Load() != 1 {
		t.Fatalf("the start made resolutions %v and %d fetches in all, want a resolution without installation and no second fetch",
			got, fetches.Load())
	}
	if launches() != 2 {
		t.Fatal("the start did not launch the installed adapter")
	}
	for {
		select {
		case event := <-reports:
			if failed := event.GetAgentStartFailed(); failed != nil &&
				failed.GetReason() == linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING {
				t.Fatal("the start reported a missing adapter after the description installed it")
			}
			continue
		default:
		}
		break
	}
}

// sprint5AdapterArchive returns a gzip-compressed tar archive of executable members.
func sprint5AdapterArchive(t *testing.T, members map[string][]byte) []byte {
	t.Helper()
	var data bytes.Buffer
	compressed := gzip.NewWriter(&data)
	archive := tar.NewWriter(compressed)
	names := make([]string, 0, len(members))
	for name := range members {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		header := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(members[name])), Typeflag: tar.TypeReg}
		if archive.WriteHeader(header) != nil {
			t.Fatal("could not create a fixture archive member")
		}
		if _, err := archive.Write(members[name]); err != nil {
			t.Fatal("could not write a fixture archive member")
		}
	}
	if archive.Close() != nil || compressed.Close() != nil {
		t.Fatal("could not finish the fixture archive")
	}
	return data.Bytes()
}
