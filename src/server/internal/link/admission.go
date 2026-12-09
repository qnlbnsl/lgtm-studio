package link

import (
	"context"
	"math"
	"regexp"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// RunAnnouncement identifies a client process and describes its event history.
type RunAnnouncement struct {
	StartAgentPolicyVersion   uint32
	GenerateTextPolicyVersion uint32
	ID                        string
	FirstEventNumber          uint64
	AcknowledgedEventNumber   uint64
	LastEventNumber           uint64
}

var runUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

type runAdmission struct {
	mark            int64
	replayThrough   int64
	pendingBoundary int64
	unseen          bool
}

func (announcement RunAnnouncement) valid() bool {
	return runUUID.MatchString(announcement.ID) &&
		announcement.FirstEventNumber > 0 && announcement.FirstEventNumber <= 1<<63 &&
		announcement.LastEventNumber <= math.MaxInt64 &&
		announcement.AcknowledgedEventNumber <= announcement.LastEventNumber &&
		announcement.FirstEventNumber-1 <= announcement.LastEventNumber
}

// classifyRun reads the durable fences with the machine row locked.
func classifyRun(ctx context.Context, tx *store.Tx, machineID string, announcement RunAnnouncement) (runAdmission, error) {
	if !announcement.valid() {
		return runAdmission{}, ErrInvalidMessage
	}
	run := runAdmission{replayThrough: int64(announcement.FirstEventNumber - 1)}
	var latestID string
	var knownBoundary *int64
	err := tx.QueryRow(ctx, `
SELECT m.event_mark, COALESCE(m.admitted_run_id, ''), known.replay_through,
       CASE WHEN m.admitted_run_id IS DISTINCT FROM m.ready_run_id
            THEN COALESCE(latest.replay_through, 0) ELSE 0 END
FROM link_machines m
LEFT JOIN link_runs known ON known.machine_id = m.machine_id AND known.run_id = $2
LEFT JOIN link_runs latest ON latest.machine_id = m.machine_id AND latest.run_id = m.admitted_run_id
WHERE m.machine_id = $1`, machineID, announcement.ID).
		Scan(&run.mark, &latestID, &knownBoundary, &run.pendingBoundary)
	if err != nil && err != pgx.ErrNoRows {
		return runAdmission{}, err
	}
	if knownBoundary != nil {
		if latestID != announcement.ID || *knownBoundary != run.replayThrough {
			return runAdmission{}, ErrInvalidMessage
		}
		return run, nil
	}

	run.unseen = true
	return run, nil
}

// runReady checks readiness after the caller locks the machine and checks the stream.
func runReady(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
	var ready bool
	err := tx.QueryRow(ctx, `
SELECT admitted_run_id IS NOT NULL AND admitted_run_id IS NOT DISTINCT FROM ready_run_id
FROM link_machines WHERE machine_id = $1`, machineID).Scan(&ready)
	return ready, err
}

// readRunPromotion selects a promotion under the current stream's machine lock.
func readRunPromotion(ctx context.Context, tx *store.Tx, machineID string, mark uint64) (RunChange, error) {
	change := RunChange{MachineID: machineID}
	var replayThrough int64
	err := tx.QueryRow(ctx, `
SELECT m.admitted_run_id, COALESCE(m.ready_run_id, ''), r.replay_through
FROM link_machines m
JOIN link_runs r ON r.machine_id = m.machine_id AND r.run_id = m.admitted_run_id
WHERE m.machine_id = $1 AND r.replay_through <= $2
  AND m.ready_run_id IS DISTINCT FROM m.admitted_run_id`,
		machineID, mark).Scan(&change.RunID, &change.PreviousRunID, &replayThrough)
	if err == pgx.ErrNoRows {
		return RunChange{}, nil
	}
	if err != nil {
		return RunChange{}, err
	}
	change.FirstEventNumber = uint64(replayThrough) + 1
	return change, nil
}

// promoteRun makes the selected run ready while the caller holds the machine lock.
func (s *State) promoteRun(ctx context.Context, tx *store.Tx, change RunChange) error {
	if change.RunID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
UPDATE link_machines SET ready_run_id = $2 WHERE machine_id = $1`,
		change.MachineID, change.RunID); err != nil {
		return err
	}
	return s.dispatchRunChange(ctx, tx, change)
}
