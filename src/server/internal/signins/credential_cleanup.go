package signins

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Cleanup remains in the outbox across ordinary periods offline and across upgrades.
const credentialDeletionLifetime = 100 * 365 * 24 * time.Hour

func (s *Service) lockMachinesForSecretChange(ctx context.Context, tx *store.Tx, kind string) ([]string, error) {
	if kind == platformKind {
		return lockApprovedMachines(ctx, tx, "", true)
	}
	return s.lockDescriptionMachines(ctx, tx, "", true)
}

func (s *Service) queueCredentialDeletion(ctx context.Context, tx *store.Tx, signIn record, machines []string) error {
	command := &linkv1.Command{Action: &linkv1.Command_DeleteSignInCredentials{
		DeleteSignInCredentials: &linkv1.DeleteSignInCredentials{
			Harness: signIn.harness, SignInId: signIn.id, ThroughRevision: uint64(signIn.revision),
		},
	}}
	for _, machine := range machines {
		if _, err := s.commands.EnqueueCommand(ctx, tx, machine, command, credentialDeletionLifetime); err != nil {
			return err
		}
	}
	return nil
}
