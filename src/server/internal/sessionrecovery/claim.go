// Package sessionrecovery serializes ownership of a native session across machines.
package sessionrecovery

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var ErrUnavailable = store.NewDomainError("Recovery requires an unclaimed backup from a stopped or failed agent in this repository and account.")

// Claimed tests the backup row b. A destination reserves the snapshot before
// launch. A failed launch that never opened a session releases its reservation
// once cleanup finishes. After a successful handoff the destination owns the
// conversation, even when stopped. Its own checkpoints supply the next handoff.
const Claimed = `EXISTS (
    SELECT FROM native_session_restores r JOIN agents d ON d.id=r.agent_id
    WHERE r.backup_id=b.id AND
        (d.session_id IS NOT NULL OR d.holds_folder OR d.state NOT IN ('failed','stopped'))
)`

// Eligible applies to the source agent a and its current backup b.
const Eligible = `NOT a.chat_retired AND a.state IN ('failed','stopped') AND NOT a.holds_folder
    AND a.session_id=b.session_id AND a.sign_in_id=b.sign_in_id AND a.harness=b.harness
    AND NOT ` + Claimed

// Claim locks the same source row as upload and resume. Read the head and
// its reservations in a separate statement so a transaction that waited for
// the lock sees the winner's committed changes under read committed isolation.
func Claim(ctx context.Context, tx *store.Tx, source, repository, account, harness, destination string) (string, error) {
	var locked string
	err := tx.QueryRow(ctx, `SELECT id FROM agents WHERE id=$1 FOR UPDATE`, source).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	var backup, session string
	err = tx.QueryRow(ctx, `SELECT b.id,b.session_id FROM native_session_heads h
        JOIN native_session_backups b ON b.id=h.backup_id JOIN agents a ON a.id=h.agent_id
        JOIN projects p ON p.id=a.project_id
        WHERE a.id=$1 AND p.repository_id=$2 AND b.sign_in_id=$3 AND b.harness=$4 AND `+Eligible,
		source, repository, account, harness).Scan(&backup, &session)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO native_session_restores(agent_id,backup_id) VALUES($1,$2)`, destination, backup)
	return session, err
}
