// Package app starts the server: it checks every prerequisite before it listens, then serves until it is closed.
package app

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/addons"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agentfiles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/connections"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/diagnostics"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/display"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/harnesssettings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/labels"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerinstall"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/mockups"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/notify"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/reviews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/signins"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testruns"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/usage"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/vault"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/voice"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The fixed sentences of startup. None of them carries a setting's value.
const (
	linePassword        = "LGTM_WEB_PASSWORD is missing or invalid."
	lineDatabaseConfig  = "The PostgreSQL settings are invalid."
	linePrivateStack    = "The LGTM_ALLOW_PRIVATE_STACK setting is invalid."
	lineDatabaseOpen    = "The database connection failed, check the PostgreSQL connection settings."
	lineInstanceBusy    = "Another server is already using this database."
	lineCanceled        = "Server startup was canceled."
	lineDeadline        = "The startup deadline expired."
	lineInstanceAcquire = "The server could not acquire its PostgreSQL instance lock."
	lineInstanceLost    = "The server lost its PostgreSQL instance lock."
	lineMigrate         = "The server could not migrate its PostgreSQL database."
	lineReconcile       = "Session reconciliation did not complete."
	lineUnconfirmed     = "Session revocation was not confirmed."
	lineCommitted       = "Session revocation committed."
	lineListenAddr      = "The LGTM_LISTEN_ADDR setting is invalid."
	linePublicURL       = "The LGTM_PUBLIC_URL setting is invalid."
	lineOrigins         = "The LGTM_ALLOWED_ORIGINS setting is invalid."
	lineLinkCleanup     = "The server could not clear stale link connections."
	lineFeed            = "The server could not follow its PostgreSQL change feed."
	lineListen          = "The server could not listen on LGTM_LISTEN_ADDR."
)

// Production durations of the startup phases and of one probe of the instance lock.
const (
	admissionBudget     = 10 * time.Second
	migrationBudget     = 5 * time.Minute
	prerequisitesBudget = 2 * time.Minute
	// A busy machine can take many seconds to answer one probe. The Store stops every write after five
	// seconds without an answer, so a longer wait never lets two servers write.
	probeBudget = time.Minute
)

const (
	probeInterval      = time.Second
	headerTimeout      = 5 * time.Second
	idleTimeout        = 60 * time.Second
	drainTimeout       = 5 * time.Second
	unlockTimeout      = 5 * time.Second
	readyMessage       = "link_signing_key_loaded"
	storeReportMessage = "store_report"
)

// errLockLost is the cause of the lifetime context when a probe of the instance lock fails.
var errLockLost = errors.New(lineInstanceLost)

// errClosed is the cause of the lifetime context when the owner of the server closes it.
var errClosed = errors.New("The server was closed.")

// StartupError holds the applicable diagnostic sentences of a refused startup, in order.
// Its text is the sentences joined by line feeds.
type StartupError struct {
	lines []string
}

func (e *StartupError) Error() string { return strings.Join(e.lines, "\n") }

// Lines returns a copy of the diagnostic sentences.
func (e *StartupError) Lines() []string { return append([]string(nil), e.lines...) }

// Server is a running application. It holds the instance lock until it stops.
type Server struct {
	addr      net.Addr
	publicKey ed25519.PublicKey
	cancel    context.CancelCauseFunc
	done      chan struct{}
	err       error
	// closeErr is the failure of the release, which Close returns.
	closeErr error
}

type phaseBudgets struct {
	admission, migration, prerequisites, probe time.Duration
}

// LinkSeams lets tests observe handshake, event and command phases.
type LinkSeams struct {
	// QueuePasses lets tests request a pass from the queue worker and await its result.
	QueuePasses <-chan chan error
	// LocalKeys lets a test use disposable keys without opening a real user's key store.
	LocalKeys                  vault.UserKeys
	AfterProof, AfterAdmission func(context.Context, string)
	BeforeEventAck             func(context.Context, string, uint64)
	BeforeEventCommit          func(context.Context, string, uint64) error
	BeforeCommandSend          func(context.Context, string, string) error
	// Limits overrides the project and agent service time limits.
	Limits Limits
	// Listen, when set, opens the listener in place of net.Listen, at the same step of the start.
	Listen func(network, address string) (net.Listener, error)
	// GitHubAPI, when set, is the base address of a stand-in of GitHub's API for the Connections
	// service. Empty means GitHub.
	GitHubAPI string
	// GitHubWeb substitutes GitHub's browser and OAuth address in tests.
	GitHubWeb string
	// GitHubNow controls App credential and state expiry in tests.
	GitHubNow func() time.Time
	// NotifySMTPRoots supplies the test relay's certificate roots.
	NotifySMTPRoots *x509.CertPool
}

// Limits holds the time limits that a test may shorten. A zero field means the production value.
type Limits struct {
	// ArchitectureProbeTTL controls how long a checkout comparison stays fresh.
	ArchitectureProbeTTL time.Duration
	// ProjectStart is the lifetime of the start command of a new project's lead (production five minutes).
	ProjectStart time.Duration
	// FolderWait bounds how long a folder procedure waits for the machine's answer (production 25 seconds).
	FolderWait time.Duration
	// AgentTurn is the lifetime of an agent prompt or cancellation command (production two minutes).
	AgentTurn time.Duration
	// AgentStop is the lifetime of a stop command that the sweep sends (production two minutes).
	AgentStop time.Duration
	// AgentSweep is the interval of the agent sweep (production thirty seconds).
	AgentSweep time.Duration
	// WorkerStall is how long a working worker may store no output in a turn before its lead hears
	// of it (production ten minutes).
	WorkerStall time.Duration
	// WorkerWaitFirst delays permission handoffs.
	WorkerWaitFirst time.Duration
	// TerminalDialog is how long the terminal of an interactive agent must wait at a dialog without
	// a break before the dialog counts as a wait (production three seconds). Issue 1931.
	TerminalDialog time.Duration
	// AgentIdle is how long a lead or a worker is quiet before it gives its process back (production
	// fifteen minutes).
	AgentIdle time.Duration
	// MachineCallReply is how long a machine call waits for its reply (production 20 seconds), and
	// MachineCallIdle how long a call that carries bytes waits for its next message (production 60
	// seconds). Stage 2, part 9.
	MachineCallReply, MachineCallIdle time.Duration
	// AttachmentUnsent is how long an unsent attachment is kept (production 24 hours), and
	// AttachmentSweep the interval of its sweep (production ten minutes). Stage 2, part 8.
	AttachmentUnsent, AttachmentSweep time.Duration
	// TerminalIdle is how long a terminal without a page lives (production five minutes). Stage 2,
	// part 9, sprint C.
	TerminalIdle time.Duration
	// NotifyPoll is the longest pause between two looks for due notifications (production two
	// seconds), and NotifyRetry the pause before the automatic retry of a failed delivery
	// (production one minute). Stage 2, part 9, sprint E.
	NotifyPoll, NotifyRetry time.Duration
	// NotifyReminderFirst is the time from the opening of the oldest open request to the owner's
	// first reminder (production 15 minutes), and NotifyReminderRepeat the time between two
	// reminders while a request stays open (production 60 minutes). Issue 1904.
	NotifyReminderFirst, NotifyReminderRepeat time.Duration
}

// Start checks the prerequisites in order and returns a listening server, or a *StartupError.
// The server stops when ctx ends, when it loses its instance lock or when Close is called.
func Start(ctx context.Context, cfg config.Config, log *slog.Logger) (*Server, error) {
	return StartWithLinkSeams(ctx, cfg, log, LinkSeams{})
}

// StartWithLinkSeams starts the server with optional link callbacks and service limits.
func StartWithLinkSeams(ctx context.Context, cfg config.Config, log *slog.Logger, seams LinkSeams) (*Server, error) {
	return startWithLinkSeams(ctx, cfg, log, phaseBudgets{
		admission: admissionBudget, migration: migrationBudget,
		prerequisites: prerequisitesBudget, probe: probeBudget,
	}, seams)
}

// migrations lists the parts of the database in the order that a start applies them.
func migrations() []store.Migrations {
	return []store.Migrations{auth.Migrations(), vault.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), agents.Migrations(), roles.Migrations(), teams.Migrations(), connections.Migrations(), usage.Migrations(), board.Migrations(), workflow.Migrations(), requests.Migrations(), signins.Migrations(), testruns.Migrations(), attachments.Migrations(), settings.Migrations(), terminals.Migrations(), notify.Migrations(), previews.Migrations(), actions.Migrations(), agentfiles.Migrations(), harnesssettings.Migrations(), mockups.Migrations(), labels.Migrations(), checkouts.Migrations(), modelpolicy.Migrations(), chats.Migrations(), addons.Migrations(), architecture.Migrations()}
}

