package projects

import (
	"context"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// AgentLifecycle is a test writer stub for the transactional Agents dependency.
type AgentLifecycle interface {
	CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)
	CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error
	BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error
}

// ErrLeadChoiceUnavailable is a test writer stub for the unavailable-choice refusal.
var ErrLeadChoiceUnavailable = store.NewDomainError("The selected agent choice is not available on this machine.")

// SetAgentLifecycle is a test writer stub for composition.
func (s *Service) SetAgentLifecycle(lifecycle AgentLifecycle) {}

// CreateProject is a test writer stub for the keyed project write.
func (s *Service) CreateProject(ctx context.Context, req *connect.Request[webv1.CreateProjectRequest]) (*connect.Response[webv1.CreateProjectResponse], error) {
	return nil, nil
}
