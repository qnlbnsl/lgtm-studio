// Package testrun is the runner of a machine with the role Tests (stage 2, part 11). It runs the
// jobs ListTests and RunTestPart that the server sends, one at a time: it fetches the job's source,
// prepares it, lists or runs its items side by side, and reports their results.
package testrun

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
)

// Emit numbers one report of a job. It returns after the report has a durable number, or with
// an error when it cannot be numbered or the context ended.
type Emit func(context.Context, *linkv1.Event) (uint64, error)

// Options configures a runner.
type Options struct {
	// SandboxProgram resolves the verified system or pinned sandbox for each job.
	SandboxProgram func(context.Context) (string, error)
	// StateDir is the runner's state folder. The agent supervisor keeps its folders under tests/ there.
	StateDir string
	// DisableToolInstall restricts tool selection to existing installations.
	DisableToolInstall bool
	// Env is the runner's environment that a test process may get, from BaseEnvironment.
	Env []string
	// SystemEnv is the environment of the runner's own helpers: Docker, systemd and the PostgreSQL
	// programs. It holds the search path, the user's home and runtime folders, and Docker's
	// address. A test process never sees it.
	SystemEnv []string
	// OS is the operating system of the legs that this agent supervisor takes, linux or macos. Empty means
	// the one it runs on. A named system is also the one that the runner reports in its facts:
	// the paired checks make a Linux machine an agent supervisor of macOS this way.
	OS string
	// Processors and MemoryBytes are the machine's facts.
	Processors  int
	MemoryBytes uint64
	// Fetch fetches the source of a job.
	Fetch Fetch
	// StopMinimum is the least time after which the runner stops a test. Zero means 60 seconds;
	// the paired checks shorten it.
	StopMinimum time.Duration
	// MemoryCapBytes replaces the cap of rule 64 when it is not zero; the paired checks set it small.
	MemoryCapBytes uint64
	// NoMemoryCap turns the cap off, as on a runner without a systemd user session.
	NoMemoryCap bool
	Logger      *slog.Logger
}

// Runner runs the test jobs of one machine. It is safe for concurrent use.
type Runner struct {
	isolate func(context.Context, Options, partFolders, *database, []string) (wrapProcess, error)
	opts    Options
	logger  *slog.Logger
	// reportedOS is the system that the options named, or empty.
	reportedOS string
	ctx        context.Context
	cancel     context.CancelFunc
	jobs       sync.WaitGroup
	// keeps counts the timers of kept folders, apart from the jobs.
	keeps sync.WaitGroup

	mu   sync.Mutex
	emit Emit
	job  *job
	// next is a job that arrived while the list job in job ended. It starts when that job ends.
	next *job
	// kept is the prepared folder that a list job keeps for its own part (rule 52).
	kept  *prepared
	tools map[string]string
	// capOK says whether the runner can cap the memory of a run, once it is known.
	capOK    bool
	capKnown bool
}

