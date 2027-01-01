package link

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importdestination"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/checkout"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/publish"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/signing"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testrun"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/testsource"
)

const (
	outcomeDone             = linkv1.CommandOutcome_COMMAND_OUTCOME_DONE
	outcomeFailed           = linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED
	outcomeExpired          = linkv1.CommandOutcome_COMMAND_OUTCOME_EXPIRED
	outcomeUnsupported      = linkv1.CommandOutcome_COMMAND_OUTCOME_UNSUPPORTED
	outcomeInterrupted      = linkv1.CommandOutcome_COMMAND_OUTCOME_INTERRUPTED
	conflictingStateMessage = "The server sent conflicting machine states at the same revision."
)

var (
	errScanBusy            = errors.New("link: another command scan is running")
	errFolderBusy          = errors.New("link: another folder command is running")
	errCommandWhileWaiting = errors.New("link: received work while waiting for approval")
)

// serverClock bounds server time from samples around the verified exchange.
type serverClock struct {
	serverTime   time.Time
	proofTime    time.Duration
	proofOK      bool
	receivedTime time.Duration
	receivedOK   bool
	elapsed      func() (time.Duration, error)
}

func (c serverClock) upperBound() time.Time {
	if !c.proofOK {
		return time.Time{}
	}
	return c.advance(c.proofTime)
}

func (c serverClock) lowerBound() time.Time {
	if !c.receivedOK {
		return time.Time{}
	}
	return c.advance(c.receivedTime)
}

func (c serverClock) advance(sample time.Duration) time.Time {
	now, err := c.elapsed()
	if err != nil || now < sample {
		return time.Time{}
	}
	return c.serverTime.Add(now - sample)
}

func (c serverClock) canStart(admission, expiry time.Time) bool {
	now := c.upperBound()
	return !now.IsZero() && !now.Before(admission) && now.Before(expiry)
}

type commandAttempt struct {
	id      string
	number  uint32
	session *session
}

type activeScan struct {
	attempt commandAttempt
	cancel  context.CancelFunc
}

type scanCompletion struct {
	scan    *activeScan
	outcome linkv1.CommandOutcome
	err     error
}

// commandHandler belongs to the link owner, which settles commands and sends replies.
type commandHandler struct {
	store             *Store
	scan              func(context.Context, bool) (bool, error)
	send              func(context.Context, *session, *linkv1.CommandResult) error
	elapsed           func() (time.Duration, error)
	warnStateConflict func()
	// warnFolderBusy writes the diagnostic of a folder command that found both read permits held
	// by earlier reads, such as a stalled read of the sign-in file (issue 1703).
	warnFolderBusy func()
	warnFault      func(id string, err error)
	// warnLabelsRefused keeps why a FileLabels command failed, such as the sentence of a folder
	// that is gone, is not a Git repository or holds another repository (issue 2033).
	warnLabelsRefused func(error)
	filter            *OutgoingFilter

	current   *session
	state     *linkv1.MachineState
	clock     serverClock
	active    *activeScan
	completed chan scanCompletion

	folderHome      string
	folder          *activeFolder
	folderReads     chan struct{}
	folderCompleted chan folderInspection
	// sources sends the source that PackTestSource packs (stage 2, part 11, rule 22). Without it the
	// command is unsupported.
	sources    testsource.Sender
	pushTokens interface {
		GetPushToken(context.Context, string) (*linkv1.GetPushTokenResponse, error)
	}
	remoteLocator *checkout.Locator
	remoteTokens  func(context.Context, string, string) (*linkv1.GetPushTokenResponse, error)
	// cloneTokens asks GetPushToken for the credentials of a running CloneRepository, by its
	// operation. Without it a clone uses the machine's own keys.
	creationTokens func(context.Context, string) (*linkv1.GetPushTokenResponse, error)
	cloneTokens    func(context.Context, string) (*linkv1.GetPushTokenResponse, error)

	// runner is the boundary of the Sprint 5 actions. work holds their running commands, and
	// one slot per harness bounds descriptions. Creation has a separate slot.
	runner        runnerCommandOptions
	work          map[string]*runnerWork
	describing    map[string]bool
	describeQueue []queuedDescription
	creating      bool
	runnerDone    chan runnerCompletion
	// required is the fenced emitter of the process owner for required action reports. The
	// owner installs it before the first stream.
	required requiredEmitter

	// tests runs the test jobs of a machine with the role Tests (stage 2, part 11). Without it every
	// test command is unsupported. roles holds the roles and test slots of the applied standing,
	// for the reporter's scans, which run beside the owner.
	tests *testrun.Runner
	roles atomic.Uint64
}

