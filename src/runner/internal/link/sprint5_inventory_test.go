package link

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
	"testing/synctest"
	"time"

	"connectrpc.com/connect"
	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
)

// The tests of item 9 drive Run with the production agent supervisor composed through
// RunOptions.NewRunner. Each stream has its own receiver, so the fixture can send
// while the runner still has frames on the way.

const sprint5HeldLimit = 4

type sprint5InventoryFixture struct {
	*runPeerFixture
	runtimes chan agents.Runtime
	// prepare replaces the runner's screening refresh while it is set. A start calls it
	// before it opens its checkout, so a blocking hook holds the start in preparation.
	prepare atomic.Pointer[func() error]
	// launch and helper give the native cases a real guard and the scripted agent.
	launch     func(context.Context, string, *linkv1.StartAgent) (string, error)
	tools      *sprint5Tools
	checkpoint func(context.Context, string, string, string, uint64) error
}

func newSprint5InventoryFixture(t *testing.T, tools *sprint5Tools) *sprint5InventoryFixture {
	t.Helper()
	f := &sprint5InventoryFixture{
		runPeerFixture: newRunPeerFixture(t, protocols[0]), runtimes: make(chan agents.Runtime, 8), tools: tools,
	}
	f.opts.Filter = NewOutgoingFilter()
	filter := f.opts.Filter
	f.opts.NewRunner = func(ctx context.Context, rt agents.Runtime) (*agents.Runner, error) {
		f.runtimes <- rt
		opts := agents.Options{
			StateDir: f.opts.Folder.Paths().Dir, RunID: rt.RunID, Limit: sprint5HeldLimit,
			Emit: rt.Emit, SpaceAvailable: rt.SpaceAvailable,
			Filter: agents.OutputFilter{SafeKey: func(value string) bool { return !filter.ContainsSecret(value) }},
			Refresh: func() error {
				if hook := f.prepare.Load(); hook != nil {
					return (*hook)()
				}
				return nil
			},
			Checkpoint: func(ctx context.Context, name, agent, start string, number uint64) error {
				if f.checkpoint != nil {
					return f.checkpoint(ctx, name, agent, start, number)
				}
				return nil
			},
		}
		if tools != nil {
			root := f.opts.Folder.Paths().Dir
			opts.HelperExecutable = tools.helper
			opts.Env = []string{"HOME=" + root, "XDG_CONFIG_HOME=" + root}
			opts.Launch = agents.ScriptedLaunch(tools.agent, tools.digest, tools.scripts)
		}
		return agents.New(ctx, opts)
	}
	return f
}

// holdPreparation blocks every start in preparation until the returned release runs.
// Each blocked start sends one value on the returned channel.
func (f *sprint5InventoryFixture) holdPreparation(t *testing.T, result error) (<-chan struct{}, func()) {
	t.Helper()
	arrived := make(chan struct{}, sprint5HeldLimit)
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	hook := func() error {
		arrived <- struct{}{}
		<-gate
		return result
	}
	f.prepare.Store(&hook)
	t.Cleanup(release)
	return arrived, release
}

func (f *sprint5InventoryFixture) runtime(t *testing.T) agents.Runtime {
	t.Helper()
	select {
	case rt := <-f.runtimes:
		if rt.Emit == nil || rt.SpaceAvailable == nil {
			t.Fatal("the runner was composed without the durable emitter or the space broadcast")
		}
		return rt
	default:
		t.Fatal("the link did not compose the runner before its first stream")
		return agents.Runtime{}
	}
}

func (f *sprint5InventoryFixture) requireOneRunner(t *testing.T) {
	t.Helper()
	select {
	case <-f.runtimes:
		t.Fatal("a reconnect composed a second runner instead of keeping the process run")
	default:
	}
}

func sprint5StartCommand(n, agent int, path string) *linkv1.Command {
	cmd := scanCommand(n, 1, time.Now().Add(5*time.Minute))
	cmd.Action = &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
		AgentId: sprint5ID(agent), Harness: "claude", ResolvedPath: path, Goal: "Inspect the café.\n",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		// The fixture's folder is not attached, so the start runs there as in a runner's worktree.
		FolderTarget: &linkv1.FolderTarget{Kind: linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE},
	}}
	return cmd
}

func sprint5StopCommand(n int, start *linkv1.Command) *linkv1.Command {
	cmd := scanCommand(n, 1, time.Now().Add(2*time.Minute))
	cmd.Action = &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
		AgentId: start.GetStartAgent().GetAgentId(), StartId: start.GetId(),
	}}
	return cmd
}

// sprint5Wire receives on its own goroutine. Sends still go through the peer's work loop.
type sprint5Wire struct {
	t      *testing.T
	leg    *wireLeg
	frames chan wireRead
	native bool
	// seen keeps every event of this stream in arrival order.
	seen []*linkv1.Event
}

