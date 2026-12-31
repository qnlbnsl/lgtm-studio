package architecture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/linkrevision"
)

// Limits of the jobs of one runner.
const (
	// Leave room for the call identifier, envelope and truncation flag.
	probeReplyBytes = linkrevision.MessageBytes - 128
	// MaxReadPart is the most bytes of one part of a result.
	MaxReadPart = 1 << 20
	// maxRememberedJobs is the most finished jobs whose status the runner keeps in memory.
	maxRememberedJobs = 64
	// maxProbePaths is the most paths of ArchitectureProbeReply.changed_paths.
	maxProbePaths = 20
)

// The refusals of a job call.
var (
	// ErrBadJob says that a job identifier is not a lowercase UUID.
	ErrBadJob = errors.New("architecture: the job identifier is not valid")
	// ErrPartTooLarge says that a read asks for more than MaxReadPart bytes.
	ErrPartTooLarge = errors.New("architecture: the part is larger than 1 MiB")
	// ErrNoResult says that a job has no result to read.
	ErrNoResult = errors.New("architecture: the job has no result")
	// ErrNoState says that the runner has no state folder for the results.
	ErrNoState = errors.New("architecture: the runner has no state folder")
)

// job is one scan that the server started.
type job struct {
	id     string
	root   string
	cancel context.CancelFunc
	done   chan struct{}
	order  uint64

	mu     sync.Mutex
	status *linkv1.ArchitectureScanStatus
}

func (j *job) snapshot() *linkv1.ArchitectureScanStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return &linkv1.ArchitectureScanStatus{
		JobId: j.status.JobId, Preview: proto.CloneOf(j.status.Preview), State: j.status.State, Step: j.status.Step, FilesDone: j.status.FilesDone,
		FilesTotal: j.status.FilesTotal, FilesReused: j.status.FilesReused, Error: j.status.Error,
		ResultBytes: j.status.ResultBytes, ResultSha256: j.status.ResultSha256, Revision: j.status.Revision,
	}
}

// Manager runs the scans of one runner in the background. It holds the running scans in memory
// only, so a runner that restarts forgets them. The results of finished scans are in the state
// folder.
type Manager struct {
	stateDir string
	// Screen masks the sentences of comments of every scan. Nil keeps them.
	Screen func(text []byte) ([]byte, error)
	// scan runs one scan. Tests replace it.
	scan func(ctx context.Context, root string, opts Options) (*linkv1.ArchitectureScan, error)

	mu     sync.Mutex
	jobs   map[string]*job
	serial uint64
	// turn lets one scan work at a time, so that the scans of a runner never use more than the
	// few goroutines of one.
	turn   chan struct{}
	ctx    context.Context
	stop   context.CancelFunc
	closed bool
}

// NewManager returns a Manager that keeps its results below the runner's state folder.
func NewManager(stateDir string) *Manager {
	ctx, stop := context.WithCancel(context.Background())
	return &Manager{stateDir: stateDir, scan: Scan, jobs: map[string]*job{}, turn: make(chan struct{}, 1), ctx: ctx, stop: stop}
}

// Close stops every running scan.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.stop()
}

// ValidJobID accepts a lowercase UUID.
func ValidJobID(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, r := range id {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
				return false
			}
		}
	}
	return true
}

func resolveRoot(root string) (string, error) {
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", ErrNotCheckout
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", ErrNotCheckout
	}
	return resolved, nil
}

// Probe hashes modified tracked files for a scan. An import comparison
// instead reads named components and dependencies from committed trees.
// Neither reads private files.
func (m *Manager) Probe(ctx context.Context, root string, request *linkv1.ArchitectureProbe) (*linkv1.ArchitectureProbeReply, error) {
	return probe(ctx, root, m.stateDir, request, openTracked)
}

