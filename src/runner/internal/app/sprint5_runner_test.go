package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The tests of item 9 run the real runner in process with the scripted agent supervisor fixture. The
// peer signs every challenge, and the adapter, the guard and the child are real processes.

const (
	sprint5AppSession = "fixture-session"
	sprint5AppGoal    = "Inspect the café.\n"
	// sprint5AppBuffer allows the largest single output event and fills during the scenario.
	sprint5AppBuffer = 24 << 10
)

type sprint5AppTools struct {
	helper, agent, scripts string
	digest                 [32]byte
}

func buildSprint5AppTools(t *testing.T) *sprint5AppTools {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("the guard runs only on Linux and macOS")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the tool folder")
	}
	tools := &sprint5AppTools{helper: filepath.Join(root, "lgtm-runner"), agent: filepath.Join(root, "scripted-agent"),
		scripts: filepath.Join(root, "scripts")}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	for _, target := range []struct{ path, pkg string }{
		{tools.agent, "../../runnertest/testdata/scripted-agent"}, {tools.helper, "../../cmd/lgtm-runner"},
	} {
		cmd := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-buildvcs=false", "-o", target.path, target.pkg)
		cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off")
		if cmd.Run() != nil || os.Chmod(target.path, 0o500) != nil {
			t.Fatal("could not build the scripted agent or the real runner helper")
		}
	}
	data, err := os.ReadFile(tools.agent)
	if err != nil || os.Mkdir(tools.scripts, 0o700) != nil {
		t.Fatal("could not prepare the scripted agent")
	}
	tools.digest = sha256.Sum256(data)
	return tools
}

func (s *sprint5AppTools) script(t *testing.T, start string, steps []any) {
	t.Helper()
	data, err := json.Marshal(map[string]any{"steps": steps})
	if err != nil || os.WriteFile(filepath.Join(s.scripts, start+".json"), data, 0o600) != nil {
		t.Fatal("could not write the scripted scenario")
	}
}

type sprint5Fields = map[string]any

func sprint5Reply(result sprint5Fields) sprint5Fields {
	return sprint5Fields{"write_frame": sprint5Fields{"jsonrpc": "2.0", "result": result}, "reply_to_last_request": true}
}

func sprint5Choice(id string) sprint5Fields { return sprint5Fields{"value": id, "name": id} }

func sprint5Config(mode string) []sprint5Fields {
	return []sprint5Fields{
		{"id": "mode", "category": "mode", "name": "mode", "type": "select", "currentValue": mode, "options": []sprint5Fields{
			sprint5Choice("default"), sprint5Choice("acceptEdits"), sprint5Choice("plan"), sprint5Choice("auto"),
			sprint5Choice("bypassPermissions"),
		}},
		{"id": "model", "category": "model", "name": "model", "type": "select", "currentValue": "local", "options": []sprint5Fields{
			sprint5Choice("remote"), sprint5Choice("local"),
		}},
		{"id": "effort", "category": "thought_level", "name": "effort", "type": "select", "currentValue": "medium", "options": []sprint5Fields{
			sprint5Choice("medium"), sprint5Choice("low"),
		}},
	}
}

// sprint5Session spawns the child, opens an automatic session and reads the goal.
func sprint5Session() []any {
	return []any{
		sprint5Fields{"spawn_child": "child-identity"},
		sprint5Fields{"expect_method": "initialize"},
		sprint5Reply(sprint5Fields{"protocolVersion": 1, "agentInfo": sprint5Fields{"name": "scripted-agent", "version": "fixture"},
			"_meta": sprint5Fields{"jetbrains": sprint5Fields{"air": sprint5Fields{"version": 1, "capabilities": []string{"sessionFailure"}}}}}),
		sprint5Fields{"expect_method": "session/new"},
		sprint5Reply(sprint5Fields{"sessionId": sprint5AppSession, "configOptions": sprint5Config("default")}),
		sprint5Fields{"expect_method": "session/set_config_option", "expect_params": sprint5Fields{
			"sessionId": sprint5AppSession, "configId": "mode", "value": "auto",
		}},
		sprint5Reply(sprint5Fields{"configOptions": sprint5Config("auto")}),
		sprint5Fields{"expect_method": "session/prompt", "expect_params": sprint5Fields{
			"sessionId": sprint5AppSession, "prompt": []sprint5Fields{{"type": "text", "text": sprint5AppGoal}},
		}},
	}
}