// startup carries the state of one start, so a failure can release what was taken in reverse order.
type startup struct {
	ctx      context.Context
	life     context.Context
	cancel   context.CancelCauseFunc
	budgets  phaseBudgets
	usable   bool
	store    *store.Store
	lock     *store.InstanceLock
	monitor  sync.WaitGroup
	follower *store.Follower
	workers  sync.WaitGroup
	requests sync.RWMutex
	stopping bool
	log      *slog.Logger
	vault    vault.Backend
	local    bool
	// restarter ends the process with status 75 after the owner's restart. Stage 2, part 9,
	// sprint B.
	restarter *settings.Restarter
}

// errRestart is the cause of the lifetime context when the owner restarts the server.
var errRestart = errors.New("The owner restarted the server.")

func start(ctx context.Context, cfg config.Config, log *slog.Logger, budgets phaseBudgets) (*Server, error) {
	return startWithLinkSeams(ctx, cfg, log, budgets, LinkSeams{})
}

func startWithLinkSeams(ctx context.Context, cfg config.Config, log *slog.Logger, budgets phaseBudgets, seams LinkSeams) (*Server, error) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	password, passwordErr := auth.NewPassword(cfg.Password)
	life, cancel := context.WithCancelCause(ctx)
	st := &startup{ctx: ctx, life: life, cancel: cancel, budgets: budgets, usable: passwordErr == nil, log: log}

	server, lines := st.run(cfg, password, log, seams)
	if lines != nil {
		st.release()
		return nil, &StartupError{lines: lines}
	}
	return server, nil
}

