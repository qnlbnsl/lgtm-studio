package linktest

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/servertest"
)

// The paired checks C1 to C6 of stage 2, part 9, sprint C: terminals. They run the real server,
// the real client with its terminal keepers, real shells under pseudo-terminals and a real
// PostgreSQL database. The test plays the pages: it calls TerminalService as the website does.
// The browser half of each check is in src/frontend/e2e/terminals.spec.ts.

const (
	restCCols, restCRows = 100, 30
	// restCMarker is typed into the shells of C1 and C3, and is shown by them. C4 looks for it in
	// every table and every log line.
	restCMarker = "zq4c4"
	// restCIdle is the controlled clock of a terminal without a page (production five minutes).
	restCIdle = 1500 * time.Millisecond
	restCWait = 20 * time.Second
)

type restCFixture struct {
	*restAFixture
	terminals lgtmv1connect.TerminalServiceClient
	settings  lgtmv1connect.SettingsServiceClient
	clientLog *diagnostics
	serverLog *restCLog
}

// newRestCFixture is the fixture of sprint A with scripted agents, a server log that the test
// keeps, and an optional idle limit of terminals. The scripted runner builds the real client
// program, which runs the terminal keepers.
func newRestCFixture(t *testing.T, idle time.Duration, shell ...string) *restCFixture {
	t.Helper()
	requirePostgres(t)
	serverLog := new(restCLog)
	options := servertest.Options{Password: fixturePassword, Log: serverLog}
	options.Limits.TerminalIdle = idle
	life := &lifecycleFixture{arrivals: make(chan *relayLeg, 16), written: make(map[string]bool)}
	life.server = servertest.Start(t, options)
	life.page = life.server.Clients(t)
	life.projects = projectService(life.server)
	httpClient := copyProjectHTTPClient(life.server.HTTPClient)
	life.agents = lgtmv1connect.NewAgentServiceClient(httpClient, life.server.URL)
	wire := startRestCRelay(t, life.server.Link(), life.beforeReply)
	life.relay = wire.relay
	life.collectLegs(t)
	clientLog := new(diagnostics)
	clientLog.marker = restCMarker
	life.opts = newClient(t, clientLog)
	life.id = join(t, life.page, life.opts, wire.address)
	home := life.opts.Getenv("HOME")
	life.root = filepath.Join(home, "repositories")
	if err := os.Mkdir(life.root, 0o700); err != nil {
		t.Fatal(err)
	}
	writeItemSevenSettings(t, life.opts.StateDir, life.root, 4)
	seven := &sprintSevenFixture{sprintSixFixture: &sprintSixFixture{lifecycleFixture: life},
		startCommands: make(map[string]*linkv1.StartAgent)}
	installVersionProbe(t, &life.opts)
	life.scripts = filepath.Join(home, "scripts")
	life.markers = filepath.Join(home, "markers")
	for _, dir := range []string{life.scripts, life.markers} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	seven.writeDescription(t, true)
	life.tools = sprintSixTools(t, life.scripts, nil)
	attachSprintFiveRunner(&life.opts, life.tools)
	life.scenario = seven.scenario
	life.log = startLifecycleAgentLog(t, life.agents)
	t.Cleanup(func() { life.cleanupGroups(t) })
	life.db = openObserver(t, life.server)
	// The shells inherit the client's process environment. A plain /bin/sh with the client's
	// disposable home keeps the owner's own shell files out of the checks. The tools above were
	// built before, so the Go build cache keeps its home.
	t.Setenv("SHELL", "/bin/sh")
	t.Setenv("HOME", home)
	t.Setenv("ENV", "")
	t.Setenv("LESS", "")
	if len(shell) > 0 {
		t.Setenv("SHELL", shell[0])
		if err := os.WriteFile(filepath.Join(home, ".bash_profile"), []byte("PS1='g11-shell$ '\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The client stops when the check's context ends, before any cleanup could close a terminal
	// through it, and a keeper without a client keeps its shell for an hour. This cleanup ends the
	// keepers after the client stopped.
	t.Cleanup(func() { restCEndKeepers(life.opts.StateDir) })
	approve(t, life.page, life.id, "Terminals machine")
	life.run = startClient(t, life.opts)
	life.leg = life.nextWelcomed(t, "the terminals machine's Welcome")
	terminalHTTP := *life.server.HTTPClient
	// An attachment lives as long as its page, so the client of the pages has no time limit.
	terminalHTTP.Timeout = 0
	f := &restCFixture{
		restAFixture: &restAFixture{
			sprintSevenFixture: seven, wire: wire,
			files: lgtmv1connect.NewFileServiceClient(httpClient, life.server.URL),
			git:   lgtmv1connect.NewGitServiceClient(httpClient, life.server.URL),
			work: &partThreeBFixture{partThreeAFixture: &partThreeAFixture{sprintSevenFixture: seven,
				work: lgtmv1connect.NewWorkServiceClient(httpClient, life.server.URL)}},
		},
		terminals: lgtmv1connect.NewTerminalServiceClient(&terminalHTTP, life.server.URL),
		settings:  restBSettings(life.server),
		clientLog: clientLog,
		serverLog: serverLog,
	}
	f.waitService(t)
	waitForClient(t, life.page, life.id, webv1.ClientState_CLIENT_STATE_ONLINE)
	checkout, _, _ := gitCheckout(t)
	life.checkout = filepath.Join(life.root, "checkout")
	if err := os.Rename(checkout, life.checkout); err != nil {
		t.Fatal(err)
	}
	sprintSevenGit(t, life.checkout, "config", "user.name", "Fixture")
	sprintSevenGit(t, life.checkout, "config", "user.email", "fixture@example.invalid")
	reply := f.addCheckout(t, life.checkout)
	life.repositoryID = reply.GetRepository().GetId()
	f.main = &webv1.CheckoutRef{Place: &webv1.CheckoutRef_FolderId{FolderId: reply.GetFolder().GetId()}}
	return f
}

func (f *restCFixture) setTerminals(t *testing.T, on bool) {
	t.Helper()
	next := proto.Clone(restBReadSettings(t, f.settings)).(*webv1.ServiceSettings)
	next.TerminalsEnabled = on
	if saved := restBSave(t, f.settings, next); saved.GetTerminalsEnabled() != on {
		t.Fatalf("The saved settings hold terminals_enabled %v, want %v.", saved.GetTerminalsEnabled(), on)
	}
}

func (f *restCFixture) open(t *testing.T, place *webv1.TerminalPlace, name string) (*webv1.Terminal, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), restCWait)
	defer cancel()
	reply, err := f.terminals.OpenTerminal(ctx, s1RepoKeyed(&webv1.OpenTerminalRequest{
		Place: place, Name: name, Cols: restCCols, Rows: restCRows}))
	if err != nil {
		return nil, err
	}
	return reply.Msg.GetTerminal(), nil
}

func (f *restCFixture) mustOpen(t *testing.T, place *webv1.TerminalPlace, name string) *webv1.Terminal {
	t.Helper()
	terminal, err := f.open(t, place, name)
	if err != nil {
		t.Fatalf("Could not open a terminal: %v.", err)
	}
	if terminal.GetId() == "" || terminal.GetState() != webv1.TerminalState_TERMINAL_STATE_OPEN {
		t.Fatalf("OpenTerminal returned %v, want an open terminal.", terminal)
	}
	return terminal
}

func (f *restCFixture) list(t *testing.T) []*webv1.Terminal {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	watch, err := f.terminals.WatchTerminals(ctx, connect.NewRequest(&webv1.WatchTerminalsRequest{}))
	if err != nil {
		return nil
	}
	defer watch.Close()
	if !watch.Receive() {
		return nil
	}
	return watch.Msg().GetAll().GetTerminals()
}

func (f *restCFixture) find(t *testing.T, id string) *webv1.Terminal {
	t.Helper()
	for _, terminal := range f.list(t) {
		if terminal.GetId() == id {
			return terminal
		}
	}
	return nil
}

func (f *restCFixture) waitState(t *testing.T, id string, state webv1.TerminalState, what string) *webv1.Terminal {
	t.Helper()
	var found *webv1.Terminal
	waitFor(t, restCWait, what, func() bool {
		found = f.find(t, id)
		return found.GetState() == state
	})
	return found
}

func (f *restCFixture) close(t *testing.T, id string) {
	t.Helper()
	if _, err := f.terminals.CloseTerminal(t.Context(), s1RepoKeyed(&webv1.CloseTerminalRequest{TerminalId: id})); err != nil {
		t.Errorf("Could not close terminal %s: %v.", id, err)
	}
}

// restCRelay is the relay of sprint A with a service stream that a check can cut while a
// terminal's long call is quiet. The relay of sprint A reads the server in its handler, and that
// read does not end when the relay's context ends, so its cut waits for the next frame of the
// server. Here the handler returns at once, which ends the client's service stream.
type restCRelay struct{ *restARelay }

func startRestCRelay(t *testing.T, upstream linkv1connect.LinkServiceClient, beforeReply func(context.Context, *linkv1.OpenResponse) bool) *restARelay {
	t.Helper()
	r := &restARelay{
		relay: &relay{upstream: upstream, controls: relayControls{beforeReply: beforeReply},
			joins: make(chan joinReceipt, 8), legs: make(chan *relayLeg, 16)},
		ready: make(chan context.CancelFunc, 16),
	}
	_, handler := linkv1connect.NewLinkServiceHandler(restCRelay{r})
	listener := httptest.NewUnstartedServer(handler)
	listener.Config.Protocols = new(http.Protocols)
	listener.Config.Protocols.SetUnencryptedHTTP2(true)
	listener.Start()
	r.address = listener.URL
	t.Cleanup(func() {
		r.mu.Lock()
		r.closing = true
		r.mu.Unlock()
		listener.Close()
		r.workers.Wait()
	})
	return r
}

func (r restCRelay) Serve(ctx context.Context, down *connect.BidiStream[linkv1.ServeRequest, linkv1.ServeResponse]) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	up := r.upstream.Serve(ctx)
	up.RequestHeader().Set("Lgtm-Link-Token", down.RequestHeader().Get("Lgtm-Link-Token"))
	// The client's frames go up until the client's stream ends, which the handler's return
	// causes. Closing the request lets the server's side end too.
	go func() {
		defer up.CloseRequest()
		for {
			frame, err := down.Receive()
			if err != nil {
				cancel()
				return
			}
			if err := up.Send(frame); err != nil {
				cancel()
				return
			}
		}
	}()
	frames := make(chan *linkv1.ServeResponse)
	failed := make(chan error, 1)
	go func() {
		for {
			frame, err := up.Receive()
			if err != nil {
				_ = up.CloseResponse()
				failed <- err
				return
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-failed:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case frame := <-frames:
			if err := down.Send(frame); err != nil {
				return err
			}
			if frame.GetReady() != nil {
				select {
				case r.ready <- cancel:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
	}
}

// dropService cuts the service stream and waits for the client's next one.
func (f *restCFixture) dropService(t *testing.T) {
	t.Helper()
	f.cutService()
	f.cutService = receive(t, f.wire.ready, "the service stream after it dropped")
}

func restCProject(project string) *webv1.TerminalPlace {
	return &webv1.TerminalPlace{Place: &webv1.TerminalPlace_ProjectId{ProjectId: project}}
}

func restCRepository(repository string) *webv1.TerminalPlace {
	return &webv1.TerminalPlace{Place: &webv1.TerminalPlace_RepositoryId{RepositoryId: repository}}
}

// restCEndKeepers ends the terminal keepers that the client of stateDir left, by their records.
func restCEndKeepers(stateDir string) {
	records, _ := filepath.Glob(filepath.Join(stateDir, "terminals", "*.json"))
	for _, path := range records {
		var record struct {
			PID int `json:"pid"`
		}
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &record) != nil || record.PID <= 1 {
			continue
		}
		command, err := os.ReadFile("/proc/" + strconv.Itoa(record.PID) + "/cmdline")
		if err != nil || !strings.Contains(string(command), "terminal-keeper") {
			continue
		}
		_ = syscall.Kill(record.PID, syscall.SIGKILL)
	}
}

// restCLog keeps every byte that the server logged.
type restCLog struct {
	mu   sync.Mutex
	data []byte
}

func (l *restCLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.data = append(l.data, p...)
	return len(p), nil
}

func (l *restCLog) contains(text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(string(l.data), text)
}

// restCPage is one page of the website attached to one terminal.
type restCPage struct {
	f        *restCFixture
	terminal string
	mu       sync.Mutex
	out      []byte
	next     uint64
	attachID string
	holds    bool
	gap      bool
	end      *webv1.TerminalEnd
	sequence uint64
	cancel   context.CancelFunc
	done     chan struct{}
	failure  error
}

func (f *restCFixture) attach(t *testing.T, terminal string) *restCPage {
	t.Helper()
	p := &restCPage{f: f, terminal: terminal}
	p.connect(t)
	t.Cleanup(p.leave)
	return p
}

// restCFirstFrame is the deadline of an attachment's first frame.
const restCFirstFrame = 10 * time.Second

// connect attaches from the offset that the page reached, as the website does after a break.
// After a restart of the server, the attachment waits until the machine connected again.
func (p *restCPage) connect(t *testing.T) {
	t.Helper()
	var last error
	waitFor(t, 45*time.Second, "the page to attach to the terminal", func() bool {
		p.mu.Lock()
		offset := p.next
		p.mu.Unlock()
		// The stream belongs to the test, and its first frame has a deadline of its own, so that a
		// server that keeps a silent stream open does not hold the wait beyond its limit.
		ctx, cancel := context.WithCancel(t.Context())
		silent := time.AfterFunc(restCFirstFrame, cancel)
		stream, err := p.f.terminals.AttachTerminal(ctx, connect.NewRequest(&webv1.AttachTerminalRequest{
			TerminalId: p.terminal, Offset: offset}))
		received := err == nil && stream.Receive()
		if !silent.Stop() {
			received = false
		}
		if received && stream.Msg().GetAttached() != nil {
			attached := stream.Msg().GetAttached()
			p.mu.Lock()
			p.attachID, p.holds, p.sequence, p.failure = attached.GetAttachId(), attached.GetHoldsInput(), 0, nil
			if attached.GetOldestOffset() > p.next {
				p.gap, p.next = true, attached.GetOldestOffset()
			}
			p.cancel, p.done = cancel, make(chan struct{})
			p.mu.Unlock()
			go p.read(stream, p.done)
			return true
		}
		if err == nil {
			err = stream.Err()
			stream.Close()
		}
		last = err
		cancel()
		return false
	})
	if last != nil {
		t.Logf("The page attached after a refusal: %v.", last)
	}
}

func (p *restCPage) read(stream *connect.ServerStreamForClient[webv1.AttachTerminalResponse], done chan struct{}) {
	defer close(done)
	defer stream.Close()
	for stream.Receive() {
		p.mu.Lock()
		switch change := stream.Msg().GetChange().(type) {
		case *webv1.AttachTerminalResponse_Output:
			offset, data := change.Output.GetOffset(), change.Output.GetData()
			if offset > p.next {
				p.gap, p.next = true, offset
			}
			if skip := p.next - offset; skip >= uint64(len(data)) {
				data = nil
			} else {
				data = data[skip:]
			}
			p.out = append(p.out, data...)
			p.next += uint64(len(data))
		case *webv1.AttachTerminalResponse_HoldsInput:
			p.holds = change.HoldsInput
		case *webv1.AttachTerminalResponse_End:
			p.end = change.End
		}
		p.mu.Unlock()
	}
	p.mu.Lock()
	p.failure = stream.Err()
	p.mu.Unlock()
}

func (p *restCPage) leave() {
	p.mu.Lock()
	cancel, done := p.cancel, p.done
	p.mu.Unlock()
	if cancel != nil {
		cancel()
		<-done
	}
}

// reload is a fresh page of the same terminal: it attaches from offset 0.
func (p *restCPage) reload(t *testing.T) *restCPage {
	t.Helper()
	p.leave()
	return p.f.attach(t, p.terminal)
}

func (p *restCPage) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return string(p.out)
}

func (p *restCPage) holdsInput() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.holds
}

func (p *restCPage) ended() (*webv1.TerminalEnd, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.done:
		return p.end, true
	default:
		return p.end, false
	}
}

