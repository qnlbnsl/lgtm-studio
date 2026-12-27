package agents

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A destination has no session of its own until it confirms the selected
// checkpoint. Never accept another conversation or retry it as a fresh start.
func pendingRestore(ctx context.Context, tx *store.Tx, agent string) (source, session string, err error) {
	err = tx.QueryRow(ctx, `SELECT b.agent_id,
        CASE WHEN d.sign_in_id=b.sign_in_id AND d.harness=b.harness THEN b.session_id ELSE '' END
        FROM native_session_restores r JOIN native_session_backups b ON b.id=r.backup_id
        JOIN agents d ON d.id=r.agent_id WHERE d.id=$1 AND d.session_id IS NULL AND NOT b.transferred`, agent).Scan(&source, &session)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", nil
	}
	return source, session, err
}

// The destination has a different thread. Keep the messages in their original
// thread and settle them only when the transfer becomes permanent.
func (s *Service) retireTransferredAnswers(ctx context.Context, tx *store.Tx, source string) error {
	var machine, reason string
	if err := tx.QueryRow(ctx, "SELECT machine_id,coalesce(failure_reason,'') FROM agents WHERE id=$1", source).Scan(&machine, &reason); err != nil {
		return err
	}
	// AnswerRequest takes this lock too. The report already holds the
	// destination lock, so avoid waiting in the opposite order.
	if _, err := s.registry.TryLock(ctx, tx, machine); err != nil && !errors.Is(err, machines.ErrNoMachine) {
		return err
	}
	// A released source may still have questions open across a restart.
	if reason == "runner_restarted" || resumesByItself(reason) {
		if err := s.closeRestartQuestions(ctx, tx, source); err != nil {
			return err
		}
	}
	if err := s.retireWaitingMessages(ctx, tx, source, waitingRetirement{answers: true, otherMessages: true}); err != nil {
		return err
	}
	return retireWaitingAnswerNotices(ctx, tx, source)
}

// A failed restore releases its source when the destination releases the folder.
func refreshRestoreSource(ctx context.Context, tx *store.Tx, agent string) error {
	source, _, err := pendingRestore(ctx, tx, agent)
	if err != nil || source == "" {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", source)
}

// sessionClaimed runs after the caller locks the source agent. A separate statement
// sees a destination claim committed while the caller waited for that lock.
func sessionClaimed(ctx context.Context, tx *store.Tx, agent, session string) (bool, error) {
	var claimed bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
        SELECT FROM native_session_heads h JOIN native_session_backups b ON b.id = h.backup_id
        WHERE h.agent_id = $1 AND b.session_id = $2 AND `+sessionrecovery.Claimed+`)`, agent, session).Scan(&claimed)
	return claimed, err
}

// StopDisconnectedSource runs in the recovery transaction under both machine
// locks and the source row lock. Keep the checkout reserved until the original
// runner confirms cleanup. Inventory must never adopt this writer again.
func (s *Service) StopDisconnectedSource(ctx context.Context, tx *store.Tx, agent string) error {
	var machine, start, state string
	var turn int64
	if err := tx.QueryRow(ctx, "SELECT machine_id,start_id,state,last_turn FROM agents WHERE id=$1", agent).Scan(&machine, &start, &state, &turn); err != nil {
		return err
	}
	if state == "stopped" {
		return nil // Retry after a failed destination while cleanup is pending.
	}
	at, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	owner := "session_recovery"
	if err := s.putStopIntent(ctx, tx, machine, agent, start, false, &owner, at); err != nil {
		return err
	}
	note := webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED
	if state == "working" {
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED_DURING_TURN
	}
	return s.finishLeadState(ctx, tx, agent, "stopped", "", false, true, turn, note, "")
}
