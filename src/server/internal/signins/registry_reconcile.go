package signins

import (
	"context"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Recover delivery after a credential renewal or a missed connection notification.
// A pending check owns the pair until it settles or expires.
func (s *Service) reconcileRegistryAccounts(ctx context.Context) error {
	if s.commands == nil {
		return nil
	}
	var machines []string
	if err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		var err error
		machines, err = collectIDs(ctx, tx, agentMachineIDs)
		return err
	}); err != nil {
		return err
	}
	for _, machine := range machines {
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			present, err := s.commands.Presence(ctx, tx, []string{machine})
			if err != nil || !present[machine].Held {
				return err
			}
			return s.reconcileRegistryMachine(ctx, tx, machine)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Run changes and the periodic sweep share the same pending checks and retry
// deadlines. A verified profile interrupted during setup can retry on the
// next pass. Once the counter reaches its cap, even a restart loop must wait
// for the normal deadline. A live command still owns the pair.
func (s *Service) reconcileRegistryMachine(ctx context.Context, tx *store.Tx, machine string) error {
	locked, err := collectIDs(ctx, tx, `SELECT id FROM machines WHERE id=$1 AND approval='approved' AND runs_agents FOR NO KEY UPDATE`, machine)
	if err != nil || len(locked) == 0 {
		return err
	}
	accounts, err := collectIDs(ctx, tx, `SELECT s.id FROM sign_ins s
    LEFT JOIN sign_in_machines m ON m.sign_in_id=s.id AND m.machine_id=$1
    LEFT JOIN link_commands c ON c.id=m.registry_check_id AND c.machine_id=$1
    WHERE s.enabled AND s.sync_session AND s.registry_id<>'' AND s.document_revision>0
    AND (c.id IS NULL OR c.outcome IS NOT NULL OR c.expires_at<=now())
    AND m.state IS DISTINCT FROM 'signed_out'
    AND (m.retry_revision IS DISTINCT FROM s.document_revision OR m.retry_after IS NULL OR m.retry_after<=now()
      OR (c.outcome='interrupted' AND m.retry_count<3 AND m.state='works' AND m.session_revision=s.document_revision))
    AND (m.session_revision IS DISTINCT FROM s.document_revision OR m.state='not_checked'
      OR (m.state='refused' AND m.check_failure<>$2)
      OR (m.state='works' AND (m.description_revision<>s.document_revision OR m.harness_description IS NULL)
          AND s.harness IN ('claude','codex','cursor','antigravity') AND s.registry_id IN (s.harness,s.harness||'-acp')))
    ORDER BY m.retry_after NULLS FIRST, s.id LIMIT 16`, machine, int32(webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED))
	if err != nil {
		return err
	}
	for _, id := range accounts {
		r, err := readRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		m, _, err := readMachineRow(ctx, tx, id, machine)
		if err != nil {
			return err
		}
		if s.prepareProfile != nil && m.state == "works" && m.sessionRevision == r.documentRevision {
			err = s.prepareProfile(ctx, tx, machine, r.harness, r.registryID, id, uint64(r.documentRevision))
		} else {
			err = s.queueSignInCheck(ctx, tx, machine, r)
		}
		if err != nil {
			return err
		}
		// Keep failures local to this account and client. A new revision is eligible immediately.
		_, err = tx.Exec(ctx, `UPDATE sign_in_machines SET retry_revision=$3,
                  retry_after=now()+CASE WHEN retry_revision<>$3 OR retry_count=0 THEN interval '1 minute'
                    WHEN retry_count=1 THEN interval '5 minutes' ELSE interval '30 minutes' END,
                  retry_count=CASE WHEN retry_revision<>$3 THEN 1 ELSE least(retry_count+1,3) END
                  WHERE sign_in_id=$1 AND machine_id=$2`, id, machine, r.documentRevision)
		if err != nil {
			return err
		}
	}
	return nil
}
