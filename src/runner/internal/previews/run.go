// Package previews shares registered websites and managed products in isolated frames.
// See part 9 of stage 2, sprint G, in
// docs/specs/2026-12-02-rest-of-the-website-design.md, "Previews".
//
// A registered site keeps its own process. A managed preview starts in its own
// process tree with the runner's base environment and PORT. The preview is running when an HTTP or HTTPS readiness probe on loopback
// succeeds within 120 seconds; otherwise, or when its process ends, it has failed, with the last
// 2 KiB of its output as the error. A preview that exceeds the tree's memory limit reports
// that reason in place of its output. StopPreviewCommand ends the tree through a Windows
// job or a Unix process group. A runner restart stops its previews, and the next runner reports each one
// as stopped. A managed preview also ends with its folder: the runner stops it before it removes
// the folder, and a preview whose folder is gone stops by itself.
package previews

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
)

// Limits of a preview, from the rules of "Previews".
const (
	// readyLimit is how long a preview has to answer on its port.
	readyLimit   = 120 * time.Second
	installLimit = 10 * time.Minute
	// stopGrace is the time between the termination signal and the kill.
	stopGrace = 10 * time.Second
	// outputKept is how much of a preview's output the runner keeps in memory.
	outputKept = 64 << 10
	// errorBytes is the most output that the error of a failed preview holds.
	errorBytes = 2 << 10
	// readyPoll is how often the runner tries the preview's port while it starts.
	readyPoll = 100 * time.Millisecond
	// drainWait bounds the wait for the last output of a process that ended.
	drainWait = time.Second
	// A cold load of this website used about 1.4 GiB across Vite and its helpers.
	// Node lets its own heap grow to about 4 GiB, so the limit of the whole tree stays above that.
	// Leave room for rebuilds and additional routes.
	previewMemoryLimit = 6 << 30
	// Check the folder and memory during startup as well as after readiness.
	previewPoll = time.Second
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

// Output is untrusted diagnostic data. Only the failing step sets the reason.
type failure struct {
	reason web.PreviewFailureReason
	detail string
}

// Emit numbers one report of a preview. It returns after the report has a durable number, or with
// an error when it cannot be numbered or the context ended.
type Emit func(context.Context, *linkv1.Event) (uint64, error)

// Options configure a Runner.
type Options struct {
	// SandboxProgram selects the same verified launcher as test jobs.
	SandboxProgram func(context.Context) (string, error)
	// Scripted is for the fixture runner whose product and records live outside the checkout.
	Scripted bool
	// StateDir is the runner's state folder. The agent supervisor lists the previews that run in a file there.
	StateDir string
	// Env is the base environment. The runner adds PORT.
	Env []string
	// Check resolves the checkout of a preview, which must be a checkout that the runner knows. Nil
	// takes an absolute folder as it is.
	Check func(ctx context.Context, path string) (string, error)
	// Logger receives the runner's faults. Nil discards them.
	Logger *slog.Logger
	// ReadyLimit replaces the 120 seconds in which a preview must answer. Tests shorten it.
	ReadyLimit time.Duration
	// InstallLimit bounds package installation independently of product readiness.
	InstallLimit time.Duration
	// StopGrace replaces the 10 seconds between the termination signal and the kill.
	StopGrace time.Duration
}

// Runner runs the previews of one machine. It is safe for concurrent use. A nil Runner answers
// every command unsupported and holds no preview.
type Runner struct {
	memoryLimit uint64
	opts        Options
	logger      *slog.Logger
	ctx         context.Context
	cancel      context.CancelFunc
	wait        sync.WaitGroup

	mu       sync.Mutex
	previews map[string]*preview
	// An earlier runner left these previews. They stay in previews through cleanup.
	earlier []*preview
	// ended remembers a terminal report until the next run of the same preview.
	ended map[string]endReport
	// leaving holds the folders that the runner is removing. No preview starts in them.
	leaving map[string]bool
	// stateMu orders the writes of the state file.
	stateMu sync.Mutex
}

// A pending report closes its channel after numbering. A failed emission
// keeps the process record for a retry. The zero value means already sent.
type endReport struct {
	pending chan struct{}
	retry   *record
}

// record is one line of the state file: a preview that runs, with its process group.
type record struct {
	ID    string `json:"id"`
	Group int    `json:"group"`
	// Start records when the group's leader started. It tells a later runner that the group is
	// still the preview's when the leader is alive.
	Start uint64 `json:"start,omitempty"`
	// Dir is the folder in which the preview runs.
	Dir string `json:"dir,omitempty"`
}

// preview is one preview that this runner started.
type preview struct {
	install       *installation
	external      bool
	importPort    bool
	id            string
	port          uint32
	dir           string
	component     string
	group         int
	processRecord record
	stopTree      func(time.Duration)
	scope         *sandbox.Scope
	memoryBytes   func() uint64
	// Only follow records and releases separately grouped listeners.
	childStops  map[record]func()
	endOnce     sync.Once
	overLimit   bool // Set only by the call that ends the process tree.
	output      *ring
	endpoint    *endpoint
	stopped     chan struct{}
	stopOne     sync.Once
	cancelStart context.CancelFunc
	exited      chan struct{}
}

// New makes an agent supervisor. It stops the process groups that an earlier runner of the state folder left
// running, and keeps their previews for Bind to report as stopped.
func New(opts Options) (*Runner, error) {
	if !filepath.IsAbs(opts.StateDir) {
		return nil, errors.New("previews: the state folder must be absolute")
	}
	if opts.ReadyLimit <= 0 {
		opts.ReadyLimit = readyLimit
	}
	if opts.InstallLimit <= 0 {
		opts.InstallLimit = installLimit
	}
	if opts.StopGrace <= 0 {
		opts.StopGrace = stopGrace
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &Runner{
		memoryLimit: previewMemoryLimit,
		opts:        opts, logger: logger, ctx: ctx, cancel: cancel,
		previews: make(map[string]*preview), ended: make(map[string]endReport),
		leaving: make(map[string]bool),
	}
	earlier, err := r.readState()
	if err != nil {
		logger.Warn("previews_state_unreadable", "message", err.Error())
	}
	for _, line := range earlier {
		r.recover(line, recoverGroup)
	}
	return r, nil
}

// A repeated stop must join recovery, even before Bind can send reports.
func (r *Runner) recover(line record, cleanup func(context.Context, record, time.Duration)) {
	p := &preview{id: line.ID, dir: line.Dir, processRecord: line, stopped: make(chan struct{}), exited: make(chan struct{})}
	p.stopOne.Do(func() { close(p.stopped) })
	r.previews[p.id] = p
	r.earlier = append(r.earlier, p)
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		cleanup(r.ctx, line, r.opts.StopGrace)
		close(p.exited)
	}()
}

// Bind reports each preview that an earlier runner left as stopped, and then forgets it. The
// reports run beside the caller, because emit waits until the link numbers them.
func (r *Runner) Bind(ctx context.Context, emit Emit) {
	if r == nil || emit == nil {
		return
	}
	r.mu.Lock()
	earlier := r.earlier
	r.earlier = nil
	r.mu.Unlock()
	for _, p := range earlier {
		r.wait.Add(1)
		go func() {
			defer r.wait.Done()
			<-p.exited
			if r.ctx.Err() != nil {
				return
			}
			r.finish(p, func(_ context.Context, event *linkv1.Event) (uint64, error) {
				return emit(ctx, event)
			}, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{})
		}()
	}
}

// Run starts a preview. Done means that the process started or is already running. A preview
// whose stop is still in progress refuses another start.
func (r *Runner) Run(request *linkv1.RunPreview, emit Emit) linkv1.CommandOutcome {
	start, outcome := r.Admit(request, emit, func() bool { return true })
	if start == nil {
		return outcome
	}
	outcome, _ = start(r.ctx)
	return outcome
}

// Admit reserves the identifier and port before the link handles a later stop.
// The caller runs the returned work once outside the link command handler.
func (r *Runner) Admit(request *linkv1.RunPreview, emit Emit, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), linkv1.CommandOutcome) {
	if r == nil || emit == nil {
		return nil, linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	id, port := request.GetPreviewId(), request.GetPort()
	r.mu.Lock()
	defer r.mu.Unlock()
	if running := r.previews[id]; running != nil {
		select {
		case <-running.stopped:
			return nil, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		default:
		}
		if running.cancelStart != nil {
			return nil, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		}
		return nil, linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	}
	importPort := usesImportPort(request)
	for _, other := range r.previews {
		if other.port == port {
			if importPort {
				// Ask the kernel for a free port after checking the checkout.
				port = 0
				break
			}
			r.endLocked(id, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, failure{web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE, detailPortTaken}, nil)
			return nil, linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		}
	}
	ctx, cancel := context.WithCancel(r.ctx)
	p := &preview{external: request.GetUseRunningSite(), importPort: importPort, id: id, port: port, dir: request.GetCheckoutPath(), component: request.GetComponentPath(), cancelStart: cancel, stopped: make(chan struct{}), exited: make(chan struct{})}
	r.previews[id] = p
	r.wait.Add(1)
	return func(link context.Context) (linkv1.CommandOutcome, error) {
		defer r.wait.Done()
		defer cancel()
		detach := context.AfterFunc(link, cancel)
		defer detach()
		return r.start(ctx, p, request, emit, func() bool { return link.Err() == nil && canStart() }), nil
	}, 0
}

// containsCommit reports whether the branch of a checkout holds a commit.
func containsCommit(ctx context.Context, dir, commit string) bool {
	if strings.HasPrefix(commit, "-") {
		return false
	}
	cmd := exec.CommandContext(ctx, folders.FindGit(), "--no-replace-objects", "merge-base", "--is-ancestor", commit, "HEAD")
	cmd.Dir = dir
	cmd.Env = append(slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, "GIT_") }), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	return cmd.Run() == nil
}

