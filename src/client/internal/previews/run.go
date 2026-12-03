// Package previews runs the previews of a machine: the running products of its checkouts, which the
// website shows in a frame. It is part 9 of stage 2, sprint G, in
// docs/specs/2026-12-02-rest-of-the-website-design.md, "Previews".
//
// RunPreview starts a preview's command with /bin/sh -c in a process group of its own, with the
// agents' environment and PORT. The preview is running when a connection to 127.0.0.1 on its port
// succeeds within 120 seconds; otherwise, or when its process ends, it has failed, with the last
// 2 KiB of its output as the error. StopPreviewCommand sends the group a termination signal, and a
// kill after 10 seconds. A client restart stops its previews, and the next client reports each one
// as stopped.
package previews

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Limits of a preview, from the rules of "Previews".
const (
	// readyLimit is how long a preview has to answer on its port.
	readyLimit = 120 * time.Second
	// stopGrace is the time between the termination signal and the kill.
	stopGrace = 10 * time.Second
	// outputKept is how much of a preview's output the client keeps in memory.
	outputKept = 64 << 10
	// errorBytes is the most output that the error of a failed preview holds.
	errorBytes = 2 << 10
	// readyPoll is how often the client tries the preview's port while it starts.
	readyPoll = 100 * time.Millisecond
	// drainWait bounds the wait for the last output of a process that ended.
	drainWait = time.Second
	// stateFile is the file of the state folder that lists the previews that run.
	stateFile = "previews.json"
)

// The fixed sentences of a preview's errors.
const (
	detailUnknownCheckout = "The machine does not know this checkout."
	detailNoStart         = "The preview could not start."
	detailPortTaken       = "The port is in use."
	detailNoAnswer        = "The preview did not answer on its port in time."
	detailExited          = "The preview's process ended."
)

// Emit numbers one report of a preview. It returns after the report has a durable number, or with
// an error when it cannot be numbered or the context ended.
type Emit func(context.Context, *linkv1.Event) (uint64, error)

// Options configure a Runner.
type Options struct {
	// StateDir is the client's state folder. The runner lists the previews that run in a file there.
	StateDir string
	// Env is the agents' environment. The runner adds PORT.
	Env []string
	// Check resolves the checkout of a preview, which must be a checkout that the client knows. Nil
	// takes an absolute folder as it is.
	Check func(ctx context.Context, path string) (string, error)
	// Logger receives the runner's faults. Nil discards them.
	Logger *slog.Logger
	// ReadyLimit replaces the 120 seconds in which a preview must answer. Tests shorten it.
	ReadyLimit time.Duration
	// StopGrace replaces the 10 seconds between the termination signal and the kill.
	StopGrace time.Duration
}

// Runner runs the previews of one machine. It is safe for concurrent use. A nil Runner answers
// every command unsupported and holds no preview.
type Runner struct {
	opts   Options
	logger *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	wait   sync.WaitGroup

	mu       sync.Mutex
	previews map[string]*preview
	// earlier holds the previews that an earlier client left, which Bind reports as stopped.
	earlier []record
	// stateMu orders the writes of the state file.
	stateMu sync.Mutex
}

// record is one line of the state file: a preview that runs, with its process group.
type record struct {
	ID    string `json:"id"`
	Group int    `json:"group"`
	// Start is the start time of the group's leader in the clock ticks of /proc on Linux, and zero
	// elsewhere. It tells a later client that the group is still the preview's.
	Start uint64 `json:"start,omitempty"`
}

// preview is one preview that this client started.
type preview struct {
	id      string
	port    uint32
	group   int
	output  *ring
	state   linkv1.PreviewRunState
	stopped chan struct{}
	stopOne sync.Once
	exited  chan struct{}
}