// sprint5Text writes one text update. The update kind must precede its content, so the frame
// is written in order rather than from a map, whose keys would be sorted.
func sprint5Text(text string) json.RawMessage {
	quoted, err := json.Marshal(text)
	if err != nil {
		panic("a fixture text piece cannot be encoded")
	}
	return json.RawMessage(`{"write_frame":{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` +
		sprint5AppSession + `","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` +
		string(quoted) + `}}}}}`)
}

func sprint5AppCommand(n int, action any) *linkv1.Command {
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

func sprint5AppStart(n, agent int, dir string) *linkv1.Command {
	return sprint5AppCommand(n, &linkv1.StartAgent{
		AgentId: fmt.Sprintf("%08x-0000-7000-8000-%012x", agent, agent), Harness: "claude", ResolvedPath: dir,
		Goal: sprint5AppGoal, PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		// The fixture's folder is not attached, so the start runs there as in a runner's worktree.
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
	})
}

func sprint5AppStop(n int, start *linkv1.Command) *linkv1.Command {
	return sprint5AppCommand(n, &linkv1.StopAgent{AgentId: start.GetStartAgent().GetAgentId(), StartId: start.GetId()})
}

// sprint5AppLeg is one stream that the test drives. The handler returns end's error.
type sprint5AppLeg struct {
	t      *testing.T
	stream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]
	end    chan error
	frames chan *linkv1.OpenRequest
	failed chan struct{}
	hello  *linkv1.Hello
	seen   []*linkv1.Event
}

type sprint5AppPeer struct {
	*appPeer
	legs chan *sprint5AppLeg
}

func newSprint5AppPeer(t *testing.T) *sprint5AppPeer {
	t.Helper()
	p := &sprint5AppPeer{legs: make(chan *sprint5AppLeg, 4)}
	p.appPeer = newAppPeer(t, nil, func(_ *appPeer, stream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
		leg := &sprint5AppLeg{t: t, stream: stream, end: make(chan error, 1)}
		p.legs <- leg
		return <-leg.end
	})
	return p
}

// accept takes the next stream and reads Hello. The peer keeps the stream until end is sent.
func (p *sprint5AppPeer) accept(t *testing.T) *sprint5AppLeg {
	t.Helper()
	var leg *sprint5AppLeg
	select {
	case leg = <-p.legs:
	case <-time.After(60 * time.Second):
		t.Fatal("the runner did not open the expected stream")
	}
	t.Cleanup(func() {
		select {
		case leg.end <- errors.New("the fixture ended the stream"):
		default:
		}
	})
	return leg
}

// welcome proves the server, checks the proof and admits the machine at mark.
func (l *sprint5AppLeg) welcome(p *sprint5AppPeer, mark uint64) {
	l.t.Helper()
	p.observeHello = func(hello *linkv1.Hello) { l.hello = hello }
	if err := p.welcome(l.stream, mark, true); err != nil {
		l.t.Fatal("the runner did not complete the signed opening")
	}
	l.frames, l.failed = make(chan *linkv1.OpenRequest, 512), make(chan struct{})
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

func (l *sprint5AppLeg) send(frame *linkv1.OpenResponse) {
	l.t.Helper()
	if l.stream.Send(frame) != nil {
		l.t.Fatal("the fixture could not send its frame")
	}
}

func (l *sprint5AppLeg) refuse() {
	l.end <- connect.NewError(connect.CodeUnavailable, errors.New("the fixture ended the stream"))
}

// frame returns the next frame other than a heartbeat within one deadline.
func (l *sprint5AppLeg) frame(missing string) *linkv1.OpenRequest {
	l.t.Helper()
	deadline := time.After(60 * time.Second)
	for {
		select {
		case frame := <-l.frames:
			if frame.GetHeartbeat() != nil {
				l.send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_HeartbeatAck{HeartbeatAck: &linkv1.HeartbeatAck{}}})
				continue
			}
			if event := frame.GetEvent(); event != nil {
				l.seen = append(l.seen, event)
			}
			return frame
		case <-l.failed:
			l.t.Fatal("the stream ended before " + missing)
		case <-deadline:
			l.t.Fatal(missing)
		}
	}
}