// run performs the phases. It returns the diagnostic sentences of a refused start.
func (st *startup) run(cfg config.Config, password auth.Password, log *slog.Logger, seams LinkSeams) (*Server, []string) {
	// The database phase ends before session reconciliation, so each of its failures reports both.
	if cfg.PrivateStackInvalid {
		return nil, st.unreconciled(linePrivateStack)
	}
	if err := cfg.ValidateProfile(); err != nil {
		return nil, st.unreconciled(err.Error())
	}
	st.local = cfg.Profile == config.Local
	var s *store.Store
	var err error
	if st.local {
		// Reject an invalid desktop launch before creating the workspace.
		if !validListenAddr(cfg.ListenAddr, false) {
			return nil, st.unreconciled(lineListenAddr)
		}
		if _, err := auth.NewOriginPolicy(cfg.PublicURL, cfg.AllowedOrigins); err != nil {
			return nil, st.unreconciled(err.Error())
		}
		s, err = openLocalStore(st.ctx, cfg.DataFolder, true)
		if err != nil {
			return nil, st.unreconciled(st.interrupted(nil, err.Error()))
		}
	} else {
		if cfg.Postgres == nil {
			return nil, st.unreconciled(lineDatabaseConfig)
		}
		s, err = store.Open(st.ctx, cfg.Postgres, store.ConnectionPolicy{AllowPrivateStackPostgres: cfg.AllowPrivateStack})
		if errors.Is(err, store.ErrPoolSize) {
			return nil, st.unreconciled(err.Error())
		}
		if err != nil {
			return nil, st.unreconciled(st.interrupted(nil, lineDatabaseOpen))
		}
	}
	st.store = s

	lock, err := s.AcquireServerInstance(st.life, st.budgets.admission)
	switch {
	case errors.Is(err, store.ErrServerInstanceBusy):
		return nil, st.unreconciled(lineInstanceBusy)
	case err != nil:
		return nil, st.unreconciled(st.interrupted(nil, lineInstanceAcquire))
	}
	st.lock = lock
	if err := st.probe(); err != nil {
		return nil, st.unreconciled(st.interrupted(nil, lineInstanceAcquire))
	}
	st.monitor.Add(1)
	go st.watchLock()

	migration, cancelMigration := context.WithTimeout(st.life, st.budgets.migration)
	err = projects.CheckImportUpgrade(migration, s)
	if errors.Is(err, projects.ErrImportsDraining) {
		cancelMigration()
		return nil, st.unreconciled("On the previous release, finish or remove unfinished imports and let active saves and merges finish. Then restart the upgrade. No migration ran.")
	}
	if err == nil {
		err = s.Migrate(migration, migrations()...)
	}
	if err == nil {
		// Older personal connections have no saved mode. Set it before the first settings watch.
		err = s.Write(migration, func(ctx context.Context, tx *store.Tx) error {
			if err := settings.ScopeExistingReports(ctx, tx); err != nil {
				return err
			}
			if err := settings.LockGitHubMode(ctx, tx); err != nil {
				return err
			}
			return settings.ReconcileGitHubMode(ctx, tx)
		})
	}
	cancelMigration()
	if err != nil {
		failure := lineMigrate
		if st.local {
			failure = "The server could not migrate its SQLite database."
		}
		line := st.interrupted(migration, failure)
		// The failed file's name comes from the embedded manifest, so it can be shown.
		var failed *store.MigrationError
		if line == failure && errors.As(err, &failed) {
			return nil, st.unreconciled(line, failed.Error())
		}
		return nil, st.unreconciled(line)
	}

	// The prerequisite deadline starts after the migration, which has a budget of its own.
	prerequisites, cancelPrerequisites := context.WithTimeout(st.life, st.budgets.prerequisites)
	defer cancelPrerequisites()
	var configured *auth.Password
	if st.usable {
		configured = &password
	}
	if err := auth.Reconcile(prerequisites, s, configured); err != nil {
		if interrupted := st.interrupted(prerequisites, ""); interrupted != "" {
			return nil, st.unreconciled(interrupted)
		}
		return nil, st.unreconciled()
	}
	if !st.usable {
		return nil, []string{lineCommitted, linePassword}
	}

	// The other settings are checked only now, so a password change revokes sessions even if they are wrong.
	var lines []string
	if !validListenAddr(cfg.ListenAddr, cfg.AllowPrivateStack) {
		lines = append(lines, lineListenAddr)
	}
	origins, err := auth.NewOriginPolicy(cfg.PublicURL, nil)
	if err != nil {
		lines = append(lines, linePublicURL)
	} else if origins, err = auth.NewOriginPolicy(cfg.PublicURL, cfg.AllowedOrigins); err != nil {
		lines = append(lines, lineOrigins)
	}
	var identity vault.LinkIdentity
	source := "openbao"
	if st.local {
		source = "local"
		local, id, loadErr := localIdentity(prerequisites, s, cfg.DataFolder, seams.LocalKeys, true)
		if loadErr != nil {
			return nil, []string{st.interrupted(prerequisites, localVaultLine(loadErr))}
		}
		st.vault, identity = local, id
	} else {
		bao, openErr := vault.Open(cfg.OpenBaoAddr, cfg.OpenBaoCredentialFile, cfg.AllowPrivateStack)
		if openErr != nil {
			lines = append(lines, vaultLine(openErr))
		} else {
			st.vault = bao
		}
		if lines != nil {
			return nil, lines
		}
		identity, err = vault.LoadLinkIdentity(prerequisites, s, bao, true)
		if err != nil {
			return nil, []string{st.interrupted(prerequisites, vaultLine(err))}
		}
	}
	// NewStreamingService retains its own copy. Discard this one on every exit.
	defer clear(identity.SigningKey)
	client := st.vault

	registry := machines.NewRegistry()
	hub := link.NewHub()
	state := link.NewState(s, registry, hub)
	state.SetActiveWorkers(agents.ActiveWorkers)
	machineCalls := machinecalls.NewHub(machinecalls.Limits{Reply: seams.Limits.MachineCallReply, Idle: seams.Limits.MachineCallIdle})
	state.SetGitRemoteReady(machineCalls.SupportsGitRemote)
	if err := state.ClearConnections(prerequisites); err != nil {
		log.Error(lineLinkCleanup)
		return nil, []string{lineLinkCleanup}
	}

	sessions := auth.NewSessions(s, password)
	capture := diagnostics.New(st.life, sessions, api.SessionVerifier)
	log = slog.New(slog.NewMultiHandler(log.Handler(), capture.Handler()))
	report := func(err error) {
		if err != nil {
			log.Warn(storeReportMessage, "error", err.Error())
		}
	}
	// The follower must stay open until in-flight requests have drained.
	follower, err := store.StartFollowerWithLifetime(prerequisites, context.WithoutCancel(st.life), s, report)
	if err != nil {
		log.Error(storeReportMessage, "error", err.Error())
		lines := []string{st.interrupted(nil, lineFeed)}
		// An expired deadline alone would not say what the start waited for.
		if line := st.interrupted(prerequisites, lineFeed); line != lines[0] {
			lines = append(lines, line)
		}
		return nil, lines
	}
	st.follower = follower
	// Projects uses Link for commands, start readiness and the repository root.
	// Agents uses Projects for the folder side of a lead, and Projects writes leads through Agents.
	projectService := projects.NewService(s, sessions, registry, state, follower, st.life, projects.Limits{
		ProjectStart: seams.Limits.ProjectStart,
		FolderWait:   seams.Limits.FolderWait,
	})
	agentService := agents.NewService(s, sessions, registry, state, projectService, follower, st.life, agents.Limits{
		Turn:      seams.Limits.AgentTurn,
		Stop:      seams.Limits.AgentStop,
		Sweep:     seams.Limits.AgentSweep,
		Stall:     seams.Limits.WorkerStall,
		WaitFirst: seams.Limits.WorkerWaitFirst,
		Dialog:    seams.Limits.TerminalDialog,
		Idle:      seams.Limits.AgentIdle,
	})
	modelPolicy := modelpolicy.New(modelpolicy.Options{Store: s, Sessions: sessions, Follower: follower, Shutdown: st.life, Online: hub.Online, RequireRunnerPolicy: true, ReadUsage: modelPolicyUsage})
	if err := modelPolicy.LoadTeamModels(st.life); err != nil {
		return nil, st.unreconciled("Studio could not load the approved team models.")
	}
	agentService.SetModelPolicy(modelPolicy)
	agentService.RecordSessionReport = settings.RecordAgentOutcome
	closings := &settings.Closings{}
	agentService.Closings = closings
	state.SetCommandPolicy(func(ctx context.Context, tx *store.Tx, machineID string, command *linkv1.Command) (bool, error) {
		if allowed, err := agentService.CheckCommandModel(ctx, tx, machineID, command); err != nil || !allowed {
			return false, err
		}
		if command.GetRunAction() != nil {
			return actions.CheckCommandWorkflow(ctx, tx, machineID, command.GetRunAction())
		}
		return testruns.CheckCommandJob(ctx, tx, machineID, command)
	})
	projectService.SetAgentLifecycle(agentService)
	// A worker change records history. Only actionable transitions post to a lead.
	// The Board part hears of each change too, so a task shows whether its holder ended.
	notices := teams.NewNotices(agentService)

	agentService.RegisterWorkerChanges(func(ctx context.Context, tx *store.Tx, change agents.WorkerChange) error {
		if err := notices.WorkerChanged(ctx, tx, change); err != nil {
			return err
		}
		return board.WorkerChanged(ctx, tx, change.WorkerID, change.Kind == agents.WorkerEnded)
	})
	agentService.Continued = mockups.ContinueUILists
	agentService.DrawingsPending = mockups.UIListPending
	// The stall watch follows the service's settings, tells leads through the notices, and returns
	// a replaced worker's task to the queue. Stage 2, part 9, sprint D.
	agentService.SetStallHooks(agents.StallHooks{
		PendingRuns: []agents.RunPending{testruns.RunPending, actions.RunPending},
		Watch: func(ctx context.Context, q machines.Querier) (*lgtmv1.StallWatch, error) {
			current, err := settings.Read(ctx, q)
			if err != nil {
				return nil, err
			}
			return current.GetStall(), nil
		},
		Notice:  notices.StallWatched,
		Requeue: teams.RequeueHeldTask,
	})
	// The repository agent hears of each change of a merge of its repository's projects.
	projectService.SetMergeNotices(notices)
	projectService.SetSigningFailures(notify.RecordSigningFailure)
	// Every start of a lead or a worker carries the hash of its composed role instructions.
	library := &roles.Library{}
	// Every start carries the owner's text of its role, the guardrail text of its project and the
	// agent files of its harness. Stage 2, part 10.
	library.UseStartSetup(agentfiles.Starts{Record: link.RecordStartFiles, ContextScopes: modelPolicy.ContextScopes})
	agentService.LoadContextTarget = agentfiles.ReadContextTarget
	projectService.SetRoles(library)
	agentService.SetRoles(library)

	// The owners register in Agents-then-Projects order and are sealed before Link workers or traffic.
	agentSeams := agentAppSeamsFrom(st.ctx)
	if agentSeams.beforeAgentHooks != nil {
		if err := agentSeams.beforeAgentHooks(state); err != nil {
			return nil, []string{err.Error()}
		}
	}
	if err := registerAgentHooks(state, agentService, agentHookEditFrom(st.ctx)); err != nil {
		return nil, []string{err.Error()}
	}
	// The cleared connections left no machine connected: no dialog counts until its machine's next
	// inventory confirms it (issue 1931, review round 2, finding 2).
	if err := agentService.ForgetUnconnectedDialogs(prerequisites); err != nil {
		log.Error(lineLinkCleanup)
		return nil, []string{lineLinkCleanup}
	}
	if err := registerProjectHooks(state, projectService); err != nil {
		return nil, []string{err.Error()}
	}
	// The Teams part answers the two calls beside the stream: the tools and the role instructions.
	// The Board part is installed in it below, before the server serves.
	tools := teams.New(agentService)
	// The repository agent's tools of projects and of the plan reach the Projects part.
	tools.SetRepositories(teams.NewRepositories(projectService, agentService))
	chatService := chats.New(s, agentService, projectService)
	projectService.SetSavedReadUp(chats.SavedReadUp)
	tools.SetRepositoryChats(chatService)
	tools.SubmitReport = settings.SubmitAgentReport
	tools.ReportRefused = closings.Refused
	tools.CloseImportReport = settings.CloseImportReport
	tools.AwaitPlace, tools.GotPlace = agentService.AwaitPlace, closings.GotPlace
	tools.ChangedBoard, tools.Assigned = closings.ChangedBoard, closings.Assigned
	tools.Stopping = agents.Stopping
	if err := tools.Register(state); err != nil {
		return nil, []string{err.Error()}
	}
	// The Usage part reads account limits and turn tokens, and binds each agent start to an account.
	usageService := usage.NewService(s, sessions, follower, st.life)
	if err := registerUsageHooks(state, usageService); err != nil {
		return nil, []string{err.Error()}
	}
	// A worker's start skips the choices that its account's usage excludes.
	agentService.SetAccountUsage(func(ctx context.Context, tx *store.Tx, machineID, harness string) (string, selection.Usage, bool, error) {
		account, found, err := usage.ReadAccount(ctx, tx, machineID, harness)
		return account.AccountID, account, found, err
	})
	// An idle agent whose account is out of usage takes no new turn until the reset. Issue 134.
	agentService.SetUsageHold(usage.StartUsageHold)
	// A turn's tokens count under the workflow stage that the Board names when the turn begins.
	agentService.SetTurnOpened(func(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64) error {
		stage, err := board.TurnStage(ctx, tx, agentID, startID, turn)
		if err != nil {
			return err
		}
		return usage.TurnOpened(ctx, tx, agentID, startID, turn, stage)
	})
	// The Workflow part keeps the agent profiles, the workflows and the runs of them, and gives every
	// agent its assignment. The Board part holds the sprints and tasks, and tells a lead what the
	// owner changed with a notice.
	workflows := workflow.NewService(s)
	agentService.Workflows = workflows
	tools.SetWorkflows(workflows)
	agentService.StartForLead = func(ctx context.Context, tx *store.Tx, machineID, leadID string, request *linkv1.StartWorkerRequest) (string, error) {
		return tools.StartForLead(ctx, tx, agentService, machineID, leadID, request)
	}
	tools.SetFirstStart(projectService.LaunchFirst)
	workflows.Revoked = agentService.StopRevoked
	workflows.ApplySuggestion = settings.ApplySuggestion
	workflows.LockMachine = agentService.LockMachine
	workflows.FirstCancelled = agentService.CancelFirstStart
	workflows.SendNotice = agentService.SendNotice
	workflows.SharesMap = func(ctx context.Context, q workflow.Querier, projectID string) (bool, error) {
		return agentService.MapToolsAtStart(ctx, q, projectID)
	}
	work := board.New(s, registry, workflows)
	work.UIListPending = mockups.UIListPending
	work.ImportOperationPending = projects.ImportOperationPending
	work.ImportHistory = machineCalls.Call
	notices.SetImportBoard(work)
	agentService.LeadChanged = notices.LeadChanged
	agentService.WorkerBoard = work
	work.SetModelPolicy(modelPolicy)
	work.SetLeadMessages(func(ctx context.Context, tx *store.Tx, machineID, leadID, text string) error {
		return agentService.SendNotice(ctx, tx, machineID, leadID, leadID, text)
	})
	// The board selects at most one agent. A wake that its agent cannot receive
	// now, or whose machine is not connected, waits as a notice does. The message's thread item
	// keeps the post's identifier.
	work.SetWake(agentService.WakeAgent)
	// A new project enters the first project phase of its workflow in the write that creates it,
	// and its lead hears that phase's steps after its goal in its first turn. Issue 1894.
	projectService.SetProjectStages(work)
	// A project lead that opens a fresh session hears the steps of its project's phase after its
	// goal, from the project's kept workflow.
	agentService.SetOpeningSteps(work.OpeningSteps)
	// The tools of the Board reach its sprints, tasks and posts through the Teams part.
	tools.SetBoard(work)
	workService := board.NewService(work, workflows, sessions, follower, st.life)
	// The Reviews part keeps the review rounds of each sprint in the Board's tables. The lead's two
	// tools of rounds and the findings of a finish reach it through the Teams part.
	rounds := reviews.New(s, work)
	tools.SetReviews(rounds)
	// A closed round records the usage finding of its series in the same write, and a round above
	// the usage guardrail of its repository waits for the lead's decision or the owner's approval.
	rounds.SetRoundClosed(usage.RecordReviewRound)
	rounds.SetRoundLimit(func(ctx context.Context, tx *store.Tx, repositoryID string, kind linkv1.ReviewSeriesKind) (uint32, bool, error) {
		return usage.ReviewRoundLimit(ctx, tx, repositoryID, usage.ReviewStep(kind))
	})
	reviewService := reviews.NewService(rounds, sessions, follower, st.life)
	// The Connections part keeps the owner's GitHub accounts, with each token in the selected vault.
	// The person's device sign-in to the shared LGTM Studio GitHub App, or to the App that
	// LGTM_GITHUB_APP_CLIENT_ID and LGTM_GITHUB_APP_SLUG name, belongs to the website session that
	// started it. The guided first run of 2026-12-07.
	connectionService, err := connections.NewService(s, client, connections.Options{
		APIBase: seams.GitHubAPI, WebBase: seams.GitHubWeb, Now: seams.GitHubNow,
		PublicAddress: cfg.PublicURL, PageOrigin: api.PlainPageOrigin, NotifyPushFailure: notify.RecordGitHubPushFailure,
		SignInClientID: cfg.GitHubAppClientID, SignInSlug: cfg.GitHubAppSlug, Life: st.life, Logger: log,
		Session: func(ctx context.Context) ([32]byte, bool) {
			verifier, ok := api.SessionVerifier(ctx)
			return [32]byte(verifier), ok
		},
	})
	if err != nil {
		return nil, []string{err.Error()}
	}
	// Each machine that runs agents makes its own SSH signing key, which the server registers on
	// the person's GitHub account while the sign-in exists.
	projectService.CreationHost = connectionService
	connectionService.SetSigningCommands(connections.SigningCommands{
		Online: func(ctx context.Context, tx *store.Tx) ([]string, error) {
			return signingMachines(ctx, tx, state)
		},
		Ask: func(ctx context.Context, tx *store.Tx, machineID string) (string, bool, error) {
			machine, err := registry.Lock(ctx, tx, machineID)
			if err != nil || machine.Approval != machines.ApprovalApproved || !machine.RunsAgents {
				return "", false, err
			}
			id, err := state.EnqueueCommand(ctx, tx, machineID,
				&linkv1.Command{Action: &linkv1.Command_MakeSigningKey{MakeSigningKey: &linkv1.MakeSigningKey{}}}, signingKeyTTL)
			return id, err == nil, err
		},
	})
	if err := state.RegisterPart(link.PartHooks{
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportSigningKeyMade: func(ctx context.Context, tx *store.Tx, machineID string, event *linkv1.Event) error {
				return connectionService.ApplySigningKeyMade(ctx, tx, machineID, event.GetSigningKeyMade())
			},
		},
		StreamAdmitted: func(ctx context.Context, tx *store.Tx, admission link.Admission) error {
			return connectionService.SigningKeyAdmitted(ctx, tx, admission.MachineID)
		},
		// The worker deletes a removed machine's signing key on GitHub. Issue 2096.
		MachineRemoved: connectionService.MachineRemoved,
	}); err != nil {
		return nil, []string{err.Error()}
	}
	if err := state.RegisterPart(link.PartHooks{
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandPushBranch: func(ctx context.Context, tx *store.Tx, result link.Settlement) error {
				settle := projectService.SettleMergePush
				if result.Command.GetPushCheckout() != nil {
					settle = checkouts.SettleRemotePush
				}
				if err := settle(ctx, tx, result); err != nil {
					return err
				}
				switch result.PushBranch.GetFailureReason() {
				case linkv1.PushFailureReason_PUSH_FAILURE_REASON_GITHUB_APP_REFUSED:
					if result.PushInstallationID != nil {
						return connectionService.RefusePushInstallation(ctx, tx, *result.PushInstallationID)
					}
				case linkv1.PushFailureReason_PUSH_FAILURE_REASON_SIGNING_NEEDS_UNLOCK:
					machine, err := registry.Get(ctx, tx, result.MachineID)
					if err != nil {
						return err
					}
					return notify.RecordSigningFailure(ctx, tx, machine.Name)
				}
				return nil
			},
		},
	}); err != nil {
		return nil, []string{err.Error()}
	}
	// The Requests part holds the requests that agents wait on, their rules and the permission
	// settings, stage 1, part 2.
	requestService := requests.NewService(s, sessions, registry, state, follower, st.life)
	projectService.SetProjectRuleRemovals(requests.RecordDeletedProjectRules)
	if err := registerRequestHooks(state, requestService, agentService); err != nil {
		return nil, []string{err.Error()}
	}
	requestService.SetAgentMessages(agentService.SendOwnerAnswer)
	requestService.SetExtrasNotice(agentService.SendNotice)
	requestService.SetReviewPermissions(work)
	requestService.SetAgentStops(agentService)
	tools.SetRequests(requestService)
	tools.SetWorkerAnswers(requestService)
	tools.SetLeadGrants(projects.ReadLeadGrant)
	// The Sign-ins part keeps the harness sign-ins with their secrets in the selected vault, hands them to
	// machines through the two calls beside the stream, and deletes a removed machine's sessions.
	// It also runs the attempts of a sign-in on a machine: the settlement of BeginSignIn, the
	// relayed output, the code of a device sign-in and the end of an attempt, and the end of the
	// attempts of a runner's earlier run. Stage 2, part 6.
	signInService := signins.NewService(signins.Options{
		Store: s, Sessions: sessions, Secrets: client, Registry: registry, Commands: state,
		Follower: follower, Shutdown: st.life, Logger: log,
	})
	if err := state.RegisterPart(link.PartHooks{
		GetSignIn: signInService.HandOut, PutSignIn: signInService.Receive,
		MachineRemoved: signInService.MachineRemoved,
		CommandSettled: map[link.CommandKind]func(context.Context, *store.Tx, link.Settlement) error{
			link.CommandBeginSignIn: signInService.SettleBeginSignIn,
		},
		ReportApplied: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportSignInOutput:   signInService.ApplySignInOutput,
			link.ReportSignInFinished: signInService.ApplySignInFinished,
			link.ReportSignInCode:     signInService.ApplySignInCode,
		},
		RunChanged: signInService.AttemptsRunChanged,
	}); err != nil {
		return nil, []string{err.Error()}
	}
	connectSignIns(signInService, agentService)
	signInService.SetGeneration(modelPolicy.GenerationHolds)
	// The Tests part keeps test definitions, budgets, sources and runs, spreads each run over the
	// machines with the role "Tests", and tells the agent of a run its end. Stage 2, part 11.
	testService := testruns.New(testruns.Options{
		Store: s, Sessions: sessions, Registry: registry, Commands: state, Follower: follower, Workflows: workflows, Shutdown: st.life,
	})
	if err := testService.Register(state); err != nil {
		return nil, []string{err.Error()}
	}
	testService.SetNotice(func(ctx context.Context, tx *store.Tx, machineID, agentID, text string) error {
		return agentService.SendNotice(ctx, tx, machineID, agentID, agentID, text)
	})
	tools.SetTests(testService)
	projectService.SetMergeTests(testService)
	// Stage 2, part 9, sprint G: the previews of projects and repositories run on their machines.
	// Each shows in a frame on a display port of its own. The recorded pages of mockups take none.
	displays := display.New(display.Options{
		Sessions: sessions, Follower: follower,
		Ports: cfg.DisplayPorts, BindHost: displayBindHost(cfg.ListenAddr),
		HTTPS:      os.Getenv("LGTM_DISPLAY_HTTPS") == "true",
		PlainPorts: cfg.PlainDisplayPorts, PageOrigin: api.PlainPageOrigin, LoopbackPageOrigin: api.LoopbackPageOrigin,
		Address: func(ctx context.Context) (string, error) {
			var address string
			err := s.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				var err error
				address, err = settings.PublicAddress(ctx, tx, cfg.PublicURL)
				return err
			})
			return address, err
		},
	})
	sessions.EndFrames = displays.EndSession
	st.workers.Go(func() { displays.Run(st.life) })
	machineHeld := func(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
		machine, err := registry.Lock(ctx, tx, machineID)
		if errors.Is(err, machines.ErrNoMachine) {
			return false, nil
		}
		if err != nil || machine.Approval != machines.ApprovalApproved {
			return false, err
		}
		presence, err := state.Presence(ctx, tx, []string{machineID})
		return presence[machineID].Held, err
	}
	previewService := previews.New(previews.Options{ImportSetup: true,
		Store: s, Sessions: sessions, Follower: follower, Shutdown: st.life, Commands: state,
		Held: machineHeld, Display: displays,
	})
	tools.SetImportPreview(previewService.StartImportPreview, previewService.StopProject)
	projectService.StopPreviews = previewService.StopProject
	if err := previewService.Register(state); err != nil {
		return nil, []string{err.Error()}
	}
	// The Architecture graph of a repository and its analysis, decided on 2026-12-15. The part hears
	// the end of each turn after the usage part recorded it, so it registers after that part. Its
	// loop picks up the jobs that were running when the server last stopped. A new import also schedules one analysis from its pinned worktree.
	architectureService, err := architecture.New(architecture.Options{
		Limits:       architecture.Limits{ProbeTTL: seams.Limits.ArchitectureProbeTTL},
		ImportModels: modelPolicy, ImportNotices: work,
		SettleDiscovery: func(ctx context.Context) error { return teams.SettleDiscovery(ctx, s) },
		Store:           s, Sessions: sessions, Follower: follower, Shutdown: st.life, Machines: machineCalls, Logger: log, TeamWork: true,
	})
	if err != nil {
		return nil, []string{err.Error()}
	}
	if err := architectureService.Register(state); err != nil {
		return nil, []string{err.Error()}
	}
	// The dedicated Architecture agent: its conversation is a chat of the Chats part, and the tool
	// route sends the calls of its eight tools to the Architecture part.
	work.StopImport = func(ctx context.Context, tx *store.Tx, projectID string) error {
		if err := agentService.StopProjectAgents(ctx, tx, projectID); err != nil {
			return err
		}
		return previewService.StopProject(ctx, tx, projectID)
	}
	work.ImportOnline = hub.Online
	work.CancelImportMap = architectureService.CancelImport
	agentService.FinishPendingImport = work.FinishPendingImport
	agentService.CancelImportMap = architectureService.CancelImport
	projectService.CancelImportMap = architectureService.CancelImport
	architectureService.SetConversations(chats.NewArchitectureConversations(agentService))
	tools.SetArchitecture(architectureService.CallTool)
	tools.SetMapLookup(architectureService.MapLookup)
	// A start offers the map tools only when the consent of the repository allows a call (issue 2447).
	agentService.SetMapConsent(architectureService.MapForAgents)
	if err := architectureService.ReconcileDatabase(st.life); err != nil {
		return nil, []string{err.Error()}
	}
	st.workers.Go(func() { architectureService.Run(st.life) })
	// Stage 2, part 9, sprint F: the action files of projects and repositories run on their
	// machines, one at a time on each machine, started by the owner, an agent or a trigger.
	actionService := actions.New(actions.Options{
		Store: s, Sessions: sessions, Follower: follower, Shutdown: st.life, Commands: state, Workflows: workflows,
		Lock: func(ctx context.Context, tx *store.Tx, machineID string) error {
			_, err := registry.Lock(ctx, tx, machineID)
			if errors.Is(err, machines.ErrNoMachine) {
				return nil
			}
			return err
		},
	})
	if err := actionService.ReconcileDatabase(st.life); err != nil {
		return nil, []string{err.Error()}
	}
	if err := actionService.Register(state); err != nil {
		return nil, []string{err.Error()}
	}
	tools.SetActions(actionService)
	work.OnTaskCompleted = actionService.TaskCompleted
	rounds.OnReviewFinished = actionService.ReviewFinished
	projectService.OnMergeFinished = actionService.MergeFinished
	actionService.SetNotice(func(ctx context.Context, tx *store.Tx, machineID, agentID, text string) error {
		return agentService.SendNotice(ctx, tx, machineID, agentID, agentID, text)
	})
	// The labels on files of each repository reach its machines in FileLabels after each change and
	// after each Welcome, and request_personal_file asks the owner for a copy of a personal file.
	// Stage 2, part 9, sprint J.
	labelService := labels.New(labels.Options{
		Store: s, Sessions: sessions, Follower: follower, Shutdown: st.life, Commands: state, Requests: requestService,
		Lock: func(ctx context.Context, tx *store.Tx, machineID string) (bool, error) {
			machine, err := registry.Lock(ctx, tx, machineID)
			if errors.Is(err, machines.ErrNoMachine) {
				return false, nil
			}
			return machine.Approval == machines.ApprovalApproved, err
		},
	})
	if err := labelService.Register(state); err != nil {
		return nil, []string{err.Error()}
	}
	tools.SetPersonalFiles(labelService)
	// The agent files: the levels of guardrail texts, documents and skills, the secrets of tool
	// servers in the selected vault, the role texts, the repository files that AgentStarted names, and the
	// two calls beside the stream of a start's files and secrets. "Restart changed agents" takes
	// the renewal after a turn of the Agents part. Stage 2, part 10.
	agentFilesService := agentfiles.NewService(agentfiles.Options{
		Store: s, Sessions: sessions, Secrets: client, Follower: follower, Shutdown: st.life,
	})
	agentFilesService.SetRestart(agentService.RenewSetup)
	if err := state.RegisterPart(link.PartHooks{
		StartFiles: agentfiles.GetStartFiles, StartSecrets: agentFilesService.GetStartSecrets,
		ReportObserved: map[link.ReportKind]func(context.Context, *store.Tx, string, *linkv1.Event) error{
			link.ReportAgentStarted: agentFilesService.ObserveAgentStarted,
		},
	}); err != nil {
		return nil, []string{err.Error()}
	}
	if err := state.SealSprintFiveParts(); err != nil {
		return nil, []string{err.Error()}
	}

	st.workers.Add(1)
	go func() {
		defer st.workers.Done()
		s.RunPruner(st.life, report)
	}()
	st.workers.Go(func() { projectService.RunRetirement(st.life, report) })
	st.workers.Go(func() { connectionService.RunSigningKeys(st.life) })
	// The server waits for the GitHub sign-ins that are storing their tokens. Issue 2097.
	st.workers.Go(func() { connectionService.RunSignIns(st.life) })
	st.workers.Go(func() { signInService.RunExpirySweep(st.life, report) })
	st.workers.Go(func() { testService.RunSweep(st.life) })
	st.workers.Go(func() { usageService.RunQuotaSweep(st.life, report) })
	// The Attachments part keeps the files that the owner attaches to a message, hands them to the
	// agent's machine through ReadAttachment, and deletes unsent ones after a day. Stage 2, part 8.
	attachmentService := attachments.NewService(s, attachments.Limits{
		Unsent: seams.Limits.AttachmentUnsent, Sweep: seams.Limits.AttachmentSweep,
	})
	st.workers.Go(func() { attachmentService.RunSweep(st.life, report) })

	public := identity.SigningKey.Public().(ed25519.PublicKey)
	tokens := machines.NewTokens(s, registry, machines.Issuer{PublicURL: cfg.PublicURL, ServerKey: public})
	// A new join token names the owner's public address when one is set. Stage 2, part 9, sprint B.
	tokens.SetPublicAddress(func(ctx context.Context) (string, error) {
		var address string
		err := s.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			var err error
			address, err = settings.PublicAddress(ctx, tx, "")
			return err
		})
		return address, err
	})
	var installer *runnerinstall.Installer
	var artifactSum func(string) (string, bool)
	if cfg.RunnerDownloads != "" {
		installer, err = runnerinstall.Load(cfg.RunnerDownloads, log)
		if err != nil {
			return nil, []string{err.Error()}
		}
		artifactSum = installer.Sum
	}
	streamService := link.NewStreamingService(st.life, s, tokens, registry, state, hub, identity.SigningKey, link.Options{
		Diagnostics:       capture,
		SessionBackupKeys: client,
		RunnerArtifactSum: artifactSum,
		PrivateStack:      cfg.AllowPrivateStack,
		Logger:            log,
		Seams: link.Seams{
			AfterProof: seams.AfterProof, AfterAdmission: seams.AfterAdmission, BeforeEventAck: seams.BeforeEventAck,
			BeforeEventCommit: seams.BeforeEventCommit, BeforeCommandSend: seams.BeforeCommandSend,
		},
		Commands: state,
	})
	agentService.SeedRestoredSession = streamService.SeedRestoredSession
	browserService := api.NewBrowserService(s, workflow.BrowserPermit)
	streamService.SetBrowserTab(browserService.CallTool, agents.Stopping, workflow.RefuseTool)
	st.workers.Go(func() { streamService.Run(st.life, follower) })
	// The website reaches the files and the Git state of each checkout through the service stream
	// that the machine opens beside its stream. A changing call keeps a receipt under its request
	// key, and the agent of a worktree hears of each change. Stage 2, part 9.
	mockupService := mockups.New(mockups.Options{
		Store: s, Sessions: sessions, Follower: follower, Shutdown: st.life, Display: displays,
		UINotice: func(ctx context.Context, tx *store.Tx, machine, agent, text string) error {
			if _, err := registry.Lock(ctx, tx, machine); err != nil {
				return err
			}
			return agentService.SendNotice(ctx, tx, machine, agent, agent, text)
		},
		Agents: agentService, Machines: machineCalls, Held: machineHeld, EditorURL: os.Getenv("LGTM_OPENPENCIL_URL"),
		ReviewBrowserURL: os.Getenv("LGTM_REVIEW_BROWSER_URL"),
		ImportPage:       previewService.ImportPage,
		EditorToolsURL:   os.Getenv("LGTM_OPENPENCIL_TOOLS_URL"),
	})
	tools.SetMockups(mockupService.CallTool)
	st.workers.Go(func() { mockupService.RunUILists(st.life) })
	tools.WorkerStatus = machineCalls.Call
	streamService.SetReadAttachment(attachmentService.ReadForMachine)
	streamService.SetGetPushToken(func(ctx context.Context, tx *store.Tx, machineID string, request *linkv1.GetPushTokenRequest) (*linkv1.GetPushTokenResponse, error) {
		if id := request.GetCreationOperationId(); id != "" {
			return projectService.CreationToken(ctx, tx, machineID, id)
		}
		if id := request.GetGitRemoteOperationId(); id != "" {
			projectID, commandID, err := checkouts.RemoteCredentialsScope(ctx, tx, machineID, request.GetFolderId(), id)
			if err != nil {
				return nil, err
			}
			return connectionService.HandOutCheckoutGitCredential(ctx, tx, projectID, commandID)
		}
		// A clone asks for the token of the link that its dispatched command names. The guided
		// first run of 2026-12-07.
		if id := request.GetCloneOperationId(); id != "" {
			cloneLink, err := link.PendingClone(ctx, tx, machineID, id)
			if err != nil {
				return nil, err
			}
			return connectionService.HandOutCloneCredential(ctx, tx, cloneLink)
		}
		if id := request.GetMergeCommandId(); id != "" {
			branch, repository, err := link.PendingMergeSync(ctx, tx, machineID, request.GetFolderId(), id)
			if err != nil {
				return nil, err
			}
			return connectionService.HandOutMergeSyncToken(ctx, tx, machineID, request, branch, repository)
		}
		commandID, branch, err := link.PendingPushBranch(ctx, tx, machineID, request.GetFolderId())
		if err != nil {
			return nil, err
		}
		return connectionService.HandOutPushTokenForBranch(ctx, tx, machineID, request, commandID, branch)
	})
	streamService.SetServe(func(ctx context.Context, machineID, streamID string, stream link.ServeStream) error {
		return machineCalls.ServeForLink(ctx, machineID, streamID, stream, hub.Wake)
	})
	checkoutService := checkouts.New(s, machineCalls, machinecalls.NewReceipts(s), agentService)
	checkoutService.SetRemoteCommands(state)
	checkoutService.SetImportAssets(mockupService.ImportAssets, mockupService.AdoptAssets)
	checkoutService.SetRegisterTests(testruns.RegisterDefinition)
	work.SetTaskExtras(testruns.RegisterTaskSuites, importscope.OriginalGuard{Machines: machineCalls}.BeforeEdit)
	checkoutService.SetStartImport(projectService.StartImport, testruns.StageImport)
	labelService.SetMachines(machineCalls, machinecalls.NewReceipts(s))
	// The service's settings: the account that pushes and the removal of credits reach the starts,
	// the merges and the owner's Git calls; the model for Git messages writes commit messages; a
	// new team takes need-to-know from them; and a new goal reaches the lead. Stage 2, part 9,
	// sprint B.
	// The person's GitHub sign-in, when it covers the repository, gives the author and turns
	// signing on, as the owner decided on 2026-12-07.
	gitChoice := func(ctx context.Context, q settings.Querier, projectID string) (settings.GitChoice, error) {
		return connections.GitChoice(ctx, q, projectID)
	}
	projectService.SetGitChoice(gitChoice)
	projectService.SetPromotionClient(machineCalls)
	agentService.SetStartGit(gitChoice)
	checkoutService.SetGitSettings(gitChoice, settings.GitMessages)
	work.SetProjectValues(projects.WorkflowValues)
	work.SetLevels(agents.EffectiveLevel, agents.HighestLevel)
	work.SetFixSprintMerge(checkoutService.MergeFixSprint)
	mockupService.SetImportGit(gitChoice)
	work.ImportReviewReply = mockupService.ImportReviewReply
	mockupService.StartImportWorker = agentService.StartWorker
	notices.ImportRepairReply = mockupService.ImportRepairReply
	tools.ContinueImportRepairs = mockupService.ContinueImportRepairs
	work.SetImportSettings(testruns.PromoteImport)
	work.CompositionProgress = mockups.CompositionProgress
	work.DrawingProgress = mockupService.DrawingProgress
	work.SetImportDelivery(mockupService.CheckImport, projectService.PublishImport)
	work.SetLocalImportDelivery(mockupService.DeliverLocal)
	projectService.SetImportPublished(work.ImportPublished)
	projectService.SetImportMergeFetched(work.ImportMergeFetched)
	projectService.SetImportBlocked(work.ImportBlocked)
	work.SetNeedToKnowDefault(func(ctx context.Context, q machines.Querier) (bool, error) {
		return settings.NeedToKnow(ctx, q)
	})
	projectService.SetGoalNotices(func(ctx context.Context, tx *store.Tx, machineID, leadID, text string) error {
		return agentService.SendNotice(ctx, tx, machineID, leadID, leadID, text)
	})
	st.restarter = settings.NewRestarter(func() { st.cancel(errRestart) }, os.Exit)
	checkoutService.SetModelPolicy(modelPolicy)
	machineCalls.SetDispatch(func(ctx context.Context, machine, stream string, call *linkv1.MachineCall, send func() error) error {
		if call.GetGenerateText() == nil && call.GetGenerationOutcome() == nil {
			err := s.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				m, err := registry.Get(ctx, tx, machine)
				if err != nil {
					return err
				}
				if m.Approval != machines.ApprovalApproved || !commandrole.CallAllowed(call, m.RunsAgents, m.RunsPreviews) {
					return machinecalls.NotConnected()
				}
				return nil
			})
			if err != nil {
				return err
			}
			return send()
		}
		return s.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			m, err := registry.Lock(ctx, tx, machine)
			if err != nil {
				return err
			}
			if !m.RunsAgents || m.Approval != machines.ApprovalApproved {
				return modelpolicy.ErrAssignment
			}
			var current string
			if err := tx.QueryRow(ctx, "SELECT stream_id FROM link_connections WHERE machine_id=$1", machine).Scan(&current); err != nil {
				return err
			}
			if current != stream {
				return modelpolicy.ErrAssignment
			}
			if err := modelPolicy.ValidateGeneration(ctx, tx, machine, call); err != nil {
				return err
			}
			return send()
		})
	})
	// Install launch authority and all agent sweep dependencies before the sweep can read them.
	// release waits for this worker before it closes the follower and the Store.
	st.workers.Go(func() { chatService.RunSweep(st.life, report) })
	// The projects and the agents of an older database get their runs and assignments once, and its work the
	// places that it still has.
	if err := s.Write(st.life, func(ctx context.Context, tx *store.Tx) error {
		if err := workflows.Adopt(ctx, tx); err != nil {
			return err
		}
		return workflows.AdoptWork(ctx, tx)
	}); err != nil {
		report(err)
		return nil, []string{"The server could not read the workflows of its projects."}
	}
	st.workers.Go(func() { tools.RunQueue(st.life, s, agentService, report, seams.QueuePasses) })
	st.workers.Go(func() {
		agentService.RunSweep(st.life, report)
		if agentSeams.afterAgentSweep != nil {
			agentSeams.afterAgentSweep(s)
		}
	})
	settingsService := settings.NewService(s, sessions, follower, st.life, settings.Options{
		LocalStorage:     st.local,
		ModelDefaults:    modelPolicy,
		ReviewText:       checkoutService.GenerateReview,
		FallbackAddress:  cfg.PublicURL,
		WebsiteAddress:   cfg.WebsiteAddress,
		WebsiteHTTPSPort: cfg.WebsiteHTTPSPort,
		DisplayPorts:     cfg.DisplayPorts,
		ReleaseURL:       cfg.ReleaseURL,
		DataFolder:       cfg.DataFolder,
		StartedAt:        time.Now(),
		Vault: func(ctx context.Context) lgtmv1.VaultState {
			if err := st.vault.Probe(ctx); err != nil {
				return lgtmv1.VaultState_VAULT_STATE_UNREACHABLE
			}
			return lgtmv1.VaultState_VAULT_STATE_READY
		},
		Online:  machineCalls.Online,
		Restart: st.restarter.Restart,
	})
	settingsService.EndClosings = agentService.EndClosings
	st.workers.Go(func() { settingsService.RunReportReviews(st.life, report) })
	websiteCtx, cancelWebsite := context.WithTimeout(st.life, probeBudget)
	err = settingsService.LoadWebsiteAccess(websiteCtx)
	cancelWebsite()
	if err != nil {
		return nil, []string{"The server could not read the effective website settings."}
	}
	// The owner edits the profiles and the workflows of the server, and those of a repository in the
	// .lgtm folder of its main checkout through its machine's service stream.
	workflowService := workflow.NewWorkflows(workflows, machineCalls, machinecalls.NewReceipts(s), sessions, follower, st.life)
	checkoutService.SetImportDefinitions(workflowService.ReadImport)
	st.workers.Go(func() { checkoutService.RunSetups(st.life, follower, report, checkouts.SetupRetry) })
	// The owner's terminals run on the machines through their service streams. Stage 2, part 9,
	// sprint C.
	terminalService := terminals.New(s, machineCalls, follower, sessions, st.life, terminals.Limits{Idle: seams.Limits.TerminalIdle})
	st.workers.Go(func() { terminalService.Run(st.life) })
	previewService.SetMachines(machineCalls)
	st.workers.Go(func() { previewService.RunImportSweep(st.life, report) })
	actionService.SetMachines(machineCalls)
	actionService.SetPrepareMerge(projectService.PrepareWaitingMerge)
	projectService.SetMergeDelivery(connectionService, actionService.ProjectBranchHead, notify.RecordGitHubPushFailure)
	st.workers.Go(func() { projectService.RunMergeDelivery(st.life, report) })

	// The notifier sends links that start at the public address in effect.
	notificationService := notify.New(notify.Options{
		Store: s, Sessions: sessions, Follower: follower, Shutdown: st.life, Secrets: st.vault,
		SMTPRoots: seams.NotifySMTPRoots,
		Address: func(ctx context.Context) (string, error) {
			var address string
			err := s.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
				var err error
				address, err = settings.PublicAddress(ctx, tx, cfg.PublicURL)
				return err
			})
			return address, err
		},
		Report: report,
		Limits: notify.Limits{Poll: seams.Limits.NotifyPoll, RetryAfter: seams.Limits.NotifyRetry,
			ReminderFirst: seams.Limits.NotifyReminderFirst, ReminderRepeat: seams.Limits.NotifyReminderRepeat},
	})
	actionService.SetNightlyNotification(notificationService.RecordNightlyRun)
	st.workers.Go(func() { actionService.RunLoop(st.life) })
	st.workers.Go(func() { notificationService.Run(st.life) })
	var runnerAccess *machines.RunnerAccess
	if cfg.Profile == "local" {
		runnerAccess = machines.NewRunnerAccess(cfg.DataFolder)
	}
	clients := machines.NewService(s, sessions, registry, tokens).
		WithEnrollment(runnerAccess, installer.Digest()).WithPreviewStop(previewService.StopMachine).
		WithFollower(follower).WithWatchShutdown(st.life).WithLink(state).WithCommands(state)
	if st.local {
		githubChecks := make(chan struct{}, 1)
		st.workers.Go(func() { connectionService.RunLocalChecks(st.life, githubChecks) })
		clients = clients.WithLocalAccounts(func(ctx context.Context, tx *store.Tx, m machines.Machine) error {
			if err := signInService.CheckLocalAccounts(ctx, tx, m); err != nil {
				return err
			}
			tx.AfterCommit(func() {
				select {
				case githubChecks <- struct{}{}:
				default:
				}
			})
			return nil
		})
	}
	harnessSettingsService := harnesssettings.New(harnesssettings.Options{
		SetLocalKey: signInService.SetLocalKey,
		Store:       s, Sessions: sessions, Follower: follower, Shutdown: st.life, Machines: machineCalls,
		ImportDocuments: agentfiles.ImportDocuments{},
		CheckInstall:    clients.CheckHarnessInstall,
		Install:         agentService.QueueHarnessInstall,
	})
	addonService := addons.New(s, sessions, follower, st.life, machineCalls, st.vault)
	st.workers.Go(func() { addonService.Run(st.life) })
	handler := api.NewHandler(api.Options{
		Diagnostics: capture,
		Addons:      addonService, Home: addonService, MCP: addonService,
		Voice:               voice.New(s, sessions, addonService, st.life),
		Sessions:            sessions,
		Origins:             origins,
		CheckOrigin:         func(r *http.Request) (auth.CookieMode, error) { return settingsService.CheckWebsiteOrigin(origins, r) },
		Session:             api.NewSessionService(password, sessions),
		Clients:             clients,
		Link:                streamService,
		Projects:            projectService,
		PrivateRepositories: projects.NewPrivateRepositories(s).Private,
		Agents:              agentService,
		Chats:               chatService,
		Browser:             browserService,

		BrowserPages: api.NewBrowserPages(browserService, machineCalls),

		Usage:       usageService,
		Work:        workService,
		Reviews:     reviewService,
		Connections: connectionService,
		SignIns:     signInService,
		Settings:    settingsService,
		Requests:    requestService,
		Files:       labelService.Files(checkoutService.Files()),
		Git:         checkoutService.Git(),
		Workflows:   workflowService,
		Tests:       testService,
		Attachments: attachmentService,
		AgentFiles:  agentFilesService,
		Terminals:   terminalService,
		Previews:    previewService,
		Actions:     actionService,

		Mockups:     mockupService,
		DesignRooms: mockupService,
		// The Architecture graph of a repository and its analysis.
		Architecture: architectureService,
		Streams:      true,
		// A stop ends each shared stream as promptly as a direct watch.
		StreamShutdown: st.life,
		// The panic of a watch on a shared stream goes where net/http logs a direct call's panic.
		Logger: log,
		// The notifications through ntfy. Stage 2, part 9, sprint E.
		Notifications: notificationService,

		HarnessSettings: harnessSettingsService,

		GitHubAppCallback: http.HandlerFunc(connectionService.AppCallback),
	})
	handler = settingsService.WebsiteGateway(handler)
	// A machine without a checkout installs the runner from the files that the image carries. They
	// stay reachable while the website is off, as the machine link does (issue 1661).
	if installer != nil {
		handler = installer.Wrap(handler)
	}
	// The recorded pages stand in front of every gate, so that each answer below their path carries
	// their sandbox. A frame's key is its pass, and the frame ends with the session that opened it.
	handler = displays.Pages(handler)

	// The last probe comes immediately before the listener opens.
	if err := st.probe(); err != nil {
		return nil, []string{st.interrupted(nil, lineInstanceLost)}
	}
	listen := net.Listen
	if seams.Listen != nil {
		listen = seams.Listen
	}
	listener, err := listen("tcp", cfg.ListenAddr)
	if err != nil {
		return nil, []string{lineListen}
	}
	if st.life.Err() != nil {
		// The monitor or the caller ended the lifetime after the last probe, so readiness is not reported.
		_ = listener.Close()
		return nil, []string{st.interrupted(nil, lineInstanceLost)}
	}
	if cfg.WebsiteAdminDigest != "" {
		admin, err := settingsService.OpenWebsiteAdmin(st.life, cfg.WebsiteAdminDigest)
		if err != nil {
			_ = listener.Close()
			return nil, []string{"The server could not open the local website deployment socket."}
		}
		st.workers.Go(func() {
			<-st.life.Done()
			ctx, cancel := context.WithTimeout(context.Background(), drainTimeout)
			defer cancel()
			if err := admin.Shutdown(ctx); err != nil {
				_ = admin.Close()
			}
		})
	}

	var protocols http.Protocols
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	requestContext, cancelRequests := context.WithCancel(context.Background())
	httpServer := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			st.requests.RLock()
			defer st.requests.RUnlock()
			if !st.stopping {
				if st.local && r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
					if st.life.Err() != nil || st.vault.Probe(r.Context()) != nil {
						w.WriteHeader(http.StatusServiceUnavailable)
						return
					}
				}
				handler.ServeHTTP(w, r)
			}
		}),
		BaseContext:       func(net.Listener) context.Context { return requestContext },
		Protocols:         &protocols,
		ReadHeaderTimeout: headerTimeout,
		IdleTimeout:       idleTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	if runnerAccess != nil {
		runnersOnly := api.LinkOnly(httpServer.Handler)
		if installer != nil {
			runnersOnly = installer.Wrap(runnersOnly)
		}
		if err := runnerAccess.Start(requestContext, runnersOnly); err != nil {
			log.Warn("runner_access_unavailable", "message", err.Error())
		}
	}
	server := &Server{
		addr:      listener.Addr(),
		publicKey: append(ed25519.PublicKey(nil), public...),
		cancel:    st.cancel,
		done:      make(chan struct{}),
	}
	log.Info(readyMessage,
		"source", source,
		"fingerprint", identity.Fingerprint,
		"vault_version", identity.VaultVersion,
		"adopted", identity.Adopted())

	served := make(chan error, 1)
	go func() { served <- httpServer.Serve(listener) }()
	go st.serve(server, httpServer, runnerAccess, served, cancelRequests)
	return server, nil
}