func newSprint5Wire(t *testing.T, leg *wireLeg, native bool) *sprint5Wire {
	w := &sprint5Wire{t: t, leg: leg, frames: make(chan wireRead, 512), native: native}
	go func() {
		for {
			frame, err := leg.stream.Receive()
			select {
			case w.frames <- wireRead{frame, err}:
			case <-leg.closed:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return w
}

// sprint5AnyLast accepts any announced last number. A stream outage may add ordinary Facts.
const sprint5AnyLast = ^uint64(0)

// open reads Hello, proves the server and checks the announced bounds.
func (f *sprint5InventoryFixture) open(t *testing.T, native bool, first, last uint64) (*sprint5Wire, *linkv1.Hello) {
	t.Helper()
	var leg *wireLeg
	if native {
		leg = receiveWithin(t, f.peer.opens, 40*time.Second, "the runner did not open the expected stream")
	} else {
		leg = f.next(t, 20*time.Second)
	}
	w := newSprint5Wire(t, leg, native)
	frame, err := w.read("the runner did not send Hello")
	hello := frame.GetHello()
	if err != nil || hello == nil || hello.GetLinkRevision() != linkRevision {
		t.Fatal("the first frame was not a Hello of the active revision")
	}
	if hello.GetFirstEventNumber() != first || last != sprint5AnyLast && hello.GetLastEventNumber() != last {
		t.Fatalf("Hello announced first %d and last %d, want %d and %d",
			hello.GetFirstEventNumber(), hello.GetLastEventNumber(), first, last)
	}
	s := scene{keys: f.peer.keys}
	w.send(s.challenge(hello, fixedServerNonce))
	frame, err = w.read("the runner did not send its proof")
	if err != nil || !s.verifiesProof(hello, fixedServerNonce, frame.GetProof()) {
		t.Fatal("the machine did not send a valid proof")
	}
	return w, hello
}

func (w *sprint5Wire) read(missing string) (*linkv1.OpenRequest, error) {
	w.t.Helper()
	return w.readBy(time.Now().Add(40*time.Second), missing)
}

// readBy waits for one frame until deadline. Heartbeats do not extend a native wait.
func (w *sprint5Wire) readBy(deadline time.Time, missing string) (*linkv1.OpenRequest, error) {
	w.t.Helper()
	if !w.native {
		// The fake clock may advance less than a heartbeat interval while the runner works.
		budget := time.Now().Add(5 * time.Second)
		for {
			synctest.Wait()
			select {
			case read := <-w.frames:
				return read.frame, read.err
			default:
			}
			if !time.Now().Before(budget) {
				w.t.Fatal(missing)
				return nil, nil
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	select {
	case read := <-w.frames:
		return read.frame, read.err
	case <-time.After(time.Until(deadline)):
		w.t.Fatal(missing)
		return nil, nil
	}
}

func (w *sprint5Wire) send(frame *linkv1.OpenResponse) {
	w.t.Helper()
	result := make(chan error, 1)
	select {
	case w.leg.work <- func() { result <- w.leg.stream.Send(frame) }:
	case <-w.leg.closed:
		w.t.Fatal("the stream closed before the fixture could send its frame")
	}
	var err error
	if w.native {
		err = receiveWithin(w.t, result, 20*time.Second, "the fixture could not send its frame")
	} else {
		err = receiveNow(w.t, result, "the fixture could not send its frame")
	}
	if err != nil {
		w.t.Fatal("the fixture could not send its frame")
	}
}

// frame returns the next frame that is not a heartbeat. It acknowledges heartbeats.
func (w *sprint5Wire) frame(missing string) *linkv1.OpenRequest {
	w.t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for {
		frame, err := w.readBy(deadline, missing)
		if err != nil {
			w.t.Fatal("the stream closed before " + missing)
		}
		if frame.GetHeartbeat() == nil {
			if event := frame.GetEvent(); event != nil {
				w.seen = append(w.seen, event)
			}
			return frame
		}
		w.send(ackHeartbeat())
	}
}

// events reads n events, acknowledging each when ack is set. A command result in between fails.
func (w *sprint5Wire) events(n int, ack bool, missing string) []*linkv1.Event {
	w.t.Helper()
	var events []*linkv1.Event
	for len(events) < n {
		event := w.frame(missing).GetEvent()
		if event == nil {
			w.t.Fatal("a frame other than an event arrived before " + missing)
		}
		events = append(events, event)
		if ack {
			w.send(ackEvent(event.GetNumber()))
		}
	}
	return events
}

// until reads events and results until it has the result of cmd. It acknowledges every event.
func (w *sprint5Wire) until(cmd *linkv1.Command, missing string) ([]*linkv1.Event, *linkv1.CommandResult) {
	w.t.Helper()
	var events []*linkv1.Event
	for {
		frame := w.frame(missing)
		if result := frame.GetCommandResult(); result != nil {
			if result.GetCommandId() == cmd.GetId() {
				return events, result
			}
			continue
		}
		event := frame.GetEvent()
		if event == nil {
			w.t.Fatal("the stream sent an unexpected frame before " + missing)
		}
		events = append(events, event)
		w.send(ackEvent(event.GetNumber()))
	}
}

// results reads until every named command has a result. It acknowledges every event.
func (w *sprint5Wire) results(cmds ...*linkv1.Command) []*linkv1.CommandResult {
	w.t.Helper()
	got := make(map[string]*linkv1.CommandResult)
	for len(got) < len(cmds) {
		frame := w.frame("the command results")
		if result := frame.GetCommandResult(); result != nil {
			got[result.GetCommandId()] = result
		} else if event := frame.GetEvent(); event != nil {
			w.send(ackEvent(event.GetNumber()))
		}
	}
	var out []*linkv1.CommandResult
	for _, cmd := range cmds {
		if got[cmd.GetId()] == nil {
			w.t.Fatal("a command had no result")
		}
		out = append(out, got[cmd.GetId()])
	}
	return out
}

// quiet advances the fake clock and fails on any frame other than a heartbeat.
func (w *sprint5Wire) quiet(d time.Duration, unexpected string) {
	w.t.Helper()
	deadline := time.Now().Add(d)
	for {
		synctest.Wait()
		select {
		case read := <-w.frames:
			if read.err != nil {
				w.t.Fatal("the stream closed while it should stay quiet")
			}
			if read.frame.GetHeartbeat() == nil {
				w.t.Fatal(unexpected)
			}
			w.send(ackHeartbeat())
			continue
		default:
		}
		if !time.Now().Before(deadline) {
			return
		}
		time.Sleep(time.Second)
	}
}

// closedWithoutFrames requires the stream to end with no frame after the proof.
func (w *sprint5Wire) closedWithoutFrames(unexpected string) {
	w.t.Helper()
	synctest.Wait()
	receiveNow(w.t, w.leg.closed, "the replaced stream did not end")
	synctest.Wait()
	for len(w.frames) != 0 {
		if read := <-w.frames; read.err == nil && read.frame.GetHeartbeat() == nil {
			w.t.Fatal(unexpected)
		}
	}
}

// fresh reads events through the first inventory, acknowledging each when ack is set.
func (w *sprint5Wire) fresh(ack bool, missing string) []*linkv1.Event {
	w.t.Helper()
	var events []*linkv1.Event
	for len(events) == 0 || events[len(events)-1].GetAgentStarts() == nil {
		if len(events) > 8 {
			w.t.Fatal("the stream sent ordinary reports without its fresh inventory")
		}
		events = append(events, w.events(1, ack, missing)...)
	}
	return events
}

func sprint5Kind(e *linkv1.Event) string {
	switch {
	case e.GetFacts() != nil:
		return "Facts"
	case e.GetHarnessesFound() != nil:
		return "HarnessesFound"
	case e.GetAgentStarts() != nil:
		return "AgentStarts"
	case e.GetAgentStartFailed() != nil:
		return "AgentStartFailed"
	case e.GetAgentEnded() != nil:
		return "AgentEnded"
	case e.GetAgentStarted() != nil:
		return "AgentStarted"
	case e.GetThreadOutput() != nil:
		return "ThreadOutput"
	default:
		return "other"
	}
}

// requireSprint5Fresh checks the three fresh machine reports in their declared order and numbers.
func requireSprint5Fresh(t *testing.T, events []*linkv1.Event, first uint64) *linkv1.AgentStarts {
	t.Helper()
	want := []string{"Facts", "HarnessesFound", "AgentStarts"}
	if len(events) != len(want) {
		t.Fatalf("the stream sent %d fresh reports, want %d", len(events), len(want))
	}
	for i, event := range events {
		if sprint5Kind(event) != want[i] || event.GetNumber() != first+uint64(i) {
			t.Fatalf("fresh report %d was %s numbered %d, want %s numbered %d",
				i+1, sprint5Kind(event), event.GetNumber(), want[i], first+uint64(i))
		}
	}
	return events[2].GetAgentStarts()
}

// requireSprint5FreshAfter checks fresh reports after an outage. Ordinary machine reports
// may come first, and the last Facts, HarnessesFound and AgentStarts keep their order.
func requireSprint5FreshAfter(t *testing.T, events []*linkv1.Event, first uint64) *linkv1.AgentStarts {
	t.Helper()
	facts, harnesses := -1, -1
	for i, event := range events {
		if event.GetNumber() != first+uint64(i) {
			t.Fatalf("fresh report %d was numbered %d, want %d", i+1, event.GetNumber(), first+uint64(i))
		}
		switch sprint5Kind(event) {
		case "Facts":
			if harnesses < 0 {
				facts = i
			}
		case "HarnessesFound":
			harnesses = i
		case "AgentStarts":
			if i != len(events)-1 {
				t.Fatal("the stream numbered more than one fresh inventory")
			}
		default:
			t.Fatalf("an unexpected %s came before the fresh inventory", sprint5Kind(event))
		}
	}
	if len(events) == 0 || events[len(events)-1].GetAgentStarts() == nil || facts < 0 || harnesses < facts {
		t.Fatal("the fresh Facts, HarnessesFound and AgentStarts did not arrive in that order")
	}
	return events[len(events)-1].GetAgentStarts()
}

// sprint5ReleaseOf names the start that a release report retires, or nothing.
func sprint5ReleaseOf(e *linkv1.Event) string {
	if failed := e.GetAgentStartFailed(); failed != nil {
		return failed.GetStartId()
	}
	return e.GetAgentEnded().GetStartId()
}

func sprint5ReleaseReason(e *linkv1.Event) linkv1.AgentReportReason {
	if failed := e.GetAgentStartFailed(); failed != nil {
		return failed.GetReason()
	}
	return e.GetAgentEnded().GetReason()
}

type sprint5Held struct {
	start string
	run   string
	alive bool
}

func requireSprint5Held(t *testing.T, inventory *linkv1.AgentStarts, want ...sprint5Held) {
	t.Helper()
	got := inventory.GetStarts()
	if len(got) != len(want) {
		t.Fatalf("the inventory listed %d held starts, want %d", len(got), len(want))
	}
	for i, row := range got {
		if row.GetStartId() != want[i].start || row.GetRunId() != want[i].run || row.GetProcessAlive() != want[i].alive {
			t.Fatalf("held start %d did not match its start, producing run and group-alive bit", i+1)
		}
		if i > 0 && got[i-1].GetStartId() >= row.GetStartId() {
			t.Fatal("the inventory is not sorted by start")
		}
	}
}

func TestSprint5FreshInventory(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	t.Run("an approved start with no held start sends one empty inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5EmptyInventory)
	})
	t.Run("a stale inventory replays unchanged before the fresh one", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) { testSprint5RetainedInventory(t, 0) })
	})
	t.Run("an older server mark replays the retained suffix first", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) { testSprint5RetainedInventory(t, 1) })
	})
	t.Run("a higher mark discards the stale inventory before adoption ends", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5HigherMarkInventory)
	})
	t.Run("a waiting machine sends its inventory on approval", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5WaitingInventory)
	})
	t.Run("a lost Welcome sends nothing and the replacement sends one inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5LostWelcomeInventory)
	})
	t.Run("Facts carry a usable repository root and omit any other", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5FactsRoot)
	})
	t.Run("a missing default root is made private and published and an unsafe default is withheld", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5DefaultRoot)
	})
}

