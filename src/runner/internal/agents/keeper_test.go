package agents

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"google.golang.org/protobuf/proto"

	keeperv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/keeper/v1"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// keeperBuffer stands in for the runner's event buffer. It numbers every report and retires a
// start's hold with its release, as the link does.
type keeperBuffer struct {
	mu     sync.Mutex
	runner *Runner
	rows   []*linkv1.Event
}

func (b *keeperBuffer) emit(_ context.Context, event *linkv1.Event) (uint64, error) {
	appendRow := func() (uint64, error) {
		b.mu.Lock()
		defer b.mu.Unlock()
		row := proto.CloneOf(event)
		row.Number = uint64(len(b.rows) + 1)
		b.rows = append(b.rows, row)
		return row.Number, nil
	}
	if event.GetAgentEnded() != nil || event.GetAgentStartFailed() != nil {
		b.mu.Lock()
		r := b.runner
		b.mu.Unlock()
		return r.CommitRelease(event, appendRow)
	}
	return appendRow()
}

func (b *keeperBuffer) find(match func(*linkv1.Event) bool) *linkv1.Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, row := range b.rows {
		if match(row) {
			return row
		}
	}
	return nil
}

func (b *keeperBuffer) wait(t *testing.T, ctx context.Context, what string, match func(*linkv1.Event) bool) *linkv1.Event {
	t.Helper()
	var found *linkv1.Event
	if !guardFixtureWait(ctx, func() bool { found = b.find(match); return found != nil }) {
		t.Fatalf("the runner did not number %s", what)
	}
	return found
}

type keeperFixture struct {
	ctx    context.Context
	root   string
	dir    string
	build  acpFixtureBuild
	buffer *keeperBuffer
	launch adapterLaunch
	// runnerWait is the keepers' wait without any runner. Zero means the product's hour.
	runnerWait time.Duration
	// checkpoint is the runners' checkpoint callback, or nil.
	checkpoint func(context.Context, string, string, string, uint64) error
}

func newKeeperFixture(t *testing.T, script acpScript) *keeperFixture {
	t.Helper()
	build := buildACPFixture(t)
	root := claimTestRoot(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	t.Cleanup(cancel)
	f := &keeperFixture{ctx: ctx, root: root, build: build, buffer: &keeperBuffer{}}
	fixture := &runnerFixture{ctx: ctx, root: root}
	f.dir = fixture.repo(t, "checkout")
	f.launch = build.launch(t, root, "keeper-scenario.json", "fixture", script)
	// The keepers of the test end before its folders go. A keeper outlives its runner by design.
	t.Cleanup(func() {
		if EndAgentsMain(root) != 0 {
			t.Error("a keeper of the test did not end")
		}
	})
	return f
}

// open opens a runner's agent supervisor with keepers on the fixture's state folder, and recovers.
func (f *keeperFixture) open(t *testing.T, run string) (*Runner, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r, err := New(ctx, Options{
		StateDir: f.root, Env: []string{"HOME=" + f.root, "XDG_CONFIG_HOME=" + f.root, "PATH=/usr/bin:/bin"},
		Limit: 4, HelperExecutable: f.build.helper, RunID: run, Keepers: true, KeeperClientWait: f.runnerWait,
		Checkpoint: f.checkpoint,
		Filter:     outputFixtureOptions(&outputEventRecorder{}).Filter,
		Launch:     func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error) { return f.launch, nil },
		Emit:       f.buffer.emit,
	})
	if err != nil {
		cancel()
		t.Fatal("the runner's runner did not open")
	}
	// The runner's work ends before its folder goes. A test that blocks that work ends without it.
	t.Cleanup(func() {
		done, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = r.Shutdown(done)
	})
	f.buffer.mu.Lock()
	f.buffer.runner = r
	f.buffer.mu.Unlock()
	if err := r.Recover(f.ctx); err != nil {
		cancel()
		t.Fatalf("the runner's runner did not recover: %v", err)
	}
	return r, cancel
}