func probe(ctx context.Context, root, stateDir string, request *linkv1.ArchitectureProbe, open opener) (*linkv1.ArchitectureProbeReply, error) {
	resolved, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	if since := request.GetImportSince(); since != "" {
		// Observe committed history only. An import check needs neither the
		// content fingerprint nor a read of the user's working tree.
		head, err := gitOutput(ctx, resolved, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return nil, err
		}
		reply := &linkv1.ArchitectureProbeReply{Revision: strings.TrimSpace(string(head))}
		if request.Revision == since && len(request.ImportTips) == 0 {
			checkDelivery(ctx, resolved, since, reply)
			return reply, nil
		}
		branch, err := gitOutput(ctx, resolved, "symbolic-ref", "-q", "--short", "HEAD")
		if err != nil {
			return nil, err
		}
		reply.Branch = strings.TrimSpace(string(branch))
		commits, partial, compared := importCommits(ctx, resolved, request, reply.Revision)
		reply.ImportCompared = compared
		reply.ImportCommitsTruncated = partial
		size := proto.Size(reply)
		for _, commit := range commits {
			size += proto.Size(commit) + 5
			if size > probeReplyBytes {
				reply.ImportCommitsTruncated = true
				break
			}
			reply.ImportCommits = append(reply.ImportCommits, commit)
		}
		probeComponents(ctx, resolved, request, reply)
		return reply, nil
	}
	handle, err := os.OpenRoot(resolved)
	if err != nil {
		return nil, ErrNotCheckout
	}
	defer handle.Close()
	inv, err := takeInventory(ctx, resolved, handle, open)
	if err != nil {
		return nil, err
	}
	reply := &linkv1.ArchitectureProbeReply{
		Revision: inv.Revision, Branch: inv.Branch, Dirty: inv.Dirty, Files: uint32(len(inv.Files)), Bytes: inv.Bytes, Fingerprint: inv.Fingerprint,
	}
	if stateDir == "" {
		return reply, nil
	}
	store := openCache(stateDir, resolved)
	reply.FilesCached = store.cachedCount(inv)
	earlier, held := store.loadRecords(request.GetFingerprint())
	if !held {
		return reply, nil
	}
	reply.Compared = true
	var changed []string
	now := make(map[string]bool, len(inv.Files))
	for _, file := range inv.Files {
		now[file.Path] = true
		if hash, known := earlier[file.Path]; !known || hash != file.Hash {
			changed = append(changed, file.Path)
		}
	}
	for name := range earlier {
		if !now[name] {
			changed = append(changed, name)
		}
	}
	sort.Strings(changed)
	reply.ChangedFiles = uint32(len(changed))
	if len(changed) > maxProbePaths {
		changed = changed[:maxProbePaths]
	}
	reply.ChangedPaths = changed
	return reply, nil
}

