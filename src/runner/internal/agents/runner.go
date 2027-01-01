package agents

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentcapacity"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/internal/platform"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/sandbox"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Runtime supplies the producing run and its durable emitter.
type Runtime struct {
	MachineID string
	RunID     string
	Emit      func(context.Context, *linkv1.Event) (uint64, error)
	// SpaceAvailable is the link's space broadcast for Options.SpaceAvailable.
	SpaceAvailable func() <-chan struct{}
	// Workspace and Instructions are the link's values for the Options of the same names.
	Workspace    string
	Instructions StartInstructions
	// Tools is the link's value for Options.Tools.
	Tools ToolCaller
	// KeeperTaken is the link's value for Options.KeeperTaken.
	KeeperTaken KeeperTakenStore
	// Previews is the link's value for Options.Previews.
	Previews FolderPreviews
}

// Options supplies the process, screening and numbering boundaries.
type Options struct {
	MachineID        string
	StateDir         string
	Env              []string
	Limit            int
	HelperExecutable string
	Launch           func(context.Context, string, *linkv1.StartAgent) (adapterLaunch, error)
	// AdapterCacheDir is the private cache of the pinned adapters, used when Launch is nil.
	// A description installs into it; a start only resolves an installed entry.
	// Claude Code's adapter uses the folder itself, and Codex's parts its subfolder "codex".
	AdapterCacheDir string
	StartGuard      func(context.Context, guardSpec) (*guardProcess, error)
	Filter          OutputFilter
	RunID           string
	// Emit tries one append. It calls CommitRelease for cleanup reports.
	Emit           func(context.Context, *linkv1.Event) (uint64, error)
	SpaceAvailable func() <-chan struct{}
	// KeeperTaken keeps the keeper's sequence of each report that Emit numbered, in the same
	// write. Without it, the runner keeps the sequence in a file beside the start's journal.
	KeeperTaken    KeeperTakenStore
	Checkpoint     func(context.Context, string, string, string, uint64) error
	NewCancelTimer func(time.Duration) (<-chan time.Time, func())

	// Refresh reloads screening inputs before checking keys and numbering output.
	Refresh func() error

	// Instructions is the link's caller of GetStartInstructions. A start with an instructions hash
	// fails with instructions missing while it is nil.
	Instructions StartInstructions
	// Tools is the link's caller of CallTool. The runner relays the calls of a start's tool
	// server through it. A call fails while it is nil.
	Tools ToolCaller
	// SignIns is the link's caller of GetSignIn. A start or a description that names a sign-in
	// fails as signed out while it is nil.
	SignIns SignInFetcher
	// SignInStore is the link's caller of PutSignIn, which a sign-in attempt uses
	// (signin_terminal.go). An attempt fails while it is nil.
	SignInStore SignInStore
	// AntigravityImportXDG is the machine's configuration directory for an explicit login import.
	AntigravityImportXDG string
	// StartFiles is the link's caller of GetStartFiles and GetStartSecrets (agent_files.go). A start
	// with a files hash fails as "instructions missing" while it is nil.
	StartFiles     StartFiles
	RestoreSession func(context.Context, string, string, string, string, string) error
	// Isolation is the sandbox of the machine (stage 2, part 12). Every launch of the agent supervisor runs in
	// it, and a start fails while its last probe is not "Works". Nil runs every launch without a
	// sandbox, as the agent supervisor of a keeper does: its launches carry their sandbox from the runner.
	Isolation *Isolation
	// Workspace is the runner's repositories folder. A start with a worktree branch makes its
	// worktree in the folder worktrees inside it.
	Workspace string

	// Previews holds the previews of the machine. The runner stops those in a worktree before it
	// removes the worktree. Nil means that no preview runs.
	Previews FolderPreviews

	// GuardStartupLimit bounds the setup of a guarded start: the guard's launch, the adapter's start and
	// the first report. Zero means the production value of 120 seconds.
	GuardStartupLimit time.Duration

	// Keepers starts every agent in a keeper of its own, which outlives the runner process. The
	// runner attaches to the keepers that live at its recovery, and leaves them at its end.
	Keepers bool
	// Secrets returns the filter's secrets in every form, for the keepers' own filter.
	Secrets func() []string
	// SecretsChanged receives a value when the filter learned a secret. The keepers then get it at once.
	SecretsChanged <-chan struct{}
	// KeeperClientWait is how long a keeper waits without any runner before it ends its agent.
	// Zero means one hour.
	KeeperClientWait time.Duration
	// KeeperLog is the path of the file to which each keeper appends its standard error, where a
	// keeper writes its log, for example the refusal of a start report (issue 1819). It is never the
	// runner's standard error: a keeper outlives its runner, and a parent that reads the runner's
	// output waits until every holder of it closes it. Empty attaches the null device.
	KeeperLog string
	// Logger receives the logs of local agent work and refused launches. Nil writes nothing.
	Logger *slog.Logger

	// keeperCheckout is the folder that a keeper's runner prepared. An agent supervisor with it runs inside a
	// keeper: it opens no folder and makes or removes no worktree.
	keeperCheckout *folders.Reserved
	// A keeper's own state disappears on release. Its repository chat records
	// promotion evidence in the runner's private state alongside other chats.
	promotionStateDir string
	promotionGit      string
	// keepMarker is the runner's marker of the keeper's start, where a keeper's agent supervisor saves the
	// decision to keep the checkout (native_close.go).
	keepMarker      string
	maskAntigravity func(...string)
	// toolsSocket replaces the path of the tools socket inside a keeper, which keeps it short.
	toolsSocket string
	// requestsBefore is the highest request number that an earlier keeper of the keeper's one start
	// reported. The session numbers its requests after it.
	requestsBefore uint64
	// attachmentsRoot replaces the folder of attached files inside a keeper, whose own state folder
	// is the keeper's: it is the runner's (attachments.go).
	attachmentsRoot string
	// terminalRecords replaces the folder of the terminals' records inside a keeper, whose own
	// state folder is the keeper's: it is the runner's (interactive.go).
	terminalRecords string
	// nativeGateLimit replaces how long the permission gate of an interactive start waits for an
	// answer (native_gate.go). Zero means the production limit.
	nativeGateLimit time.Duration
	// nativeReportFault, when set, runs before each report of the hooks of an interactive start
	// (native_gate.go): an error that it returns fails the report. Tests use it to hold a report
	// until its context ends, or to fail it.
	nativeReportFault func(context.Context, *linkv1.Event) error
	// nativeReportWait replaces how long a delivery report waits for space after a hook's receipt
	// (native_inbox.go). Zero means the production wait.
	nativeReportWait time.Duration
	// nativeSteerChecked, when set, runs in a Steer of an interactive start between its check of
	// the running turn and its enqueue. Tests use it to change the turn there.
	nativeSteerChecked func()
}

const (
	actionDone        = linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	actionFailed      = linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	actionExpired     = linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED
	actionInterrupted = linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED

	reasonOther   = linkv1.AgentReportReason_AGENT_REPORT_REASON_OTHER
	reasonStopped = linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED
	reasonExited  = linkv1.AgentReportReason_AGENT_REPORT_REASON_PROCESS_ENDED
	reasonChanged = linkv1.AgentReportReason_AGENT_REPORT_REASON_FOLDER_CHANGED
)

var (
	errRunnerOptions  = errors.New("The agent runner configuration is invalid.")
	errRunnerCommand  = errors.New("The agent command is invalid.")
	errRunnerReport   = errors.New("The agent report could not be saved.")
	errRunnerFull     = errors.New("The agent report is waiting for space.")
	errRunnerBarrier  = errors.New("The agent checkpoint failed.")
	errRunnerStopping = errors.New("The agent runner is stopping.")
)

type action func(context.Context) (linkv1.CommandOutcome, error)

// Runner owns preparation, live sessions and unnumbered release evidence.
type Runner struct {
	opts        Options
	dir         string
	adapter     func(context.Context, bool) (adapterLaunch, error)
	codex       func(context.Context, bool) (adapterLaunch, error)
	openCode    func(context.Context, bool) (adapterLaunch, error)
	cursor      func(context.Context, bool) (adapterLaunch, error)
	antigravity func(context.Context, bool) (adapterLaunch, error)
	ctx         context.Context
	stop        context.CancelFunc

	// Numbering callbacks take this lock after the link's numbering gate.
	// No checkpoint or emitter runs under it.
	mu          sync.Mutex
	leads       map[string]*lead
	claims      checkoutClaims
	tools       toolRelay
	closing     bool
	inventoried bool
	workers     sync.WaitGroup
	done        chan struct{}
	fault       error

	programOnce sync.Once
	programSum  []byte

	// usage holds the account bindings of starts and the rejections that live readings named.
	usage runnerUsage
	// relays is the socket of the usage relays of Codex starts.
	relays usageRelays
	// hooks is the socket of the hooks of interactive starts (native_gate.go).
	hooks nativeHooks
	// signInAttempts holds the sign-in attempts that run (signin_terminal.go).
	signInAttempts signInAttempts
	// natives holds the leads of interactive starts by start, which admission reads without
	// Runner.mu (interactive_session.go).
	natives sync.Map
}