func (f *keeperFixture) record(t *testing.T, r *Runner) guardJournal {
	t.Helper()
	record, err := readGuardJournal(r.journalPath(runnerStart))
	if err != nil {
		t.Fatal("the start has no journal")
	}
	return record
}

func (f *keeperFixture) marker(t *testing.T, name string) {
	t.Helper()
	if !guardFixtureWait(f.ctx, func() bool {
		_, err := os.Stat(filepath.Join(f.dir, name))
		return err == nil
	}) {
		t.Fatalf("the scripted agent did not reach %s", name)
	}
}

func keeperAlive(record guardJournal) bool {
	identity, err := nativeGuardIdentity(record.KeeperPID)
	return err == nil && identity.StartTime == record.KeeperStartTime
}

func run(t *testing.T, ctx context.Context, r *Runner, cmd *linkv1.Command) linkv1.CommandOutcome {
	t.Helper()
	fixtureFolderTarget(t, cmd)
	execute, err := r.Admit(cmd, func() bool { return true })
	if err != nil || execute == nil {
		t.Fatal("the runner did not admit the command")
	}
	outcome, err := execute(ctx)
	if err != nil {
		t.Fatalf("the command ended with an error: %v", err)
	}
	return outcome
}

// A runner that ends leaves its agent running in the keeper. The next runner attaches it, numbers
// the rest of the turn with its own run, and its stop ends the agent once.
func TestKeeperKeepsAgentAcrossRunnerRestart(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("go").
		frame(runnerText("after the restart")).reply(acpFields{"stopReason": "end_turn"}).wait("stay")
	f := newKeeperFixture(t, script)

	first, cancelFirst := f.open(t, "runner-run-one")
	start := runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)
	if outcome := run(t, f.ctx, first, start); outcome != runnerDone {
		f.buffer.mu.Lock()
		for _, row := range f.buffer.rows {
			t.Logf("numbered: %v", row)
		}
		f.buffer.mu.Unlock()
		t.Fatalf("the start ended with %s", outcome)
	}
	started := f.buffer.wait(t, f.ctx, "the start", func(e *linkv1.Event) bool { return e.GetAgentStarted() != nil })
	if started.GetAgentStarted().GetRunId() != "runner-run-one" || started.GetAgentStarted().GetSessionId() != acpFixtureSession {
		t.Fatal("the start was not numbered with the runner's run and the session")
	}
	f.marker(t, "first-read")
	record := f.record(t, first)
	if record.Phase != guardKept || !keeperAlive(record) {
		t.Fatal("the start has no living keeper")
	}
	if len(record.KeeperSocket) >= 104 || strings.HasPrefix(record.KeeperSocket, f.root) {
		t.Fatal("the keeper's socket is not in a short folder outside the state folder")
	}

	// The runner ends. The agent stays in the middle of its turn.
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
	done()
	cancelFirst()
	if !keeperAlive(record) {
		t.Fatal("the keeper ended with the runner")
	}
	if f.buffer.find(func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil || e.GetAgentStartFailed() != nil }) != nil {
		t.Fatal("the runner's end ended the agent")
	}

	second, cancelSecond := f.open(t, "runner-run-two")
	defer cancelSecond()
	if err := os.WriteFile(filepath.Join(f.dir, "go"), nil, 0o600); err != nil {
		t.Fatal("could not release the scripted agent")
	}
	ended := f.buffer.wait(t, f.ctx, "the end of the turn", func(e *linkv1.Event) bool { return e.GetTurnEnded() != nil })
	if ended.GetTurnEnded().GetRunId() != "runner-run-two" ||
		ended.GetTurnEnded().GetOutcome() != linkv1.TurnOutcome_TURN_OUTCOME_FINISHED {
		t.Fatal("the turn did not end once with the new runner's run")
	}
	var text strings.Builder
	f.buffer.mu.Lock()
	for _, row := range f.buffer.rows {
		if output := row.GetThreadOutput(); output != nil {
			if output.GetRunId() != "runner-run-two" {
				t.Error("an output piece after the restart did not carry the new runner's run")
			}
			text.WriteString(output.GetText().GetText())
		}
	}
	turns := 0
	for _, row := range f.buffer.rows {
		if row.GetTurnEnded() != nil {
			turns++
		}
	}
	f.buffer.mu.Unlock()
	if !strings.Contains(text.String(), "after the restart") || turns != 1 {
		t.Fatal("the output of the turn did not arrive once")
	}
	var inventory []*linkv1.HeldAgentStart
	if second.WithInventory(func(starts *linkv1.AgentStarts) error { inventory = starts.GetStarts(); return nil }) != nil ||
		len(inventory) != 1 || !inventory[0].GetProcessAlive() || inventory[0].GetRunId() != "runner-run-two" {
		t.Fatal("the new runner did not hold the kept start as living")
	}

	stop := &linkv1.Command{Id: "stop-kept", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}
	if outcome := run(t, f.ctx, second, stop); outcome != runnerDone {
		t.Fatalf("the stop ended with %s", outcome)
	}
	end := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	if end.GetAgentEnded().GetReason() != reasonStopped || end.GetAgentEnded().GetRunId() != "runner-run-two" {
		t.Fatal("the stop did not end the agent with its reason and the new runner's run")
	}
	if !guardFixtureWait(f.ctx, func() bool { return !keeperAlive(record) }) {
		t.Fatal("the keeper did not end after its agent ended")
	}
	for _, folder := range []string{record.KeeperDir, filepath.Dir(record.KeeperSocket)} {
		if !guardFixtureWait(f.ctx, func() bool {
			_, err := os.Stat(folder)
			return errors.Is(err, os.ErrNotExist)
		}) {
			t.Fatal("a folder of the keeper stayed after the release")
		}
	}
	shutdown, done = context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := second.Shutdown(shutdown); err != nil {
		t.Fatalf("the second client did not end: %v", err)
	}
}