func (r *Runner) start(ctx context.Context, p *preview, request *linkv1.RunPreview, emit Emit, canStart func() bool) linkv1.CommandOutcome {
	id, port := p.id, p.port
	fail := func(reason web.PreviewFailureReason, detail string) linkv1.CommandOutcome {
		p.install.finish()
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.previews[id] != p {
			return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		}
		delete(r.previews, id)
		select {
		case <-p.stopped:
			r.endLocked(id, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{}, nil)
		default:
			r.endLocked(id, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, failure{reason, detail}, nil)
		}
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	if p.external {
		if err := r.attach(ctx, p, emit, canStart); err != nil {
			return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_START, err.Error())
		}
		return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	}
	dir := request.GetCheckoutPath()
	if err := folders.CheckTarget(ctx, dir, request.GetFolderTarget()); err != nil {
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT, err.Error())
	}
	if r.opts.Check != nil {
		resolved, err := r.opts.Check(ctx, dir)
		if err != nil {
			return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT, detailUnknownCheckout)
		}
		dir = resolved
	}
	folder, err := os.Stat(dir)
	if err != nil || !r.enter(p, dir) {
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT, detailUnknownCheckout)
	}
	if source := request.GetSourceCommit(); source != "" && !containsCommit(ctx, dir, source) {
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT, "The branch of this worktree does not contain the import's source commit "+source+". Ask the lead for an updated worktree before retrying.")
	}
	if request.ComponentPath != "" && checkApp(dir, request.ComponentPath) != nil {
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_CHECKOUT, "The approved preview folder is missing or unsafe.")
	}
	cmd, err := previewCommand(request.GetCommand())
	if err != nil {
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_START, detailNoStart)
	}
	var releasePort func()
	if p.importPort {
		releasePort = r.reserveImportPort(p)
		if releasePort == nil {
			return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE, detailPortTaken)
		}
		defer releasePort()
		port = p.port
	}
	cmd.Dir = dir
	cmd.Env = previewEnvironment(r.opts.Env, port)
	manifests, locks := request.PackageManifests, request.WorkspaceLockfiles
	// All owner starts can prepare a matching package. Only the first
	// carries a digest. Imports retain their explicit component scope.
	owner := request.ComponentPath == "" && request.SourceCommit == "" && !request.PreparePackages
	if owner {
		manifests, locks, err = foundPackages(ctx, dir, request)
		if err != nil {
			return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES, err.Error())
		}
	}
	// pnpm can install dependencies before running a script. For imports,
	// only the approved preparation step may install, even when the preview
	// command invokes pnpm indirectly through a script.
	if !owner || (strings.HasPrefix(request.Command, "pnpm ") && (len(manifests) > 0 || installedModules(ctx, dir))) {
		cmd.Env = append(cmd.Env, "PNPM_CONFIG_VERIFY_DEPS_BEFORE_RUN=false", "npm_config_verify_deps_before_run=false")
	}
	var scratch string
	if !r.opts.Scripted {
		var tools []string
		if owner && len(manifests) > 0 {
			p.install = &installation{}
		}
		if request.GetPreparePackages() || p.install != nil {
			tools, err = preparePreview(ctx, cmd, r.opts.StateDir, manifests, locks, p.install)
			if err != nil {
				reason := web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES
				if errors.Is(err, errTools) {
					reason = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_TOOLS
				}
				return fail(reason, err.Error())
			}
		}
		scratch, err = r.isolatePreview(ctx, cmd, tools...)
		if err != nil {
			return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_SANDBOX, "The preview sandbox is unavailable.")
		}
		if p.install != nil {
			p.install.done = filepath.Join(scratch, "packages-ready")
		}
		p.scope = r.limitPreview(ctx, cmd)
	}
	cleanup := func() {
		if scratch != "" {
			_ = os.RemoveAll(scratch)
		}
	}
	if releasePort == nil && answers(port) {
		cleanup()
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PORT_IN_USE, detailPortTaken)
	}
	r.mu.Lock()
	if ctx.Err() != nil || !canStart() {
		r.mu.Unlock()
		cleanup()
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_START, detailNoStart)
	}
	read, write, err := os.Pipe()
	if err != nil {
		cleanup()
		r.mu.Unlock()
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_START, detailNoStart)
	}
	cmd.Stdin = nil
	cmd.Stdout, cmd.Stderr = write, write
	if releasePort != nil {
		releasePort()
	}
	stop, err := p.startTree(cmd)
	if err != nil {
		cleanup()
		r.mu.Unlock()
		_ = read.Close()
		_ = write.Close()
		return fail(web.PreviewFailureReason_PREVIEW_FAILURE_REASON_START, detailNoStart)
	}
	// The pipe's write end now belongs to the group alone, so the reader ends when the last of it does.
	_ = write.Close()
	p.group, p.stopTree, p.output = cmd.Process.Pid, stop, newRing(outputKept)
	p.cancelStart = nil
	p.processRecord = p.runningRecord()
	p.processRecord.Dir = dir
	previous := r.ended[id].pending
	delete(r.ended, id)
	r.mu.Unlock()
	if err := r.remember(p.processRecord); err != nil {
		r.logger.Warn("previews_state_unwritable", "preview_id", id, "message", err.Error())
	}
	go r.watchPreview(p, dir, folder)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		_, _ = io.Copy(p.output, read)
		_ = read.Close()
	}()
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		defer cleanup()
		if previous != nil {
			<-previous
		}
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
	r.report(emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STARTING, failure{})
	installed := r.waitInstall(p)
	var ready *endpoint
	if installed {
		p.install.finish()
		ready = r.waitReady(p)
	}
	if ready != nil {
		defer ready.transport.CloseIdleConnections()
		r.mu.Lock()
		ready.stopped, ready.exited = p.stopped, p.exited
		p.endpoint = ready
		r.mu.Unlock()
		r.report(emit, p.id, linkv1.PreviewRunState_PREVIEW_RUN_STATE_RUNNING, failure{})
		select {
		case <-p.exited:
		case <-p.stopped:
		case <-r.ctx.Done():
		}
	}
	select {
	case <-r.ctx.Done():
		// The runner ends. Shutdown stops the group, and the next runner reports the preview.
		r.endGroup(p)
		return
	case <-p.stopped:
		r.endGroup(p)
		r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{})
		return
	default:
	}
	reason, detail := web.PreviewFailureReason_PREVIEW_FAILURE_REASON_TIMEOUT, detailNoAnswer
	select {
	case <-p.exited:
		reason, detail = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED, detailExited
	default:
	}
	if !installed {
		reason = web.PreviewFailureReason_PREVIEW_FAILURE_REASON_PACKAGES
		detail = "The preview packages could not be installed."
	}
	if r.endGroup(p) {
		r.memoryFailure(p, emit)
		return
	}
	select {
	case <-drained:
	case <-time.After(drainWait):
	}
	text := p.output.tail(errorBytes)
	if strings.TrimSpace(text) == "" {
		text = detail
	}
	r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, failure{reason, text})
}

