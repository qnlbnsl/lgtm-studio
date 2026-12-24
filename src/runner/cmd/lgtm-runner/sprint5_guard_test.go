package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/app"
)

// The tests of item 9 kill a real runner process while its guard and child live. The fixture
// runner is this test binary entering app.Run with the scripted agent supervisor. The guard roles run
// in a separately built runner, as in production.

const sprint5ClientConfig = "LGTM_TEST_SPRINT5_CLIENT"

type sprint5ClientSetup struct {
	StateDir string   `json:"state_dir"`
	Home     string   `json:"home"`
	Helper   string   `json:"helper"`
	Agent    string   `json:"agent"`
	Digest   string   `json:"digest"`
	Scripts  string   `json:"scripts"`
	Gates    string   `json:"gates"`
	Holds    []string `json:"holds"`
}

// TestSprint5GuardClientProcess is the subprocess entry of the fixture runner.
func TestSprint5GuardClientProcess(t *testing.T) {
	t.Parallel()
	path := os.Getenv(sprint5ClientConfig)
	if path == "" {
		t.Skip("subprocess entry")
	}
	var setup sprint5ClientSetup
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &setup) != nil {
		os.Exit(97)
	}
	var digest [32]byte
	if raw, err := hex.DecodeString(setup.Digest); err != nil || copy(digest[:], raw) != len(digest) {
		os.Exit(97)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	status := app.Run(ctx, app.Options{
		StateDir: setup.StateDir, Version: commandVersion, Stderr: os.Stderr,
		Getenv: func(name string) string {
			switch name {
			case "HOME":
				return setup.Home
			case "PATH":
				return "/usr/bin:/bin"
			}
			return ""
		},
		Runner: &app.RunnerFixture{
			HelperExecutable: setup.Helper, AdapterPath: setup.Agent, AdapterSHA256: digest,
			ScriptDirectory: setup.Scripts, SignInPath: filepath.Join(setup.Home, "absent-sign-in.json"),
			BufferBytes: 1 << 20,
			Checkpoint: func(ctx context.Context, name, _, id string, number uint64) error {
				return sprint5FileCheckpoint(ctx, setup, name, id, number)
			},
		},
	})
	os.Exit(status)
}

// sprint5FileCheckpoint records a reached checkpoint and waits for its release file when held.
func sprint5FileCheckpoint(ctx context.Context, setup sprint5ClientSetup, name, id string, number uint64) error {
	base := filepath.Join(setup.Gates, name+"@"+id)
	temporary := base + ".writing"
	if os.WriteFile(temporary, []byte(strconv.FormatUint(number, 10)), 0o600) != nil || os.Rename(temporary, base) != nil {
		return errors.New("the fixture could not record a checkpoint")
	}
	if !slices.Contains(setup.Holds, name) {
		return nil
	}
	for {
		if _, err := os.Stat(base + ".go"); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

type sprint5Tools struct {
	helper, agent string
	digest        [32]byte
}

func buildSprint5Tools(t *testing.T) *sprint5Tools {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the guard runs only on Linux and macOS")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the tool folder")
	}
	tools := &sprint5Tools{helper: filepath.Join(root, "lgtm-runner"), agent: filepath.Join(root, "scripted-agent")}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	for _, target := range []struct{ path, pkg string }{
		{tools.agent, "../../runnertest/testdata/scripted-agent"}, {tools.helper, "."},
	} {
		cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-buildvcs=false", "-o", target.path, target.pkg)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off")
		if cmd.Run() != nil || os.Chmod(target.path, 0o500) != nil {
			t.Fatal("could not build the scripted agent or the real runner helper")
		}
	}
	data, err := os.ReadFile(tools.agent)
	if err != nil {
		t.Fatal("could not prepare the scripted agent")
	}
	tools.digest = sha256.Sum256(data)
	return tools
}

func (e *sprint5Env) script(t *testing.T, start string, steps []any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"steps": steps})
	if err != nil || os.WriteFile(filepath.Join(e.scripts, start+".json"), data, 0o600) != nil {
		t.Fatal("could not write the scripted scenario")
	}
}

type sprint5Fields = map[string]any

