package link

import (
	"context"
	"math"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// reconcileHistory settles history under the admitting write's machine lock.
func (s *State) reconcileHistory(ctx context.Context, tx *store.Tx, machineID string, mark uint64, run runAdmission, announcement RunAnnouncement) (bool, error) {
	raised := mark > uint64(run.mark)
	if raised {
		if err := s.settleHistoryResults(ctx, tx, machineID, mark); err != nil {
			return false, err
		}
	}
	var stagedWatermark uint64
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(MAX(staged_event_number), 0)
FROM link_commands
WHERE machine_id = $1 AND staged_event_number IS NOT NULL`, machineID).Scan(&stagedWatermark); err != nil {
		return false, err
	}
	predecessor := max(stagedWatermark, uint64(run.pendingBoundary))
	reset := announcement.LastEventNumber < max(mark, predecessor) ||
		run.unseen && (announcement.FirstEventNumber <= predecessor || (!raised && announcement.FirstEventNumber <= mark))
	if !reset {
		return false, nil
	}
	if err := s.settleHistoryResults(ctx, tx, machineID, math.MaxInt64); err != nil {
		return false, err
	}
	handedOver, err := readCommandsToSettle(ctx, tx, `
WHERE machine_id = $1 AND outcome IS NULL AND staged_outcome IS NULL
  AND action <> 'set_state' AND handoff_started
ORDER BY seq`, machineID)
	if err != nil {
		return false, err
	}
	for _, command := range handedOver {
		if err := s.finishCommandWithCause(ctx, tx, machineID, command, OutcomeHistoryRestored, nil, "", admissionRepairSettlement); err != nil {
			return false, err
		}
	}
	return true, nil
}

func (s *State) settleHistoryResults(ctx context.Context, tx *store.Tx, machineID string, mark uint64) error {
	commands, err := readCoveredResults(ctx, tx, machineID, mark)
	if err != nil {
		return err
	}
	return s.settleCoveredResults(ctx, tx, machineID, commands, admissionRepairSettlement)
}