// enter records the resolved folder of a starting preview. It refuses a folder that is being removed.
func (r *Runner) enter(p *preview, dir string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p.dir = dir
	for folder := range r.leaving {
		if p.in(folder) {
			return false
		}
	}
	return true
}

// in reports whether a managed preview runs in a folder. A shared site runs in no folder of Studio.
func (p *preview) in(folder string) bool {
	if p.external || p.dir == "" {
		return false
	}
	rel, err := filepath.Rel(folder, p.dir)
	return err == nil && filepath.IsLocal(rel)
}

// The preview's own output must never replace the memory diagnostic.
func (r *Runner) memoryFailure(p *preview, emit Emit) {
	r.logger.Warn("preview_memory_limit", "preview_id", p.id, "limit_bytes", r.memoryLimit)
	r.finish(p, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_FAILED, failure{
		web.PreviewFailureReason_PREVIEW_FAILURE_REASON_EXITED,
		fmt.Sprintf("The preview exceeded its memory limit of %g GiB.", float64(r.memoryLimit)/(1<<30)),
	})
}

// A new folder at the same path is not the preview's. Without a kernel
// limit, sample the process tree on the same timer.
func (r *Runner) watchPreview(p *preview, dir string, folder os.FileInfo) {
	timer := time.NewTicker(previewPoll)
	defer timer.Stop()
	for {
		select {
		case <-p.exited:
			return
		case <-p.stopped:
			return
		case <-r.ctx.Done():
			return
		case <-timer.C:
		}
		if p.scope == nil && p.memoryBytes() > r.memoryLimit {
			// Stop even if the link is still numbering an earlier report.
			// The leader's exit wakes follow during a probe or while serving.
			p.endOnce.Do(func() {
				p.overLimit = true
				p.stopTree(0)
			})
			return
		}
		current, err := os.Stat(dir)
		if errors.Is(err, os.ErrNotExist) || err == nil && !os.SameFile(folder, current) {
			r.logger.Info("preview_folder_gone", "preview_id", p.id)
			r.mu.Lock()
			p.stop()
			r.mu.Unlock()
			return
		}
	}
}