func (p *restCPage) wait(t *testing.T, text, what string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), restCWait)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for !strings.Contains(p.output(), text) {
		select {
		case <-ctx.Done():
			out := p.output()
			t.Fatalf("Timed out waiting for %s (%q). The page shows the last bytes %q.", what, text, out[max(0, len(out)-400):])
		case <-ticker.C:
		}
	}
}

// write sends input as the page does. A refused input keeps its sequence for the next one.
func (p *restCPage) write(t *testing.T, data string) error {
	t.Helper()
	p.mu.Lock()
	sequence, attachID := p.sequence+1, p.attachID
	p.mu.Unlock()
	_, err := p.f.terminals.WriteTerminal(t.Context(), connect.NewRequest(&webv1.WriteTerminalRequest{
		TerminalId: p.terminal, AttachId: attachID, Sequence: sequence, Data: []byte(data)}))
	if err == nil {
		p.mu.Lock()
		if p.attachID == attachID {
			p.sequence = sequence
		}
		p.mu.Unlock()
	}
	return err
}

// typeLine writes input, and retries while the machine is reconnecting.
func (p *restCPage) typeLine(t *testing.T, line string) {
	t.Helper()
	var err error
	waitFor(t, restCWait, "the terminal to take the input", func() bool {
		err = p.write(t, line)
		return connect.CodeOf(err) != connect.CodeUnavailable
	})
	if err != nil {
		t.Fatalf("The input %q was refused: %v.", line, err)
	}
}

