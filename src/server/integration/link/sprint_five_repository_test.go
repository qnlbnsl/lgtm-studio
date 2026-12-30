package linktest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// Stack item 7 proves repository creation and harness choices across the real pair.
// The fixture in this file is shared with sprint_five_choices_test.go.

const (
	itemSevenRootRecheck   = "before-repository-root-recheck"
	itemSevenCreated       = "after-repository-created"
	itemSevenGuardSpawn    = "before-guard-spawn"
	itemSevenDefaultModel  = "standard"
	itemSevenAdapter       = "fixture-1.0"
	itemSevenSessionID     = "item-seven-session"
	itemSevenDescribeID    = "item-seven-describe"
	itemSevenOutcomeLost   = "The outcome of the folder request is unknown."
	itemSevenNoAnswer      = "The machine did not answer the folder request."
	itemSevenNameInvalid   = "The repository name is invalid."
	itemSevenNameExists    = "That repository name already exists on the machine."
	itemSevenPathUnusable  = "The folder path cannot be used."
	itemSevenFolderHeld    = "A lead already holds this folder."
	itemSevenHasAgent      = "The repository already has an agent."
	itemSevenAgentLimit    = "The machine has reached its agent limit."
	itemSevenChoiceMissing = "The selected agent choice is not available on this machine."
)

// itemSevenRunner mirrors the fields of runnertest.RunnerFixture that Runner item 9 adds.
type itemSevenRunner struct {
	HelperExecutable string
	AdapterPath      string
	AdapterSHA256    [32]byte
	ScriptDirectory  string
	SignInPath       string
	BufferBytes      int
	Checkpoint       func(context.Context, string, string, string, uint64) error
}

// itemSevenTools builds the real runner as the helper and the scripted agent as the adapter.
func itemSevenTools(t *testing.T, scripts string, checkpoint func(context.Context, string, string, string, uint64) error) itemSevenRunner {
	t.Helper()
	dir := t.TempDir()
	runner := itemSevenRunner{
		HelperExecutable: filepath.Join(dir, "lgtm-runner"),
		AdapterPath:      buildItemSevenAgent(t, dir),
		ScriptDirectory:  scripts,
		SignInPath:       filepath.Join(dir, "sign-in.json"),
		// The largest fixture event is a description report of about 33 kilobytes.
		BufferBytes: 256 << 10,
		Checkpoint:  checkpoint,
	}
	pairedRunner.install(t, runner.HelperExecutable)
	agent, err := os.ReadFile(runner.AdapterPath)
	if err != nil {
		t.Fatal("Could not read the scripted agent for its digest.")
	}
	runner.AdapterSHA256 = sha256.Sum256(agent)
	// The sign-in file holds synthetic data only.
	if os.WriteFile(runner.SignInPath, []byte("{\"fixture\":\"signed-in\"}\n"), 0o600) != nil {
		t.Fatal("Could not write the synthetic sign-in file.")
	}
	return runner
}

// Cache only the compiled bytes. Each fixture still owns a private executable,
// so changing its permissions or deleting its folder cannot affect another case.
type pairedProgram struct {
	pkg     string
	timeout time.Duration
	once    sync.Once
	data    []byte
	err     error
}

var (
	pairedRunner  = pairedProgram{pkg: "../../../runner/cmd/lgtm-runner", timeout: 3 * time.Minute}
	scriptedAgent = pairedProgram{pkg: "../../../runner/runnertest/testdata/scripted-agent", timeout: 2 * time.Minute}
	standIn       = pairedProgram{pkg: "./testdata/stand-in", timeout: 2 * time.Minute}
)

func (p *pairedProgram) install(t *testing.T, path string) {
	t.Helper()
	p.once.Do(func() {
		ctx, cancel := fixtureContext(t, p.timeout)
		defer cancel()
		output := filepath.Join(t.TempDir(), "program")
		build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", output, p.pkg)
		build.Env = append(os.Environ(), "GOPROXY=off")
		if log, err := build.CombinedOutput(); err != nil {
			p.err = fmt.Errorf("building %s: %w: %s", p.pkg, err, log)
			return
		}
		p.data, p.err = os.ReadFile(output)
	})
	if p.err != nil {
		t.Fatal(p.err)
	}
	if err := os.WriteFile(path, p.data, 0o700); err != nil {
		t.Fatal(err)
	}
}

func buildItemSevenAgent(t *testing.T, dir string) string {
	t.Helper()
	agent := filepath.Join(dir, "scripted-agent")
	scriptedAgent.install(t, agent)
	return agent
}

// The wire observer sits between the relay and the server. It sees every frame that the
// server receives and every command and acknowledgement that the server sends.

type itemSevenCommand struct {
	id       string
	attempt  uint32
	make     *linkv1.MakeRepository
	describe *linkv1.DescribeHarness
	start    *linkv1.StartAgent
}

type itemSevenReport struct {
	number    uint64
	facts     *linkv1.Facts
	made      *linkv1.RepositoryMade
	described *linkv1.HarnessDescribed
	// The encoded sizes of the nested description, the report, the Event and the Open frame.
	sizes [4]int
}

type itemSevenWire struct {
	mu       sync.Mutex
	commands []itemSevenCommand
	reports  []itemSevenReport
	acks     []uint64
	rewrite  func(*linkv1.Event) *linkv1.Event
	onStart  func(string, *linkv1.StartAgent)
}

func (w *itemSevenWire) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return next }

func (w *itemSevenWire) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}

func (w *itemSevenWire) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return &itemSevenConn{StreamingClientConn: next(ctx, spec), wire: w}
	}
}

type itemSevenConn struct {
	connect.StreamingClientConn
	wire *itemSevenWire
}

func (c *itemSevenConn) Send(msg any) error {
	if frame, ok := msg.(*linkv1.OpenRequest); ok {
		msg = c.wire.request(frame)
	}
	return c.StreamingClientConn.Send(msg)
}

func (c *itemSevenConn) Receive(msg any) error {
	err := c.StreamingClientConn.Receive(msg)
	if frame, ok := msg.(*linkv1.OpenResponse); ok && err == nil {
		c.wire.reply(frame)
	}
	return err
}

func (w *itemSevenWire) client(t *testing.T, url string) linkv1connect.LinkServiceClient {
	t.Helper()
	protocols := new(http.Protocols)
	protocols.SetUnencryptedHTTP2(true)
	transport := &http.Transport{Protocols: protocols}
	t.Cleanup(transport.CloseIdleConnections)
	return linkv1connect.NewLinkServiceClient(&http.Client{Transport: transport}, url, connect.WithInterceptors(w))
}

func (w *itemSevenWire) setRewrite(rewrite func(*linkv1.Event) *linkv1.Event) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.rewrite = rewrite
}

// request records a report and may replace it. A replacement never changes the relay's frame.
func (w *itemSevenWire) request(frame *linkv1.OpenRequest) *linkv1.OpenRequest {
	event := frame.GetEvent()
	if event == nil {
		return frame
	}
	w.mu.Lock()
	rewrite := w.rewrite
	w.mu.Unlock()
	if rewrite != nil {
		if replaced := rewrite(proto.Clone(event).(*linkv1.Event)); replaced != nil {
			event = replaced
			frame = &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: replaced}}
		}
	}
	report := itemSevenReport{number: event.GetNumber()}
	switch payload := event.GetReport().(type) {
	case *linkv1.Event_Facts:
		report.facts = proto.Clone(payload.Facts).(*linkv1.Facts)
	case *linkv1.Event_RepositoryMade:
		report.made = proto.Clone(payload.RepositoryMade).(*linkv1.RepositoryMade)
	case *linkv1.Event_HarnessDescribed:
		report.described = proto.Clone(payload.HarnessDescribed).(*linkv1.HarnessDescribed)
		report.sizes = [4]int{proto.Size(payload.HarnessDescribed.GetDescription()),
			proto.Size(payload.HarnessDescribed), proto.Size(event), proto.Size(frame)}
	default:
		return frame
	}
	w.mu.Lock()
	w.reports = append(w.reports, report)
	w.mu.Unlock()
	return frame
}

func (w *itemSevenWire) reply(frame *linkv1.OpenResponse) {
	if ack := frame.GetEventAck(); ack != nil {
		w.mu.Lock()
		w.acks = append(w.acks, ack.GetThrough())
		w.mu.Unlock()
		return
	}
	command := frame.GetCommand()
	if command == nil {
		return
	}
	entry := itemSevenCommand{id: command.GetId(), attempt: command.GetAttempt()}
	switch action := command.GetAction().(type) {
	case *linkv1.Command_MakeRepository:
		entry.make = proto.Clone(action.MakeRepository).(*linkv1.MakeRepository)
	case *linkv1.Command_DescribeHarness:
		entry.describe = proto.Clone(action.DescribeHarness).(*linkv1.DescribeHarness)
	case *linkv1.Command_StartAgent:
		entry.start = proto.Clone(action.StartAgent).(*linkv1.StartAgent)
	default:
		return
	}
	w.mu.Lock()
	onStart := w.onStart
	w.commands = append(w.commands, entry)
	w.mu.Unlock()
	// The start script exists before the runner receives its start.
	if entry.start != nil && onStart != nil {
		onStart(entry.id, entry.start)
	}
}

func (w *itemSevenWire) observe() ([]itemSevenCommand, []itemSevenReport, []uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.commands), slices.Clone(w.reports), slices.Clone(w.acks)
}

func (w *itemSevenWire) findCommand(match func(itemSevenCommand) bool) (itemSevenCommand, bool) {
	commands, _, _ := w.observe()
	for _, command := range commands {
		if match(command) {
			return command, true
		}
	}
	return itemSevenCommand{}, false
}

func (w *itemSevenWire) waitCommand(t *testing.T, what string, match func(itemSevenCommand) bool) itemSevenCommand {
	t.Helper()
	var found itemSevenCommand
	waitFor(t, 20*time.Second, what, func() bool {
		var ok bool
		found, ok = w.findCommand(match)
		return ok
	})
	return found
}