// Runs reports whether a managed preview runs or starts in a folder.
func (r *Runner) Runs(folder string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.previews {
		if p.in(folder) {
			return true
		}
	}
	return false
}

// Leave stops the managed previews in a folder that is about to be removed and waits until their
// processes ended. No preview starts in the folder until the returned function runs.
func (r *Runner) Leave(ctx context.Context, folder string) (func(), error) {
	if r == nil {
		return func() {}, nil
	}
	r.mu.Lock()
	r.leaving[folder] = true
	var ending []*preview
	for _, p := range r.previews {
		if p.in(folder) {
			p.stop()
			ending = append(ending, p)
		}
	}
	r.mu.Unlock()
	done := func() {
		r.mu.Lock()
		delete(r.leaving, folder)
		r.mu.Unlock()
	}
	for _, p := range ending {
		for !r.over(p) {
			select {
			case <-ctx.Done():
				done()
				return nil, ctx.Err()
			case <-time.After(readyPoll):
			}
		}
	}
	return done, nil
}

// over reports whether the process tree of a stopped preview ended.
func (r *Runner) over(p *preview) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.previews[p.id] != p {
		return true
	}
	if p.stopTree != nil {
		return false
	}
	// A preview of an earlier runner stays held until its report, but its processes end before.
	select {
	case <-p.exited:
		return true
	default:
		return false
	}
}