func (p *restCPage) prompt(t *testing.T) {
	t.Helper()
	p.wait(t, "$ ", "the shell's prompt")
}

// C1: a real shell, and the switch of Settings → Remote access.
// It starts a scripted lead and builds the fixture executables, which can exceed 20 seconds on a
// loaded host.
func TestStageTwoRestC1RealShell(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newRestCFixture(t, 0)
	_, project, worktree := f.lead(t, "Work in a terminal.")
	worktree, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		t.Fatal(err)
	}

	_, err = f.open(t, restCProject(project), "")
	restARequireError(t, err, connect.CodeFailedPrecondition, "Terminals are turned off in Settings.")
	if len(f.list(t)) != 0 {
		t.Error("A refused open left a terminal in the list.")
	}

	f.setTerminals(t, true)
	terminal := f.mustOpen(t, restCProject(project), "")
	if terminal.GetName() != "Terminal 1" || terminal.GetClientId() != f.id || terminal.GetPlace().GetProjectId() != project {
		t.Errorf("The first terminal is %v, want Terminal 1 of the project on the machine.", terminal)
	}
	page := f.attach(t, terminal.GetId())
	if !page.holdsInput() {
		t.Error("The first page does not hold the input.")
	}
	page.prompt(t)

	page.typeLine(t, "printf 'c1-%s:%s\\n' "+restCMarker+"typed \"$TERM/$COLORTERM\"\r")
	page.wait(t, "c1-"+restCMarker+"typed:xterm-256color/truecolor", "printf in the shell")
	page.typeLine(t, "cd subfolder && printf 'c1-pwd:%s\\n' \"$(pwd -P)\"\r")
	page.wait(t, "c1-pwd:"+filepath.Join(worktree, "subfolder"), "cd into the lead's worktree")
	page.typeLine(t, "GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null git status --branch --porcelain=v1 && printf 'c1-%s\\n' git-done\r")
	page.wait(t, "c1-git-done", "git status")
	if !strings.Contains(page.output(), "## ") {
		t.Error("git status printed no branch line.")
	}

	// A full-screen program switches to the alternate screen and back.
	page.typeLine(t, "less tracked\r")
	page.wait(t, "\x1b[?1049h", "less to open the alternate screen")
	page.typeLine(t, "q")
	page.wait(t, "\x1b[?1049l", "less to leave the alternate screen")

	// Control and C stops a foreground command: the next line runs long before sleep would end.
	page.typeLine(t, "sleep 100\r")
	time.Sleep(300 * time.Millisecond)
	page.typeLine(t, "\x03")
	page.typeLine(t, "printf 'c1-%s\\n' after-interrupt\r")
	page.wait(t, "c1-after-interrupt", "the prompt after Control and C")

	f.setTerminals(t, false)
	f.waitState(t, terminal.GetId(), webv1.TerminalState_TERMINAL_STATE_ENDED, "the terminal to end when terminals are turned off")
	waitFor(t, restCWait, "the page to receive the end", func() bool {
		end, done := page.ended()
		return done && end != nil
	})
	_, err = f.open(t, restCProject(project), "")
	restARequireError(t, err, connect.CodeFailedPrecondition, "Terminals are turned off in Settings.")

	t.Run("C4NothingStored", func(t *testing.T) {
		// Serial. The parent changes the process environment.
		f.requireNothingStored(t)
	})
}