func (w *itemSevenWire) countCommands(match func(itemSevenCommand) bool) int {
	commands, _, _ := w.observe()
	n := 0
	for _, command := range commands {
		if match(command) {
			n++
		}
	}
	return n
}

func (w *itemSevenWire) findReport(match func(itemSevenReport) bool) (itemSevenReport, bool) {
	_, reports, _ := w.observe()
	for _, report := range reports {
		if match(report) {
			return report, true
		}
	}
	return itemSevenReport{}, false
}

func (w *itemSevenWire) waitReport(t *testing.T, what string, match func(itemSevenReport) bool) itemSevenReport {
	t.Helper()
	var found itemSevenReport
	waitFor(t, 20*time.Second, what, func() bool {
		var ok bool
		found, ok = w.findReport(match)
		return ok
	})
	return found
}

// waitAck waits until the server acknowledges the report. The mark is cumulative.
func (w *itemSevenWire) waitAck(t *testing.T, number uint64) {
	t.Helper()
	waitFor(t, 20*time.Second, fmt.Sprintf("the acknowledgement through report %d", number), func() bool {
		_, _, acks := w.observe()
		return slices.ContainsFunc(acks, func(through uint64) bool { return through >= number })
	})
}

func itemSevenMakes(name string) func(itemSevenCommand) bool {
	return func(command itemSevenCommand) bool { return command.make.GetName() == name }
}

func itemSevenMadeFor(command itemSevenCommand) func(itemSevenReport) bool {
	return func(report itemSevenReport) bool {
		return report.made.GetCommandId() == command.id && report.made.GetOperationId() == command.make.GetOperationId()
	}
}

func itemSevenStartOf(agentID string) func(itemSevenCommand) bool {
	return func(command itemSevenCommand) bool { return command.start.GetAgentId() == agentID }
}

// The checkpoint gate holds one Runner checkpoint for one exact command or start.

type itemSevenCall struct {
	checkpoint, agent, id string
	number                uint64
}

type itemSevenHold struct {
	checkpoint string
	match      func(itemSevenCall) bool
	arrived    chan itemSevenCall
	release    chan struct{}
	once       sync.Once
}

type itemSevenCheckpoints struct {
	mu    sync.Mutex
	calls []itemSevenCall
	holds []*itemSevenHold
}

func (g *itemSevenCheckpoints) callback(ctx context.Context, checkpoint, agent, id string, number uint64) error {
	call := itemSevenCall{checkpoint, agent, id, number}
	g.mu.Lock()
	g.calls = append(g.calls, call)
	var hold *itemSevenHold
	for i, candidate := range g.holds {
		if candidate.checkpoint == checkpoint && (candidate.match == nil || candidate.match(call)) {
			hold = candidate
			g.holds = slices.Delete(g.holds, i, i+1)
			break
		}
	}
	g.mu.Unlock()
	if hold == nil {
		return nil
	}
	hold.arrived <- call
	select {
	case <-hold.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (g *itemSevenCheckpoints) hold(t *testing.T, checkpoint string, match func(itemSevenCall) bool) *itemSevenHold {
	t.Helper()
	hold := &itemSevenHold{checkpoint: checkpoint, match: match, arrived: make(chan itemSevenCall, 1), release: make(chan struct{})}
	g.mu.Lock()
	g.holds = append(g.holds, hold)
	g.mu.Unlock()
	t.Cleanup(hold.open)
	return hold
}

func (g *itemSevenCheckpoints) observed(checkpoint string) []itemSevenCall {
	g.mu.Lock()
	defer g.mu.Unlock()
	var calls []itemSevenCall
	for _, call := range g.calls {
		if call.checkpoint == checkpoint {
			calls = append(calls, call)
		}
	}
	return calls
}

func (h *itemSevenHold) wait(t *testing.T) itemSevenCall {
	t.Helper()
	return receive(t, h.arrived, "the runner to reach checkpoint "+h.checkpoint)
}

func (h *itemSevenHold) open() { h.once.Do(func() { close(h.release) }) }

// The watch collector keeps the latest record of each identifier and reopens an ended watch.

type itemSevenWatch[T proto.Message] struct {
	mu    sync.Mutex
	items map[string]T
}

func startItemSevenWatch[R any, T proto.Message](
	t *testing.T,
	open func(context.Context) (*connect.ServerStreamForClient[R], error),
	split func(*R) (all []T, saved T, removed string, snapshot bool),
	id func(T) string,
) *itemSevenWatch[T] {
	t.Helper()
	w := &itemSevenWatch[T]{items: make(map[string]T)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			if stream, err := open(ctx); err == nil {
				for stream.Receive() {
					all, saved, removed, snapshot := split(stream.Msg())
					w.mu.Lock()
					switch {
					case snapshot:
						w.items = make(map[string]T)
						for _, item := range all {
							w.items[id(item)] = item
						}
					case removed != "":
						delete(w.items, removed)
					case id(saved) != "":
						w.items[id(saved)] = saved
					}
					w.mu.Unlock()
				}
				_ = stream.Close()
			}
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return w
}

func (w *itemSevenWatch[T]) all() []T {
	w.mu.Lock()
	defer w.mu.Unlock()
	items := make([]T, 0, len(w.items))
	for _, item := range w.items {
		items = append(items, item)
	}
	return items
}

func (w *itemSevenWatch[T]) waitItem(t *testing.T, what string, match func(T) bool) T {
	t.Helper()
	var found T
	waitFor(t, 30*time.Second, what, func() bool {
		for _, item := range w.all() {
			if match(item) {
				found = item
				return true
			}
		}
		return false
	})
	return found
}

// The paired fixture of item 7.

type itemSevenOptions struct {
	limit   uint32
	session itemSevenSession
	// server changes the options of the server before it starts, for example to shorten its limits.
	server func(*servertest.Options)
}

// itemSevenShortFolderWait is the short folder wait (production 25 seconds) of the cases whose call outlives it.
// A folder call that the real runner answers still completes well inside it.
const itemSevenShortFolderWait = 6 * time.Second

// itemSevenShortSweep is the short interval of the agent sweep (production thirty seconds).
const itemSevenShortSweep = time.Second

func itemSevenShortWait(o *servertest.Options) { o.Limits.FolderWait = itemSevenShortFolderWait }

type itemSevenFixture struct {
	*projectFixture
	agents       lgtmv1connect.AgentServiceClient
	wire         *itemSevenWire
	gate         *itemSevenCheckpoints
	root         string
	appliedRoot  string
	outside      string
	scripts      string
	markers      string
	run          *runningRunner
	leg          *relayLeg
	session      itemSevenSession
	scriptFailed atomic.Bool

	repositories *itemSevenWatch[*webv1.Repository]
	projectsSeen *itemSevenWatch[*webv1.Project]
	agentsSeen   *itemSevenWatch[*webv1.Agent]
	choices      *itemSevenWatch[*webv1.HarnessChoice]
	machines     *itemSevenWatch[*webv1.Runner]
}

func newItemSevenFixture(t *testing.T, options itemSevenOptions) *itemSevenFixture {
	t.Helper()
	if options.limit == 0 {
		options.limit = 4
	}
	if options.session.version == "" {
		options.session = lifecycleSession()
	}
	f := &itemSevenFixture{projectFixture: new(projectFixture), wire: new(itemSevenWire),
		gate: new(itemSevenCheckpoints), session: options.session}
	serverOptions := servertest.Options{Password: fixturePassword}
	if options.server != nil {
		options.server(&serverOptions)
	}
	f.server = startPairedServer(t, serverOptions)
	f.page = f.server.Clients(t)
	f.projects = projectService(f.server)
	f.agents = lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.relay = startRelayWithControls(t, f.wire.client(t, f.server.URL), relayControls{})
	f.opts = newClient(t, new(diagnostics))
	f.probe = installVersionProbe(t, &f.opts)

	home := f.opts.Getenv("HOME")
	f.root = filepath.Join(home, "repositories")
	f.outside = filepath.Join(home, "outside")
	f.scripts = filepath.Join(home, "scripts")
	f.markers = filepath.Join(home, "markers")
	for _, dir := range []string{f.root, f.outside, f.scripts, f.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a private fixture folder.")
		}
	}
	if os.WriteFile(filepath.Join(f.outside, "sentinel"), []byte("outside\n"), 0o600) != nil {
		t.Fatal("Could not write the outside sentinel.")
	}
	if serverOptions.Local {
		f.id = joinWithToken(t, f.opts, f.relay.address, relayToken(t, f.server.LocalJoinToken(t), f.relay.address))
	} else {
		f.id = join(t, f.page, f.opts, f.relay.address)
		f.db = openObserver(t, f.server)
	}
	writeItemSevenSettings(t, f.opts.StateDir, f.root, options.limit)
	f.writeDescribe(t, itemSevenDescribeScenario(options.session, f.marker("describe", "never")))
	f.wire.mu.Lock()
	f.wire.onStart = f.writeStartScript
	f.wire.mu.Unlock()
	attachSprintFiveRunner(&f.opts, itemSevenTools(t, f.scripts, f.gate.callback))
	f.startWatches(t)

	approve(t, f.page, f.id, "Item seven fixture")
	f.run = startRunner(t, f.opts)
	f.leg = receive(t, f.relay.legs, "the approved fixture stream")
	waitForInventory(t, &f.commandFixture, "1.0.0")
	facts := f.wire.waitReport(t, "approved Facts with the repository root", func(report itemSevenReport) bool {
		return report.facts.RepositoryRoot != nil
	})
	f.wire.waitAck(t, facts.number)
	if !serverOptions.Local {
		setupProjectAccounts(t, f.server, f.id, false)
	}
	f.appliedRoot = facts.facts.GetRepositoryRoot()
	if f.appliedRoot != f.root {
		t.Fatal("The applied Facts did not report the canonical configured repository root.")
	}
	return f
}

func writeItemSevenSettings(t *testing.T, stateDir, root string, limit uint32) {
	t.Helper()
	body, err := json.Marshal(map[string]any{"version": 1, "repositories_folder": root, "agent_limit": limit})
	if err != nil || os.WriteFile(filepath.Join(stateDir, "settings.json"), body, 0o600) != nil {
		t.Fatal("Could not write the runner settings of the fixture.")
	}
}

func (f *itemSevenFixture) startWatches(t *testing.T) {
	t.Helper()
	f.repositories = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRepositoriesResponse], error) {
			return f.projects.WatchRepositories(ctx, connect.NewRequest(&webv1.WatchRepositoriesRequest{}))
		},
		func(r *webv1.WatchRepositoriesResponse) ([]*webv1.Repository, *webv1.Repository, string, bool) {
			return r.GetAll().GetRepositories(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Repository).GetId)
	f.projectsSeen = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
			return f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
		},
		func(r *webv1.WatchProjectsResponse) ([]*webv1.Project, *webv1.Project, string, bool) {
			return r.GetAll().GetProjects(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Project).GetId)
	f.agentsSeen = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchAgentsResponse], error) {
			return f.agents.WatchAgents(ctx, connect.NewRequest(&webv1.WatchAgentsRequest{}))
		},
		func(r *webv1.WatchAgentsResponse) ([]*webv1.Agent, *webv1.Agent, string, bool) {
			return r.GetAll().GetAgents(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Agent).GetId)
	f.choices = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchHarnessChoicesResponse], error) {
			return f.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		},
		func(r *webv1.WatchHarnessChoicesResponse) ([]*webv1.HarnessChoice, *webv1.HarnessChoice, string, bool) {
			return r.GetAll().GetChoices(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.HarnessChoice).GetId)
	f.machines = startItemSevenWatch(t,
		func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRunnersResponse], error) {
			return f.page.WatchRunners(ctx, connect.NewRequest(&webv1.WatchRunnersRequest{}))
		},
		func(r *webv1.WatchRunnersResponse) ([]*webv1.Runner, *webv1.Runner, string, bool) {
			return r.GetAll().GetRunners(), r.GetSaved(), r.GetRemovedId(), r.GetAll() != nil
		},
		(*webv1.Runner).GetId)
}

