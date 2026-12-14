package signins

import (
	"context"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CheckLocalAccounts is a fresh pass, including previously working accounts.
// The caller holds the local machine lock. A live login or verification owns
// its account until it finishes. Never restore a deliberate sign-out.
func (s *Service) CheckLocalAccounts(ctx context.Context, tx *store.Tx, m machines.Machine) error {
	if !m.HostsServer || !m.RunsAgents || s.commands == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT payload FROM link_commands
 WHERE machine_id=$1 AND action='describe_harness' AND outcome IS NULL AND expires_at>now()`, m.ID)
	if err != nil {
		return err
	}
	pending := map[string]bool{}
	defer rows.Close()
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return err
		}
		var cmd linkv1.Command
		if err := proto.Unmarshal(data, &cmd); err != nil {
			return err
		}
		pending[cmd.GetDescribeHarness().GetSignInId()] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	rows.Close()
	ids, err := collectIDs(ctx, tx, `SELECT s.id FROM sign_ins s
 LEFT JOIN sign_in_machines p ON p.sign_in_id=s.id AND p.machine_id=$1
 WHERE s.enabled AND (s.has_token OR p.has_session)
 AND p.state IS DISTINCT FROM 'signed_out'
 AND NOT EXISTS (SELECT 1 FROM sign_in_attempts a WHERE a.sign_in_id=s.id AND a.ended_at IS NULL AND a.expires_at>now())
 ORDER BY s.harness,s.position,s.id`, m.ID)
	if err != nil {
		return err
	}
	failed := 0
	for _, id := range ids {
		if pending[id] {
			continue
		}
		account, err := readRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		if account.registryID == "" && !hasHarness(m.Harnesses, account.harness) {
			continue
		}
		// A broken adapter or queue entry must not roll back the other checks.
		if err := tx.Savepoint(ctx, func(one *store.Tx) error { return s.queueSignInCheck(ctx, one, m.ID, account) }); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			failed++
		}
	}
	if failed > 0 {
		tx.AfterCommit(func() { s.logger.Warn("local_account_checks_failed", "count", failed) })
	}
	return nil
}