func sprint5Reply(result sprint5Fields) sprint5Fields {
	return sprint5Fields{"write_frame": sprint5Fields{"jsonrpc": "2.0", "result": result}, "reply_to_last_request": true}
}

func sprint5Config(mode string) []sprint5Fields {
	choice := func(id string) sprint5Fields { return sprint5Fields{"value": id, "name": id} }
	return []sprint5Fields{
		{"id": "mode", "category": "mode", "name": "mode", "type": "select", "currentValue": mode, "options": []sprint5Fields{
			choice("default"), choice("acceptEdits"), choice("plan"), choice("auto"), choice("bypassPermissions"),
		}},
		{"id": "model", "category": "model", "name": "model", "type": "select", "currentValue": "local",
			"options": []sprint5Fields{choice("remote"), choice("local")}},
		{"id": "effort", "category": "thought_level", "name": "effort", "type": "select", "currentValue": "medium",
			"options": []sprint5Fields{choice("medium"), choice("low")}},
	}
}

const (
	sprint5Session = "fixture-session"
	sprint5Goal    = "Inspect the café.\n"
)

func sprint5Initialize() []any {
	return []any{
		sprint5Fields{"expect_method": "initialize"},
		sprint5Reply(sprint5Fields{"protocolVersion": 1, "agentInfo": sprint5Fields{"name": "scripted-agent", "version": "fixture"},
			"_meta": sprint5Fields{"jetbrains": sprint5Fields{"air": sprint5Fields{"version": 1, "capabilities": []string{"sessionFailure"}}}}}),
	}
}

// sprint5OpenAndPrompt creates the automatic session and reads the goal.
func sprint5OpenAndPrompt() []any {
	return []any{
		sprint5Fields{"expect_method": "session/new"},
		sprint5Reply(sprint5Fields{"sessionId": sprint5Session, "configOptions": sprint5Config("default")}),
		sprint5Fields{"expect_method": "session/set_config_option", "expect_params": sprint5Fields{
			"sessionId": sprint5Session, "configId": "mode", "value": "auto",
		}},
		sprint5Reply(sprint5Fields{"configOptions": sprint5Config("auto")}),
		sprint5Fields{"expect_method": "session/prompt", "expect_params": sprint5Fields{
			"sessionId": sprint5Session, "prompt": []sprint5Fields{{"type": "text", "text": sprint5Goal}},
		}},
	}
}

func sprint5Command(n int, action any) *linkv1.Command {
	cmd := &linkv1.Command{Id: fmt.Sprintf("%08x-0000-7000-8000-%012x", n, n), Attempt: 1,
		ExpiresAt: timestamppb.New(time.Now().Add(5 * time.Minute))}
	switch action := action.(type) {
	case *linkv1.StartAgent:
		cmd.Action = &linkv1.Command_StartAgent{StartAgent: action}
	case *linkv1.StopAgent:
		cmd.Action = &linkv1.Command_StopAgent{StopAgent: action}
	}
	return cmd
}

// sprint5Start names the checkout and the first commit that the server recorded for it. These
// checks are about the guard, so the start names its folder as a worktree (issue 1718).
func sprint5Start(t *testing.T, home string, n int, dir string) *linkv1.Command {
	t.Helper()
	agent := n + 1
	first := sprint5Git(t, home, dir, "rev-list", "--max-parents=0", "HEAD")
	return sprint5Command(n, &linkv1.StartAgent{
		AgentId: fmt.Sprintf("%08x-0000-7000-8000-%012x", agent, agent), Harness: "claude", ResolvedPath: dir,
		FirstCommit: &first, Goal: sprint5Goal, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
	})
}

// sprint5Env is one machine: its peer, state folder and the runner processes that use it.
type sprint5Env struct {
	t       *testing.T
	tools   *sprint5Tools
	peer    *commandPeer
	legs    chan *sprint5Leg
	home    string
	state   string
	gates   string
	scripts string
}