// serve waits for the end of the lifetime, then drains requests and releases the workers, the lock and the Store.
func (st *startup) serve(server *Server, httpServer *http.Server, runnerAccess *machines.RunnerAccess, served <-chan error, cancelRequests context.CancelFunc) {
	var failure error
	stopped := false
	select {
	case <-st.life.Done():
	case err := <-served:
		// The listener failed while the lifetime was still running.
		failure, stopped = err, true
		st.cancel(err)
	}

	if errors.Is(context.Cause(st.life), errLockLost) {
		// Another server may take the lock at once, so this one stops answering at once.
		failure = errLockLost
		if st.local {
			failure = errLocalLockLost
		}
	} else {
		drain, cancel := context.WithTimeout(context.Background(), drainTimeout)
		// Stop accepting on both listeners together. A slow upload has the
		// same budget whether it arrived over loopback or encrypted runner access.
		var clients sync.WaitGroup
		if runnerAccess != nil {
			clients.Go(func() { _ = runnerAccess.Shutdown(drain) })
		}
		_ = httpServer.Shutdown(drain)
		clients.Wait()
		cancel()
	}
	cancelRequests()
	if runnerAccess != nil {
		runnerAccess.Close()
	}
	_ = httpServer.Close()
	if !stopped {
		<-served
	}
	// Closing connections unblocks network calls. The write lock joins active handlers
	// and prevents late entries from reaching the Store after that point.
	st.requests.Lock()
	st.stopping = true
	st.requests.Unlock()
	server.closeErr = st.release()
	server.err = failure
	// The owner's restart ends the process here, after the lock is released and before Wait
	// returns, so that its exit status is 75. Stage 2, part 9, sprint B.
	if st.restarter != nil && st.restarter.Requested() && errors.Is(context.Cause(st.life), errRestart) {
		st.restarter.Exit()
	}
	close(server.done)
}

