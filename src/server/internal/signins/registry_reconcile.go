package signins

import (
	"context"
	"errors"
	"fmt"
	"time"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// recheckRegistry runs under the reporting machine's lock. A failed identity
// probe invalidates the chat profile, but does not prove that OAuth expired.
// Let a live check finish, including its revision-bound profile step, which
// needs the registry verification to remain valid.
func recheckRegistry(ctx context.Context, tx *store.Tx, commands agents.CommandLink, machine, id string, revision int64) (bool, error) {
	r, err := readRecord(ctx, tx, id)
	if errors.Is(err, errNoSignIn) {
		return true, nil
	}
	if err != nil || r.registryID == "" {
		return false, err
	}
	if !r.enabled || revision <= 0 || revision != r.documentRevision {
		return true, nil
	}
	var state string
	err = tx.QueryRow(ctx, `
UPDATE sign_in_machines AS m SET harness_description=NULL, check_failure=0,
    state=CASE WHEN EXISTS (
        SELECT 1 FROM link_commands c WHERE c.id=m.registry_check_id AND c.machine_id=m.machine_id
          AND c.outcome IS NULL AND c.expires_at>now()
    ) THEN 'works' ELSE 'not_checked' END
FROM sign_ins s, machines host
WHERE s.id=$1 AND s.enabled AND s.document_revision=$3 AND m.sign_in_id=s.id
  AND m.machine_id=$2 AND m.session_revision=$3 AND m.state='works'
  AND host.id=m.machine_id AND host.approval='approved' AND host.runs_agents
RETURNING state`, id, machine, revision).Scan(&state)
	if isNoRows(err) {
		return true, nil
	}
	if err != nil {
		return true, err
	}
	if err := recordStanding(ctx, tx, id, store.Saved); err != nil || state == "works" {
		return true, err
	}
	return true, enqueueSignInCheck(ctx, tx, commands, machine, r)
}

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
	var failures error
	for _, machine := range machines {
		var checkErr error
		err := s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			present, err := s.commands.Presence(ctx, tx, []string{machine})
			if err != nil || !present[machine].Held {
				return err
			}
			checkErr, err = s.reconcileRegistryMachine(ctx, tx, machine)
			return err
		})
		if err := errors.Join(err, checkErr); err != nil {
			failures = errors.Join(failures, fmt.Errorf("reconcile registry accounts on machine %s: %w", machine, err))
		}
		if ctx.Err() != nil {
			break
		}
	}
	return failures
}

// Run changes and the periodic sweep share the same pending checks and retry
// deadlines. A verified profile interrupted during setup can retry on the
// next pass. Once the counter reaches its cap, even a restart loop must wait
// for the normal deadline. A live command still owns the pair.
// Account failures are reported separately so they do not roll back the caller's write.
func (s *Service) reconcileRegistryMachine(ctx context.Context, tx *store.Tx, machine string) (checkErr, err error) {
	locked, err := collectIDs(ctx, tx, `SELECT id FROM machines WHERE id=$1 AND approval='approved' AND runs_agents FOR NO KEY UPDATE`, machine)
	if err != nil || len(locked) == 0 {
		return nil, err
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
      OR (m.state='works' AND s.registry_id='claude-acp'
          AND (s.renew_after_ms IS NULL OR (s.renew_after_ms>0 AND s.renew_after_ms<=$3))
          AND NOT EXISTS (SELECT 1 FROM sign_in_renewals lease WHERE lease.sign_in_id=s.id
              AND lease.base_revision=s.document_revision AND lease.expires_ms>$3))
      OR (m.state='works' AND (m.description_revision<>s.document_revision OR m.harness_description IS NULL)
          AND s.harness IN ('claude','codex','cursor','antigravity') AND s.registry_id IN (s.harness,s.harness||'-acp')))
    ORDER BY m.retry_after NULLS FIRST, s.id LIMIT 16`, machine, int32(webv1.RegistryCheckFailure_REGISTRY_CHECK_FAILURE_AUTH_REQUIRED), time.Now().UnixMilli())
	if err != nil {
		return nil, err
	}
	var failures error
	for _, id := range accounts {
		var attemptErr error
		err := tx.Savepoint(ctx, func(account *store.Tx) error {
			r, err := readRecord(ctx, account, id)
			if err != nil {
				return err
			}
			m, _, err := readMachineRow(ctx, account, id, machine)
			if err != nil || m.state == "signed_out" {
				return err
			}
			// Keep the deadline even if queuing fails, including on a machine with no prior row.
			// Retire the previous check so one interruption cannot bypass the new deadline again.
			_, err = account.Exec(ctx, `INSERT INTO sign_in_machines
    (sign_in_id,harness,machine_id,retry_revision,retry_count,retry_after)
VALUES ($1,$2,$3,$4,1,now()+interval '1 minute')
ON CONFLICT (sign_in_id,machine_id) DO UPDATE SET
    registry_check_id=NULL,
    retry_revision=EXCLUDED.retry_revision,
    retry_after=now()+CASE WHEN sign_in_machines.retry_revision<>EXCLUDED.retry_revision OR sign_in_machines.retry_count=0 THEN interval '1 minute'
        WHEN sign_in_machines.retry_count=1 THEN interval '5 minutes' ELSE interval '30 minutes' END,
    retry_count=CASE WHEN sign_in_machines.retry_revision<>EXCLUDED.retry_revision THEN 1 ELSE least(sign_in_machines.retry_count+1,3) END`,
				r.id, r.harness, machine, r.documentRevision)
			if err != nil {
				return err
			}
			attemptErr = account.Savepoint(ctx, func(check *store.Tx) error {
				// A due renewal needs a credential check even if the machine already
				// has a complete model description for this revision.
				due := r.registryID == "claude-acp" && (r.renewAfter == nil || (*r.renewAfter > 0 && *r.renewAfter <= time.Now().UnixMilli()))
				if !due && s.prepareProfile != nil && m.state == "works" && m.sessionRevision == r.documentRevision {
					return s.prepareProfile(ctx, check, machine, r.harness, r.registryID, id, uint64(r.documentRevision))
				}
				return s.queueSignInCheck(ctx, check, machine, r)
			})
			return nil
		})
		if err := errors.Join(err, attemptErr); err != nil {
			failures = errors.Join(failures, fmt.Errorf("reconcile registry account %s: %w", id, err))
		}
	}
	return failures, nil
}