func newSprint5Env(t *testing.T, tools *sprint5Tools) *sprint5Env {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil || os.Chmod(home, 0o700) != nil {
		t.Fatal("could not prepare a private fixture home")
	}
	e := &sprint5Env{t: t, tools: tools, peer: newCommandPeer(t), legs: make(chan *sprint5Leg, 4),
		home: home, state: filepath.Join(home, "lgtm-runner"), gates: filepath.Join(home, "gates")}
	// Sibling machines reuse start identifiers. Only the binaries are shared.
	e.scripts = filepath.Join(home, "scripts")
	if os.Mkdir(e.scripts, 0o700) != nil {
		t.Fatal("could not prepare the scenario folder")
	}
	if os.Mkdir(e.gates, 0o700) != nil {
		t.Fatal("could not prepare the checkpoint folder")
	}
	e.peer.open = func(_ context.Context, stream *commandStream) error {
		frame, err := stream.Receive()
		if err != nil || frame.GetHello() == nil {
			return connect.NewError(connect.CodeInvalidArgument, errors.New("not a hello"))
		}
		leg := &sprint5Leg{t: t, peer: e.peer, stream: stream, hello: frame.GetHello(), end: make(chan error, 1)}
		e.legs <- leg
		// The test goroutine sends on the stream, so only its end signal may close the stream.
		return <-leg.end
	}
	e.peer.start(t)
	seedCommandState(t, e.state, e.peer, false, false)
	endTestKeepers(t, e.state)
	return e
}

// sprint5Client is a fixture runner process. It leads its own process group, which the guard
// supervisor shares, so a test can end both without touching any other process.
type sprint5Client struct {
	cmd    *exec.Cmd
	done   chan struct{}
	status int
	log    *processLog
}

func (e *sprint5Env) client(t *testing.T, holds ...string) *sprint5Client {
	t.Helper()
	data, err := json.Marshal(sprint5ClientSetup{
		StateDir: e.state, Home: e.home, Helper: e.tools.helper, Agent: e.tools.agent,
		Digest: hex.EncodeToString(e.tools.digest[:]), Scripts: e.scripts, Gates: e.gates, Holds: holds,
	})
	config := filepath.Join(e.home, fmt.Sprintf("runner-%d.json", time.Now().UnixNano()))
	if err != nil || os.WriteFile(config, data, 0o600) != nil {
		t.Fatal("could not write the fixture runner setup")
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal("could not find the fixture program")
	}
	cmd := exec.Command(executable, "-test.run=^TestSprint5GuardClientProcess$")
	cmd.Env = append(os.Environ(), sprint5ClientConfig+"="+config, "GORACE=atexit_sleep_ms=0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c := &sprint5Client{cmd: cmd, done: make(chan struct{}), log: &processLog{change: make(chan struct{}, 1)}}
	cmd.Stdout, cmd.Stderr = c.log, c.log
	if cmd.Start() != nil {
		t.Fatal("could not start the fixture runner")
	}
	group := cmd.Process.Pid
	go func() {
		err := cmd.Wait()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			c.status = exit.ExitCode()
		}
		close(c.done)
	}()
	t.Cleanup(func() {
		select {
		case <-c.done:
		default:
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-c.done:
			case <-time.After(30 * time.Second):
				_ = cmd.Process.Kill()
				<-c.done
			}
		}
		// Only the group this test created can remain, holding a supervisor it started.
		if unix.Kill(-group, 0) == nil {
			_ = unix.Kill(-group, unix.SIGKILL)
		}
	})
	return c
}

// crash kills only the runner process. Its guard and the managed group are left to recovery.
func (c *sprint5Client) crash(t *testing.T) {
	t.Helper()
	if c.cmd.Process.Signal(syscall.SIGKILL) != nil {
		t.Fatal("could not kill the fixture runner")
	}
	select {
	case <-c.done:
	case <-time.After(30 * time.Second):
		t.Fatal("the killed runner did not exit")
	}
}

type sprint5Leg struct {
	t      *testing.T
	peer   *commandPeer
	stream *commandStream
	hello  *linkv1.Hello
	end    chan error
	frames chan *linkv1.OpenRequest
	failed chan struct{}
	seen   []*linkv1.Event
}

func (e *sprint5Env) accept(t *testing.T) *sprint5Leg {
	t.Helper()
	select {
	case leg := <-e.legs:
		t.Cleanup(func() {
			select {
			case leg.end <- errors.New("the fixture ended the stream"):
			default:
			}
		})
		return leg
	case <-time.After(60 * time.Second):
		t.Fatal("the runner did not open the expected stream")
		return nil
	}
}