// Wait for the sandbox to finish installation before starting the port timer.
func (r *Runner) waitInstall(p *preview) bool {
	if p.install == nil || p.install.root == nil {
		return true
	}
	timer := time.NewTimer(r.opts.InstallLimit)
	defer timer.Stop()
	tick := time.NewTicker(readyPoll)
	defer tick.Stop()
	for !p.install.ready() {
		select {
		case <-p.exited:
			return p.install.ready()
		case <-p.stopped:
			return false
		case <-r.ctx.Done():
			return false
		case <-timer.C:
			return false
		case <-tick.C:
		}
	}
	return true
}

// waitReady selects one protocol for the process lifetime. A port accepting
// connections alone is insufficient. Stop and process exit cancel a slow probe.
func (r *Runner) waitReady(p *preview) *endpoint {
	ctx, cancel := context.WithTimeout(r.ctx, r.opts.ReadyLimit)
	defer cancel()
	go func() {
		select {
		case <-p.exited:
		case <-p.stopped:
		case <-ctx.Done():
		}
		cancel()
	}()
	for {
		if ep := p.probe(ctx); ep != nil {
			if ctx.Err() != nil {
				ep.transport.CloseIdleConnections()
				return nil
			}
			return ep
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(readyPoll):
		}
	}
}

// endGroup waits for the leader and reports whether the runner or the kernel
// ended this tree for exceeding its memory limit.
func (r *Runner) endGroup(p *preview) bool {
	for _, stop := range p.childStops {
		stop()
	}
	p.childStops = nil
	p.endOnce.Do(func() { p.stopTree(r.opts.StopGrace) })
	<-p.exited
	p.install.finish()
	memory, failed := p.scope.End()
	if failed {
		p.scope.ResetFailed()
	}
	return p.overLimit || memory
}

