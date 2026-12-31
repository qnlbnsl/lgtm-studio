package machines

import (
	"context"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Service handles the Machines page's calls.
type Service struct {
	lgtmv1connect.UnimplementedRunnerServiceHandler
	store           *store.Store
	sessions        *auth.Sessions
	registry        *Registry
	tokens          *Tokens
	follower        *store.Follower
	link            Link
	commands        CommandQueue
	watchShutdown   context.Context
	access          *RunnerAccess
	installerDigest string
	stopPreviews    func(context.Context, *store.Tx, string) error
	localAccounts   func(context.Context, *store.Tx, Machine) error
}

// NewService creates a Machines service for one server.
func NewService(s *store.Store, sessions *auth.Sessions, r *Registry, t *Tokens) *Service {
	return &Service{store: s, sessions: sessions, registry: r, tokens: t}
}

// WithPreviewStop retires live previews in the same write as role withdrawal.
func (s *Service) WithPreviewStop(stop func(context.Context, *store.Tx, string) error) *Service {
	service := *s
	service.stopPreviews = stop
	return &service
}

// WithFollower returns a service that uses the caller's shared feed follower.
// The server program always passes one. A service without it starts a follower for each watch,
// which suits tests only.
func (s *Service) WithFollower(follower *store.Follower) *Service {
	service := *s
	service.follower = follower
	return &service
}

// WithWatchShutdown returns a service that ends its watches when shutdown is canceled.
func (s *Service) WithWatchShutdown(shutdown context.Context) *Service {
	service := *s
	service.watchShutdown = shutdown
	return &service
}

// WithLink returns a service that uses the link for projection and removal.
func (s *Service) WithLink(link Link) *Service {
	service := *s
	service.link = link
	return &service
}

// WithCommands returns a service that queues commands in owner writes.
func (s *Service) WithCommands(queue CommandQueue) *Service {
	service := *s
	service.commands = queue
	return &service
}

func (s *Service) loadPresence(ctx context.Context, q Querier, ids []string) (map[string]Presence, error) {
	if s.link == nil || len(ids) == 0 {
		return nil, nil
	}
	return s.link.Presence(ctx, q, ids)
}

func (s *Service) projectOne(ctx context.Context, q Querier, machine Machine) (*lgtmv1.Runner, error) {
	rows, err := s.loadPresence(ctx, q, []string{machine.ID})
	if err != nil {
		return nil, err
	}
	presence := rows[machine.ID]
	return withRoles(machine, ProjectWithPresence(machine, &presence)), nil
}