// New makes a runner. Its jobs run until Shutdown.
func New(opts Options) (*Runner, error) {
	if !filepath.IsAbs(opts.StateDir) {
		return nil, errors.New("testrun: the state folder must be absolute")
	}
	if opts.SandboxProgram == nil {
		opts.SandboxProgram = systemSandbox
	}
	reportedOS := opts.OS
	if runtime.GOOS == "windows" && opts.OS != "" && opts.OS != hostOS() {
		return nil, errors.New("testrun: Windows cannot run jobs for another operating system")
	}
	if opts.OS == "" {
		opts.OS = hostOS()
	}
	if opts.Processors <= 0 {
		opts.Processors = runtime.NumCPU()
	}
	if opts.StopMinimum <= 0 {
		opts.StopMinimum = DefaultStopMinimum
	}
	if opts.SystemEnv == nil {
		opts.SystemEnv = opts.Env
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Runner{isolate: jobSandbox, opts: opts, logger: logger, ctx: ctx, cancel: cancel, reportedOS: reportedOS}, nil
}

// ReportedOS returns the operating system that the options named in place of the machine's, or
// an empty string. The runner reports it in its facts, so that the server sends this agent supervisor the
// legs of that system.
func (r *Runner) ReportedOS() string {
	if r == nil {
		return ""
	}
	return r.reportedOS
}

func hostOS() string {
	if runtime.GOOS == "darwin" {
		return osMacOS
	}
	return runtime.GOOS
}

func (r *Runner) folder(parts ...string) string {
	return filepath.Join(append([]string{r.opts.StateDir, "tests"}, parts...)...)
}

// Bind gives the agent supervisor the emitter of the runner's reports, and reports every job that a runner
// before a restart left unfinished as interrupted (rule 47). It returns at once; the reports
// follow when the link can number them.
func (r *Runner) Bind(emit Emit) {
	r.mu.Lock()
	r.emit = emit
	r.mu.Unlock()
	markers, _ := os.ReadDir(r.folder("jobs"))
	var left []string
	for _, marker := range markers {
		if !validJobID(marker.Name()) {
			continue
		}
		// A list that kept its folder for its part has ended and was reported. Only its folder
		// and its database are left.
		if data, err := os.ReadFile(r.folder("jobs", marker.Name())); err == nil && string(data) == keptMarker {
			r.clearLeftovers(marker.Name())
			_ = os.Remove(r.folder("jobs", marker.Name()))
			continue
		}
		left = append(left, marker.Name())
	}
	if len(left) == 0 {
		return
	}
	r.jobs.Go(func() {
		for _, id := range left {
			if r.current(id) {
				continue
			}
			r.clearLeftovers(id)
			_, err := emit(r.ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_TestPartEnded{
				TestPartEnded: &linkv1.TestPartEnded{JobId: id, Fault: linkv1.TestJobFault_TEST_JOB_FAULT_INTERRUPTED},
			}})
			if err != nil {
				r.logger.Warn("test_job_report_failed", "job_id", id, "message", err.Error())
				return
			}
			_ = os.Remove(r.folder("jobs", id))
		}
	})
}

func (r *Runner) current(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job != nil && r.job.id == id
}

// clearLeftovers removes what an interrupted job left: its database and its part folder.
func (r *Runner) clearLeftovers(id string) {
	ctx := context.WithoutCancel(r.ctx)
	if runtime.GOOS != "windows" {
		removeJobContainers(ctx, r.opts.SystemEnv, id)
	}
	if dir := leftMemoryFolder(memoryFolderOf + id); dir != "" {
		stopPrograms(ctx, r.opts.SystemEnv, filepath.Join(dir, "data"))
		releaseLeftMemoryFolder(ctx, r.opts.SystemEnv, dir)
	}
	_ = removePartFolder(r.folder("parts", id))
}

