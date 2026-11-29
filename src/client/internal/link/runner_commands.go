package link

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/qnlbnsl/lgtm-studio/src/client/internal/folders"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// Field limits of the Sprint 5 commands, from the frozen contract.
const (
	harnessSlugLimit   = 32
	resolvedPathLimit  = 8192
	commandTextLimit   = 32768
	repositoryNameMax  = 128
	describeHarness    = "claude"
	repositoryRecheck  = "before-repository-root-recheck"
	repositoryCreated  = "after-repository-created"
	creationGraceAfter = 5 * time.Second
)

// runnerCommandOptions is the boundary to the runner and the folder creator. The
// process composition supplies it. An absent callback answers its actions unsupported.
type runnerCommandOptions struct {
	// admit matches (*runner.Runner).Admit. The link calls it with no lock held.
	admit func(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error)
	// describe makes the description of the named command under a deadline at its expiry.
	describe func(context.Context, string, *linkv1.DescribeHarness) (*linkv1.HarnessDescribed, error)
	// repositoryRoot is the configured root under which creation makes a repository.
	repositoryRoot string
	// initRepository initializes the held staging directory.
	initRepository func(context.Context, *os.File) error
	// checkpoint observes named points of a command. Its arguments are the point, the agent,
	// the command identifier and a number.
	checkpoint func(context.Context, string, string, string, uint64) error
}

type runnerKind uint8

const (
	runnerStart runnerKind = 1 + iota
	runnerPrompt
	runnerCancel
	runnerStop
	runnerDescribe
	runnerRepository
)

// runnerWork is a command of Sprint 5 that runs outside the owner. The owner alone reads and
// changes it.
type runnerWork struct {
	attempt commandAttempt
	kind    runnerKind
	// startID and turn name the target of a cancellation.
	startID string
	turn    uint64
	// waiting holds completed cancellations of this start's first turn. Their receipts
	// commit after the start's receipt.
	waiting []runnerCompletion
}

type runnerCompletion struct {
	id      string
	outcome linkv1.CommandOutcome
	err     error
}

// setRunnerCommands installs the runner boundary before the first stream.
func (h *commandHandler) setRunnerCommands(opts runnerCommandOptions) { h.runner = opts }

func (h *commandHandler) runnerCompletions() <-chan runnerCompletion { return h.runnerDone }

// runnerCommandKind checks the shape of a Sprint 5 action. It returns zero for other actions.
func runnerCommandKind(msg *linkv1.Command) (runnerKind, error) {
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		start := action.StartAgent
		if action == nil || start == nil || !validLinkCommandID(start.GetAgentId()) ||
			!commandString(start.GetHarness(), harnessSlugLimit) || !commandString(start.GetResolvedPath(), resolvedPathLimit) ||
			!optionalCommandString(start.FirstCommit, commitLimit) || !optionalCommandString(start.ModelId, choiceIDLimit) ||
			!optionalCommandString(start.EffortId, choiceIDLimit) ||
			start.GetPermissionLevel() < linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY ||
			start.GetPermissionLevel() > linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS ||
			!commandMessage(start.GetGoal()) {
			return 0, ErrInvalidCommand
		}
		return runnerStart, nil
	case *linkv1.Command_Prompt:
		prompt := action.Prompt
		if action == nil || prompt == nil || !validLinkCommandID(prompt.GetAgentId()) || !validLinkCommandID(prompt.GetStartId()) ||
			prompt.GetTurn() == 0 || !commandMessage(prompt.GetText()) {
			return 0, ErrInvalidCommand
		}
		return runnerPrompt, nil
	case *linkv1.Command_CancelTurn:
		cancel := action.CancelTurn
		if action == nil || cancel == nil || !validLinkCommandID(cancel.GetAgentId()) || !validLinkCommandID(cancel.GetStartId()) ||
			cancel.GetTurn() == 0 {
			return 0, ErrInvalidCommand
		}
		return runnerCancel, nil
	case *linkv1.Command_StopAgent:
		stop := action.StopAgent
		if action == nil || stop == nil || !validLinkCommandID(stop.GetAgentId()) || !validLinkCommandID(stop.GetStartId()) {
			return 0, ErrInvalidCommand
		}
		return runnerStop, nil
	case *linkv1.Command_DescribeHarness:
		if action == nil || action.DescribeHarness == nil || !commandString(action.DescribeHarness.GetHarness(), harnessSlugLimit) {
			return 0, ErrInvalidCommand
		}
		return runnerDescribe, nil
	case *linkv1.Command_MakeRepository:
		made := action.MakeRepository
		if action == nil || made == nil || !validLinkCommandID(made.GetOperationId()) ||
			!commandString(made.GetName(), repositoryNameMax) || !commandString(made.GetExpectedRoot(), resolvedPathLimit) {
			return 0, ErrInvalidCommand
		}
		return runnerRepository, nil
	default:
		return 0, nil
	}
}

func commandString(value string, limit int) bool {
	return value != "" && validReportString(value, limit)
}

