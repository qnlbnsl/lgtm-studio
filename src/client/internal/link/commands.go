package link

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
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
	filter         *OutgoingFilter

	current   *session
	state     *linkv1.MachineState
	clock     serverClock
	active    *activeScan
	completed chan scanCompletion

	folderHome      string
	folder          *activeFolder
	folderReads     chan struct{}
	folderCompleted chan folderInspection

	// runner is the boundary of the Sprint 5 actions. work holds their running commands, and
	// one slot each bounds description and creation.
	runner     runnerCommandOptions
	work       map[string]*runnerWork
	describing bool
	// describeQueue holds the descriptions that wait for the running one, in their order. One
	// inventory write can ask for several harnesses at once, and each gets its description.
	describeQueue []queuedDescription
	creating      bool
	runnerDone    chan runnerCompletion
	// required is the fenced emitter of the process owner for required action reports. The
	// owner installs it before the first stream.
	required requiredEmitter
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

	switch decision {
	case DecisionReplay, DecisionInterrupted:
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
		if operationKind != 0 {
			// A folder operation of stage 1 runs with neither the filter nor the store locked.
			unlock()
			return false, h.startFolderOperation(ctx, attempt, msg, operationKind, clock, admission, cmd.ExpiresAt)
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
	return h.send(ctx, attempt.session, &linkv1.CommandResult{
		CommandId: attempt.id, Attempt: attempt.number, Outcome: result.outcome,
		LastEventNumber: result.lastEventNumber,
	})
}