func testSprint5EmptyInventory(t *testing.T) {
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t)
	cancel, done := f.start(t)
	defer cancel()
	w, hello := f.open(t, false, 1, 0)
	rt := f.runtime(t)
	if rt.RunID != hello.GetRunId() {
		t.Fatal("the runner did not receive the run that Hello announced")
	}
	w.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	inventory := requireSprint5Fresh(t, w.events(3, true, "the approved stream did not send its fresh reports"), 1)
	requireSprint5Held(t, inventory)
	w.quiet(25*time.Second, "the approved stream sent a second fresh report")
	cancel()
	f.stop(t, done, nil)
	f.requireOneRunner(t)
}

func testSprint5RetainedInventory(t *testing.T, mark uint64) {
	f := newSprint5InventoryFixture(t, nil)
	stale := sprint5Inventory(sprint5ID(10), 2)
	seeded := [][]byte{fixtureFactsPayload(t, "retained"), sprint5RawReport(t, stale), fixtureFactsPayload(t, "retained later")}
	f.seed(t, seeded...)
	cancel, done := f.start(t)
	defer cancel()
	w, hello := f.open(t, false, 4, 3)
	w.send(welcomeFrame(runWelcome(approvedApproval, 1, mark)))
	replayed := w.events(3-int(mark), true, "the stream did not replay the retained suffix")
	for i, event := range replayed {
		number := mark + uint64(i) + 1
		want, err := decodeNumberedReport(number, seeded[number-1])
		if err != nil || !proto.Equal(event, want) {
			t.Fatalf("retained event %d did not replay unchanged before the fresh reports", number)
		}
	}
	inventory := requireSprint5Fresh(t, w.events(3, true, "the stream did not send its fresh reports after replay"), 4)
	requireSprint5Held(t, inventory)
	if w.seen[len(w.seen)-1].GetNumber() <= max(hello.GetLastEventNumber(), mark) {
		t.Fatal("the fresh inventory was not numbered above both announced marks")
	}
	w.quiet(25*time.Second, "the stream sent a second fresh inventory")
	cancel()
	f.stop(t, done, nil)
}

func testSprint5HigherMarkInventory(t *testing.T) {
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t, fixtureFactsPayload(t, "retained"), sprint5RawReport(t, sprint5Inventory(sprint5ID(10), 1)))
	adopted := make(chan struct{}, 1)
	resume := make(chan struct{})
	f.opts.AfterHistoryAdoption = func(ctx context.Context) {
		adopted <- struct{}{}
		select {
		case <-resume:
		case <-ctx.Done():
		}
	}
	cancel, done := f.start(t)
	defer cancel()
	w, _ := f.open(t, false, 3, 2)
	w.send(welcomeFrame(runWelcome(approvedApproval, 1, 9)))
	receiveNow(t, adopted, "Welcome did not reconcile the higher mark")
	synctest.Wait()
	if len(w.frames) != 0 {
		t.Fatal("the runner sent a frame before the higher mark was adopted and handed over")
	}
	close(resume)
	inventory := requireSprint5Fresh(t, w.events(3, true, "the stream did not send fresh reports above the higher mark"), 10)
	requireSprint5Held(t, inventory)
	w.quiet(25*time.Second, "the stream sent a stale or second inventory after adoption")
	cancel()
	f.stop(t, done, nil)
}

func testSprint5WaitingInventory(t *testing.T) {
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t)
	cancel, done := f.start(t)
	defer cancel()
	w, _ := f.open(t, false, 1, 0)
	w.send(welcomeFrame(runWelcome(waitingApproval, 1, 0)))
	w.quiet(25*time.Second, "a waiting machine sent a fresh report before approval")
	approve := stateCommand(40, time.Now().Add(time.Minute), 2, approvedApproval, "fixture machine")
	w.send(commandFrame(approve))
	events, result := w.until(approve, "the approval result")
	wantCommandResult(t, result, approve, commandDone)
	events = append(events, w.events(3-len(events), true, "the approved machine did not send its fresh reports")...)
	requireSprint5Held(t, requireSprint5Fresh(t, events, 1))
	w.quiet(25*time.Second, "approval sent a second inventory")
	cancel()
	f.stop(t, done, nil)
}

func testSprint5LostWelcomeInventory(t *testing.T) {
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t)
	cancel, done := f.start(t)
	defer cancel()
	first, hello := f.open(t, false, 1, 0)
	first.leg.refuse <- peerError(connect.CodeUnavailable, "", "")
	first.closedWithoutFrames("the runner sent a frame after a lost Welcome")
	second, retry := f.open(t, false, 1, 0)
	if retry.GetRunId() != hello.GetRunId() {
		t.Fatal("losing Welcome changed the process run")
	}
	second.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	requireSprint5Held(t, requireSprint5Fresh(t, second.events(3, true, "the replacement did not send its fresh reports"), 1))
	second.quiet(25*time.Second, "the replacement sent a second inventory")
	f.runtime(t)
	f.requireOneRunner(t)
	cancel()
	f.stop(t, done, nil)
}

