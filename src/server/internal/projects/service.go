package projects

import (
	"cmp"
	"context"
	"time"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

// CommandLink provides command admission and connection presence for Projects.
type CommandLink interface {
	EnqueueCommand(context.Context, *store.Tx, string, *linkv1.Command, time.Duration) (string, error)
	Presence(context.Context, machines.Querier, []string) (map[string]machines.Presence, error)
}

// Limits sets the project service time limits. Zero fields use the production defaults.
type Limits struct {
	ProjectStart time.Duration
	FolderWait   time.Duration
}

// Service handles calls about repositories and their folders.
type Service struct {
	CancelImportMap func(context.Context, *store.Tx, string) error
	// StopPreviews stops the previews of an archived or deleted project.
	StopPreviews    func(context.Context, *store.Tx, string) error
	OnMergeFinished func(context.Context, *store.Tx, string, string) error
	lgtmv1connect.UnimplementedProjectServiceHandler
	store            *store.Store
	sessions         *auth.Sessions
	registry         *machines.Registry
	commands         CommandLink
	checkProjectBase func(context.Context, string, string) error
	agents           AgentLifecycle
	promotionClient  promotionClient
	follower         *store.Follower
	watchShutdown    context.Context
	limits           Limits
	// projectRuleRemovals publishes standing rule removals in a project deletion write.
	projectRuleRemovals func(context.Context, *store.Tx, string) error
	// roles composes the role instructions of each start. Without it a start carries none.
	roles *roles.Library
	// mergeNotices tells the repository agent of each change of a merge. Without it there is none.
	mergeNotices    MergeNotices
	mergeTests      MergeTests
	mergeGitHub     mergeGitHub
	CreationHost    CreationHost
	mergeHead       func(context.Context, string) (string, error)
	importBlocked   func(context.Context, *store.Tx, string) error
	importPublished func(context.Context, *store.Tx, string, string) error
	// importMergeFetched tells the Import lead that its machine has the merge commit.
	importMergeFetched func(context.Context, *store.Tx, string) error
	mergeDeliveryBell  func(context.Context, *store.Tx, string) error
	// signingFailures records the bell entry of a merge that failed on a locked signing key.
	signingFailures func(ctx context.Context, tx *store.Tx, machine string) error
	savedReadUp     func(context.Context, *store.Tx, string) (string, error)
	// stages puts a new project into the first project phase of its workflow, in the write that
	// creates it, and records the phase of its lead's opening turn.
	stages ProjectStages
}

// SetSavedReadUp supplies background for new work projects without changing
// the owner's stored goal or copying an earlier conversation.
func (s *Service) SetSavedReadUp(read func(context.Context, *store.Tx, string) (string, error)) {
	s.savedReadUp = read
}

// NewService creates a Projects service for one server with an optional set of limits.
func NewService(db *store.Store, sessions *auth.Sessions, registry *machines.Registry, commands CommandLink, follower *store.Follower, shutdown context.Context, limits ...Limits) *Service {
	var configured Limits
	if len(limits) != 0 {
		configured = limits[0]
	}
	configured.ProjectStart = cmp.Or(configured.ProjectStart, projectStartTTL)
	configured.FolderWait = cmp.Or(configured.FolderWait, folderWaitLimit)
	s := &Service{
		store: db, sessions: sessions, registry: registry, commands: commands,
		follower: follower, watchShutdown: shutdown, limits: configured,
	}
	s.checkProjectBase = s.inspectProjectBase
	return s
}
