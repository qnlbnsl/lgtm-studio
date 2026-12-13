package actions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// PinnedVersion is the release of nektos/act that runs the actions. Item s2-rest-F-C confirmed on it,
// in the fixture of this package's tests, what the design names: expressions, a matrix, needs, a
// step that uses a published action, env and continue-on-error.
const PinnedVersion = "0.2.82"

// Limits of a run, from the rules of "Actions".
const (
	// defaultTimeoutMinutes is a job's time limit without timeout-minutes.
	defaultTimeoutMinutes = 60
	// maxTimeoutMinutes is the longest time limit of a job.
	maxTimeoutMinutes = 360
	// stopGrace is the time between the termination signal and the kill.
	stopGrace = 10 * time.Second
	// watchTick is how often the client checks the time limit of the running job.
	watchTick = time.Second
	// maxReason bounds the reason of a run's end.
	maxReason = 512
	// maxPlanName bounds a name of the plan. The plan is cut further when it does not fit a message.
	maxPlanName = 200
	// maxLine is the longest line of the runner's output that the client reads whole.
	maxLine = 4 << 20
	// runsFolder is the folder of the state folder that holds the scratch folder and the record of
	// each run.
	runsFolder = "action-runs"
	// worktreesFolder is the folder of the workspace that holds the temporary worktree of each run.
	worktreesFolder = "actions"
)

// The fixed sentences of a run's end.
const (
	reasonCancelled      = "The run was cancelled."
	reasonClientStopped  = "The client stopped during the run."
	reasonOtherRun       = "The machine runs another action."
	reasonUnknownFolder  = "The machine does not know this checkout."
	reasonNoProgram      = "The machine has no runner of actions."
	reasonWrongProgram   = "The runner of actions on this machine is not version " + PinnedVersion + "."
	reasonWorkspace      = "The workspace holds a folder named actions that is a repository."
	reasonNoCommit       = "The commit of the run is not in the checkout."
	reasonNoFile         = "The action file is not in the commit."
	reasonUnapproved     = "The action file does not match the approved content."
	reasonNotWorkflow    = "The action file is not a workflow."
	reasonTooManyJobs    = "The action has more than 64 jobs."
	reasonTooManySteps   = "A job of the action has more than 64 steps."
	reasonNoStart        = "The runner of actions could not start."
	reasonIsolation      = "The machine could not isolate the action."
	reasonPrepare        = "The machine could not prepare the run."
	reasonRunnerFailed   = "The runner of actions ended with an error."
	reasonMissingNode    = "Node.js (node) is not on the action's search path."
	reasonFailedJobStart = "The job "
)

// Emit numbers one report of a run. It returns after the report has a durable number, or with an
// error when it cannot be numbered or the context ended.
type Emit func(context.Context, *linkv1.Event) (uint64, error)

// Options configure a Runner.
type Options struct {
	// StateDir is the client's state folder. It holds the action cache, run logs and records.
	StateDir string
	// Workspace is the client's workspace. The temporary worktrees go into its folder actions.
	Workspace string
	// Env is the agents' environment. The runner adds the variables of a run.
	Env []string
	// Program is the runner of actions. Empty finds act on the search path.
	Program string
	// SandboxProgram selects the verified sandbox. A nil callback requires the system sandbox.
	SandboxProgram func(context.Context) (string, error)
	// Git is the Git program. Empty finds git on the search path.
	Git string
	// Check resolves the checkout of a run, which must be a checkout that the client knows. Nil
	// takes an absolute folder as it is.
	Check func(ctx context.Context, path string) (string, error)
	// Token returns GITHUB_TOKEN for the registered folder: the token of the account that pushes.
	// Nil, or an empty token, leaves the secret empty.
	Token func(ctx context.Context, folderID string) (string, error)
	// Logger receives the runner's faults. Nil discards them.
	Logger *slog.Logger
	// Minute is the length of a minute of a time limit. Tests shorten it.
	Minute time.Duration
	// StopGrace replaces the 10 seconds between the termination signal and the kill.
	StopGrace time.Duration
	// Tick replaces the second between two checks of a time limit.
	Tick time.Duration
	// ExtraArgs are added to the runner's command line. Tests use it to stand a local folder in for
	// a published action.
	ExtraArgs []string
}

// Runner runs the actions of a machine, one at a time.
type Runner struct {
	opts   Options
	logger *slog.Logger
	ctx    context.Context
	stop   context.CancelFunc
	wait   sync.WaitGroup

	mu      sync.Mutex
	current *run
	earlier []*record
	program string
}

// New returns a Runner. A run that an earlier client left is stopped, its worktree removed, and its
// end is reported by Bind.
func New(opts Options) (*Runner, error) {
	if opts.StateDir == "" || !filepath.IsAbs(opts.StateDir) {
		return nil, errors.New("actions: the state folder must be absolute")
	}
	if opts.Minute <= 0 {
		opts.Minute = time.Minute
	}
	if opts.StopGrace <= 0 {
		opts.StopGrace = stopGrace
	}
	if opts.Tick <= 0 {
		opts.Tick = watchTick
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	ctx, stop := context.WithCancel(context.Background())
	r := &Runner{opts: opts, logger: logger, ctx: ctx, stop: stop}
	if err := os.MkdirAll(r.runsRoot(), 0o700); err != nil {
		stop()
		return nil, err
	}
	if info, err := os.Lstat(r.runsRoot()); err != nil || !info.IsDir() {
		stop()
		return nil, errors.New("actions: invalid run folder")
	}
	r.earlier = r.recoverRecords()
	return r, nil
}

// Shutdown cancels the running action and waits for the runner's work. The end of a run that could
// not be reported stays in its record for the next client.
func (r *Runner) Shutdown() {
	if r == nil {
		return
	}
	r.mu.Lock()
	current := r.current
	r.mu.Unlock()
	if current != nil {
		r.cancelRun(current)
	}
	done := make(chan struct{})
	go func() {
		r.wait.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(r.opts.StopGrace + 5*time.Second):
	}
	r.stop()
}

// Bind reports the end of each run that an earlier client left, and then forgets it. The reports run
// beside the caller, because emit waits until the link numbers them.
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
		for _, rec := range earlier {
			ended := &linkv1.ActionRunEnded{}
			if err := proto.Unmarshal(rec.Ended, ended); err != nil || ended.GetRunId() != rec.RunID {
				ended = &linkv1.ActionRunEnded{RunId: rec.RunID, Outcome: linkv1.RunState_RUN_STATE_ERRORED, Reason: reasonClientStopped}
			}
			if _, err := emit(ctx, endedEvent(ended)); err != nil {
				r.logger.Warn("action_report_failed", "run_id", rec.RunID, "message", err.Error())
				continue
			}
			_ = os.Remove(r.recordPath(rec.RunID))
		}
	}()
}

