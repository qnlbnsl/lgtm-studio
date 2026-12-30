package link

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1/linkv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/config"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/diagnostics"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/enroll"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/harness"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/state"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testrun"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/transport"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

type RunOptions struct {
	Server      enroll.Server
	Credential  *enroll.Credential
	Folder      *state.Folder
	Settings    config.Settings
	ScanOptions harness.ScanOptions
	Version     string
	Logger      *slog.Logger
	Diagnostics *diagnostics.Buffer
	// Filter shares known secrets with the process that owns this link.
	Filter *OutgoingFilter

	OnFolderInspectionStart func(context.Context, string, string)
	OnAgentEnded            func(string)
	AfterFolderReport       func(context.Context, uint64) error
	// AfterHistoryAdoption observes durable Welcome reconciliation in tests.
	AfterHistoryAdoption func(context.Context)

	// NewRunner composes the process-lifetime runner after the store and run are known.
	NewRunner func(context.Context, agents.Runtime) (*agents.Runner, error)
	// RunnerCheckpoint observes recovery before the first dial and repository operations.
	RunnerCheckpoint func(context.Context, string, string, string, uint64) error
	// RunnerHelper is the absolute runner executable for descriptor-based repository initialization.
	RunnerHelper string
	// StoreOptions sizes the outbox that Run opens.
	StoreOptions StoreOptions
	// ReconnectDelays sets the retry intervals in order. An empty slice uses the production defaults.
	ReconnectDelays []time.Duration
	// Calls, when present, is the caller of the calls beside the stream that the runner uses. Run
	// gives it the connection token of each current stream.
	Calls *Calls
	// GitRemoteLocator admits queued publication to the same known worktrees as the service stream.
	GitRemoteLocator *checkout.Locator
	// Serve, when present, answers the server's machine calls on one service stream until the
	// stream or ctx ends. The runner serves calls only while it holds a connection
	// token and the approved machine has the Agents or Preview role.
	Serve func(ctx context.Context, stream ServiceStream) error
	// Tests, when present, runs the test jobs of the machine while its standing has the role Tests
	// (stage 2, part 11). Run binds it to the run's reports and shuts it down before it returns.
	Tests *testrun.Runner
	// Previews, when present, runs the previews of RunPreview and StopPreviewCommand (stage 2, part
	// 9, sprint G). Run binds it to the run's required reports, and it then reports the previews of
	// an earlier runner as stopped.
	Previews *previews.Runner
	// Actions, when present, runs the actions of RunAction and CancelActionRun (stage 2, part 9,
	// sprint F). Run binds it to the run's required reports, and it then reports the runs of an
	// earlier runner as errored.
	Actions *actions.Runner
	// Isolation, when present, is the probe of the machine's sandbox, which Facts reports (stage 2,
	// part 12). The first Facts of a run probes, and each scan of harnesses probes again.
	Isolation *agents.Isolation
	// Labels, when present, keeps the labels of FileLabels and writes info/exclude (stage 2, part
	// 9, sprint J). Without it the command is unsupported.
	Labels LabelsApplier
}

// scopedStream checks the latest standing for each incoming call.
type scopedStream struct {
	*connect.BidiStreamForClient[linkv1.ServeRequest, linkv1.ServeResponse]
	commands *commandHandler
}

func (s scopedStream) Roles() (agents, previews bool) {
	agents, _, previews, _ = s.commands.machineRoles()
	return
}

// ServiceStream is the runner's side of LinkService.Serve.
type ServiceStream interface {
	Roles() (agents, previews bool)
	Send(*linkv1.ServeRequest) error
	Receive() (*linkv1.ServeResponse, error)
	CloseRequest() error
	CloseResponse() error
}

type RunOutcome uint8

const (
	RunStopped RunOutcome = 1
	RunRestart RunOutcome = 2
	// RunRecoveryStop requires the owner to intervene before running again.
	RunRecoveryStop RunOutcome = 3
)

const (
	reportInterval    = 10 * time.Second
	streamSilence     = 30 * time.Second
	restartSendBudget = 2 * time.Second
	maxPendingReplies = 256
	maxPendingFrames  = 64
	// Leave room in the receive queue for heartbeats and commands.
	maxUnackedEvents = maxPendingFrames / 2
)

var (
	errInvalidFrame     = errors.New("link: invalid response frame")
	errSilentStream     = errors.New("link: the server stopped responding")
	errReceiveQueueFull = errors.New("link: too many pending response frames")
	// errTokenRenewal ends a stream that was approved after its Welcome, because a call beside
	// the stream needs the token that only a later Welcome carries (link.proto, Open).
	errTokenRenewal = errors.New("link: the stream ended to receive a connection token")
)

var newRunLinkClient = func(server enroll.Server) (linkv1connect.LinkServiceClient, func(), error) {
	httpClient, retire, err := transport.NewStreamHTTPClient(server.Address, server.CertificateKeySHA256)
	if err != nil {
		return nil, nil, err
	}
	client := linkv1connect.NewLinkServiceClient(httpClient, server.Address,
		connect.WithReadMaxBytes(linkMessageLimit), connect.WithSendMaxBytes(agentcapacity.InventoryFrameBytes),
		connect.WithInterceptors(openSendLimits{}))
	return client, retire, nil
}

// Open carries one large report type. The transport applies its larger limit,
// while this check preserves the ordinary frame limit for everything else.
type openSendLimits struct{}

func (openSendLimits) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc { return next }
func (openSendLimits) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
func (openSendLimits) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		return limitedSendConn{next(ctx, spec)}
	}
}

type limitedSendConn struct{ connect.StreamingClientConn }

func (c limitedSendConn) Send(message any) error {
	frame, _ := message.(*linkv1.OpenRequest)
	if msg, ok := message.(proto.Message); ok && frame.GetEvent().GetAgentStarts() == nil && proto.Size(msg) > linkMessageLimit {
		return connect.NewError(connect.CodeResourceExhausted, ErrEventTooLarge)
	}
	return c.StreamingClientConn.Send(message)
}

var runReportProbes reportProbes

