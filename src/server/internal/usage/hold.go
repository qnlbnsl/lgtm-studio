package usage

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// StartOutOfUsage reports whether the account that an agent's start was bound to is out of usage
// now, so that the agent's idle turns and its queued work wait for the account's reset (issue
// 134). An account is out of usage while a stored window of it that applies to the model is used
// up or rejected, and the window's reset lies ahead. A window for another model does not apply,
// and an empty model is a harness default that any model's window may apply to. A window or a
// denial without a reset time holds nothing, because no time is known for its end: the stall
// watch's usage tries find out when such an account works again. The account is the sign-in's row
// when the machine reported the start's account for a sign-in of the server, and the machine's
// row of the harness while that row is still bound to the account. A start without a bound
// account is never out of usage.
func StartOutOfUsage(ctx context.Context, q machines.Querier, startID, modelID string) (bool, error) {
	var out bool
	err := q.QueryRow(ctx, `
WITH start AS (
    SELECT machine_id, harness, account_id FROM usage_starts WHERE start_id = $1 AND account_id <> ''
), account AS (
    SELECT $5 || b.sign_in_id AS id FROM usage_sign_in_accounts b JOIN start s
        ON b.machine_id = s.machine_id AND b.account_id = s.account_id
    UNION ALL
    SELECT a.id FROM usage_accounts a JOIN start s
        ON a.id = s.machine_id || '/' || s.harness AND a.account_id = s.account_id AND a.signed_in
)
SELECT EXISTS (
    SELECT FROM usage_limits l JOIN account ON l.account_row = account.id
    WHERE NOT l.restriction_cleared AND (l.model_id = '' OR $2 = '' OR l.model_id = $2)
        AND (l.signal = $3 OR l.used_basis_points >= $4) AND l.resets_at > clock_timestamp()
)`, startID, modelID, int16(linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED), exhaustedBasisPoints, signInSlotPrefix).Scan(&out)
	return out, err
}
