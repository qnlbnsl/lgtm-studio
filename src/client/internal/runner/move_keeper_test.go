package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/state"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestKeeperSocketFitsWithLongTemporaryDirectory(t *testing.T) {
	// Serial. This case changes the process environment.
	long := filepath.Join(claimTestRoot(t), strings.Repeat("x", 110))
	if err := os.Mkdir(long, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", long)
	short, err := os.MkdirTemp("/tmp", "mvk-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(short) })
	for _, runtime := range []string{"", long, short} {
		t.Setenv("XDG_RUNTIME_DIR", runtime)
		dir, err := os.MkdirTemp(keeperSocketBase(), keeperSocketPrefix)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { removeKeeperSockets(dir) })
		if runtime != "" && runtime != long && filepath.Dir(dir) != runtime {
			t.Errorf("a short private runtime directory was not used")
		}
		for _, name := range []string{keeperSocketName, keeperToolsSocketName} {
			listener, err := net.Listen("unix", filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			_ = listener.Close()
		}
		if !privateKeeperFolder(dir) {
			t.Fatal("the socket directory is not private")
		}
	}
}

func TestKeeperRefusalLogsCause(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	r := Runner{opts: Options{HelperExecutable: "relative-helper", Logger: slog.New(slog.NewTextHandler(&logs, nil))}}
	_, err := r.spawnKeeper(t.Context(), &lead{id: "test-start"}, &linkv1.StartAgent{}, adapterLaunch{})
	if err == nil || !strings.Contains(logs.String(), "keeper") || !strings.Contains(logs.String(), "absolute") {
		t.Fatalf("keeper refusal %v produced log %q", err, logs.String())
	}
}

func (build acpFixtureBuild) groupWritableCopy(t *testing.T) acpFixtureBuild {
	t.Helper()
	// The other guards verify the shared executable on every launch. Change
	// permissions only on this case's own copy, with the same digest.
	data, err := os.ReadFile(build.agent)
	if err != nil {
		t.Fatal(err)
	}
	build.agent = filepath.Join(t.TempDir(), "scripted-agent")
	if err := os.WriteFile(build.agent, data, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(build.agent, 0o770); err != nil {
		t.Fatal(err)
	}
	return build
}

func TestGuardWritableCopyLeavesSharedAgentUsable(t *testing.T) {
	t.Parallel()
	build := buildACPFixture(t)
	writable := build.groupWritableCopy(t)
	for _, tc := range []struct {
		program string
		want    error
	}{
		{writable.agent, errGuardAdapterWritable},
		{build.agent, nil},
	} {
		members, err := openGuardLaunchMembers(adapterLaunch{
			Program: tc.program, Members: map[string][32]byte{tc.program: build.digest},
		})
		closeGuardLaunchMembers(members)
		if !errors.Is(err, tc.want) {
			t.Fatalf("Checking %s returned %v, want %v.", tc.program, err, tc.want)
		}
	}
}

func TestGuardLogsGroupWritableAdapter(t *testing.T) {
	t.Parallel()
	if err := state.CheckParents(os.TempDir()); err != nil {
		t.Skipf("the sandbox forbids a real guard journal: %v", err)
	}
	build := buildACPFixture(t).groupWritableCopy(t)
	f := build.describe(t, nil, nil, "fixture")
	var logs bytes.Buffer
	r, err := New(t.Context(), Options{
		StateDir: f.describer.stateDir, RunID: "test-run", Limit: 1, Emit: (&keeperBuffer{}).emit,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Shutdown(t.Context()) }()
	f.describer.start = r.opts.StartGuard
	report, err := f.run()
	requireDescriptionFailure(t, report, err, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING)
	if !strings.Contains(logs.String(), "group-writable") {
		t.Fatalf("the guard refusal produced log %q", logs.String())
	}
}

func TestGuardWritableRefusalIsLogged(t *testing.T) {
	t.Parallel()
	program := filepath.Join(t.TempDir(), "adapter")
	content := []byte("fixture")
	if err := os.WriteFile(program, content, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(program, 0o770); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	r, err := New(t.Context(), Options{
		StateDir: claimTestRoot(t), RunID: "test-run", Limit: 1, Emit: (&keeperBuffer{}).emit,
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
		StartGuard: func(_ context.Context, spec guardSpec) (*guardProcess, error) {
			members, err := openGuardLaunchMembers(spec.Launch)
			closeGuardLaunchMembers(members)
			return nil, err
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Shutdown(t.Context()) }()
	launch := adapterLaunch{Program: program, Members: map[string][32]byte{program: sha256.Sum256(content)}}
	_, err = r.opts.StartGuard(t.Context(), guardSpec{Launch: launch})
	if !errors.Is(err, errGuardAdapter) || !strings.Contains(logs.String(), "group-writable") {
		t.Fatalf("guard refusal %v produced log %q", err, logs.String())
	}
}

func TestDescriptionWithoutAccountReportsSignedOut(t *testing.T) {
	t.Parallel()
	client, adapter := net.Pipe()
	defer client.Close()
	defer adapter.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_ = adapter.SetDeadline(time.Now().Add(2 * time.Second))
	controlRead, controlWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer controlRead.Close()
	defer controlWrite.Close()
	done := make(chan struct{})
	answer := make(chan error, 1)
	go func() {
		defer close(done)
		defer adapter.Close()
		reader := json.NewDecoder(adapter)
		for _, step := range []struct {
			method string
			body   string
		}{
			{"initialize", `"result":{"protocolVersion":1}`},
			{"session/new", `"error":{"code":-32603,"message":"Internal error"}`},
		} {
			var request acpRequest
			if err := reader.Decode(&request); err != nil {
				answer <- err
				return
			}
			if request.Method != step.method {
				answer <- fmt.Errorf("expected %s, got %s", step.method, request.Method)
				return
			}
			if _, err := fmt.Fprintf(adapter, "{\"jsonrpc\":\"2.0\",\"id\":%d,%s}\n", request.ID, step.body); err != nil {
				answer <- err
				return
			}
		}
		answer <- nil
	}()
	d := describer{
		harness: claudeHarness, stateDir: claimTestRoot(t), filter: fixtureFilter(),
		resolve: func(context.Context, bool) (adapterLaunch, error) {
			return adapterLaunch{Harness: claudeHarness}, nil
		},
		start: func(context.Context, guardSpec) (*guardProcess, error) {
			return &guardProcess{Input: client, Output: client, control: controlWrite, done: done}, nil
		},
	}
	report, err := d.Describe(ctx, acpDescriptionID, &linkv1.DescribeHarness{Harness: claudeHarness})
	requireDescriptionFailure(t, report, err, linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_SIGNED_OUT)
	if err := <-answer; err != nil {
		t.Fatal(err)
	}
}