func (f *itemSevenFixture) writeDescribe(t *testing.T, scenario []byte) {
	t.Helper()
	path := filepath.Join(f.scripts, "describe.json")
	if os.WriteFile(path+".next", scenario, 0o600) != nil || os.Rename(path+".next", path) != nil {
		t.Fatal("Could not write the description scenario.")
	}
}

// writeStartScript runs on the relay's reader. A failure is checked by the scenario.
func (f *itemSevenFixture) writeStartScript(id string, start *linkv1.StartAgent) {
	scenario := sprintFiveStartScript(itemSevenStartScenario(start, f.session, f.marker(id, "goal-read"), f.marker(id, "release"), f.marker(id, "never")), start, f.opts)
	path := filepath.Join(f.scripts, id+".json")
	if os.WriteFile(path+".next", scenario, 0o600) != nil || os.Rename(path+".next", path) != nil {
		f.scriptFailed.Store(true)
	}
}

func (f *itemSevenFixture) marker(id, name string) string {
	return filepath.Join(f.markers, id+"-"+name)
}

func (f *itemSevenFixture) waitMarker(t *testing.T, id, name string) {
	t.Helper()
	if f.scriptFailed.Load() {
		t.Fatal("The fixture could not write a start script.")
	}
	waitFor(t, 30*time.Second, "the scripted agent to reach "+name, func() bool {
		_, err := os.Stat(f.marker(id, name))
		return err == nil
	})
}

func (f *itemSevenFixture) createRepository(ctx context.Context, key, name string) (*webv1.CreateRepositoryResponse, error) {
	req := connect.NewRequest(&webv1.CreateRepositoryRequest{RunnerId: f.id, Name: name})
	req.Header().Set("Lgtm-Request-Key", key)
	res, err := f.projects.CreateRepository(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (f *itemSevenFixture) createProject(ctx context.Context, service lgtmv1connect.ProjectServiceClient, key string, msg *webv1.CreateProjectRequest) (*webv1.CreateProjectResponse, error) {
	msg.RunnerId = f.id
	if msg.Harness == "" {
		msg.Harness = "claude"
	}
	req := connect.NewRequest(msg)
	req.Header().Set("Lgtm-Request-Key", key)
	res, err := service.CreateProject(ctx, req)
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

// startLead creates a project and waits until the scripted lead has read its goal in the checkout.
func (f *itemSevenFixture) startLead(t *testing.T, msg *webv1.CreateProjectRequest) (*webv1.CreateProjectResponse, itemSevenCommand) {
	t.Helper()
	reply, err := f.createProject(t.Context(), f.projects, newPairedID(), msg)
	if err != nil {
		t.Fatalf("CreateProject refused a lead that should start (%s).", connect.CodeOf(err))
	}
	start := f.wire.waitCommand(t, "the StartAgent command of the new lead", itemSevenStartOf(reply.GetLeadAgentId()))
	f.waitMarker(t, start.id, "goal-read")
	return reply, start
}

func (f *itemSevenFixture) stopLead(t *testing.T, agentID string) {
	t.Helper()
	req := connect.NewRequest(&webv1.StopAgentRequest{AgentId: agentID})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := f.agents.StopAgent(t.Context(), req); err != nil {
		t.Fatalf("StopAgent refused the live lead (%s).", connect.CodeOf(err))
	}
	f.agentsSeen.waitItem(t, "the lead to stop and release its checkout", func(agent *webv1.Agent) bool {
		return agent.GetId() == agentID && agent.GetState() == webv1.AgentState_AGENT_STATE_STOPPED && !agent.GetHoldsFolder()
	})
}

func (f *itemSevenFixture) addCheckout(t *testing.T, path string) *webv1.AddRepositoryResponse {
	t.Helper()
	return requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), path), f.id, path)
}

type itemSevenResult[T any] struct {
	reply T
	err   error
}

func beginItemSeven[T any](t *testing.T, call func(context.Context) (T, error)) <-chan itemSevenResult[T] {
	t.Helper()
	results := make(chan itemSevenResult[T], 1)
	ctx, cancel := fixtureContext(t, 40*time.Second)
	t.Cleanup(cancel)
	go func() {
		defer cancel()
		reply, err := call(ctx)
		results <- itemSevenResult[T]{reply, err}
	}()
	return results
}

func finishItemSeven[T any](t *testing.T, results <-chan itemSevenResult[T]) itemSevenResult[T] {
	t.Helper()
	select {
	case got := <-results:
		return got
	case <-time.After(fixtureWait(t, 45*time.Second)):
		t.Fatal("The protected call did not return within its fixture deadline.")
	}
	return itemSevenResult[T]{}
}

func requireItemSevenRefusal(t *testing.T, err error, code connect.Code, message, what string) {
	t.Helper()
	var refusal *connect.Error
	if !errors.As(err, &refusal) || refusal.Code() != code || refusal.Message() != message {
		t.Fatalf("%s returned %s, want %s with its fixed sentence.", what, connect.CodeOf(err), code)
	}
}

func itemSevenCommandOutcome(t *testing.T, db *pgx.Conn, id string) string {
	t.Helper()
	return scalar[string](t, db, "SELECT coalesce((SELECT outcome FROM link_commands WHERE id=$1), '')", id)
}

func itemSevenCount(t *testing.T, db *pgx.Conn, statement string, args ...any) int {
	t.Helper()
	return scalar[int](t, db, statement, args...)
}

// Repository facts on disk.

func itemSevenGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = fixtureGitEnv()
	output, err := cmd.Output()
	return strings.TrimSpace(string(output)), err
}

// checkItemSevenUnbornMain reports whether path is a clean repository on an unborn main
// branch without an origin.
func checkItemSevenUnbornMain(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return errors.New("the checkout is not a directory")
	}
	if top, err := itemSevenGit(path, "rev-parse", "--show-toplevel"); err != nil || top != path {
		return errors.New("the checkout is not the top of its own repository")
	}
	if head, err := itemSevenGit(path, "symbolic-ref", "HEAD"); err != nil || head != "refs/heads/main" {
		return errors.New("the checkout is not on main")
	}
	if _, err := itemSevenGit(path, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
		return errors.New("the checkout has a first commit")
	}
	if status, err := itemSevenGit(path, "status", "--porcelain", "--untracked-files=all"); err != nil || status != "" {
		return errors.New("the checkout is not clean")
	}
	if remotes, err := itemSevenGit(path, "remote"); err != nil || remotes != "" {
		return errors.New("the checkout has a remote")
	}
	return nil
}

func itemSevenCommit(t *testing.T, path string) string {
	t.Helper()
	if _, err := itemSevenGit(path, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "First"); err != nil {
		t.Fatal("Could not make the first commit in the held checkout.")
	}
	hash, err := itemSevenGit(path, "rev-parse", "HEAD")
	if err != nil || len(hash) != 40 {
		t.Fatal("Could not read the first commit of the held checkout.")
	}
	return hash
}

func itemSevenFirstCommit(t *testing.T, path string) string {
	t.Helper()
	hash, err := itemSevenGit(path, "rev-list", "--max-parents=0", "HEAD")
	if err != nil || len(hash) != 40 {
		t.Fatal("Could not read the first commit of the checkout.")
	}
	return hash
}

func itemSevenClone(t *testing.T, source string) string {
	t.Helper()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	clone := filepath.Join(parent, "clone")
	if _, err := itemSevenGit(parent, "clone", "--quiet", source, clone); err != nil {
		t.Fatal("Could not clone the disposable checkout.")
	}
	return clone
}

// itemSevenSentinels describes each entry under the given folders by name, type, link
// target and content, so any change to them is visible.
func itemSevenSentinels(t *testing.T, dirs ...string) []string {
	t.Helper()
	var entries []string
	for _, dir := range dirs {
		err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			entry := fmt.Sprintf("%s %s", path, info.Mode().Type())
			switch {
			case info.Mode()&os.ModeSymlink != 0:
				target, err := os.Readlink(path)
				if err != nil {
					return err
				}
				entry += " -> " + target
			case info.Mode().IsRegular():
				body, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				entry += " " + string(body)
			}
			entries = append(entries, entry)
			return nil
		})
		if err != nil {
			t.Fatal("Could not describe the sentinel folders.")
		}
	}
	sort.Strings(entries)
	return entries
}

