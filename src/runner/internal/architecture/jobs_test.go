package architecture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	stateRunning   = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING
	stateDone      = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE
	stateFailed    = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED
	stateCancelled = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED
	stateUnknown   = linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN
)

func jobID(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

// blockingScan is a scan that waits until its context ends. It says when it started.
func blockingScan(started chan<- struct{}) func(context.Context, string, Options) (*linkv1.ArchitectureScan, error) {
	return func(ctx context.Context, _ string, opts Options) (*linkv1.ArchitectureScan, error) {
		opts.Progress(Progress{Step: StepReading, Done: 3, Total: 9, Reused: 1})
		started <- struct{}{}
		<-ctx.Done()
		return nil, ctx.Err()
	}
}

func waitDone(t *testing.T, m *Manager, id string) *linkv1.ArchitectureScanStatus {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	status := m.Wait(ctx, id)
	if status.GetState() == stateRunning {
		t.Fatalf("the job %s did not end", id)
	}
	return status
}

func TestJobRunsAScanAndServesItsResultInParts(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	m := NewManager(state)
	defer m.Close()

	if status, err := m.Poll(root, jobID(1)); err != nil || status.GetState() != stateUnknown {
		t.Fatalf("a poll before the start: %v, %v", status, err)
	}
	started, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(1), UseCache: true})
	if err != nil {
		t.Fatal(err)
	}
	if started.GetJobId() != jobID(1) || (started.GetState() != stateRunning && started.GetState() != stateDone) {
		t.Fatalf("the start answered %v", started)
	}
	done := waitDone(t, m, jobID(1))
	if done.GetState() != stateDone || done.GetError() != "" {
		t.Fatalf("the job ended as %v", done)
	}
	if done.GetResultBytes() == 0 || len(done.GetResultSha256()) != sha256.Size || done.GetRevision() == "" || done.GetStep() != StepPacking {
		t.Errorf("the status of the finished job: %v", done)
	}
	var entry, dependency bool
	for _, file := range done.GetPreview().GetFiles() {
		entry = entry || file.EntryPoint
		dependency = dependency || len(file.Imports) > 0
	}
	if !entry || !dependency {
		t.Fatalf("missing linked preview: %v", done.Preview)
	}
	if done.GetFilesTotal() == 0 || done.GetFilesDone() != done.GetFilesTotal() {
		t.Errorf("the progress of the finished job: %d of %d", done.GetFilesDone(), done.GetFilesTotal())
	}
	polled, err := m.Poll(root, jobID(1))
	if err != nil || polled.GetState() != stateDone || polled.GetResultBytes() != done.GetResultBytes() {
		t.Errorf("the poll of the finished job: %v, %v", polled, err)
	}

	// The result is read in parts, and the parts together have the announced size and checksum.
	var whole []byte
	const part = 1000
	for offset := uint64(0); ; offset += part {
		size, piece, err := m.Read(root, jobID(1), offset, part)
		if err != nil {
			t.Fatalf("read at %d: %v", offset, err)
		}
		if size != done.GetResultBytes() {
			t.Fatalf("the read says %d bytes, and the status %d", size, done.GetResultBytes())
		}
		whole = append(whole, piece...)
		if len(piece) < part {
			break
		}
	}
	if uint64(len(whole)) != done.GetResultBytes() {
		t.Fatalf("the parts have %d bytes, want %d", len(whole), done.GetResultBytes())
	}
	if sum := sha256.Sum256(whole); !bytes.Equal(sum[:], done.GetResultSha256()) {
		t.Error("the checksum of the parts is not the announced one")
	}
	scan, err := Unpack(whole)
	if err != nil {
		t.Fatal(err)
	}
	if scan.GetRevision() != done.GetRevision() || processOf(scan, "shopd") == nil || len(scan.GetFiles()) < 40 {
		t.Errorf("the result is not the scan of the fixture: revision %q, %d files", scan.GetRevision(), len(scan.GetFiles()))
	}
	// A read beyond the end is empty, and a read of more than 1 MiB is refused.
	if size, piece, err := m.Read(root, jobID(1), done.GetResultBytes()+10, 100); err != nil || len(piece) != 0 || size != done.GetResultBytes() {
		t.Errorf("a read beyond the end: %d bytes, size %d, %v", len(piece), size, err)
	}
	if _, _, err := m.Read(root, jobID(1), 0, MaxReadPart+1); !errors.Is(err, ErrPartTooLarge) {
		t.Errorf("a read of more than 1 MiB: %v", err)
	}
	if _, piece, err := m.Read(root, jobID(1), 0, MaxReadPart); err != nil || len(piece) != len(whole) {
		t.Errorf("a read of 1 MiB: %d bytes, %v", len(piece), err)
	}
}