func (l *sprint5AppLeg) ack(n uint64) {
	l.send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_EventAck{EventAck: &linkv1.EventAck{Through: n}}})
}

func (l *sprint5AppLeg) command(cmd *linkv1.Command) {
	l.send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Command{Command: cmd}})
}

// until reads until done holds, acknowledging events when ack is set.
func (l *sprint5AppLeg) until(ack bool, missing string, done func(map[string]*linkv1.CommandResult) bool) map[string]*linkv1.CommandResult {
	l.t.Helper()
	results := make(map[string]*linkv1.CommandResult)
	for !done(results) {
		frame := l.frame(missing)
		if result := frame.GetCommandResult(); result != nil {
			results[result.GetCommandId()] = result
			continue
		}
		if event := frame.GetEvent(); event != nil && ack {
			l.ack(event.GetNumber())
		}
	}
	return results
}

func sprint5AppKinds(events []*linkv1.Event) string {
	var kinds []string
	for _, e := range events {
		switch {
		case e.GetFacts() != nil:
			kinds = append(kinds, "Facts")
		case e.GetHarnessesFound() != nil:
			kinds = append(kinds, "HarnessesFound")
		case e.GetAgentStarts() != nil:
			kinds = append(kinds, "AgentStarts")
		default:
			kinds = append(kinds, "other")
		}
	}
	return strings.Join(kinds, ",")
}

type sprint5AppChild struct {
	PID  int `json:"pid"`
	PGID int `json:"pgid"`
}

func sprint5AppLiveChild(t *testing.T, dir string) sprint5AppChild {
	t.Helper()
	var child sprint5AppChild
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
	// The test signals only the verified managed group, and only if the runner left it behind.
	t.Cleanup(func() {
		if sprint5AppAlive(child) {
			_ = unix.Kill(-child.PGID, unix.SIGKILL)
		}
	})
	return child
}

func sprint5AppAlive(child sprint5AppChild) bool {
	group, err := unix.Getpgid(child.PID)
	if err != nil || group != child.PGID {
		return false
	}
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", child.PID)); err == nil {
		if i := strings.LastIndexByte(string(data), ')'); i > 0 && i+2 < len(data) {
			return data[i+2] != 'Z'
		}
	}
	return unix.Kill(child.PID, 0) == nil
}