func testSprint5FactsRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the fixture folder")
	}
	const planted = "planted-root-credential-41d2"
	for _, test := range []struct {
		name    string
		root    string
		make    bool
		publish bool
	}{
		{"an existing configured root", filepath.Join(base, "usable"), true, true},
		{"a missing configured root other than the default", filepath.Join(base, "absent"), false, false},
		{"a root whose path matches a credential", filepath.Join(base, planted), true, false},
	} {
		f := newSprint5InventoryFixture(t, nil)
		f.seed(t)
		f.opts.Filter.AddSecrets(planted)
		if test.make && os.Mkdir(test.root, 0o700) != nil {
			t.Fatal("could not prepare the configured root")
		}
		f.opts.Settings = config.Settings{RepositoriesFolder: test.root, AgentLimit: 4}
		cancel, done := f.start(t)
		w, _ := f.open(t, false, 1, 0)
		w.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
		events := w.events(3, true, "the approved stream did not send its fresh reports")
		requireSprint5Fresh(t, events, 1)
		facts := events[0].GetFacts()
		switch {
		case test.publish && facts.GetRepositoryRoot() != test.root:
			t.Errorf("%s: Facts did not publish the canonical repository root", test.name)
		case !test.publish && facts.RepositoryRoot != nil:
			t.Errorf("%s: Facts published a root the runner cannot safely use", test.name)
		}
		if _, err := os.Lstat(filepath.Join(base, "absent")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the runner created a configured root other than the default", test.name)
		}
		cancel()
		f.stop(t, done, nil)
	}
}

// testSprint5DefaultRoot configures the default repositories folder. The runner prepares
// a missing default as a private folder of its own, and withholds a default it cannot trust.
func testSprint5DefaultRoot(t *testing.T) {
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal("could not resolve the fixture folder")
	}
	for _, test := range []struct {
		name          string
		homeWorkspace bool
		mode          os.FileMode
		link          bool
		publish       bool
	}{
		{name: "a missing private default", publish: true},
		{name: "a readable private default", mode: 0o755},
		{name: "a linked private default", link: true},
		{name: "an existing home workspace", homeWorkspace: true, mode: 0o755, publish: true},
		{name: "a group-writable home workspace", homeWorkspace: true, mode: 0o775},
		{name: "a read-only home workspace", homeWorkspace: true, mode: 0o555},
		{name: "a linked home workspace", homeWorkspace: true, link: true},
	} {
		f := newSprint5InventoryFixture(t, nil)
		f.seed(t)
		root := f.opts.Folder.Paths().Repositories
		if test.homeWorkspace {
			f.opts.ScanOptions.Home = t.TempDir()
			root = config.DefaultSettings(f.opts.ScanOptions.Home).RepositoriesFolder
		}
		if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: the default repositories folder existed before the fixture prepared it", test.name)
		}
		switch {
		case test.link:
			if err := os.Symlink(elsewhere, root); err != nil {
				t.Fatal(err)
			}
		case test.mode != 0:
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(root, test.mode); err != nil {
				t.Fatal(err)
			}
		}
		f.opts.Settings = config.Settings{RepositoriesFolder: root, AgentLimit: 4}
		cancel, done := f.start(t)
		w, _ := f.open(t, false, 1, 0)
		w.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
		events := w.events(3, true, "the approved stream did not send its fresh reports")
		requireSprint5Fresh(t, events, 1)
		facts := events[0].GetFacts()
		if test.publish {
			want := test.mode
			if want == 0 {
				want = 0o700
			}
			var stat unix.Stat_t
			if unix.Lstat(root, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
				t.Errorf("%s: the runner did not make the default repositories folder", test.name)
			} else if os.FileMode(stat.Mode).Perm() != want || int(stat.Uid) != os.Geteuid() {
				t.Errorf("%s: the default folder had mode %#o and owner %d, want %#o and the effective user",
					test.name, stat.Mode&0o777, stat.Uid, want)
			}
			canonical, err := filepath.EvalSymlinks(root)
			if err != nil || facts.RepositoryRoot == nil || facts.GetRepositoryRoot() != canonical {
				t.Errorf("%s: Facts did not publish the canonical default root", test.name)
			}
		} else if facts.RepositoryRoot != nil {
			t.Errorf("%s: Facts published a default root the runner cannot trust", test.name)
		}
		cancel()
		f.stop(t, done, nil)
	}
}

func TestSprint5InventoryReplacement(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	t.Run("an unnumbered snapshot is discarded when the stream is replaced", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5UnnumberedSnapshot)
	})
	t.Run("a numbered snapshot replays before the new inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5NumberedSnapshot)
	})
	t.Run("an acknowledgement frees room for the waiting inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) { testSprint5InventorySpace(t, false) })
	})
	t.Run("an adopted mark frees room for the waiting inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, func(t *testing.T) { testSprint5InventorySpace(t, true) })
	})
	t.Run("a stop races the inventory while acknowledgements progress", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5StopRacesInventory)
	})
	t.Run("withdrawn and restored approval numbers one fresh snapshot", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5WithdrawnApproval)
	})
	t.Run("waiting releases cannot overtake the inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5InventoryAheadOfReleases)
	})
	t.Run("a release during a withdrawal takes its number before the restored inventory", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5WithdrawnRelease)
	})
}

func TestSprint5RequestedScanOrder(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	for _, tc := range []struct {
		name string
		held bool
		want linkv1.CommandOutcome
	}{
		{"held scan is overtaken", true, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED},
		{"later scan commits", false, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. This case changes the shared newRunLinkClient setting.
			synctest.Test(t, func(t *testing.T) {
				f := newSprint5InventoryFixture(t, nil)
				f.seed(t)
				var holdNext atomic.Bool
				started := make(chan context.Context, 1)
				gate := make(chan struct{})
				release := sync.OnceFunc(func() { close(gate) })
				scan := runReportProbes.scan
				runReportProbes.scan = func(ctx context.Context, opts harness.ScanOptions) []harness.Found {
					if holdNext.Swap(false) {
						started <- ctx
						<-gate
					}
					return scan(ctx, opts)
				}
				cancel, done := f.start(t)
				defer cancel()
				defer release()

				first, _ := f.open(t, false, 1, 0)
				f.runtime(t)
				first.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
				requireSprint5Fresh(t, first.fresh(true, "the first stream did not send its fresh reports"), 1)
				expiry := time.Now().Add(time.Minute)
				cmd := scanCommand(1, 1, expiry)
				var scanCtx context.Context
				if tc.held {
					holdNext.Store(true)
					first.send(commandFrame(cmd))
					scanCtx = receiveNow(t, started, "the requested scan did not start before reconnecting")
					cmd = scanCommand(1, 2, expiry)
				}

				first.leg.refuse <- peerError(connect.CodeUnavailable, "", "")
				second, hello := f.open(t, false, 1, sprint5AnyLast)
				mark := hello.GetLastEventNumber()
				second.send(welcomeFrame(runWelcome(approvedApproval, 1, mark)))
				fresh := second.fresh(true, "the replacement stream did not send its fresh reports")
				requireSprint5FreshAfter(t, fresh, mark+1)
				last := fresh[len(fresh)-1].GetNumber()

				second.send(commandFrame(cmd))
				if tc.held {
					if scanCtx.Err() != nil {
						t.Fatal("the requested probe was canceled during reconnect")
					}
					second.quiet(0, "the replacement stream sent a report or result while the probe was held")
					release()
				}
				events, result := second.until(cmd, "the requested scan result")
				if result.GetAttempt() != cmd.GetAttempt() || result.GetOutcome() != tc.want {
					t.Errorf("the scan result was %s on attempt %d, want %s on attempt %d",
						result.GetOutcome(), result.GetAttempt(), tc.want, cmd.GetAttempt())
				}
				if tc.held {
					if len(events) != 0 || result.GetLastEventNumber() != last {
						t.Errorf("the overtaken scan sent %d events before its result and recorded event number %d, want no events and number %d",
							len(events), result.GetLastEventNumber(), last)
					}
				} else {
					// A result can reach the wire before the report already numbered on disk.
					if len(events) == 0 {
						events = second.events(1, true, "the later scan did not send its numbered report")
					}
					if len(events) != 1 || events[0].GetHarnessesFound() == nil ||
						events[0].GetNumber() != last+1 || result.GetLastEventNumber() != last+1 {
						t.Error("the later scan did not commit one HarnessesFound at the next number and include it in the result")
					}
				}
				second.quiet(0, "the stream sent an extra frame after the scan report and result")
				cancel()
				f.stop(t, done, nil)
			})
		})
	}
}