// finish reserves the last report before freeing the ID for another start.
func (r *Runner) finish(p *preview, emit Emit, state linkv1.PreviewRunState, detail failure) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.previews[p.id] == p {
		r.endLocked(p.id, emit, state, detail, &p.processRecord)
		delete(r.previews, p.id)
		return true
	}
	return false
}

// endLocked orders reports of the same preview without making the command
// handler wait for the link. A numbered terminal report also covers later
// stop commands for the same run, even while it is still in the outbox.
func (r *Runner) endLocked(id string, emit Emit, state linkv1.PreviewRunState, detail failure, line *record) {
	previous := r.ended[id].pending
	done := make(chan struct{})
	r.ended[id] = endReport{pending: done}
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		defer close(done)
		if previous != nil {
			<-previous
		}
		sent := r.report(emit, id, state, detail)
		if sent && line != nil {
			r.forgetRecord(*line)
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.ended[id].pending != done {
			return
		}
		switch {
		case sent:
			r.ended[id] = endReport{}
		case line != nil:
			r.ended[id] = endReport{retry: line}
		default:
			delete(r.ended, id)
		}
	}()
}

// Withdraw stops launches that lost authority, including those still in preparation.
func (r *Runner) Withdraw(agents, previews bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.previews {
		if !previews || !agents && !p.external {
			p.stop()
			// The server already stopped this share when it withdrew the role.
			// A registered site has no process group to reap. Detach it now so
			// its delayed cleanup cannot refuse or stop a fresh registration.
			if p.external {
				delete(r.previews, p.id)
			}
		}
	}
}