// ACP session configuration used by the start and description scenarios.

type itemSevenOption struct{ id, name string }

type itemSevenSession struct {
	version string
	modes   []itemSevenOption
	efforts []itemSevenOption
	// models[0] is the default model, with efforts above. Other models can
	// advertise their own efforts when the probe selects them.
	models       []itemSevenOption
	otherEfforts map[string][]itemSevenOption
}

func itemSevenSmallSession() itemSevenSession {
	return itemSevenSession{
		version: itemSevenAdapter,
		modes:   []itemSevenOption{{"auto", "Auto"}, {"plan", "Plan"}},
		efforts: []itemSevenOption{{"low", "Low"}, {"high", "High"}},
		models:  []itemSevenOption{{itemSevenDefaultModel, "Standard"}, {"fixture-model", "Fixture model"}},
	}
}

func itemSevenConfigOption(id, name, category, current string, options []itemSevenOption) map[string]any {
	values := make([]map[string]string, 0, len(options))
	for _, option := range options {
		values = append(values, map[string]string{"value": option.id, "name": option.name})
	}
	return map[string]any{"id": id, "name": name, "category": category, "type": "select",
		"currentValue": current, "options": values}
}

// config gives the session's options with the current mode and model. An empty effort list
// omits the effort option.
func (s itemSevenSession) config(mode, model, effort string, efforts []itemSevenOption) []map[string]any {
	config := []map[string]any{
		itemSevenConfigOption("mode", "Mode", "mode", mode, s.modes),
		itemSevenConfigOption("model", "Model", "model", model, s.models),
	}
	if len(efforts) > 0 {
		config = append(config, itemSevenConfigOption("effort", "Effort", "thought_level", effort, efforts))
	}
	return config
}

type itemSevenScript struct{ steps []map[string]any }

func (s *itemSevenScript) expect(method string, params any) {
	step := map[string]any{"expect_method": method}
	if params != nil {
		step["expect_params"] = params
	}
	s.steps = append(s.steps, step)
}

func (s *itemSevenScript) reply(result any) {
	s.steps = append(s.steps, map[string]any{
		"write_frame": map[string]any{"jsonrpc": "2.0", "result": result}, "reply_to_last_request": true,
	})
}

func (s *itemSevenScript) notify(method string, params any) {
	s.steps = append(s.steps, map[string]any{"write_frame": map[string]any{"jsonrpc": "2.0", "method": method, "params": params}})
}

func (s *itemSevenScript) step(key string, value any) {
	s.steps = append(s.steps, map[string]any{key: value})
}

func (s *itemSevenScript) encode() []byte {
	body, err := json.Marshal(map[string]any{"steps": s.steps})
	if err != nil {
		panic("the fixture scenario cannot be encoded")
	}
	return body
}

func itemSevenPermissionMode(level linkv1.PermissionLevel) string {
	switch level {
	case linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY:
		return "plan"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE:
		return "default"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING:
		return "acceptEdits"
	case linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS:
		return "bypassPermissions"
	default:
		return "auto"
	}
}

// itemSevenStartScenario opens a session in the exact checkout, applies the requested
// choices, reads the goal, answers once after a release and then stays alive until stopped.
func itemSevenStartScenario(start *linkv1.StartAgent, session itemSevenSession, goalRead, release, never string) []byte {
	mode := itemSevenPermissionMode(start.GetPermissionLevel())
	model, effort := session.models[0].id, session.efforts[0].id
	var script itemSevenScript
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.expect("session/new", sprintFiveSessionNew(start.GetResolvedPath(), start))
	script.reply(map[string]any{"sessionId": itemSevenSessionID, "configOptions": session.config(session.modes[0].id, model, effort, session.efforts)})
	set := func(configID, value string) {
		script.expect("session/set_config_option", map[string]string{"sessionId": itemSevenSessionID, "configId": configID, "value": value})
	}
	set("mode", mode)
	script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	if start.ModelId != nil {
		model = start.GetModelId()
		set("model", model)
		script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	}
	if start.EffortId != nil {
		effort = start.GetEffortId()
		set("effort", effort)
		script.reply(map[string]any{"configOptions": session.config(mode, model, effort, session.efforts)})
	}
	script.expect("session/prompt", map[string]any{"sessionId": itemSevenSessionID,
		"prompt": []map[string]string{{"type": "text", "text": start.GetGoal()}}})
	script.step("mark_file", goalRead)
	script.step("wait_file", release)
	script.reply(map[string]string{"stopReason": "end_turn"})
	script.step("wait_file", never)
	return script.encode()
}

// itemSevenDescribeScenario offers the session's choices to the description probe.
func itemSevenDescribeScenario(session itemSevenSession, never string) []byte {
	var script itemSevenScript
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.expect("session/new", nil)
	script.reply(map[string]any{"sessionId": itemSevenDescribeID,
		"configOptions": session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts)})
	for _, model := range session.models[1:] {
		script.expect("session/set_config_option", map[string]string{"sessionId": itemSevenDescribeID, "configId": "model", "value": model.id})
		efforts := session.otherEfforts[model.id]
		current := ""
		if len(efforts) > 0 {
			current = efforts[0].id
		}
		script.reply(map[string]any{"configOptions": session.config(session.modes[0].id, model.id, current, efforts)})
	}
	script.step("wait_file", never)
	return script.encode()
}

// itemSevenSignedOutScenario reports a signed-out adapter without choices.
func itemSevenSignedOutScenario(session itemSevenSession, never string) []byte {
	var script itemSevenScript
	script.expect("initialize", nil)
	script.reply(map[string]any{"protocolVersion": 1, "agentInfo": map[string]string{"version": session.version}})
	script.notify("auth/status_update", map[string]string{"state": "unauthenticated"})
	script.expect("session/new", nil)
	script.reply(map[string]any{"sessionId": itemSevenDescribeID, "configOptions": []string{}})
	script.step("wait_file", never)
	return script.encode()
}

// A local driver plays the runner's side of a scenario for the fixture controls.

type itemSevenDriver struct {
	t      *testing.T
	stdin  io.WriteCloser
	frames chan []byte
	done   chan struct{}
	next   int
}

func startItemSevenDriver(t *testing.T, agent, scenario, dir string) *itemSevenDriver {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, agent, scenario)
	cmd.Dir = dir
	cmd.Env = []string{}
	// The agent runs in its own process group, and only that group is signalled.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent input.")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("Could not open the scripted agent output.")
	}
	if cmd.Start() != nil {
		t.Fatal("Could not start the scripted agent.")
	}
	d := &itemSevenDriver{t: t, stdin: stdin, frames: make(chan []byte, 512), done: make(chan struct{})}
	go func() {
		defer close(d.done)
		reader := json.NewDecoder(stdout)
		for {
			var raw json.RawMessage
			if reader.Decode(&raw) != nil {
				break
			}
			select {
			case d.frames <- raw:
			case <-ctx.Done():
			}
		}
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		cancel()
		receive(t, d.done, "the scripted agent to exit")
	})
	return d
}

type itemSevenFrame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  json.RawMessage `json:"error"`
}

func (d *itemSevenDriver) frame() itemSevenFrame {
	d.t.Helper()
	var frame itemSevenFrame
	if raw := receive(d.t, d.frames, "the next scripted frame"); json.Unmarshal(raw, &frame) != nil || frame.Error != nil {
		d.t.Fatal("The scripted agent did not emit a valid frame.")
	}
	return frame
}

func (d *itemSevenDriver) call(method string, params any) json.RawMessage {
	d.t.Helper()
	d.next++
	id := fmt.Sprintf("driver-%d", d.next)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		d.t.Fatal("Could not encode the driver request.")
	}
	if _, err := d.stdin.Write(append(body, '\n')); err != nil {
		d.t.Fatal("Could not write the driver request.")
	}
	reply := d.frame()
	var got string
	if json.Unmarshal(reply.ID, &got) != nil || got != id || reply.Method != "" || reply.Result == nil {
		d.t.Fatalf("The scripted agent did not answer %s with its identifier.", method)
	}
	return reply.Result
}

type itemSevenACPConfig struct {
	ID           string `json:"id"`
	Category     string `json:"category"`
	CurrentValue string `json:"currentValue"`
	Options      []struct {
		Value string `json:"value"`
		Name  string `json:"name"`
	} `json:"options"`
}

func itemSevenConfigOf(t *testing.T, result json.RawMessage) []itemSevenACPConfig {
	t.Helper()
	var reply struct {
		Config []itemSevenACPConfig `json:"configOptions"`
	}
	if json.Unmarshal(result, &reply) != nil {
		t.Fatal("The scripted agent returned unreadable configuration.")
	}
	return reply.Config
}

func itemSevenCategory(config []itemSevenACPConfig, category string) (itemSevenACPConfig, []itemSevenOption) {
	for _, option := range config {
		if option.Category == category {
			values := make([]itemSevenOption, 0, len(option.Options))
			for _, value := range option.Options {
				values = append(values, itemSevenOption{value.Value, value.Name})
			}
			return option, values
		}
	}
	return itemSevenACPConfig{}, nil
}

// This group of 14 paired cases took 23 seconds alone with the race detector on 2026-11-29, four cases at a time
// (pairedParallel). Its longest case took 17 seconds with a folder wait of six seconds.
func TestSprintFiveRepository(t *testing.T) {
	t.Parallel()
	t.Run("FixtureControls", parallel(testItemSevenFixtureControls))
	t.Run("CreateAndFirstCommit", parallel(testItemSevenCreateAndFirstCommit))
	t.Run("LostReport", parallel(testItemSevenLostReport))
	t.Run("LateReport", func(t *testing.T) {
		t.Parallel()
		t.Run("ReportBeforeAttach", func(t *testing.T) { t.Parallel(); testItemSevenLateReport(t, false) })
		t.Run("AttachBeforeReport", func(t *testing.T) { t.Parallel(); testItemSevenLateReport(t, true) })
	})
	t.Run("SelectionAndCapacity", func(t *testing.T) {
		t.Parallel()
		t.Run("Selection", parallel(testItemSevenSelection))
		t.Run("Capacity", parallel(testItemSevenCapacity))
	})
}