// New makes a runner. It stops the process groups that an earlier client of the state folder left
// running, and keeps their previews for Bind to report as stopped.
func New(opts Options) (*Runner, error) {
	if !filepath.IsAbs(opts.StateDir) {
		return nil, errors.New("previews: the state folder must be absolute")
	}
	if opts.ReadyLimit <= 0 {
		opts.ReadyLimit = readyLimit
	}
	if opts.StopGrace <= 0 {
		opts.StopGrace = stopGrace
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{opts: opts, logger: logger, ctx: ctx, cancel: cancel, previews: make(map[string]*preview)}
	earlier, err := r.readState()
	if err != nil {
		logger.Warn("previews_state_unreadable", "message", err.Error())
	}
	for _, line := range earlier {
		// A client that ended without its stop left the group running. Only a group that is still
		// the preview's is stopped.
		if ownGroup(line) {
			r.wait.Add(1)
			go func() {
				defer r.wait.Done()
				signalGroup(line.Group, syscall.SIGTERM)
				if !groupGone(line.Group, opts.StopGrace) {
					signalGroup(line.Group, syscall.SIGKILL)
				}
			}()
		}
	}
	r.earlier = earlier
	return r, nil
}

// Bind reports each preview that an earlier client left as stopped, and then forgets it. The
// reports run beside the caller, because emit waits until the link numbers them.
func (r *Runner) Bind(ctx context.Context, emit Emit) {
	if r == nil || emit == nil {
		return
	}
	r.mu.Lock()
	earlier := r.earlier
	r.earlier = nil
	r.mu.Unlock()
	if len(earlier) == 0 {
		return
	}
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		for _, line := range earlier {
			if _, err := emit(ctx, observed(line.ID, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")); err != nil {
				r.logger.Warn("preview_report_failed", "preview_id", line.ID, "message", err.Error())
				continue
			}
			r.forgetRecord(line)
		}
	}()
}

// Run starts a preview. Done means that the process started; its states follow as reports. A
// preview that runs already keeps running, and its command is done.
func (r *Runner) Run(request *linkv1.RunPreview, emit Emit) linkv1.CommandOutcome {
	if r == nil || emit == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	id, port := request.GetPreviewId(), request.GetPort()
	// The report of a refusal runs beside the caller, because emit waits until the link numbers it,
	// and the caller is the link's command handler.
	fail := func(detail string) linkv1.CommandOutcome {
		r.wait.Add(1)
		go func() {
			defer r.wait.Done()
			r.report(emit, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, detail)
		}()
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	dir := request.GetCheckoutPath()
	if r.opts.Check != nil {
		resolved, err := r.opts.Check(r.ctx, dir)
		if err != nil {
			return fail(detailUnknownCheckout)
		}
		dir = resolved
	}
	r.mu.Lock()
	if running := r.previews[id]; running != nil {
		r.mu.Unlock()
		return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	}
	for _, other := range r.previews {
		if other.port == port {
			r.mu.Unlock()
			return fail(detailPortTaken)
		}
	}
	// A port on which something answers already would make the preview look running.
	if answers(port) {
		r.mu.Unlock()
		return fail(detailPortTaken)
	}
	cmd := exec.Command("/bin/sh", "-c", request.GetCommand())
	cmd.Dir = dir
	cmd.Env = previewEnvironment(r.opts.Env, port)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	read, write, err := os.Pipe()
	if err != nil {
		r.mu.Unlock()
		return fail(detailNoStart)
	}
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = write, write
	if err := cmd.Start(); err != nil {
		r.mu.Unlock()
		_ = read.Close()
		_ = write.Close()
		return fail(detailNoStart)
	}
	// The pipe's write end now belongs to the group alone, so the reader ends when the last of it does.
	_ = write.Close()
	p := &preview{
		id: id, port: port, group: cmd.Process.Pid, output: newRing(outputKept),
		state: linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, stopped: make(chan struct{}), exited: make(chan struct{}),
	}
	r.previews[id] = p
	r.mu.Unlock()
	if err := r.remember(record{ID: id, Group: p.group, Start: processStart(p.group)}); err != nil {
		r.logger.Warn("previews_state_unwritable", "preview_id", id, "message", err.Error())
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(p.output, read)
		_ = read.Close()
	}()
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		r.follow(p, cmd, drained, emit)
	}()
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// follow reports the states of one preview in their order: starting, then running or failed, and
// stopped after a stop.
func (r *Runner) follow(p *preview, cmd *exec.Cmd, drained <-chan struct{}, emit Emit) {
	go func() {
		_ = cmd.Wait()
		close(p.exited)
	}()
	r.report(emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, "")
	ready := r.waitReady(p)
	switch {
	case ready:
		r.setState(p, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING)
		r.report(emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, "")
		select {
		case <-p.exited:
		case <-p.stopped:
		case <-r.ctx.Done():
		}
	}
	select {
	case <-r.ctx.Done():
		// The client ends. Shutdown stops the group, and the next client reports the preview.
		r.endGroup(p)
		return
	case <-p.stopped:
		r.endGroup(p)
		r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
		return
	default:
	}
	detail := detailNoAnswer
	select {
	case <-p.exited:
		detail = detailExited
	default:
	}
	r.endGroup(p)
	select {
	case <-drained:
	case <-time.After(drainWait):
	}
	text := p.output.tail(errorBytes)
	if strings.TrimSpace(text) == "" {
		text = detail
	}
	r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, text)
}

// waitReady tries the preview's port until it answers. It reports false when the process ended,
// the preview was stopped, the client ends, or the limit passed.
func (r *Runner) waitReady(p *preview) bool {
	limit := time.NewTimer(r.opts.ReadyLimit)
	defer limit.Stop()
	tick := time.NewTicker(readyPoll)
	defer tick.Stop()
	for {
		if answers(p.port) {
			return true
		}
		select {
		case <-p.exited:
			return false
		case <-p.stopped:
			return false
		case <-r.ctx.Done():
			return false
		case <-limit.C:
			return false
		case <-tick.C:
		}
	}
}

// endGroup ends the preview's process group: a termination signal, and a kill after the grace.
func (r *Runner) endGroup(p *preview) {
	signalGroup(p.group, syscall.SIGTERM)
	if !groupGone(p.group, r.opts.StopGrace) {
		signalGroup(p.group, syscall.SIGKILL)
	}
	<-p.exited
}

// finish reports the last state of a preview and forgets it.
func (r *Runner) finish(p *preview, emit Emit, state linkv1.PreviewRunState, detail string) {
	r.mu.Lock()
	if r.previews[p.id] == p {
		delete(r.previews, p.id)
	}
	r.mu.Unlock()
	r.report(emit, p.id, state, detail)
	r.forget(p.id)
}

// Stop stops a preview. A preview that this client does not hold is reported as stopped, so that
// the server's record follows the machine.
func (r *Runner) Stop(request *linkv1.StopPreviewCommand, emit Emit) linkv1.CommandOutcome {
	if r == nil || emit == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	id := request.GetPreviewId()
	r.mu.Lock()
	p := r.previews[id]
	r.mu.Unlock()
	if p == nil {
		r.wait.Add(1)
		go func() {
			defer r.wait.Done()
			r.report(emit, id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, "")
		}()
		return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	}
	p.stopOne.Do(func() { close(p.stopped) })
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// Shutdown stops every preview of this client and waits for their groups to end. The previews stay
// in the state file, and the next client reports them as stopped.
func (r *Runner) Shutdown() {
	if r == nil {
		return
	}
	r.cancel()
	r.wait.Wait()
}

// port returns the port of a preview that runs.
func (r *Runner) port(id string) (uint32, bool) {
	if r == nil {
		return 0, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.previews[id]
	if p == nil || p.state != linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING {
		return 0, false
	}
	return p.port, true
}

func (r *Runner) setState(p *preview, state linkv1.PreviewRunState) {
	r.mu.Lock()
	p.state = state
	r.mu.Unlock()
}

// report emits one state of a preview. A report that the link refuses is written to the log.
func (r *Runner) report(emit Emit, id string, state linkv1.PreviewRunState, detail string) {
	if _, err := emit(r.ctx, observed(id, state, detail)); err != nil && r.ctx.Err() == nil {
		r.logger.Warn("preview_report_failed", "preview_id", id, "message", err.Error())
	}
}

func observed(id string, state linkv1.PreviewRunState, detail string) *linkv1.Event {
	// The outbox stores only a report that names when it happened.
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_PreviewObserved{PreviewObserved: &linkv1.PreviewObserved{
		PreviewId: id, State: state, Error: detail,
	}}}
}

// previewEnvironment is the agents' environment with PORT set to the preview's port.
func previewEnvironment(env []string, port uint32) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if name, _, _ := strings.Cut(entry, "="); name != "PORT" {
			out = append(out, entry)
		}
	}
	return append(out, "PORT="+strconv.FormatUint(uint64(port), 10))
}