func newCommandHandler(store *Store, scan func(context.Context, bool) (bool, error), send func(context.Context, *session, *linkv1.CommandResult) error, elapsed func() (time.Duration, error), logger *slog.Logger) *commandHandler {
	if elapsed == nil {
		elapsed = elapsedClock
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &commandHandler{
		store: store, scan: scan, send: send, elapsed: elapsed,
		warnStateConflict: func() { logger.Warn(conflictingStateMessage) },
		warnFolderBusy:    func() { logger.Warn("folder_command_refused", "code", "folder_reads_busy") },
		warnFault: func(id string, err error) {
			logger.Warn("agent_command_fault", "command_id", id, "cause", err.Error())
		},
		warnLabelsRefused: func(err error) { logger.Warn("file_labels_refused", "reason", err.Error()) },
		completed:         make(chan scanCompletion, 1),
		folderReads:       make(chan struct{}, 2),
		folderCompleted:   make(chan folderInspection, 1),
		work:              make(map[string]*runnerWork),
		runnerDone:        make(chan runnerCompletion, 1),
	}
}

func (h *commandHandler) setSession(s *session) {
	h.current = s
	h.clock = serverClock{}
	if s == nil {
		return
	}
	h.applyState(s.welcome.GetState())
	if sample := s.welcome.GetServerTime(); sample.IsValid() {
		h.clock = serverClock{
			serverTime:   sample.AsTime(),
			proofTime:    s.sentAt,
			proofOK:      s.sentAtOK && s.sentAt >= 0,
			receivedTime: s.receivedAt,
			receivedOK:   s.receivedAtOK && s.receivedAt >= 0,
			elapsed:      h.elapsed,
		}
	}
}

func (h *commandHandler) applyState(state *linkv1.MachineState) {
	switch {
	case state.GetRevision() > h.state.GetRevision():
		h.state = proto.CloneOf(state)
		h.storeRoles()
		if h.runner.previews != nil {
			approved := state.GetApproval() == linkv1.Approval_APPROVAL_APPROVED
			h.runner.previews.Withdraw(approved && state.GetRunsAgents(), approved && state.GetRunsPreviews())
		}
		if h.tests != nil && (!state.GetRunsTests() || state.GetApproval() != linkv1.Approval_APPROVAL_APPROVED) {
			// A new standing can arrive before the server's stop command,
			// including in the welcome after reconnecting.
			h.tests.StopAll()
		}
	case state.GetRevision() == h.state.GetRevision() && !proto.Equal(state, h.state):
		h.warnStateConflict()
	}
}

func (h *commandHandler) standing() *linkv1.MachineState {
	state := proto.CloneOf(h.state)
	if state != nil && state.Approval != linkv1.Approval_APPROVAL_APPROVED {
		state.Approval = linkv1.Approval_APPROVAL_WAITING
		state.Name = ""
	}
	return state
}

// handle uses the process context so work can finish across stream changes.
func (h *commandHandler) handle(ctx context.Context, msg *linkv1.Command) (restart bool, err error) {
	id, expiry := msg.GetId(), msg.GetExpiresAt()
	if !validLinkCommandID(id) || msg.GetAttempt() == 0 || !expiry.IsValid() || proto.Size(msg) > eventWireLimit {
		return false, ErrInvalidCommand
	}
	if h.current == nil {
		return false, errStream
	}
	// The runner is asked before the filter's lock, because the runner's lock comes before it
	// (issue 1872).
	kept := h.store.keptInheritedStart(id)
	unlock := sync.OnceFunc(h.filter.lockSecrets())
	defer unlock()
	if h.filter.containsSecret(id) {
		return false, ErrInvalidCommand
	}
	kind, err := runnerCommandKind(msg)
	if err != nil || kind != 0 && h.runnerKeysUnsafe(msg) {
		return false, ErrInvalidCommand
	}
	operationKind, err := folderOperationKind(msg)
	if err != nil || operationKind != 0 && h.folderOperationKeysUnsafe(msg) {
		return false, ErrInvalidCommand
	}
	onboardingKind, err := onboardingCommandKind(msg)
	if err != nil || onboardingKind != 0 && h.onboardingKeysUnsafe(msg) {
		return false, ErrInvalidCommand
	}
	testCommand, err := testCommandShape(msg)
	if err != nil || testCommand && h.testKeysUnsafe(msg) {
		return false, ErrInvalidCommand
	}
	pushAction, pushing := msg.GetAction().(*linkv1.Command_PushBranch)
	if pushing && (pushAction == nil || !h.validPush(pushAction.PushBranch)) {
		return false, ErrInvalidCommand
	}
	checkoutPush, pushingCheckout := msg.GetAction().(*linkv1.Command_PushCheckout)
	if pushingCheckout && (checkoutPush == nil || !h.validCheckoutPush(checkoutPush.PushCheckout)) {
		return false, ErrInvalidCommand
	}
	folderAction, isFolder := msg.GetAction().(*linkv1.Command_LookAtFolder)
	if isFolder {
		if folderAction == nil {
			return false, ErrInvalidCommand
		}
		operation := folderAction.LookAtFolder.GetOperationId()
		if !validLinkCommandID(operation) || h.filter.containsSecret(operation) {
			return false, ErrInvalidCommand
		}
	}
	attempt := commandAttempt{id: id, number: msg.GetAttempt(), session: h.current}
	cmd := Command{ID: id, ExpiresAt: expiry.AsTime()}
	if _, isSetState := msg.GetAction().(*linkv1.Command_SetState); isSetState {
		state := msg.GetSetState().GetState()
		if state.GetRevision() == 0 || !utf8.ValidString(state.GetName()) || strings.ContainsRune(state.GetName(), 0) {
			return false, ErrInvalidCommand
		}
		_, result, err := h.store.recordResult(cmd, []byte{byte(outcomeDone)}, true, h.clock.lowerBound())
		unlock()
		if err != nil {
			return false, err
		}
		if result.outcome == outcomeDone {
			h.applyState(state)
		}
		return false, h.reply(ctx, attempt, result)
	}
	if h.state.GetApproval() != linkv1.Approval_APPROVAL_APPROVED {
		return false, errCommandWhileWaiting
	}

	_, isScan := msg.GetAction().(*linkv1.Command_ScanHarnesses)
	_, isRestart := msg.GetAction().(*linkv1.Command_Restart)
	clock := h.clock
	admission := clock.upperBound()
	if admission.IsZero() {
		admission = cmd.ExpiresAt
	}

	lookupTime := admission
	scanBusy := isScan && h.active != nil
	folderBusy := isFolder && h.folder != nil
	if scanBusy || folderBusy {
		// At expiry, begin can find a receipt without reserving another worker.
		lookupTime = cmd.ExpiresAt
	}
	decision, saved, err := h.store.begin(cmd, lookupTime, kept)
	if err != nil {
		return false, err
	}
	if decision == DecisionExpired {
		if folderBusy && admission.Before(cmd.ExpiresAt) {
			return false, errFolderBusy
		}
		if scanBusy && admission.Before(cmd.ExpiresAt) {
			return false, errScanBusy
		}
		decision, saved, err = h.store.recordResult(cmd, []byte{byte(outcomeExpired)}, false, clock.lowerBound())
		if err != nil {
			return false, err
		}
		if decision == 0 {
			return false, h.reply(ctx, attempt, saved)
		}
	}

	// Preserve completed receipts, but check the current standing before any
	// new work, including handing an inherited command back to its keeper.
	if decision == DecisionRun || decision == DecisionAdopted {
		agents, tests, previews, _ := h.machineRoles()
		if !commandrole.Allowed(msg, agents, tests, previews) {
			unlock()
			return false, h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
	}
	switch decision {
	case DecisionReplay, DecisionInterrupted:
		unlock()
		return false, h.reply(ctx, attempt, saved)
	case DecisionRunning:
		if scan := h.active; scan != nil && scan.attempt.id == id && attempt.number >= scan.attempt.number {
			scan.attempt = attempt
		}
		if folder := h.folder; folder != nil && folder.attempt.id == id && attempt.number >= folder.attempt.number {
			folder.attempt = attempt
		}
		h.coalesceRunner(attempt)
		return false, nil
	case DecisionAdopted:
		// Only a command of an agent is adopted. It skips the expiry check: the runner hands it to
		// the keeper, which answers with its own outcome when it took the command, and the runner
		// applies the expiry only when the keeper never took it.
		if kind == 0 {
			return false, ErrStoreDamaged
		}
		unlock()
		return false, h.startRunner(ctx, attempt, msg, kind, clock, admission, cmd.ExpiresAt)
	case DecisionRun:
		if isScan {
			h.active = &activeScan{attempt: attempt}
			h.startScan(ctx, h.active, clock, admission, cmd.ExpiresAt)
			return false, nil
		}
		if testCommand {
			unlock()
			if !clock.canStart(admission, cmd.ExpiresAt) {
				return false, h.finishCommand(ctx, attempt, outcomeExpired)
			}
			return false, h.finishCommand(ctx, attempt, h.runTestCommand(msg))
		}
		if isFolder {
			unlock()
			h.startFolder(ctx, attempt, folderAction.LookAtFolder, clock, admission, cmd.ExpiresAt)
			return false, nil
		}
		if !clock.canStart(admission, cmd.ExpiresAt) {
			// The receipt's write takes the filter's lock again.
			unlock()
			return false, h.finishCommand(ctx, attempt, outcomeExpired)
		}
		if pushing {
			unlock()
			return false, h.startPush(ctx, attempt, pushAction.PushBranch, clock, admission, cmd.ExpiresAt)
		}
		if pushingCheckout {
			unlock()
			return false, h.startCheckoutPush(ctx, attempt, checkoutPush.PushCheckout, clock, admission, cmd.ExpiresAt)
		}
		if operationKind != 0 {
			// A folder operation of stage 1 runs with neither the filter nor the store locked.
			unlock()
			return false, h.startFolderOperation(ctx, attempt, msg, operationKind, clock, admission, cmd.ExpiresAt)
		}
		if onboardingKind != 0 {
			// The commands of the guided first run (2026-12-07) run in the same way.
			unlock()
			return false, h.startOnboardingCommand(ctx, attempt, msg, onboardingKind, clock, admission, cmd.ExpiresAt)
		}
		if kind != 0 {
			// Admission runs with neither the filter nor the store locked.
			unlock()
			return false, h.startRunner(ctx, attempt, msg, kind, clock, admission, cmd.ExpiresAt)
		}
		if isRestart {
			// A scan being joined can still need the filter at its report gate.
			unlock()
			return h.restart(ctx, attempt)
		}
		unlock()
		return false, h.finishCommand(ctx, attempt, outcomeUnsupported)
	default:
		return false, ErrStoreDamaged
	}
}

func validLinkCommandID(id string) bool {
	return validCommandID(id) && id[14] == '7' && strings.ContainsRune("89ab", rune(id[19]))
}

const folderPush runnerKind = folderPack + 1

const pushFailureLimit = 512

// validPush checks the command while the output filter is locked.
func (h *commandHandler) validPush(request *linkv1.PushBranch) bool {
	if request == nil || !validCommandID(request.GetFolderId()) || !importdestination.ValidCommit(request) ||
		!commandString(request.GetResolvedPath(), resolvedPathLimit) ||
		!optionalCommandString(request.FirstCommit, commitLimit) ||
		(request.GetVerifiedImport() == nil && !commandString(request.GetBranch(), worktreeBranchMax)) ||
		(request.GetVerifiedImport() != nil && (!importdestination.ValidPush(request) || !commandString(request.VerifiedImport.BaseBranch, worktreeBranchMax))) ||
		!commandString(request.GetRemoteBranch(), worktreeBranchMax) {
		return false
	}
	for _, value := range []string{request.GetFolderId(), request.GetResolvedPath(), request.GetFirstCommit(),
		request.GetBranch(), request.GetRemoteBranch(), request.GetImportCommit().GetTitle(), request.GetImportCommit().GetBaseBranch(),
		request.GetImportCommit().GetAuthor().GetName(), request.GetImportCommit().GetAuthor().GetEmail()} {
		if h.filter.containsSecret(value) {
			return false
		}
	}
	return true
}

func (h *commandHandler) startPush(ctx context.Context, attempt commandAttempt, request *linkv1.PushBranch,
	clock serverClock, admission, expiry time.Time) error {
	if h.pushTokens == nil {
		return h.finishCommand(ctx, attempt, outcomeUnsupported)
	}
	if h.runningFolderOperations(folderPush) != 0 {
		return h.finishPush(ctx, attempt, outcomeFailed, &linkv1.PushBranchResult{Failure: "Another push is running on this machine."})
	}
	h.work[attempt.id] = &runnerWork{attempt: attempt, kind: folderPush}
	machine := h.state.GetName()
	go func() {
		completion := runnerCompletion{id: attempt.id, outcome: outcomeExpired}
		if clock.canStart(admission, expiry) {
			completion.outcome = outcomeFailed
			runCtx, cancel := context.WithTimeout(ctx, 30*time.Minute)
			defer cancel()
			result, err := h.pushBranch(runCtx, request, machine)
			if err != nil {
				result = publish.FailedResult(err)
			} else {
				completion.outcome = outcomeDone
			}
			completion.push = result
		}
		h.complete(ctx, completion)
	}()
	return nil
}

func (h *commandHandler) pushBranch(ctx context.Context, request *linkv1.PushBranch, machine string) (*linkv1.PushBranchResult, error) {
	// The push asks for credentials only for the attached folder (issue 1718).
	checkout, _, err := folders.OpenAttached(ctx, request.GetResolvedPath(), folders.OnlyAttached(request.GetFolderTarget()))
	if err != nil {
		return nil, err
	}
	if checkout == nil {
		return nil, errors.New("The repository folder is missing or changed.")
	}
	defer checkout.Dir.Close()
	tokenCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	credentials, err := h.pushTokens.GetPushToken(tokenCtx, request.GetFolderId())
	cancel()
	if err != nil {
		var refusal *connect.Error
		if errors.Is(err, ErrCallRefused) && errors.As(err, &refusal) {
			if refusal.Code() == connect.CodeResourceExhausted && refusal.Meta().Get("Retry-After") != "" {
				return nil, publish.WaitForRateLimit(ctx, refusal.Meta())
			}
			return nil, errors.New(refusal.Message())
		}
		return nil, errors.New("The machine could not get push credentials.")
	}
	key := ""
	if request.GetImportCommit().GetAuthor().GetSign() {
		key = signing.ReadyKey(h.runnerStateDir())
	}
	return publish.Push(ctx, checkout.Path, request, credentials, machine, key)
}

func (h *commandHandler) finishPush(ctx context.Context, attempt commandAttempt, outcome linkv1.CommandOutcome, push *linkv1.PushBranchResult) error {
	result, err := func() (savedResult, error) {
		unlock := h.filter.lockSecrets()
		defer unlock()
		if h.filter.containsSecret(attempt.id) || h.filter.containsSecret(push.GetRemoteCommit()) ||
			h.filter.containsSecret(push.GetLocalCommit()) || h.filter.containsSecret(push.GetGitRemote().GetHead()) {
			return savedResult{}, ErrInvalidCommand
		}
		if push.GetFailure() != "" {
			push.Failure = h.filter.displayText(push.GetFailure(), pushFailureLimit)
		}
		if outcome == outcomeFailed && push.GetFailure() == "" && push.GetGitRemote() == nil {
			return h.store.finish(attempt.id, []byte{byte(outcome)}, h.clock.lowerBound())
		}
		payload, err := proto.Marshal(push)
		if err != nil {
			return savedResult{}, err
		}
		return h.store.finish(attempt.id, append([]byte{byte(outcome)}, payload...), h.clock.lowerBound())
	}()
	if err != nil {
		return err
	}
	return h.reply(ctx, attempt, result)
}

func (h *commandHandler) startScan(ctx context.Context, scan *activeScan, clock serverClock, admission, expiry time.Time) {
	ctx, scan.cancel = context.WithCancel(ctx)
	go func() {
		completion := scanCompletion{scan: scan, outcome: outcomeFailed}
		if ctx.Err() == nil {
			if clock.canStart(admission, expiry) {
				committed, err := h.scan(ctx, true)
				if err != nil && !errors.Is(err, context.Canceled) {
					completion.err = err
				} else if committed {
					completion.outcome = outcomeDone
				}
			} else {
				completion.outcome = outcomeExpired
			}
		}
		h.completed <- completion
	}()
}

func (h *commandHandler) completions() <-chan scanCompletion { return h.completed }

func (h *commandHandler) finishScan(ctx context.Context, completion scanCompletion) error {
	attempt, result, err := h.settleScan(completion)
	if err != nil {
		return err
	}
	return h.reply(ctx, attempt, result)
}

func (h *commandHandler) settleScan(completion scanCompletion) (commandAttempt, savedResult, error) {
	if h.active == nil || completion.scan != h.active {
		return commandAttempt{}, savedResult{}, nil
	}
	h.active.cancel()
	attempt := h.active.attempt
	h.active = nil
	if completion.err != nil {
		return commandAttempt{}, savedResult{}, completion.err
	}
	result, err := h.finishReceipt(attempt.id, completion.outcome)
	return attempt, result, err
}

// finishReceipt writes a command's finished receipt. The identifier is checked again under the
// filter's lock through the write, because the filter can learn it while the work runs. A command
// whose identifier became a secret keeps its started receipt and takes the invalid-frame path
// (issue 1697).
func (h *commandHandler) finishReceipt(id string, outcome linkv1.CommandOutcome) (savedResult, error) {
	unlock := h.filter.lockSecrets()
	defer unlock()
	if h.filter.containsSecret(id) {
		return savedResult{}, ErrInvalidCommand
	}
	return h.store.finish(id, []byte{byte(outcome)}, h.clock.lowerBound())
}

// stopScan joins an active worker and leaves its result for the owner to settle.
func (h *commandHandler) stopScan() scanCompletion {
	if h.active == nil {
		return scanCompletion{}
	}
	h.active.cancel()
	return <-h.completed
}

func (h *commandHandler) restart(ctx context.Context, attempt commandAttempt) (bool, error) {
	h.stopFolder()
	completion := h.stopScan()
	scanAttempt, scanResult, err := h.settleScan(completion)
	if err != nil {
		return false, err
	}
	result, err := h.finishReceipt(attempt.id, outcomeDone)
	if err != nil {
		return false, err
	}

	budget, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = h.reply(budget, scanAttempt, scanResult)
	_ = h.reply(budget, attempt, result)
	return true, nil
}

func (h *commandHandler) finishCommand(ctx context.Context, attempt commandAttempt, outcome linkv1.CommandOutcome) error {
	result, err := h.finishReceipt(attempt.id, outcome)
	if err != nil {
		return err
	}
	return h.reply(ctx, attempt, result)
}

func (h *commandHandler) reply(ctx context.Context, attempt commandAttempt, result savedResult) error {
	if attempt.session == nil || attempt.session != h.current {
		return nil
	}
	if result.outcome == linkv1.CommandOutcome_COMMAND_OUTCOME_UNSPECIFIED {
		return ErrStoreDamaged
	}
	push := result.push
	if push != nil {
		unlock := h.filter.lockSecrets()
		if h.filter.containsSecret(push.GetRemoteCommit()) || h.filter.containsSecret(push.GetLocalCommit()) ||
			h.filter.containsSecret(push.GetGitRemote().GetHead()) {
			unlock()
			return ErrInvalidCommand
		}
		if h.filter.containsSecret(push.GetFailure()) {
			push = proto.CloneOf(push)
			push.Failure = h.filter.displayText(push.GetFailure(), pushFailureLimit)
		}
		unlock()
	}
	return h.send(ctx, attempt.session, &linkv1.CommandResult{
		CommandId: attempt.id, Attempt: attempt.number, Outcome: result.outcome,
		LastEventNumber: result.lastEventNumber, PushBranch: push,
	})
}

// Bits of commandHandler.roles: the roles of the standing and, above them, its test slots.
const (
	roleAgentsBit   = 1 << 0
	roleTestsBit    = 1 << 1
	rolePreviewsBit = 1 << 2
	roleSlotShift   = 3
)

// storeRoles keeps the roles of the applied standing for readers beside the owner. A standing
// that names no role is the standing of a machine for agents: at least one role is on
// (stage 2, part 11, rule 2), and a server that sets no role gives a machine for agents.
func (h *commandHandler) storeRoles() {
	agents, tests := h.state.GetRunsAgents(), h.state.GetRunsTests()
	if !agents && !tests && !h.state.GetRunsPreviews() {
		agents = true
	}
	bits := uint64(h.state.GetTestSlots()) << roleSlotShift
	if agents {
		bits |= roleAgentsBit
	}
	if tests {
		bits |= roleTestsBit
	}
	if h.state.GetRunsPreviews() {
		bits |= rolePreviewsBit
	}
	h.roles.Store(bits)
}

// machineRoles returns whether the machine runs agents, tests and previews, and its test slots, of which 0
// means the number of processors. A machine without a standing runs agents.
func (h *commandHandler) machineRoles() (agents, tests, previews bool, slots uint32) {
	bits := h.roles.Load()
	if bits == 0 {
		return true, false, false, 0
	}
	return bits&roleAgentsBit != 0, bits&roleTestsBit != 0, bits&rolePreviewsBit != 0, uint32(bits >> roleSlotShift)
}

// Limits of the test commands, from link revision 4 as amended on 2026-12-02.
const (
	testDefinitionLimit = 16 << 10
	testItemLimit       = 1 << 10
	testPageLimit       = 40 << 10
	testSourceLimit     = 256 << 20
	testChangedPaths    = 500
)

// testCommandShape checks the shape of ListTests, RunTestPart and StopTestJob. It returns false for
// other actions. PackTestSource belongs to the folder commands.
func testCommandShape(msg *linkv1.Command) (bool, error) {
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_ListTests:
		list := action.ListTests
		if action == nil || list == nil || !validLinkCommandID(list.GetRunId()) || !validLinkCommandID(list.GetJobId()) ||
			!validTestSuiteKey(list.GetSuiteKey()) || !validTestOS(list.GetOs()) ||
			!validTestSource(list.GetTreeId(), list.GetSourceBytes(), list.GetSourceSha256()) ||
			!validTestDefinition(list.GetDefinition()) ||
			list.GetScope() < linkv1.TestScope_TEST_SCOPE_CHANGED || list.GetScope() > linkv1.TestScope_TEST_SCOPE_ALL ||
			len(list.GetChangedPaths()) > testChangedPaths || !validTestStrings(list.GetChangedPaths(), resolvedPathLimit) {
			return true, ErrInvalidCommand
		}
	case *linkv1.Command_RunTestPart:
		part := action.RunTestPart
		if action == nil || part == nil || !validLinkCommandID(part.GetRunId()) || !validLinkCommandID(part.GetJobId()) ||
			part.ListJobId != nil && !validLinkCommandID(part.GetListJobId()) ||
			!validTestSuiteKey(part.GetSuiteKey()) || !validTestOS(part.GetOs()) ||
			!validTestSource(part.GetTreeId(), part.GetSourceBytes(), part.GetSourceSha256()) ||
			!validTestDefinition(part.GetDefinition()) ||
			part.GetPages() == 0 || part.GetPage() >= part.GetPages() || !validTestItems(part.GetItems()) {
			return true, ErrInvalidCommand
		}
		for _, exception := range part.GetExceptions() {
			if exception == nil || !validTestItems([]string{exception.GetItem()}) {
				return true, ErrInvalidCommand
			}
		}
	case *linkv1.Command_StopTestJob:
		if action == nil || action.StopTestJob == nil || !validLinkCommandID(action.StopTestJob.GetJobId()) {
			return true, ErrInvalidCommand
		}
	default:
		return false, nil
	}
	return true, nil
}

func validTestSuiteKey(key string) bool {
	if key == "" || len(key) > 32 || key[0] < 'a' || key[0] > 'z' {
		return false
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func validTestOS(os string) bool { return os == "linux" || os == "macos" }

func validTestSource(tree string, size uint64, digest []byte) bool {
	if len(tree) != 40 && len(tree) != 64 {
		return false
	}
	for _, r := range tree {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return size > 0 && size <= testSourceLimit && len(digest) == 32
}

func validTestDefinition(text string) bool {
	return text != "" && validReportString(text, testDefinitionLimit)
}

// validTestItems checks one page of items: each valid text without a line break, at most 1 KiB,
// and the page at most 40 KiB.
func validTestItems(items []string) bool {
	total := 0
	for _, item := range items {
		total += len(item)
		if item == "" || !validReportString(item, testItemLimit) || strings.ContainsAny(item, "\r\n") {
			return false
		}
	}
	return total <= testPageLimit
}

func validTestStrings(values []string, limit int) bool {
	for _, value := range values {
		if !validReportString(value, limit) {
			return false
		}
	}
	return true
}

// testKeysUnsafe reports a correlation key of a test command that holds a known secret. The caller
// holds the filter lock.
func (h *commandHandler) testKeysUnsafe(msg *linkv1.Command) bool {
	var keys []string
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_ListTests:
		keys = []string{action.ListTests.GetRunId(), action.ListTests.GetJobId()}
	case *linkv1.Command_RunTestPart:
		keys = []string{action.RunTestPart.GetRunId(), action.RunTestPart.GetJobId()}
	case *linkv1.Command_StopTestJob:
		keys = []string{action.StopTestJob.GetJobId()}
	}
	for _, key := range keys {
		if h.filter.containsSecret(key) {
			return true
		}
	}
	return false
}

// A stop can still arrive after the machine lost Tests. Only listing or
// starting a part requires the role. The caller already checked approval.
func (h *commandHandler) runTestCommand(msg *linkv1.Command) linkv1.CommandOutcome {
	if h.tests == nil {
		return outcomeUnsupported
	}
	if stop := msg.GetStopTestJob(); stop != nil {
		return h.tests.Stop(stop.GetJobId())
	}
	_, tests, _, slots := h.machineRoles()
	if !tests {
		return outcomeUnsupported
	}
	return h.tests.Begin(msg, slots)
}