// Run starts an action. Done means that the run started; its plan, steps and end follow as reports.
// A run that this machine runs already keeps running, and its command is done.
func (r *Runner) Run(request *linkv1.RunAction, emit Emit) linkv1.CommandOutcome {
	if r == nil || emit == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	id := request.GetRunId()
	// A refusal is reported beside the caller, because emit waits until the link numbers it, and
	// the caller is the link's command handler.
	fail := func(reason string) linkv1.CommandOutcome {
		r.wait.Add(1)
		go func() {
			defer r.wait.Done()
			r.emitOne(emit, endedEvent(&linkv1.ActionRunEnded{RunId: id, Outcome: linkv1.RunState_RUN_STATE_ERRORED, Reason: reason}))
		}()
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	if !validRunID(id) || !ValidFile(request.GetFile()) || !ValidCommit(request.GetCommit()) {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	r.mu.Lock()
	if current := r.current; current != nil {
		r.mu.Unlock()
		if current.id == id {
			return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
		}
		return fail(reasonOtherRun)
	}
	r.mu.Unlock()
	main := request.GetCheckoutPath()
	if r.opts.Check != nil {
		ctx, cancel := context.WithTimeout(r.ctx, 30*time.Second)
		resolved, err := r.opts.Check(ctx, main)
		cancel()
		if err != nil {
			return fail(reasonUnknownFolder)
		}
		main = resolved
	}
	program, reason := r.findProgram()
	if reason != "" {
		return fail(reason)
	}
	current := &run{
		runner: r, id: id, main: main, commit: request.GetCommit(), file: request.GetFile(),
		branch: request.GetBranch(), program: program, emit: emit,
		scratch:  filepath.Join(r.runsRoot(), id),
		worktree: filepath.Join(r.opts.Workspace, worktreesFolder, id),
		events:   newQueue(),
		keyed:    make(map[string]int),
		request:  proto.CloneOf(request),
	}
	r.mu.Lock()
	if r.current != nil {
		r.mu.Unlock()
		return fail(reasonOtherRun)
	}
	r.current = current
	r.mu.Unlock()
	if err := r.saveRecord(&record{RunID: id}); err != nil {
		r.logger.Warn("action_record_failed", "run_id", id, "message", err.Error())
	}
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		current.execute()
	}()
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// Cancel stops a run: the runner and every process of the run receive a termination signal, and a
// kill after the grace. A run that the machine does not run is done.
func (r *Runner) Cancel(request *linkv1.CancelActionRun) linkv1.CommandOutcome {
	if r == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	r.mu.Lock()
	current := r.current
	r.mu.Unlock()
	if current != nil && current.id == request.GetRunId() {
		r.cancelRun(current)
	}
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

func (r *Runner) cancelRun(current *run) {
	current.mu.Lock()
	already := current.cancelled
	current.cancelled = true
	pid := current.pid
	current.mu.Unlock()
	if already {
		return
	}
	current.cancelStart()
	r.reap(current.id, pid, "")
}

func (r *Runner) emitOne(emit Emit, event *linkv1.Event) bool {
	if _, err := emit(r.ctx, event); err != nil {
		if r.ctx.Err() == nil {
			r.logger.Warn("action_report_failed", "message", err.Error())
		}
		return false
	}
	return true
}

// findProgram finds the runner of actions and checks its version once.
func (r *Runner) findProgram() (string, string) {
	r.mu.Lock()
	known := r.program
	r.mu.Unlock()
	if known != "" {
		return known, ""
	}
	program := r.opts.Program
	if program == "" {
		if executable, err := os.Executable(); err == nil {
			sibling := filepath.Join(filepath.Dir(executable), "lgtm-act")
			if info, err := os.Stat(sibling); err == nil && info.Mode().IsRegular() {
				program = sibling
			}
		}
	}
	if program == "" {
		found, err := exec.LookPath("act")
		if err != nil {
			return "", reasonNoProgram
		}
		program = found
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	// Version discovery needs no checkout, workflow, agent variables or owner configuration.
	cmd.Dir = r.runsRoot()
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + r.runsRoot(), "ACT_DISABLE_VERSION_CHECK=1"}
	out, err := cmd.Output()
	if err != nil {
		return "", reasonNoProgram
	}
	if strings.TrimSpace(string(out)) != "act version "+PinnedVersion {
		return "", reasonWrongProgram
	}
	r.mu.Lock()
	r.program = program
	r.mu.Unlock()
	return program, ""
}

func (r *Runner) runsRoot() string { return filepath.Join(r.opts.StateDir, runsFolder) }

func (r *Runner) recordPath(id string) string { return filepath.Join(r.runsRoot(), id+".json") }

// record is the file of a run in the state folder. It lives from the start of the run until its end
// is reported, so that the next client finds a run that a stop cut off.
type record struct {
	RunID    string `json:"run_id"`
	Main     string `json:"main"`
	Worktree string `json:"worktree"`
	Scratch  string `json:"scratch"`
	// Ended is the end of the run, kept when the client stopped before the link numbered it.
	Ended []byte `json:"ended,omitempty"`
}

func (r *Runner) saveRecord(rec *record) error {
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	path := r.recordPath(rec.RunID)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// recoverRecords reads the records of runs that an earlier client left. A run that did not end is
// stopped: every process of it receives a termination signal and a kill, and its worktree and scratch
// folder are removed. Its end becomes errored.
func (r *Runner) recoverRecords() []*record {
	entries, err := os.ReadDir(r.runsRoot())
	if err != nil {
		return nil
	}
	var out []*record
	for _, entry := range entries {
		name := entry.Name()
		id, ok := strings.CutSuffix(name, ".json")
		if !ok || !validRunID(id) || !entry.Type().IsRegular() {
			if strings.HasSuffix(name, ".json.tmp") || (entry.IsDir() && validRunID(name) && !fileExists(r.recordPath(name))) {
				_ = os.RemoveAll(filepath.Join(r.runsRoot(), name))
			}
			continue
		}
		data, err := os.ReadFile(filepath.Join(r.runsRoot(), name))
		rec := &record{}
		if err != nil || json.Unmarshal(data, rec) != nil || rec.RunID != id {
			rec = &record{RunID: id}
		}
		if len(rec.Ended) == 0 {
			r.reap(id, 0, "")
			ended, _ := proto.Marshal(&linkv1.ActionRunEnded{RunId: id, Outcome: linkv1.RunState_RUN_STATE_ERRORED, Reason: reasonClientStopped})
			rec.Ended = ended
			_ = r.saveRecord(rec)
		}
		r.wait.Add(1)
		go func(rec *record) {
			defer r.wait.Done()
			// The processes have the grace to end before their folders go.
			select {
			case <-time.After(r.opts.StopGrace):
			case <-r.ctx.Done():
			}
			r.removeWorktree(rec.Main, rec.Worktree)
			if rec.Scratch != "" && filepath.Dir(rec.Scratch) == r.runsRoot() {
				_ = os.RemoveAll(rec.Scratch)
			}
		}(rec)
		out = append(out, rec)
	}
	return out
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (r *Runner) git() string {
	if r.opts.Git != "" {
		return r.opts.Git
	}
	found, err := exec.LookPath("git")
	if err != nil {
		return "git"
	}
	return found
}

// gitIn runs Git in a folder without the repository's hooks, and returns its combined output.
func (r *Runner) gitIn(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	full := append([]string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)
	cmd := exec.CommandContext(ctx, r.git(), full...)
	cmd.Dir = dir
	env := make([]string, 0, len(os.Environ())+2)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			env = append(env, entry)
		}
	}
	cmd.Env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	return cmd.CombinedOutput()
}

// removeWorktree removes a run's temporary worktree and the repository's note of it.
func (r *Runner) removeWorktree(main, worktree string) {
	if worktree == "" || filepath.Base(filepath.Dir(worktree)) != worktreesFolder {
		return
	}
	ctx := context.WithoutCancel(r.ctx)
	if main != "" {
		_, _ = r.gitIn(ctx, main, "worktree", "remove", "--force", worktree)
	}
	_ = os.RemoveAll(worktree)
	if main != "" {
		_, _ = r.gitIn(ctx, main, "worktree", "prune")
	}
}

// run is one run of an action.
type run struct {
	runner   *Runner
	id       string
	main     string
	commit   string
	file     string
	branch   string
	program  string
	emit     Emit
	scratch  string
	worktree string
	events   *queue
	request  *linkv1.RunAction

	mu        sync.Mutex
	cancelled bool
	pid       int
	cmdCancel context.CancelFunc

	// The plan and what the runner reported, which only the reader changes.
	jobs    []*jobState
	keyed   map[string]int
	dynamic map[string]Job
	planErr string
	pending *linkv1.ActionStepChanged
	pendJob int
	logs    *runLogs
	counts  *Counts
	last    string
	// running is the index of the job that runs, or -1.
	running int
}

// jobState is one planned job: a job of the file, or one combination of its matrix.
type jobState struct {
	plan        *linkv1.ActionJobPlan
	job         Job
	matrix      string
	assigned    bool
	started     time.Time
	ended       bool
	result      string
	refused     bool
	timedOut    bool
	missingNode bool
	steps       []stepState
}

type stepState struct{ started, ended bool }

func (c *run) cancelStart() {
	c.mu.Lock()
	cancel := c.cmdCancel
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// execute prepares the run, runs it, and reports its end.
func (c *run) execute() {
	r := c.runner
	emitted := make(chan struct{})
	go func() {
		defer close(emitted)
		for {
			event, ok := c.events.pop()
			if !ok {
				return
			}
			r.emitOne(c.emit, event)
		}
	}()
	ended := c.runAll()
	// The end is kept in the record before it is reported, so that a stop between the two does not
	// lose it.
	data, _ := proto.Marshal(ended)
	_ = r.saveRecord(&record{RunID: c.id, Ended: data})
	c.events.close()
	<-emitted
	r.mu.Lock()
	if r.current == c {
		r.current = nil
	}
	r.mu.Unlock()
	if r.emitOne(c.emit, endedEvent(ended)) {
		_ = os.Remove(r.recordPath(c.id))
	}
}

// runAll runs the action and returns its end.
func (c *run) runAll() *linkv1.ActionRunEnded {
	r := c.runner
	ended := func(state linkv1.RunState, reason string) *linkv1.ActionRunEnded {
		return &linkv1.ActionRunEnded{RunId: c.id, Outcome: state, Reason: cut(reason, maxReason)}
	}
	errored := func(reason string) *linkv1.ActionRunEnded { return ended(linkv1.RunState_RUN_STATE_ERRORED, reason) }
	if c.isCancelled() {
		return ended(linkv1.RunState_RUN_STATE_CANCELLED, reasonCancelled)
	}
	// The run's worktree is made only from the folder that the command names (issues 1718 and
	// 2033).
	if err := folders.CheckTarget(r.ctx, c.request.GetCheckoutPath(), c.request.GetFolderTarget()); err != nil {
		return errored(err.Error())
	}
	program, err := r.sandboxProgram()
	if err != nil {
		return errored(reasonIsolation)
	}
	parent := filepath.Join(r.opts.Workspace, worktreesFolder)
	if r.opts.Workspace == "" || !filepath.IsAbs(r.opts.Workspace) {
		return errored(reasonPrepare)
	}
	if fileExists(filepath.Join(parent, ".git")) {
		return errored(reasonWorkspace)
	}
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return errored(reasonPrepare)
	}
	if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
		return errored(reasonPrepare)
	}
	if err := os.Mkdir(c.scratch, 0o700); err != nil {
		return errored(reasonPrepare)
	}
	defer os.RemoveAll(c.scratch)
	if err := os.Mkdir(c.worktree, 0o700); err != nil {
		return errored(reasonPrepare)
	}
	defer os.RemoveAll(c.worktree)
	if err := r.saveRecord(&record{RunID: c.id, Worktree: c.worktree, Scratch: c.scratch}); err != nil {
		return errored(reasonPrepare)
	}
	artifacts := filepath.Join(c.scratch, "artifacts")
	cache := filepath.Join(c.scratch, "cache")
	for _, folder := range []string{cache, filepath.Join(c.scratch, "reports"), artifacts, filepath.Join(c.scratch, "home"), filepath.Join(c.scratch, "tmp")} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			return errored(reasonPrepare)
		}
	}
	if err := c.checkoutCommit(); err != nil {
		return errored(reasonNoCommit)
	}
	opened, err := os.OpenRoot(c.worktree)
	if err != nil {
		return errored(reasonPrepare)
	}
	dir, err := openWorkflows(opened)
	_ = opened.Close()
	if err != nil {
		return errored(reasonNoFile)
	}
	data, err := readRegular(dir, filepath.Base(c.file))
	_ = dir.Close()
	if err != nil {
		return errored(reasonNoFile)
	}
	// Parse and prepare only the bytes we verified, before loading a token
	// or fetching any published actions. An older command has no approval.
	if workflowDigest(data) != c.request.GetWorkflowSha256() {
		return errored(reasonUnapproved)
	}
	workflow := Parse(c.file, data)
	if workflow.root == nil || len(workflow.Jobs) == 0 {
		return errored(reasonNotWorkflow)
	}
	if events := unsupportedTriggers(mapValue(workflow.root.Content[0], "on")); len(events) > 0 {
		return errored("The action requires the unsupported trigger " + events[0] + ".")
	}
	event, payload, eventArgs, err := c.event(workflow)
	if err != nil {
		return errored("The action event or its inputs are not supported.")
	}
	plan, reason := c.makePlan(workflow)
	if reason != "" {
		return errored(reason)
	}
	repository := runRepository(c.request.GetRepository(), c.main)
	workflow.LocalCheckout(repository)
	prepared, err := workflow.Prepare()
	if err != nil {
		return errored(reasonNotWorkflow)
	}
	copyPath := filepath.Join(c.scratch, "workflow.yml")
	none := filepath.Join(c.scratch, "none")
	secrets := filepath.Join(c.scratch, "secrets")
	token := ""
	if r.opts.Token != nil && c.request.GetFolderId() != "" {
		ctx, cancel := context.WithTimeout(r.ctx, 15*time.Second)
		if found, err := r.opts.Token(ctx, c.request.GetFolderId()); err == nil && !strings.ContainsAny(found, "\n\r\x00") {
			token = found
		}
		cancel()
	}
	// An explicit empty value stops act from looking up a credential through the GitHub command.
	secretText := "GITHUB_TOKEN=" + token + "\n"
	for path, text := range map[string]string{copyPath: string(prepared), none: "", secrets: secretText,
		filepath.Join(c.scratch, "event.json"): string(payload)} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			return errored(reasonPrepare)
		}
	}
	logs, err := openLogs(LogsRoot(r.opts.StateDir), c.id, plan)
	if err != nil {
		return errored(reasonPrepare)
	}
	c.logs = logs
	defer logs.close()
	c.counts = NewCounts(filepath.Join(c.scratch, "reports"))
	c.events.push(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ActionRunStarted{ActionRunStarted: &linkv1.ActionRunStarted{RunId: c.id, Jobs: plan}}})

	usePrefilledCache := c.prefillActionCache(workflow, cache)
	port, err := artifactPort()
	if err != nil {
		return errored(reasonPrepare)
	}
	args := []string{event, "-W", copyPath, "-C", c.worktree, "--json",
		"-P", hostLabel + "=-self-hosted",
		// The isolated checkout holds only the requested commit. Include its
		// private Git metadata and every tracked file, even ignored paths.
		"--use-gitignore=false",
		"--action-cache-path", cache,
		"--artifact-server-path", artifacts, "--artifact-server-addr", artifactAddress, "--artifact-server-port", port,
		"--no-cache-server", "--concurrent-jobs", "1",
		"--secret-file", secrets, "--env-file", none, "--var-file", none, "--input-file", none}
	if usePrefilledCache {
		args = append(args, "--action-offline-mode")
	}
	args = append(args, eventArgs...)
	// The repository comes from the server's record, so that a remote that is a local path, or none,
	// does not become the repository's name.
	owner, _, _ := strings.Cut(repository, "/")
	args = append(args, "--env", "GITHUB_REPOSITORY="+repository, "--env", "GITHUB_REPOSITORY_OWNER="+owner)
	if c.branch != "" {
		args = append(args, "--env", "GITHUB_REF_NAME="+c.branch)
	}
	args = append(args, r.opts.ExtraArgs...)
	ctx, cancel := context.WithCancel(context.WithoutCancel(r.ctx))
	defer cancel()
	cmd, err := c.isolatedCommand(ctx, program, args)
	if err != nil {
		return errored(reasonIsolation)
	}
	// The runner and its own children are a process group, which a cancellation signals. Each step
	// runs in a session of its own, which the client finds by the run's variable LGTM_RUN_ID.
	cmd.Cancel = func() error { return signalGroup(cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = r.opts.StopGrace + time.Second
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	reader, writer, err := os.Pipe()
	if err != nil {
		return errored(reasonNoStart)
	}
	cmd.Stdout, cmd.Stderr = writer, writer
	c.mu.Lock()
	if c.cancelled {
		c.mu.Unlock()
		_ = reader.Close()
		_ = writer.Close()
		c.skipAll()
		return ended(linkv1.RunState_RUN_STATE_CANCELLED, reasonCancelled)
	}
	err = cmd.Start()
	if err == nil {
		c.pid = cmd.Process.Pid
		c.cmdCancel = cancel
	}
	c.mu.Unlock()
	_ = writer.Close()
	if err != nil {
		_ = reader.Close()
		return errored(reasonNoStart)
	}
	watched, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		c.watch(watched)
	}()
	c.read(reader)
	_ = reader.Close()
	waitErr := cmd.Wait()
	close(watched)
	<-stopped
	// Background processes of the run that outlived their step end with the run.
	r.reap(c.id, 0, "")
	return c.finish(waitErr)
}