// fullSprint5Stream starts a run whose outbox holds three events. One retained row and the
// two fresh machine reports fill it, so the fresh inventory waits without a number.
func fullSprint5Stream(t *testing.T) (*sprint5InventoryFixture, *sprint5Wire, *linkv1.Hello, context.CancelFunc, <-chan runResult) {
	t.Helper()
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t, fixtureFactsPayload(t, "retained"))
	f.opts.StoreOptions = StoreOptions{MaxEvents: 3}
	cancel, done := f.start(t)
	w, hello := f.open(t, false, 2, 1)
	w.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	events := w.events(3, false, "the stream did not send the retained row and the two machine reports")
	for i, want := range []string{"Facts", "Facts", "HarnessesFound"} {
		if sprint5Kind(events[i]) != want || events[i].GetNumber() != uint64(i+1) {
			t.Fatal("the full outbox did not hold the retained row and the two machine reports")
		}
	}
	w.quiet(25*time.Second, "the inventory took a number in a full outbox")
	return f, w, hello, cancel, done
}

func testSprint5UnnumberedSnapshot(t *testing.T) {
	f, first, hello, cancel, done := fullSprint5Stream(t)
	defer cancel()
	arrived, release := f.holdPreparation(t, errors.New("fixture preparation ends"))
	start := sprint5StartCommand(61, 60, "/fixture/held")
	first.send(commandFrame(start))
	receiveNow(t, arrived, "the start did not reach preparation")
	first.quiet(5*time.Second, "the old snapshot took a number")
	first.leg.refuse <- peerError(connect.CodeUnavailable, "", "")

	second, _ := f.open(t, false, 2, 3)
	second.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	replayed := second.events(3, false, "the replacement did not replay the three retained rows")
	second.send(ackEvent(replayed[2].GetNumber()))
	fresh := second.fresh(true, "the replacement did not send its fresh reports after room was freed")
	inventory := requireSprint5FreshAfter(t, fresh, 4)
	requireSprint5Held(t, inventory, sprint5Held{start.GetId(), hello.GetRunId(), false})
	for _, event := range append(first.seen, replayed...) {
		if event.GetAgentStarts() != nil {
			t.Fatal("the unnumbered snapshot of the replaced stream was numbered or sent")
		}
	}
	release()
	cancel()
	f.stop(t, done, nil)
}

func testSprint5NumberedSnapshot(t *testing.T) {
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t)
	cancel, done := f.start(t)
	defer cancel()
	first, hello := f.open(t, false, 1, 0)
	first.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	startup := first.events(3, false, "the first stream did not send its fresh reports")
	requireSprint5Held(t, requireSprint5Fresh(t, startup, 1))
	first.send(ackEvent(2))
	arrived, release := f.holdPreparation(t, errors.New("fixture preparation ends"))
	// Admit the later start first, so that the inventory must sort them.
	later, earlier := sprint5StartCommand(63, 70, "/fixture/later"), sprint5StartCommand(62, 71, "/fixture/earlier")
	for _, cmd := range []*linkv1.Command{later, earlier} {
		first.send(commandFrame(cmd))
		receiveNow(t, arrived, "a start did not reach preparation")
	}
	first.leg.refuse <- peerError(connect.CodeUnavailable, "", "")

	second, announced := f.open(t, false, 1, sprint5AnyLast)
	second.send(welcomeFrame(runWelcome(approvedApproval, 1, 2)))
	last := announced.GetLastEventNumber()
	if last < 3 {
		t.Fatal("the replacement did not announce the numbered inventory")
	}
	replayed := second.events(int(last-2), true, "the replacement did not replay the numbered inventory")
	if !proto.Equal(replayed[0], startup[2]) {
		t.Fatal("the numbered inventory did not replay with its number and bytes")
	}
	inventory := requireSprint5FreshAfter(t, second.fresh(true, "the replacement did not send its fresh reports"), last+1)
	run := hello.GetRunId()
	requireSprint5Held(t, inventory, sprint5Held{earlier.GetId(), run, false}, sprint5Held{later.GetId(), run, false})
	release()
	cancel()
	f.stop(t, done, nil)
}

func testSprint5InventorySpace(t *testing.T, adoption bool) {
	f, w, _, cancel, done := fullSprint5Stream(t)
	defer cancel()
	if !adoption {
		w.send(ackEvent(1))
		next := w.events(1, true, "the acknowledgement did not wake the waiting inventory")
		if next[0].GetAgentStarts() == nil || next[0].GetNumber() != 4 {
			t.Fatal("the room freed by the acknowledgement did not go to the inventory")
		}
	} else {
		w.leg.refuse <- peerError(connect.CodeUnavailable, "", "")
		second, _ := f.open(t, false, 2, 3)
		second.send(welcomeFrame(runWelcome(approvedApproval, 1, 3)))
		requireSprint5FreshAfter(t, second.fresh(true, "the adopted mark did not free room for the fresh reports"), 4)
		w = second
	}
	w.quiet(25*time.Second, "a second inventory followed")
	cancel()
	f.stop(t, done, nil)
}

func testSprint5StopRacesInventory(t *testing.T) {
	f, w, hello, cancel, done := fullSprint5Stream(t)
	defer cancel()
	arrived, release := f.holdPreparation(t, nil)
	start := sprint5StartCommand(64, 72, "/fixture/stopped")
	w.send(commandFrame(start))
	receiveNow(t, arrived, "the start did not reach preparation")
	stop := sprint5StopCommand(65, start)
	w.send(commandFrame(stop))
	synctest.Wait()
	release()
	// Free one row at a time while the inventory and the release both wait for room.
	var events []*linkv1.Event
	var stopResult *linkv1.CommandResult
	for acked := uint64(1); stopResult == nil; acked++ {
		if acked > 12 {
			t.Fatal("the stop did not finish while acknowledgements progressed")
		}
		w.send(ackEvent(acked))
		synctest.Wait()
		for len(w.frames) != 0 {
			frame := w.frame("a frame after the acknowledgement")
			if result := frame.GetCommandResult(); result != nil && result.GetCommandId() == stop.GetId() {
				stopResult = result
			} else if event := frame.GetEvent(); event != nil {
				events = append(events, event)
			}
		}
	}
	wantCommandResult(t, stopResult, stop, commandDone)
	var inventory, released *linkv1.Event
	for _, event := range events {
		switch {
		case event.GetAgentStarts() != nil && inventory == nil:
			inventory = event
		case event.GetAgentStarts() != nil:
			t.Fatal("the stream numbered a second inventory")
		case sprint5ReleaseOf(event) == start.GetId():
			released = event
		}
	}
	if inventory == nil || released == nil || stopResult.GetLastEventNumber() < released.GetNumber() {
		t.Fatal("the inventory, the exact release and the stop result were not all sent in order")
	}
	if sprint5ReleaseReason(released) != linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED {
		t.Fatal("the stopped preparation did not release with the stopped reason")
	}
	if inventory.GetNumber() < released.GetNumber() {
		requireSprint5Held(t, inventory.GetAgentStarts(), sprint5Held{start.GetId(), hello.GetRunId(), false})
	} else {
		requireSprint5Held(t, inventory.GetAgentStarts())
	}
	cancel()
	f.stop(t, done, nil)
}