// The fixture controls run without PostgreSQL. They prove the observers and oracles that the
// paired scenarios rely on.
func testItemSevenFixtureControls(t *testing.T) {
	t.Run("Sentinels", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if os.WriteFile(filepath.Join(dir, "file"), []byte("one"), 0o600) != nil || os.Symlink("/target", filepath.Join(dir, "link")) != nil {
			t.Fatal("Could not prepare the sentinel folder.")
		}
		before := itemSevenSentinels(t, dir)
		if !slices.Equal(before, itemSevenSentinels(t, dir)) {
			t.Fatal("The sentinel description changed without a change on disk.")
		}
		for _, change := range []func() error{
			func() error { return os.WriteFile(filepath.Join(dir, "file"), []byte("two"), 0o600) },
			func() error { return os.Remove(filepath.Join(dir, "link")) },
			func() error { return os.Mkdir(filepath.Join(dir, "added"), 0o700) },
		} {
			if change() != nil {
				t.Fatal("Could not change the sentinel folder.")
			}
			after := itemSevenSentinels(t, dir)
			if slices.Equal(before, after) {
				t.Fatal("The sentinel description missed a change on disk.")
			}
			before = after
		}
	})
	t.Run("UnbornMain", func(t *testing.T) {
		t.Parallel()
		parent, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		fresh := filepath.Join(parent, "fresh")
		trunk := filepath.Join(parent, "trunk")
		for _, args := range [][]string{{"init", "--quiet", "--initial-branch=main", fresh}, {"init", "--quiet", "--initial-branch=trunk", trunk}} {
			if _, err := itemSevenGit(parent, args...); err != nil {
				t.Fatal("Could not initialize a disposable repository.")
			}
		}
		if err := checkItemSevenUnbornMain(fresh); err != nil {
			t.Fatalf("The unborn main oracle refused a fresh repository: %v.", err)
		}
		if checkItemSevenUnbornMain(trunk) == nil {
			t.Fatal("The unborn main oracle accepted another branch.")
		}
		committed, _, _ := gitCheckout(t)
		if checkItemSevenUnbornMain(committed) == nil {
			t.Fatal("The unborn main oracle accepted a repository with a first commit.")
		}
		if os.WriteFile(filepath.Join(fresh, "untracked"), nil, 0o600) != nil || checkItemSevenUnbornMain(fresh) == nil {
			t.Fatal("The unborn main oracle accepted an unclean checkout.")
		}
		if os.Remove(filepath.Join(fresh, "untracked")) != nil {
			t.Fatal("Could not clean the disposable repository.")
		}
		hash := itemSevenCommit(t, fresh)
		if checkItemSevenUnbornMain(fresh) == nil || itemSevenFirstCommit(t, fresh) != hash {
			t.Fatal("The first commit helper did not make the observed first commit.")
		}
		if itemSevenFirstCommit(t, itemSevenClone(t, fresh)) != hash {
			t.Fatal("A clone of the checkout does not share its first commit.")
		}
	})
	t.Run("Checkpoints", testItemSevenCheckpointControl)
	t.Run("WireObserver", testItemSevenWireControl)
	t.Run("StartScript", testItemSevenStartScriptControl)
}

func testItemSevenCheckpointControl(t *testing.T) {
	t.Parallel()
	var gate itemSevenCheckpoints
	const command = "10000000-0000-4000-8000-000000000021"
	hold := gate.hold(t, itemSevenCreated, func(call itemSevenCall) bool { return call.id == command })
	if gate.callback(t.Context(), itemSevenCreated, "", "10000000-0000-4000-8000-000000000022", 0) != nil {
		t.Fatal("The gate held or failed a different command.")
	}
	returned := make(chan error, 1)
	go func() { returned <- gate.callback(t.Context(), itemSevenCreated, "", command, 0) }()
	if call := hold.wait(t); call.id != command || call.agent != "" || call.number != 0 {
		t.Fatal("The gate did not report the exact held command.")
	}
	select {
	case <-returned:
		t.Fatal("The checkpoint returned before its release.")
	case <-time.After(100 * time.Millisecond):
	}
	hold.open()
	if receive(t, returned, "the released checkpoint") != nil {
		t.Fatal("The released checkpoint returned an error.")
	}

	cancelled := gate.hold(t, itemSevenRootRecheck, nil)
	ctx, cancel := context.WithCancel(t.Context())
	go func() { returned <- gate.callback(ctx, itemSevenRootRecheck, "", command, 0) }()
	cancelled.wait(t)
	cancel()
	if !errors.Is(receive(t, returned, "the cancelled checkpoint"), context.Canceled) {
		t.Fatal("A held checkpoint did not end with its cancelled context.")
	}
	if got := gate.observed(itemSevenCreated); len(got) != 2 {
		t.Fatal("The gate did not record every call of the checkpoint.")
	}
}

type itemSevenWirePeer struct {
	linkv1connect.UnimplementedLinkServiceHandler
	commands []*linkv1.Command
	arrived  chan *linkv1.OpenRequest
}

func (p *itemSevenWirePeer) Open(ctx context.Context, stream *connect.BidiStream[linkv1.OpenRequest, linkv1.OpenResponse]) error {
	if _, err := stream.Receive(); err != nil {
		return err
	}
	for _, command := range p.commands {
		if err := stream.Send(&linkv1.OpenResponse{Kind: &linkv1.OpenResponse_Command{Command: command}}); err != nil {
			return err
		}
	}
	for {
		req, err := stream.Receive()
		if err != nil {
			return err
		}
		select {
		case p.arrived <- req:
		case <-ctx.Done():
			return ctx.Err()
		}
		if event := req.GetEvent(); event != nil {
			ack := &linkv1.OpenResponse{Kind: &linkv1.OpenResponse_EventAck{EventAck: &linkv1.EventAck{Through: event.GetNumber()}}}
			if err := stream.Send(ack); err != nil {
				return err
			}
		}
	}
}

func testItemSevenWireControl(t *testing.T) {
	t.Parallel()
	const (
		makeID     = "10000000-0000-4000-8000-000000000031"
		describeID = "10000000-0000-4000-8000-000000000032"
		startID    = "10000000-0000-4000-8000-000000000033"
		agentID    = "10000000-0000-4000-8000-000000000034"
		operation  = "10000000-0000-4000-8000-000000000035"
	)
	expiry := timestamppb.New(time.Unix(1_800_000_000, 0))
	commands := []*linkv1.Command{
		{Id: makeID, Attempt: 1, ExpiresAt: expiry, Action: &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
			OperationId: operation, Name: "fresh", ExpectedRoot: "/fixture/root"}}},
		{Id: describeID, Attempt: 2, ExpiresAt: expiry, Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{Harness: "claude"}}},
		{Id: startID, Attempt: 1, ExpiresAt: expiry, Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
			AgentId: agentID, Harness: "claude", ResolvedPath: "/fixture/root/fresh", Goal: "item seven goal"}}},
		{Id: newPairedID(), Attempt: 1, ExpiresAt: expiry, Action: &linkv1.Command_ScanHarnesses{ScanHarnesses: &linkv1.ScanHarnesses{}}},
	}
	peer := &itemSevenWirePeer{commands: commands, arrived: make(chan *linkv1.OpenRequest, 16)}
	_, handler := linkv1connect.NewLinkServiceHandler(peer)
	upstream := httptest.NewUnstartedServer(handler)
	upstream.Config.Protocols = new(http.Protocols)
	upstream.Config.Protocols.SetUnencryptedHTTP2(true)
	upstream.Start()
	t.Cleanup(upstream.Close)

	wire := new(itemSevenWire)
	started := make(chan string, 1)
	wire.onStart = func(id string, start *linkv1.StartAgent) {
		if start.GetAgentId() == agentID {
			started <- id
		}
	}
	exact := itemSevenExactDescription(t, 32768)
	wire.setRewrite(func(event *linkv1.Event) *linkv1.Event {
		if described := event.GetHarnessDescribed(); described != nil {
			described.Result = &linkv1.HarnessDescribed_Description{Description: exact}
			return event
		}
		return nil
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := wire.client(t, upstream.URL).Open(ctx)
	defer stream.CloseResponse()
	if stream.Send(&linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Hello{Hello: &linkv1.Hello{LinkRevision: 3}}}) != nil {
		t.Fatal("Could not send the control Hello.")
	}
	for range commands {
		if _, err := stream.Receive(); err != nil {
			t.Fatal("The control stream lost a command.")
		}
	}
	if receive(t, started, "the start script hook") != startID {
		t.Fatal("The start hook did not receive the start command identifier.")
	}
	observed, _, _ := wire.observe()
	if len(observed) != 3 || observed[0].make.GetExpectedRoot() != "/fixture/root" || observed[0].id != makeID ||
		observed[1].describe.GetHarness() != "claude" || observed[1].attempt != 2 || observed[2].start.GetAgentId() != agentID {
		t.Fatal("The wire observer did not record the creation, description and start commands alone.")
	}

	made := &linkv1.Event{Number: 7, Report: &linkv1.Event_RepositoryMade{RepositoryMade: &linkv1.RepositoryMade{
		OperationId: operation, CommandId: makeID, Result: &linkv1.RepositoryMade_Refusal{Refusal: linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_NAME_EXISTS}}}}
	small := itemSevenExactDescription(t, 200)
	described := &linkv1.Event{Number: 8, Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: &linkv1.HarnessDescribed{
		CommandId: describeID, Harness: "claude", Result: &linkv1.HarnessDescribed_Description{Description: small}}}}
	original := &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: described}}
	for _, frame := range []*linkv1.OpenRequest{{Kind: &linkv1.OpenRequest_Event{Event: made}}, original} {
		if stream.Send(frame) != nil {
			t.Fatal("Could not send a control report.")
		}
		got := receive(t, peer.arrived, "the upstream control report")
		if ack, err := stream.Receive(); err != nil || ack.GetEventAck().GetThrough() != got.GetEvent().GetNumber() {
			t.Fatal("The control stream lost the acknowledgement of a report.")
		}
		if frame == original {
			if !proto.Equal(got.GetEvent().GetHarnessDescribed().GetDescription(), exact) || got.GetEvent().GetNumber() != 8 {
				t.Fatal("The rewrite did not replace the description at the same event number.")
			}
			if !proto.Equal(original.GetEvent().GetHarnessDescribed().GetDescription(), small) {
				t.Fatal("The rewrite changed the frame that the relay holds.")
			}
		} else if !proto.Equal(got.GetEvent(), made) {
			t.Fatal("The observer changed a report without a rewrite.")
		}
	}
	wire.waitAck(t, 8)
	if report, ok := wire.findReport(func(report itemSevenReport) bool { return report.made.GetCommandId() == makeID }); !ok || report.number != 7 {
		t.Fatal("The observer did not record the repository report.")
	}
	report, ok := wire.findReport(func(report itemSevenReport) bool { return report.described != nil })
	if !ok || report.number != 8 || report.sizes[0] != 32768 || report.sizes[1] <= 32768 ||
		report.sizes[2] <= report.sizes[1] || report.sizes[3] <= report.sizes[2] {
		t.Fatal("The observer did not measure the forwarded description, report, Event and frame separately.")
	}
}