// environment is the agents' environment with the variables of a run.
func (c *run) environment() []string {
	env := make([]string, 0, len(c.runner.opts.Env)+10)
	for _, entry := range c.runner.opts.Env {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "LGTM_") || strings.HasPrefix(name, "ACT_") || strings.HasPrefix(name, "DOCKER_") ||
			strings.HasPrefix(name, "XDG_") || strings.HasPrefix(name, "GIT_") {
			continue
		}
		switch name {
		case "HOME", "TMP", "TEMP", "TMPDIR", "SSH_AUTH_SOCK", "DBUS_SESSION_BUS_ADDRESS", "GITHUB_TOKEN", "GITHUB_JOB", "CI", "PAGER":
			continue
		}
		env = append(env, entry)
	}
	return append(env,
		"HOME="+filepath.Join(c.scratch, "home"),
		"TMPDIR="+filepath.Join(c.scratch, "tmp"),
		"TMP="+filepath.Join(c.scratch, "tmp"),
		"TEMP="+filepath.Join(c.scratch, "tmp"),
		"CI=true",
		"LGTM_RUN_ID="+c.id,
		"LGTM_TEST_REPORTS="+filepath.Join(c.scratch, "reports"),
		"ACT_DISABLE_VERSION_CHECK=1",
		// The runner gives each step a terminal, so a program that pages its output would wait.
		"PAGER=cat", "GIT_PAGER=cat", "GIT_TERMINAL_PROMPT=0",
	)
}