// release stops the workers and the monitor, unlocks and closes the Store. It runs once per start.
// A failed unlock is logged and returned; the lock's socket is closed regardless.
func (st *startup) release() error {
	st.cancel(errClosed)
	st.workers.Wait()
	if st.follower != nil {
		st.follower.Close()
	}
	st.monitor.Wait()
	var failure error
	if st.lock != nil {
		ctx, cancel := context.WithTimeout(context.Background(), unlockTimeout)
		if err := st.lock.Close(ctx); err != nil {
			st.log.Warn(storeReportMessage, "error", err.Error())
			failure = err
		}
		cancel()
	}
	if st.vault != nil {
		st.vault.Close()
	}
	if st.store != nil {
		st.store.Close()
	}
	return failure
}

// probe checks the instance lock once within the probe budget.
// It does not use the lifetime context, so closing the server never interrupts a probe halfway.
func (st *startup) probe() error {
	ctx, cancel := context.WithTimeout(context.Background(), st.budgets.probe)
	defer cancel()
	if err := st.lock.Check(ctx); err != nil {
		st.cancel(errLockLost)
		return err
	}
	return nil
}

// watchLock probes one second after each completed probe until the lifetime ends.
// A failed probe ends the lifetime, which stops startup or serving.
func (st *startup) watchLock() {
	defer st.monitor.Done()
	timer := time.NewTimer(probeInterval)
	defer timer.Stop()
	for {
		select {
		case <-st.life.Done():
			return
		case <-timer.C:
		}
		if st.life.Err() != nil || st.probe() != nil {
			return
		}
		timer.Reset(probeInterval)
	}
}

