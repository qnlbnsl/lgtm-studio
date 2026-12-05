package usage

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// StartUsageHold reports until when the account that an agent's start was bound to is out of usage,
// so that the agent's idle turns and its queued work wait for the account's reset (issue 134).
//
// The account is the sign-in's row when the machine reported the start's account for a sign-in of
// the server, the row of a sign-in without usage windows when the start used one, and the
// machine's row of the harness while that row is still bound to the account. present is true when
// such a row exists now. gone is true when the start was bound to an account, no row of it exists,
// and the machine's slot of the harness has no signed-in account either: the account was signed out
// or removed. A start without a bound account is neither.
//
// While the account is present, until is the latest end of what holds it, or zero when nothing
// does:
//   - a stored window that applies to the model, is used up or rejected, and resets ahead. A window
//     for another model does not apply, and an empty model is a harness default that any model's
//     window may apply to. A window without a reset time holds nothing.
//   - the denial of a sign-in without usage windows, for the hour that the Usage part keeps it
//     (windowlessQuotaPeriod).
func StartUsageHold(ctx context.Context, q machines.Querier, startID, modelID string) (until time.Time, present, gone bool, err error) {
	var end *time.Time
	err = q.QueryRow(ctx, `
WITH start AS (
    SELECT machine_id, harness, account_id FROM usage_starts WHERE start_id = $1 AND account_id <> ''
), account AS (
    SELECT $5 || b.sign_in_id AS id FROM usage_sign_in_accounts b JOIN start s
        ON b.machine_id = s.machine_id AND b.account_id = s.account_id
    UNION
    SELECT a.id FROM usage_accounts a JOIN start s
        ON a.id = s.machine_id || '/' || s.harness AND a.account_id = s.account_id AND a.signed_in
    UNION
    SELECT a.id FROM usage_accounts a JOIN start s
        ON a.account_id = s.account_id AND a.id = a.machine_id AND a.id LIKE $5 || '%' AND a.signed_in
), present AS (
    SELECT a.* FROM usage_accounts a JOIN account ON a.id = account.id
)
SELECT
    (SELECT GREATEST(
        (SELECT max(l.resets_at) FROM usage_limits l JOIN account ON l.account_row = account.id
         WHERE NOT l.restriction_cleared AND (l.model_id = '' OR $2 = '' OR l.model_id = $2)
            AND (l.signal = $3 OR l.used_basis_points >= $4) AND l.resets_at > clock_timestamp()),
        (SELECT max(p.observed_at + $6::double precision * interval '1 second') FROM present p
         WHERE p.denied AND p.id = p.machine_id AND p.id LIKE $5 || '%'
            AND p.observed_at + $6::double precision * interval '1 second' > clock_timestamp()))),
    EXISTS (SELECT FROM present),
    EXISTS (SELECT FROM start) AND NOT EXISTS (SELECT FROM present) AND NOT EXISTS (
        SELECT FROM usage_accounts a JOIN start s ON a.id = s.machine_id || '/' || s.harness AND a.signed_in)`,
		startID, modelID, int16(linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED), exhaustedBasisPoints, signInSlotPrefix,
		windowlessQuotaPeriod.Seconds()).Scan(&end, &present, &gone)
	if end != nil {
		until = *end
	}
	return until, present, gone, err
}