// ScanTools looks for the test tools and whether the runner can cap memory, and returns the
// report TestToolsFound (rule 7).
func (r *Runner) ScanTools(ctx context.Context) *linkv1.TestToolsFound {
	tools, capOK := r.scanDefaults(ctx)
	// The server matches minimum versions before it sends the checkout. Report
	// additional installed versions after the defaults so it can match them.
	// Each job still checks what its checkout will actually run.
	available := devenv.Available(ctx, r.opts.SystemEnv, devenv.Options{StateDir: r.opts.StateDir})
	for _, tool := range tools {
		if compareVersions(available[tool.Name], tool.Version) <= 0 {
			delete(available, tool.Name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(available)) {
		tools = append(tools, Tool{Name: name, Version: available[name]})
	}
	return toolsFoundReport(tools, capOK)
}

func (r *Runner) scanDefaults(ctx context.Context) ([]Tool, bool) {
	tools := ScanTools(ctx, r.opts.SystemEnv)
	capOK := !r.opts.NoMemoryCap && memoryCapSupported(ctx, r.opts.SystemEnv)
	found := make(map[string]string, len(tools))
	for _, tool := range tools {
		found[tool.Name] = tool.Version
	}
	r.mu.Lock()
	r.tools, r.capOK, r.capKnown = found, capOK, true
	r.mu.Unlock()
	return tools, capOK
}

// knownTools returns the tools of the last scan, scanning when none ran yet.
func (r *Runner) knownTools(ctx context.Context) (map[string]string, bool) {
	r.mu.Lock()
	tools, capOK, known := r.tools, r.capOK, r.capKnown
	r.mu.Unlock()
	if !known {
		r.scanDefaults(ctx)
		r.mu.Lock()
		tools, capOK = r.tools, r.capOK
		r.mu.Unlock()
	}
	return tools, capOK
}

// Begin records a job of the command and starts it. It answers DONE when the runner recorded the
// job, and FAILED when the runner holds another job or cannot record it. A part that the server
// sends in several pages starts when its last page arrives.
func (r *Runner) Begin(cmd *linkv1.Command, slots uint32) linkv1.CommandOutcome {
	// Refuse before fetching source or starting a database on a platform
	// without a native job sandbox.
	if runtime.GOOS == "windows" {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil || r.emit == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	spec, ok := jobSpecOf(cmd)
	if !ok || !validJobID(spec.id) {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	// Another page of a part that waits for its pages.
	for _, j := range []*job{r.job, r.next} {
		if j == nil || j.id != spec.id {
			continue
		}
		if j.started || spec.list || !j.addPage(spec) {
			return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		}
		if j == r.job && j.complete() {
			r.start(j)
		}
		return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	}
	// A list that reported its items is about to end, and the server may send the part of the
	// lister at once: it waits for the list's end and takes its folder.
	waits := r.job != nil && r.job.spec.list && r.job.listed.Load() && r.next == nil && spec.listJobID == r.job.id
	if r.job != nil && !waits {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	if err := r.mark(spec.id); err != nil {
		r.logger.Warn("test_job_not_recorded", "job_id", spec.id, "message", err.Error())
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	slotCount := int(slots)
	if slotCount <= 0 || slotCount > r.opts.Processors {
		slotCount = r.opts.Processors
	}
	j := newJob(r, spec, slotCount)
	if waits {
		r.next = j
		return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	}
	r.job = j
	if j.complete() {
		r.start(j)
	}
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// mark records a job on disk, so that a later runner reports it as interrupted.
func (r *Runner) mark(id string) error {
	if err := os.MkdirAll(r.folder("jobs"), 0o700); err != nil {
		return err
	}
	return os.WriteFile(r.folder("jobs", id), nil, 0o600)
}

// start runs a job whose pages all arrived. The caller holds the lock.
func (r *Runner) start(j *job) {
	j.started = true
	r.jobs.Go(func() {
		if reported := j.run(); reported && j.handover == nil {
			_ = os.Remove(r.folder("jobs", j.id))
		}
	})
}

// release frees the agent supervisor from a job whose work ended, before the job reports its end: a list
// hands its prepared folder over, and a job that waited for the end starts. The record of a list
// that keeps its folder says so, and a later runner removes the folder without a report.
func (r *Runner) release(j *job) {
	kept := j.handover
	if kept != nil && (r.ctx.Err() != nil || os.WriteFile(r.folder("jobs", j.id), []byte(keptMarker), 0o600) != nil) {
		kept.release()
		kept, j.handover = nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.job == j {
		r.job = nil
	}
	if kept != nil && j.stopped.Load() {
		// Revocation raced the last page of a list. Its prepared database
		// and checkout must not be handed to a later part.
		r.keeps.Go(kept.release)
		kept = nil
	}
	if kept != nil {
		r.kept = kept
		r.keeps.Go(func() { r.expire(kept) })
	}
	if next := r.next; next != nil && r.job == nil {
		r.next, r.job = nil, next
		if next.complete() {
			r.start(next)
		}
	}
}

// keptMarker is the content of the record of a list job that ended and keeps its folder for its
// part. A later runner removes the folder without a report.
const keptMarker = "kept"

// keepFor is how long a list keeps its prepared folder for its part. The server sends the part at
// once, unless a check of an agent comes first.
const keepFor = 5 * time.Minute

// prepared is the prepared folder of a part: the unpacked source after prepare, the database and
// the memory cap of the part, and the suite's kind with what it built. A list job hands it to its
// own part (rule 52).
type prepared struct {
	r       *Runner
	listJob string
	spec    jobSpec
	folders partFolders
	memory  *memoryCap
	db      *database
	kind    suiteKind
	work    *workspace
	// taken is closed when the part takes the folder, or when another job removes it.
	taken chan struct{}
	once  sync.Once
}

func newPrepared(r *Runner, spec jobSpec) *prepared {
	return &prepared{r: r, listJob: spec.id, spec: spec, taken: make(chan struct{})}
}

// release stops the database and the cap and removes the folder, once. A kept folder also loses
// the record of its list.
func (p *prepared) release() {
	p.once.Do(func() {
		if p.db != nil {
			p.db.stop()
		}
		p.memory.stop()
		if p.folders.root != "" {
			_ = removePartFolder(p.folders.root)
		}
		if data, err := os.ReadFile(p.r.folder("jobs", p.listJob)); err == nil && string(data) == keptMarker {
			_ = os.Remove(p.r.folder("jobs", p.listJob))
		}
	})
}

// fits says whether a part may take the folder of a list: it names the list, and runs the same
// suite of the same tree and definition on the same system.
func (p *prepared) fits(spec jobSpec) bool {
	return spec.importApproval == p.spec.importApproval && !spec.list && spec.listJobID == p.listJob && spec.treeID == p.spec.treeID &&
		spec.suiteKey == p.spec.suiteKey && spec.os == p.spec.os && spec.definition == p.spec.definition
}

// takeKept returns the kept folder when the job is the part of its list. Any other job removes
// the kept folder, because a runner does one job at a time.
func (r *Runner) takeKept(spec jobSpec) *prepared {
	r.mu.Lock()
	kept := r.kept
	r.kept = nil
	r.mu.Unlock()
	if kept == nil {
		return nil
	}
	close(kept.taken)
	if kept.fits(spec) {
		return kept
	}
	kept.release()
	return nil
}

// expire removes a kept folder that no part took in time, or when the runner stops.
func (r *Runner) expire(kept *prepared) {
	timer := time.NewTimer(keepFor)
	defer timer.Stop()
	select {
	case <-kept.taken:
		return
	case <-timer.C:
	case <-r.ctx.Done():
	}
	r.mu.Lock()
	mine := r.kept == kept
	if mine {
		r.kept = nil
	}
	r.mu.Unlock()
	if mine {
		kept.release()
	}
}

// Stop stops a job. The report of its end follows when its processes ended. It answers DONE when that report
// will come, also for a job that the runner does not hold, because the server keeps the place of the job
// until then. It answers FAILED when the runner cannot record the job.
func (r *Runner) Stop(jobID string) linkv1.CommandOutcome {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case r.next != nil && r.next.id == jobID:
		r.stopLocked(r.next)
	case r.job != nil && r.job.id == jobID:
		r.stopLocked(r.job)
	case fileExists(r.folder("jobs", jobID)):
		// The job still ends or was left by an earlier runner, and its report follows. A list that kept its
		// folder was reported.
	default:
		if err := r.mark(jobID); err != nil {
			r.logger.Warn("test_job_not_recorded", "job_id", jobID, "message", err.Error())
			return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		}
		r.reportStopped(&job{r: r, id: jobID})
	}
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// StopAll withdraws test work without shutting down the runner. Cancel the
// waiting part under the same lock as its list so it cannot start in between.
func (r *Runner) StopAll() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next != nil {
		r.stopLocked(r.next)
	}
	if r.job != nil {
		r.stopLocked(r.job)
	}
	if kept := r.kept; kept != nil {
		r.kept = nil
		close(kept.taken)
		r.keeps.Go(kept.release)
	}
}

func (r *Runner) stopLocked(j *job) {
	j.stop()
	if j.started {
		return
	}
	// A part waiting for pages or for the end of its list has no goroutine
	// to report its end. Detach it before accepting another command.
	if r.next == j {
		r.next = nil
	} else {
		r.job = nil
	}
	r.reportStopped(j)
}

// reportStopped reports the end of a job without a process, and forgets the job.
func (r *Runner) reportStopped(j *job) {
	r.jobs.Go(func() {
		if j.end(faultStopped, "", time.Now()) {
			_ = os.Remove(r.folder("jobs", j.id))
		}
	})
}

// Shutdown ends every job without a report and waits for their processes and databases. Their
// records stay, so the next runner reports them as interrupted.
func (r *Runner) Shutdown() {
	r.cancel()
	r.jobs.Wait()
	// No job is left to keep a folder, so the timers of kept folders are counted to their end.
	r.keeps.Wait()
}

// Busy says whether the runner holds a job.
func (r *Runner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job != nil || r.next != nil
}

func validJobID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
