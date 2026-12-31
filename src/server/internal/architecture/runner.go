package architecture

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The sentences of a job that failed.
const (
	sentenceOffline      = "The runner went offline while the analysis ran. Start the analysis again when the runner is back."
	sentenceRestarted    = "The runner restarted and lost the scan. Start the analysis again."
	sentenceInterrupted  = "The server restarted while the analysis ran, and the runner no longer holds the scan. Start the analysis again."
	sentenceScanFailed   = "The runner could not scan the checkout."
	sentenceScanStopped  = "The runner stopped the scan."
	sentenceOldRunner    = "The runner is too old to scan a checkout for Architecture. Update the runner."
	sentenceNoCheckout   = "The runner no longer holds the checkout."
	sentenceEmpty        = "The runner sent an empty scan."
	sentenceTooLarge     = "The scan is larger than the server accepts. Analyse a smaller checkout."
	sentenceDamaged      = "The scan arrived damaged. Start the analysis again."
	sentenceUnreadable   = "The scan could not be read. Start the analysis again."
	sentenceVersion      = "The runner sent a scan of a version that this server does not know. Update the server and the runner."
	sentenceNoBuild      = "The graph could not be built from the scan."
	sentenceServerFailed = "The server could not continue the analysis."
)

// The warnings of a job that succeeded without its agent.
const (
	warnNoAgents     = "This server runs no agents, so the boundaries follow the folders."
	warnNoStart      = "The agent could not start, so the boundaries follow the folders."
	warnNoPlan       = "The agent ended two turns without submitting boundaries, also after a reminder, so they follow the folders."
	warnNoReminder   = "The agent ended its turn without boundaries, and the reminder could not reach it, so they follow the folders."
	warnTurnFailed   = "The agent's turn did not finish, so the boundaries follow the folders."
	warnKeptReminder = "The agent ended its turn without new boundaries, and the reminder could not reach it, so the graph keeps the earlier ones."
	warnKeptTurn     = "The agent's turn did not finish, so the graph keeps the earlier boundaries."
	warnLate         = "The agent did not submit boundaries in time, so they follow the folders."
	warnNotPrepared  = "The scan could not be prepared for the agent, so the boundaries follow the folders."
	warnEarlierPlan  = "The earlier boundaries no longer fit the checkout, so the boundaries follow the folders."
	// warnNotesMissing reports that the agent wrote fewer notes than the job asked for, apart from
	// the coverage of the map.
	warnNotesMissing  = "The changed cards carry %d notes, fewer than the %d asked for."
	warnKeptPlan      = "The agent ended two turns without new boundaries, also after a reminder, so the graph keeps the earlier ones."
	warnKeptPlanLate  = "The agent did not submit new boundaries in time, so the graph keeps the earlier ones."
	warnKeptPlanStart = "The agent could not start, so the graph keeps the earlier boundaries."
	warnRefused       = "The server refused the agent's boundaries on every attempt, so they follow the folders."
	warnKeptRefused   = "The server refused the agent's new boundaries on every attempt, so the graph keeps the earlier ones."
)

// driver is the goroutine of this process that drives one job.
type driver struct {
	cancel context.CancelFunc
	// wake tells the driver that the job changed: a plan arrived or a turn of the agent ended.
	wake chan struct{}
	// present is since when this driver watches the job with its runner connected. Only the describing
	// step uses it.
	present time.Time
}

// drive starts the driver of a job that this process owns. A job that already has one keeps it.
func (s *Service) drive(jobID string) {
	s.mu.Lock()
	if s.stopped || s.drivers[jobID] != nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(s.shutdown)
	d := &driver{cancel: cancel, wake: make(chan struct{}, 1)}
	s.drivers[jobID] = d
	s.working.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.working.Done()
		defer func() {
			s.mu.Lock()
			if s.drivers[jobID] == d {
				delete(s.drivers, jobID)
			}
			s.mu.Unlock()
			cancel()
		}()
		s.runJob(ctx, jobID, d)
	}()
}

// stopDriver ends the driver of a job in this process. The job's row is not changed.
func (s *Service) stopDriver(jobID string) {
	s.mu.Lock()
	d := s.drivers[jobID]
	s.mu.Unlock()
	if d != nil {
		d.cancel()
	}
}