type lead struct {
	agent, id, run string
	// reportTurns holds the turn that made each call of submit_discovery_report, by the identifier of
	// the call, because a later try can reach the runner in another turn. Runner.mu guards it.
	reportTurns map[string]uint64
	promotion   *promotionLedger
	// A promotion waiting for this chat joins the release job even if a
	// keeper handover replaces the connection before the job exists.
	promotionRelease chan struct{}
	held             bool
	record           guardJournal
	// replacedKeeper is the record of the keeper that handed over. Its files go with the release
	// when no keeper of the current build took its place.
	replacedKeeper guardJournal
	// abortHandover ends the preparation of the keeper that takes over. Runner.mu guards it.
	abortHandover context.CancelFunc
	checkout      *folders.Reserved
	// roots are the root commits of the attached folder that the start opened, which its start
	// report carries (issue 2033). A keeper's reopened checkout does not know them.
	roots []string

	preparing   bool
	startDone   chan struct{}
	startNumber chan struct{}
	startAbort  chan struct{}
	// startLost says that the agent may have worked although its AgentStarted is never numbered: its
	// keeper died without naming an end, the runner stopped first, or the report was refused.
	// Runner.mu guards it.
	startLost      bool
	spawnAttempted bool
	spawnCancel    context.CancelFunc
	process        *guardProcess
	session        *acpSession
	agyRestarting  bool
	agyRequest     *linkv1.StartAgent
	haltRead       chan struct{}
	readHalted     bool
	interrupted    bool
	endReason      linkv1.AgentReportReason
	stopLatch      chan struct{}
	release        *releaseJob
	turn           *runnerTurn
	latest         uint64 // Highest thread item admitted as a turn.
	dispatchOrder  uint64 // Highest server dispatch revision admitted for this start.
	// accountRefusal is the adapter diagnostic from the start's account check. Only runStart uses it.
	accountRefusal string
	// preparationRefusal explains a failure before launching the agent.
	// Only runStart uses it.
	preparationRefusal string
	// roleInstructions are the start's composed role instructions, fetched before its session opens,
	// and repositoryText is what the ready folder adds to them.
	roleInstructions, repositoryText string
	// worktree says that the start holds its agent's place and asked for a worktree of its own,
	// which the release removes when it is clean.
	worktree bool
	// Runner.mu guards the start's pending ticket, live secret hash, and set of tools.
	toolTicket      toolKey
	toolTicketUntil time.Time
	toolKey         toolKey
	tools           bool
	toolScope
	turnReports  sync.WaitGroup
	promptWrites sync.WaitGroup

	// keeper is the connection to the start's keeper. kept says that the start's keeper outlived an
	// earlier runner process, and that this process attached it. beforeStart says that the start
	// ends before its AgentStarted was numbered.
	keeper      *keeperLink
	kept        bool
	beforeStart bool
	// textTaken counts the bytes of text that the runner numbered from the start's keeper.
	textTaken uint64
	// relayDone removes the usage relay of a Codex start once its group is gone (usage_relay.go).
	relayDone func()
	// signIn is the harness folder and the token of the start's sign-in, fetched once and kept in
	// memory only (harness_home.go). Runner.mu guards it.
	signIn *harnessSignIn
	// native is the native program of a start in the interactive mode, held instead of an ACP
	// session (interactive_session.go). fence is the start's writer fence, and fenced are the
	// earlier starts of the same agent whose writers the start closes before its own opens.
	native *nativeSession
	fence  uint64
	fenced []*lead
	// keepCheckout says that the start's release keeps its worktree as it is, because a change of
	// run mode stopped it (native_close.go). Runner.mu guards it.
	keepCheckout bool
	// giveBack says that a stop asks for the worktree of a start that was released with its checkout kept.
	giveBack bool
}

type releaseEvidence struct {
	Reason         linkv1.AgentReportReason
	ErrorMessage   string `json:",omitempty"`
	AdapterRefusal string `json:",omitempty"`
	BeforeStart    bool
	Unheld         bool
	Sealed         bool
	// WorktreeRemoved says that the release removed the worktree of the start's agent.
	WorktreeRemoved bool `json:",omitempty"`
}

type releaseJob struct {
	done  chan struct{}
	event *linkv1.Event
	err   error
}

// New opens the private lifecycle directory. Recover proves inherited process exit.
func New(ctx context.Context, opts Options) (*Runner, error) {
	if !filepath.IsAbs(opts.StateDir) || !acpIdentifier(opts.RunID, 128) ||
		opts.Limit < 1 || opts.Limit > agentcapacity.Max || opts.Emit == nil ||
		(opts.AdapterCacheDir != "" && !filepath.IsAbs(opts.AdapterCacheDir)) {
		return nil, errRunnerOptions
	}
	var adapter, codex, cursor, openCode, antigravity func(context.Context, bool) (adapterLaunch, error)
	if opts.Launch == nil && opts.AdapterCacheDir != "" {
		adapter = newAdapterResolver(ctx, filepath.Clean(opts.AdapterCacheDir))
		codex = newCodexResolver(ctx, filepath.Join(filepath.Clean(opts.AdapterCacheDir), codexHarness))
		openCode = newOpenCodeResolver(ctx, filepath.Join(opts.AdapterCacheDir, openCodeHarness))
		cursor = newCursorResolver(ctx, filepath.Join(filepath.Clean(opts.AdapterCacheDir), cursorHarness))
		antigravity = newAntigravityResolver(ctx, filepath.Join(filepath.Clean(opts.AdapterCacheDir), antigravityHarness))
	}
	opts.Env = append([]string(nil), opts.Env...)
	if opts.StartGuard == nil {
		opts.StartGuard = startGuard
	}
	if opts.Isolation != nil {
		// A description, an account read and a sign-in run in the sandbox too (rule 2).
		opts.StartGuard = sandboxStartGuard(opts.Isolation, opts.StartGuard)
	}
	if logger := opts.Logger; logger != nil {
		start := opts.StartGuard
		opts.StartGuard = func(ctx context.Context, spec guardSpec) (*guardProcess, error) {
			process, err := start(ctx, spec)
			if err != nil {
				logger.Warn("Guard launch refused", "journal", filepath.Base(spec.JournalPath), "cause", err)
			}
			return process, err
		}
	}
	if opts.NewCancelTimer == nil {
		opts.NewCancelTimer = func(d time.Duration) (<-chan time.Time, func()) {
			timer := time.NewTimer(d)
			return timer.C, func() { timer.Stop() }
		}
	}
	dir := filepath.Join(opts.StateDir, "runner")
	if err := platform.Mkdir(dir); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, errGuardJournal
	}
	if !isPrivateHarnessFolder(dir) {
		return nil, errGuardJournal
	}
	ctx, cancel := context.WithCancel(ctx)
	r := &Runner{
		opts: opts, dir: dir, adapter: adapter, codex: codex, cursor: cursor, openCode: openCode, antigravity: antigravity, ctx: ctx, stop: cancel, leads: make(map[string]*lead), done: make(chan struct{}),
	}
	if opts.SignIns != nil && opts.keeperCheckout == nil {
		r.opts.SignIns = coordinatedSignIns{source: opts.SignIns, runner: r}
	}
	if opts.Keepers && opts.Secrets != nil {
		r.workers.Go(r.refreshKeeperSecrets)
	}
	if opts.keeperCheckout == nil {
		// The runner's agent supervisor sees every numbered report, also those that its keepers send.
		r.opts.Emit = r.observeUsage(opts.Emit)
	}
	if nativeAgentExecution && opts.keeperCheckout == nil && opts.SignIns != nil && opts.SignInStore != nil {
		// The runner's agent supervisor sends each Codex session that a harness renewed (signin_codex.go).
		r.workers.Go(r.watchCodexSessions)
		r.workers.Go(r.watchClaudeSessions)
		r.workers.Go(r.watchCursorSessions)
		r.workers.Go(r.watchAntigravitySessions)
	}
	return r, nil
}

func (r *Runner) journalPath(id string) string {
	return filepath.Join(r.dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(id))))
}

func newLead(agent, id, run string) *lead {
	return &lead{
		agent: agent, id: id, run: run,
		record:   guardJournal{AgentID: agent, StartID: id, RunID: run},
		haltRead: make(chan struct{}),
	}
}

// Admit reserves preparation and prompt turns before the next command is dispatched.
func (r *Runner) Admit(cmd *linkv1.Command, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error) {
	if r.opts.Keepers && validKeptCommand(cmd) {
		if run, ok := r.admitKept(cmd, canStart); ok {
			return run, nil
		}
	}
	if l := r.nativeLeadOf(cmd); l != nil {
		return r.admitNative(cmd, l, canStart)
	}
	switch cmd.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		return r.admitStart(cmd.GetId(), cmd.GetStartAgent(), canStart)
	case *linkv1.Command_Prompt:
		return r.admitPrompt(cmd.GetPrompt(), canStart)
	case *linkv1.Command_Steer:
		return r.admitSteer(cmd.GetSteer(), canStart)
	case *linkv1.Command_CancelTurn:
		request := cmd.GetCancelTurn()
		if !validTarget(request.GetAgentId(), request.GetStartId()) || request.GetTurn() == 0 {
			return nil, errRunnerCommand
		}
		return r.admitCancel(request, canStart), nil
	case *linkv1.Command_StopAgent:
		request := cmd.GetStopAgent()
		if !validTarget(request.GetAgentId(), request.GetStartId()) {
			return nil, errRunnerCommand
		}
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			return r.stopAgent(ctx, request, canStart)
		}), nil
	case *linkv1.Command_AnswerRequest:
		return r.admitAnswer(cmd.GetAnswerRequest(), canStart)
	case *linkv1.Command_SetLevel:
		return r.admitSetLevel(cmd.GetSetLevel(), canStart)
	case *linkv1.Command_SetChoices:
		return r.admitSetChoices(cmd.GetSetChoices(), canStart)
	case *linkv1.Command_Compact:
		return r.admitCompact(cmd.GetCompact(), canStart)
	case *linkv1.Command_CloseWhenIdle:
		return r.admitCloseWhenIdle(cmd.GetCloseWhenIdle(), canStart)
	default:
		return nil, errRunnerCommand
	}
}

// validKeptCommand checks a command of an agent as Admit checks it.
func validKeptCommand(cmd *linkv1.Command) bool {
	switch action := cmd.GetAction().(type) {
	case *linkv1.Command_Prompt:
		return validTarget(action.Prompt.GetAgentId(), action.Prompt.GetStartId()) && action.Prompt.GetTurn() != 0
	case *linkv1.Command_Steer:
		return validTarget(action.Steer.GetAgentId(), action.Steer.GetStartId())
	case *linkv1.Command_CancelTurn:
		return validTarget(action.CancelTurn.GetAgentId(), action.CancelTurn.GetStartId()) && action.CancelTurn.GetTurn() != 0
	case *linkv1.Command_StopAgent:
		return validTarget(action.StopAgent.GetAgentId(), action.StopAgent.GetStartId())
	case *linkv1.Command_AnswerRequest:
		return validTarget(action.AnswerRequest.GetAgentId(), action.AnswerRequest.GetStartId()) &&
			action.AnswerRequest.GetRequest() != 0 && action.AnswerRequest.GetAnswer() != nil
	case *linkv1.Command_SetLevel:
		return validTarget(action.SetLevel.GetAgentId(), action.SetLevel.GetStartId()) && validLevel(action.SetLevel.GetLevel())
	case *linkv1.Command_SetChoices:
		return validChoices(action.SetChoices)
	case *linkv1.Command_Compact:
		return validCompact(action.Compact)
	case *linkv1.Command_CloseWhenIdle:
		return validTarget(action.CloseWhenIdle.GetAgentId(), action.CloseWhenIdle.GetStartId())
	}
	return false
}