func optionalCommandString(value *string, limit int) bool {
	return value == nil || commandString(*value, limit)
}

// commandMessage accepts a nonblank goal or prompt. The text reaches the harness unchanged.
func commandMessage(text string) bool {
	return len(text) <= commandTextLimit && utf8.ValidString(text) && strings.TrimSpace(text) != ""
}

// runnerKeysUnsafe reports a correlation key that holds a known secret. The caller holds the
// filter lock. A checkout path that holds one is the runner's fixed folder-change refusal.
func (h *commandHandler) runnerKeysUnsafe(msg *linkv1.Command) bool {
	var keys []string
	switch action := msg.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		keys = []string{action.StartAgent.GetAgentId()}
	case *linkv1.Command_Prompt:
		keys = []string{action.Prompt.GetAgentId(), action.Prompt.GetStartId()}
	case *linkv1.Command_CancelTurn:
		keys = []string{action.CancelTurn.GetAgentId(), action.CancelTurn.GetStartId()}
	case *linkv1.Command_StopAgent:
		keys = []string{action.StopAgent.GetAgentId(), action.StopAgent.GetStartId()}
	case *linkv1.Command_MakeRepository:
		keys = []string{action.MakeRepository.GetOperationId()}
	}
	for _, key := range keys {
		if h.filter.containsSecret(key) {
			return true
		}
	}
	return false
}

// coalesceRunner moves the reply target of running work to a newer attempt.
func (h *commandHandler) coalesceRunner(attempt commandAttempt) {
	if work := h.work[attempt.id]; work != nil && attempt.number >= work.attempt.number {
		work.attempt = attempt
	}
}

// startRunner runs a fresh Sprint 5 command after its started receipt is saved. The caller
// holds no filter or store lock. Exact turn controls and stops run at once and never wait
// behind earlier work.
func (h *commandHandler) startRunner(ctx context.Context, attempt commandAttempt, msg *linkv1.Command, kind runnerKind, clock serverClock, admission, expiry time.Time) error {
	canStart := func() bool { return clock.canStart(admission, expiry) }
	work := &runnerWork{attempt: attempt, kind: kind}
	switch kind {
	case runnerStart, runnerPrompt, runnerCancel, runnerStop:
		if h.runner.admit == nil {
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
		run, err := h.runner.admit(msg, canStart)
		if err != nil || run == nil {
			return h.finishCommand(ctx, attempt, outcomeFailed)
		}
		if cancel := msg.GetCancelTurn(); cancel != nil {
			work.startID, work.turn = cancel.GetStartId(), cancel.GetTurn()
		}
		h.work[attempt.id] = work
		go h.runAdmitted(ctx, attempt.id, run)
	case runnerDescribe:
		request := msg.GetDescribeHarness()
		switch {
		case h.runner.describe == nil || request.GetHarness() != describeHarness:
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		case h.describing:
			return h.finishCommand(ctx, attempt, outcomeFailed)
		}
		h.describing = true
		h.work[attempt.id] = work
		budget := expiry.Sub(clock.upperBound())
		go h.runDescription(ctx, attempt.id, request, budget, canStart)
	case runnerRepository:
		switch {
		case h.runner.initRepository == nil:
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		case h.creating:
			return h.finishCommand(ctx, attempt, outcomeFailed)
		}
		h.creating = true
		h.work[attempt.id] = work
		budget := expiry.Sub(clock.upperBound()) + creationGraceAfter
		go h.runCreation(ctx, attempt.id, msg.GetMakeRepository(), budget, canStart)
	default:
		return ErrStoreDamaged
	}
	return nil
}

// complete hands a result to the owner. A stopping process leaves the started receipt for
// the next run to answer as interrupted.
func (h *commandHandler) complete(ctx context.Context, completion runnerCompletion) {
	select {
	case h.runnerDone <- completion:
	case <-ctx.Done():
	}
}

func (h *commandHandler) runAdmitted(ctx context.Context, id string, run func(context.Context) (linkv1.CommandOutcome, error)) {
	outcome, err := run(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		outcome = outcomeFailed
	}
	switch outcome {
	case outcomeDone, outcomeFailed, outcomeExpired, outcomeInterrupted:
	default:
		outcome = outcomeFailed
	}
	h.complete(ctx, runnerCompletion{id: id, outcome: outcome})
}

func (h *commandHandler) runDescription(ctx context.Context, id string, request *linkv1.DescribeHarness, budget time.Duration, canStart func() bool) {
	describeCtx, cancel := context.WithTimeout(ctx, max(budget, 0))
	described, err := h.runner.describe(describeCtx, id, request)
	cancel()
	completion := runnerCompletion{id: id, outcome: outcomeFailed}
	switch {
	case ctx.Err() != nil:
		return
	case err != nil || described == nil:
		if !canStart() {
			completion.outcome = outcomeExpired
		}
	default:
		described = proto.CloneOf(described)
		described.CommandId, described.Harness = id, request.GetHarness()
		completion.outcome, completion.err = h.appendRequired(ctx, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: described},
		})
	}
	h.complete(ctx, completion)
}