// wake tells the driver of a job in this process to look at the job again.
func (s *Service) wake(jobID string) {
	s.mu.Lock()
	d := s.drivers[jobID]
	s.mu.Unlock()
	if d != nil {
		select {
		case d.wake <- struct{}{}:
		default:
		}
	}
}

// adopt claims every running job that no process drives: a job of this process without a driver,
// and a job whose owner let its claim run out, which happens when a server stops. The claim is one
// conditional update, so that exactly one of several server processes gets the job.
func (s *Service) adopt(ctx context.Context) error {
	var ids []string
	now := s.now()
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		ids = nil
		rows, err := tx.Query(ctx, `
SELECT id FROM architecture_jobs WHERE state = 1 AND (owner = $1 OR lease_until IS NULL OR lease_until < $2)`, s.instance, now)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	for _, id := range ids {
		s.mu.Lock()
		driven := s.drivers[id] != nil
		s.mu.Unlock()
		if driven {
			continue
		}
		claimed := false
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			tag, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET owner = $2, lease_until = $3
WHERE id = $1 AND state = 1 AND (owner = $2 OR lease_until IS NULL OR lease_until < $4)`,
				id, s.instance, now.Add(s.limits.Lease), now)
			claimed = err == nil && tag.RowsAffected() == 1
			return err
		})
		if err != nil {
			return err
		}
		if claimed {
			s.drive(id)
		}
	}
	return nil
}

// heartbeat renews the claim of this process on a job until the context ends. When the claim is
// gone, because the job ended or another process took it, it stops the driver.
func (s *Service) heartbeat(ctx context.Context, jobID string, d *driver) {
	ticker := time.NewTicker(s.limits.Lease / 3)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		held := true
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			tag, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET lease_until = $2 WHERE id = $1 AND state = 1 AND owner = $3`,
				jobID, s.now().Add(s.limits.Lease), s.instance)
			if err == nil {
				held = tag.RowsAffected() == 1
			}
			return err
		})
		if err == nil && !held {
			d.cancel()
			return
		}
	}
}

// pause waits, and reports false when the context ended first.
func pause(ctx context.Context, wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// runJob drives one job through its steps until it ends, until another process owns it, or until
// the server stops. Every step reads the job from the database first, so a driver that takes a
// job over continues where the last one stopped.
func (s *Service) runJob(ctx context.Context, jobID string, d *driver) {
	beat, stopBeat := context.WithCancel(ctx)
	defer stopBeat()
	go s.heartbeat(beat, jobID, d)
	defer s.cache.dropJob(jobID)

	failures := 0
	for ctx.Err() == nil {
		job, err := s.loadJob(ctx, jobID)
		if errors.Is(err, errNoJob) {
			return
		}
		if err == nil {
			if !job.running() || job.owner != s.instance {
				return
			}
			switch {
			case job.blueprint:
				// A blueprint scans nothing: its agent plans from the specification.
				err = s.stepBlueprint(ctx, job, d)
			case job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING:
				err = s.stepScan(ctx, job)
			case job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_TRANSFERRING:
				err = s.stepTransfer(ctx, job)
			case job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING:
				err = s.stepPlan(ctx, job, d)
			case job.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING:
				err = s.stepDescribe(ctx, job, d)
			default:
				err = s.stepBuild(ctx, job)
			}
		}
		switch {
		case err == nil:
			failures = 0
		case errors.Is(err, errStopped) || ctx.Err() != nil:
			return
		default:
			// The database or the server failed for a moment. The step runs again.
			failures++
			s.log.WarnContext(ctx, "A step of an Architecture job failed.", "job", jobID, "error", err)
			if failures >= 5 {
				_ = s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER, sentenceServerFailed)
				return
			}
			if !pause(ctx, s.limits.PollMax) {
				return
			}
		}
	}
}