// The removal of the runner ends the agents that keepers hold, and the next runner then reports
// the end.
func TestKeeperEndAgentsEndsKeptAgent(t *testing.T) {
	// Serial. Ending the kept agent stops its process group across a runner restart.
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay")
	f := newKeeperFixture(t, script)
	first, cancelFirst := f.open(t, "runner-run-one")
	if outcome := run(t, f.ctx, first, runnerStartCommand(runnerAgent, runnerStart, f.dir, nil)); outcome != runnerDone {
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	record := f.record(t, first)
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	if err := first.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
	done()
	cancelFirst()
	if !keeperAlive(record) {
		t.Fatal("the keeper ended with the runner")
	}

	if EndAgentsMain(f.root) != 0 {
		t.Fatal("end-agents did not end the kept agent")
	}
	if keeperAlive(record) {
		t.Fatal("the keeper still runs after end-agents")
	}
	second, cancelSecond := f.open(t, "runner-run-two")
	defer cancelSecond()
	end := f.buffer.wait(t, f.ctx, "the end of the agent", func(e *linkv1.Event) bool { return e.GetAgentEnded() != nil })
	if end.GetAgentEnded().GetStartId() != runnerStart {
		t.Fatal("the next runner did not report the end of the kept agent")
	}
	shutdown, done = context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := second.Shutdown(shutdown); err != nil {
		t.Fatalf("the second client did not end: %v", err)
	}
}

// A keeper refuses a frame above 64 kibibytes on either side.
func TestKeeperFrameLimit(t *testing.T) {
	t.Parallel()
	var buffer bytes.Buffer
	small := &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_ReportsTaken{ReportsTaken: &keeperv1.ReportsTaken{ThroughSequence: 7}}}
	if writeKeeperFrame(&buffer, small) != nil {
		t.Fatal("a small frame was refused")
	}
	read, err := readKeeperFrame(&buffer)
	if err != nil || read.GetReportsTaken().GetThroughSequence() != 7 {
		t.Fatal("a small frame did not arrive whole")
	}
	large := &keeperv1.KeeperFrame{Frame: &keeperv1.KeeperFrame_FilterSecrets{FilterSecrets: &keeperv1.FilterSecrets{
		Secrets: [][]byte{bytes.Repeat([]byte("x"), keeperFrameLimit)},
	}}}
	if writeKeeperFrame(&buffer, large) == nil {
		t.Fatal("a frame above the limit was written")
	}
	buffer.Reset()
	buffer.Write([]byte{0, 1, 0, 1})
	if _, err := readKeeperFrame(&buffer); !errors.Is(err, errKeeperFrame) {
		t.Fatal("a length above the limit was read")
	}
}