// C2: several terminals in different places, names, a close and the limit of 8 on a machine.
// It starts a scripted lead and eight shells, which can exceed 20 seconds on a loaded host.
func TestStageTwoRestC2Sessions(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newRestCFixture(t, 0)
	_, project, worktree := f.lead(t, "Work in several terminals.")
	f.setTerminals(t, true)

	main := &webv1.TerminalPlace{Place: &webv1.TerminalPlace_ProjectId{ProjectId: project}, Checkout: f.main}
	machine := &webv1.TerminalPlace{Place: &webv1.TerminalPlace_ClientId{ClientId: f.id}}
	opened := []*webv1.Terminal{
		f.mustOpen(t, restCProject(project), ""),
		f.mustOpen(t, main, ""),
		f.mustOpen(t, machine, "Machine shell"),
	}
	if opened[0].GetName() != "Terminal 1" || opened[1].GetName() != "Terminal 2" || opened[2].GetName() != "Machine shell" {
		t.Errorf("The terminals are named %q, %q and %q, want Terminal 1, Terminal 2 and Machine shell.",
			opened[0].GetName(), opened[1].GetName(), opened[2].GetName())
	}
	// Switching between terminals attaches the page to each one. Each shell runs in its folder.
	folders := []string{worktree, f.checkout, f.root}
	for i, terminal := range opened {
		page := f.attach(t, terminal.GetId())
		page.prompt(t)
		page.typeLine(t, "printf 'c2-pwd:%s:\\n' \"$(pwd -P)\"\r")
		want, err := filepath.EvalSymlinks(folders[i])
		if err != nil {
			t.Fatal(err)
		}
		page.wait(t, "c2-pwd:"+want+":", "the shell of "+terminal.GetName()+" in its folder")
		page.leave()
	}

	renamed, err := f.terminals.RenameTerminal(t.Context(), s1RepoKeyed(&webv1.RenameTerminalRequest{
		TerminalId: opened[1].GetId(), Name: "Main checkout"}))
	if err != nil || renamed.Msg.GetTerminal().GetName() != "Main checkout" {
		t.Errorf("RenameTerminal returned %v, %v, want the name Main checkout.", renamed, err)
	}
	if got := f.find(t, opened[1].GetId()).GetName(); got != "Main checkout" {
		t.Errorf("The list names the renamed terminal %q.", got)
	}

	watching := f.attach(t, opened[0].GetId())
	f.close(t, opened[0].GetId())
	f.waitState(t, opened[0].GetId(), webv1.TerminalState_TERMINAL_STATE_ENDED, "the closed terminal to end")
	waitFor(t, restCWait, "the page of the closed terminal to receive the end", func() bool {
		end, done := watching.ended()
		return done && end != nil
	})
	if f.find(t, opened[1].GetId()).GetState() != webv1.TerminalState_TERMINAL_STATE_OPEN {
		t.Error("Closing one terminal ended another.")
	}

	// Two terminals are open. Six more make eight on the machine, and a ninth is refused.
	for range 6 {
		f.mustOpen(t, restCRepository(f.repositoryID), "")
	}
	_, err = f.open(t, restCRepository(f.repositoryID), "")
	restARequireError(t, err, connect.CodeResourceExhausted, "")
	open := 0
	for _, terminal := range f.list(t) {
		if terminal.GetState() == webv1.TerminalState_TERMINAL_STATE_OPEN {
			open++
		}
	}
	if open != 8 {
		t.Errorf("The list holds %d open terminals after a refused ninth, want 8.", open)
	}
}