// KeptCommandStart returns the start of a command that a keeper runs, or "". The link writes it
// into the command's receipt before it admits the command, so that a later process can hand the
// command to the same keeper again. It follows validKeptCommand, so a command of an agent that the
// keeper runs is never missing from the link's list.
func KeptCommandStart(cmd *linkv1.Command) string {
	if !validKeptCommand(cmd) {
		return ""
	}
	message := cmd.ProtoReflect()
	field := message.WhichOneof(message.Descriptor().Oneofs().ByName("action"))
	if field == nil || field.Message() == nil {
		return ""
	}
	action := message.Get(field).Message()
	start := action.Descriptor().Fields().ByName("start_id")
	if start == nil || start.Kind() != protoreflect.StringKind || start.IsList() {
		return ""
	}
	return action.Get(start).String()
}

func validTarget(agent, start string) bool {
	return acpIdentifier(agent, 128) && acpIdentifier(start, 128)
}

func allowed(check func() bool) bool { return check == nil || check() }

func (r *Runner) action(run action) action {
	return func(ctx context.Context) (linkv1.CommandOutcome, error) {
		r.mu.Lock()
		if r.closing {
			r.mu.Unlock()
			return actionFailed, errRunnerStopping
		}
		r.workers.Add(1)
		r.mu.Unlock()
		defer r.workers.Done()
		ctx, cancel := context.WithCancel(ctx)
		detach := context.AfterFunc(r.ctx, cancel)
		defer detach()
		defer cancel()
		return run(ctx)
	}
}

func refusedAction(ctx context.Context, check func() bool) (linkv1.CommandOutcome, error) {
	if ctx.Err() != nil {
		return actionFailed, ctx.Err()
	}
	if !allowed(check) {
		return actionExpired, nil
	}
	return actionFailed, nil
}

// Start admits and runs the initial goal.
func (r *Runner) Start(ctx context.Context, id string, request *linkv1.StartAgent, canStart func() bool) (linkv1.CommandOutcome, error) {
	run, err := r.admitStart(id, request, canStart)
	if err != nil {
		return actionFailed, err
	}
	return run(ctx)
}

func (r *Runner) admitStart(id string, request *linkv1.StartAgent, canStart func() bool) (action, error) {
	if request.GetGlobalChat() && !ValidGlobalChatStart(request) {
		return nil, errRunnerCommand
	}
	if request.GetLaunchPolicy() != nil && (r.opts.MachineID == "" || r.opts.MachineID != request.LaunchPolicy.Placement.GetMachineId()) || !validTarget(request.GetAgentId(), id) || !knownHarness(request.GetHarness()) || validateModelPolicy(request) != nil {
		return nil, errRunnerCommand
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing {
		return nil, errRunnerStopping
	}
	if l := r.leads[id]; l != nil && l.kept && l.keeper != nil && l.agent == request.GetAgentId() {
		// The link hands an earlier process's StartAgent to the runner again when this process
		// attached the start's keeper in its recovery.
		if !l.record.matchesChatScope(request) {
			return nil, errRunnerCommand
		}
		return r.keptStartAction(l), nil
	}
	_, exists := r.leads[id]
	_, err := readGuardJournal(r.journalPath(id))
	if exists || err == nil {
		return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
			return refusedAction(ctx, canStart)
		}), nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, errGuardJournal
	}
	fence := request.GetWriterFence()
	if r.opts.keeperCheckout == nil {
		// The runner keeps the highest writer fence of each agent and refuses a lower one.
		if err := r.acceptFence(request.GetAgentId(), fence); errors.Is(err, errInteractiveFence) {
			return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
				return refusedAction(ctx, canStart)
			}), nil
		} else if err != nil {
			return nil, err
		}
	}

	l := newLead(request.AgentId, id, r.opts.RunID)
	if request.GetGlobalChat() {
		l.record.GlobalChatID = request.GetChatId()
		l.record.ArchitectureTools = architectureStart(request)
		l.record.StarterTools = starterStart(request)
	}
	if err := r.keepCheckoutOfStart(l, request); err != nil {
		return nil, err
	}
	l.fence = fence
	l.preparing, l.held = true, true
	l.startDone, l.startNumber, l.startAbort = make(chan struct{}), make(chan struct{}), make(chan struct{})
	// The first turn of a start has the number of the item that opens it. A server that leaves
	// the field empty means the first item of a new agent.
	opening := max(request.GetOpeningTurn(), 1)
	l.turn, l.latest = newRunnerTurn(opening), opening
	l.turn.initial = true
	if resumeWithoutTurn(request) {
		// The resumed session gets no message. The agent's next message opens its next turn.
		l.turn, l.latest = finishedTurn(), 0
	}
	count := 0
	for _, current := range r.leads {
		if current.held {
			if request.GetPromotionSourceAgentId() != "" && current.agent == request.PromotionSourceAgentId &&
				current.agent != l.agent && current.record.SharedClaimAgent != "" && current.record.CheckoutPath == request.ResolvedPath &&
				request.KeepCheckout && request.WorktreeBranch != nil && request.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD &&
				r.opts.keeperCheckout == nil {
				// The preceding stop and this start can be admitted together.
				// Release the source before reusing its slot or restoring any files.
				l.fenced = append(l.fenced, current)
				continue
			}
			if current.agent == l.agent && fence > current.fence && r.opts.keeperCheckout == nil {
				// The earlier writer of the agent's conversation closes before this start opens it.
				l.fenced = append(l.fenced, current)
				continue
			}
			count++
			if current.agent == l.agent {
				l.held = false
			}
		}
	}
	l.held = l.held && count < r.opts.Limit
	l.worktree = l.held && request.WorktreeBranch != nil && r.opts.keeperCheckout == nil
	l.record.Worktree, l.record.SharedClaimAgent = l.worktree, request.GetSharedClaimAgentId()
	r.leads[id] = l
	return r.action(func(ctx context.Context) (linkv1.CommandOutcome, error) {
		return r.runStart(ctx, l, request, canStart)
	}), nil
}

