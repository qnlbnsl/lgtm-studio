// Package sessionrecovery serializes ownership of a native session across machines.
package sessionrecovery

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

var ErrUnavailable = store.NewDomainError("This checkpoint is no longer available for this repository and account. Refresh the list and check whether the source reconnected.")

// Claimed tests the backup row b. A destination reserves the snapshot before
// launch. A failed launch that never opened a session releases its reservation
// once cleanup finishes. After a successful handoff the destination owns the
// conversation, even when stopped. Its own checkpoints supply the next handoff.
const Claimed = `(coalesce(b.transferred,false) OR EXISTS (
    SELECT FROM native_session_restores r JOIN agents d ON d.id=r.agent_id
    WHERE r.backup_id=b.id AND
        (d.session_id IS NOT NULL OR d.holds_folder OR d.state NOT IN ('failed','stopped'))
))`

// Eligible applies to the source agent a and its current backup b.
const matches = `NOT a.chat_retired AND a.session_id=b.session_id AND a.sign_in_id=b.sign_in_id AND a.harness=b.harness AND NOT ` + Claimed
const Eligible = `a.state IN ('failed','stopped') AND NOT a.holds_folder AND ` + matches

// The disconnect is durable only after the stream has been removed. The
// machine lock serializes this check with admission of a replacement stream.
// A failed handoff can be retried without waiting for the old machine.
const Disconnected = `a.holds_folder AND a.start_id IS NOT NULL AND a.handoff_mode IS NULL AND NOT a.writer_closed
    AND NOT EXISTS (SELECT FROM link_connections c WHERE c.machine_id=a.machine_id)
    AND ((a.state IN ('idle','working') AND NOT EXISTS (
        SELECT FROM agent_stop_intents i WHERE i.agent_id=a.id AND i.start_id=a.start_id))
      OR (a.state='stopped' AND EXISTS (
        SELECT FROM agent_stop_intents i WHERE i.agent_id=a.id AND i.start_id=a.start_id AND i.owner_requested_by='session_recovery')))
    AND ` + matches

type SourceStopper interface {
	StopDisconnectedSource(context.Context, *store.Tx, string) error
}

// Claim locks the same source row as upload and resume. Read the head and
// its reservations in a separate statement so a transaction that waited for
// the lock sees the winner's committed changes under read committed isolation.
func Claim(ctx context.Context, tx *store.Tx, source, repository, account, harness, destination string) (string, error) {
	return ClaimSelected(ctx, tx, source, repository, account, harness, destination, "", "", nil)
}

// ClaimSelected binds explicit takeovers to the exact offline start and
// snapshot the owner saw. Older runners can recover only released sessions.
func ClaimSelected(ctx context.Context, tx *store.Tx, source, repository, account, harness, destination, expected, disconnectedStart string, stopper SourceStopper) (string, error) {
	predicate := Eligible
	if disconnectedStart != "" {
		if stopper == nil || expected == "" {
			return "", ErrUnavailable
		}
		predicate = Disconnected
	}
	var locked string
	err := tx.QueryRow(ctx, `SELECT id FROM agents WHERE id=$1 FOR UPDATE`, source).Scan(&locked)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	var backup, session, start string
	err = tx.QueryRow(ctx, `SELECT b.id,b.session_id,coalesce(a.start_id,'') FROM native_session_heads h
        JOIN native_session_backups b ON b.id=h.backup_id JOIN agents a ON a.id=h.agent_id
        JOIN projects p ON p.id=a.project_id
        WHERE a.id=$1 AND NOT p.deleted AND p.repository_id=$2 AND b.sign_in_id=$3 AND b.harness=$4 AND `+predicate,
		source, repository, account, harness).Scan(&backup, &session, &start)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnavailable
	}
	if err != nil {
		return "", err
	}
	if expected != "" && backup != expected {
		return "", ErrUnavailable
	}
	if disconnectedStart != "" {
		if start != disconnectedStart {
			return "", ErrUnavailable
		}
		if err := stopper.StopDisconnectedSource(ctx, tx, source); err != nil {
			return "", err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO native_session_restores(agent_id,backup_id) VALUES($1,$2)`, destination, backup)
	if err != nil {
		return "", err
	}
	return session, tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: source, Change: store.Saved})
}
