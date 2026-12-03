package link

import (
	"context"
	"crypto/sha256"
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
	worktreeBranchMax  = 255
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
	runnerSteer
	runnerAnswer
	runnerSetLevel
	runnerSetChoices
	runnerCompact
)

// runnerWork is a command of Sprint 5 that runs outside the owner. The owner alone reads and
// changes it.
type runnerWork struct {
	attempt commandAttempt
	kind    runnerKind
	// startID and turn name the target of a cancellation. The turn of a start is its opening
	// turn, which StartAgent.opening_turn names and which is 1 when the field is empty.
	startID string
	turn    uint64
	// waiting holds completed cancellations of this start's opening turn. Their receipts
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

// runnerCommandKind checks the shape of a Sprint 5 action, and of Steer from revision 4. It returns zero for other actions.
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
			!(commandMessage(start.GetGoal()) || resumeWithoutTurn(start)) || !validRevisionFourStart(start) {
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
	case *linkv1.Command_Steer:
		steer := action.Steer
		if action == nil || steer == nil || !validLinkCommandID(steer.GetAgentId()) || !validLinkCommandID(steer.GetStartId()) ||
			steer.GetTurn() == 0 || steer.GetItem() == 0 || !commandMessage(steer.GetText()) {
			return 0, ErrInvalidCommand
		}
		return runnerSteer, nil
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
	case *linkv1.Command_AnswerRequest:
		if action == nil || !validAnswerRequest(action.AnswerRequest) {
			return 0, ErrInvalidCommand
		}
		return runnerAnswer, nil
	case *linkv1.Command_SetLevel:
		level := action.SetLevel
		if action == nil || level == nil || !validLinkCommandID(level.GetAgentId()) || !validLinkCommandID(level.GetStartId()) ||
			level.GetLevel() < linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY ||
			level.GetLevel() > linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS {
			return 0, ErrInvalidCommand
		}
		return runnerSetLevel, nil
	case *linkv1.Command_SetChoices:
		choices := action.SetChoices
		if action == nil || choices == nil || !validLinkCommandID(choices.GetAgentId()) || !validLinkCommandID(choices.GetStartId()) ||
			!commandString(choices.GetModelId(), choiceIDLimit) || !optionalCommandString(choices.EffortId, choiceIDLimit) {
			return 0, ErrInvalidCommand
		}
		return runnerSetChoices, nil
	case *linkv1.Command_Compact:
		compact := action.Compact
		if action == nil || compact == nil || !validLinkCommandID(compact.GetAgentId()) || !validLinkCommandID(compact.GetStartId()) ||
			compact.GetTurn() == 0 {
			return 0, ErrInvalidCommand
		}
		return runnerCompact, nil
	case *linkv1.Command_DescribeHarness:
		if action == nil || action.DescribeHarness == nil || !commandString(action.DescribeHarness.GetHarness(), harnessSlugLimit) ||
			!optionalSignInID(action.DescribeHarness.SignInId) {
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

// The limits of an answer to a question, from link revision 4 as amended on 2026-12-01.
const (
	answerQuestionLimit = 4
	answerOptionLimit   = 8
	answerTextLimit     = 4096
	// answerChoiceLimit bounds a choice, which is the runner's number of one of the first sixteen
	// options of a request.
	answerChoiceLimit = 16
)

// validAnswerRequest checks the shape of AnswerRequest as the server checks it: its target, the
// runner's number of the request, and exactly one answer, whose option indexes are distinct. The
// runner judges whether the request offers the answer.
func validAnswerRequest(answer *linkv1.AnswerRequest) bool {
	if answer == nil || !validLinkCommandID(answer.GetAgentId()) || !validLinkCommandID(answer.GetStartId()) ||
		answer.GetRequest() == 0 || answer.GetRequest() > 1<<63-1 {
		return false
	}
	switch a := answer.GetAnswer().(type) {
	case *linkv1.AnswerRequest_Decision:
		return a.Decision == linkv1.RequestDecision_REQUEST_DECISION_ALLOW ||
			a.Decision == linkv1.RequestDecision_REQUEST_DECISION_DENY
	case *linkv1.AnswerRequest_Choice:
		return a.Choice < answerChoiceLimit
	case *linkv1.AnswerRequest_Answers:
		answers := a.Answers.GetAnswers()
		if len(answers) == 0 || len(answers) > answerQuestionLimit {
			return false
		}
		for _, answer := range answers {
			if answer == nil || len(answer.GetOptions()) > answerOptionLimit ||
				answer.Text != nil && !validReportString(answer.GetText(), answerTextLimit) {
				return false
			}
			var seen uint32
			for _, option := range answer.GetOptions() {
				if option >= answerOptionLimit || seen&(1<<option) != 0 {
					return false
				}
				seen |= 1 << option
			}
		}
		return true
	}
	return false
}

// validRevisionFourStart checks the fields that revision 4 adds to StartAgent. The runner judges
// the branch by Git's rules, and fails a start whose worktree it cannot make.
func validRevisionFourStart(start *linkv1.StartAgent) bool {
	hash := start.GetInstructionsSha256()
	return optionalCommandString(start.ResumeSessionId, sessionIDLimit) &&
		(len(hash) == 0 || len(hash) == sha256.Size) &&
		optionalCommandString(start.WorktreeBranch, worktreeBranchMax) &&
		(start.SharedClaimAgentId == nil || validLinkCommandID(start.GetSharedClaimAgentId())) &&
		optionalSignInID(start.SignInId)
}

// optionalSignInID accepts an absent sign-in or a lowercase UUID of 36 bytes (stage 2, part 6).
func optionalSignInID(id *string) bool {
	return id == nil || validCommandID(*id)
}

func commandString(value string, limit int) bool {
	return value != "" && validReportString(value, limit)
}

func optionalCommandString(value *string, limit int) bool {
	return value == nil || commandString(*value, limit)
}

// resumeWithoutTurn accepts the empty goal of a resume that writes no message: the start names a
// saved session, and its opening turn is 0. Stage 1 resumes an idle agent in this way.
func resumeWithoutTurn(start *linkv1.StartAgent) bool {
	return start.GetGoal() == "" && start.ResumeSessionId != nil && start.GetOpeningTurn() == 0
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
		start := action.StartAgent
		keys = []string{start.GetAgentId()}
		if start.ResumeSessionId != nil {
			keys = append(keys, start.GetResumeSessionId())
		}
		if start.SharedClaimAgentId != nil {
			keys = append(keys, start.GetSharedClaimAgentId())
		}
	case *linkv1.Command_Prompt:
		keys = []string{action.Prompt.GetAgentId(), action.Prompt.GetStartId()}
	case *linkv1.Command_Steer:
		keys = []string{action.Steer.GetAgentId(), action.Steer.GetStartId()}
	case *linkv1.Command_CancelTurn:
		keys = []string{action.CancelTurn.GetAgentId(), action.CancelTurn.GetStartId()}
	case *linkv1.Command_StopAgent:
		keys = []string{action.StopAgent.GetAgentId(), action.StopAgent.GetStartId()}
	case *linkv1.Command_AnswerRequest:
		keys = []string{action.AnswerRequest.GetAgentId(), action.AnswerRequest.GetStartId()}
	case *linkv1.Command_SetLevel:
		keys = []string{action.SetLevel.GetAgentId(), action.SetLevel.GetStartId()}
	case *linkv1.Command_SetChoices:
		keys = []string{action.SetChoices.GetAgentId(), action.SetChoices.GetStartId(), action.SetChoices.GetModelId()}
		if action.SetChoices.EffortId != nil {
			keys = append(keys, action.SetChoices.GetEffortId())
		}
	case *linkv1.Command_Compact:
		keys = []string{action.Compact.GetAgentId(), action.Compact.GetStartId()}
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
	case runnerStart, runnerPrompt, runnerSteer, runnerCancel, runnerStop, runnerAnswer, runnerSetLevel, runnerSetChoices, runnerCompact:
		if h.runner.admit == nil {
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
		run, err := h.runner.admit(msg, canStart)
		if err != nil {
			// An admission error is a local fault, such as evidence that could not be saved.
			// The owner stops and the started receipt stays for the next run.
			return err
		}
		if run == nil {
			return h.finishCommand(ctx, attempt, outcomeFailed)
		}
		if cancel := msg.GetCancelTurn(); cancel != nil {
			work.startID, work.turn = cancel.GetStartId(), cancel.GetTurn()
		}
		if start := msg.GetStartAgent(); start != nil {
			work.turn = max(start.GetOpeningTurn(), 1)
		}
		h.work[attempt.id] = work
		go h.runAdmitted(ctx, attempt.id, run)
	case runnerDescribe:
		request := msg.GetDescribeHarness()
		switch {
		case h.runner.describe == nil || !describedHarness(request.GetHarness()):
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
		h.work[attempt.id] = work
		if h.describing {
			// A description waits for the running one. Its expiry still counts while it waits.
			h.describeQueue = append(h.describeQueue, queuedDescription{
				id: attempt.id, request: request, clock: clock, admission: admission, expiry: expiry,
			})
			return nil
		}
		h.describing = true
		go h.runDescription(ctx, attempt.id, request, clock, admission, expiry, h.required)
	case runnerRepository:
		switch {
		case h.runner.initRepository == nil:
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		case h.creating:
			return h.finishCommand(ctx, attempt, outcomeFailed)
		}
		h.creating = true
		h.work[attempt.id] = work
		// An unavailable clock bounds staging by the grace alone. CanPublish refuses it.
		budget := creationGraceAfter
		if now := clock.upperBound(); !now.IsZero() {
			budget += max(expiry.Sub(now), 0)
		}
		go h.runCreation(ctx, attempt.id, msg.GetMakeRepository(), budget, canStart, h.required)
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

// runAdmitted runs admitted work. An error says that required local evidence is not durable,
// so it reaches the owner, which stops without a result. Only a nil error carries an outcome.
func (h *commandHandler) runAdmitted(ctx context.Context, id string, run func(context.Context) (linkv1.CommandOutcome, error)) {
	outcome, err := run(ctx)
	if ctx.Err() != nil {
		return
	}
	switch outcome {
	case outcomeDone, outcomeFailed, outcomeExpired, outcomeInterrupted:
	default:
		outcome = outcomeFailed
	}
	h.complete(ctx, runnerCompletion{id: id, outcome: outcome, err: err})
}

// startingAt samples the conservative clock once for a first effect. A zero sample means the
// clock is unavailable, and it never authorizes work.
func (c serverClock) startingAt(admission, expiry time.Time) (time.Time, bool) {
	now := c.upperBound()
	return now, !now.IsZero() && !now.Before(admission) && now.Before(expiry)
}

// runDescription checks the clock again in the worker immediately before the describer runs,
// and bounds the describer by the time left before expiry from that same sample.
// queuedDescription is a description that waits for the running one.
type queuedDescription struct {
	id                string
	request           *linkv1.DescribeHarness
	clock             serverClock
	admission, expiry time.Time
}

// startQueuedDescription starts the oldest waiting description whose command still runs.
func (h *commandHandler) startQueuedDescription(ctx context.Context) {
	for len(h.describeQueue) > 0 {
		next := h.describeQueue[0]
		h.describeQueue = h.describeQueue[1:]
		if h.work[next.id] == nil {
			continue
		}
		h.describing = true
		go h.runDescription(ctx, next.id, next.request, next.clock, next.admission, next.expiry, h.required)
		return
	}
}

func (h *commandHandler) runDescription(ctx context.Context, id string, request *linkv1.DescribeHarness, clock serverClock, admission, expiry time.Time, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if now, ok := clock.startingAt(admission, expiry); ok {
		describeCtx, cancel := context.WithTimeout(ctx, expiry.Sub(now))
		described, err := h.runner.describe(describeCtx, id, request)
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case err != nil || described == nil:
			if clock.canStart(admission, expiry) {
				completion.outcome = outcomeFailed
			}
		default:
			described = proto.CloneOf(described)
			described.CommandId, described.Harness = id, request.GetHarness()
			completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
				HappenedAt: timestamppb.Now(), Report: &linkv1.Event_HarnessDescribed{HarnessDescribed: described},
			})
		}
	}
	if ctx.Err() != nil {
		return
	}
	h.complete(ctx, completion)
}

func (h *commandHandler) runCreation(ctx context.Context, id string, request *linkv1.MakeRepository, budget time.Duration, canStart func() bool, emit requiredEmitter) {
	filter, checkpoint := h.filter, h.runner.checkpoint
	point := func(name string) func(context.Context) error {
		return func(ctx context.Context) error {
			if checkpoint == nil {
				return nil
			}
			return checkpoint(ctx, name, "", id, 0)
		}
	}
	// The budget bounds only the work before publication. CanPublish decides expiry there, and a
	// budget that ends preparation also expires the creation without a report. A creation that
	// published before expiry is verified, numbered and reported whatever the time, and only the
	// session's context ends it.
	facts, refusal, err := folders.MakeRepository(ctx, h.runner.repositoryRoot, request, folders.RepositoryOptions{
		SafeKey:           func(value string) bool { return !filter.ContainsSecret(value) },
		InitGit:           h.runner.initRepository,
		CanPublish:        canStart,
		BeforeRootRecheck: point(repositoryRecheck),
		AfterPublish:      point(repositoryCreated),
		PrepareTimeout:    max(budget, time.Nanosecond),
	})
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
		completion.outcome, completion.err = appendRequired(ctx, emit, &linkv1.Event{
			HappenedAt: timestamppb.Now(), Report: &linkv1.Event_RepositoryMade{RepositoryMade: made},
		})
		if ctx.Err() != nil {
			return
		}
	}
	h.complete(ctx, completion)
}

// requiredEmitter numbers a report that a done result needs. It returns only after the report
// has a positive durable number or cannot be numbered.
type requiredEmitter func(context.Context, *linkv1.Event) (uint64, error)

// errRequiredReportOwner says that no process owner numbers required reports.
var errRequiredReportOwner = errors.New("link: no owner numbers required reports")

// appendRequired numbers a required report through the fenced emitter of the process owner. A
// report that cannot fit in an event or cannot be represented fails the command. Other errors
// stop the link.
func appendRequired(ctx context.Context, emit requiredEmitter, event *linkv1.Event) (linkv1.CommandOutcome, error) {
	if emit == nil {
		return outcomeFailed, errRequiredReportOwner
	}
	number, err := emit(ctx, event)
	switch {
	case err == nil && number != 0:
		return outcomeDone, nil
	case err == nil:
		return outcomeFailed, errRequiredReportOwner
	case errors.Is(err, ErrEventTooLarge), errors.Is(err, errInvalidReport),
		errors.Is(err, ErrCredentialScreening), errors.Is(err, errStaleOutputFilter), errors.Is(err, ErrInvalidCommand):
		return outcomeFailed, nil
	default:
		return outcomeFailed, err
	}
}

// appendRequiredEvent is the one fenced emitter of required action reports. It takes the space
// broadcast before each nonblocking attempt, so a release of the Hello fence, an acknowledgement
// or an adoption after a refusal still wakes it. It waits with no lock held.
func (r *clientRun) appendRequiredEvent(ctx context.Context, event *linkv1.Event) (uint64, error) {
	for {
		space := r.store.spaceAvailable()
		number, err := r.tryAppendEvent(ctx, event)
		if err != nil || number != 0 {
			return number, err
		}
		select {
		case <-space:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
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
	if work.kind == runnerCancel {
		// The interrupted start commits its receipt before the cancellation of its goal. A resumed
		// start opens with a later turn than 1.
		if start := h.work[work.startID]; start != nil && start.kind == runnerStart && start.turn == work.turn {
			start.waiting = append(start.waiting, completion)
			return nil
		}
	}
	delete(h.work, completion.id)
	switch work.kind {
	case runnerDescribe:
		h.describing = false
		h.startQueuedDescription(ctx)
	case runnerRepository:
		h.creating = false
	}
	result, err := h.finishReceipt(completion.id, completion.outcome)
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
