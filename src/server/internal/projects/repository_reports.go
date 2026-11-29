package projects

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyRepositoryMade is a stub of the test writer.
func (s *Service) ApplyRepositoryMade(ctx context.Context, tx *store.Tx, machineID string, made *linkv1.RepositoryMade) error {
	return nil
}