func (r *Runner) runStart(ctx context.Context, l *lead, request *linkv1.StartAgent, canStart func() bool) (linkv1.CommandOutcome, error) {
	defer close(l.startDone)

	// Opening and inspecting a directory can pause. The admission is already visible.
	setupCtx, endSetup := context.WithTimeout(ctx, cmp.Or(r.opts.GuardStartupLimit, guardStartupLimit))
	defer func() { endSetup() }()
	if err := r.closeFenced(setupCtx, l); err != nil {
		return r.finishStartup(ctx, l, reasonOther)
	}
	reason := r.prepareStart(setupCtx, l, request, canStart)
	if reason == linkv1.AgentReportReason_AGENT_REPORT_REASON_UNSPECIFIED {
		return actionExpired, nil
	}
	if reason != startPrepared {
		return r.finishStartupReport(ctx, l, reason, l.preparationRefusal)
	}
	// A start of a covered harness gets its harness folder and the token of its sign-in first, so
	// that the check of its account already uses the sign-in (harness_home.go).
	if reason := r.prepareSignIn(setupCtx, l, request); reason != startPrepared {
		return r.finishStartupReport(ctx, l, reason, l.preparationRefusal)
	}
	// A start that the server bound to an account checks it before its process is launched.
	if reason := r.checkStartAccount(setupCtx, l, request); reason != startPrepared {
		if l.accountRefusal != "" && r.opts.Logger != nil {
			r.opts.Logger.Warn("Agent start refused during the account check",
				"agent", l.agent, "start", l.id, "cause", l.accountRefusal)
		}
		return r.finishStartupReport(ctx, l, reason, l.preparationRefusal)
	}
	if request.ImportRefreshCommit != "" && r.opts.keeperCheckout == nil {
		switch refreshImportWorktree(setupCtx, r.opts.Workspace, l.agent, l.checkout, request, r.opts.StateDir) {
		case importRefreshConflict:
			request = proto.CloneOf(request)
			request.Goal = importRefreshGoal(request.Goal, request.ImportRefreshCommit)
		case importRefreshRefused:
			return r.finishStartupReport(ctx, l, linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, "Studio could not update the import branch. The saved report is still available.")
		}
	}
	if request.GetPromotionSourceAgentId() != "" && r.opts.keeperCheckout == nil {
		if err := completeChatPromotion(setupCtx, r.opts.StateDir, l.checkout.Path, request); err != nil {
			return r.finishStartupReport(ctx, l, linkv1.AgentReportReason_AGENT_REPORT_REASON_WORKTREE_REFUSED, promotionConflictMessage)
		}
	}
	var development devenv.Selection
	if r.opts.Isolation.needsDevelopment(request) {
		var err error
		setupCtx, endSetup, err = prepareOutsideStartupBudget(ctx, setupCtx, endSetup, func(ctx context.Context) error {
			development, err = r.prepareStartDevelopment(ctx, l)
			return err
		})
		if err != nil {
			return r.finishStartupFailure(ctx, l, err)
		}
	}
	r.usage.bindSignIn(l.id, request.GetHarness(), request.GetAccountId(), request.GetSignInId())
	if r.opts.Keepers {
		return r.runKeeperStart(ctx, setupCtx, l, request, development)
	}
	if startToolScope(request).repositoryChat {
		ledger, err := r.opts.startPromotionLedger(setupCtx, l.agent, l.checkout)
		if err != nil {
			return r.finishStartup(ctx, l, reasonOther)
		}
		l.promotion = ledger
	}
	if interactiveStart(request) {
		return r.runInteractive(ctx, setupCtx, l, request, development)
	}
	// The instructions enter the session when it opens, so they are fetched before the guard
	// spawns.
	instructions, err := fetchInstructions(setupCtx, r.opts.Instructions, request, l.id, nil)
	if err != nil {
		return r.finishStartupFailure(ctx, l, err)
	}
	// The repository file of the ready folder follows the instructions when the owner approved its
	// content (stage 2, part 10, rules 30 to 34a). openStart puts the guide to the tools between them,
	// because only then the name of the tool server is known.
	var repositoryFile *linkv1.RepositoryFile
	var repositoryText string
	if !request.GetGlobalChat() {
		var given string
		repositoryFile, given = readRepositoryFile(l.checkout.Dir, request.GetHarness(), request.GetApprovedRepositoryFiles())
		repositoryText = withRepositoryFile(repositorySetupEvidence(l.checkout.Dir, request), given)
	}
	r.mu.Lock()
	l.roleInstructions, l.repositoryText = instructions, repositoryText
	r.mu.Unlock()
	session, choices, err := r.openStart(setupCtx, l, request, development)
	if err != nil {
		return r.finishStartupFailure(ctx, l, err)
	}
	if err := session.setModelPolicy(request); err != nil {
		return r.finishStartupFailure(ctx, l, err)
	}
	observed, err := observeModelPolicy(request, choices)
	if err == nil {
		err = session.checkModelPolicy()
	}
	if err != nil {
		return r.finishStartupFailure(ctx, l, err)
	}
	initial := l.turn
	var reply <-chan linkv1.TurnOutcome
	if !resumeWithoutTurn(request) {
		reply, err = r.writePrompt(setupCtx, l, initial, session, request.Goal, nil)
		if err != nil {
			return r.finishStartupFailure(ctx, l, err)
		}

		select {
		case err = <-initial.proof:
		case <-setupCtx.Done():
			err = setupCtx.Err()
		}
		if err != nil {
			close(l.startAbort)
			return r.finishStartupFailure(ctx, l, err)
		}
	}

	started := &linkv1.AgentStarted{
		AgentId: l.agent, StartId: l.id, RunId: l.run, SessionId: session.id,
		AppliedFilesSha256: request.GetFilesSha256(),
		ModelId:            r.optionalKey(choices.ModelID, 128), EffortId: r.optionalKey(choices.EffortID, 128),
		ModeId: r.optionalKey(choices.ModeID, 128), RepositoryFile: repositoryFile,
		ObservedSelection:      observed,
		SkippedReadOnlyFolders: session.process.skippedReadOnlyFolders,
		CanResumeSession:       session.capabilities.Resume || session.capabilities.Load,
	}
	if l.checkout.Branch != nil {
		started.CheckedOutBranch = r.optionalKey(*l.checkout.Branch, 1024)
	}
	started.RootCommits = l.roots
	if request.WorktreeBranch != nil {
		started.WorktreePath = r.optionalKey(l.checkout.Path, 8192)
	}
	reportToolGuide(started, request, session.setup.toolServer())
	event := &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_AgentStarted{AgentStarted: started}}
	if reply != nil {
		r.mu.Lock()
		r.watchTurnLocked(l, initial, reply)
		r.mu.Unlock()
	}

	err = r.checkpoint(ctx, "before-agent-started-buffered", l, 0)
	var number uint64
	if err == nil {
		number, err = r.emit(ctx, event)
	}
	unreported := false
	if number > 0 {
		if reply != nil {
			// The written goal began the opening turn. Its receipt follows the start's report and
			// comes before the turn's output, as the receipt of a Prompt does (announceMessage).
			_, reportErr := r.reportMessage(ctx, l, initial.number, linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN)
			unreported = reportErr != nil
		}
		close(l.startNumber)
		err = r.checkpoint(ctx, "after-agent-started-buffered", l, number)
	}

	r.mu.Lock()
	l.preparing = false
	beforeStart := number == 0 && l.endReason == 0
	if number == 0 {
		close(l.startAbort)
		r.signalEndLocked(l, reasonOther, true)
	}
	if unreported && l.endReason == 0 {
		// The agent received a goal that the server cannot learn of, so the agent ends.
		r.signalEndLocked(l, reasonOther, true)
	}
	if l.endReason != 0 {
		r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason, BeforeStart: beforeStart})
	} else {
		r.watchSessionLocked(l)
	}
	r.mu.Unlock()
	if err != nil {
		return actionFailed, err
	}
	return actionDone, nil
}