func testSprint5WithdrawnApproval(t *testing.T) {
	f, w, hello, cancel, done := fullSprint5Stream(t)
	defer cancel()
	withdraw := stateCommand(41, time.Now().Add(time.Minute), 2, waitingApproval, "")
	w.send(commandFrame(withdraw))
	_, result := w.until(withdraw, "the withdrawal result")
	wantCommandResult(t, result, withdraw, commandDone)
	// Room appears while the machine waits. The withdrawn snapshot must not use it.
	w.send(ackEvent(3))
	w.quiet(25*time.Second, "a waiting machine numbered or sent an event")
	restore := stateCommand(42, time.Now().Add(time.Minute), 3, approvedApproval, "fixture machine")
	w.send(commandFrame(restore))
	events, result := w.until(restore, "the restored approval result")
	wantCommandResult(t, result, restore, commandDone)
	arrived, release := f.holdPreparation(t, errors.New("fixture preparation ends"))
	start := sprint5StartCommand(66, 73, "/fixture/after-restore")
	w.send(commandFrame(start))
	receiveNow(t, arrived, "the start after restored approval did not reach preparation")
	_ = release
	events = append(events, w.events(3-len(events), true, "the restored approval did not send its fresh reports")...)
	inventory := requireSprint5Fresh(t, events, 4)
	if len(inventory.GetStarts()) > 1 {
		t.Fatal("the restored inventory listed more than the one held start")
	}
	if len(inventory.GetStarts()) == 1 {
		requireSprint5Held(t, inventory, sprint5Held{start.GetId(), hello.GetRunId(), false})
	}
	w.quiet(25*time.Second, "the restored approval numbered a second snapshot")
	release()
	cancel()
	f.stop(t, done, nil)
}

// testSprint5WithdrawnRelease ends a held preparation while approval is withdrawn. The
// withdrawn snapshot was never numbered, so it must not keep the inventory's priority, and
// the release takes the room that the acknowledgement frees.
func testSprint5WithdrawnRelease(t *testing.T) {
	f, w, _, cancel, done := fullSprint5Stream(t)
	defer cancel()
	arrived, release := f.holdPreparation(t, errors.New("fixture preparation ends"))
	start := sprint5StartCommand(68, 79, "/fixture/withdrawn")
	gates := f.gates(t, start.GetId(), "after-release-buffered")
	w.send(commandFrame(start))
	receiveNow(t, arrived, "the start did not reach preparation")
	withdraw := stateCommand(41, time.Now().Add(time.Minute), 2, waitingApproval, "")
	w.send(commandFrame(withdraw))
	_, result := w.until(withdraw, "the withdrawal result")
	wantCommandResult(t, result, withdraw, commandDone)
	w.send(ackEvent(3))
	release()
	number := receiveNow(t, gates["after-release-buffered"].reached,
		"the release of a start that ended during the withdrawal did not take a number")
	if number != 4 {
		t.Fatalf("the release during the withdrawal was numbered %d, want 4", number)
	}
	gates["after-release-buffered"].open()

	restore := stateCommand(42, time.Now().Add(time.Minute), 3, approvedApproval, "fixture machine")
	w.send(commandFrame(restore))
	var events []*linkv1.Event
	for len(events) == 0 || events[len(events)-1].GetAgentStarts() == nil {
		if len(events) > 8 {
			t.Fatal("the restored approval sent ordinary reports without its fresh inventory")
		}
		// Command results may come in between. Only the order of the events matters here.
		if event := w.frame("the restored approval did not send the release and its fresh reports").GetEvent(); event != nil {
			events = append(events, event)
			w.send(ackEvent(event.GetNumber()))
		}
	}
	if sprint5ReleaseOf(events[0]) != start.GetId() || events[0].GetNumber() != 4 {
		t.Fatal("the release numbered during the withdrawal was not the first event after the restore")
	}
	requireSprint5Held(t, requireSprint5Fresh(t, events[1:], 5))
	w.quiet(25*time.Second, "the restored approval numbered a second snapshot")
	cancel()
	f.stop(t, done, nil)
}

func testSprint5InventoryAheadOfReleases(t *testing.T) {
	f, w, hello, cancel, done := fullSprint5Stream(t)
	defer cancel()
	// Missing checkouts fail at once. Each release then waits for room like any other append.
	var starts []*linkv1.Command
	for i := range 3 {
		start := sprint5StartCommand(67+i, 74+i, fmt.Sprintf("/fixture/missing-%d", i))
		starts = append(starts, start)
		w.send(commandFrame(start))
	}
	w.quiet(5*time.Second, "a release or an inventory took a number in a full outbox")
	w.send(ackEvent(1))
	next := w.events(1, false, "the freed room was not used")
	if next[0].GetAgentStarts() == nil || next[0].GetNumber() != 4 {
		t.Fatalf("a waiting %s overtook the inventory", sprint5Kind(next[0]))
	}
	run := hello.GetRunId()
	requireSprint5Held(t, next[0].GetAgentStarts(), sprint5Held{starts[0].GetId(), run, false},
		sprint5Held{starts[1].GetId(), run, false}, sprint5Held{starts[2].GetId(), run, false})
	w.send(ackEvent(next[0].GetNumber()))
	for _, result := range w.results(starts...) {
		if result.GetOutcome() != commandFailed {
			t.Fatal("a start with a missing checkout did not fail")
		}
	}
	cancel()
	f.stop(t, done, nil)
}

// The native cases launch the real guard and the scripted agent.

type sprint5Tools struct {
	helper, agent, scripts string
	digest                 [32]byte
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
	tools := &sprint5Tools{helper: filepath.Join(root, "lgtm-runner"), agent: filepath.Join(root, "scripted-agent"),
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

func (s *sprint5Tools) script(t *testing.T, start string, steps ...string) {
	t.Helper()
	data := []byte(`{"steps":[` + joinSprint5Steps(steps) + `]}`)
	if !json.Valid(data) || os.WriteFile(filepath.Join(s.scripts, start+".json"), data, 0o600) != nil {
		t.Fatal("could not write the scripted scenario")
	}
}

func joinSprint5Steps(steps []string) string {
	out := ""
	for i, step := range steps {
		if i > 0 {
			out += ","
		}
		out += step
	}
	return out
}

// sprint5Checkout makes an unborn local repository for one lead.
func sprint5Checkout(t *testing.T, root, name string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	if os.Mkdir(dir, 0o700) != nil {
		t.Fatal("could not create the fixture checkout")
	}
	cmd := exec.CommandContext(t.Context(), "git", "init", "--quiet", "--template=", "--initial-branch=main")
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + root, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull}
	if cmd.Run() != nil {
		t.Fatal("could not initialize the fixture checkout")
	}
	return dir
}

type sprint5Child struct {
	PID  int `json:"pid"`
	PGID int `json:"pgid"`
}

// sprint5LiveChild waits for the scripted child and returns its identity.
func sprint5LiveChild(t *testing.T, dir string) sprint5Child {
	t.Helper()
	var child sprint5Child
	deadline := time.Now().Add(30 * time.Second)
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
	// Never leave the managed group behind, even when the runner under test fails to end it.
	t.Cleanup(func() {
		if group, err := unix.Getpgid(child.PID); err == nil && group == child.PGID && sprint5Alive(child) {
			_ = unix.Kill(-child.PGID, unix.SIGKILL)
		}
	})
	return child
}

// sprint5Alive reports whether the child still runs in its recorded group. A zombie is gone.
func sprint5Alive(child sprint5Child) bool {
	group, err := unix.Getpgid(child.PID)
	if err != nil || group != child.PGID {
		return false
	}
	if data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", child.PID)); err == nil {
		for i := len(data) - 1; i > 0; i-- {
			if data[i] == ')' && i+2 < len(data) {
				return data[i+2] != 'Z'
			}
		}
	}
	return unix.Kill(child.PID, 0) == nil
}

