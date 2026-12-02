package agents

import (
	"cmp"
	"context"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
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

// Limits sets command lifetimes and the sweep interval. Zero fields use the production defaults.
type Limits struct {
	Turn  time.Duration
	Stop  time.Duration
	Sweep time.Duration
	// Stall is how long a working worker may store no output in a turn before its lead hears of it.
	Stall time.Duration
}

// Service owns lead, thread, and harness choice records.
type Service struct {
	// Calls of the contract that no part answers yet answer unimplemented, until their items of sprints 6 and 7 land.
	lgtmv1connect.UnimplementedAgentServiceHandler
	store         *store.Store
	sessions      *auth.Sessions
	registry      *machines.Registry
	commands      CommandLink
	projects      ProjectLifecycle
	follower      *store.Follower
	watchShutdown context.Context
	limits        Limits
	// workerChanges hears every change of a worker, for the lead's notices.
	workerChanges WorkerChangeFunc
	// roles composes the role instructions of each start. Without it a start carries none.
	roles *roles.Library
	// accountUsage reads an account's usage for a worker's start. Without it nothing is excluded.
	accountUsage AccountUsageFunc
	// turnOpened hears each turn that becomes an agent's active turn. Without it nothing hears.
	turnOpened TurnOpenedFunc
	// requests holds the hooks of the Requests part. Without them no request closes here, no
	// worker waits, and a worker's default level is automatic review.
	requests RequestHooks
}

// NewService creates the Agents service for one server with an optional set of limits.
func NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, projects ProjectLifecycle, follower *store.Follower, shutdown context.Context, limits ...Limits) *Service {
	var configured Limits
	if len(limits) != 0 {
		configured = limits[0]
	}
	configured.Turn = cmp.Or(configured.Turn, turnCommandTTL)
	configured.Stop = cmp.Or(configured.Stop, stopCommandTTL)
	configured.Sweep = cmp.Or(configured.Sweep, agentSweepInterval)
	configured.Stall = cmp.Or(configured.Stall, workerStallAfter)
	return &Service{
		store: db, sessions: sessions, registry: registry, commands: commands,
		projects: projects, follower: follower, watchShutdown: shutdown, limits: configured,
	}
}