func (c *run) isCancelled() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cancelled
}

// makePlan makes the plan of the run: each job of the file, or each combination of its matrix that
// the file writes out, with its steps.
func (c *run) makePlan(workflow *Workflow) ([]*linkv1.ActionJobPlan, string) {
	var plan []*linkv1.ActionJobPlan
	c.dynamic = make(map[string]Job)
	if len(workflow.Jobs) > MaxJobs {
		return nil, reasonTooManyJobs
	}
	for _, job := range workflow.Jobs {
		if len(job.Steps) > MaxSteps {
			return nil, reasonTooManySteps
		}
		if job.DynamicMatrix {
			c.dynamic[job.ID] = job
			continue
		}
		combos := job.Matrix
		if len(combos) == 0 {
			combos = []map[string]any{nil}
		}
		for _, combo := range combos {
			if len(plan) == MaxJobs {
				return nil, reasonTooManyJobs
			}
			state := newJobState(job, combo)
			plan = append(plan, state.plan)
			c.jobs = append(c.jobs, state)
		}
	}
	// A plan that does not fit a message has its names cut further.
	for limit := maxPlanName / 2; proto.Size(&linkv1.ActionRunStarted{RunId: c.id, Jobs: plan}) > replyLimit && limit >= 8; limit /= 2 {
		for _, entry := range plan {
			entry.Name = cut(entry.Name, limit)
			for i := range entry.Steps {
				entry.Steps[i] = cut(entry.Steps[i], limit)
			}
		}
	}
	c.running = -1
	return plan, ""
}