func testItemSevenStartScriptControl(t *testing.T) {
	t.Parallel()
	agent := buildItemSevenAgent(t, t.TempDir())
	checkout, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	markers := t.TempDir()
	session := itemSevenSmallSession()
	model := "fixture-model"
	start := &linkv1.StartAgent{AgentId: newPairedID(), Harness: "claude", ResolvedPath: checkout, ModelId: &model,
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, Goal: "item seven goal"}
	goalRead, release, never := filepath.Join(markers, "goal-read"), filepath.Join(markers, "release"), filepath.Join(markers, "never")
	scenario := filepath.Join(t.TempDir(), "start.json")
	if os.WriteFile(scenario, itemSevenStartScenario(start, session, goalRead, release, never), 0o600) != nil {
		t.Fatal("Could not write the start scenario.")
	}
	d := startItemSevenDriver(t, agent, scenario, checkout)
	d.call("initialize", map[string]int{"protocolVersion": 1})
	opened := d.call("session/new", sprintFiveSessionNew(checkout, start))
	if config, _ := itemSevenCategory(itemSevenConfigOf(t, opened), "model"); config.CurrentValue != itemSevenDefaultModel {
		t.Fatal("The start session did not open on the default model.")
	}
	for _, option := range []struct{ id, value, category string }{{"mode", "auto", "mode"}, {"model", model, "model"}} {
		applied := d.call("session/set_config_option", map[string]string{"sessionId": itemSevenSessionID, "configId": option.id, "value": option.value})
		if config, _ := itemSevenCategory(itemSevenConfigOf(t, applied), option.category); config.CurrentValue != option.value {
			t.Fatalf("The start session did not apply %s.", option.id)
		}
	}
	d.next++
	prompt := fmt.Sprintf(`{"jsonrpc":"2.0","id":"driver-%d","method":"session/prompt","params":{"sessionId":%q,"prompt":[{"type":"text","text":%q}]}}`+"\n",
		d.next, itemSevenSessionID, openingGoal(start))
	if _, err := io.WriteString(d.stdin, prompt); err != nil {
		t.Fatal("Could not write the goal.")
	}
	waitFor(t, 5*time.Second, "the scripted goal marker", func() bool {
		_, err := os.Stat(goalRead)
		return err == nil
	})
	report := d.frame()
	requireSprintFiveRawStartReport(t, report.Method, report.Params, itemSevenSessionID, checkout)
	if entries, err := os.ReadDir(checkout); err != nil || len(entries) != 0 {
		t.Fatal("The start scenario wrote into the checkout.")
	}
	if os.WriteFile(release, nil, 0o600) != nil {
		t.Fatal("Could not release the scripted answer.")
	}
	var result struct {
		StopReason string `json:"stopReason"`
	}
	if reply := d.frame(); json.Unmarshal(reply.Result, &result) != nil || result.StopReason != "end_turn" {
		t.Fatal("The start scenario did not end its first turn.")
	}
	select {
	case <-d.done:
		t.Fatal("The start scenario exited instead of waiting to be stopped.")
	case <-time.After(100 * time.Millisecond):
	}
}

// CreateAndFirstCommit proves confined creation, the refusals, the root race and the first
// commit observed in the held checkout.
func testItemSevenCreateAndFirstCommit(t *testing.T) {
	requirePostgres(t)
	f := newItemSevenFixture(t, itemSevenOptions{})

	key := newPairedID()
	reply, err := f.createRepository(t.Context(), key, "fresh")
	if err != nil {
		t.Fatalf("CreateRepository refused a valid new name (%s).", connect.CodeOf(err))
	}
	path := filepath.Join(f.root, "fresh")
	made := f.wire.waitCommand(t, "the MakeRepository command for fresh", itemSevenMakes("fresh"))
	if made.make.GetExpectedRoot() != f.appliedRoot {
		t.Fatal("MakeRepository.expected_root differs from the applied Facts.repository_root.")
	}
	op := readProjectOperation(t, f.db, key)
	if op.id != made.make.GetOperationId() || op.command != made.id || op.state != "succeeded" {
		t.Fatal("The keyed operation does not name the delivered creation command or did not succeed.")
	}
	report := f.wire.waitReport(t, "the creation report", itemSevenMadeFor(made))
	facts := report.made.GetFacts()
	if facts.GetResolvedPath() != path || facts.GetName() != "fresh" || facts.GetMainBranch() != "main" ||
		facts.GetCheckedOutBranch() != "main" || !facts.GetClean() || facts.FirstCommit != nil ||
		facts.Remote != nil || facts.GetRemoteOmitted() {
		t.Fatal("The creation report does not carry the exact direct child on an unborn clean main.")
	}
	if err := checkItemSevenUnbornMain(path); err != nil {
		t.Fatalf("The created checkout is not an unborn clean main: %v.", err)
	}
	repo, folder := reply.GetRepository(), reply.GetFolder()
	if folder.GetRunnerId() != f.id || folder.GetResolvedPath() != path || repo.GetMainBranch() != "main" ||
		repo.Remote != nil || repo.FirstCommit != nil || repo.GetRemoteOmitted() ||
		len(repo.GetFolders()) != 1 || !proto.Equal(repo.GetFolders()[0], folder) {
		t.Fatal("CreateRepository did not return the saved repository and its one new folder.")
	}
	f.repositories.waitItem(t, "the repository watch to show the created repository", func(seen *webv1.Repository) bool {
		return proto.Equal(seen, repo)
	})

	// Existing entries of every kind refuse creation and change nothing.
	if os.Mkdir(filepath.Join(f.root, "taken"), 0o700) != nil ||
		os.WriteFile(filepath.Join(f.root, "entry-file"), []byte("entry\n"), 0o600) != nil ||
		os.Symlink(f.outside, filepath.Join(f.root, "linked")) != nil {
		t.Fatal("Could not prepare the existing entries.")
	}
	before := itemSevenSentinels(t, f.root, f.outside)
	madeBefore := f.wire.countCommands(func(c itemSevenCommand) bool { return c.make != nil })
	for _, name := range []string{"taken", "entry-file", "linked", "fresh"} {
		_, err := f.createRepository(t.Context(), newPairedID(), name)
		requireItemSevenRefusal(t, err, connect.CodeAlreadyExists, itemSevenNameExists, "CreateRepository of an existing "+name)
	}
	for _, name := range []string{"..", ".", "../escape", "nested/name", ""} {
		_, err := f.createRepository(t.Context(), newPairedID(), name)
		requireItemSevenRefusal(t, err, connect.CodeInvalidArgument, itemSevenNameInvalid, "CreateRepository of a traversing name")
	}
	// "fresh" is the attached folder of the repository made above, so the server refuses it
	// without asking the machine (review of issue 2033). The other three are asked once.
	if got := f.wire.countCommands(func(c itemSevenCommand) bool { return c.make != nil }); got != madeBefore+3 {
		t.Fatal("An invalid name or an attached destination reached the machine, or an existing name was not asked of the machine once.")
	}
	if !slices.Equal(before, itemSevenSentinels(t, f.root, f.outside)) {
		t.Fatal("A refused creation changed the repository root or the folder outside it.")
	}

	// The first commit made in the held checkout is confirmed on release. Since stage 1, part 5, only
	// the repository agent reserves the repository's checkout and works in it, and a work project's
	// lead works in a worktree, which an unborn checkout cannot give ("The agent of a repository is
	// the lead of the repository's own project" and "A project works in its own worktree and on its
	// own branch" in docs/specs/2026-12-01-repositories-in-full-design.md).
	lead, start := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repo.GetId(), Goal: "item seven first goal",
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
	if start.start.GetResolvedPath() != path || start.start.FirstCommit != nil {
		t.Fatal("The first lead did not start in the unborn saved checkout.")
	}
	f.agentsSeen.waitItem(t, "the first lead to hold the checkout", func(agent *webv1.Agent) bool {
		return agent.GetId() == lead.GetLeadAgentId() && agent.GetHoldsFolder()
	})
	hash := itemSevenCommit(t, path)
	f.stopLead(t, lead.GetLeadAgentId())
	f.repositories.waitItem(t, "the repository to record the first commit at release", func(seen *webv1.Repository) bool {
		return seen.GetId() == repo.GetId() && seen.GetFirstCommit() == hash
	})
	if itemSevenCount(t, f.db, "SELECT count(*) FROM repository_folders WHERE id=$1 AND first_commit=$2 AND held_by_agent_id IS NULL",
		folder.GetId(), hash) != 1 {
		t.Fatal("The folder did not record the first commit with its release.")
	}
	// A work project's lead opens the same checkout with its confirmed first commit, and works in a
	// worktree made from it.
	second, again := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repo.GetId(), Goal: "item seven second goal"})
	if again.start.GetResolvedPath() != path || again.start.GetFirstCommit() != hash || again.start.WorktreeBranch == nil {
		t.Fatal("The second lead did not start in the same checkout with its confirmed first commit.")
	}
	f.projectsSeen.waitItem(t, "the second project on the same folder", func(project *webv1.Project) bool {
		return project.GetId() == second.GetProjectId() && project.GetFolderId() == folder.GetId()
	})

	// A changed configured root at the final recheck refuses with nothing created.
	beforeRace := itemSevenSentinels(t, f.root)
	hold := f.gate.hold(t, itemSevenRootRecheck, func(call itemSevenCall) bool {
		command, ok := f.wire.findCommand(itemSevenMakes("raced"))
		return ok && call.id == command.id && call.agent == "" && call.number == 0
	})
	raced := beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return f.createRepository(ctx, newPairedID(), "raced")
	})
	hold.wait(t)
	moved := f.root + ".moved"
	if os.Rename(f.root, moved) != nil || os.Mkdir(f.root, 0o700) != nil ||
		os.WriteFile(filepath.Join(f.root, "replacement"), []byte("replacement\n"), 0o600) != nil {
		t.Fatal("Could not replace the configured repository root.")
	}
	replacement := itemSevenSentinels(t, f.root)
	hold.open()
	got := finishItemSeven(t, raced)
	requireItemSevenRefusal(t, got.err, connect.CodeFailedPrecondition, itemSevenPathUnusable, "CreateRepository across a replaced root")
	racedCommand, _ := f.wire.findCommand(itemSevenMakes("raced"))
	refusal := f.wire.waitReport(t, "the fixed refusal of the raced creation", itemSevenMadeFor(racedCommand))
	if refusal.made.GetRefusal() != linkv1.RepositoryRefusal_REPOSITORY_REFUSAL_PATH_NOT_USABLE {
		t.Fatal("The raced creation did not report the path refusal.")
	}
	// Compare the moved root by its entries relative to its own path.
	relative := func(entries []string, from string) []string {
		out := make([]string, 0, len(entries))
		for _, entry := range entries {
			out = append(out, strings.TrimPrefix(entry, from))
		}
		return out
	}
	if !slices.Equal(relative(beforeRace, f.root), relative(itemSevenSentinels(t, moved), moved)) ||
		!slices.Equal(replacement, itemSevenSentinels(t, f.root)) {
		t.Fatal("The refused creation changed the opened root or the replacement root.")
	}
}

