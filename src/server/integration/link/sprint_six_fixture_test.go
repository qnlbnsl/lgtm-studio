package linktest

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The paired checks of sprint 6 run the real server and the real runner against a real
// PostgreSQL, with the stand-in in testdata/stand-in as the harness's adapter.

const (
	sprintSixWait     = 45 * time.Second
	sprintSixSession  = "sprint-six-session"
	sprintSixFresh    = "sprint-six-fresh-session"
	sprintSixDescribe = "sprint-six-describe"
	sprintSixAnswer   = "answer: "
)

// sprintSixConfig mirrors the configuration of the stand-in for one start.
type sprintSixConfig struct {
	Version   string              `json:"version"`
	Journal   string              `json:"journal"`
	Marks     string              `json:"marks"`
	SignedOut bool                `json:"signed_out,omitempty"`
	Steering  bool                `json:"steering,omitempty"`
	Resume    bool                `json:"resume,omitempty"`
	Load      bool                `json:"load,omitempty"`
	SessionID string              `json:"session_id"`
	Sessions  []string            `json:"sessions,omitempty"`
	Replay    []string            `json:"replay,omitempty"`
	Options   []map[string]any    `json:"options"`
	Turns     [][]sprintSixAction `json:"turns,omitempty"`
}

// sprintSixAction mirrors one step of a turn of the stand-in. Exactly one field is set.
type sprintSixAction struct {
	Text       string         `json:"text,omitempty"`
	Mark       string         `json:"mark,omitempty"`
	Wait       string         `json:"wait,omitempty"`
	Steered    int            `json:"steered,omitempty"`
	Echo       string         `json:"echo,omitempty"`
	EndOnSteer bool           `json:"end_on_steer,omitempty"`
	Tool       *sprintSixTool `json:"tool,omitempty"`
	Tools      int            `json:"tools,omitempty"`
	Exit       *int           `json:"exit,omitempty"`
	Report     bool           `json:"report,omitempty"`
}

// sprintSixTool mirrors one tool call of the stand-in.
type sprintSixTool struct {
	Name       string `json:"name,omitempty"`
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Title      string `json:"title"`
	Command    string `json:"command,omitempty"`
	Path       string `json:"path,omitempty"`
	Output     string `json:"output,omitempty"`
	OutputFile string `json:"output_file,omitempty"`
	Status     string `json:"status,omitempty"`
}

// sprintSixFrame is one frame that the stand-in received, as its journal holds it.
type sprintSixFrame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	// Sent marks the stand-in's own reply to a prompt, which the journal holds beside the frames
	// it received.
	Sent bool `json:"sent"`
}