// interrupted names the reason that a phase stopped early, or returns fallback.
// A lost lock comes first, then the caller's context, then the phase's own deadline.
func (st *startup) interrupted(phase context.Context, fallback string) string {
	switch {
	case errors.Is(context.Cause(st.life), errLockLost):
		if st.local {
			return errLocalLockLost.Error()
		}
		return lineInstanceLost
	case errors.Is(st.ctx.Err(), context.Canceled):
		return lineCanceled
	case errors.Is(st.ctx.Err(), context.DeadlineExceeded):
		return lineDeadline
	case phase != nil && errors.Is(phase.Err(), context.DeadlineExceeded):
		return lineDeadline
	}
	if st.local {
		switch fallback {
		case lineInstanceAcquire:
			return "The server could not acquire its local database lock."
		case lineInstanceLost:
			return errLocalLockLost.Error()
		case lineFeed:
			return "The server could not follow its SQLite change feed."
		}
	}
	return fallback
}

// unreconciled completes the sentences of a start that stopped before session reconciliation finished.
// An unusable password always ends with the revocation outcome and then the password line.
func (st *startup) unreconciled(lines ...string) []string {
	lines = append(lines, lineReconcile)
	if !st.usable {
		lines = append(lines, lineUnconfirmed, linePassword)
	}
	return lines
}

