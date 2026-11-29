package agents

import (
	"context"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CountHeldLeads is a stub of the test writer.
func (s *Service) CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error) {
	return 0, nil
}

// CreateLead is a stub of the test writer.
func (s *Service) CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error {
	return nil
}

// BindLeadStart is a stub of the test writer.
func (s *Service) BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error {
	return nil
}