// LostReport kills the runner after publication and before numbering. The original key
// returns the unknown outcome, and Add repository attaches the checkout.
func testItemSevenLostReport(t *testing.T) {
	requirePostgres(t)
	// The in-flight call waits for the folder wait. A short wait stands in for the 25 seconds of production.
	f := newItemSevenFixture(t, itemSevenOptions{server: itemSevenShortWait})
	key := newPairedID()
	path := filepath.Join(f.root, "lost")
	hold := f.gate.hold(t, itemSevenCreated, func(call itemSevenCall) bool {
		command, ok := f.wire.findCommand(itemSevenMakes("lost"))
		return ok && call.id == command.id && call.agent == "" && call.number == 0
	})
	pending := beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return f.createRepository(ctx, key, "lost")
	})
	hold.wait(t)
	made, _ := f.wire.findCommand(itemSevenMakes("lost"))
	if err := checkItemSevenUnbornMain(path); err != nil {
		t.Fatalf("The checkout was not published before the held report: %v.", err)
	}
	f.run.stop(t)
	if _, ok := f.wire.findReport(itemSevenMadeFor(made)); ok {
		t.Fatal("The killed runner numbered a creation report.")
	}
	got := finishItemSeven(t, pending)
	requireItemSevenRefusal(t, got.err, connect.CodeDeadlineExceeded, itemSevenNoAnswer, "The in-flight CreateRepository")
	if op := readProjectOperation(t, f.db, key); op.state != "open" {
		t.Fatal("The in-call timeout did not leave the operation open.")
	}

	f.run = startRunner(t, f.opts)
	waitFor(t, 30*time.Second, "the restarted runner to settle the creation without a report", func() bool {
		outcome := itemSevenCommandOutcome(t, f.db, made.id)
		return outcome == "interrupted" || outcome == "failed"
	})
	_, err := f.createRepository(t.Context(), key, "lost")
	requireItemSevenRefusal(t, err, connect.CodeDeadlineExceeded, itemSevenOutcomeLost, "The replayed CreateRepository")
	if op := readProjectOperation(t, f.db, key); op.state != "unknown" || op.command != made.id {
		t.Fatal("The original key does not hold the settled unknown outcome of its command.")
	}
	if f.wire.countCommands(func(c itemSevenCommand) bool { return c.make != nil && c.id != made.id }) != 0 {
		t.Fatal("The replay started a second creation.")
	}
	added := f.addCheckout(t, path)
	f.repositories.waitItem(t, "the attached checkout in the repository watch", func(seen *webv1.Repository) bool {
		return proto.Equal(seen, added.GetRepository())
	})
	_, err = f.createRepository(t.Context(), key, "lost")
	requireItemSevenRefusal(t, err, connect.CodeDeadlineExceeded, itemSevenOutcomeLost, "The replay after attachment")
	if _, ok := f.wire.findReport(itemSevenMadeFor(made)); ok {
		t.Fatal("A creation report arrived after the runner was killed before numbering.")
	}
}

// LateReport holds the report past the call and past the real sweep, then releases it in
// either order with the manual attachment.
func testItemSevenLateReport(t *testing.T, attachFirst bool) {
	requirePostgres(t)
	// The in-flight call waits for the folder wait. A short wait stands in for the 25 seconds of production.
	f := newItemSevenFixture(t, itemSevenOptions{server: itemSevenShortWait})
	key := newPairedID()
	name := "late"
	path := filepath.Join(f.root, name)
	hold := f.gate.hold(t, itemSevenCreated, func(call itemSevenCall) bool {
		command, ok := f.wire.findCommand(itemSevenMakes(name))
		return ok && call.id == command.id && call.agent == "" && call.number == 0
	})
	pending := beginItemSeven(t, func(ctx context.Context) (*webv1.CreateRepositoryResponse, error) {
		return f.createRepository(ctx, key, name)
	})
	hold.wait(t)
	made, _ := f.wire.findCommand(itemSevenMakes(name))
	got := finishItemSeven(t, pending)
	requireItemSevenRefusal(t, got.err, connect.CodeDeadlineExceeded, itemSevenNoAnswer, "The in-flight CreateRepository")
	if op := readProjectOperation(t, f.db, key); op.state != "open" || op.failure != "" {
		t.Fatal("The in-call timeout settled the operation.")
	}

	var attached *webv1.AddRepositoryResponse
	var hash, leadID string
	if attachFirst {
		hash = itemSevenCommit(t, path)
		attached = f.addCheckout(t, path)
		lead, _ := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: attached.GetRepository().GetId(), Goal: "item seven attached goal",
			Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
		leadID = lead.GetLeadAgentId()
	}

	// Age the private command to the startup sweep of the real server.
	execute(t, f.db, "UPDATE link_commands SET expires_at = clock_timestamp() - interval '25 hours' WHERE id=$1", made.id)
	// The sweep skips a machine whose lock another write holds until its hourly pass. The relay
	// keeps the runner away until the startup pass settled the command, so no reconnection holds it.
	f.relay.blockNew.Store(true)
	f.server.Restart(t)
	waitFor(t, 30*time.Second, "the real sweep to settle the held creation", func() bool {
		return itemSevenCommandOutcome(t, f.db, made.id) == "timed_out"
	})
	f.relay.blockNew.Store(false)
	_, err := f.createRepository(t.Context(), key, name)
	requireItemSevenRefusal(t, err, connect.CodeDeadlineExceeded, itemSevenOutcomeLost, "The replay after the sweep")
	if op := readProjectOperation(t, f.db, key); op.state != "unknown" {
		t.Fatal("The sweep did not leave a settled unknown operation.")
	}

	hold.open()
	report := f.wire.waitReport(t, "the late creation report", itemSevenMadeFor(made))
	f.wire.waitAck(t, report.number)
	replay, err := f.createRepository(t.Context(), key, name)
	if err != nil {
		t.Fatalf("The original key did not retrieve the late success (%s).", connect.CodeOf(err))
	}
	repoID, folderID := replay.GetRepository().GetId(), replay.GetFolder().GetId()
	if attachFirst {
		if repoID != attached.GetRepository().GetId() || folderID != attached.GetFolder().GetId() {
			t.Fatal("The late report replaced the identities of the attached checkout.")
		}
		if replay.GetRepository().GetFirstCommit() != hash {
			t.Fatal("The late report dropped the later saved first commit.")
		}
	} else {
		added := f.addCheckout(t, path)
		if added.GetRepository().GetId() != repoID || added.GetFolder().GetId() != folderID {
			t.Fatal("Add repository created a second identity for the checkout of the late report.")
		}
		lead, _ := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repoID, Goal: "item seven late goal",
			Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
		leadID = lead.GetLeadAgentId()
	}
	if itemSevenCount(t, f.db, "SELECT count(*) FROM repository_folders WHERE machine_id=$1 AND resolved_path=$2", f.id, path) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM repository_folders WHERE id=$1 AND held_by_agent_id=$2", folderID, leadID) != 1 {
		t.Fatal("The checkout lost its single saved folder or the live hold of its lead.")
	}
	f.agentsSeen.waitItem(t, "the lead to keep its hold", func(agent *webv1.Agent) bool {
		return agent.GetId() == leadID && agent.GetHoldsFolder()
	})
	if itemSevenCommandOutcome(t, f.db, made.id) != "timed_out" {
		t.Fatal("The late report replaced the ledger outcome of its command.")
	}
	if op := readProjectOperation(t, f.db, key); op.state != "succeeded" || op.command != made.id {
		t.Fatal("The late report did not resolve the original operation.")
	}
	final, err := f.createRepository(t.Context(), key, name)
	if err != nil || final.GetRepository().GetId() != repoID || final.GetFolder().GetId() != folderID {
		t.Fatal("The original key does not return the same saved identities.")
	}
}

