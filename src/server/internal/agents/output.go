package agents

import (
	"context"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// ApplyThreadOutput is a stub of the test writer for Agents item 3.
func (s *Service) ApplyThreadOutput(_ context.Context, _ *store.Tx, _ string, _ *linkv1.ThreadOutput) error {
	return nil
}