// welcome signs the challenge, checks the proof and admits the machine at mark.
func (l *sprint5Leg) welcome(mark uint64) {
	l.t.Helper()
	nonce := make([]byte, 32)
	rand.Read(nonce)
	text := append([]byte("lgtm-link-v1 server\x00"), byte(len(commandMachineID)))
	text = append(text, commandMachineID...)
	text = append(text, l.hello.GetMachineNonce()...)
	text = append(text, nonce...)
	if l.hello.GetLinkRevision() != linkrevision.Current || l.stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Challenge{Challenge: &linkv1.Challenge{
		ServerNonce: nonce, ServerSignature: ed25519.Sign(l.peer.key, text),
	}}}) != nil || receiveCommandProof(l.stream) != nil {
		l.t.Fatal("the runner did not complete the signed opening of the active revision")
	}
	standing := &linkv1.MachineState{Approval: linkv1.Approval_APPROVAL_APPROVED, Revision: 1, Name: "fixture machine"}
	if l.stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Welcome{Welcome: &linkv1.Welcome{
		State: standing, LastEventNumber: mark, ServerTime: timestamppb.Now(), LinkRevision: linkrevision.Current,
		ConnectionToken: "fixture-stream",
	}}}) != nil {
		l.t.Fatal("could not send Welcome")
	}
	l.frames, l.failed = make(chan *linkv1.OpenRequest, 256), make(chan struct{})
	go func() {
		defer close(l.failed)
		for {
			frame, err := l.stream.Receive()
			if err != nil {
				return
			}
			l.frames <- frame
		}
	}()
}

func (l *sprint5Leg) send(frame *linkv1.OpenResponse) {
	l.t.Helper()
	if l.stream.Send(frame) != nil {
		l.t.Fatal("the fixture could not send its frame")
	}
}

func (l *sprint5Leg) command(cmd *linkv1.Command) {
	l.send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Command{Command: cmd}})
}

// until reads frames, acknowledging every event, until done holds.
func (l *sprint5Leg) until(missing string, done func(map[string]*linkv1.CommandResult) bool) map[string]*linkv1.CommandResult {
	l.t.Helper()
	results := make(map[string]*linkv1.CommandResult)
	deadline := time.After(60 * time.Second)
	for !done(results) {
		select {
		case frame := <-l.frames:
			switch {
			case frame.GetHeartbeat() != nil:
				l.send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_HeartbeatAck{HeartbeatAck: &linkv1.HeartbeatAck{}}})
			case frame.GetCommandResult() != nil:
				results[frame.GetCommandResult().GetCommandId()] = frame.GetCommandResult()
			case frame.GetEvent() != nil:
				l.seen = append(l.seen, frame.GetEvent())
				l.send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_EventAck{EventAck: &linkv1.EventAck{
					Through: frame.GetEvent().GetNumber(),
				}}})
			}
		case <-l.failed:
			l.t.Fatal("the stream ended before " + missing)
		case <-deadline:
			l.t.Fatal(missing)
		}
	}
	return results
}

func (l *sprint5Leg) startup() {
	l.t.Helper()
	l.until("the fresh reports", func(map[string]*linkv1.CommandResult) bool {
		return slices.ContainsFunc(l.seen, func(e *linkv1.Event) bool { return e.GetAgentStarts() != nil })
	})
}

func (l *sprint5Leg) find(match func(*linkv1.Event) bool) *linkv1.Event {
	for _, e := range l.seen {
		if match(e) {
			return e
		}
	}
	return nil
}