func sprint5Marker(t *testing.T, dir, name string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the scripted agent did not reach its expected step")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type sprint5Gate struct {
	reached chan uint64
	resume  chan struct{}
	open    func()
}

// gates holds the runner at the named checkpoints of one start.
func (f *sprint5InventoryFixture) gates(t *testing.T, start string, names ...string) map[string]*sprint5Gate {
	t.Helper()
	gates := make(map[string]*sprint5Gate)
	for _, name := range names {
		g := &sprint5Gate{reached: make(chan uint64, 1), resume: make(chan struct{})}
		g.open = sync.OnceFunc(func() { close(g.resume) })
		t.Cleanup(g.open)
		gates[name] = g
	}
	f.checkpoint = func(ctx context.Context, name, _, id string, number uint64) error {
		g := gates[name]
		if g == nil || id != start {
			return nil
		}
		select {
		case g.reached <- number:
		default:
		}
		select {
		case <-g.resume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return gates
}

func (g *sprint5Gate) wait(t *testing.T, missing string) uint64 {
	t.Helper()
	return receiveWithin(t, g.reached, 40*time.Second, missing)
}

// reconnect ends the current stream and returns the next one with its fresh inventory. The
// new Welcome adopts the announced history, so only fresh reports follow.
func (f *sprint5InventoryFixture) reconnect(t *testing.T, w *sprint5Wire) (*sprint5Wire, *linkv1.Hello, *linkv1.Event) {
	t.Helper()
	w.leg.refuse <- peerError(connect.CodeUnavailable, "", "")
	next, hello := f.open(t, true, 1, sprint5AnyLast)
	last := hello.GetLastEventNumber()
	next.send(welcomeFrame(runWelcome(approvedApproval, 1, last)))
	events := next.fresh(true, "the replacement stream did not send its fresh inventory")
	requireSprint5FreshAfter(t, events, last+1)
	return next, hello, events[len(events)-1]
}

func TestSprint5InventoryPhases(t *testing.T) {
	// Serial. This case changes the shared newRunLinkClient setting.
	t.Run("two withheld preparations are both listed in order", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		synctest.Test(t, testSprint5PreparationPhase)
	})
	tools := buildSprint5Tools(t)
	t.Run("a guarded startup lists its living group", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		testSprint5GuardedPhase(t, tools)
	})
	t.Run("teardown counts the living group and release retires the claim", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		testSprint5TeardownPhase(t, tools)
	})
	t.Run("a group that ends without a record is listed as not alive", func(t *testing.T) {
		// Serial. This case changes the shared newRunLinkClient setting.
		testSprint5UnrecordedGroupEnd(t, tools)
	})
}

// sprint5Journal holds the fields of the runner's journal that the probe case reads.
type sprint5Journal struct {
	SupervisorPID int  `json:"supervisor_pid"`
	GroupID       int  `json:"group_id"`
	GroupGone     bool `json:"group_gone"`
}

func (f *sprint5InventoryFixture) journal(t *testing.T, start string) sprint5Journal {
	t.Helper()
	path := filepath.Join(f.opts.Folder.Paths().Dir, "runner", fmt.Sprintf("%x.json", sha256.Sum256([]byte(start))))
	var record sprint5Journal
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &record) != nil {
		t.Fatal("could not read the runner's journal of the start")
	}
	return record
}

type sprint5Process struct {
	pid, parent, group int
	state              byte
}