type runSessionIO struct {
	send    func(*linkv1.OpenRequest) error
	receive func() (*linkv1.OpenResponse, error)
}

var wrapRunSessionIO func(context.Context, *session, runSessionIO) runSessionIO

// Run opens or creates the outbox and owns the link until cancellation, a final
// refusal, an accepted restart or a local store fault. The caller owns the folder.
func Run(ctx context.Context, opts RunOptions) (RunOutcome, error) {
	if ctx.Err() != nil {
		return RunStopped, nil
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if opts.Filter == nil {
		opts.Filter = NewOutgoingFilter()
	}
	store, err := CreateStore(opts.Folder, opts.StoreOptions)
	if err != nil {
		if ctx.Err() != nil {
			return RunStopped, nil
		}
		return stopForStore(logger, err)
	}
	if err := store.checkRunReceipts(); err != nil {
		return stopForStore(logger, errors.Join(err, store.Close()))
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if opts.OnFolderInspectionStart != nil || opts.AfterFolderReport != nil {
		ctx = context.WithValue(ctx, folderInspectionHooksKey{}, folderInspectionHooks{
			onStart: opts.OnFolderInspectionStart, afterReport: opts.AfterFolderReport,
		})
	}
	r := runnerRun{
		ctx: ctx, cancel: cancel, opts: opts, logger: logger, store: store,
		announcement: newRunIdentity(store.Next()),
	}
	defer opts.Calls.bindRun(opts.Server, r.announcement.id, opts.Filter)()
	r.reports = newReporterWithEventAppend(opts.Settings, opts.Version, opts.ScanOptions, r.appendEvent, logger, runReportProbes)
	r.reports.useIsolation(opts.Isolation)
	r.commands = newCommandHandler(store, r.reports.scanHarnesses, r.queueResult, nil, logger)
	r.commands.filter = opts.Filter
	r.commands.folderHome = opts.ScanOptions.Home
	if opts.Calls != nil {
		// PackTestSource sends its source beside the stream (stage 2, part 11).
		r.commands.sources = opts.Calls
		r.commands.pushTokens = opts.Calls
		r.commands.remoteLocator = opts.GitRemoteLocator
		r.commands.remoteTokens = opts.Calls.GetRemotePushToken
		r.commands.creationTokens = opts.Calls.getCreationToken
		r.commands.cloneTokens = opts.Calls.GetClonePushToken
	}
	if opts.NewRunner != nil {
		if err := r.startRunner(); err != nil {
			canceled := ctx.Err() != nil
			cancel()
			shutdownErr := r.shutdownRunner()
			closeErr := store.Close()
			if canceled && shutdownErr == nil && closeErr == nil {
				return RunStopped, nil
			}
			return runnerFailure(logger, "runner_start_failed")
		}
	}
	r.startTests()
	linkErr := supervise(ctx, r.attempt, opts.ReconnectDelays...)
	revisionStop := isRevisionRefusal(linkErr)
	r.removed = isVerifiedRemoval(linkErr)
	r.cancel()

	outageErr := r.stopOutage()
	r.commands.stopFolder()
	completion := r.commands.stopScan()
	shutdownErr := r.shutdownRunner()
	var runnerFault error
	select {
	case runnerFault = <-r.runnerFault:
	default:
	}
	recoveryErr := errors.Join(r.fault, outageErr, runnerFault)
	interrupted := errors.Is(recoveryErr, errFolderReportInterrupted)
	var scanErr error
	// This skip and the write fence of updateContext each keep a late scan from writing after a
	// recovery stop. The overlap is intended, so a test that removes only one of them stays green
	// (issue 1696).
	if !revisionStop && !interrupted && recoveryStoreCode(recoveryErr) == "" {
		_, _, scanErr = r.commands.settleScan(completion)
	}
	if opts.Tests != nil {
		// The test jobs end without a report, and the next runner reports them as interrupted.
		opts.Tests.Shutdown()
	}
	closeErr := store.Close()
	if shutdownErr != nil {
		storeErr := errors.Join(scanErr, closeErr)
		if !interrupted {
			storeErr = errors.Join(recoveryErr, storeErr)
		}
		return runnerStopFailure(logger, storeErr)
	}
	if revisionStop {
		r.reportFailure(linkFailureCode(linkErr))
		return RunRecoveryStop, nil
	}
	if interrupted {
		return RunStopped, errFolderReportInterrupted
	}
	if err := errors.Join(recoveryErr, scanErr, closeErr); err != nil {
		return stopForStore(logger, err)
	}
	if r.restart {
		return RunRestart, nil
	}
	return RunStopped, nil
}

// runnerRun owns process-wide state. During an outage the disconnected worker
// may settle commands. The next session joins it before using commands.
type runnerRun struct {
	ctx      context.Context
	cancel   context.CancelFunc
	opts     RunOptions
	logger   *slog.Logger
	store    *Store
	reports  *reporter
	commands *commandHandler
	runner   *agents.Runner
	// runnerFault carries a store failure from an emitter outside the stream owner.
	runnerFault chan error

	announcement runIdentity

	live        *liveSession
	endOutage   func() error
	lastReason  string
	sawApproval bool
	restart     bool
	fault       error

	// numbering is the runner numbering gate. helloHeld fences runner appends from the Hello
	// sample until durable reconciliation or the end of the attempt. prepared records that
	// inherited receipts are sealed at the earlier run's boundary.
	numbering sync.Mutex
	helloHeld bool
	prepared  bool
	// priority is the approved stream whose next numbered fresh report is its inventory.
	priority *approvedReports
	// inventoried says that this process numbered its first AgentStarts. Until then the reports of
	// a kept start wait, because the server adopts a kept start into this process's run from it.
	inventoried atomic.Bool
	// keptStart is the runner's KeptStart.
	keptStart func(start string) (kept, alive bool)
	// removed says that the server verified that it no longer knows the machine. The runner then
	// ends every agent instead of leaving them to their keepers.
	removed bool
}

func (r *runnerRun) startRunner() error {
	r.holdNumbering()
	r.runnerFault = make(chan error, 1)
	var err error
	home := r.opts.ScanOptions.Home
	defaultRoot := config.DefaultSettings(home).RepositoriesFolder
	configured := filepath.Clean(r.opts.Settings.RepositoriesFolder)
	root := r.opts.Settings.RepositoriesFolder
	switch configured {
	case defaultRoot:
		root = prepareRepositoryRoot(configured, 0o755)
	case r.opts.Folder.Paths().Repositories:
		root = prepareRepositoryRoot(configured, 0o700)
	}
	runtime := agents.Runtime{
		MachineID: r.opts.Server.MachineID,
		RunID:     r.announcement.id, Emit: r.emitKept, SpaceAvailable: r.store.spaceAvailable,
		Workspace: root, KeeperTaken: r.store,
		Previews: r.opts.Previews,
	}
	if r.opts.Calls != nil {
		runtime.Instructions = startInstructions{r.opts.Calls}
		runtime.Tools = r.opts.Calls
	}
	r.runner, err = r.opts.NewRunner(r.ctx, runtime)
	if err != nil || r.runner == nil {
		return errRunnerLifecycle
	}
	r.keptStart = r.runner.KeptStart
	r.store.setKeptStarts(func(start string) bool {
		kept, alive := r.keptStart(start)
		return kept && alive
	})
	if linkRevision >= 3 {
		r.reports.repositoryRoot = root
		var initRepository func(context.Context, *os.File) error
		if r.opts.RunnerHelper != "" {
			initRepository = func(ctx context.Context, dir *os.File) error {
				return folders.RunRepositoryInit(ctx, r.opts.RunnerHelper, dir)
			}
		}
		r.commands.setRunnerCommands(runnerCommandOptions{
			admit: r.admitAgentCommand, describe: r.runner.Describe, repositoryRoot: root,
			initRepository: initRepository, checkpoint: r.opts.RunnerCheckpoint, signIns: r.runner,
			fetch:      r.fetchMessageFiles,
			agentLimit: r.runner.SetAgentLimit,
			previews:   r.opts.Previews,
			labels:     r.opts.Labels,
			actions:    r.opts.Actions,
		})
		r.commands.required = r.appendRunnerRequired
		r.opts.Previews.Bind(r.ctx, previews.Emit(r.appendRunnerRequired))
		r.opts.Actions.Bind(r.ctx, actions.Emit(r.appendRunnerRequired))
	}
	if err := r.runner.RecoverDescriptions(r.ctx); err != nil {
		return err
	}
	if err := r.runner.Recover(r.ctx); err != nil {
		// An earlier agent of this machine whose supervisor is gone still runs. The runner names it
		// in one line and exits, and the agent's folder stays held.
		var running *agents.EarlierAgentRunning
		if errors.As(err, &running) {
			r.logger.Error("earlier_agent_running", "message", running.Error(),
				"agent_id", running.AgentID, "start_id", running.StartID, "process_group", running.Group)
		}
		return err
	}
	if checkpoint := r.opts.RunnerCheckpoint; checkpoint != nil {
		return checkpoint(r.ctx, "before-first-dial", "", "", 0)
	}
	return nil
}

var errRunnerLifecycle = errors.New("link: agent runner failed")

func runnerFailure(logger *slog.Logger, event string) (RunOutcome, error) {
	logger.Error(event, "code", "runner_failed")
	return RunStopped, errRunnerLifecycle
}

// runnerStopFailure reports a failed runner shutdown together with the store's fault of the same
// stop, so the log names both (issue 1792). A history fault keeps its recovery stop, because a
// restart cannot repair the history; any other store fault joins the runner's error.
func runnerStopFailure(logger *slog.Logger, storeErr error) (RunOutcome, error) {
	outcome, err := runnerFailure(logger, "runner_stop_failed")
	if storeErr == nil {
		return outcome, err
	}
	storeOutcome, storeStop := stopForStore(logger, storeErr)
	if storeOutcome == RunRecoveryStop {
		return storeOutcome, nil
	}
	return outcome, errors.Join(err, storeStop)
}

func (r *runnerRun) shutdownRunner() error {
	if r.runner == nil {
		return nil
	}
	ctx := context.WithoutCancel(r.ctx)
	if r.removed {
		return errors.Join(r.runner.EndAgents(ctx), r.runner.RecoverDescriptions(ctx))
	}
	return errors.Join(r.runner.Shutdown(ctx), r.runner.RecoverDescriptions(ctx))
}

// isVerifiedRemoval reports a refusal of the server, after the machine proved its key, that says
// the server no longer knows the machine.
func isVerifiedRemoval(err error) bool {
	var refusal terminalRefusal
	return errors.As(err, &refusal) && refusal.fromWire && refusal.Code == "unknown_machine"
}

// admitAgentCommand admits a command of the runner. A command of an agent first gets its start
// written into its receipt, so that a later process can hand it to the start's keeper again.
func (r *runnerRun) admitAgentCommand(cmd *linkv1.Command, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
	if start := agentCommandStart(cmd); start != "" {
		if err := r.store.markAgentCommand(cmd.GetId(), start); err != nil {
			return nil, err
		}
	}
	return r.runner.Admit(cmd, canStart)
}

// agentCommandStart returns the start of a command that a keeper runs, or "". The runner names
// it, so that every command that a keeper runs, such as AnswerRequest, has its start written. A
// StartAgent's start is its own identifier: a later process whose recovery attached that start's
// keeper hands the StartAgent to the runner again, which answers it when the keeper's AgentStarted
// is numbered, instead of answering it as interrupted (finding M1 of the conformance review of
// full survival).
func agentCommandStart(cmd *linkv1.Command) string {
	if cmd.GetStartAgent() != nil {
		return cmd.GetId()
	}
	return agents.KeptCommandStart(cmd)
}

// emitKept numbers a report of the runner. A report of a start whose keeper this process attached
// in its recovery carries this process's run, so it waits until the process numbered its first
// AgentStarts, which names the start as kept. The runner then tries again on the space broadcast.
func (r *runnerRun) emitKept(ctx context.Context, event *linkv1.Event) (uint64, error) {
	if !r.inventoried.Load() {
		if start := reportStart(event); start != "" {
			if kept, _ := r.keptStart(start); kept {
				return 0, nil
			}
		}
	}
	return r.emitRunner(ctx, event)
}

// reportStart returns the start that a report of an agent names in its field start_id, or "".
func reportStart(event *linkv1.Event) string {
	message := event.ProtoReflect()
	field := message.WhichOneof(message.Descriptor().Oneofs().ByName("report"))
	if field == nil || field.Message() == nil {
		return ""
	}
	report := message.Get(field).Message()
	start := report.Descriptor().Fields().ByName("start_id")
	if start == nil || start.Kind() != protoreflect.StringKind || start.IsList() {
		return ""
	}
	return report.Get(start).String()
}

// inventoryNumbered records that this process numbered its first AgentStarts, and wakes the
// reports of kept starts that waited for it.
func (r *runnerRun) inventoryNumbered() {
	if !r.inventoried.Swap(true) {
		if r.runner != nil {
			r.runner.InventoryNumbered()
		}
		r.store.notifySpace()
	}
}

func (r *runnerRun) attempt(ctx context.Context, welcomed func()) error {
	defer r.releaseNumbering()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	client, retire, err := newRunLinkClient(r.opts.Server)
	if err != nil {
		if r.ctx.Err() == nil {
			r.reportFailure("transport_setup")
		}
		return errStream
	}
	if retire != nil {
		retire = sync.OnceFunc(retire)
		defer retire()
	}
	if r.commands != nil && r.commands.required == nil {
		// Every required action report numbers through the fenced emitter of this run.
		r.commands.required = r.appendRequiredEvent
	}
	r.holdNumbering()
	bounds := r.store.historyBounds()
	s, err := openSessionWithRevisionFence(ctx, client, r.opts.Server, r.opts.Credential, r.announcement, bounds, r.store.fenceWrites)
	if err != nil {
		var offer *updateOffer
		if errors.As(err, &offer) {
			// The download has its own limit. The limit of a connection attempt is too short for it
			// on a busy machine or a slow network.
			if err := offer.runner.install(r.ctx, r.opts.Server, offer.digest); err != nil {
				if r.ctx.Err() == nil {
					r.reportFailure("runner_update_failed")
				}
				return err
			}
			r.restart = true
			r.cancel()
			return err
		}
		if !isRevisionRefusal(err) && r.ctx.Err() == nil {
			r.reportFailure(linkFailureCode(err))
		}
		return err
	}
	defer s.close()
	mark := s.welcome.GetLastEventNumber()
	if mark < bounds.acknowledged || mark > math.MaxInt64 {
		if r.ctx.Err() == nil {
			r.reportFailure(linkFailureCode(errInvalidWelcome))
		}
		return errInvalidWelcome
	}
	token := s.welcome.GetConnectionToken()
	r.opts.Filter.AddSecrets(token)
	welcomed()
	r.opts.Calls.setToken(token)

	live := &liveSession{run: r}
	r.live = live
	restart, err := live.serve(ctx, s, retire, bounds)
	r.opts.Calls.dropToken(token)
	r.commands.setSession(nil)
	r.live = nil

	var local storeFault
	switch {
	case errors.As(err, &local):
		if r.fault == nil {
			r.stopLocal(local.err)
		}
	case isRevisionRefusal(err):
		// The supervisor returns the verified refusal to Run.
	case errors.Is(err, errTokenRenewal):
		// Nothing failed. The supervisor dials again at once, and the next Welcome holds a token.
	case restart:
		r.restart = true
		r.cancel()
	case r.ctx.Err() == nil:
		r.reportFailure(linkFailureCode(err))
		var refusal terminalRefusal
		if r.sawApproval && !errors.As(err, &refusal) {
			if err := r.startOutage(); err != nil {
				r.stopLocal(err)
			}
		}
	}
	if err != nil {
		return streamEnd{error: err, at: live.ended}
	}
	return err
}

func (r *runnerRun) reconcileWelcome(ctx context.Context, mark uint64, announced historyBounds) (*replay, error) {
	retireCaptures := mark > announced.last
	if retireCaptures {
		r.reports.mu.Lock()
	}
	cursor, err := r.reconcileHistory(ctx, mark)
	if retireCaptures {
		if err == nil {
			r.reports.retireCaptures()
			if scan := r.commands.active; scan != nil {
				scan.cancel()
			}
		} else if recoveryStoreCode(err) != "" {
			// Fence a publisher parked on the report lock before releasing it.
			r.store.fenceWrites()
		}
		r.reports.mu.Unlock()
		if err == nil {
			_, _, err = r.commands.settleScan(r.commands.stopScan())
		}
	}
	return cursor, err
}

func (r *runnerRun) reconcileHistory(ctx context.Context, mark uint64) (*replay, error) {
	if mark > r.store.historyBounds().last {
		var inheritedThrough *uint64
		if !r.prepared {
			boundary := r.announcement.firstEventNumber - 1
			inheritedThrough = &boundary
		}
		adopted, err := r.store.adoptWelcomeMark(ctx, mark, r.opts.Filter, inheritedThrough)
		if err != nil {
			return nil, err
		}
		if adopted {
			r.prepared = true
			return &replay{store: r.store, filter: r.opts.Filter, ceiling: mark}, nil
		}
	}
	cursor, err := newReplayWithFilter(r.store, mark, r.opts.Filter)
	if err != nil {
		return nil, err
	}
	if !r.prepared {
		if err := r.store.prepareRun(); err != nil {
			return nil, err
		}
		r.prepared = true
	}
	return cursor, nil
}

func (r *runnerRun) stopLocal(err error) {
	if recoveryStoreCode(err) != "" {
		r.store.fenceWrites()
	}
	r.fault = err
	r.cancel()
}

func (r *runnerRun) appendReport(ctx context.Context, payload []byte) (uint64, error) {
	event, err := decodeReportCandidate(payload)
	if err != nil {
		return 0, errInvalidReport
	}
	return r.appendEvent(ctx, event)
}

func (r *runnerRun) appendEvent(ctx context.Context, event *linkv1.Event) (uint64, error) {
	if r.runner != nil && linkRevision >= 3 {
		if err := r.opts.Filter.Refresh(); err != nil {
			return 0, ErrOutboxFull
		}
		r.numbering.Lock()
		defer r.numbering.Unlock()
		if r.priority != nil {
			return 0, ErrOutboxFull
		}
		number, err := r.appendScreenedReport(ctx, event)
		if errors.Is(err, ErrCredentialScreening) {
			return 0, ErrOutboxFull
		}
		return number, err
	}
	return r.store.appendFilteredReport(ctx, r.opts.Filter, event)
}

func (r *runnerRun) captureFacts() error {
	err := r.reports.captureFacts()
	if errors.Is(err, errReadFacts) {
		return nil
	}
	return err
}

func (r *runnerRun) startOutage() error {
	if err := r.captureFacts(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan error, 1)
	ticks := time.NewTicker(reportInterval)
	go func() {
		defer ticks.Stop()
		err := r.watchOutage(ctx, ticks.C)
		if err != nil {
			if recoveryStoreCode(err) != "" {
				r.store.fenceWrites()
			}
			r.cancel()
		}
		done <- err
	}()
	r.endOutage = func() error {
		cancel()
		return <-done
	}
	return nil
}

func (r *runnerRun) watchOutage(ctx context.Context, ticks <-chan time.Time) error {
	for ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-ticks:
			if r.runner != nil && linkRevision >= 3 {
				r.store.notifySpace()
			}
			if err := r.captureFacts(); err != nil {
				return err
			}
		case completion := <-r.commands.completions():
			if err := r.commands.finishScan(ctx, completion); err != nil {
				return err
			}
		case completion := <-r.commands.folderCompleted:
			err := r.commands.finishFolder(r.ctx, completion)
			if errors.Is(err, ErrInvalidCommand) {
				r.logger.Warn("link_disconnected", "code", linkFailureCode(err))
			} else if err != nil {
				return err
			}
		case completion := <-r.commands.runnerCompletions():
			if err := r.commands.finishRunner(r.ctx, completion); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *runnerRun) stopOutage() error {
	if r.endOutage == nil {
		return nil
	}
	err := r.endOutage()
	r.endOutage = nil
	return err
}

func (r *runnerRun) queueResult(ctx context.Context, _ *session, result *linkv1.CommandResult) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(r.live.results) >= maxPendingReplies {
		return errStream
	}
	r.live.results = append(r.live.results, result)
	return nil
}

func (r *runnerRun) reportFailure(code string) {
	if r.lastReason == code {
		return
	}
	r.lastReason = code
	switch code {
	case "unknown_machine":
		r.logger.Warn("link_refused", "code", code, "message", "Enroll this machine again.")
	case "link_revision_mismatch", "invalid_welcome_revision":
		r.logger.Warn("link_refused", "code", code, "message", "Install a compatible runner using the saved state.")
	case "server_key_mismatch", "certificate_key_mismatch":
		r.logger.Warn("link_refused", "code", code, "message", "Check the server key and enroll again if it changed.")
	case "aborted":
		r.logger.Warn("link_disconnected", "code", code, "message", "Check for another runner process using this enrollment.")
	default:
		r.logger.Warn("link_disconnected", "code", code)
	}
}

func linkFailureCode(err error) string {
	var refusal terminalRefusal
	var status *connect.Error
	switch {
	case errors.As(err, &refusal):
		if refusal.fromWire {
			return refusal.Code
		}
		return "invalid_welcome_revision"
	case errors.Is(err, errServerKeyMismatch):
		return "server_key_mismatch"
	case errors.Is(err, transport.ErrCertificateKeyMismatch):
		return "certificate_key_mismatch"
	case errors.Is(err, errEventGap):
		return "event_gap"
	case errors.Is(err, errSilentStream):
		return "server_silent"
	case errors.Is(err, errReceiveQueueFull):
		return "receive_queue_full"
	case errors.Is(err, errInvalidChallenge), errors.Is(err, errInvalidWelcome), errors.Is(err, errInvalidFrame), errors.Is(err, ErrInvalidCommand):
		return "invalid_frame"
	case errors.Is(err, errInvalidCredentials):
		return "invalid_credentials"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "deadline_exceeded"
	case errors.Is(err, io.EOF):
		return "stream_closed"
	case errors.As(err, &status):
		return status.Code().String()
	default:
		return "stream_failed"
	}
}

type storeFault struct{ err error }

func (storeFault) Error() string { return "link: runner.db operation failed" }

func recoveryStoreCode(err error) string {
	switch {
	case errors.Is(err, ErrStoreDamaged), errors.Is(err, ErrStoreMissing):
		return "store_failed"
	default:
		return ""
	}
}

func stopForStore(logger *slog.Logger, err error) (RunOutcome, error) {
	if code := recoveryStoreCode(err); code != "" {
		logger.Error("link_stopped", "code", code, "message", "Restore the original runner.db history or remove this machine and enroll again with fresh state.")
		return RunRecoveryStop, nil
	}
	if errors.Is(err, ErrSequenceExhausted) {
		logger.Error("link_stopped", "code", "sequence_exhausted", "message", "An owner must decide how to recover this machine's saved events before restarting.")
		return RunStopped, nil
	}
	if errors.Is(err, ErrStoreUnsafe) {
		// The runner command uses this error to stop service restarts until the file is repaired.
		logger.Error("link_stopped", "code", "store_unsafe", "message", "runner.db must be a regular file of this user that no other account can read or write (mode 0600).")
		return RunStopped, fmt.Errorf("%s: %w", state.StoreFile, ErrStoreUnsafe)
	}

	logger.Error("link_stopped", "code", "store_failed", "message", "Could not use runner.db.")
	// Keep the public store errors while dropping underlying paths and details.
	for _, known := range []error{ErrStoreFailed, ErrStoreUnsafe, ErrStoreClosed, state.ErrStoreOpen, state.ErrFolderClosed} {
		if errors.Is(err, known) {
			return RunStopped, fmt.Errorf("%s: %w", state.StoreFile, known)
		}
	}
	return RunStopped, fmt.Errorf("%s: %w", state.StoreFile, ErrStoreFailed)
}

type liveSession struct {
	diagnostic diagnostics.Request
	run        *runnerRun
	replay     *replay
	results    []*linkv1.CommandResult
	ended      time.Time
}

type streamReply struct {
	frame      *linkv1.OpenResponse
	err        error
	ackCeiling uint64
	receivedAt time.Time
}

func (l *liveSession) approved() bool {
	return l.run.commands.state.GetApproval() == linkv1.Approval_APPROVAL_APPROVED
}

func (l *liveSession) serve(ctx context.Context, s *session, retire func(), announced historyBounds) (restart bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	wire := runSessionIO{send: s.send, receive: s.receive}
	if wrapRunSessionIO != nil {
		wire = wrapRunSessionIO(ctx, s, wire)
	}

	var workers sync.WaitGroup
	var fresh *approvedReports
	var cancelReports context.CancelFunc
	replaceOnApproval := false
	// renewing ends a stream that was approved after a Welcome without a token, once a call
	// beside the stream waits for one. It closes the request side as a restart does, sends
	// what is queued first, and then the runner dials again instead of restarting.
	renewing := false
	reportFailed := make(chan error, 1)
	var sendErr error
	var timingMu sync.Mutex
	deadline := s.welcomedAt.Add(streamSilence)
	handedThrough := s.welcome.GetLastEventNumber()
	ackedThrough := handedThrough
	var transportEnded time.Time
	var receiveStop error
	var silence *time.Timer
	timingMu.Lock()
	silence = time.AfterFunc(time.Until(deadline), func() {
		timingMu.Lock()
		defer timingMu.Unlock()
		if ctx.Err() != nil || !transportEnded.IsZero() {
			return
		}
		if remaining := time.Until(deadline); remaining > 0 {
			silence.Reset(remaining)
			return
		}
		transportEnded, receiveStop = deadline, errSilentStream
		cancel()
		s.cancel()
	})
	timingMu.Unlock()

	defer func() {
		var local storeFault
		localFault := errors.As(err, &local)
		recovering := localFault && recoveryStoreCode(local.err) != ""
		interrupted := localFault && errors.Is(local.err, errFolderReportInterrupted)
		if recovering {
			l.run.stopLocal(local.err)
		} else if isRevisionRefusal(err) {
			l.run.store.fenceWrites()
		}
		if renewing && restart {
			// The stream ended for a token. The runner dials again and does not restart.
			restart = false
			if !localFault && !isRevisionRefusal(err) {
				err = errTokenRenewal
			}
		}
		if fresh != nil {
			l.run.retireApprovedReports(fresh)
		}
		if l.ended.IsZero() {
			l.ended = time.Now()
		}
		timingMu.Lock()
		if !transportEnded.IsZero() && transportEnded.Before(l.ended) {
			l.ended = transportEnded
		}
		if receiveStop != nil && errors.Is(err, context.Canceled) {
			err = receiveStop
			if receiveStop == errSilentStream && sendErr != nil {
				err = sendErr
			}
		}
		cancel()
		silence.Stop()
		timingMu.Unlock()
		if restart && retire != nil {
			// Close the connection before joining workers because the peer
			// can leave a transport write blocked after request cancellation.
			s.cancel()
			retire()
		}
		_ = s.close()
		workers.Wait()
		s.welcome.ConnectionToken = ""
		select {
		case reportErr := <-reportFailed:
			if !recovering && !interrupted && !isRevisionRefusal(err) {
				err = storeFault{reportErr}
			}
		default:
		}
	}()

	send := make(chan *linkv1.OpenRequest, 1)
	sent := make(chan error, 1)
	replies := make(chan streamReply, maxPendingFrames)
	workers.Go(func() {
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
				return
			case frame := <-send:
				err := wire.send(frame)
				sent <- err
				if err != nil {
					return
				}
			}
		}
	})
	workers.Go(func() {
		for ctx.Err() == nil {
			frame, err := wire.receive()
			receivedAt := time.Now()
			// Account for the frame before handing it to the owner, who may
			// be blocked on a local read or write.
			timingMu.Lock()
			if ctx.Err() != nil || !receivedAt.Before(deadline) {
				timingMu.Unlock()
				return
			}
			if err != nil {
				transportEnded = receivedAt
				timingMu.Unlock()
				// Preserve a terminal reply behind the queued frames.
				select {
				case replies <- streamReply{err: err}:
				case <-ctx.Done():
				}
				return
			}
			deadline = receivedAt.Add(streamSilence)
			select {
			case replies <- streamReply{frame: frame, ackCeiling: handedThrough, receivedAt: receivedAt}:
			default:
				transportEnded, receiveStop = receivedAt, errReceiveQueueFull
				cancel()
				s.cancel()
			}
			timingMu.Unlock()
		}
	})

	if err := l.run.stopOutage(); err != nil {
		return false, storeFault{err}
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	cursor, err := l.run.reconcileWelcome(ctx, handedThrough, announced)
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, ctx.Err()) {
			return false, ctx.Err()
		}
		return false, storeFault{err}
	}
	l.run.releaseNumbering()
	if l.run.opts.AfterHistoryAdoption != nil {
		l.run.opts.AfterHistoryAdoption(ctx)
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	l.replay = cursor
	if l.run.lastReason != "" {
		l.run.logger.Info("link_recovered")
		l.run.lastReason = ""
	}
	l.run.commands.setSession(s)

	// Session backups require Agents. Both Agents and Preview use the service stream.
	var stopService, stopBackups context.CancelFunc
	var serviceHasAgents bool
	syncCalls := func() {
		agents, _, previews, _ := l.run.commands.machineRoles()
		token := s.welcome.GetConnectionToken()
		live := l.approved() && token != ""
		// Reopen when Agents changes to retire agent calls and refresh the
		// Git remote capability advertised at stream startup.
		if stopService != nil && (!live || !agents && !previews || agents != serviceHasAgents) {
			stopService()
			stopService = nil
		}
		if live && (agents || previews) && stopService == nil && l.run.opts.Serve != nil {
			serviceHasAgents = agents
			serviceCtx, stop := context.WithCancel(ctx)
			stopService = stop
			workers.Go(func() { l.run.runServiceStream(serviceCtx, token) })
		}
		if !live || !agents {
			if stopBackups != nil {
				stopBackups()
				stopBackups = nil
			}
		} else if stopBackups == nil && l.run.opts.Calls != nil {
			backupCtx, stop := context.WithCancel(ctx)
			stopBackups = stop
			workers.Go(func() { l.run.opts.Calls.backUpSessions(backupCtx, l.run.opts.Folder.Paths().Dir, l.run.logger) })
		}
	}
	syncCalls()

	freshReports := func() {
		l.run.sawApproval = true
		scanCtx, stop := context.WithCancel(ctx)
		cancelReports = stop
		var generation *approvedReports
		if l.run.runner != nil && linkRevision >= 3 {
			generation = &approvedReports{ctx: scanCtx, cancel: stop}
			fresh = generation
		}
		workers.Go(func() {
			defer stop()
			var err error
			if generation != nil {
				err = l.run.publishApprovedReports(generation)
				if err == nil {
					// The generation's AgentStarts is numbered.
					l.run.inventoryNumbered()
					// A machine with the role Tests reports its test tools (stage 2, part 11).
					err = l.run.reports.scanTestTools(scanCtx)
				}
			} else {
				err = l.run.captureFacts()
				if err == nil {
					_, err = l.run.reports.scanHarnesses(scanCtx, false)
				}
			}
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				select {
				case reportFailed <- err:
				default:
				}
			}
		})
	}
	if l.approved() {
		freshReports()
	}
	if err := l.run.reports.flush(); err != nil {
		return false, storeFault{err}
	}

	filter := l.run.opts.Filter
	nextBeat := time.Now()
	heartbeats := time.NewTicker(reportInterval)
	defer heartbeats.Stop()
	ready := make(chan struct{})
	close(ready)
	var restartDeadline <-chan time.Time
	requestClosed := false
	tokenWanted := l.run.opts.Calls.tokenWanted()
	beginRenewal := func() {
		if restartDeadline != nil || sendErr != nil || !l.approved() || s.welcome.GetConnectionToken() != "" ||
			!l.run.opts.Calls.waitingForToken() {
			return
		}
		renewing = true
		restartDeadline = time.After(restartSendBudget)
	}

	// held makes a paused retained row eligible for another try. warned records that its pause
	// has the one fixed warning. It resets only when a row advances or the stream ends.
	busy, haveEvents, held, warned := false, true, false, false
	canSendEvent := func() bool {
		retained := handedThrough+1 < l.run.announcement.firstEventNumber
		return (l.approved() || retained) && haveEvents && handedThrough-ackedThrough < maxUnackedEvents
	}
	sendEvent := func(event *linkv1.Event) {
		l.run.opts.Diagnostics.Event(event)
		folderRefusalForServer(event, s.welcome.GetMissingFolderRefusal())
		modelRefusalForServer(event, s.welcome.GetModelAttemptRefusals())
		timingMu.Lock()
		send <- &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Event{Event: event}}
		handedThrough = event.GetNumber()
		timingMu.Unlock()
	}
	handle := func(reply streamReply) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if reply.err != nil {
			return reply.err
		}
		if sendErr != nil || restartDeadline != nil {
			return nil
		}
		// A queued acknowledgement can only cover handoffs made before it arrived.
		ack := reply.frame.GetEventAck()
		if ack != nil && ack.GetThrough() > reply.ackCeiling {
			l.ended = reply.receivedAt
			return errInvalidFrame
		}
		wasApproved := l.approved()
		// Serialize a standing update with numbering so an obsolete approval cannot commit a snapshot.
		if fresh != nil && reply.frame.GetCommand().GetSetState() != nil {
			l.run.numbering.Lock()
			defer l.run.numbering.Unlock()
		}
		restart, err := l.receive(reply.frame)
		if err != nil {
			l.ended = reply.receivedAt
			return err
		}
		if reply.frame.GetCommand().GetSetState() != nil {
			syncCalls()
		}
		if ack != nil {
			ackedThrough = max(ackedThrough, ack.GetThrough())
			if err := l.run.reports.flush(); err != nil {
				return storeFault{err}
			}
		}
		if restart {
			restartDeadline = time.After(restartSendBudget)
		}
		if !wasApproved && l.approved() {
			if replaceOnApproval {
				return errStream
			}
			// The next stream sends the fresh reports when this one ends for a token.
			if beginRenewal(); !renewing {
				freshReports()
			}
		}
		if wasApproved && !l.approved() && cancelReports != nil {
			cancelReports()
			cancelReports = nil
			if fresh != nil {
				replaceOnApproval = fresh.numbered
				l.run.clearInventoryPriority(fresh)
				fresh = nil
			}
		}
		return nil
	}
	for ctx.Err() == nil {
		restarting := restartDeadline != nil
		if restarting && !busy && len(l.results) == 0 && !requestClosed {
			// Send hands bytes to the local request pipe. Close the request
			// side and let the peer finish before canceling, within the same
			// restart deadline.
			if err := s.closeRequest(); err != nil {
				return true, nil
			}
			requestClosed = true
		}
		var dispatch <-chan struct{}
		if !busy && sendErr == nil && (len(l.results) != 0 ||
			!restarting && (!time.Now().Before(nextBeat) || canSendEvent())) {
			dispatch = ready
		}
		select {
		case <-ctx.Done():
			return restarting, ctx.Err()
		case <-restartDeadline:
			return true, nil
		case <-heartbeats.C:
			if l.run.runner != nil && linkRevision >= 3 {
				l.run.store.notifySpace()
			}
			// A held retained event is checked again at each heartbeat.
			if held {
				held, haveEvents = false, true
			}
		case <-l.run.store.Changed():
			haveEvents = true
		case <-tokenWanted:
			beginRenewal()
		case err := <-reportFailed:
			return false, storeFault{err}
		case completion := <-l.run.commands.completions():
			if err := l.run.commands.finishScan(l.run.ctx, completion); err != nil {
				return false, commandError(err)
			}
		case completion := <-l.run.commands.folderCompleted:
			if err := l.run.commands.finishFolder(l.run.ctx, completion); err != nil {
				return false, commandError(err)
			}
		case completion := <-l.run.commands.runnerCompletions():
			if err := l.run.commands.finishRunner(l.run.ctx, completion); err != nil {
				return false, commandError(err)
			}
		case err := <-sent:
			busy = false
			if err != nil {
				if restarting {
					return true, nil
				}
				// A peer may have ended the RPC with a refusal. Close the
				// request and give the receiver the rest of its silence budget.
				sendErr = err
				_ = s.closeRequest()
			}
		case reply := <-replies:
			if err := handle(reply); err != nil {
				return restarting, err
			}
		case <-dispatch:
			// Give an already received command or refusal a turn before
			// handing another event to the sender.
			select {
			case reply := <-replies:
				if err := handle(reply); err != nil {
					return restarting, err
				}
			default:
			}
			now := time.Now()
			switch {
			case len(l.results) != 0:
				result := l.results[0]
				unlock := filter.lockSecrets()
				if filter.containsSecret(result.GetCommandId()) {
					unlock()
					return false, errInvalidFrame
				}
				l.run.opts.Diagnostics.Result(result)
				send <- &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_CommandResult{CommandResult: result}}
				unlock()
				l.results[0] = nil
				l.results = l.results[1:]
			case restartDeadline != nil:
				continue
			case !now.Before(nextBeat):
				beat := l.run.reports.heartbeat(l.approved())
				beat.Diagnostic = l.diagnostic.Sample(l.approved(), l.replay.ceiling, warned)
				unlock := filter.lockSecrets()
				if filter != nil && filter.refreshErr == nil {
					l.run.opts.Diagnostics.Attach(beat.Diagnostic, filter.containsSecret)
				}
				nextBeat = nextBeat.Add((time.Since(nextBeat)/reportInterval + 1) * reportInterval)
				send <- &linkv1.OpenRequest{Kind: &linkv1.OpenRequest_Heartbeat{Heartbeat: beat}}
				unlock()
			case canSendEvent():
				event, err := cursor.next(sendEvent)
				if errors.Is(err, errReplayHeld) {
					// Keep the number and bytes. Screening or an authoritative mark unblocks it.
					if !warned {
						l.run.logger.Warn("link_event_held", "code", "credential_screening")
						warned = true
					}
					held, haveEvents = true, false
					continue
				}
				if err != nil {
					return false, storeFault{err}
				}
				if event == nil {
					haveEvents = false
					continue
				}
				warned = false
			default:
				continue
			}
			busy = true
		}
	}
	return restartDeadline != nil, ctx.Err()
}