// gate waits for a checkpoint of one start and returns its number.
func (e *sprint5Env) gate(t *testing.T, name, id string) uint64 {
	t.Helper()
	path := filepath.Join(e.gates, name+"@"+id)
	deadline := time.Now().Add(60 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil {
			number, err := strconv.ParseUint(string(data), 10, 64)
			if err != nil {
				t.Fatal("the checkpoint record is malformed")
			}
			return number
		}
		if time.Now().After(deadline) {
			t.Fatal("the runner did not reach " + name)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *sprint5Env) open(t *testing.T, name, id string) {
	t.Helper()
	if os.WriteFile(filepath.Join(e.gates, name+"@"+id+".go"), nil, 0o600) != nil {
		t.Fatal("could not release the checkpoint")
	}
}

type sprint5Journal struct {
	Phase     string `json:"phase"`
	GuardPID  int    `json:"guard_pid"`
	GroupID   int    `json:"group_id"`
	GroupGone bool   `json:"group_gone"`
}

func (e *sprint5Env) journal(t *testing.T, start string) sprint5Journal {
	t.Helper()
	var record sprint5Journal
	path := filepath.Join(e.state, "runner", fmt.Sprintf("%x.json", sha256.Sum256([]byte(start))))
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &record) != nil {
		t.Fatal("the start has no readable guard journal")
	}
	return record
}

type sprint5Child struct {
	PID  int `json:"pid"`
	PGID int `json:"pgid"`
}

func sprint5LiveChild(t *testing.T, dir string) sprint5Child {
	t.Helper()
	var child sprint5Child
	deadline := time.Now().Add(60 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(dir, "child-identity"))
		if err == nil && json.Unmarshal(data, &child) == nil && child.PID > 1 && child.PGID > 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the scripted child did not record its identity")
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Cleanup(func() {
		if sprint5Alive(child) {
			_ = unix.Kill(-child.PGID, unix.SIGKILL)
		}
	})
	return child
}

// sprint5Alive reports a running member of the recorded group. A zombie has ended.
func sprint5Alive(child sprint5Child) bool {
	return sprint5Running(child.PID, child.PGID)
}

func sprint5Running(pid, group int) bool {
	if got, err := unix.Getpgid(pid); err != nil || got != group {
		return false
	}
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid)); err == nil {
		if i := strings.LastIndexByte(string(data), ')'); i > 0 && i+2 < len(data) {
			return data[i+2] != 'Z'
		}
	}
	return unix.Kill(pid, 0) == nil
}

func sprint5Marker(t *testing.T, dir, name string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the scripted agent did not reach " + name)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func sprint5Git(t *testing.T, home, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid"}
	out, err := cmd.Output()
	if err != nil {
		t.Fatal("a fixture Git command failed")
	}
	return strings.TrimSpace(string(out))
}

func sprint5Checkout(t *testing.T, home, name string) string {
	t.Helper()
	dir := filepath.Join(home, name)
	if os.Mkdir(dir, 0o700) != nil {
		t.Fatal("could not create the fixture checkout")
	}
	sprint5Git(t, home, dir, "init", "--quiet", "--template=", "--initial-branch=main")
	sprint5Git(t, home, dir, "commit", "--quiet", "--allow-empty", "-m", "Fixture commit.")
	return dir
}

// TestSprint5NativeRecoveryBeforeDial kills the runner at four points of a start, and requires the
// next runner to prove the agent's group gone and to release the start before it dials. Since stage
// 1, part 1, the agent lives in a keeper that outlives the runner ("A keeper per agent holds the
// harness session, and it outlives the runner" in docs/specs/2026-12-01-full-survival-design.md),
// so each case kills the start's keeper with the runner, as a crash of both does (issue 1860).
func TestSprint5NativeRecoveryBeforeDial(t *testing.T) {
	// Serial. Each case can kill the entire runner process group during cleanup.
	tools := buildSprint5Tools(t)
	for _, point := range []string{"spawn marker", "before-agent-started-buffered", "after-agent-started-buffered", "guard exits first"} {
		t.Run(point, func(t *testing.T) {
			testSprint5RecoveryBeforeDial(t, tools, point)
		})
	}
}