func (h *commandHandler) runCreation(ctx context.Context, id string, request *linkv1.MakeRepository, budget time.Duration, canStart func() bool) {
	filter, checkpoint := h.filter, h.runner.checkpoint
	point := func(name string) func(context.Context) error {
		return func(ctx context.Context) error {
			if checkpoint == nil {
				return nil
			}
			return checkpoint(ctx, name, "", id, 0)
		}
	}
	createCtx, cancel := context.WithTimeout(ctx, max(budget, 0))
	facts, refusal, err := folders.MakeRepository(createCtx, h.runner.repositoryRoot, request, folders.RepositoryOptions{
		SafeKey:           func(value string) bool { return !filter.ContainsSecret(value) },
		InitGit:           h.runner.initRepository,
		CanPublish:        canStart,
		BeforeRootRecheck: point(repositoryRecheck),
		AfterPublish:      point(repositoryCreated),
	})
	cancel()
	completion := runnerCompletion{id: id, outcome: outcomeFailed}
	switch {
	case ctx.Err() != nil:
		return
	case errors.Is(err, folders.ErrRepositoryExpired):
		completion.outcome = outcomeExpired
	case err != nil:
		// Publication may have happened. A fixed refusal would be untrue, so send no report.
	default:
		made := &linkv1.RepositoryMade{OperationId: request.GetOperationId(), CommandId: id}
		if facts != nil {
			made.Result = &linkv1.RepositoryMade_Facts{Facts: facts}
		} else {
			made.Result = &linkv1.RepositoryMade_Refusal{Refusal: refusal}
		}
		completion.outcome, completion.err = h.appendRequired(ctx, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RepositoryMade{RepositoryMade: made},
		})
	}
	h.complete(ctx, completion)
}

// appendRequired numbers the report that a done result needs. A report that cannot fit or
// cannot be represented fails the command. Other store errors stop the link.
func (h *commandHandler) appendRequired(ctx context.Context, event *linkv1.Event) (linkv1.CommandOutcome, error) {
	_, err := h.store.appendFilteredReport(ctx, h.filter, event)
	switch {
	case err == nil:
		return outcomeDone, nil
	case errors.Is(err, ErrOutboxFull), errors.Is(err, ErrEventTooLarge), errors.Is(err, errInvalidReport),
		errors.Is(err, ErrCredentialScreening), errors.Is(err, errStaleOutputFilter), errors.Is(err, ErrInvalidCommand):
		return outcomeFailed, nil
	default:
		return outcomeFailed, err
	}
}

// finishRunner saves the result after any required report and answers the newest attempt.
func (h *commandHandler) finishRunner(ctx context.Context, completion runnerCompletion) error {
	work := h.work[completion.id]
	if work == nil {
		return nil
	}
	if completion.err != nil {
		return completion.err
	}
	if work.kind == runnerCancel && work.turn == 1 {
		// The interrupted start commits its receipt before the cancellation of its goal.
		if start := h.work[work.startID]; start != nil && start.kind == runnerStart {
			start.waiting = append(start.waiting, completion)
			return nil
		}
	}
	delete(h.work, completion.id)
	switch work.kind {
	case runnerDescribe:
		h.describing = false
	case runnerRepository:
		h.creating = false
	}
	result, err := h.store.finish(completion.id, []byte{byte(completion.outcome)}, h.clock.lowerBound())
	if err != nil {
		return err
	}
	if err := h.reply(ctx, work.attempt, result); err != nil {
		return err
	}
	for _, waiting := range work.waiting {
		if err := h.finishRunner(ctx, waiting); err != nil {
			return err
		}
	}
	return nil
}

// tryAppendEvent numbers one runner report without waiting. It returns zero while the
// handshake fence holds numbering or the outbox is full, and a number only after commit.
func (r *clientRun) tryAppendEvent(ctx context.Context, event *linkv1.Event) (uint64, error) {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	if r.helloHeld {
		return 0, nil
	}
	if !r.prepared {
		// Recovery numbering after a failed first attempt seals the earlier run first.
		if err := r.store.sealInheritedAt(r.announcement.firstEventNumber-1, r.opts.Filter); err != nil {
			return 0, err
		}
		r.prepared = true
	}
	number, err := r.store.appendFilteredReport(ctx, r.opts.Filter, event)
	if errors.Is(err, ErrOutboxFull) {
		return 0, nil
	}
	return number, err
}

// holdNumbering fences runner appends before Hello samples the history bounds.
func (r *clientRun) holdNumbering() {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	r.helloHeld = true
}

// releaseNumbering ends the fence after durable reconciliation or a failed attempt and
// wakes appenders that found it closed.
func (r *clientRun) releaseNumbering() {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	if r.helloHeld {
		r.helloHeld = false
		r.store.notifySpace()
	}
}