func newJobState(job Job, matrix map[string]any) *jobState {
	name := jobName(job, matrix)
	entry := &linkv1.ActionJobPlan{Id: cut(job.ID, maxPlanName), Name: cut(name, maxPlanName)}
	for _, step := range job.Steps {
		entry.Steps = append(entry.Steps, cut(step, maxPlanName))
	}
	return &jobState{plan: entry, job: job, matrix: canonical(matrix), steps: make([]stepState, len(job.Steps))}
}

// matrixReference matches an expression that is one value of the matrix, such as ${{ matrix.os }},
// ${{ matrix['os'] }} or ${{ matrix.config.name }}, also over several lines.
var matrixReference = regexp.MustCompile(`(?s)\$\{\{\s*matrix(?:\.([A-Za-z0-9_-]+)|\[\s*'([^']*)'\s*\])((?:\.[A-Za-z0-9_-]+)*)\s*\}\}`)

// jobName names a planned job as GitHub does. A name that refers to the matrix shows the values of
// its combination in place of each reference. Any other name of a job with a matrix has the
// combination's values appended. A name that keeps another expression, which only the runner can
// evaluate, is the job's key.
func jobName(job Job, matrix map[string]any) string {
	referred := false
	name := matrixReference.ReplaceAllStringFunc(job.Name, func(match string) string {
		referred = true
		parts := matrixReference.FindStringSubmatch(match)
		key := parts[1]
		if key == "" {
			key = parts[2]
		}
		var value any = matrix[key]
		for _, field := range strings.Split(strings.TrimPrefix(parts[3], "."), ".") {
			if field == "" {
				continue
			}
			object, ok := value.(map[string]any)
			if !ok {
				value = nil
				break
			}
			value = object[field]
		}
		return matrixText(value)
	})
	if strings.Contains(name, "${{") {
		name = job.ID
	}
	if matrix != nil && !referred {
		name += " (" + matrixLabel(matrix) + ")"
	}
	return name
}

