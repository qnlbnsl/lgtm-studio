package signins

import (
	"context"
	"errors"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// maxAccountBytes bounds the account that a harness reports, as the description report does.
const maxAccountBytes = 256

// RecordOutcome records the last outcome of a sign-in on a machine and its time (rule 39): "Works"
// for a signed-in description or a start that began with the sign-in, and "Refused" for a
// description that reports signed out or a start that failed as signed out (rule 40). A signed-in
// description also records the account that the harness reports (rule 69). A machine that the owner
// signed out of the sign-in keeps showing signed out, because the outcome came from a secret that
// is gone. An outcome of a sign-in that no longer exists changes nothing. The caller's write holds
// the machine's lock.
func RecordOutcome(ctx context.Context, tx *store.Tx, machineID, id string, works bool, account *string) error {
	if !lowerUUID.MatchString(id) || machineID == "" {
		return nil
	}
	if account != nil && (len(*account) > maxAccountBytes || !utf8.ValidString(*account)) {
		account = nil
	}
	state := "refused"
	if works {
		state = "works"
	}
	var harness string
	err := tx.QueryRow(ctx, `SELECT harness FROM sign_ins WHERE id = $1`, id).Scan(&harness)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO sign_in_machines (sign_in_id, harness, machine_id, state, checked_at, account)
VALUES ($1, $2, $3, $4, clock_timestamp(), $5)
ON CONFLICT (sign_in_id, machine_id) DO UPDATE
SET state = EXCLUDED.state, check_failure = 0, checked_at = EXCLUDED.checked_at,
    account = coalesce(EXCLUDED.account, sign_in_machines.account)
WHERE sign_in_machines.state <> 'signed_out'`, id, harness, machineID, state, account)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordStanding(ctx, tx, id, store.Saved)
}