// refusalSentence is the error message of a start that the check of its folder refused.
func refusalSentence(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// startPrepared is internal and is never written to the journal or sent on the link.
const startPrepared linkv1.AgentReportReason = -1

func (r *Runner) prepareStart(ctx context.Context, l *lead, request *linkv1.StartAgent, canStart func() bool) linkv1.AgentReportReason {
	reason := reasonOther
	var checkout *folders.Reserved
	l.preparationRefusal = ""
	r.opts.Isolation.Ensure(ctx)
	probe, _, isolated := r.opts.Isolation.startIsolation(request)
	if request.GetGlobalChat() && r.opts.keeperCheckout != nil {
		// The keeper verifies the sandbox in its handoff and again before guard spawn.
		isolated = true
	}
	switch {
	case !l.held:
	case unknownTool(request) != "":
		l.preparationRefusal = "The client on this machine does not have the tool " + unknownTool(request) + ". Update the client."
	case interactiveRefused(request):
		// An interactive start of an unproven harness or platform fails with "other" (link
		// StartAgent.run_mode).
	case !isolated:
		reason = errIsolationUnavailable.Reason()
		if request.GetHarness() == codexHarness && probe.State == sandbox.StateWorks && probe.Program != "" {
			l.preparationRefusal = "Studio could not verify that Codex can run at this permission level. Choose another machine."
		}
	case r.opts.keeperCheckout != nil:
		// The keeper's runner opened and checked the folder, and keeps its claim.
		checkout = r.opts.keeperCheckout
	case r.opts.Refresh != nil && r.opts.Refresh() != nil:
	case request.GetGlobalChat():
		var err error
		checkout, err = openGlobalScratch(r.opts.StateDir, l.agent, request.GetChatId())
		if err != nil {
			reason = errIsolationUnavailable.Reason()
		}
	case !r.safeKey(request.ResolvedPath, 8192),
		request.FirstCommit != nil && !r.safeKey(*request.FirstCommit, 128):
		reason = reasonChanged
	case request.WorktreeBranch != nil:
		var err error
		checkout, reason, err = openAttachedWorktree(ctx, r.opts.Workspace, l.agent, request)
		l.preparationRefusal = refusalSentence(err)
	default:
		// The folder at the path must be the folder that the start's target names (issue 1718).
		var err error
		checkout, reason, err = openResumedCheckout(ctx, r.opts.Workspace, l.agent, request)
		l.preparationRefusal = refusalSentence(err)
	}
	if checkout != nil && checkout.Branch != nil && !r.safeKey(*checkout.Branch, 1024) {
		_ = checkout.Dir.Close()
		checkout, reason = nil, reasonChanged
	}
	if checkout == nil && reason == reasonChanged {
		r.logFolderRefusal(l, cmp.Or(l.preparationRefusal, "the path, the first commit or the branch is unusable"))
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	closePrepared := func() {
		if checkout != nil {
			if request.GetGlobalChat() && r.opts.keeperCheckout == nil && acpDirectoryMatches(checkout.Dir) {
				removeEmptyChatDir(checkout.Path)
			}
			_ = checkout.Dir.Close()
		}
	}
	if l.endReason != 0 || l.interrupted {
		closePrepared()
		return reasonOther
	}
	if !allowed(canStart) {
		closePrepared()
		delete(r.leads, l.id)
		return 0
	}
	if ctx.Err() != nil {
		closePrepared()
		return startupReason(ctx.Err())
	}
	if checkout == nil {
		if reason == errIsolationUnavailable.Reason() {
			// The refused start never opened its worktree. Leave any earlier checkout alone.
			l.worktree, l.record.Worktree = false, false
		}
		return reason
	}
	device, inode, ok := runnerDirectoryID(checkout.Dir)
	if !ok {
		_ = checkout.Dir.Close()
		r.logFolderRefusal(l, "the identity of the folder is unreadable")
		return reasonChanged
	}
	for _, other := range r.leads {
		if other != l && other.held && other.record.CheckoutPath != "" &&
			(other.record.CheckoutPath == checkout.Path ||
				other.record.Device == device && other.record.Inode == inode) &&
			!r.claims.shares(other.id, l.agent, request.GetSharedClaimAgentId()) {
			_ = checkout.Dir.Close()
			r.logFolderRefusal(l, "another start holds the folder")
			return reasonChanged
		}
	}
	if reason := r.claims.claimFor(l.id, l.agent, request.GetSharedClaimAgentId(), checkout.Path, checkout.Dir); reason != 0 {
		_ = checkout.Dir.Close()
		r.logFolderRefusal(l, "the folder is claimed or is being removed")
		return reason
	}
	l.checkout = checkout
	l.roots = startedRoots(request, checkout)
	l.record.CheckoutPath = checkout.Path
	l.record.Device, l.record.Inode = device, inode
	l.record.Unborn = checkout.Unborn
	l.record.GitIdentity = checkout.GitIdentity()
	l.record.Phase = guardPendingLaunch
	// A restart of the machine before any process of the start names itself is proved by the boot.
	l.record.PendingBoot, _ = nativeGuardBoot()
	l.record.CheckoutBoot = l.record.PendingBoot
	if r.saveJournal(l.record) != nil {
		return reasonOther
	}
	return startPrepared
}

// logFolderRefusal names the check that refused the folder of a start.
func (r *Runner) logFolderRefusal(l *lead, check string) {
	if r.opts.Logger != nil {
		r.opts.Logger.Warn("start_folder_refused", "agent", l.agent, "start", l.id, "check", check)
	}
}

func (r *Runner) openStart(ctx context.Context, l *lead, request *linkv1.StartAgent, development ...devenv.Selection) (*acpSession, sessionChoices, error) {
	var launch adapterLaunch
	var err error
	switch {
	case r.opts.Launch != nil:
		launch, err = r.opts.Launch(ctx, l.id, request)
	case r.resolver(request.GetHarness()) != nil:
		// A start never installs. Only a description fetches the pinned archive.
		launch, err = r.resolver(request.GetHarness())(ctx, false)
	default:
		err = errGuardAdapter
	}
	if err == nil && launch.Harness != "" && launch.Harness != request.GetHarness() {
		err = errGuardAdapter
	}
	if err != nil {
		return nil, sessionChoices{}, errGuardAdapter
	}
	if request.GetHarness() == antigravityHarness {
		launch.Harness = antigravityHarness
		if request.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED &&
			!launch.AntigravityToolsVerified && (r.opts.Launch == nil || r.opts.keeperCheckout != nil) {
			return nil, sessionChoices{}, errAntigravityToolsUnavailable
		}
	}
	if launch, err = r.signInLaunch(ctx, l, request, launch); err != nil {
		return nil, sessionChoices{}, err
	}
	if launch.Sandbox == nil || request.GetGlobalChat() && r.opts.keeperCheckout == nil {
		if launch, err = r.opts.Isolation.startLaunch(launch, l.id, l.checkout.Path, "", request, launchDevelopment{ctx, development}); err != nil {
			return nil, sessionChoices{}, err
		}
	}
	if request.GetGlobalChat() && !validGlobalLaunch(launch, request, l.id, l.checkout.Path) {
		return nil, sessionChoices{}, errIsolationUnavailable
	}
	if err := r.checkpoint(ctx, "before-guard-spawn", l, 0); err != nil {
		return nil, sessionChoices{}, err
	}

	// A start with a tools grant gets an MCP server whose child redeems a launch ticket.
	// The agent's folder of attached files is made outside the runner's lock.
	profile := harnessProfileOf(request.GetHarness())
	if profile == nil {
		return nil, sessionChoices{}, errGuardAdapter
	}
	var attachments string
	if !request.GetGlobalChat() {
		attachments = r.agentAttachments(request.GetAgentId())
	}
	r.mu.Lock()
	setup := acpSessionSetup{Harness: request.GetHarness(), ResumeID: request.GetResumeSessionId()}
	role, repositoryText := l.roleInstructions, l.repositoryText
	setup.promotion = request.GetPromotionSourceAgentId() != ""
	setup.globalChat = request.GetGlobalChat()
	setup.readOnly = request.GetPermissionLevel() == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	setup.Context = r.startContextReporter(l)
	setup.Attachments = attachments
	var revision uint64
	if launch.SignIn != nil {
		revision = launch.SignIn.CredentialRevision
	}
	setup.Limits = r.signInLimitSink(request.GetHarness(), request.GetAccountId(), request.GetSignInId(), revision)
	// A start with removal of credits turns Claude Code's credit lines off (stage 2, part 9).
	setup.RemoveCredits = request.GetRemoveCredits() && profile.sessionCredits
	// A start whose agent files are in its harness folder reads them, and names their tool servers
	// (stage 2, part 10, rule 26). The guard needs only the folder and the secrets, so the servers
	// and the skills stay with the session and its start report.
	startFiles := launch.SignIn
	if signIn := launch.SignIn; signIn != nil && len(signIn.AppliedFilesSHA256) != 0 && signIn.Home != "" {
		setup.UserSettings, setup.Servers = true, signIn.Servers
		shown := *signIn
		shown.Servers, shown.Skills = nil, nil
		launch.SignIn = &shown
	}
	scope := startToolScope(request)
	l.toolScope = scope
	r.mu.Unlock()
	env := r.opts.Env
	if request.GetToolSet() != linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED {
		setup.Tools, err = r.grantTools(l)
		if err != nil {
			return nil, sessionChoices{}, err
		}
		setup.toolNames = scope.names()
		if request.GetHarness() != antigravityHarness {
			launch.Tools = setup.Tools
		}
		if box := launch.Sandbox; box != nil && setup.Tools != nil && len(setup.Tools.Args) == 2 {
			// The tool server connects to the runner's socket from inside the sandbox.
			shown := *box
			shown.ToolSocket = setup.Tools.Args[1]
			if architectureStart(request) || starterStart(request) {
				// The guard verifies the program and socket of this specific start.
				shown.ArchitectureTools, shown.RunnerProgram = true, setup.Tools.Command
			}
			launch.Sandbox = &shown
		}
	}
	// The agent's commits carry the account that pushes for the project (stage 2, part 9).
	// When the identity asks for signing, the commits are signed with the machine's key
	// (2026-12-07). Without the key, the commits stay unsigned.
	signingKey := ""
	if request.GetGitIdentity().GetSign() {
		signingKey = signing.ReadyKey(r.opts.StateDir)
	}
	env = withGitIdentity(env, request.GetGitIdentity(), signingKey)
	if request.GetHarness() == antigravityHarness {
		if launch.SignIn == nil || launch.SignIn.Home == "" {
			return nil, sessionChoices{}, acpSetupFailed
		}
		setup.agyHome = launch.SignIn.Home
		setup.maskAntigravity = r.opts.maskAntigravity
		if setup.maskAntigravity == nil && r.opts.SignInStore != nil {
			setup.maskAntigravity = r.opts.SignInStore.MaskSignIn
		}
		setup.agyState = filepath.Dir(filepath.Dir(setup.agyHome))
		if setup.Tools != nil {
			if r.opts.SignInStore != nil {
				r.opts.SignInStore.MaskSignIn(setup.Tools.Ticket)
			}
			if r.opts.maskAntigravity != nil {
				r.opts.maskAntigravity(setup.Tools.Ticket)
			}
			setup.agyServer, err = newAntigravityToolName()
			if err != nil {
				return nil, sessionChoices{}, acpSetupFailed
			}
			setup.agyTools = scope.names()
		}
		if writeAntigravitySettings(setup.agyHome, l.checkout.Dir.Name(), setup.agyServer, request.GetPermissionLevel(), launch.SignIn, setup.agyTools) != nil {
			return nil, sessionChoices{}, acpSetupFailed
		}
	}
	if request.GetHarness() == cursorHarness {
		if err := prepareCursorLaunch(launch, request.GetPermissionLevel()); err != nil {
			return nil, sessionChoices{}, acpSetupFailed
		}
		setup.cursorHome = launch.SignIn.Home
		if setup.Tools != nil {
			setup.cursorServer, err = cursorMCPNameFor(setup.cursorHome)
			if err != nil {
				return nil, sessionChoices{}, acpSetupFailed
			}
		}
	}
	if request.Harness == openCodeHarness {
		box := launch.Sandbox
		if box == nil || launch.SignIn == nil || request.SignInId != nil || launch.Registry || launch.Harness != openCodeHarness {
			return nil, sessionChoices{}, errIsolationUnavailable
		}
		dir := r.dir
		if r.opts.toolsSocket != "" {
			dir = filepath.Dir(r.opts.toolsSocket)
		}
		launch.LocalContext = request.GetLaunchPolicy().GetContextWindow()
		if launch.SignIn.LocalCredential == nil {
			return nil, sessionChoices{}, localUnavailable
		}
		credential := *launch.SignIn.LocalCredential
		launch.SignIn.LocalCredential = nil
		setup.localDenials = &localDenials{}
		path, closeRelay, e := prepareOpenCode(ctx, box.StateFolder, dir, request.GetModelId(), &launch.LocalContext, credential, setup.localDenials)
		if e != nil {
			return nil, sessionChoices{}, e
		}
		r.mu.Lock()
		l.relayDone = closeRelay
		r.mu.Unlock()
		box.RelaySocket = path
		box.RunnerProgram = r.opts.HelperExecutable
		launch.LocalModel = request.GetModelId()
	}
	setup.Instructions = withRepositoryFile(withHiddenCheckout(withToolGuide(role, request, setup.toolServer()), launch.Sandbox), repositoryText)
	if profile.limitsByRelay {
		// A Codex start of a bound account observes Codex's limit updates through the relay.
		if runtime.GOOS == "darwin" && launch.Sandbox != nil && request.GetHarness() == codexHarness {
			setup.fixedCodexLevel = request.GetPermissionLevel()
		}
		var relayDone func()
		if box := launch.Sandbox; box != nil && box.ExternalCodex != "" {
			relayDone, err = r.prepareExternalCodex(&launch, &setup)
			if err != nil {
				return nil, sessionChoices{}, err
			}
		} else {
			relayDone = r.prepareCodexRelay(&launch, setup.Limits)
		}
		r.mu.Lock()
		l.relayDone = relayDone
		r.mu.Unlock()
	}

	r.mu.Lock()
	if l.endReason != 0 || l.interrupted || r.closing {
		r.mu.Unlock()
		return nil, sessionChoices{}, errRunnerStopping
	}
	spawnCtx, cancelSpawn := context.WithCancel(ctx)
	l.spawnAttempted, l.spawnCancel = true, cancelSpawn
	r.mu.Unlock()
	process, err := r.opts.StartGuard(spawnCtx, guardSpec{
		Helper: r.opts.HelperExecutable, Launch: launch, Directory: l.checkout.Dir, Env: env,
		JournalPath: r.journalPath(l.id), StartupLimit: r.opts.GuardStartupLimit,
	})
	cancelSpawn()
	r.mu.Lock()
	l.spawnCancel = nil
	l.process = process
	stopping := l.endReason != 0 || l.interrupted
	if stopping && process != nil {
		_ = process.Stop()
	}
	r.mu.Unlock()
	if err != nil {
		return nil, sessionChoices{}, err
	}
	if stopping {
		return nil, sessionChoices{}, errRunnerStopping
	}
	if err := r.checkpoint(ctx, "after-guard-spawn", l, 0); err != nil {
		return nil, sessionChoices{}, err
	}
	if r.opts.Refresh != nil && r.opts.Refresh() != nil {
		return nil, sessionChoices{}, acpSetupFailed
	}
	session, err := openSessionWithSetup(ctx, process, l.checkout.Dir, setup)
	if err != nil {
		if errors.Is(err, acpFolderChanged) {
			r.logFolderRefusal(l, "the folder was replaced before the session opened")
		}
		return nil, sessionChoices{}, err
	}
	r.mu.Lock()
	l.session = session
	r.mu.Unlock()
	session.filter = r.opts.Filter
	session.builtins = startBuiltins(adapterBuiltinsForVersion(launch.Version), startFiles)
	session.logger = r.opts.Logger
	session.requests.continueAfter(r.opts.requestsBefore)
	choices, err := session.configure(ctx, request)
	if err == nil && session.harness == antigravityHarness {
		r.mu.Lock()
		l.agyRequest = proto.CloneOf(request)
		r.mu.Unlock()
	}
	return session, choices, err
}

func startupReason(err error) linkv1.AgentReportReason {
	var reason acpStartError
	switch {
	case errors.As(err, &reason):
		return reason.Reason()
	case errors.Is(err, errGuardAdapter):
		return linkv1.AgentReportReason_AGENT_REPORT_REASON_ADAPTER_MISSING
	case errors.Is(err, context.DeadlineExceeded):
		return linkv1.AgentReportReason_AGENT_REPORT_REASON_START_TIMED_OUT
	default:
		return reasonOther
	}
}

func (r *Runner) finishStartup(ctx context.Context, l *lead, reason linkv1.AgentReportReason) (linkv1.CommandOutcome, error) {
	return r.finishStartupReport(ctx, l, reason, "")
}

func (r *Runner) finishStartupFailure(ctx context.Context, l *lead, err error) (linkv1.CommandOutcome, error) {
	var diagnostic acpDiagnostic
	var message string
	if errors.As(err, &diagnostic) {
		message = r.opts.Filter.diagnostic(diagnostic.message)
	}
	return r.finishStartupReport(ctx, l, startupReason(err), message)
}

func (r *Runner) finishStartupReport(ctx context.Context, l *lead, reason linkv1.AgentReportReason, message string) (linkv1.CommandOutcome, error) {
	r.mu.Lock()
	stopping := l.endReason != 0 || l.interrupted
	process := l.process
	if l.keeper != nil {
		stopping = stopping || !l.keeper.alive()
	}
	r.mu.Unlock()
	if (process != nil || l.keeper != nil) && !stopping {
		_ = r.checkpoint(ctx, "before-startup-teardown", l, 0)
	}
	r.mu.Lock()
	l.preparing = false
	if l.interrupted && l.endReason == 0 {
		r.mu.Unlock()
		err := r.sealRelease(l, &releaseEvidence{})
		return actionInterrupted, err
	}

	beforeStart := l.endReason == 0
	var adapterRefusal string
	if beforeStart {
		r.signalEndLocked(l, reason, true)
		adapterRefusal = l.accountRefusal
	} else {
		message = ""
	}
	job := r.startReleaseLocked(l, releaseEvidence{
		Reason: l.endReason, BeforeStart: beforeStart, ErrorMessage: message, AdapterRefusal: adapterRefusal,
	})
	outcome := l.unstartedOutcomeLocked()
	r.mu.Unlock()
	return outcome, waitRelease(ctx, job)
}

// loseStartLocked notes that no AgentStarted of the start is numbered any more. Runner.mu is held.
func (l *lead) loseStartLocked() {
	select {
	case <-l.startNumber:
	default:
		l.startLost = true
	}
}

// unstartedOutcomeLocked answers the command of a start that ended without a numbered AgentStarted.
// Runner.mu is held.
func (l *lead) unstartedOutcomeLocked() linkv1.CommandOutcome {
	if l.startLost {
		return actionInterrupted
	}
	return actionFailed
}

func (r *Runner) safeKey(value string, limit int) bool {
	return acpIdentifier(value, limit) && utf8.ValidString(value) &&
		(r.opts.Filter.SafeKey == nil || r.opts.Filter.SafeKey(value))
}

func (r *Runner) optionalKey(value string, limit int) *string {
	if !r.safeKey(value, limit) {
		return nil
	}
	return &value
}

func (r *Runner) checkpoint(ctx context.Context, name string, l *lead, number uint64) error {
	if r.opts.Checkpoint != nil && r.opts.Checkpoint(ctx, name, l.agent, l.id, number) != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errRunnerBarrier
	}
	return ctx.Err()
}

func (r *Runner) emit(ctx context.Context, event *linkv1.Event) (uint64, error) {
	for ctx.Err() == nil {
		var ready <-chan struct{}
		if r.opts.SpaceAvailable != nil {
			ready = r.opts.SpaceAvailable()
		}
		number, err := r.opts.Emit(ctx, event)
		if err != nil {
			return 0, errRunnerReport
		}
		if number != 0 {
			return number, nil
		}
		if ready == nil {
			return 0, errRunnerReport
		}
		select {
		case <-ready:
		case <-ctx.Done():
		}
	}
	return 0, ctx.Err()
}

// saveJournal writes a start's journal. Most callers hold the lifecycle lock, because the journal
// is the durable half of a start's exclusion. The wait for the lease is bounded by guardLeaseWait.
// The read or write itself is bounded only by the disk of the runner's state folder, which also
// holds runner.db: the link saves a command's receipt there before admission, and numbers every
// report there, inside the gate where CommitRelease and WithInventory take this lock. A stalled disk
// therefore stalls admission and numbering with or without this lock, and the lock adds no wait.
func (r *Runner) saveJournal(record guardJournal) error {
	path := r.journalPath(record.StartID)
	lease, err := openGuardLease(path, false)
	if err != nil {
		return errGuardJournal
	}
	defer lease.Close()
	// No live guard holds the lease at a save, so only a short-lived copy can make it wait.
	ctx, cancel := context.WithTimeout(context.Background(), guardLeaseWait)
	defer cancel()
	if lockGuardLease(ctx, lease) != nil || !validGuardLease(path, lease) {
		return errGuardJournal
	}
	return writeGuardJournal(path, record)
}

func (r *Runner) watchSessionLocked(l *lead) {
	session := l.session
	r.workers.Go(func() {
		select {
		case <-session.done:
		case <-r.ctx.Done():
			return
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		if l.endReason != 0 || l.session != session || l.agyRestarting {
			return
		}
		reason := turnEndReason(session.turnFailure())
		if session.readErr == io.EOF && session.turnFailure() == nil {
			reason = reasonExited
		}
		r.signalEndLocked(l, reason, false)
		r.startReleaseLocked(l, releaseEvidence{Reason: reason})
	})
}

// signalEndLocked can run while protocol writes, reads and appends are blocked.
func (r *Runner) signalEndLocked(l *lead, reason linkv1.AgentReportReason, halt bool) {
	if l.endReason == 0 {
		l.endReason = reason
	}
	// A tool call of an ending start is refused.
	r.revokeToolsLocked(l)
	if halt {
		r.haltReadLocked(l)
	}
	if l.spawnCancel != nil {
		l.spawnCancel()
	}
	if l.process != nil {
		_ = l.process.Stop()
	}
	if l.keeper != nil {
		l.keeper.endNow()
	}
}

func (r *Runner) haltReadLocked(l *lead) {
	if !l.readHalted {
		l.readHalted = true
		close(l.haltRead)
	}
}

func (r *Runner) startReleaseLocked(l *lead, evidence releaseEvidence) *releaseJob {
	if l.release != nil {
		return l.release
	}
	job := &releaseJob{done: make(chan struct{})}
	l.release = job
	if l.promotionRelease != nil {
		close(l.promotionRelease)
		l.promotionRelease = nil
	}
	evidence.Unheld = !l.held
	r.workers.Go(func() {
		defer close(job.done)
		defer r.endCodexRelay(l)
		if !evidence.Sealed {
			if err := r.sealRelease(l, &evidence); err != nil {
				r.mu.Lock()
				r.fault = err
				r.mu.Unlock()
				job.err = err
				return
			}
		}
		job.event = r.releaseEvent(l, evidence)
		if job.event == nil {
			return
		}
		job.err = r.checkpoint(r.ctx, "before-release-buffered", l, 0)
		if job.err == nil {
			var number uint64
			number, job.err = r.emit(r.ctx, job.event)
			if job.err == nil {
				job.err = r.checkpoint(r.ctx, "after-release-buffered", l, number)
			}
		}
	})
	return job
}

func waitRelease(ctx context.Context, job *releaseJob) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-job.done:
		return job.err
	}
}