// matrixText writes one value of a matrix in a name: a text as it is, nothing for a missing value,
// and any other value in its JSON form.
func matrixText(value any) string {
	switch v := value.(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return strings.Trim(canonical(v), "\"")
	}
}

// actLine is one line of the runner's JSON output.
type actLine struct {
	Job        string         `json:"job"`
	JobID      string         `json:"jobID"`
	Matrix     map[string]any `json:"matrix"`
	Msg        string         `json:"msg"`
	Raw        bool           `json:"raw_output"`
	Stage      string         `json:"stage"`
	StepID     []string       `json:"stepID"`
	StepResult string         `json:"stepResult"`
	JobResult  string         `json:"jobResult"`
	Level      string         `json:"level"`
}

// read follows the runner's output until it ends.
func (c *run) read(output io.Reader) {
	buffered := bufio.NewReaderSize(output, 64<<10)
	for {
		line, err := readLine(buffered)
		if len(line) > 0 {
			c.handle(line)
		}
		if err != nil {
			break
		}
	}
	c.flushPending()
}

// readLine reads one line, of at most maxLine bytes; the rest of a longer line is dropped.
func readLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		part, err := reader.ReadSlice('\n')
		if len(line)+len(part) <= maxLine {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(line, "\r\n"), err
	}
}

// handle takes one line of the runner's output.
func (c *run) handle(text []byte) {
	var line actLine
	if len(text) == 0 || text[0] != '{' || json.Unmarshal(text, &line) != nil {
		if trimmed := strings.TrimSpace(string(text)); trimmed != "" {
			c.last = trimmed
		}
		return
	}
	if line.JobID == "" {
		if line.Level == "error" || line.Level == "fatal" {
			c.last = strings.TrimSpace(line.Msg)
		}
		return
	}
	index := c.jobOf(&line)
	if index < 0 {
		return
	}
	job := c.jobs[index]
	// The pinned runner reports a failed executable lookup as an error as well as step output.
	// Only the error establishes the cause. A step can print the same words in its output.
	if !line.Raw && line.Level == "error" && strings.TrimSpace(line.Msg) == "Cannot find: node in PATH" {
		job.missingNode = true
	}
	c.mu.Lock()
	if job.started.IsZero() {
		job.started = time.Now()
	}
	c.running = index
	c.mu.Unlock()
	step := -1
	if len(line.StepID) > 0 {
		for n, id := range job.job.StepIDs {
			if id == line.StepID[0] {
				step = n
				break
			}
		}
		if line.StepID[0] == refusedStep {
			job.refused = true
		}
	}
	// A line that is not the exit status of a step that just ended reports that step's end.
	if c.pending != nil && !(step >= 0 && c.pendJob == index && uint32(step) == c.pending.Step && line.Level == "error") {
		c.flushPending()
	}
	if step >= 0 {
		c.stepLine(index, step, &line)
	}
	if line.JobResult != "" {
		c.flushPending()
		c.endJob(index, line.JobResult, true)
	}
}

// stepLine takes a line of one step: its output, its start and its end.
func (c *run) stepLine(index, step int, line *actLine) {
	job := c.jobs[index]
	state := &job.steps[step]
	whole := len(line.StepID) == 1
	switch {
	case line.Raw:
		c.logs.write(uint32(index), uint32(step), []byte(line.Msg))
	case line.Level == "error":
		message := strings.TrimRight(line.Msg, "\n")
		c.logs.write(uint32(index), uint32(step), []byte(message+"\n"))
		if c.pending != nil && c.pendJob == index && c.pending.Step == uint32(step) {
			if code, ok := exitStatus(message); ok {
				c.pending.ExitCode = &code
			}
			c.flushPending()
		}
		return
	}
	if line.Stage != "Main" || !whole {
		return
	}
	if !state.started {
		state.started = true
		c.change(index, step, linkv1.RunState_RUN_STATE_RUNNING, nil)
	}
	if line.StepResult != "" && !state.ended {
		state.ended = true
		result := stepResult(line.StepResult)
		if result == linkv1.RunState_RUN_STATE_FAILED && c.isCancelled() {
			// A step that the cancellation stopped was cancelled.
			result = linkv1.RunState_RUN_STATE_CANCELLED
		}
		c.pending = &linkv1.ActionStepChanged{RunId: c.id, Job: uint32(index), Step: uint32(step), State: result}
		c.pendJob = index
	}
}

// exitStatus reads the runner's line "exit status N".
func exitStatus(message string) (int32, bool) {
	text, ok := strings.CutPrefix(strings.TrimSpace(message), "exit status ")
	if !ok {
		return 0, false
	}
	code, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, false
	}
	return int32(code), true
}

func stepResult(result string) linkv1.RunState {
	switch result {
	case "success":
		return linkv1.RunState_RUN_STATE_PASSED
	case "skipped":
		return linkv1.RunState_RUN_STATE_SKIPPED
	case "cancelled":
		return linkv1.RunState_RUN_STATE_CANCELLED
	}
	return linkv1.RunState_RUN_STATE_FAILED
}