// Selection uses the lowest saved folder identifier and never falls back to another checkout.
func testItemSevenSelection(t *testing.T) {
	requirePostgres(t)
	f := newItemSevenFixture(t, itemSevenOptions{})
	source, _, _ := gitCheckout(t)
	clone := itemSevenClone(t, source)
	first := f.addCheckout(t, source)
	req := connect.NewRequest(&webv1.AddRepositoryRequest{RunnerId: f.id, Path: clone, RepositoryId: proto.String(first.GetRepository().GetId())})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	res, err := f.projects.AddRepository(t.Context(), req)
	if err != nil || res.Msg.GetRepository().GetId() != first.GetRepository().GetId() || len(res.Msg.GetRepository().GetFolders()) != 2 {
		t.Fatal("The second checkout was not saved on the same repository.")
	}
	lowest, lowestPath := first.GetFolder().GetId(), source
	if second := res.Msg.GetFolder(); second.GetId() < lowest {
		lowest, lowestPath = second.GetId(), clone
	}
	repoID := first.GetRepository().GetId()
	// Since stage 1, part 5, the repository agent is the lead that holds a checkout. A second agent of
	// the repository is refused before any folder is chosen ("The agent of a repository is the lead of
	// the repository's own project" in docs/specs/2026-12-01-repositories-in-full-design.md).
	lead, start := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repoID, Goal: "item seven selected goal",
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
	if start.start.GetResolvedPath() != lowestPath {
		t.Fatal("The start did not use the saved folder with the lowest identifier.")
	}
	f.projectsSeen.waitItem(t, "the project on the lowest folder", func(project *webv1.Project) bool {
		return project.GetId() == lead.GetProjectId() && project.GetFolderId() == lowest
	})
	_, err = f.createProject(t.Context(), f.projects, newPairedID(), &webv1.CreateProjectRequest{RepositoryId: repoID, Goal: "item seven fallback goal",
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
	requireItemSevenRefusal(t, err, connect.CodeAlreadyExists, itemSevenHasAgent, "CreateProject on a held selected folder")
	if f.wire.countCommands(func(c itemSevenCommand) bool { return c.start != nil }) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM projects WHERE repository_id=$1", repoID) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM agents") != 1 {
		t.Fatal("A refused project launched in the second checkout or left rows.")
	}

	// A lost CreateProject reply leaves one project, lead, goal, hold and start for the key.
	other, _, _ := gitCheckout(t)
	otherRepo := f.addCheckout(t, other).GetRepository().GetId()
	dropping := &itemSevenDropReply{base: f.server.HTTPClient.Transport}
	dropping.drop.Store(true)
	client := copyProjectHTTPClient(f.server.HTTPClient)
	client.Transport = dropping
	lossy := lgtmv1connect.NewProjectServiceClient(client, f.server.URL)
	key := newPairedID()
	goal := "item seven goal after a lost reply"
	if _, err := f.createProject(t.Context(), lossy, key, &webv1.CreateProjectRequest{RepositoryId: otherRepo, Goal: goal,
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY}); err == nil {
		t.Fatal("The fixture did not lose the first CreateProject reply.")
	}
	retry, err := f.createProject(t.Context(), f.projects, key, &webv1.CreateProjectRequest{RepositoryId: otherRepo, Goal: goal,
		Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY})
	if err != nil {
		t.Fatalf("The retried key did not return the original project (%s).", connect.CodeOf(err))
	}
	agentID := retry.GetLeadAgentId()
	if itemSevenCount(t, f.db, "SELECT count(*) FROM projects WHERE repository_id=$1", otherRepo) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM projects WHERE id=$1 AND lead_agent_id=$2 AND goal=$3", retry.GetProjectId(), agentID, goal) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM agents WHERE project_id=$1", retry.GetProjectId()) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM thread_items WHERE agent_id=$1 AND kind='user' AND text=$2", agentID, goal) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM repository_folders WHERE held_by_agent_id=$1", agentID) != 1 ||
		itemSevenCount(t, f.db, "SELECT count(*) FROM link_commands WHERE id=(SELECT start_id FROM agents WHERE id=$1)", agentID) != 1 {
		t.Fatal("The lost reply did not leave exactly one project, lead, goal, hold and start.")
	}
	start = f.wire.waitCommand(t, "the start of the recovered project", itemSevenStartOf(agentID))
	f.waitMarker(t, start.id, "goal-read")
	if f.wire.countCommands(func(c itemSevenCommand) bool { return c.start.GetAgentId() == agentID && c.id != start.id }) != 0 {
		t.Fatal("The recovered project received a second start.")
	}
}

type itemSevenDropReply struct {
	base http.RoundTripper
	drop atomic.Bool
}

// RoundTrip lets the server finish the request, then loses the reply once.
func (d *itemSevenDropReply) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := d.base.RoundTrip(req)
	if err != nil || !d.drop.Swap(false) {
		return res, err
	}
	_, _ = io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	return nil, errors.New("the fixture lost the reply")
}

// Capacity counts a live lead and a failed lead that still holds its checkout. The first start of a
// project beside one of them waits, however long that takes, and begins once when the lead is gone.
func testItemSevenCapacity(t *testing.T) {
	requirePostgres(t)
	// The held start waits for the sweep. A short sweep stands in for the thirty seconds of production.
	f := newItemSevenFixture(t, itemSevenOptions{limit: 1, server: func(o *servertest.Options) { o.Limits.AgentSweep = itemSevenShortSweep }})
	f.machines.waitItem(t, "the machine watch to show the agent limit of one", func(row *webv1.Runner) bool {
		return row.GetId() == f.id && row.GetAgentLimit() == 1
	})
	repos := make([]string, 3)
	for i := range repos {
		path, _, _ := gitCheckout(t)
		repos[i] = f.addCheckout(t, path).GetRepository().GetId()
	}
	waits := func(repoID, why string) *webv1.CreateProjectResponse {
		t.Helper()
		project, err := f.createProject(t.Context(), f.projects, newPairedID(), &webv1.CreateProjectRequest{RepositoryId: repoID, Goal: "item seven waiting goal"})
		if err != nil {
			t.Fatalf("CreateProject %s was refused: %v", why, err)
		}
		// The sweep fails a start that got no answer for eight minutes. A lead that waits has no start.
		execute(t, f.db, "UPDATE agents SET created_at = created_at - interval '9 minutes' WHERE id=$1", project.GetLeadAgentId())
		time.Sleep(3 * itemSevenShortSweep)
		if !scalar[bool](t, f.db, `SELECT a.state = 'starting' AND a.start_id IS NULL AND NOT a.holds_folder AND q.reason = $2
			FROM agents a JOIN workflow_queued_starts q ON q.lead_agent_id = a.id AND q.state = 'waiting' WHERE a.id = $1`, project.GetLeadAgentId(), itemSevenAgentLimit) {
			t.Fatalf("The first start of the project %s does not wait with its reason.", why)
		}
		return project
	}

	live, _ := f.startLead(t, &webv1.CreateProjectRequest{RepositoryId: repos[0], Goal: "item seven live goal"})
	held := waits(repos[1], "beside a live lead")
	hold := f.gate.hold(t, itemSevenGuardSpawn, nil)
	f.stopLead(t, live.GetLeadAgentId())
	if call := hold.wait(t); call.agent != held.GetLeadAgentId() {
		t.Fatal("The held spawn does not belong to the lead that waited.")
	}
	execute(t, f.db, "UPDATE agents SET created_at = created_at - interval '9 minutes' WHERE id=$1", held.GetLeadAgentId())
	f.agentsSeen.waitItem(t, "the ordinary sweep to fail the held start while it keeps its checkout", func(agent *webv1.Agent) bool {
		return agent.GetId() == held.GetLeadAgentId() && agent.GetState() == webv1.AgentState_AGENT_STATE_FAILED &&
			agent.GetFailure().GetReason() == webv1.AgentFailureReason_AGENT_FAILURE_REASON_START_TIMED_OUT && agent.GetHoldsFolder()
	})
	next := waits(repos[2], "beside a failed lead that holds its checkout")
	hold.open()
	f.agentsSeen.waitItem(t, "the matching cleanup to release the failed lead", func(agent *webv1.Agent) bool {
		return agent.GetId() == held.GetLeadAgentId() && !agent.GetHoldsFolder()
	})
	f.agentsSeen.waitItem(t, "the released capacity to begin the start that waited", func(agent *webv1.Agent) bool {
		return agent.GetId() == next.GetLeadAgentId() && agent.GetState() != webv1.AgentState_AGENT_STATE_STARTING &&
			agent.GetState() != webv1.AgentState_AGENT_STATE_FAILED && agent.GetHoldsFolder()
	})
	if itemSevenCount(t, f.db, "SELECT count(*) FROM link_commands WHERE action = 'start_agent'") != 3 {
		t.Fatal("The three projects did not get one start each.")
	}
}

// Each control runs the same stand-in binary in a private directory.
func TestStandInControls(t *testing.T) {
	t.Parallel()
	t.Run("AccountUsageStandIn", checkAccountUsageStandIn)
	t.Run("HarnessSettingsInstallStandIn", checkHarnessSettingsInstallStandIn)
	t.Run("CursorStandInTerminal", checkCursorStandInTerminal)
	t.Run("CursorStandInRecording", checkCursorStandInRecording)
	t.Run("IsolationStandIn", checkIsolationStandIn)
	t.Run("PartThreeAStandIn", checkPartThreeAStandIn)
	t.Run("SignInMethodFrames", checkSignInMethodFrames)
	t.Run("SprintSixStandIn", checkSprintSixStandIn)
	t.Run("SprintSevenStandIn", checkSprintSevenStandIn)
	t.Run("SprintEightStandIn", checkSprintEightStandIn)
	t.Run("SprintNineStandIn", checkSprintNineStandIn)
	t.Run("StageOnePermissionsStandIn", checkStageOnePermissionsStandIn)
	t.Run("StageTwoAttachmentsStandIn", checkStageTwoAttachmentsStandIn)
	t.Run("StageTwoExtrasStandIn", checkStageTwoExtrasStandIn)
}