type sprintSixFrameParams struct {
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	Prompt    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"prompt"`
	Meta struct {
		Steering struct {
			IdleBehavior string `json:"idleBehavior"`
		} `json:"steering"`
	} `json:"_meta"`
}

func (f sprintSixFrame) params(t *testing.T) sprintSixFrameParams {
	t.Helper()
	var params sprintSixFrameParams
	if json.Unmarshal(f.Params, &params) != nil {
		t.Fatalf("The stand-in received %s with parameters that are not an object.", f.Method)
	}
	return params
}

// text joins the text blocks of a prompt or a steering message.
func (f sprintSixFrame) text(t *testing.T) string {
	t.Helper()
	var text strings.Builder
	for _, block := range f.params(t).Prompt {
		text.WriteString(block.Text)
	}
	return text.String()
}

// buildSprintSixStandIn builds the stand-in into dir.
func buildSprintSixStandIn(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "stand-in")
	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", path, "./testdata/stand-in")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the stand-in: %v. %s", err, output)
	}
	// A developer's umask may make new executables group-writable. The
	// production guard rejects such adapters, including the test stand-in.
	if err := os.Chmod(path, 0o700); err != nil {
		t.Fatalf("Could not make the test adapter private: %v", err)
	}
	return path
}

// sprintSixTools builds the real runner as the helper and the stand-in as the adapter.
func sprintSixTools(t *testing.T, scripts string, checkpoint func(context.Context, string, string, string, uint64) error) itemSevenRunner {
	t.Helper()
	dir := t.TempDir()
	runner := itemSevenRunner{
		HelperExecutable: filepath.Join(dir, "lgtm-runner"),
		AdapterPath:      buildSprintSixStandIn(t, dir),
		ScriptDirectory:  scripts,
		SignInPath:       filepath.Join(dir, "sign-in.json"),
		// A tool call's whole output travels in pieces of 16 kibibytes. The buffer holds many.
		BufferBytes: 1 << 20,
		Checkpoint:  checkpoint,
	}
	ctx, cancel := fixtureContext(t, 3*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", runner.HelperExecutable, "../../../runner/cmd/lgtm-runner")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if build.Run() != nil {
		t.Fatal("Could not build the real runner helper.")
	}
	adapter, err := os.ReadFile(runner.AdapterPath)
	if err != nil {
		t.Fatal("Could not read the stand-in for its digest.")
	}
	runner.AdapterSHA256 = sha256.Sum256(adapter)
	// The sign-in file holds synthetic data only.
	if os.WriteFile(runner.SignInPath, []byte("{\"fixture\":\"signed-in\"}\n"), 0o600) != nil {
		t.Fatal("Could not write the synthetic sign-in file.")
	}
	return runner
}

// sprintSixFixture is the lifecycle fixture of sprint 5 with the stand-in as the adapter.
type sprintSixFixture struct {
	*lifecycleFixture

	planMu   sync.Mutex
	starts   []string
	commands map[string]*linkv1.StartAgent
	plan     func(n int, id string, start *linkv1.StartAgent) sprintSixConfig
}

// newSprintSixFixture follows newLifecycleFixture. Only the adapter and its scripts differ.
func newSprintSixFixture(t *testing.T, options lifecycleOptions) *sprintSixFixture {
	t.Helper()
	requirePostgres(t)
	f := &lifecycleFixture{upstream: new(lifecycleUpstream), gate: new(itemSevenCheckpoints),
		arrivals: make(chan *relayLeg, 256), written: make(map[string]bool)}
	s := &sprintSixFixture{lifecycleFixture: f}
	f.holds = &lifecycleHolds{legs: f.allLegs}
	serverOptions := servertest.Options{Password: fixturePassword}
	if options.server != nil {
		options.server(&serverOptions)
	}
	f.server = startPairedServer(t, serverOptions)
	f.page = f.server.Clients(t)
	f.projects = projectService(f.server)
	f.agents = lgtmv1connect.NewAgentServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.relay = startRelayWithControls(t, f.upstream.client(t, f.server.URL), relayControls{
		beforeReply: f.beforeReply,
		holdEvent:   f.holds.holdEvent,
	})
	f.collectLegs(t)

	f.opts = newClient(t, new(diagnostics))
	installVersionProbe(t, &f.opts)
	home := f.opts.Getenv("HOME")
	f.root = filepath.Join(home, "repositories")
	f.scripts = filepath.Join(home, "scripts")
	f.markers = filepath.Join(home, "markers")
	for _, dir := range []string{f.root, f.scripts, f.markers} {
		if os.Mkdir(dir, 0o700) != nil {
			t.Fatal("Could not create a private fixture folder.")
		}
	}
	f.id = join(t, f.page, f.opts, f.relay.address)
	f.db = openObserver(t, f.server)
	writeItemSevenSettings(t, f.opts.StateDir, f.root, 4)
	s.writeDescription(t, true)
	f.tools = sprintSixTools(t, f.scripts, f.gate.callback)
	if options.bufferBytes > 0 {
		f.tools.BufferBytes = options.bufferBytes
	}
	attachSprintFiveRunner(&f.opts, f.tools)
	f.log = startLifecycleAgentLog(t, f.agents)
	f.scenario = s.scenario

	// Registered before the runner, so it runs after the runner has stopped.
	t.Cleanup(func() { f.cleanupGroups(t) })
	approve(t, f.page, f.id, "Sprint six fixture")
	if options.process {
		f.proc = f.startProcess(t, options.firstHolds)
	} else {
		f.run = startRunner(t, f.opts)
	}
	f.leg = f.nextWelcomed(t, "the approved stream of the sprint six fixture")
	waitForClient(t, f.page, f.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	f.checkout, _, _ = gitCheckout(t)
	reply := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), f.checkout), f.id, f.checkout)
	f.repositoryID = reply.GetRepository().GetId()
	return s
}

// scenario writes the stand-in's configuration of each start in the order of the starts.
func (s *sprintSixFixture) scenario(id string, start *linkv1.StartAgent) []byte {
	s.planMu.Lock()
	n := len(s.starts)
	s.starts = append(s.starts, id)
	if s.commands == nil {
		s.commands = make(map[string]*linkv1.StartAgent)
	}
	s.commands[id] = start
	plan := s.plan
	s.planMu.Unlock()
	config := s.standIn(id)
	if plan != nil {
		config = plan(n, id, start)
	}
	body, err := json.Marshal(config)
	if err != nil {
		panic("the stand-in configuration cannot be encoded")
	}
	return body
}

// standIn is the default configuration of a start: a signed-in harness that offers steering,
// resume and load, opens sprintSixSession, finds it again, and answers each prompt.
func (s *sprintSixFixture) standIn(id string) sprintSixConfig {
	session := signInSession()
	return sprintSixConfig{
		Version: session.version, Journal: s.marker(id, "journal"), Marks: s.marker(id, ""),
		Steering: true, Resume: true, Load: true,
		SessionID: sprintSixSession, Sessions: []string{sprintSixSession},
		Options: session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts),
	}
}

// folder returns the folder in which the stand-in of a start opens its session: the worktree of a
// start with a worktree branch, and the checkout otherwise (see sprintFiveSessionFolder).
func (s *sprintSixFixture) folder(startID string) string {
	s.planMu.Lock()
	start := s.commands[startID]
	s.planMu.Unlock()
	if start == nil {
		return s.checkout
	}
	return sprintFiveSessionFolder(s.checkout, start, s.opts)
}

// start returns the identifier of the nth start whose configuration was written.
func (s *sprintSixFixture) start(t *testing.T, n int) string {
	t.Helper()
	var id string
	waitFor(t, sprintSixWait, fmt.Sprintf("the configuration of start %d", n+1), func() bool {
		s.planMu.Lock()
		defer s.planMu.Unlock()
		if n < len(s.starts) {
			id = s.starts[n]
		}
		return id != ""
	})
	return id
}

func (s *sprintSixFixture) release(t *testing.T, startID, name string) {
	t.Helper()
	if writeLifecycleFile(s.marker(startID, name), nil) != nil {
		t.Fatal("Could not release the stand-in.")
	}
}

// journal reads every frame that the stand-in of a start received.
func (s *sprintSixFixture) journal(t *testing.T, startID string) []sprintSixFrame {
	t.Helper()
	return readSprintSixJournal(t, s.marker(startID, "journal"))
}

func readSprintSixJournal(t *testing.T, path string) []sprintSixFrame {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal("Could not read the journal of the stand-in.")
	}
	var frames []sprintSixFrame
	for line := range bytes.Lines(data) {
		var frame sprintSixFrame
		if json.Unmarshal(line, &frame) != nil {
			t.Fatal("The journal of the stand-in holds a line that is not a frame.")
		}
		frames = append(frames, frame)
	}
	return frames
}

// sprintSixCalls keeps the frames of one method in their order.
func sprintSixCalls(frames []sprintSixFrame, method string) []sprintSixFrame {
	return slices.DeleteFunc(slices.Clone(frames), func(frame sprintSixFrame) bool { return frame.Method != method })
}

// sprintSixIndex returns the position of the first frame of a method, or -1.
func sprintSixIndex(frames []sprintSixFrame, method string) int {
	return slices.IndexFunc(frames, func(frame sprintSixFrame) bool { return frame.Method == method })
}

// writeDescription installs the description probe's configuration.
func (s *sprintSixFixture) writeDescription(t *testing.T, signedIn bool) {
	t.Helper()
	config := s.standIn("describe")
	config.SessionID, config.SignedOut, config.Journal = sprintSixDescribe, !signedIn, ""
	body, err := json.Marshal(config)
	if err != nil || writeLifecycleFile(filepath.Join(s.scripts, "describe.json"), body) != nil {
		t.Fatal("Could not write the description configuration.")
	}
}

// describe rescans the machine's harness and waits until the choice says whether it is signed in.
func (s *sprintSixFixture) describe(t *testing.T, signedIn bool) {
	t.Helper()
	s.writeDescription(t, signedIn)
	req := connect.NewRequest(&webv1.ScanRunnerHarnessesRequest{Id: s.id})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	if _, err := s.page.ScanRunnerHarnesses(t.Context(), req); err != nil {
		t.Fatalf("The protected harness rescan failed (%s).", connect.CodeOf(err))
	}
	waitFor(t, sprintSixWait, "the rescanned description of the harness", func() bool {
		ctx, cancel := fixtureContext(t, 5*time.Second)
		defer cancel()
		watch, err := s.agents.WatchHarnessChoices(ctx, connect.NewRequest(&webv1.WatchHarnessChoicesRequest{}))
		if err != nil {
			return false
		}
		defer watch.Close()
		if !watch.Receive() {
			return false
		}
		return slices.ContainsFunc(watch.Msg().GetAll().GetChoices(), func(choice *webv1.HarnessChoice) bool {
			return choice.GetRunnerId() == s.id && choice.GetHarness() == "claude" && choice.GetDescription().GetSignedIn() == signedIn
		})
	})
}

func (s *sprintSixFixture) message(t *testing.T, agentID, text string) (*webv1.SendMessageResponse, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.SendMessageRequest{AgentId: agentID, Text: text})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := s.agents.SendMessage(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return reply.Msg, nil
}

func (s *sprintSixFixture) resume(t *testing.T, agentID string, text *string) (*webv1.ResumeAgentResponse, error) {
	t.Helper()
	req := connect.NewRequest(&webv1.ResumeAgentRequest{AgentId: agentID, Text: text})
	req.Header().Set("Lgtm-Request-Key", newPairedID())
	reply, err := s.agents.ResumeAgent(t.Context(), req)
	if err != nil {
		return nil, err
	}
	return reply.Msg, nil
}

func (s *sprintSixFixture) idle(t *testing.T, agentID string) *webv1.Agent {
	t.Helper()
	return s.log.wait(t, sprintSixWait, "the lead to become idle", agentID, func(agent *webv1.Agent) bool {
		return sprintFiveIdle(agent) && agent.ActiveTurn == nil
	})
}

// item returns the first item that matches, or nil.
func sprintSixItem(items []*webv1.ThreadItem, match func(*webv1.ThreadItem) bool) *webv1.ThreadItem {
	if index := slices.IndexFunc(items, match); index >= 0 {
		return items[index]
	}
	return nil
}

// sprintSixOpening matches a project lead's opening item in its thread by the goal's part, because
// that item holds the goal and the steps of the project's phase (issue 1894).
func sprintSixOpening(goal string) func(*webv1.ThreadItem) bool {
	return func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetNumber() == item.GetTurn() && goalPart(item.GetText()) == goal
	}
}

func sprintSixUser(text string) func(*webv1.ThreadItem) bool {
	return func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER && item.GetText() == text
	}
}

func sprintSixAgentText(turn uint64, text string) func(*webv1.ThreadItem) bool {
	return func(item *webv1.ThreadItem) bool {
		return item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT && item.GetTurn() == turn &&
			strings.Contains(item.GetText(), text)
	}
}

func sprintSixNote(kind webv1.ThreadNoteKind) func(*webv1.ThreadItem) bool {
	return func(item *webv1.ThreadItem) bool { return item.GetNote().GetKind() == kind }
}

// turnsEnded counts the forwarded TurnEnded reports of one turn of an agent.
func (s *sprintSixFixture) turnsEnded(agentID string, turn uint64) int {
	count := 0
	for _, report := range s.forwarded(agentID, "turn_ended") {
		if report.turn == turn {
			count++
		}
	}
	return count
}

// The control of the stand-in drives it directly, as the runner would, and reads every
// frame it writes.

type sprintSixDriver struct {
	t      *testing.T
	stdin  io.WriteCloser
	lines  chan []byte
	done   chan struct{}
	marks  string
	next   int
	config string
}

func startSprintSixDriver(t *testing.T, standIn string, config sprintSixConfig) *sprintSixDriver {
	t.Helper()
	dir := t.TempDir()
	d := &sprintSixDriver{t: t, lines: make(chan []byte, 64), done: make(chan struct{}),
		marks: filepath.Join(dir, "mark-"), config: filepath.Join(dir, "config.json")}
	config.Marks, config.Journal = d.marks, filepath.Join(dir, "journal")
	body, err := json.Marshal(config)
	if err != nil || os.WriteFile(d.config, body, 0o600) != nil {
		t.Fatal("Could not write the configuration of the stand-in.")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cmd := exec.CommandContext(ctx, standIn, d.config)
	cmd.Dir = dir
	cmd.Env = []string{}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	d.stdin, err = cmd.StdinPipe()
	if err != nil {
		t.Fatal("Could not open the input of the stand-in.")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal("Could not open the output of the stand-in.")
	}
	if cmd.Start() != nil {
		t.Fatal("Could not start the stand-in.")
	}
	go func() {
		defer close(d.done)
		reader := bufio.NewReaderSize(stdout, 1<<20)
		for {
			line, err := reader.ReadBytes('\n')
			if len(line) > 0 {
				select {
				case d.lines <- line:
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				_ = cmd.Wait()
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = d.stdin.Close()
		select {
		case <-d.done:
		case <-time.After(fixtureWait(t, 10*time.Second)):
			t.Error("The stand-in did not exit when its input closed.")
		}
		cancel()
		<-d.done
	})
	return d
}

// send writes one request and returns its identifier.
func (d *sprintSixDriver) send(method string, params any) int {
	d.t.Helper()
	d.next++
	d.notify(map[string]any{"jsonrpc": "2.0", "id": d.next, "method": method, "params": params})
	return d.next
}

func (d *sprintSixDriver) notify(frame map[string]any) {
	d.t.Helper()
	body, err := json.Marshal(frame)
	if err != nil {
		d.t.Fatal("Could not encode a frame for the stand-in.")
	}
	if _, err := d.stdin.Write(append(body, '\n')); err != nil {
		d.t.Fatal("Could not write a frame to the stand-in.")
	}
}

type sprintSixOutput struct {
	raw    []byte
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code int `json:"code"`
	} `json:"error"`
	Params struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind       string `json:"sessionUpdate"`
			ToolCallID string `json:"toolCallId"`
			Kind2      string `json:"kind"`
			Status     string `json:"status"`
			Content    json.RawMessage
		} `json:"update"`
	} `json:"params"`
}

func (d *sprintSixDriver) read() sprintSixOutput {
	d.t.Helper()
	line := receive(d.t, d.lines, "the next frame of the stand-in")
	output := sprintSixOutput{raw: line}
	if json.Unmarshal(line, &output) != nil {
		d.t.Fatal("The stand-in wrote a line that is not a frame.")
	}
	return output
}

// reply reads the next frame and requires it to answer the request id.
func (d *sprintSixDriver) reply(id int) sprintSixOutput {
	d.t.Helper()
	output := d.read()
	if output.ID == nil || *output.ID != id || output.Method != "" {
		d.t.Fatalf("The stand-in did not answer request %d next.", id)
	}
	return output
}

func (d *sprintSixDriver) result(id int, into any) {
	d.t.Helper()
	output := d.reply(id)
	if output.Error != nil || json.Unmarshal(output.Result, into) != nil {
		d.t.Fatalf("The stand-in did not answer request %d with a result.", id)
	}
}

func (d *sprintSixDriver) failure(id int) int {
	d.t.Helper()
	output := d.reply(id)
	if output.Error == nil {
		d.t.Fatalf("The stand-in answered request %d without an error.", id)
	}
	return output.Error.Code
}

// chunk reads the next frame and requires it to be an answer chunk with the given text.
func (d *sprintSixDriver) chunk(text string) {
	d.t.Helper()
	output := d.read()
	prefix := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":` + jsonText(d.t, sprintSixSession) +
		`,"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + jsonText(d.t, text) + `}}}}`
	if strings.TrimSpace(string(output.raw)) != prefix {
		d.t.Fatalf("The stand-in did not write the ordered answer chunk %q.", text)
	}
}

func (d *sprintSixDriver) open(t *testing.T) {
	t.Helper()
	var opened struct {
		SessionID string `json:"sessionId"`
	}
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	d.result(d.send("session/new", sprintFiveSessionNew("/fixture/checkout")), &opened)
	if opened.SessionID != sprintSixSession {
		t.Fatal("The stand-in did not open its configured session.")
	}
}

func (d *sprintSixDriver) prompt(text string) int {
	return d.send("session/prompt", map[string]any{"sessionId": sprintSixSession,
		"prompt": []map[string]string{{"type": "text", "text": text}}})
}

func (d *sprintSixDriver) steer(text string, optIn bool) int {
	params := map[string]any{"sessionId": sprintSixSession, "prompt": []map[string]string{{"type": "text", "text": text}}}
	if optIn {
		params["_meta"] = map[string]any{"steering": map[string]string{"idleBehavior": "promptRequired"}}
	}
	return d.send("_session/steering", params)
}

// startReport reads the start report that follows a prompt of a session that asked for it.
func (d *sprintSixDriver) startReport(t *testing.T) {
	t.Helper()
	output := d.read()
	var report struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if json.Unmarshal(output.raw, &report) != nil {
		t.Fatal("The start report is not a frame.")
	}
	requireSprintFiveRawStartReport(t, report.Method, report.Params, sprintSixSession, "/fixture/checkout")
}

func (d *sprintSixDriver) waitMark(name string) {
	d.t.Helper()
	waitFor(d.t, 10*time.Second, "the stand-in to write "+name, func() bool {
		_, err := os.Stat(d.marks + name)
		return err == nil
	})
}

func (d *sprintSixDriver) stopReason(id int) string {
	d.t.Helper()
	var result struct {
		StopReason string `json:"stopReason"`
	}
	d.result(id, &result)
	return result.StopReason
}

func jsonText(t *testing.T, value string) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal("Could not encode a text.")
	}
	return string(encoded)
}

func sprintSixControlConfig() sprintSixConfig {
	session := itemSevenSmallSession()
	return sprintSixConfig{Version: session.version, Steering: true, Resume: true, Load: true,
		SessionID: sprintSixSession, Sessions: []string{sprintSixSession},
		Options: session.config(session.modes[0].id, session.models[0].id, session.efforts[0].id, session.efforts)}
}

// TestSprintSixStandIn proves the stand-in's own behaviour, so that a paired check that fails
// names the product and not the stand-in. It needs no database.
func TestSprintSixStandIn(t *testing.T) {
	t.Parallel()
	standIn := buildSprintSixStandIn(t, t.TempDir())
	t.Run("Steering", parallel(func(t *testing.T) { testSprintSixStandInSteering(t, standIn) }))
	t.Run("EndOnSteer", parallel(func(t *testing.T) { testSprintSixStandInEndOnSteer(t, standIn) }))
	t.Run("ResumeAndLoad", parallel(func(t *testing.T) { testSprintSixStandInSessions(t, standIn) }))
	t.Run("ToolOutput", parallel(func(t *testing.T) { testSprintSixStandInTool(t, standIn) }))
}

func testSprintSixStandInSteering(t *testing.T, standIn string) {
	config := sprintSixControlConfig()
	config.Turns = [][]sprintSixAction{{{Text: "first"}, {Mark: "first"}, {Steered: 1}, {Echo: "heard: "}}, {{Wait: "never"}}}
	d := startSprintSixDriver(t, standIn, config)
	var initialized struct {
		Meta struct {
			Steering struct {
				Supported bool `json:"supported"`
			} `json:"steering"`
		} `json:"_meta"`
		Capabilities struct {
			Load     bool `json:"loadSession"`
			Sessions struct {
				Resume *struct{} `json:"resume"`
			} `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), &initialized)
	if !initialized.Meta.Steering.Supported || !initialized.Capabilities.Load || initialized.Capabilities.Sessions.Resume == nil {
		t.Fatal("The stand-in did not advertise steering, load and resume.")
	}
	d.result(d.send("session/new", sprintFiveSessionNew("/fixture/checkout")), new(json.RawMessage))
	first := d.prompt("goal")
	d.startReport(t)
	d.chunk("first")
	d.waitMark("first")
	var steered struct {
		Outcome string `json:"outcome"`
	}
	d.result(d.steer("a steering message", true), &steered)
	if steered.Outcome != "injected" {
		t.Fatal("The stand-in did not take the message into its running turn.")
	}
	d.chunk("heard: a steering message")
	if d.stopReason(first) != "end_turn" {
		t.Fatal("The steered turn did not end once.")
	}
	// A cancellation ends the waiting turn as cancelled.
	second := d.prompt("second")
	d.startReport(t)
	d.notify(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]string{"sessionId": sprintSixSession}})
	if d.stopReason(second) != "cancelled" {
		t.Fatal("The cancelled turn did not end as cancelled.")
	}
	journal := readSprintSixJournal(t, filepath.Join(filepath.Dir(d.marks), "journal"))
	journal = slices.DeleteFunc(journal, func(frame sprintSixFrame) bool { return frame.Sent })
	methods := make([]string, 0, len(journal))
	for _, frame := range journal {
		methods = append(methods, frame.Method)
	}
	want := []string{"initialize", "session/new", "session/prompt", "_session/steering", "session/prompt", "session/cancel"}
	if !slices.Equal(methods, want) || journal[3].text(t) != "a steering message" {
		t.Fatalf("The journal holds %v, want %v with the steering text.", methods, want)
	}
}