func TestStartIsIdempotent(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	m := NewManager(t.TempDir())
	defer m.Close()
	runs := 0
	real := m.scan
	m.scan = func(ctx context.Context, root string, opts Options) (*linkv1.ArchitectureScan, error) {
		runs++
		return real(ctx, root, opts)
	}
	request := &linkv1.ArchitectureScanStart{JobId: jobID(2)}
	if _, err := m.Start(root, request); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Start(root, request); err != nil {
		t.Fatal(err)
	}
	first := waitDone(t, m, jobID(2))
	again, err := m.Start(root, request)
	if err != nil {
		t.Fatal(err)
	}
	if again.GetState() != stateDone || !bytes.Equal(again.GetResultSha256(), first.GetResultSha256()) {
		t.Errorf("a start of a finished job answered %v", again)
	}
	if runs != 1 {
		t.Errorf("three starts of one job ran %d scans", runs)
	}
}

func TestCancelStopsARunningJobPromptly(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	m := NewManager(state)
	defer m.Close()
	began := make(chan struct{}, 1)
	m.scan = blockingScan(began)
	if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(3)}); err != nil {
		t.Fatal(err)
	}
	<-began
	running, err := m.Poll(root, jobID(3))
	if err != nil || running.GetState() != stateRunning || running.GetStep() != StepReading || running.GetFilesDone() != 3 || running.GetFilesTotal() != 9 || running.GetFilesReused() != 1 {
		t.Fatalf("the poll of the running job: %v, %v", running, err)
	}
	if _, _, err := m.Read(root, jobID(3), 0, 10); !errors.Is(err, ErrNoResult) {
		t.Errorf("a read of a running job: %v", err)
	}

	asked := time.Now()
	cancelled, err := m.Cancel(root, jobID(3))
	if err != nil || cancelled.GetState() != stateCancelled {
		t.Fatalf("the cancel answered %v, %v", cancelled, err)
	}
	ended := waitDone(t, m, jobID(3))
	if took := time.Since(asked); took > 5*time.Second {
		t.Errorf("the job ended %s after the cancel", took)
	}
	if ended.GetState() != stateCancelled || ended.GetResultBytes() != 0 {
		t.Errorf("the cancelled job: %v", ended)
	}
	if _, _, err := m.Read(root, jobID(3), 0, 10); !errors.Is(err, ErrNoResult) {
		t.Errorf("a read of a cancelled job: %v", err)
	}
	if status, err := m.Cancel(root, jobID(9)); err != nil || status.GetState() != stateUnknown {
		t.Errorf("a cancel of a job that never started: %v, %v", status, err)
	}

	// A second job waits its turn behind a running one, and a cancel reaches it there.
	if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(4)}); err != nil {
		t.Fatal(err)
	}
	<-began
	if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(5)}); err != nil {
		t.Fatal(err)
	}
	if status, _ := m.Cancel(root, jobID(5)); status.GetState() != stateCancelled {
		t.Errorf("the cancel of a waiting job answered %v", status)
	}
	if status := waitDone(t, m, jobID(5)); status.GetState() != stateCancelled {
		t.Errorf("the waiting job ended as %v", status)
	}
	if status, _ := m.Poll(root, jobID(4)); status.GetState() != stateRunning {
		t.Errorf("the running job is %v after the cancel of another", status)
	}
}

func TestCancelDropsTheResultOfAFinishedJob(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	m := NewManager(state)
	defer m.Close()
	if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(6)}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, m, jobID(6))
	folder := filepath.Join(state, "architecture", checkoutKey(root))
	if _, err := os.Stat(filepath.Join(folder, resultName(jobID(6)))); err != nil {
		t.Fatalf("the result of the finished job is not in the state folder: %v", err)
	}
	status, err := m.Cancel(root, jobID(6))
	if err != nil || status.GetState() != stateCancelled || status.GetResultBytes() != 0 {
		t.Errorf("the cancel of a finished job: %v, %v", status, err)
	}
	if _, err := os.Stat(filepath.Join(folder, resultName(jobID(6)))); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the result is still there after the cancel: %v", err)
	}
	if _, _, err := m.Read(root, jobID(6), 0, 10); !errors.Is(err, ErrNoResult) {
		t.Errorf("a read after the cancel: %v", err)
	}
	// The cache of the files stays, so that the next scan is quick.
	if _, err := os.Stat(filepath.Join(folder, "facts.gz")); err != nil {
		t.Errorf("the cancel removed the cache of the files: %v", err)
	}
}

