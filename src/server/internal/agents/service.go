package agents

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CommandLink is a stub of the test writer for the command dependency.
type CommandLink interface {
	EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)
	Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)
}

// ProjectLifecycle is a stub of the test writer for the Projects dependency.
type ProjectLifecycle interface {
	RecordLeadBranch(context.Context, *store.Tx, string, *string) error
	ReleaseLeadFolder(context.Context, *store.Tx, string, *string) error
}

// Service is a stub of the test writer.
type Service struct{}

// NewService is a stub of the test writer.
func NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, projects ProjectLifecycle, follower *store.Follower, shutdown context.Context) *Service {
	return &Service{}
}