// C3: a reload, a second page with "Take over", and the same shell after a restart of the server,
// a dropped service stream and a restart of the client. It restarts both programs, which can
// exceed 20 seconds on a loaded host.
func TestStageTwoRestC3ReattachAndTakeOver(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newRestCFixture(t, 0)
	f.setTerminals(t, true)
	terminal := f.mustOpen(t, restCRepository(f.repositoryID), "")
	first := f.attach(t, terminal.GetId())
	first.prompt(t)
	first.typeLine(t, "export RESTC="+restCMarker+"kept; printf 'c3-%s\\n' one\r")
	first.wait(t, "c3-one", "the first command")

	reloaded := first.reload(t)
	reloaded.wait(t, "c3-one", "the recent output after a reload")
	if !reloaded.holdsInput() {
		t.Error("The reloaded page does not hold the input.")
	}

	second := f.attach(t, terminal.GetId())
	second.wait(t, "c3-one", "the recent output on a second page")
	if second.holdsInput() {
		t.Error("A second page holds the input while the first one is attached.")
	}
	restARequireError(t, second.write(t, "x"), connect.CodeFailedPrecondition, "Another page holds this terminal.")
	if _, err := f.terminals.TakeOverTerminal(t.Context(), connect.NewRequest(&webv1.TakeOverTerminalRequest{
		TerminalId: terminal.GetId(), AttachId: second.attachID})); err != nil {
		t.Fatalf("TakeOverTerminal returned %v.", err)
	}
	waitFor(t, restCWait, "the input to move to the second page", func() bool {
		return second.holdsInput() && !reloaded.holdsInput()
	})
	restARequireError(t, reloaded.write(t, "x"), connect.CodeFailedPrecondition, "Another page holds this terminal.")
	second.typeLine(t, "printf 'c3-%s\\n' \"take-$RESTC\"\r")
	for _, page := range []*restCPage{reloaded, second} {
		page.wait(t, "c3-take-"+restCMarker+"kept", "the owner's command after Take over")
	}

	// A dropped service stream keeps the attachments of the pages.
	f.dropService(t)
	second.typeLine(t, "printf 'c3-%s\\n' \"stream-$RESTC\"\r")
	for _, page := range []*restCPage{reloaded, second} {
		page.wait(t, "c3-stream-"+restCMarker+"kept", "the same shell after a dropped stream")
	}

	// A restart of the server ends both attachments. Both pages attach again, and the first one
	// to attach holds the input.
	f.server.Restart(t)
	for _, page := range []*restCPage{reloaded, second} {
		waitFor(t, restCWait, "the attachment to end with the server", func() bool {
			_, done := page.ended()
			return done
		})
	}
	f.cutService = receive(t, f.wire.ready, "the service stream after the server's restart")
	second.connect(t)
	reloaded.connect(t)
	if !second.holdsInput() || reloaded.holdsInput() {
		t.Error("After the server's restart, the first page that attached again does not hold the input alone.")
	}
	second.typeLine(t, "printf 'c3-%s\\n' \"server-$RESTC\"\r")
	for _, page := range []*restCPage{reloaded, second} {
		page.wait(t, "c3-server-"+restCMarker+"kept", "the same shell after the server's restart")
	}

	// A restart of the client keeps the shell in its keeper.
	f.run.stop(t)
	f.run = startClient(t, f.opts)
	f.cutService = receive(t, f.wire.ready, "the service stream of the restarted client")
	second.typeLine(t, "printf 'c3-%s\\n' \"client-$RESTC\"\r")
	for _, page := range []*restCPage{reloaded, second} {
		page.wait(t, "c3-client-"+restCMarker+"kept", "the same shell after the client's restart")
		if _, done := page.ended(); done {
			t.Error("A page's attachment ended while only the client restarted.")
		}
	}
	if f.find(t, terminal.GetId()).GetState() != webv1.TerminalState_TERMINAL_STATE_OPEN {
		t.Error("The terminal is not open after the restarts.")
	}

	t.Run("C4NothingStored", func(t *testing.T) {
		// Serial. The parent changes the process environment.
		f.requireNothingStored(t)
	})
}

