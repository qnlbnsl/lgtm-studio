package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyHarnessesFound is a stub of the test writer.
func (s *Service) ApplyHarnessesFound(context.Context, *store.Tx, string, *linkv1.HarnessesFound) error {
	return nil
}

// ApplyHarnessDescribed is a stub of the test writer.
func (s *Service) ApplyHarnessDescribed(context.Context, *store.Tx, string, *linkv1.HarnessDescribed) error {
	return nil
}
