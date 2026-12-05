package usage

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
)

// StartUsageHold reports the account that an agent's start was bound to, whether a row of that
// account exists now, and until when it is out of usage, so that the agent's idle turns and its
// queued work wait for the account's reset (issue 134). A start without a bound account answers an
// empty account. The Agents part records the deadline for the account, and a missing row never
// releases or discards its queue.
//
// The account's row is the sign-in's row when the machine reported the start's account for a
// sign-in of the server, the row of a sign-in without usage windows when the start used one, and
// the machine's row of the harness while that row is still bound to the account. While such a row
// exists, until is the latest end of what holds it, or zero when nothing does:
//   - a stored window that applies to the model, is used up or rejected, and resets ahead. A window
//     for another model does not apply, and an empty model is a harness default that any model's
//     window may apply to. A window without a reset time holds nothing.
//   - the denial of a sign-in without usage windows, for the hour that the Usage part keeps it
//     (windowlessQuotaPeriod). The hour applies only to the synthetic account of such a sign-in,
//     the identity that expireWindowlessQuota expires; a windowed sign-in's denial holds nothing
//     by itself.
func StartUsageHold(ctx context.Context, q machines.Querier, startID, modelID string) (accountID string, until time.Time, present bool, err error) {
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
SELECT coalesce((SELECT account_id FROM start), ''),
    (SELECT GREATEST(
        (SELECT max(l.resets_at) FROM usage_limits l JOIN account ON l.account_row = account.id
         WHERE NOT l.restriction_cleared AND (l.model_id = '' OR $2 = '' OR l.model_id = $2)
            AND (l.signal = $3 OR l.used_basis_points >= $4) AND l.resets_at > clock_timestamp()),
        (SELECT max(p.observed_at + $6::double precision * interval '1 second') FROM present p
         WHERE p.denied AND p.id = p.machine_id AND p.id LIKE $5 || '%'
            AND p.account_id = encode(sha256(convert_to(p.id, 'UTF8')), 'hex')
            AND p.observed_at + $6::double precision * interval '1 second' > clock_timestamp()))),
    EXISTS (SELECT FROM present)`,
		startID, modelID, int16(linkv1.LimitSignal_LIMIT_SIGNAL_REJECTED), exhaustedBasisPoints, signInSlotPrefix,
		windowlessQuotaPeriod.Seconds()).Scan(&accountID, &end, &present)
	if end != nil {
		until = *end
	}
	return accountID, until, present, err
}