// mutate changes a running job that this process drives, in one write. It returns errStopped when
// the job ended or another process owns it. A change that touches more than the job's row, or that
// reaches the agent, says so in holds. Such a change cancels the job of an import that ended.
func (s *Service) mutate(ctx context.Context, jobID string, holds hold,
	change func(ctx context.Context, tx *store.Tx, job *jobRow, repo repoRow) error) (jobRow, error) {
	var out jobRow
	var ended bool
	err := s.write(ctx, func(ctx context.Context, tx *store.Tx) error {
		ended = false
		var repo repoRow
		if holds != holdJob {
			peek, err := readJob(ctx, tx, jobID, false)
			if errors.Is(err, errNoJob) {
				return errStopped
			}
			if err != nil {
				return err
			}
			if holds == holdAgent {
				repo, err = s.lockForAgent(ctx, tx, peek.repositoryID, peek.machineID)
			} else {
				repo, err = lockRepo(ctx, tx, peek.repositoryID)
			}
			if err != nil {
				return err
			}
		}
		job, err := readJob(ctx, tx, jobID, true)
		if errors.Is(err, errNoJob) {
			return errStopped
		}
		if err != nil {
			return err
		}
		if !job.running() || job.owner != s.instance {
			return errStopped
		}
		if holds != holdJob {
			active, err := importJobActive(ctx, tx, jobID)
			if err != nil || !active {
				ended = err == nil
				return err
			}
		}
		before := jobView(job)
		if err := change(ctx, tx, &job, repo); err != nil {
			return err
		}
		now := s.now()
		job.updatedAt = now
		if job.running() {
			lease := now.Add(s.limits.Lease)
			job.leaseUntil = &lease
		}
		if err := saveJob(ctx, tx, job); err != nil {
			return err
		}
		after := jobView(job)
		before.UpdatedAt, after.UpdatedAt = nil, nil
		if !proto.Equal(before, after) {
			if err := changed(tx, job.repositoryID); err != nil {
				return err
			}
		}
		out = job
		return nil
	})
	if err == nil && ended {
		// The cancel can reach the agent, so it takes the machine first and needs a write of its own.
		if err = s.write(ctx, func(ctx context.Context, tx *store.Tx) error { return s.cancelJob(ctx, tx, jobID) }); err == nil {
			err = errStopped
		}
	}
	return out, err
}

// fail ends a job as failed with a sentence for the page. An earlier graph stays readable.
func (s *Service) fail(ctx context.Context, job jobRow, kind lgtmv1.ArchitectureFailureKind, sentence string) error {
	holds := holdRepository
	if job.describing() {
		// Agents may still describe shares, and the end of the job stops them.
		holds = holdAgent
	}
	_, err := s.mutate(ctx, job.id, holds, func(ctx context.Context, tx *store.Tx, j *jobRow, repo repoRow) error {
		now := s.now()
		j.state = lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_FAILED
		j.failure, j.failureSentence = kind, cleanSentence(sentence, 400)
		j.activity, j.finishedAt = "", &now
		return s.closeJob(ctx, tx, j, repo)
	})
	if err != nil {
		return err
	}
	if !job.blueprint && kind != lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_RUNNER_OFFLINE &&
		kind != lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_INTERRUPTED {
		// The runner may still hold the scan of a job that failed on the server.
		s.release(job)
	}
	return nil
}

// lost ends a job whose runner no longer knows its scan. When another server process asked for
// the scan, the server restarted in between. Otherwise the runner did.
func (s *Service) lost(ctx context.Context, job jobRow) error {
	if job.scanOwner != "" && job.scanOwner != s.instance {
		return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_INTERRUPTED, sentenceInterrupted)
	}
	return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_RUNNER_OFFLINE, sentenceRestarted)
}

// transient reports whether a failed call is worth another try within the grace: the runner did
// not answer, or it has too many calls in progress.
func transient(err error) bool {
	var failure *callFailure
	if errors.As(err, &failure) {
		return failure.kind == linkv1.CallErrorKind_CALL_ERROR_KIND_BUSY
	}
	return errors.Is(err, errNoAnswer)
}

// scanFailure is the sentence of a call that the runner refused while it scanned.
func scanFailure(err error) string {
	var failure *callFailure
	if errors.As(err, &failure) {
		switch failure.kind {
		case linkv1.CallErrorKind_CALL_ERROR_KIND_UNSUPPORTED:
			return sentenceOldRunner
		case linkv1.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND:
			return sentenceNoCheckout
		}
		if failure.detail != "" {
			return sentenceScanFailed + " " + failure.detail
		}
	}
	return sentenceScanFailed
}

// stepActivity is the sentence of a step of the runner's scan.
func stepActivity(status *linkv1.ArchitectureScanStatus) string {
	switch status.GetStep() {
	case "listing":
		return "The runner lists the tracked files."
	case "reading":
		if status.GetFilesTotal() > 0 {
			return fmt.Sprintf("The runner reads the files: %d of %d.", status.GetFilesDone(), status.GetFilesTotal())
		}
		return "The runner reads the files."
	case "linking":
		return "The runner connects definitions, calls and addresses."
	case "packing":
		return "The runner packs the result."
	}
	return "The runner scans the checkout."
}