// sealRelease proves the start's group gone and seals the evidence of its release in the journal.
// For a release with a report, it first removes the worktree of a start that held its agent's
// place, and sets evidence.WorktreeRemoved. A release that was sealed before keeps the earlier
// answer.
func (r *Runner) sealRelease(l *lead, evidence *releaseEvidence) error {
	if evidence.Reason == reasonStopped {
		// A stop that meets a start ends the agent. The report of a failed start has no reason for it.
		evidence.BeforeStart = false
	}
	r.mu.Lock()
	if l.startLost && evidence.Reason == reasonStopped {
		// The server takes a stop without an AgentStarted as the proof that the agent did no work.
		evidence.Reason = reasonExited
	}
	process, session, latch, native := l.process, l.session, l.stopLatch, l.native
	kept := l.keeper != nil || l.record.kept()
	r.mu.Unlock()
	// A keeper ends its agent and lets go of the lease before its proof can be read.
	limit := acpCleanupLimit
	if kept {
		limit = keeperEndLimit
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	if latch != nil {
		select {
		case <-latch:
		case <-r.ctx.Done():
		}
	}

	path := r.journalPath(l.id)
	if process != nil {
		if process.GroupGone(ctx) != nil {
			if err := r.proveLateExit(l, path); err != nil {
				return err
			}
			ctx, cancel = context.WithTimeout(context.Background(), limit)
			defer cancel()
		}
		if session != nil && session.harness == antigravityHarness {
			noteAntigravityChange(session.setup.agyState, session.setup.agyHome)
		}
		if native != nil {
			// The program's end is reported before the agent's.
			select {
			case <-native.drained:
			case <-ctx.Done():
			}
		}
		// A program in a pseudo-terminal has no pipes.
		if process.Input != nil {
			_ = process.Input.Close()
		}
		r.mu.Lock()
		halted := l.readHalted
		r.mu.Unlock()
		if (session == nil || halted) && process.Output != nil {
			_ = process.Output.Close()
		}
	}
	record, err := readGuardJournal(path)
	if errors.Is(err, os.ErrNotExist) && process == nil {
		r.mu.Lock()
		record = l.record
		r.mu.Unlock()
	} else {
		if err != nil {
			return errGuardUnproved
		}
		if recoverGuard(ctx, path, nil) != nil {
			if err := r.proveLateExit(l, path); err != nil {
				return err
			}
			ctx, cancel = context.WithTimeout(context.Background(), limit)
			defer cancel()
		}
		record, err = readGuardJournal(path)
		if err != nil {
			return errGuardJournal
		}
	}
	if record.hasProcessIdentity() && !record.GroupGone || record.AgentID != l.agent ||
		record.StartID != l.id || record.RunID != l.run && !l.kept {
		return errGuardUnproved
	}
	// A kept start is released by the run that attached it.
	record.RunID = l.run
	var saved releaseEvidence
	sealed := json.Unmarshal(record.ReleaseReason, &saved) == nil && saved.Sealed
	if !sealed {
		if record.MemoryLimit && evidence.Reason != 0 && evidence.Reason != reasonStopped && evidence.Reason != reasonRunnerUpdated {
			evidence.Reason = linkv1.AgentReportReason_AGENT_REPORT_REASON_MEMORY_LIMIT
			evidence.AdapterRefusal = ""
		}
		record.FirstCommit = r.firstCommit(ctx, record, l.checkout)
		if record.GlobalChatID != "" && r.opts.keeperCheckout == nil {
			removeGlobalScratch(r.opts.StateDir, record)
		}
	}
	if evidence.Reason != 0 {
		if sealed && (saved.WorktreeRemoved || !l.giveBack) {
			evidence.WorktreeRemoved = saved.WorktreeRemoved
			if evidence.BeforeStart && saved.BeforeStart && evidence.Reason == saved.Reason {
				evidence.ErrorMessage = saved.ErrorMessage
				evidence.AdapterRefusal = saved.AdapterRefusal
			}
		} else if record.GlobalChatID == "" && (!evidence.Unheld || l.giveBack) && r.opts.keeperCheckout == nil {
			// The group is gone, and the start's claim lasts until its report is numbered, so no
			// other start can claim the folder during the removal. The decision to keep the checkout
			// is read now, so a stop that asks for it while the agent ends still counts.
			path := record.CheckoutPath
			r.mu.Lock()
			if l.worktree {
				path = ownWorktreePath(r.opts.Workspace, l.agent)
			}
			keepCheckout := l.keepCheckout || r.keepsCheckout(l.id)
			r.mu.Unlock()
			if !keepCheckout {
				evidence.WorktreeRemoved = releaseWorktree(&r.mu, &r.claims, r.opts.Previews, r.opts.Workspace, l.agent, l.id, path, evidence.Reason)
			}
		}
	}
	record.Phase, record.GroupGone = guardCleanupPending, true
	if evidence.Reason != 0 {
		evidence.Sealed = true
		record.ReleaseReason, _ = json.Marshal(evidence)
	}
	r.mu.Lock()
	err = r.saveJournal(record)
	if err == nil {
		l.record = record
	}
	r.mu.Unlock()
	if err != nil {
		return err
	}

	if session != nil {
		<-session.drained
	}
	l.promptWrites.Wait()
	l.turnReports.Wait()
	return nil
}

// proveLateExit waits for the proof that a start's group is gone when its supervisor or its keeper gave
// none in time. On a busy machine the processes can end later (issue 2948). It signals no process of
// the agent, and it accepts only the proof of recoverGuard.
//
// The start keeps its place and its claim on its folder meanwhile, so no other start can take them.
// While the runner runs, the wait for processes that stay has no end, and only this agent waits. A
// record that cannot be read or written ends the wait after lateProofLimit. A runner that stops does
// not wait, because its next run takes the proof.
func (r *Runner) proveLateExit(l *lead, path string) error {
	if record, err := readGuardJournal(path); err == nil && record.kept() && !record.GroupGone && r.ctx.Err() == nil {
		// A keeper that lost its connection would hold the agent for an hour. A runner that stops leaves
		// its keepers alone.
		endKeeperProcess(record)
	}
	began, named := time.Now(), false
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := recoverGuard(ctx, path, nil)
		cancel()
		if err == nil {
			return nil
		}
		if r.ctx.Err() != nil {
			return errGuardUnproved
		}
		if time.Since(began) >= lateProofLimit {
			if errors.Is(err, errGuardJournal) {
				return errGuardUnproved
			}
			if !named && r.opts.Logger != nil {
				r.opts.Logger.Warn("agent_exit_unproved", "message", "The processes of an ended agent still run. Its folder stays held.",
					"agent", l.agent, "start", l.id)
			}
			named = true
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-r.ctx.Done():
		}
	}
}

