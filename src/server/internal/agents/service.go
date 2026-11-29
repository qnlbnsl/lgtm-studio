package agents

import (
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// CommandLink provides command admission and machine presence for Agents.
type CommandLink interface {
	EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)
	Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)
}

// ProjectLifecycle applies the Projects side of a lead's start and release.
type ProjectLifecycle interface {
	RecordLeadBranch(context.Context, *store.Tx, string, *string) error
	ReleaseLeadFolder(context.Context, *store.Tx, string, *string) error
}

// Service owns lead, thread, and harness choice records.
type Service struct {
	store         *store.Store
	sessions      *auth.Sessions
	registry      *machines.Registry
	commands      CommandLink
	projects      ProjectLifecycle
	follower      *store.Follower
	watchShutdown context.Context
}

// NewService creates the Agents service for one server.
func NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, projects ProjectLifecycle, follower *store.Follower, shutdown context.Context) *Service {
	return &Service{
		store: db, sessions: sessions, registry: registry, commands: commands,
		projects: projects, follower: follower, watchShutdown: shutdown,
	}
}