func (l *liveSession) receive(frame *linkv1.OpenResponse) (bool, error) {
	switch msg := frame.GetKind().(type) {
	case *linkv1.OpenResponse_HeartbeatAck:
		if msg.HeartbeatAck != nil {
			generation := msg.HeartbeatAck.DiagnosticGeneration
			if !l.approved() {
				generation = 0
			}
			l.diagnostic = diagnostics.Request(generation)
			l.run.opts.Diagnostics.Request(generation)
			return false, nil
		}
	case *linkv1.OpenResponse_EventAck:
		if msg.EventAck != nil {
			if err := l.replay.ack(msg.EventAck.GetThrough()); err != nil {
				if errors.Is(err, ErrAckAhead) {
					return false, errInvalidFrame
				}
				return false, storeFault{err}
			}
			return false, nil
		}
	case *linkv1.OpenResponse_Command:
		if l.approved() {
			l.run.opts.Diagnostics.Command(msg.Command)
		}
		restart, err := l.run.commands.handle(l.run.ctx, msg.Command)
		return restart, commandError(err)
	case nil:
		if frame != nil && len(frame.ProtoReflect().GetUnknown()) != 0 {
			return false, nil
		}
	}
	return false, errInvalidFrame
}

func commandError(err error) error {
	switch {
	case err == nil, errors.Is(err, ErrInvalidCommand), errors.Is(err, errScanBusy), errors.Is(err, errFolderBusy),
		errors.Is(err, errCommandWhileWaiting), errors.Is(err, errStream), errors.Is(err, context.Canceled):
		return err
	default:
		return storeFault{err}
	}
}