func sprint5AppGone(t *testing.T, child sprint5AppChild, missing string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for sprint5AppAlive(child) {
		if time.Now().After(deadline) {
			t.Fatal(missing)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func sprint5AppCheckout(t *testing.T, home, name string) string {
	t.Helper()
	dir := filepath.Join(home, name)
	if os.Mkdir(dir, 0o700) != nil {
		t.Fatal("could not create the fixture checkout")
	}
	cmd := exec.CommandContext(t.Context(), "git", "init", "--quiet", "--template=", "--initial-branch=main")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + home, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	if cmd.Run() != nil {
		t.Fatal("could not initialize the fixture checkout")
	}
	return dir
}

type sprint5AppClient struct {
	opts Options
	// accepted is the cumulative text the runner accepted, from output-accepted.
	accepted atomic.Uint64
	home     string
	reached  chan string
	status   chan int
	cancel   context.CancelFunc
	finished func() int
}

// startSprint5App runs the real runner with the scripted fixture until the test ends.
func startSprint5App(t *testing.T, p *sprint5AppPeer, tools *sprint5AppTools) *sprint5AppClient {
	t.Helper()
	opts, _ := appOptions(t)
	seedApp(t, opts, p.appPeer, false)
	endTestKeepers(t, opts.StateDir)
	c := &sprint5AppClient{opts: opts, home: filepath.Dir(opts.StateDir), reached: make(chan string, 64), status: make(chan int, 1)}
	opts.Runner = &RunnerFixture{
		HelperExecutable: tools.helper, AdapterPath: tools.agent, AdapterSHA256: tools.digest,
		ScriptDirectory: tools.scripts, SignInPath: filepath.Join(c.home, "absent-sign-in.json"),
		BufferBytes: sprint5AppBuffer,
		Checkpoint: func(_ context.Context, name, _, _ string, number uint64) error {
			if name == "output-accepted" {
				c.accepted.Store(max(c.accepted.Load(), number))
			}
			select {
			case c.reached <- name:
			default:
			}
			return nil
		},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	c.cancel = cancel
	go func() { c.status <- Run(ctx, opts) }()
	var once sync.Once
	var status int
	c.finished = func() int {
		once.Do(func() {
			select {
			case status = <-c.status:
			case <-time.After(60 * time.Second):
				t.Fatal("the runner did not return")
			}
		})
		return status
	}
	t.Cleanup(func() {
		cancel()
		c.finished()
	})
	return c
}

func (c *sprint5AppClient) checkpoint(t *testing.T, name string) {
	t.Helper()
	deadline := time.After(60 * time.Second)
	for {
		select {
		case got := <-c.reached:
			if got == name {
				return
			}
		case <-deadline:
			t.Fatal("the runner did not reach " + name)
		}
	}
}

func TestSprint5InventoryReplayOutput(t *testing.T) {
	// Serial. Cleanup can kill the scripted child's entire process group.
	tools := buildSprint5AppTools(t)
	p := newSprint5AppPeer(t)
	c := startSprint5App(t, p, tools)
	dir := sprint5AppCheckout(t, c.home, "lead")
	start := sprint5AppStart(201, 202, dir)
	stop := sprint5AppStop(203, start)

	// The scripted text overflows the outbox and the reader's credit, so output parks.
	var want strings.Builder
	steps := sprint5Session()
	for i := range 7 {
		piece := fmt.Sprintf("chunk %d ", i) + strings.Repeat(string(rune('a'+i)), 14000) + "\n"
		want.WriteString(piece)
		steps = append(steps, sprint5Text(piece))
	}
	steps = append(steps, sprint5Fields{"wait_file": "never-released"})
	tools.script(t, start.GetId(), steps)

	first := p.accept(t)
	first.welcome(p, 0)
	startup := first.until(false, "the first stream did not send its fresh reports", func(map[string]*linkv1.CommandResult) bool {
		return len(first.seen) >= 3
	})
	if len(startup) != 0 || sprint5AppKinds(first.seen) != "Facts,HarnessesFound,AgentStarts" ||
		len(first.seen[2].GetAgentStarts().GetStarts()) != 0 {
		t.Fatalf("the first stream sent %s, want Facts, HarnessesFound and an empty AgentStarts", sprint5AppKinds(first.seen))
	}
	oldInventory := first.seen[2]
	run := first.hello.GetRunId()

	// Hold the old inventory and every later report unacknowledged so the small outbox fills.
	first.ack(2)
	first.command(start)
	child := sprint5AppLiveChild(t, dir)
	c.checkpoint(t, "output-backpressured")
	first.command(stop)
	first.refuse()
	sprint5AppGone(t, child, "the stop did not end the managed group while the stream was down")

	second := p.accept(t)
	second.welcome(p, 2)
	last := second.hello.GetLastEventNumber()
	if second.hello.GetRunId() != run || last < 4 {
		t.Fatal("the replacement did not keep the run or announce the staged output")
	}
	var ended *linkv1.Event
	var inventory *linkv1.Event
	second.until(true, "the replacement did not replay the staged history", func(map[string]*linkv1.CommandResult) bool {
		for _, e := range second.seen {
			if e.GetNumber() > last && e.GetAgentStarts() != nil {
				inventory = e
			}
			if e.GetAgentEnded().GetStartId() == start.GetId() {
				ended = e
			}
		}
		return inventory != nil && ended != nil
	})
	second.command(stop)
	results := second.until(true, "the stop result", func(results map[string]*linkv1.CommandResult) bool {
		return results[stop.GetId()] != nil
	})
	if result := results[stop.GetId()]; result.GetOutcome() != linkv1.CommandOutcome_COMMAND_OUTCOME_DONE ||
		result.GetLastEventNumber() < ended.GetNumber() {
		t.Fatal("the stop receipt did not cover the durable end of the lead")
	}

	// The old inventory replays unchanged and first.
	if len(second.seen) == 0 || !proto.Equal(second.seen[0], oldInventory) {
		t.Fatal("the numbered old inventory did not replay first and unchanged")
	}
	// The staged text arrives exactly, with item offsets, before the end of the lead.
	var got strings.Builder
	offsets := make(map[string]uint32)
	for _, e := range second.seen {
		out := e.GetThreadOutput()
		if out.GetText() == nil {
			continue
		}
		if e.GetNumber() > ended.GetNumber() || out.GetStartId() != start.GetId() || out.GetRunId() != run {
			t.Fatal("staged output came after the end or named another start or run")
		}
		if out.GetText().GetPosition() != offsets[out.GetItemId()] {
			t.Fatal("a staged text piece did not continue at its item offset")
		}
		offsets[out.GetItemId()] += uint32(len(out.GetText().GetText()))
		got.WriteString(out.GetText().GetText())
	}
	staged := c.accepted.Load()
	if staged == 0 || got.String() != want.String()[:min(staged, uint64(want.Len()))] {
		t.Fatal("the replayed text was not exactly the text the runner accepted before the stop")
	}
	if ended.GetAgentEnded().GetReason() != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
		t.Fatal("the stopped lead did not end with the stopped reason")
	}
	// The new inventory lists the claim exactly when it was numbered before the end.
	claims := inventory.GetAgentStarts().GetStarts()
	switch {
	case inventory.GetNumber() < ended.GetNumber() && (len(claims) != 1 || claims[0].GetStartId() != start.GetId() || claims[0].GetProcessAlive()):
		t.Fatal("the new inventory before the end did not list the stopped claim without a living group")
	case inventory.GetNumber() > ended.GetNumber() && len(claims) != 0:
		t.Fatal("the new inventory after the end still listed the released claim")
	}
	c.cancel()
	c.finished()
}

func TestSprint5RemovedStopsRunner(t *testing.T) {
	// Serial. Cleanup can kill the scripted child's entire process group.
	tools := buildSprint5AppTools(t)
	p := newSprint5AppPeer(t)
	c := startSprint5App(t, p, tools)
	dir := sprint5AppCheckout(t, c.home, "lead")
	start := sprint5AppStart(211, 212, dir)
	tools.script(t, start.GetId(), append(sprint5Session(), sprint5Fields{"wait_file": "never-released"}))

	first := p.accept(t)
	first.welcome(p, 0)
	first.until(true, "the first stream did not send its fresh reports", func(map[string]*linkv1.CommandResult) bool {
		return len(first.seen) >= 3
	})
	first.command(start)
	child := sprint5AppLiveChild(t, dir)
	first.until(true, "the lead did not start", func(map[string]*linkv1.CommandResult) bool {
		for _, e := range first.seen {
			if e.GetAgentStarted().GetStartId() == start.GetId() {
				return true
			}
		}
		return false
	})
	first.refuse()

	// The child keeps running while the machine is disconnected.
	second := p.accept(t)
	if !sprint5AppAlive(child) {
		t.Fatal("the managed group ended while the runner was only disconnected")
	}
	// The first signed removal response stops the runner and its agent supervisor.
	if err := p.challenge(second.stream); err != nil {
		t.Fatal("the runner did not accept the signed challenge")
	}
	if frame, err := second.stream.Receive(); err != nil || frame.GetProof() == nil {
		t.Fatal("the runner did not prove its key before removal")
	}
	refusal := connect.NewError(connect.CodeFailedPrecondition, errors.New("the machine was removed"))
	refusal.Meta().Set("Lgtm-Link-Refusal", "unknown_machine")
	second.end <- refusal
	if status := c.finished(); status != 0 {
		t.Fatalf("verified removal returned %d, want 0", status)
	}
	if sprint5AppAlive(child) {
		t.Fatal("the runner returned after removal while the managed group still ran")
	}
	closeAppFolder(t, appFolder(t, c.opts.StateDir))
}