func testSprint5RecoveryBeforeDial(t *testing.T, tools *sprint5Tools, point string) {
	e := newSprint5Env(t, tools)
	dir, other := sprint5Checkout(t, e.home, "lead"), sprint5Checkout(t, e.home, "waiter")
	start, waiter := sprint5Start(t, e.home, 301, dir), sprint5Start(t, e.home, 303, other)
	steps := []any{sprint5Fields{"spawn_child": "child-identity"}}
	if point == "spawn marker" {
		steps = append(steps, sprint5Fields{"mark_file": "spawned"})
	} else {
		steps = append(append(steps, sprint5Initialize()...), sprint5OpenAndPrompt()...)
	}
	e.script(t, start.GetId(), append(steps, sprint5Fields{"wait_file": "never-released"}))
	waiting := append(append([]any{}, sprint5Initialize()...), sprint5OpenAndPrompt()...)
	e.script(t, waiter.GetId(), append(waiting, sprint5Fields{"mark_file": "waiter-goal"}, sprint5Fields{"wait_file": "never-released"}))

	hold := "before-agent-started-buffered"
	if point == "after-agent-started-buffered" {
		hold = point
	}
	first := e.client(t, hold)
	leg := e.accept(t)
	leg.welcome(0)
	leg.startup()
	leg.command(start)
	child := sprint5LiveChild(t, dir)
	var started uint64
	switch point {
	case "spawn marker":
		sprint5Marker(t, dir, "spawned")
	case "after-agent-started-buffered":
		started = e.gate(t, point, start.GetId())
		if started == 0 {
			t.Fatal("the durable start did not report its positive number")
		}
	default:
		e.gate(t, "before-agent-started-buffered", start.GetId())
	}
	if point == "guard exits first" {
		record := e.innerJournal(t, start.GetId())
		if record.GuardPID <= 1 || !sprint5Running(record.GuardPID, record.GroupID) {
			t.Fatal("the journal did not name the living guard of the managed group")
		}
		if unix.Kill(record.GuardPID, unix.SIGKILL) != nil {
			t.Fatal("could not end the verified guard")
		}
		deadline := time.Now().Add(30 * time.Second)
		for sprint5Running(record.GuardPID, record.GroupID) {
			if time.Now().After(deadline) {
				t.Fatal("the killed guard did not exit")
			}
			time.Sleep(10 * time.Millisecond)
		}
	} else if !sprint5Alive(child) {
		t.Fatal("the child did not live at the kill point")
	}
	first.crash(t)
	e.killKeeper(t, start.GetId())
	leg.end <- connect.NewError(connect.CodeUnavailable, errors.New("the runner process ended"))

	second := e.client(t, "before-release-buffered", "after-release-buffered")
	next := e.accept(t)
	// Recovery finishes before the replacement dials.
	if sprint5Alive(child) {
		t.Fatal("the replacement sent Hello while the earlier managed group still lived")
	}
	if record := e.journal(t, start.GetId()); !record.GroupGone ||
		record.Phase != "cleanup_pending" && record.Phase != "refused" {
		t.Fatal("the replacement sent Hello before it durably refused the earlier start")
	}
	e.gate(t, "before-release-buffered", start.GetId())
	if sprint5Alive(child) {
		t.Fatal("the release was prepared while the managed group lived")
	}
	next.welcome(next.hello.GetLastEventNumber())
	e.open(t, "before-release-buffered", start.GetId())
	number := e.gate(t, "after-release-buffered", start.GetId())
	if number == 0 || number <= next.hello.GetLastEventNumber() || sprint5Alive(child) {
		t.Fatal("the release did not take a fresh positive number after the group ended")
	}
	e.open(t, "after-release-buffered", start.GetId())
	next.until("the durable release", func(map[string]*linkv1.CommandResult) bool {
		return next.find(func(e *linkv1.Event) bool { return e.GetNumber() == number }) != nil
	})
	released := next.find(func(e *linkv1.Event) bool { return e.GetNumber() == number })
	ended, failed := released.GetAgentEnded(), released.GetAgentStartFailed()
	switch {
	case started != 0 && ended.GetStartId() != start.GetId():
		t.Fatal("the durable start was not released by AgentEnded at its number")
	case ended.GetStartId() != start.GetId() && failed.GetStartId() != start.GetId():
		t.Fatal("the recovered lead was not released at its number")
	case ended.GetReason()+failed.GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED:
		t.Fatal("the recovered lead was not released with the restarted reason")
	}

	// A waiter whose start the server never sent can still start, once.
	next.command(waiter)
	sprint5Marker(t, other, "waiter-goal")
	next.until("the waiter's start", func(results map[string]*linkv1.CommandResult) bool {
		return results[waiter.GetId()] != nil
	})
	next.command(waiter)
	results := next.until("the waiter's replayed receipt", func(results map[string]*linkv1.CommandResult) bool {
		return results[waiter.GetId()] != nil
	})
	// A result can arrive before the events through its watermark, so the count waits for them.
	mark := results[waiter.GetId()].GetLastEventNumber()
	next.until("the events through the waiter's watermark", func(map[string]*linkv1.CommandResult) bool {
		return next.find(func(e *linkv1.Event) bool { return e.GetNumber() >= mark }) != nil
	})
	var starts int
	for _, e := range next.seen {
		if e.GetAgentStarted().GetStartId() == waiter.GetId() {
			starts++
		}
	}
	if starts != 1 || results[waiter.GetId()].GetOutcome() != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE {
		t.Fatal("the waiter did not start exactly once")
	}
	_ = second
}