func testSprintSixStandInEndOnSteer(t *testing.T, standIn string) {
	config := sprintSixControlConfig()
	config.Turns = [][]sprintSixAction{{{Mark: "waiting"}, {EndOnSteer: true}}}
	d := startSprintSixDriver(t, standIn, config)
	d.open(t)
	first := d.prompt("goal")
	d.startReport(t)
	d.waitMark("waiting")
	steer := d.steer("late message", true)
	// The turn ends before the steering request is answered.
	if d.stopReason(first) != "end_turn" {
		t.Fatal("The turn did not end at the steering request.")
	}
	var outcome struct {
		Outcome string `json:"outcome"`
		Reason  string `json:"reason"`
	}
	d.result(steer, &outcome)
	if outcome.Outcome != "promptRequired" || outcome.Reason != "noRunningTurn" {
		t.Fatal("The late steering request was not answered that a prompt is required.")
	}
	// The message then begins its own turn with the default answer.
	late := d.prompt("late message")
	d.startReport(t)
	d.chunk(sprintSixAnswer + "late message")
	if d.stopReason(late) != "end_turn" {
		t.Fatal("The late message's turn did not end.")
	}
	d.result(d.steer("idle message", true), &outcome)
	if outcome.Outcome != "promptRequired" {
		t.Fatal("An idle steering request with the option was not answered that a prompt is required.")
	}
	if d.failure(d.steer("idle message", false)) != -32602 {
		t.Fatal("An idle steering request without the option was not refused.")
	}
}