func TestANewManagerForgetsRunningJobsAndKeepsFinishedOnes(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	state := t.TempDir()
	first := NewManager(state)
	if _, err := first.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(7)}); err != nil {
		t.Fatal(err)
	}
	finished := waitDone(t, first, jobID(7))
	began := make(chan struct{}, 1)
	first.scan = blockingScan(began)
	if _, err := first.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(8)}); err != nil {
		t.Fatal(err)
	}
	<-began
	// The runner stops while the second job runs.
	first.Close()
	if status := waitDone(t, first, jobID(8)); status.GetState() != stateCancelled {
		t.Errorf("the job of a stopping runner ended as %v", status)
	}
	if status, err := first.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(10)}); err != nil || status.GetState() != stateFailed || status.GetError() == "" {
		t.Errorf("a start on a stopping runner: %v, %v", status, err)
	}

	second := NewManager(state)
	defer second.Close()
	if status, err := second.Poll(root, jobID(8)); err != nil || status.GetState() != stateUnknown {
		t.Errorf("the job that ran when the runner stopped: %v, %v", status, err)
	}
	restored, err := second.Poll(root, jobID(7))
	if err != nil || restored.GetState() != stateDone || restored.GetResultBytes() != finished.GetResultBytes() || !bytes.Equal(restored.GetResultSha256(), finished.GetResultSha256()) || restored.GetRevision() != finished.GetRevision() {
		t.Errorf("the finished job after a restart: %v, %v", restored, err)
	}
	size, part, err := second.Read(root, jobID(7), 0, MaxReadPart)
	if err != nil || size != finished.GetResultBytes() || uint64(len(part)) != size {
		t.Fatalf("the read after a restart: %d of %d bytes, %v", len(part), size, err)
	}
	if sum := sha256.Sum256(part); !bytes.Equal(sum[:], finished.GetResultSha256()) {
		t.Error("the result after a restart has another checksum")
	}
}

func TestJobCallsRefuseBadInput(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	m := NewManager(t.TempDir())
	defer m.Close()
	for _, id := range []string{"", "1", "00000000-0000-4000-8000-00000000000G", "00000000-0000-4000-8000-0000000000001", "../../../../etc/passwd-0000-4000-8000", strings.ToUpper("abcdef00-0000-4000-8000-000000000001")} {
		if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: id}); !errors.Is(err, ErrBadJob) {
			t.Errorf("a start with the job %q: %v", id, err)
		}
		if _, err := m.Poll(root, id); !errors.Is(err, ErrBadJob) {
			t.Errorf("a poll with the job %q: %v", id, err)
		}
		if _, err := m.Cancel(root, id); !errors.Is(err, ErrBadJob) {
			t.Errorf("a cancel with the job %q: %v", id, err)
		}
		if _, _, err := m.Read(root, id, 0, 1); !errors.Is(err, ErrBadJob) {
			t.Errorf("a read with the job %q: %v", id, err)
		}
	}
	if _, err := m.Start(filepath.Join(t.TempDir(), "missing"), &linkv1.ArchitectureScanStart{JobId: jobID(11)}); !errors.Is(err, ErrNotCheckout) {
		t.Errorf("a start in a missing folder: %v", err)
	}
	if _, err := NewManager("").Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(12)}); !errors.Is(err, ErrNoState) {
		t.Errorf("a start without a state folder: %v", err)
	}
	// A folder without Git fails the job with a sentence, and the sentence names no path.
	plain := t.TempDir()
	if _, err := m.Start(plain, &linkv1.ArchitectureScanStart{JobId: jobID(13)}); err != nil {
		t.Fatal(err)
	}
	failed := waitDone(t, m, jobID(13))
	if failed.GetState() != stateFailed || failed.GetError() != "The folder is not a Git checkout." {
		t.Errorf("a job in a folder without Git: %v", failed)
	}
}

func TestJobShortensAResultToItsLimit(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	m := NewManager(t.TempDir())
	defer m.Close()
	if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(14), Limits: &linkv1.ArchitectureLimits{MaxResultBytes: 64}}); err != nil {
		t.Fatal(err)
	}
	status := waitDone(t, m, jobID(14))
	if status.GetState() != stateFailed || !strings.Contains(status.GetError(), "larger than its limit") {
		t.Errorf("a job whose result cannot fit: %v", status)
	}
}

func TestManagerScreensEveryScan(t *testing.T) {
	t.Parallel()
	root := shopFixture(t)
	m := NewManager(t.TempDir())
	defer m.Close()
	m.Screen = func(text []byte) ([]byte, error) {
		return bytes.ReplaceAll(text, []byte("web addresses"), []byte("[masked]")), nil
	}
	if _, err := m.Start(root, &linkv1.ArchitectureScanStart{JobId: jobID(15)}); err != nil {
		t.Fatal(err)
	}
	waitDone(t, m, jobID(15))
	_, packed, err := m.Read(root, jobID(15), 0, MaxReadPart)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := Unpack(packed)
	if err != nil {
		t.Fatal(err)
	}
	if doc := fileOf(scan, "internal/api/routes.go").GetDoc(); !strings.Contains(doc, "[masked]") {
		t.Errorf("the result of a job was not screened: %q", doc)
	}
}