// C3, its last sentence: a shell without a page ends after the idle limit, here under a
// controlled clock of 1.5 seconds instead of five minutes. A page keeps it.
func TestStageTwoRestC3ShellWithoutPageEnds(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newRestCFixture(t, restCIdle)
	f.setTerminals(t, true)
	terminal := f.mustOpen(t, restCRepository(f.repositoryID), "")
	page := f.attach(t, terminal.GetId())
	page.prompt(t)
	time.Sleep(2 * restCIdle)
	if f.find(t, terminal.GetId()).GetState() != webv1.TerminalState_TERMINAL_STATE_OPEN {
		t.Fatal("A terminal with a page ended after the idle limit.")
	}
	page.leave()
	f.waitState(t, terminal.GetId(), webv1.TerminalState_TERMINAL_STATE_ENDED, "the terminal without a page to end")
	waitFor(t, restCWait, "the machine to forget the shell", func() bool {
		_, err := os.Stat(filepath.Join(f.opts.StateDir, "terminals", terminal.GetId()+".json"))
		return errors.Is(err, os.ErrNotExist)
	})
}

// C4: nothing that was typed or shown reaches a table of the database, a log line of the server
// or the client, or a file of the client's state folder. The checks of C1 and C3 type and show
// restCMarker.
func (f *restCFixture) requireNothingStored(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	rows, err := f.db.Query(ctx, `SELECT quote_ident(table_schema) || '.' || quote_ident(table_name)
		FROM information_schema.tables
		WHERE table_type = 'BASE TABLE' AND table_schema NOT IN ('pg_catalog', 'information_schema')`)
	if err != nil {
		t.Fatalf("Could not list the tables: %v.", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if len(tables) == 0 || !containsString(tables, "terminals") {
		t.Errorf("The tables %v do not include the terminals table.", tables)
	}
	// A text column holds the marker as text; a binary column holds it as hexadecimal.
	encoded := hex.EncodeToString([]byte(restCMarker))
	for _, table := range tables {
		var found int
		statement := `SELECT count(*) FROM ` + table + ` AS t WHERE strpos(t::text, $1) > 0 OR strpos(t::text, $2) > 0`
		if err := f.db.QueryRow(ctx, statement, restCMarker, encoded).Scan(&found); err != nil {
			t.Errorf("Could not read the table %s: %v.", table, err)
			continue
		}
		if found > 0 {
			t.Errorf("The table %s holds %d rows with bytes of a terminal.", table, found)
		}
	}
	if f.serverLog.contains(restCMarker) {
		t.Error("A log line of the server holds bytes of a terminal.")
	}
	f.clientLog.mu.Lock()
	marked := f.clientLog.marked
	f.clientLog.mu.Unlock()
	if marked {
		t.Error("A log line of the client holds bytes of a terminal.")
	}
	_ = filepath.WalkDir(f.opts.StateDir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if data, err := os.ReadFile(path); err == nil && strings.Contains(string(data), restCMarker) {
			t.Errorf("The client's state file %s holds bytes of a terminal.", strings.TrimPrefix(path, f.opts.StateDir))
		}
		return nil
	})
}

func containsString(names []string, suffix string) bool {
	for _, name := range names {
		if strings.HasSuffix(name, "."+suffix) {
			return true
		}
	}
	return false
}

// C5: "Paste in terminal" under a shell block of an agent's message opens the project's terminal
// and puts the command at the prompt without running it. The website's button is the browser
// half of the check; here the page does what the button does, and the shell shows the result.
// It starts a scripted lead, which can exceed 20 seconds on a loaded host.
func TestStageTwoRestC5PasteFromAMessage(t *testing.T) {
	// Serial. This case changes the process environment.
	const goal, command = "Suggest a command.", "touch c5-pasted"
	f := newRestCFixture(t, 0)
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if openingGoal(start) == goal {
			config.Turns = [][]sprintSevenAction{{sevenText("Run this in the worktree:\n\n```sh\n" + command + "\n```\n")}}
		}
		return config
	})
	lead, project, worktree := f.lead(t, goal)
	f.waitThread(t, lead, "the lead's message with a shell block", func(items []*webv1.ThreadItem) bool {
		for _, item := range items {
			if strings.Contains(item.GetText(), "```sh\n"+command+"\n```") {
				return true
			}
		}
		return false
	})
	f.setTerminals(t, true)

	terminal := f.mustOpen(t, restCProject(project), "")
	page := f.attach(t, terminal.GetId())
	page.prompt(t)
	page.typeLine(t, command)
	page.wait(t, command, "the pasted command at the prompt")
	time.Sleep(time.Second)
	pasted := filepath.Join(worktree, "c5-pasted")
	if _, err := os.Stat(pasted); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("The pasted command ran without a line break (%v).", err)
	}
	// The owner's Enter runs it in the lead's worktree.
	page.typeLine(t, "\r")
	waitFor(t, restCWait, "the pasted command to run after Enter", func() bool {
		_, err := os.Stat(pasted)
		return err == nil
	})
}