// sprint5Processes reads the process table of the machine.
func sprint5Processes(t *testing.T) []sprint5Process {
	t.Helper()
	var table []sprint5Process
	if runtime.GOOS == "darwin" {
		out, err := exec.CommandContext(t.Context(), "/bin/ps", "-A", "-o", "pid=,ppid=,pgid=,stat=").Output()
		if err != nil {
			t.Fatal("could not read the process table")
		}
		for _, line := range strings.Split(string(out), "\n") {
			var p sprint5Process
			var stat string
			if _, err := fmt.Sscan(line, &p.pid, &p.parent, &p.group, &stat); err == nil && stat != "" {
				p.state = stat[0]
				table = append(table, p)
			}
		}
		return table
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal("could not read the process table")
	}
	for _, entry := range entries {
		var p sprint5Process
		if _, err := fmt.Sscan(entry.Name(), &p.pid); err != nil {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		// The command name may hold spaces, so parse after its closing parenthesis.
		end := len(data) - 1
		for end > 0 && data[end] != ')' {
			end--
		}
		var stat string
		if _, err := fmt.Sscan(string(data[end+1:]), &stat, &p.parent, &p.group); err == nil && stat != "" {
			p.state = stat[0]
			table = append(table, p)
		}
	}
	return table
}

// sprint5WaitProcess waits until a process of the table satisfies done.
func sprint5WaitProcess(t *testing.T, missing string, done func([]sprint5Process) bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !done(sprint5Processes(t)) {
		if time.Now().After(deadline) {
			t.Fatal(missing)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// testSprint5UnrecordedGroupEnd ends the managed group while its supervisor is frozen, so
// that nothing records the end in the journal. The inventory must then ask the process
// table, and it must find no living member.
func testSprint5UnrecordedGroupEnd(t *testing.T, tools *sprint5Tools) {
	f, w, hello, stop := startSprint5Native(t, tools)
	dir := sprint5Checkout(t, f.opts.Folder.Paths().Dir, "unrecorded")
	start := sprint5StartCommand(86, 95, dir)
	gates := f.gates(t, start.GetId(), "before-startup-teardown")
	// The adapter refuses the protocol and waits, as in the teardown case.
	tools.script(t, start.GetId(), `{"spawn_child":"child-identity"}`, `{"expect_method":"initialize"}`,
		`{"write_frame":{"jsonrpc":"2.0","result":{"protocolVersion":99}},"reply_to_last_request":true}`,
		`{"wait_file":"never-released"}`)
	w.send(commandFrame(start))
	child := sprint5LiveChild(t, dir)
	gates["before-startup-teardown"].wait(t, "the failed startup did not reach teardown")
	record := f.journal(t, start.GetId())
	if record.GroupGone || record.GroupID != child.PGID || record.SupervisorPID <= 1 {
		t.Fatal("the journal did not hold the living group and its supervisor")
	}
	supervisor := record.SupervisorPID
	sprint5WaitProcess(t, "the supervisor of the group was not a child of the runner", func(table []sprint5Process) bool {
		for _, p := range table {
			if p.pid == supervisor {
				return p.parent == os.Getpid()
			}
		}
		return false
	})
	// Freeze the supervisor, so that nothing writes the end of the group into the journal.
	if unix.Kill(supervisor, unix.SIGSTOP) != nil {
		t.Fatal("could not freeze the supervisor")
	}
	resume := sync.OnceFunc(func() { _ = unix.Kill(supervisor, unix.SIGCONT) })
	t.Cleanup(resume)
	sprint5WaitProcess(t, "the supervisor did not stop", func(table []sprint5Process) bool {
		for _, p := range table {
			if p.pid == supervisor {
				return p.state == 'T'
			}
		}
		return false
	})
	if unix.Kill(-child.PGID, unix.SIGKILL) != nil {
		t.Fatal("could not end the managed group")
	}
	sprint5WaitProcess(t, "the managed group still had a living member", func(table []sprint5Process) bool {
		for _, p := range table {
			if p.group == child.PGID && p.state != 'Z' {
				return false
			}
		}
		return true
	})

	w, _, inventory := f.reconnect(t, w)
	if f.journal(t, start.GetId()).GroupGone {
		t.Fatal("the end of the group was recorded, so the case did not reach the live-member probe")
	}
	requireSprint5Held(t, inventory.GetAgentStarts(), sprint5Held{start.GetId(), hello.GetRunId(), false})

	resume()
	gates["before-startup-teardown"].open()
	w.send(commandFrame(start))
	if _, result := w.until(start, "the failed start result"); result.GetOutcome() != commandFailed {
		t.Fatal("the failed startup did not fail its start")
	}
	stop()
}

func testSprint5PreparationPhase(t *testing.T) {
	f := newSprint5InventoryFixture(t, nil)
	f.seed(t)
	cancel, done := f.start(t)
	defer cancel()
	first, hello := f.open(t, false, 1, 0)
	first.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	requireSprint5Fresh(t, first.events(3, true, "the first stream did not send its fresh reports"), 1)
	arrived, release := f.holdPreparation(t, errors.New("fixture preparation ends"))
	later, earlier := sprint5StartCommand(81, 90, "/fixture/b"), sprint5StartCommand(80, 91, "/fixture/a")
	for _, cmd := range []*linkv1.Command{later, earlier} {
		first.send(commandFrame(cmd))
		receiveNow(t, arrived, "a start did not reach preparation")
	}
	first.leg.refuse <- peerError(connect.CodeUnavailable, "", "")
	second, announced := f.open(t, false, 1, sprint5AnyLast)
	last := announced.GetLastEventNumber()
	second.send(welcomeFrame(runWelcome(approvedApproval, 1, last)))
	run := hello.GetRunId()
	requireSprint5Held(t, requireSprint5FreshAfter(t, second.fresh(true, "the replacement did not send its fresh reports"), last+1),
		sprint5Held{earlier.GetId(), run, false}, sprint5Held{later.GetId(), run, false})
	release()
	// A result reaches the stream that last delivered its command.
	for _, cmd := range []*linkv1.Command{later, earlier} {
		second.send(commandFrame(cmd))
	}
	for _, result := range second.results(later, earlier) {
		if result.GetOutcome() != commandFailed {
			t.Fatal("a preparation that ended did not fail its start")
		}
	}
	cancel()
	f.stop(t, done, nil)
}

func startSprint5Native(t *testing.T, tools *sprint5Tools) (*sprint5InventoryFixture, *sprint5Wire, *linkv1.Hello, func()) {
	t.Helper()
	f := newSprint5InventoryFixture(t, tools)
	f.seed(t)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan runResult, 1)
	go func() {
		outcome, err := Run(ctx, f.opts)
		done <- runResult{outcome, err}
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		receiveWithin(t, done, 40*time.Second, "the runner did not return after it was stopped")
	})
	t.Cleanup(stop)
	w, hello := f.open(t, true, 1, 0)
	w.send(welcomeFrame(runWelcome(approvedApproval, 1, 0)))
	requireSprint5Fresh(t, w.events(3, true, "the first stream did not send its fresh reports"), 1)
	return f, w, hello, stop
}

func testSprint5GuardedPhase(t *testing.T, tools *sprint5Tools) {
	f, w, hello, stop := startSprint5Native(t, tools)
	dir := sprint5Checkout(t, f.opts.Folder.Paths().Dir, "guarded")
	start := sprint5StartCommand(82, 92, dir)
	tools.script(t, start.GetId(), `{"spawn_child":"child-identity"}`, `{"expect_method":"initialize"}`,
		`{"mark_file":"initialize-read"}`, `{"wait_file":"never-released"}`)
	w.send(commandFrame(start))
	child := sprint5LiveChild(t, dir)
	sprint5Marker(t, dir, "initialize-read")
	w, _, inventory := f.reconnect(t, w)
	requireSprint5Held(t, inventory.GetAgentStarts(), sprint5Held{start.GetId(), hello.GetRunId(), true})
	end := sprint5StopCommand(83, start)
	w.send(commandFrame(end))
	if _, result := w.until(end, "the stop result"); result.GetOutcome() != commandDone {
		t.Fatal("the stop of a guarded startup did not finish")
	}
	if sprint5Alive(child) {
		t.Fatal("the stop finished while the managed group still lived")
	}
	stop()
}

func testSprint5TeardownPhase(t *testing.T, tools *sprint5Tools) {
	f, w, hello, stop := startSprint5Native(t, tools)
	dir := sprint5Checkout(t, f.opts.Folder.Paths().Dir, "teardown")
	start := sprint5StartCommand(84, 93, dir)
	gates := f.gates(t, start.GetId(), "before-startup-teardown", "before-release-buffered", "after-release-buffered")
	// The adapter refuses the protocol and waits with its child in the managed group. The
	// guard ends the group as soon as the adapter exits, so a living adapter holds teardown.
	tools.script(t, start.GetId(), `{"spawn_child":"child-identity"}`, `{"expect_method":"initialize"}`,
		`{"write_frame":{"jsonrpc":"2.0","result":{"protocolVersion":99}},"reply_to_last_request":true}`,
		`{"wait_file":"never-released"}`)
	w.send(commandFrame(start))
	child := sprint5LiveChild(t, dir)
	gates["before-startup-teardown"].wait(t, "the failed startup did not reach teardown")
	if !sprint5Alive(child) {
		t.Fatal("the child did not live into startup teardown")
	}
	run := hello.GetRunId()
	w, _, inventory := f.reconnect(t, w)
	requireSprint5Held(t, inventory.GetAgentStarts(), sprint5Held{start.GetId(), run, true})

	gates["before-startup-teardown"].open()
	gates["before-release-buffered"].wait(t, "teardown did not reach the release append")
	if sprint5Alive(child) {
		t.Fatal("the release was prepared while the managed group still lived")
	}
	w, _, before := f.reconnect(t, w)
	requireSprint5Held(t, before.GetAgentStarts(), sprint5Held{start.GetId(), run, false})

	gates["before-release-buffered"].open()
	number := gates["after-release-buffered"].wait(t, "the release was not appended")
	if number == 0 || number <= before.GetNumber() {
		t.Fatal("the release did not take a positive number after the inventory that listed its claim")
	}
	w, announced, after := f.reconnect(t, w)
	requireSprint5Held(t, after.GetAgentStarts())
	if announced.GetLastEventNumber() < number || after.GetNumber() <= number {
		t.Fatal("the inventory without the claim was not numbered after the durable release")
	}
	gates["after-release-buffered"].open()
	w.send(commandFrame(start))
	if _, result := w.until(start, "the failed start result"); result.GetOutcome() != commandFailed {
		t.Fatal("the failed startup did not fail its start")
	}
	stop()
}