// stepScan asks the runner to scan and follows the scan until it is done. It asks again after one
// second at first and after three seconds at most, and copies the progress to the job.
func (s *Service) stepScan(ctx context.Context, job jobRow) error {
	wait := s.limits.PollMin
	var silentSince time.Time
	for {
		starting := !job.scanStarted
		var status *linkv1.ArchitectureScanStatus
		var err error
		if starting {
			var active bool
			if err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				var err error
				active, err = importJobActive(ctx, tx, job.id)
				return err
			}); err != nil {
				return err
			}
			if !active {
				if err := s.write(ctx, func(ctx context.Context, tx *store.Tx) error { return s.cancelJob(ctx, tx, job.id) }); err != nil {
					return err
				}
				return errStopped
			}
			status, err = s.scanStart(ctx, job)
		} else {
			status, err = s.scanPoll(ctx, job)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			if !transient(err) {
				return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN, scanFailure(err))
			}
			if silentSince.IsZero() {
				silentSince = time.Now()
			}
			if time.Since(silentSince) >= s.limits.OfflineGrace {
				return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_RUNNER_OFFLINE, sentenceOffline)
			}
			if job, err = s.mutate(ctx, job.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
				j.activity = activityWaiting
				return nil
			}); err != nil {
				return err
			}
			if !pause(ctx, s.limits.PollMin) {
				return ctx.Err()
			}
			continue
		}
		silentSince = time.Time{}

		switch status.GetState() {
		case linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_RUNNING:
			if job, err = s.mutate(ctx, job.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
				if starting {
					j.scanStarted, j.scanOwner = true, s.instance
				}
				j.filesDone, j.filesTotal = int64(status.GetFilesDone()), int64(status.GetFilesTotal())
				j.filesReused = int64(status.GetFilesReused())
				j.keepPreview(status)
				j.activity = stepActivity(status)
				if revision := status.GetRevision(); revision != "" {
					j.revision = clip(revision, 64)
				}
				return nil
			}); err != nil {
				return err
			}
			if !pause(ctx, wait) {
				return ctx.Err()
			}
			wait = min(wait+wait/2, s.limits.PollMax)
		case linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_DONE:
			_, err = s.mutate(ctx, job.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
				if starting {
					j.scanStarted, j.scanOwner = true, s.instance
				}
				if total := int64(status.GetFilesTotal()); total > 0 {
					j.filesDone, j.filesTotal = total, total
				}
				j.filesReused = int64(status.GetFilesReused())
				j.keepPreview(status)
				j.resultBytes = int64(min(status.GetResultBytes(), 1<<62))
				j.resultSHA = status.GetResultSha256()
				if revision := status.GetRevision(); revision != "" {
					j.revision = clip(revision, 64)
				}
				j.stage = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_TRANSFERRING
				j.activity = activityReceiving
				return nil
			})
			return err
		case linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_FAILED:
			sentence := sentenceScanFailed
			if detail := cleanSentence(status.GetError(), 256); detail != "" {
				sentence += " " + detail
			}
			return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN, sentence)
		case linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_CANCELLED:
			return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN, sentenceScanStopped)
		case linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN:
			if starting {
				return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN, sentenceScanFailed)
			}
			return s.lost(ctx, job)
		default:
			return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN, sentenceScanFailed)
		}
	}
}

// errPartSize says that a part of a result did not have the size that the scan announced.
var errPartSize = errors.New("A part of the scan had an unexpected size.")