func testSprintSixStandInSessions(t *testing.T, standIn string) {
	config := sprintSixControlConfig()
	config.Steering, config.Resume, config.Replay = false, false, []string{"replayed answer"}
	d := startSprintSixDriver(t, standIn, config)
	var initialized struct {
		Meta         json.RawMessage `json:"_meta"`
		Capabilities struct {
			Sessions json.RawMessage `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	d.result(d.send("initialize", map[string]any{"protocolVersion": 1}), &initialized)
	if initialized.Meta != nil || initialized.Capabilities.Sessions != nil {
		t.Fatal("The stand-in advertised steering or resume that its configuration turned off.")
	}
	load := map[string]any{"sessionId": sprintSixSession, "cwd": "/fixture/checkout", "mcpServers": []any{}}
	if d.failure(d.send("session/resume", load)) != -32601 {
		t.Fatal("The stand-in answered a resume that it does not offer.")
	}
	id := d.send("session/load", load)
	d.chunk("replayed answer")
	var loaded struct {
		Options []json.RawMessage `json:"configOptions"`
	}
	d.result(id, &loaded)
	if len(loaded.Options) != 3 {
		t.Fatal("The load did not answer with the session's options after its replay.")
	}
	missing := map[string]any{"sessionId": "another-session", "cwd": "/fixture/checkout", "mcpServers": []any{}}
	if d.failure(d.send("session/load", missing)) != -32002 {
		t.Fatal("The stand-in loaded a session that it does not know.")
	}
	if d.failure(d.steer("message", true)) != -32601 {
		t.Fatal("The stand-in answered a steering request that it does not offer.")
	}
	// Resume is answered when offered.
	config.Resume, config.Load = true, false
	r := startSprintSixDriver(t, standIn, config)
	r.result(r.send("initialize", map[string]any{"protocolVersion": 1}), new(json.RawMessage))
	r.result(r.send("session/resume", load), &loaded)
	if r.failure(r.send("session/resume", missing)) != -32002 {
		t.Fatal("The stand-in resumed a session that it does not know.")
	}
	// A prompt must name the session that the stand-in opened, so a check of a resume cannot pass
	// when the runner prompts another session.
	other := map[string]any{"sessionId": "another-session", "prompt": []map[string]string{{"type": "text", "text": "hello"}}}
	if r.failure(r.send("session/prompt", other)) != -32002 {
		t.Fatal("The stand-in answered a prompt for a session that it has not opened.")
	}
}

func testSprintSixStandInTool(t *testing.T, standIn string) {
	dir := t.TempDir()
	output := strings.Repeat("0123456789abcdef", 300<<6)
	path := filepath.Join(dir, "output")
	if os.WriteFile(path, []byte(output), 0o600) != nil {
		t.Fatal("Could not write the long output.")
	}
	config := sprintSixControlConfig()
	config.Turns = [][]sprintSixAction{{
		{Tool: &sprintSixTool{ID: "call-1", Kind: "execute", Title: "Run it", Command: "run --long", OutputFile: path}},
		{Tools: 2},
	}}
	d := startSprintSixDriver(t, standIn, config)
	d.open(t)
	id := d.prompt("goal")
	d.startReport(t)
	started := d.read()
	if started.Params.Update.Kind != "tool_call" || started.Params.Update.Kind2 != "execute" ||
		!bytes.Contains(started.raw, []byte(`"rawInput":{"command":"run --long"}`)) {
		t.Fatal("The stand-in did not start the command's tool call.")
	}
	ended := d.read()
	head := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":` + jsonText(t, sprintSixSession) +
		`,"update":{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"completed","content":`
	whole := head + `[{"type":"content","content":{"type":"text","text":` + jsonText(t, "```console\n"+output+"\n```") + `}}]}}}`
	if strings.TrimSpace(string(ended.raw)) != whole {
		t.Fatal("The stand-in did not end the tool call with its whole fenced output after the small fields.")
	}
	for n := 1; n <= 2; n++ {
		bulk := d.read()
		if bulk.Params.Update.Kind != "tool_call" || bulk.Params.Update.Status != "completed" ||
			bulk.Params.Update.ToolCallID != fmt.Sprintf("bulk-%05d", n) {
			t.Fatal("The stand-in did not write its small tool calls in order.")
		}
	}
	if d.stopReason(id) != "end_turn" {
		t.Fatal("The tool turn did not end.")
	}
}