// A keeper's report becomes an event of the link with the run of the runner that numbers it.
func TestKeeperReportTakesRunnerRun(t *testing.T) {
	t.Parallel()
	event := &linkv1.Event{Report: &linkv1.Event_TurnEnded{TurnEnded: &linkv1.TurnEnded{
		AgentId: "agent", StartId: "start", RunId: "keeper-run", Turn: 3,
	}}}
	report := keeperReport(9, event)
	if report.GetSequence() != 9 || report.GetTurnEnded().GetTurn() != 3 {
		t.Fatal("the report did not keep its sequence and body")
	}
	back := keeperEvent(report, "runner-run")
	if back.GetTurnEnded().GetRunId() != "runner-run" || back.GetTurnEnded().GetTurn() != 3 ||
		report.GetTurnEnded().GetRunId() != "keeper-run" {
		t.Fatal("the event did not take the runner's run alone")
	}
	if keeperReport(1, &linkv1.Event{Report: &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{}}}) != nil {
		t.Fatal("the end of an agent became a report")
	}
}

// The keeper's filter masks a secret that arrives in two pieces.
func TestKeeperFilterMasksAcrossPieces(t *testing.T) {
	t.Parallel()
	var filter keeperFilter
	filter.add([][]byte{[]byte("sk-secret-value")})
	stream := filter.outputFilter().NewText()
	text := stream.Push([]byte("token sk-sec")) + stream.Push([]byte("ret-value end")) + stream.Flush()
	if strings.Contains(text, "secret") || text != "token "+keeperRedacted+" end" {
		t.Fatalf("the filter gave %q", text)
	}
}

// A keeper started by a runner on a checkout with a commit leads a session of its own.
func TestKeeperLeadsOwnSession(t *testing.T) {
	t.Parallel()
	script := acpAutoScript().turn(runnerGoal).mark("first-read").wait("stay")
	f := newKeeperFixture(t, script)
	fixture := &runnerFixture{ctx: f.ctx, root: f.root}
	fixture.git(t, f.dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"commit", "--quiet", "--allow-empty", "-m", "Fixture commit.")
	first := fixture.git(t, f.dir, "rev-list", "--max-parents=0", "HEAD")
	r, cancel := f.open(t, "runner-run-one")
	defer cancel()
	if outcome := run(t, f.ctx, r, runnerStartCommand(runnerAgent, runnerStart, f.dir, &first)); outcome != runnerDone {
		f.buffer.mu.Lock()
		for _, row := range f.buffer.rows {
			t.Logf("numbered: %v", row)
		}
		f.buffer.mu.Unlock()
		t.Fatalf("the start ended with %s", outcome)
	}
	f.marker(t, "first-read")
	record := f.record(t, r)
	session, err := unix.Getsid(record.KeeperPID)
	own, ownErr := unix.Getsid(0)
	if err != nil || ownErr != nil || session != record.KeeperPID || session == own {
		t.Fatal("the keeper does not lead a session of its own")
	}
	stop := &linkv1.Command{Id: "stop", Action: &linkv1.Command_StopAgent{
		StopAgent: &linkv1.StopAgent{AgentId: runnerAgent, StartId: runnerStart},
	}}
	if outcome := run(t, f.ctx, r, stop); outcome != runnerDone {
		t.Fatalf("the stop ended with %s", outcome)
	}
	shutdown, done := context.WithTimeout(f.ctx, 10*time.Second)
	defer done()
	if err := r.Shutdown(shutdown); err != nil {
		t.Fatalf("the runner did not end: %v", err)
	}
}