// vaultLine returns the vault package's fixed sentence, or the establishment sentence for any other error.
func vaultLine(err error) string {
	for _, known := range []error{vault.ErrCredential, vault.ErrAddress, vault.ErrUnavailable, vault.ErrEstablish,
		vault.ErrReplaced, vault.ErrPin, vault.ErrCreate, vault.ErrMalformed} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return vault.ErrEstablish.Error()
}

// validListenAddr accepts a literal loopback address. With the private stack it also accepts the
// unspecified and private addresses of the stack network, including an empty host.
func validListenAddr(addr string, privateStack bool) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return false
	}
	if host == "" {
		return privateStack
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	return ip.IsLoopback() || privateStack && (ip.IsUnspecified() || ip.IsPrivate())
}

// Addr returns the listener's address.
func (s *Server) Addr() net.Addr { return s.addr }

// SigningPublicKey returns a copy of the link's public signing key.
func (s *Server) SigningPublicKey() ed25519.PublicKey {
	return append(ed25519.PublicKey(nil), s.publicKey...)
}

// Wait blocks until the server has stopped and released its lock.
// It returns nil after Close or the end of the start context, and an error when the server lost its lock or listener.
func (s *Server) Wait() error {
	<-s.done
	return s.err
}

// Close gives requests up to five seconds to finish, then cancels and joins them before cleanup.
// It returns the failure of the unlock, which the log names too. It is safe to call more than once.
func (s *Server) Close() error {
	s.cancel(errClosed)
	<-s.done
	return s.closeErr
}

// displayBindHost is the host on which the display ports listen: the host of the listen address,
// or every address when it names none. Stage 2, part 9, sprint G.
func displayBindHost(listenAddr string) string {
	host, _, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "127.0.0.1"
	}
	return host
}