func (c *run) flushPending() {
	if c.pending == nil {
		return
	}
	c.events.push(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: c.pending}})
	c.pending = nil
}

func (c *run) change(job, step int, state linkv1.RunState, code *int32) {
	c.events.push(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ActionStepChanged{ActionStepChanged: &linkv1.ActionStepChanged{
		RunId: c.id, Job: uint32(job), Step: uint32(step), State: state, ExitCode: code,
	}}})
}

// endJob closes a job: each step that never started was skipped, and one that did not end ended as
// the job did. The job's test reports are counted, and its leftover processes end.
func (c *run) endJob(index int, result string, leftovers bool) {
	job := c.jobs[index]
	if job.ended {
		return
	}
	c.mu.Lock()
	job.ended = true
	job.result = result
	if c.running == index {
		c.running = -1
	}
	cancelled := c.cancelled
	c.mu.Unlock()
	for n := range job.steps {
		state := &job.steps[n]
		switch {
		case !state.started:
			state.started, state.ended = true, true
			c.change(index, n, linkv1.RunState_RUN_STATE_SKIPPED, nil)
		case !state.ended:
			state.ended = true
			outcome := linkv1.RunState_RUN_STATE_FAILED
			if cancelled {
				outcome = linkv1.RunState_RUN_STATE_CANCELLED
			}
			c.change(index, n, outcome, nil)
		}
	}
	if !leftovers {
		return
	}
	c.counts.Gather()
	c.mu.Lock()
	pid := c.pid
	c.mu.Unlock()
	// Job completion is asynchronous. The next job may already have started,
	// and act itself runs in a child of the sandbox process. Match only steps
	// of this job. Matrix siblings share GITHUB_JOB, so clean them at run end.
	if !job.job.DynamicMatrix && len(job.job.Matrix) <= 1 {
		c.runner.reap(c.id, pid, job.job.ID)
	}
}

// skipAll reports every step that never ran as skipped.
func (c *run) skipAll() {
	for index := range c.jobs {
		c.endJob(index, "skipped", false)
	}
}

// jobOf finds the planned job of a line: the job of the file with the same combination of its
// matrix, or the first one of that job that no other line took.
func (c *run) jobOf(line *actLine) int {
	key := line.JobID + "\x00" + strings.TrimSpace(line.Job)
	if index, ok := c.keyed[key]; ok {
		return index
	}
	if job, dynamic := c.dynamic[line.JobID]; dynamic {
		index := c.addJob(newJobState(job, line.Matrix))
		if index >= 0 {
			c.keyed[key] = index
		}
		return index
	}
	matrix := canonical(line.Matrix)
	pick := -1
	for i, job := range c.jobs {
		if job.job.ID == line.JobID && !job.assigned && job.matrix == matrix {
			pick = i
			break
		}
	}
	if pick < 0 {
		for i, job := range c.jobs {
			if job.job.ID == line.JobID && !job.assigned {
				pick = i
				break
			}
		}
	}
	if pick < 0 {
		for i, job := range c.jobs {
			if job.job.ID == line.JobID {
				pick = i
				break
			}
		}
	}
	if pick >= 0 {
		c.jobs[pick].assigned = true
		c.keyed[key] = pick
	}
	return pick
}

func (c *run) addJob(job *jobState) int {
	index := len(c.jobs)
	if index >= MaxJobs {
		c.planErr = reasonTooManyJobs
		return -1
	}
	if err := c.logs.addJob(index, job.plan); err != nil {
		c.planErr = reasonPrepare
		return -1
	}
	c.mu.Lock()
	c.jobs = append(c.jobs, job)
	c.mu.Unlock()
	offset := uint32(index)
	c.events.push(&linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ActionRunStarted{
		ActionRunStarted: &linkv1.ActionRunStarted{RunId: c.id, JobOffset: &offset, Jobs: []*linkv1.ActionJobPlan{job.plan}},
	}})
	return index
}

// watch stops the running job's processes while the job runs longer than its time limit.
func (c *run) watch(done <-chan struct{}) {
	r := c.runner
	ticker := time.NewTicker(r.opts.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ticker.C:
		}
		c.mu.Lock()
		index, pid := c.running, c.pid
		var overdue string
		if index >= 0 {
			job := c.jobs[index]
			if !job.ended && time.Since(job.started) > time.Duration(limitMinutes(job.job.TimeoutMinutes)*float64(r.opts.Minute)) {
				job.timedOut = true
				overdue = job.job.ID
			}
		}
		c.mu.Unlock()
		if overdue != "" {
			r.reap(c.id, pid, overdue)
		}
	}
}

// limitMinutes is a job's time limit in minutes: its timeout-minutes, 60 by default, 360 at most.
func limitMinutes(own float64) float64 {
	if own <= 0 {
		own = defaultTimeoutMinutes
	}
	return min(own, maxTimeoutMinutes)
}

