package signins

import (
	"context"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
)

// lockDescriptionMachines serializes a change of sign-ins with scans and reports. Public writes
// take the machine locks in identifier order, before they lock sign-in records. A link attempt
// already holds its own machine lock and must retry if another machine is busy.
func (s *Service) lockDescriptionMachines(ctx context.Context, tx *store.Tx, onlyMachineID string, wait bool) ([]string, error) {
	if s.refreshDescription == nil {
		return nil, nil
	}
	return lockApprovedMachines(ctx, tx, onlyMachineID, wait)
}

func lockApprovedMachines(ctx context.Context, tx *store.Tx, onlyMachineID string, wait bool) ([]string, error) {
	query := `
SELECT id FROM machines
WHERE approval = 'approved' AND ($1::text = '' OR id = $1)
ORDER BY id FOR NO KEY UPDATE`
	if !wait {
		query += " NOWAIT"
	}
	return collectIDs(ctx, tx, query, onlyMachineID)
}

// refreshDescriptions keeps each installed pair's description on its preferred sign-in.
// The caller has locked the machines.
func (s *Service) refreshDescriptions(ctx context.Context, tx *store.Tx, harness string, machineIDs []string) error {
	if s.refreshDescription == nil {
		return nil
	}
	for _, machineID := range machineIDs {
		choice, found, err := Preferred(ctx, tx, machineID, harness)
		if err != nil {
			return err
		}
		var signInID *string
		if found {
			signInID = &choice.ID
		}
		covered, err := s.refreshDescription(ctx, tx, machineID, harness, signInID)
		if err != nil {
			return err
		}
		if covered {
			if err := usage.RemoveMachineHarnessAccount(ctx, tx, machineID, harness); err != nil {
				return err
			}
		}
	}
	return nil
}
