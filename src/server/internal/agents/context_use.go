package agents

import (
	"context"
	"math"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyContextObserved stores the newest reading of an agent's context window under the machine
// lock. The reading must come from the agent's bound start and producing run. A reading replaces
// the stored one only when its event number is newer, so a replayed report changes nothing. The
// reading never enters the token ledger.
func (s *Service) ApplyContextObserved(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
	report := event.GetContextObserved()
	if !link.ValidContextObserved(report) || event.GetNumber() == 0 || event.GetNumber() > math.MaxInt64 {
		return nil
	}
	writer, err := lockTranscriptWriter(ctx, tx, machineID, report.AgentId, report.StartId, report.RunId, 0)
	if err != nil || writer == nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
UPDATE agents SET context_used_tokens = $5, context_window_tokens = $6, context_observed_at = transaction_timestamp(),
    context_event_number = $7
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND run_id = $4
    AND (context_event_number IS NULL OR context_event_number < $7)`,
		report.GetAgentId(), machineID, report.GetStartId(), report.GetRunId(),
		int64(report.GetUsedTokens()), int64(report.GetWindowTokens()), int64(event.GetNumber()))
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", report.GetAgentId())
}