// Delays of a service stream that ended while the stream of its token lives.
const (
	serveRetryFirst = time.Second
	serveRetryMost  = 30 * time.Second
)

// runServiceStream reopens the service stream while its token and service roles
// remain current. A replacement stream, an invalid token or a refusal ends it.
// Each service stream needs a connection of its own.
func (r *runnerRun) runServiceStream(ctx context.Context, token string) {
	delay := serveRetryFirst
	for ctx.Err() == nil {
		started := time.Now()
		client, retire, err := newRunLinkClient(r.opts.Server)
		if err == nil {
			stream := client.Serve(ctx)
			stream.RequestHeader().Set(linkTokenHeader, token)
			err = r.opts.Serve(ctx, scopedStream{stream, r.commands})
			retire()
		}
		if ctx.Err() != nil {
			return
		}
		switch connect.CodeOf(err) {
		case connect.CodeAborted, connect.CodeUnauthenticated, connect.CodePermissionDenied, connect.CodeUnimplemented:
			r.logger.Info("service_stream_ended", "code", connect.CodeOf(err).String())
			return
		}
		if time.Since(started) > serveRetryMost {
			delay = serveRetryFirst
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(2*delay, serveRetryMost)
	}
}

// startTests gives the reporter the machine's roles, and binds the test runner of a machine with
// the role Tests to the run's required reports (stage 2, part 11). The agent supervisor then reports the
// jobs that a runner before a restart left unfinished as interrupted.
func (r *runnerRun) startTests() {
	r.reports.roles = func() (bool, bool) {
		agents, tests, _, _ := r.commands.machineRoles()
		return agents, tests
	}
	if r.opts.Tests == nil {
		return
	}
	r.commands.tests = r.opts.Tests
	r.reports.tests = r.opts.Tests
	r.opts.Tests.Bind(r.appendRequiredEvent)
}