// finish closes the jobs and returns the run's end.
func (c *run) finish(waitErr error) *linkv1.ActionRunEnded {
	c.flushPending()
	cancelled := c.isCancelled()
	for index, job := range c.jobs {
		if !job.ended {
			c.endJob(index, "", false)
		}
	}
	c.counts.Gather()
	out := &linkv1.ActionRunEnded{RunId: c.id, Tests: c.counts.Tests()}
	var failed, timedOut, refused *jobState
	var missingNode bool
	for _, job := range c.jobs {
		if job.timedOut && timedOut == nil {
			timedOut = job
		}
		if job.refused && refused == nil {
			refused = job
		}
		if job.result == "failure" {
			if failed == nil {
				failed = job
			}
			missingNode = missingNode || job.missingNode
		}
	}
	switch {
	case cancelled:
		out.Outcome, out.Reason = linkv1.RunState_RUN_STATE_CANCELLED, reasonCancelled
	case c.planErr != "":
		out.Outcome, out.Reason = linkv1.RunState_RUN_STATE_ERRORED, c.planErr
	case timedOut != nil:
		out.Outcome = linkv1.RunState_RUN_STATE_FAILED
		out.Reason = fmt.Sprintf("The job %s ran longer than its limit of %s minutes.", timedOut.plan.GetName(),
			strconv.FormatFloat(limitMinutes(timedOut.job.TimeoutMinutes), 'f', -1, 64))
	case refused != nil:
		out.Outcome = linkv1.RunState_RUN_STATE_FAILED
		out.Reason = fmt.Sprintf("The job %s uses the key %s, which the machine does not run.", refused.plan.GetName(), refused.job.Refused)
	case missingNode:
		out.Outcome, out.Reason = linkv1.RunState_RUN_STATE_FAILED, reasonMissingNode
	case failed != nil:
		out.Outcome = linkv1.RunState_RUN_STATE_FAILED
		out.Reason = reasonFailedJobStart + failed.plan.GetName() + " errored."
	case waitErr != nil:
		// The runner's own last line can name folders of the machine, so it goes to the client's
		// log and the reason stays a fixed sentence.
		out.Outcome, out.Reason = linkv1.RunState_RUN_STATE_ERRORED, reasonRunnerFailed
		c.runner.logger.Warn("action_runner_failed", "run_id", c.id, "message", cut(c.last, maxReason))
	default:
		out.Outcome = linkv1.RunState_RUN_STATE_PASSED
	}
	out.Reason = cut(out.Reason, maxReason)
	return out
}

func endedEvent(ended *linkv1.ActionRunEnded) *linkv1.Event {
	return &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_ActionRunEnded{ActionRunEnded: ended}}
}

// ValidCommit says whether a name is a full commit identifier of SHA-1 or SHA-256 in lowercase.
func ValidCommit(name string) bool {
	if len(name) != 40 && len(name) != 64 {
		return false
	}
	for _, r := range name {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// reap ends a job and its process groups, or the entire run for an empty job.
func (r *Runner) reap(runID string, runnerPID int, job string) {
	targets := runProcesses(runID, job)
	withRunner := job == ""
	if withRunner && runnerPID > 0 {
		targets = append(targets, runnerPID)
	}
	own := os.Getpid()
	ownGroup := syscall.Getpgrp()
	var pids, groups []int
	seen := make(map[int]bool)
	for _, pid := range targets {
		if pid <= 1 || pid == own || (!withRunner && pid == runnerPID) || seen[pid] {
			continue
		}
		seen[pid] = true
		pids = append(pids, pid)
		group, err := syscall.Getpgid(pid)
		if err != nil || group <= 1 || group == ownGroup || seen[-group] {
			continue
		}
		if !withRunner && group == runnerPID {
			continue
		}
		seen[-group] = true
		groups = append(groups, group)
	}
	if len(pids) == 0 && len(groups) == 0 {
		return
	}
	signalAll := func(sig syscall.Signal) {
		for _, group := range groups {
			_ = syscall.Kill(-group, sig)
		}
		for _, pid := range pids {
			_ = syscall.Kill(pid, sig)
		}
	}
	signalAll(syscall.SIGTERM)
	r.wait.Add(1)
	go func() {
		defer r.wait.Done()
		timer := time.NewTimer(r.opts.StopGrace)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-r.ctx.Done():
		}
		signalAll(syscall.SIGKILL)
	}()
}

// signalGroup signals a process group.
func signalGroup(pid int, sig syscall.Signal) error {
	if pid <= 1 {
		return nil
	}
	return syscall.Kill(-pid, sig)
}

// runProcesses lists the processes whose environment holds LGTM_RUN_ID of the run. Linux reads
// /proc, and macOS asks ps for the environments of the user's processes.
func runProcesses(runID, job string) []int {
	if !validRunID(runID) {
		return nil
	}
	marker := "LGTM_RUN_ID=" + runID
	if runtime.GOOS != "linux" {
		return psProcesses(marker, job)
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 {
			continue
		}
		data, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		if err != nil {
			continue
		}
		found, matches := false, job == ""
		for field := range bytes.SplitSeq(data, []byte{0}) {
			found = found || string(field) == marker
			matches = matches || string(field) == "GITHUB_JOB="+job
			if found && matches {
				out = append(out, pid)
				break
			}
		}
	}
	return out
}

// psProcesses lists the processes whose environment, as ps shows it after the command, holds the
// marker.
func psProcesses(marker, job string) []int {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-A", "-E", "-ww", "-o", "pid=", "-o", "command=").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for line := range strings.SplitSeq(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		found, matches := false, job == ""
		for _, field := range fields[1:] {
			found = found || field == marker
			matches = matches || field == "GITHUB_JOB="+job
		}
		if !found || !matches {
			continue
		}
		if pid, err := strconv.Atoi(fields[0]); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// queue holds the reports of a run in their order until the link numbers them. It never blocks the
// reader of the runner's output.
type queue struct {
	mu     sync.Mutex
	ready  *sync.Cond
	items  []*linkv1.Event
	closed bool
}

func newQueue() *queue {
	q := &queue{}
	q.ready = sync.NewCond(&q.mu)
	return q
}

func (q *queue) push(event *linkv1.Event) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	q.items = append(q.items, event)
	q.ready.Signal()
}

func (q *queue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.ready.Broadcast()
}

func (q *queue) pop() (*linkv1.Event, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.items) == 0 && !q.closed {
		q.ready.Wait()
	}
	if len(q.items) == 0 {
		return nil, false
	}
	event := q.items[0]
	q.items = q.items[1:]
	return event, true
}