// Start starts a scan of the checkout at root in the background and returns its status at once.
// A second start with the same job returns the status of the first and starts nothing.
func (m *Manager) Start(root string, request *linkv1.ArchitectureScanStart) (*linkv1.ArchitectureScanStatus, error) {
	id := request.GetJobId()
	if !ValidJobID(id) {
		return nil, ErrBadJob
	}
	if m.stateDir == "" {
		return nil, ErrNoState
	}
	resolved, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if known := m.jobs[id]; known != nil {
		m.mu.Unlock()
		return known.snapshot(), nil
	}
	if restored, ok := m.restore(resolved, id); ok {
		m.mu.Unlock()
		return restored.snapshot(), nil
	}
	if m.closed {
		m.mu.Unlock()
		return &linkv1.ArchitectureScanStatus{JobId: id, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED, Error: "The runner is stopping."}, nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.serial++
	started := &job{id: id, root: resolved, cancel: cancel, done: make(chan struct{}), order: m.serial,
		status: &linkv1.ArchitectureScanStatus{JobId: id, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING, Step: StepListing}}
	m.jobs[id] = started
	m.forgetOld()
	m.mu.Unlock()
	go m.run(ctx, started, request)
	return started.snapshot(), nil
}

// forgetOld drops the oldest finished jobs beyond the number that the runner remembers. The
// caller holds the lock.
func (m *Manager) forgetOld() {
	if len(m.jobs) <= maxRememberedJobs {
		return
	}
	var finished []*job
	for _, known := range m.jobs {
		select {
		case <-known.done:
			finished = append(finished, known)
		default:
		}
	}
	sort.Slice(finished, func(a, b int) bool { return finished[a].order < finished[b].order })
	for _, old := range finished {
		if len(m.jobs) <= maxRememberedJobs {
			break
		}
		delete(m.jobs, old.id)
	}
}

// restore finds a finished job of an earlier run of the runner by its result in the state folder.
// The caller holds the lock.
func (m *Manager) restore(root, id string) (*job, bool) {
	if m.stateDir == "" {
		return nil, false
	}
	status, ok := openCache(m.stateDir, root).loadStatus(id)
	if !ok {
		return nil, false
	}
	sum, err := hex.DecodeString(status.SHA256)
	if err != nil {
		return nil, false
	}
	done := make(chan struct{})
	close(done)
	m.serial++
	restored := &job{id: id, root: root, cancel: func() {}, done: done, order: m.serial, status: &linkv1.ArchitectureScanStatus{
		JobId: id, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE, Step: StepPacking, FilesDone: status.FilesDone,
		FilesTotal: status.FilesTotal, FilesReused: status.Reused, ResultBytes: status.Bytes, ResultSha256: sum, Revision: status.Revision,
	}}
	m.jobs[id] = restored
	return restored, true
}

// run works through one job.
func (m *Manager) run(ctx context.Context, running *job, request *linkv1.ArchitectureScanStart) {
	defer close(running.done)
	defer running.cancel()
	finish := func(state linkv1.ArchitectureScanState, sentence string) {
		running.mu.Lock()
		// A cancelled job stays cancelled, whatever its scan returned afterwards.
		if running.status.State == linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING {
			running.status.State, running.status.Error = state, sentence
		}
		running.mu.Unlock()
	}
	select {
	case m.turn <- struct{}{}:
		defer func() { <-m.turn }()
	case <-ctx.Done():
		finish(linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED, "")
		return
	}
	bounds := resolveLimits(request.GetLimits())
	scan, err := m.scan(ctx, running.root, Options{
		Limits: request.GetLimits(), StateDir: m.stateDir, IgnoreCache: !request.GetUseCache(), Screen: m.Screen, Since: request.GetSinceRevision(),
		Progress: func(p Progress) {
			running.mu.Lock()
			if running.status.State == linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING && p.Done >= running.status.FilesDone {
				running.status.Preview = p.Preview
				running.status.Step, running.status.FilesDone, running.status.FilesTotal, running.status.FilesReused = p.Step, p.Done, p.Total, p.Reused
			}
			running.mu.Unlock()
		},
	})
	switch {
	case ctx.Err() != nil:
		finish(linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED, "")
		return
	case err != nil:
		finish(linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED, failureSentence(err))
		return
	}
	linked := linkedPreview(scan)
	running.mu.Lock()
	if running.status.State == linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING {
		if linked != nil {
			running.status.Preview = linked
		}
		running.status.Step = StepPacking
	}
	done, total, reused := running.status.FilesDone, running.status.FilesTotal, running.status.FilesReused
	running.mu.Unlock()
	packed, err := Pack(scan, bounds.resultBytes)
	if err != nil {
		finish(linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED, "The result of the scan is larger than its limit.")
		return
	}
	if ctx.Err() != nil {
		finish(linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED, "")
		return
	}
	sum := sha256.Sum256(packed)
	store := openCache(m.stateDir, running.root)
	saved := store.saveResult(resultStatus{JobID: running.id, Revision: scan.GetRevision(), Bytes: uint64(len(packed)), SHA256: hex.EncodeToString(sum[:]),
		FilesDone: done, FilesTotal: total, Reused: reused}, packed)
	if !saved {
		finish(linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED, "The runner could not keep the result of the scan in its state folder.")
		return
	}
	running.mu.Lock()
	if running.status.State == linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING {
		running.status.State = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE
		running.status.ResultBytes, running.status.ResultSha256, running.status.Revision = uint64(len(packed)), sum[:], scan.GetRevision()
		running.mu.Unlock()
		return
	}
	running.mu.Unlock()
	// The job was cancelled while its result was written.
	store.dropResult(running.id)
}

// failureSentence says in one sentence why a scan failed, without a path of this machine.
func failureSentence(err error) string {
	switch {
	case errors.Is(err, errNoGit):
		return "Git is not available on this machine."
	case errors.Is(err, ErrNotCheckout):
		return "The folder is not a Git checkout."
	case errors.Is(err, context.DeadlineExceeded):
		return "The scan took longer than it may work."
	}
	return "The scan could not list the tracked files of the checkout."
}

// Poll returns the status of a job. A job that the runner does not know has the state UNKNOWN:
// it never started, or the runner restarted while it ran.
func (m *Manager) Poll(root, id string) (*linkv1.ArchitectureScanStatus, error) {
	if !ValidJobID(id) {
		return nil, ErrBadJob
	}
	m.mu.Lock()
	known := m.jobs[id]
	if known == nil {
		if resolved, err := resolveRoot(root); err == nil {
			known, _ = m.restore(resolved, id)
		}
	}
	m.mu.Unlock()
	if known == nil {
		return &linkv1.ArchitectureScanStatus{JobId: id, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN}, nil
	}
	return known.snapshot(), nil
}

// Cancel stops a job and drops its result.
func (m *Manager) Cancel(root, id string) (*linkv1.ArchitectureScanStatus, error) {
	if !ValidJobID(id) {
		return nil, ErrBadJob
	}
	m.mu.Lock()
	known := m.jobs[id]
	if known == nil {
		if resolved, err := resolveRoot(root); err == nil {
			known, _ = m.restore(resolved, id)
		}
	}
	m.mu.Unlock()
	if known == nil {
		return &linkv1.ArchitectureScanStatus{JobId: id, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN}, nil
	}
	known.mu.Lock()
	switch known.status.State {
	case linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING, linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE:
		known.status.State = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED
		known.status.ResultBytes, known.status.ResultSha256 = 0, nil
	}
	known.mu.Unlock()
	known.cancel()
	if m.stateDir != "" {
		select {
		case <-known.done:
			openCache(m.stateDir, known.root).dropResult(id)
		case <-time.After(50 * time.Millisecond):
			// The scan notices the cancellation soon, and it drops its own result then.
		}
	}
	return known.snapshot(), nil
}

// Read returns a part of the compressed result of a finished job, and the size of the whole.
func (m *Manager) Read(root, id string, offset, length uint64) (uint64, []byte, error) {
	if !ValidJobID(id) {
		return 0, nil, ErrBadJob
	}
	if length > MaxReadPart {
		return 0, nil, ErrPartTooLarge
	}
	m.mu.Lock()
	known := m.jobs[id]
	if known == nil {
		if resolved, err := resolveRoot(root); err == nil {
			known, _ = m.restore(resolved, id)
		}
	}
	m.mu.Unlock()
	if known == nil {
		return 0, nil, ErrNoResult
	}
	status := known.snapshot()
	if status.State != linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE {
		return 0, nil, ErrNoResult
	}
	part, err := openCache(m.stateDir, known.root).readResult(id, offset, length)
	if err != nil {
		return 0, nil, ErrNoResult
	}
	return status.ResultBytes, part, nil
}

// Wait blocks until a job ends or the context does. Tests use it.
func (m *Manager) Wait(ctx context.Context, id string) *linkv1.ArchitectureScanStatus {
	m.mu.Lock()
	known := m.jobs[id]
	m.mu.Unlock()
	if known == nil {
		return &linkv1.ArchitectureScanStatus{JobId: id, State: linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN}
	}
	select {
	case <-known.done:
	case <-ctx.Done():
	}
	return known.snapshot()
}