// answers says whether a connection to 127.0.0.1 on port succeeds.
func answers(port uint32) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.FormatUint(uint64(port), 10)), time.Second)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// signalGroup sends a signal to a process group. A group that is gone is not an error.
func signalGroup(group int, signal syscall.Signal) {
	if group > 1 {
		_ = syscall.Kill(-group, signal)
	}
}

// groupGone waits until no process of the group is left, for at most limit.
func groupGone(group int, limit time.Duration) bool {
	deadline := time.Now().Add(limit)
	for {
		if err := syscall.Kill(-group, 0); errors.Is(err, syscall.ESRCH) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ownGroup says whether the group of a line of the state file is still the preview's. A group whose
// leader runs is the preview's only when the leader's start time is the recorded one. A group
// whose leader is gone keeps its number until its last process ends, so it is still the preview's.
func ownGroup(line record) bool {
	if line.Group <= 1 {
		return false
	}
	if err := syscall.Kill(-line.Group, 0); err != nil {
		return false
	}
	if err := syscall.Kill(line.Group, 0); errors.Is(err, syscall.ESRCH) {
		return true
	}
	start := processStart(line.Group)
	return start != 0 && start == line.Start
}

// processStart reads the start time of a process from /proc on Linux. It returns zero where /proc
// does not exist.
func processStart(pid int) uint64 {
	data, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "stat"))
	if err != nil {
		return 0
	}
	// The command name in parentheses may hold spaces, so the fields count from its end.
	text := string(data)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return 0
	}
	fields := strings.Fields(text[end+1:])
	// The start time is field 22 of the line, the 20th after the command name.
	if len(fields) < 20 {
		return 0
	}
	start, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0
	}
	return start
}

