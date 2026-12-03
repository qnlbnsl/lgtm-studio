// Package testrun is the runner of a machine with the role Tests (stage 2, part 11). It runs the
// jobs ListTests and RunTestPart that the server sends, one at a time: it fetches the job's source,
// prepares it, lists or runs its items side by side, and reports their results.
package testrun

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Emit numbers one report of a job. It returns after the report has a durable number, or with
// an error when it cannot be numbered or the context ended.
type Emit func(context.Context, *linkv1.Event) (uint64, error)

// Options configures a runner.
type Options struct {
	// StateDir is the client's state folder. The runner keeps its folders under tests/ there.
	StateDir string
	// Env is the client's environment that a test process may get, from BaseEnvironment.
	Env []string
	// SystemEnv is the environment of the runner's own helpers: Docker, systemd and the PostgreSQL
	// programs. It holds the search path, the user's home and runtime folders, and Docker's
	// address. A test process never sees it.
	SystemEnv []string
	// OS is the operating system of the legs that this runner takes, linux or macos. Empty means
	// the one it runs on.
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
	opts   Options
	logger *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	jobs   sync.WaitGroup

	mu    sync.Mutex
	emit  Emit
	job   *job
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
	return &Runner{opts: opts, logger: logger, ctx: ctx, cancel: cancel}, nil
}

func hostOS() string {
	if runtime.GOOS == "darwin" {
		return osMacOS
	}
	return osLinux
}

func (r *Runner) folder(parts ...string) string {
	return filepath.Join(append([]string{r.opts.StateDir, "tests"}, parts...)...)
}

// Bind gives the runner the emitter of the client's reports, and reports every job that a client
// before a restart left unfinished as interrupted (rule 47). It returns at once; the reports
// follow when the link can number them.
func (r *Runner) Bind(emit Emit) {
	r.mu.Lock()
	r.emit = emit
	r.mu.Unlock()
	markers, _ := os.ReadDir(r.folder("jobs"))
	var left []string
	for _, marker := range markers {
		if validJobID(marker.Name()) {
			left = append(left, marker.Name())
		}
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
	removeJobContainers(ctx, r.opts.SystemEnv, id)
	if dir := leftMemoryFolder(memoryFolderOf + id); dir != "" {
		stopPrograms(ctx, r.opts.SystemEnv, filepath.Join(dir, "data"))
		releaseLeftMemoryFolder(ctx, r.opts.SystemEnv, dir)
	}
	_ = os.RemoveAll(r.folder("parts", id))
}

// ScanTools looks for the test tools and whether the runner can cap memory, and returns the
// report TestToolsFound (rule 7).
func (r *Runner) ScanTools(ctx context.Context) *linkv1.TestToolsFound {
	tools := ScanTools(ctx, r.opts.SystemEnv)
	capOK := !r.opts.NoMemoryCap && memoryCapSupported(ctx, r.opts.SystemEnv)
	found := make(map[string]string, len(tools))
	for _, tool := range tools {
		found[tool.Name] = tool.Version
	}
	r.mu.Lock()
	r.tools, r.capOK, r.capKnown = found, capOK, true
	r.mu.Unlock()
	return toolsFoundReport(tools, capOK)
}

// knownTools returns the tools of the last scan, scanning when none ran yet.
func (r *Runner) knownTools(ctx context.Context) (map[string]string, bool) {
	r.mu.Lock()
	tools, capOK, known := r.tools, r.capOK, r.capKnown
	r.mu.Unlock()
	if !known {
		r.ScanTools(ctx)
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
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil || r.emit == nil {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	spec, ok := jobSpecOf(cmd)
	if !ok {
		return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	}
	if j := r.job; j != nil {
		if j.id != spec.id || j.started || spec.list || !j.addPage(spec) {
			return linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
		}
		if j.complete() {
			r.start(j)
		}
		return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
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
	r.job = j
	if j.complete() {
		r.start(j)
	}
	return linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
}

// mark records a job on disk, so that a later client reports it as interrupted.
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
		reported := j.run()
		r.mu.Lock()
		if r.job == j {
			r.job = nil
		}
		r.mu.Unlock()
		if reported {
			_ = os.Remove(r.folder("jobs", j.id))
		}
	})
}

// Stop stops a job. A job that the runner does not hold is already gone, and nothing happens.
func (r *Runner) Stop(jobID string) {
	r.mu.Lock()
	j := r.job
	if j == nil || j.id != jobID {
		r.mu.Unlock()
		return
	}
	if !j.started {
		// A part that waits for its pages ends without running.
		j.started = true
		r.mu.Unlock()
		r.jobs.Go(func() {
			reported := j.end(linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED, "", time.Now())
			r.mu.Lock()
			if r.job == j {
				r.job = nil
			}
			r.mu.Unlock()
			if reported {
				_ = os.Remove(r.folder("jobs", j.id))
			}
		})
		return
	}
	r.mu.Unlock()
	j.stop()
}

// Shutdown ends every job without a report and waits for their processes and databases. Their
// records stay, so the next client reports them as interrupted.
func (r *Runner) Shutdown() {
	r.cancel()
	r.jobs.Wait()
}

// Busy says whether the runner holds a job.
func (r *Runner) Busy() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.job != nil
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