// Check C6 is TestInteractiveC6AgentSession in interactive_session_c6_test.go.

// The browser, database and real client build can take longer than 20 seconds on the host.
func TestFinalGapsG11OwnerTerminalBrowser(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newRestCFixture(t, 0, "/bin/bash")
	f.setTerminals(t, true)
	term := f.mustOpen(t, &webv1.TerminalPlace{
		Place: &webv1.TerminalPlace_RepositoryId{RepositoryId: f.repositoryID}, Checkout: f.main,
	}, "Owner shell")
	defer f.close(t, term.GetId())
	runPairedBrowser(t, f.server.URL, "G11 owner terminal context", ownerTerminalBrowserScript,
		"LGTM_G11_REPOSITORY="+f.repositoryID,
		"LGTM_G11_DIRECTORY="+filepath.Join(f.checkout, "terminal-context"))
}

const ownerTerminalBrowserScript = `
import { chromium, expect } from '@playwright/test';
import bridge from './src/frontend/e2e/real-server/bridge.ts';
import { exact, signIn } from './src/frontend/e2e/real-server/support.ts';

const closeBridge = await bridge();
let browser;
try {
  browser = await chromium.launch();
  const context = await browser.newContext({ baseURL: process.env.LGTM_POOL_URL });
  const page = await context.newPage();
  const route = '/r/' + process.env.LGTM_G11_REPOSITORY;
  await signIn(page, route);
  await page.goto('/#' + route);
  const panel = page => page.getByRole('region', { name: 'Terminal', ...exact });
  const status = page => panel(page).locator('.term-status');
  const output = page => panel(page).locator('.term-host:not([hidden]) .xterm-rows');
  const screen = page => panel(page).locator('.term-host:not([hidden]) .xterm');
  const check = expect.configure({ timeout: 10000 });
  // The sidebar's item holds its key, so its name is longer than the word.
  await page.locator('.side-top').getByRole('button', { name: 'Terminal' }).click();
  await check(output(page)).toContainText('g11-shell$');
  await screen(page).click();
  const command = async (page, line) => {
    await page.keyboard.type(line);
    await page.keyboard.press('Enter');
  };
  await command(page, 'mkdir terminal-context && cd terminal-context && git switch -qc g11-context');
  await check(status(page)).toContainText(process.env.LGTM_G11_DIRECTORY);
  await check(status(page)).toContainText('g11-context');
  await command(page, "read -p 'g11-waiting> ' value");
  await check(status(page)).toContainText('Running read');
  await check(output(page)).toContainText(/g11-waiting>\s*$/);

  const other = await context.newPage();
  await other.goto('/#' + route);
  await check(status(other)).toContainText('Running read');
  await check(status(other)).toContainText('g11-context');
  await check(panel(other)).toContainText('Another page holds this terminal.');
  await panel(other).getByRole('button', { name: 'Take over', ...exact }).click();
  await check(panel(page)).toContainText('Another page holds this terminal.');
  await screen(other).click();
  await other.keyboard.press('Control+c');
  await check(status(other)).not.toContainText('Running read');
  await command(other, "printf 'g11-output:%s\\n' \"$((1+2))\"");
  await check(output(other)).toContainText('g11-output:3');
  await check(output(other)).toContainText('g11-shell$');
  await check(status(page)).not.toContainText('Running read');
} finally {
  await browser?.close();
  await closeBridge();
}
`