func (r *Runner) firstCommit(ctx context.Context, record guardJournal, checkout *folders.Reserved) *string {
	if !record.Unborn {
		return nil
	}
	if checkout == nil {
		// A runner that restarted holds no checkout of the start, and requires the Git identity
		// that the start saw (issue 1783).
		if checkout = reopenCheckout(record); checkout == nil {
			return nil
		}
		defer checkout.Dir.Close()
	}
	first := checkout.FirstCommitAtRelease(ctx)
	if first == nil || r.opts.Refresh != nil && r.opts.Refresh() != nil {
		return nil
	}
	return r.optionalKey(*first, 128)
}

func (r *Runner) releaseEvent(l *lead, evidence releaseEvidence) *linkv1.Event {
	if evidence.Reason == 0 {
		return nil
	}
	r.mu.Lock()
	first := l.record.FirstCommit
	r.mu.Unlock()
	if first != nil {
		first = r.optionalKey(*first, 128)
	}
	event := &linkv1.Event{HappenedAt: timestamppb.Now()}
	if evidence.BeforeStart {
		event.Report = &linkv1.Event_AgentStartFailed{AgentStartFailed: &linkv1.AgentStartFailed{
			AgentId: l.agent, StartId: l.id, RunId: l.run, Reason: evidence.Reason, FirstCommit: first,
			ObservedSelection: l.modelObservation(), WorktreeRemoved: evidence.WorktreeRemoved, ErrorMessage: evidence.ErrorMessage, AdapterRefusal: evidence.AdapterRefusal,
		}}
	} else {
		event.Report = &linkv1.Event_AgentEnded{AgentEnded: &linkv1.AgentEnded{
			AgentId: l.agent, StartId: l.id, RunId: l.run, Reason: evidence.Reason, FirstCommit: first,
			ObservedSelection: l.modelObservation(), WorktreeRemoved: evidence.WorktreeRemoved,
		}}
	}
	return event
}

// CommitRelease numbers matching durable cleanup and retires the hold in the same boundary.
func (r *Runner) CommitRelease(event *linkv1.Event, commit func() (uint64, error)) (uint64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var agent, start, run string
	var evidence releaseEvidence
	var first string
	switch report := event.GetReport().(type) {
	case *linkv1.Event_AgentStartFailed:
		row := report.AgentStartFailed
		agent, start, run = row.GetAgentId(), row.GetStartId(), row.GetRunId()
		first, evidence = row.GetFirstCommit(), releaseEvidence{Reason: row.GetReason(), BeforeStart: true,
			WorktreeRemoved: row.GetWorktreeRemoved()}
	case *linkv1.Event_AgentEnded:
		row := report.AgentEnded
		agent, start, run = row.GetAgentId(), row.GetStartId(), row.GetRunId()
		first, evidence = row.GetFirstCommit(), releaseEvidence{Reason: row.GetReason(), WorktreeRemoved: row.GetWorktreeRemoved()}
	default:
		return 0, errRunnerReport
	}
	l := r.leads[start]
	var saved releaseEvidence
	if l == nil || l.agent != agent || l.run != run || !l.record.GroupGone ||
		l.record.Phase != guardCleanupPending || json.Unmarshal(l.record.ReleaseReason, &saved) != nil ||
		!saved.Sealed || saved.Reason != evidence.Reason || saved.BeforeStart != evidence.BeforeStart ||
		saved.WorktreeRemoved != evidence.WorktreeRemoved ||
		first != "" && (l.record.FirstCommit == nil || first != *l.record.FirstCommit) {
		return 0, errRunnerReport
	}
	number, err := r.claims.commitRelease(start, func() (uint64, error) {
		n, err := commit()
		if n == 0 && err == nil {
			return 0, errRunnerFull
		}
		return n, err
	})
	if errors.Is(err, errRunnerFull) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	l.held = false
	if l.checkout != nil {
		_ = l.checkout.Dir.Close()
		l.checkout = nil
	}
	l.record.Phase = guardRefused
	if err := r.saveJournal(l.record); err != nil {
		// The numbered event wins. Recovery can safely repeat the evidence.
		r.fault = err
	}
	if l.keeper != nil && l.keeper.end != nil {
		// Acknowledge the keeper's end once the event is durable. The runner may stop
		// as soon as the event reaches the peer, while the release worker is still returning.
		l.keeper.endNow()
	}
	r.removeLeadKeeperFiles(l)
	_ = os.Remove(r.keepPath(start))
	delete(r.leads, start)
	return number, nil
}