func TestSprint5OpenedDirectoryLaunch(t *testing.T) {
	// Serial. Each case can kill the entire runner process group during cleanup.
	tools := buildSprint5Tools(t)
	for _, substitute := range []bool{true, false} {
		name := "an unchanged checkout receives one goal"
		if substitute {
			name = "a same-commit checkout substituted at the saved name"
		}
		t.Run(name, func(t *testing.T) {
			testSprint5OpenedDirectory(t, tools, substitute)
		})
	}
}

func testSprint5OpenedDirectory(t *testing.T, tools *sprint5Tools, substitute bool) {
	e := newSprint5Env(t, tools)
	dir := sprint5Checkout(t, e.home, "lead")
	start := sprint5Start(t, e.home, 311, dir)
	// The agent marks its working directory after launch and waits there before session creation.
	steps := append([]any{}, sprint5Initialize()...)
	steps = append(steps, sprint5Fields{"mark_file": "launched"}, sprint5Fields{"wait_file": "resume"})
	steps = append(steps, sprint5OpenAndPrompt()...)
	e.script(t, start.GetId(), append(steps, sprint5Fields{"mark_file": "goal-read"}, sprint5Fields{"wait_file": "never-released"}))

	client := e.client(t)
	leg := e.accept(t)
	leg.welcome(0)
	leg.startup()
	leg.command(start)
	sprint5Marker(t, dir, "launched")
	held := dir
	if substitute {
		held = dir + ".held"
		commit := sprint5Git(t, e.home, dir, "rev-parse", "HEAD")
		if os.Rename(dir, held) != nil {
			t.Fatal("could not move the launched checkout")
		}
		sprint5Git(t, e.home, e.home, "clone", "--quiet", "--template=", held, dir)
		if sprint5Git(t, e.home, dir, "rev-parse", "HEAD") != commit {
			t.Fatal("the substitute is not at the same commit")
		}
	}
	if os.WriteFile(filepath.Join(held, "resume"), nil, 0o600) != nil {
		t.Fatal("could not resume the scripted agent")
	}
	var failed *linkv1.Event
	leg.until("the goal or the folder refusal", func(map[string]*linkv1.CommandResult) bool {
		failed = leg.find(func(e *linkv1.Event) bool { return e.GetAgentStartFailed().GetStartId() == start.GetId() })
		_, err := os.Stat(filepath.Join(held, "goal-read"))
		return failed != nil || err == nil
	})
	for _, marker := range []string{"launched", "goal-read"} {
		if _, err := os.Stat(filepath.Join(dir, marker)); substitute && err == nil {
			t.Fatal("the substituted checkout received a marker of the launched agent")
		}
	}
	if failed != nil && (!substitute || failed.GetAgentStartFailed().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED) {
		t.Fatal("the start failed for a reason other than a changed folder")
	}
	if !substitute {
		data, err := os.ReadFile(filepath.Join(dir, "goal-read"))
		if err != nil || len(data) != 0 || failed != nil {
			t.Fatal("the unchanged checkout did not receive its goal")
		}
		leg.until("the started lead", func(map[string]*linkv1.CommandResult) bool {
			return leg.find(func(e *linkv1.Event) bool { return e.GetAgentStarted().GetStartId() == start.GetId() }) != nil
		})
	}
	// A refused launch must release the keeper connection so the runner can stop.
	leg.end <- errors.New("the fixture ended the stream")
	if err := client.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("could not stop the runner: %v", err)
	}
	select {
	case <-client.done:
		if client.status != 0 {
			t.Fatalf("the runner exited with status %d, want 0", client.status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the runner did not exit after the launch settled")
	}
}