// The proxy rule of the attachment stream. A page's AttachTerminal is a server stream that stays
// quiet while its shell is quiet. Its request body ends at once, and Caddy's idle limits time
// only stalled reads and writes, so the stream needs no time limit of its own. A rule with a
// minimum rate would end a quiet stream, and a rule that disables the idle write limit would keep
// a page that stopped reading.
func TestStageTwoRestCProxyKeepsAttachmentsOpen(t *testing.T) {
	t.Parallel()
	config, err := os.ReadFile("../../deploy/Caddyfile")
	if err != nil {
		t.Fatal(err)
	}
	route := regexp.QuoteMeta(lgtmv1connect.TerminalServiceAttachTerminalProcedure)
	if !regexp.MustCompile(`(?m)^\s*#.*` + regexp.QuoteMeta("TerminalService/AttachTerminal")).Match(config) {
		t.Error("The Caddyfile does not record the rule of the attachment stream.")
	}
	if regexp.MustCompile(`(?m)^\s*timeouts\s+[^{\n]*(` + route + `|/lgtm\.v1\.\*)`).Match(config) {
		t.Error("A timeouts rule matches AttachTerminal; a quiet page's stream must keep Caddy's idle limits only.")
	}
	if !regexp.MustCompile(`(?s)@server path /lgtm\.v1\.\*.*reverse_proxy h2c://server:8080 \{\s*flush_interval -1`).Match(config) {
		t.Error("The website's calls are not proxied with immediate flushes, so terminal output would wait in the proxy.")
	}
}

func TestSuperChatClipboardImage(t *testing.T) {
	// Serial. This case changes the process environment.
	f := newRestCFixture(t, 0)
	f.setTerminals(t, true)
	machine := &webv1.TerminalPlace{Place: &webv1.TerminalPlace_ClientId{ClientId: f.id}}
	shell := f.mustOpen(t, machine, "Super chat")
	first := f.attach(t, shell.Id)
	second := f.attach(t, shell.Id)
	paste := func(p *restCPage, data []byte) (string, error) {
		p.mu.Lock()
		id := p.attachID
		p.mu.Unlock()
		response, err := f.terminals.UploadTerminalImage(t.Context(), connect.NewRequest(&webv1.UploadTerminalImageRequest{TerminalId: p.terminal, AttachId: id, Image: data}))
		if err != nil {
			return "", err
		}
		return response.Msg.GetPath(), nil
	}
	// A large paste must cross the link in multiple credited chunks.
	im := image.NewRGBA(image.Rect(0, 0, 480, 300))
	r := rand.NewChaCha8([32]byte{1})
	_, _ = r.Read(im.Pix)
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	if _, err := paste(second, buf.Bytes()); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("non-holder: %v", err)
	}
	if _, err := paste(first, []byte("not an image")); err == nil {
		t.Fatal("accepted text")
	}
	name, err := paste(first, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(name)
	if err != nil || !bytes.Equal(got, buf.Bytes()) {
		t.Fatalf("unexpected stored image: %v", err)
	}
	if info, err := os.Stat(name); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("image is not private")
	}
	f.close(t, shell.Id)
	waitFor(t, restCWait, "the clipboard image to leave with its shell", func() bool { _, err := os.Stat(name); return os.IsNotExist(err) })
}