// WithInventory captures and publishes a fresh snapshot under lifecycle ownership.
func (r *Runner) WithInventory(commit func(*linkv1.AgentStarts) error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	starts := &linkv1.AgentStarts{}
	for _, l := range r.leads {
		if !l.held {
			continue
		}
		if l.keeper != nil && l.keeper.waitHandover() != nil {
			// The agent moves to a keeper of the current build. Between the old keeper's end and the
			// new keeper's start, no journal names a living group, but the start lives on.
			starts.Starts = append(starts.Starts, &linkv1.HeldAgentStart{
				AgentId: l.agent, StartId: l.id, RunId: l.run, ProcessAlive: true, Kept: l.kept,
				OpenRequests: l.keptRequests(),
			})
			continue
		}
		if l.kept && l.keeper != nil && (l.keeper.heldEnd || l.keeper.end != nil) {
			// The agent's group is gone, and its keeper holds the agent's reports and its end for
			// this process, which numbers them after this inventory. The start lives on until its
			// end is numbered, so the server adopts it and then applies the end with its reason.
			starts.Starts = append(starts.Starts, &linkv1.HeldAgentStart{
				AgentId: l.agent, StartId: l.id, RunId: l.run, ProcessAlive: true, Kept: true,
				OpenRequests: l.keptRequests(),
			})
			continue
		}
		path := r.journalPath(l.id)
		if l.record.kept() {
			// The guard that the keeper's runner started proves whether the group lives.
			path = keeperInnerJournal(l.record)
		}
		record, err := readGuardJournal(path)
		live := false
		if err == nil && record.hasProcessIdentity() && !record.GroupGone {
			live, err = guardGroupHasLiveMembers(record.GroupID)
			if current, readErr := readGuardJournal(path); readErr != nil {
				return errGuardJournal
			} else if current.GroupGone {
				live, err = false, nil
			}
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return errGuardUnproved
		}
		// A start that this process attached in its recovery is kept. Its run is this process's run,
		// which the server adopts.
		starts.Starts = append(starts.Starts, &linkv1.HeldAgentStart{
			AgentId: l.agent, StartId: l.id, RunId: l.run, ProcessAlive: live, Kept: l.kept,
			OpenRequests: l.keptRequests(),
		})
	}
	sort.Slice(starts.Starts, func(i, j int) bool { return starts.Starts[i].StartId < starts.Starts[j].StartId })
	return commit(starts)
}

// keptRequests returns, for a start whose keeper this process attached in its recovery, the
// numbers of the requests that waited in the keeper when it was attached. The server keeps those
// requests open when it adopts the start, and closes the start's other open requests as "runner
// restarted". A request that the keeper asks or closes after the attach reaches the server as a
// report behind this inventory. Runner.mu guards the lead.
func (l *lead) keptRequests() []uint64 {
	if !l.kept || l.keeper == nil {
		return nil
	}
	open := l.keeper.attached.GetOpenRequests()
	if len(open) > requestHeldLimit {
		open = open[:requestHeldLimit]
	}
	return slices.Clone(open)
}

// KeptStart reports whether this process attached the keeper of a start in its recovery, and
// whether that keeper is still attached with its agent's group. The link holds the reports of a
// kept start until its first AgentStarts is numbered, and it hands an earlier process's command of
// a kept start to the keeper again.
func (r *Runner) KeptStart(start string) (kept, alive bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	l := r.leads[start]
	if l == nil || !l.kept {
		return false, false
	}
	return true, l.keeper != nil && l.keeper.alive()
}

// EndAgents ends every agent of the runner at once and then stops the agent supervisor as Shutdown does. The
// link calls it after a verified removal of the machine: the orchestrator decided on 2026-12-01
// that a removal ends every agent of the machine at once, as before the keeper. It returns after
// each keeper's process is gone, or after keeperEndLimit.
func (r *Runner) EndAgents(ctx context.Context) error {
	r.mu.Lock()
	var keepers []guardJournal
	for _, l := range r.leads {
		if l.keeper == nil {
			continue
		}
		if l.endReason == 0 {
			// The removal ends the agent as a stop does. The mark also keeps a handover that is
			// under way from starting a keeper of the current build for it.
			l.endReason, l.beforeStart = reasonStopped, l.preparing
		}
		if l.abortHandover != nil {
			l.abortHandover()
		}
		if !l.keeper.alive() {
			continue
		}
		// EndNow ends the agent as a stop does, and it also tells the keeper that the runner took
		// the end, so the keeper exits once the agent's group is gone.
		l.keeper.endNow()
		if l.record.kept() {
			keepers = append(keepers, l.record)
		}
	}
	r.mu.Unlock()
	wait, cancel := context.WithTimeout(ctx, keeperEndLimit)
	for _, record := range keepers {
		for wait.Err() == nil && !keeperProcessGone(record) {
			select {
			case <-wait.Done():
			case <-time.After(guardPollInterval):
			}
		}
	}
	cancel()
	return r.Shutdown(ctx)
}

// Recover proves all prior groups gone before starting the release senders.
func (r *Runner) Recover(ctx context.Context) error {
	entries, err := os.ReadDir(r.dir)
	if err != nil {
		return errGuardJournal
	}
	type pending struct {
		lead     *lead
		evidence releaseEvidence
	}
	var releases []pending
	var kept []*lead
	heldAgents := make(map[string]bool)
	// The first pass attaches every kept start and claims its folder. Only the second pass seals
	// the other starts, and a sealing removes a clean worktree of its start. The journals come in
	// the order of their hashed names, so a lead whose start ends here could otherwise remove its
	// worktree before the kept worker that works in it holds its claim.
	type unkept struct {
		path  string
		ended linkv1.AgentReportReason
	}
	var rest []unkept
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(r.dir, entry.Name())
		// A keeper that outlived the earlier runner keeps its agent, and this runner attaches it.
		// A keeper of another protocol version ends its agent, which ends with "runner updated".
		var ended linkv1.AgentReportReason
		if record, err := readGuardJournal(path); err == nil && r.journalPath(record.StartID) == path {
			var l *lead
			if l, ended = r.keeperRecovery(ctx, record); l != nil {
				if heldAgents[l.agent] || len(heldAgents) == agentcapacity.Max {
					return errGuardJournal
				}
				heldAgents[l.agent] = true
				kept = append(kept, l)
				continue
			}
		}
		rest = append(rest, unkept{path, ended})
	}
	for _, entry := range rest {
		path, ended := entry.path, entry.ended
		if err := recoverGuard(ctx, path, nil); err != nil {
			// An earlier agent that still runs is named, so the runner can say which one.
			var running *EarlierAgentRunning
			if errors.As(err, &running) {
				return running
			}
			return errGuardUnproved
		}
		record, err := readGuardJournal(path)
		if err != nil || !validTarget(record.AgentID, record.StartID) || !acpIdentifier(record.RunID, 128) ||
			r.journalPath(record.StartID) != path {
			return errGuardJournal
		}
		if err := sandbox.RemoveTempFolder(r.opts.StateDir, record.StartID); err != nil {
			return errGuardJournal
		}
		if record.Phase == guardRefused {
			continue
		}

		var evidence releaseEvidence
		if len(record.ReleaseReason) != 0 {
			if json.Unmarshal(record.ReleaseReason, &evidence) != nil || evidence.Reason == 0 {
				return errGuardJournal
			}
		} else if record.Phase != guardCleanupPending {
			// "runner restarted", or "machine restarted" when the record names an earlier boot.
			evidence = r.recoveryEvidence(record, ended)
		}
		l := newLead(record.AgentID, record.StartID, record.RunID)
		l.record, l.held = record, !evidence.Unheld
		if l.held {
			if heldAgents[l.agent] || len(heldAgents) == agentcapacity.Max {
				return errGuardJournal
			}
			heldAgents[l.agent] = true
		}
		l.interrupted, l.endReason = evidence.Reason == 0, evidence.Reason
		if evidence.Reason != 0 && !evidence.Sealed {
			// Replacement dialing waits for refusal as well as group absence. The sealing removes a
			// clean worktree of the start.
			if err := r.sealRelease(l, &evidence); err != nil {
				return err
			}
			evidence.Sealed = true
		}
		releases = append(releases, pending{l, evidence})
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if r.closing || len(r.leads) != 0 {
		return errRunnerStopping
	}
	for _, release := range releases {
		l := release.lead
		r.leads[l.id] = l
		if release.evidence.Reason != 0 {
			r.startReleaseLocked(l, release.evidence)
		}
	}
	for _, l := range kept {
		r.leads[l.id] = l
		link := l.keeper
		r.workers.Go(func() { r.readKeeper(l, link) })
	}
	return nil
}

// InventoryNumbered allows an older keeper to hand over once the first
// inventory is durable. During recovery the link cannot yet provide launch
// instructions or account checks. Retiring a live process then can leave an
// empty inventory ahead of the release report that explains its exit.
func (r *Runner) InventoryNumbered() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inventoried {
		return
	}
	r.inventoried = true
	for _, l := range r.leads {
		if l.kept && l.keeper != nil {
			r.handOverLocked(l, l.keeper)
		}
	}
}

// Shutdown stops managed groups, preserves unnumbered releases and joins the workers.
func (r *Runner) Shutdown(ctx context.Context) error {
	r.mu.Lock()
	if !r.closing {
		r.closing = true
		for _, l := range r.leads {
			if l.interrupted && l.endReason == 0 {
				continue
			}
			// The runner's end detaches from a keeper. The keeper keeps the agent for the next runner,
			// also when the keeper's reader already left because the runner stops (issue 1871).
			if l.keeper != nil && l.keeper.keeps(l) && l.release == nil {
				l.keeper.conn.close()
				continue
			}
			if l.keeper != nil && l.release == nil {
				// The keeper named no end, and it can hold the AgentStarted of the start.
				l.loseStartLocked()
			}
			r.signalEndLocked(l, linkv1.AgentReportReason_AGENT_REPORT_REASON_RUNNER_RESTARTED, true)
			if !l.preparing && l.release == nil {
				r.startReleaseLocked(l, releaseEvidence{Reason: l.endReason})
			}
		}
		r.stop()
		go func() {
			r.workers.Wait()
			r.mu.Lock()
			defer r.mu.Unlock()
			for _, l := range r.leads {
				if l.checkout != nil {
					_ = l.checkout.Dir.Close()
				}
			}
			close(r.done)
		}()
	}
	r.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.done:
		return r.fault
	}
}

// resolver returns the pinned adapter resolution of a harness, or nil without a cache.
func (r *Runner) resolver(harness string) func(context.Context, bool) (adapterLaunch, error) {
	profile := harnessProfileOf(harness)
	if profile == nil || profile.resolver == nil {
		return nil
	}
	return profile.resolver(r)
}

// startedRoots returns the root commits of the attached folder that a start opened, directly or as
// the source of its new worktree, so that the server records them when it knew none for the folder,
// or when they grew (issue 2033, rule 3). A worktree shares the history of its source. A start whose
// target is another worktree reports none.
func startedRoots(request *linkv1.StartAgent, checkout *folders.Reserved) []string {
	if checkout == nil || request.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED {
		return nil
	}
	return slices.Clone(checkout.Roots)
}