// download reads the compressed result of a scan in parts of at most 1 MiB.
func (s *Service) download(ctx context.Context, job jobRow, size uint64) ([]byte, error) {
	data := make([]byte, 0, size)
	var silentSince time.Time
	shown := int64(-1)
	for uint64(len(data)) < size {
		length := min(uint64(readPart), size-uint64(len(data)))
		total, part, err := s.scanRead(ctx, job, uint64(len(data)), length)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if !transient(err) {
				return nil, err
			}
			if silentSince.IsZero() {
				silentSince = time.Now()
			}
			if time.Since(silentSince) >= s.limits.OfflineGrace {
				return nil, errNoAnswer
			}
			if !pause(ctx, s.limits.PollMin) {
				return nil, ctx.Err()
			}
			continue
		}
		silentSince = time.Time{}
		if total != size || len(part) == 0 || uint64(len(part)) > length {
			return nil, errPartSize
		}
		data = append(data, part...)
		if megabytes := int64(len(data) >> 20); megabytes != shown && size > readPart {
			shown = megabytes
			if _, err := s.mutate(ctx, job.id, holdJob, func(_ context.Context, _ *store.Tx, j *jobRow, _ repoRow) error {
				j.activity = fmt.Sprintf("Receiving the scan from the runner: %d of %d MiB.", megabytes, (size+1<<20-1)>>20)
				return nil
			}); err != nil {
				return nil, err
			}
		}
	}
	return data, nil
}

// stepTransfer receives the result of the scan, checks its size and its SHA-256, bounds its size
// after decompression, decodes it and stores it with the job.
func (s *Service) stepTransfer(ctx context.Context, job jobRow) error {
	const (
		scanKind  = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_SCAN
		largeKind = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_TOO_LARGE
		otherKind = lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_OTHER
	)
	size := uint64(job.resultBytes)
	switch {
	case size == 0:
		return s.fail(ctx, job, scanKind, sentenceEmpty)
	case size > s.limits.MaxResultBytes:
		return s.fail(ctx, job, largeKind, sentenceTooLarge)
	case len(job.resultSHA) != sha256.Size:
		return s.fail(ctx, job, otherKind, sentenceDamaged)
	}
	var data []byte
	for attempt := 0; ; attempt++ {
		var err error
		data, err = s.download(ctx, job, size)
		if err == nil {
			if sum := sha256.Sum256(data); bytes.Equal(sum[:], job.resultSHA) {
				break
			}
			err = errPartSize
		}
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.Is(err, errStopped):
			return err
		case errors.Is(err, errNoAnswer):
			return s.fail(ctx, job, lgtmv1.ArchitectureFailureKind_ARCHITECTURE_FAILURE_KIND_RUNNER_OFFLINE, sentenceOffline)
		case errors.Is(err, errPartSize):
			// A damaged transfer is read once more before the job gives up.
			if attempt >= 1 {
				return s.fail(ctx, job, otherKind, sentenceDamaged)
			}
		default:
			var failure *callFailure
			if !errors.As(err, &failure) && !errors.Is(err, errBadReply) {
				return err
			}
			// The runner refused the read. A runner that no longer knows the job lost its scan.
			if status, pollErr := s.scanPoll(ctx, job); pollErr == nil &&
				status.GetState() == linkv1.ArchitectureScanState_ARCHITECTURE_SCAN_STATE_UNKNOWN {
				return s.lost(ctx, job)
			}
			return s.fail(ctx, job, scanKind, scanFailure(err))
		}
	}
	scan, err := decodeScan(data, s.limits.MaxScanBytes)
	switch {
	case errors.Is(err, errScanTooLarge):
		return s.fail(ctx, job, largeKind, sentenceTooLarge)
	case errors.Is(err, errScanVersion):
		return s.fail(ctx, job, otherKind, sentenceVersion)
	case err != nil:
		return s.fail(ctx, job, otherKind, sentenceUnreadable)
	}
	if s.importModels != nil {
		var matches bool
		err = s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			head, err := importHead(ctx, tx, job.id)
			matches = matchesImport(head, scan)
			return err
		})
		if err != nil {
			return err
		}
		if !matches {
			return s.fail(ctx, job, otherKind, "The import worktree changed before Architecture could scan its starting commit.")
		}
	}
	_, err = s.mutate(ctx, job.id, holdJob, func(ctx context.Context, tx *store.Tx, j *jobRow, _ repoRow) error {
		if _, err := tx.Exec(ctx, `UPDATE architecture_jobs SET scan = $2 WHERE id = $1`, j.id, data); err != nil {
			return err
		}
		if revision := scan.GetRevision(); revision != "" {
			j.revision = clip(revision, 64)
		}
		files := int64(len(scan.GetFiles()))
		j.filesDone, j.filesTotal, j.filesReused = files, files, max(j.filesReused, int64(scan.GetFilesReused()))
		if j.useAgent {
			j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING, activityPreparing
		} else {
			j.stage, j.activity = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING, activityBuilding
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.cache.keepScan(job.id, scan)
	return nil
}
