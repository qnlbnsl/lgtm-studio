package signins

import (
	"context"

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
		machines, err = collectIDs(ctx, tx, "SELECT id FROM machines WHERE approval='approved' ORDER BY id")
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
			locked, err := lockApprovedMachines(ctx, tx, machine, true)
			if err != nil || len(locked) == 0 {
				return err
			}
			accounts, err := collectIDs(ctx, tx, `SELECT s.id FROM sign_ins s
    LEFT JOIN sign_in_machines m ON m.sign_in_id=s.id AND m.machine_id=$1
    LEFT JOIN link_commands c ON c.id=m.registry_check_id AND c.machine_id=$1 AND c.outcome IS NULL AND c.expires_at>now()
    WHERE s.enabled AND s.sync_session AND s.registry_id<>'' AND s.document_revision>0 AND c.id IS NULL
    AND (m.session_revision IS DISTINCT FROM s.document_revision OR m.state='not_checked'
      OR (m.state='works' AND m.description_revision<>s.document_revision AND s.harness IN ('claude','codex','cursor','antigravity')))
    ORDER BY s.id LIMIT 16`, machine)
			if err != nil {
				return err
			}
			for _, id := range accounts {
				r, err := readRecord(ctx, tx, id)
				if err != nil {
					return err
				}
				if err = s.queueSignInCheck(ctx, tx, machine, r); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}