func (p *preview) stop() {
	if p.cancelStart != nil {
		p.cancelStart()
	}
	p.stopOne.Do(func() { close(p.stopped) })
}

// Stop stops a preview. A preview that this runner does not hold is reported as stopped, so that
// the server's record follows the machine.
func (r *Runner) Stop(request *linkv1.StopPreviewCommand, emit Emit) linkv1.CommandOutcome {
	if r == nil || emit == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	id := request.GetPreviewId()
	r.mu.Lock()
	p := r.previews[id]
	if p != nil {
		p.stop()
	} else if last, ok := r.ended[id]; !ok || last.retry != nil {
		r.endLocked(id, emit, linkv1.PreviewRunState_PREVIEW_RUN_STATE_STOPPED, failure{}, last.retry)
	}
	r.mu.Unlock()
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// Shutdown stops every preview of this runner and waits for their groups to end. The previews stay
// in the state file, and the next runner reports them as stopped.
func (r *Runner) Shutdown() {
	if r == nil {
		return
	}
	r.cancel()
	r.wait.Wait()
}

// Managed reports whether the runner owns the launch. Sharing an external
// website does not authorize the browser capture helper.
func (r *Runner) Managed(id string) bool {
	root, _ := r.ManagedCheckout(id)
	return root != ""
}

// ManagedCheckout identifies a running preview by its resolved repository
// root and the approved app folder that serves its root-relative URLs.
func (r *Runner) ManagedCheckout(id string) (root, component string) {
	if r == nil {
		return "", ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.previews[id]
	if p == nil || p.external || p.endpoint == nil {
		return "", ""
	}
	return p.dir, p.component
}

// endpoint returns the protocol and transport bound to a running preview.
func (r *Runner) endpoint(id string) (*endpoint, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.previews[id]
	if p == nil || p.endpoint == nil {
		return nil, false
	}
	select {
	case <-p.stopped:
		return nil, false
	case <-p.exited:
		return nil, false
	default:
		return p.endpoint, true
	}
}

// report emits one state of a preview. A report that the link refuses is written to the log.
func (r *Runner) report(emit Emit, id string, state linkv1.PreviewRunState, detail failure) bool {
	if _, err := emit(r.ctx, observed(id, state, detail)); err != nil {
		if r.ctx.Err() == nil {
			r.logger.Warn("preview_report_failed", "preview_id", id, "message", err.Error())
		}
		return false
	}
	return true
}

func observed(id string, state linkv1.PreviewRunState, detail failure) *linkv1.Event {
	// The outbox stores only a report that names when it happened.
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_PreviewObserved{PreviewObserved: &linkv1.PreviewObserved{
		PreviewId: id, State: state, Error: detail.detail, FailureReason: detail.reason,
	}}}
}

// previewEnvironment is the base environment with PORT set to the preview's port.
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

// forgetRecord removes a process from the state file, unless another process started for its preview.
func (r *Runner) forgetRecord(line record) {
	r.stateMu.Lock()
	defer r.stateMu.Unlock()
	// Windows records only the preview ID. A replacement registers before
	// writing its record, so check while its state file write is excluded.
	r.mu.Lock()
	restarted := r.previews[line.ID] != nil
	r.mu.Unlock()
	if restarted {
		return
	}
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
	if len(kept) == len(lines) {
		return
	}
	if err := r.writeStateLocked(kept); err != nil {
		r.logger.Warn("previews_state_unwritable", "preview_id", line.ID, "message", err.Error())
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