// readState reads the previews that run, from the state file.
func (r *Runner) readState() ([]record, error) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	return r.readStateLocked()
}

func (r *Runner) readStateLocked() ([]record, error) {
	data, err := os.ReadFile(filepath.Join(r.opts.StateDir, stateFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var lines []record
	if err := json.Unmarshal(data, &lines); err != nil {
		return nil, err
	}
	return lines, nil
}

// remember adds a preview that runs to the state file.
func (r *Runner) remember(line record) error {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	lines, _ := r.readStateLocked()
	kept := lines[:0]
	for _, old := range lines {
		if old.ID != line.ID {
			kept = append(kept, old)
		}
	}
	return r.writeStateLocked(append(kept, line))
}

// forgetRecord removes the line of an earlier client from the state file, unless a preview of the
// same identifier started since.
func (r *Runner) forgetRecord(line record) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	lines, err := r.readStateLocked()
	if err != nil {
		return
	}
	kept := lines[:0]
	for _, old := range lines {
		if old != line {
			kept = append(kept, old)
		}
	}
	if err := r.writeStateLocked(kept); err != nil {
		r.logger.Warn("previews_state_unwritable", "preview_id", line.ID, "message", err.Error())
	}
}

// forget removes a preview from the state file.
func (r *Runner) forget(id string) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	lines, err := r.readStateLocked()
	if err != nil {
		return
	}
	kept := lines[:0]
	for _, old := range lines {
		if old.ID != id {
			kept = append(kept, old)
		}
	}
	if len(kept) == len(lines) {
		return
	}
	if err := r.writeStateLocked(kept); err != nil {
		r.logger.Warn("previews_state_unwritable", "preview_id", id, "message", err.Error())
	}
}

// writeStateLocked replaces the state file at once, through a file beside it.
func (r *Runner) writeStateLocked(lines []record) error {
	path := filepath.Join(r.opts.StateDir, stateFile)
	if len(lines) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	data, err := json.Marshal(lines)
	if err != nil {
		return err
	}
	temporary := path + ".new"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// ring keeps the last bytes written to it.
type ring struct {
	mu   sync.Mutex
	data []byte
	size int
}

func newRing(size int) *ring { return &ring{size: size} }

func (b *ring) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if over := len(b.data) - b.size; over > 0 {
		b.data = append(b.data[:0], b.data[over:]...)
	}
	return len(p), nil
}

// tail returns the last limit bytes as valid text, cut at the start of a character.
func (b *ring) tail(limit int) string {
	b.mu.Lock()
	data := b.data
	if len(data) > limit {
		data = data[len(data)-limit:]
	}
	for len(data) > 0 && !utf8.RuneStart(data[0]) {
		data = data[1:]
	}
	text := strings.ToValidUTF8(string(data), "�")
	b.mu.Unlock()
	text = strings.ReplaceAll(text, "\x00", "")
	for len(text) > limit {
		_, size := utf8.DecodeRuneInString(text)
		text = text[size:]
	}
	return text
}
