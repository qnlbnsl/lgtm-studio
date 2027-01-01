package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/commandrole"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/actions"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/previews"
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

// messageTextLimit bounds the text of a Prompt or a Steer: a message of commandTextLimit and 128
// bytes of the server's own text on top, the line of a possible repeat as one input (issue 194).
const messageTextLimit = commandTextLimit + 128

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
	// signIns runs the sign-in attempts of BeginSignIn, SignInInput and CancelSignIn.
	signIns signInRunner
	// fetch writes the files of a Prompt or a Steer into the runner's folder of the message and
	// checks them, before the link hands the message to the agent supervisor (stage 2, part 8). Nil fails a
	// message with files.
	fetch func(context.Context, *linkv1.Command) error
	// messages orders the messages of each agent while the files of one of them are fetched. The
	// owner makes it at the first message.
	messages *messageFetches
	// previews runs the previews of RunPreview and StopPreviewCommand (stage 2, part 9, sprint G).
	// Nil answers them unsupported.
	previews previewRunner
	// labels keeps the labels of FileLabels and writes info/exclude (stage 2, part 9, sprint J).
	// Nil answers the command unsupported.
	labels LabelsApplier
	// actions runs the actions of RunAction and CancelActionRun (stage 2, part 9, sprint F). Nil
	// answers them unsupported.
	actions actionRunner
}

// actionRunner is the runner of actions. Each call returns the outcome of its command at once, and
// the run reports its plan, steps and end through the emitter.
type actionRunner interface {
	Run(*linkv1.RunAction, actions.Emit) linkv1.CommandOutcome
	Cancel(*linkv1.CancelActionRun) linkv1.CommandOutcome
}

// actionBranchLimit bounds the branch of RunAction.
const actionBranchLimit = 255

// LabelsApplier keeps the labels of a repository. An error fails the command: done means that the
// runner stored the revision and wrote info/exclude.
type LabelsApplier interface {
	ApplyCommand(context.Context, *linkv1.FileLabels) error
}

// fileLabelsLimit is the most paths of FileLabels, and fileLabelsBudget bounds its Git runs.
const (
	fileLabelsLimit  = 2000
	fileLabelsBudget = 20 * time.Second
)

// previewRunner is the runner of previews. A start can defer its outcome until the process starts.
// Stops return at once and the preview reports its states through the emitter.
type previewRunner interface {
	Withdraw(agents, previews bool)
	Admit(*linkv1.RunPreview, previews.Emit, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), linkv1.CommandOutcome)
	Stop(*linkv1.StopPreviewCommand, previews.Emit) linkv1.CommandOutcome
}

// Limits of the preview commands, from the rules of "Previews".
const (
	previewCommandLimit = 1024
	previewPortMost     = 65535
)

// signInRunner is the runner's side of the sign-in attempts (stage 2, part 6, rules 63 to 66). Each
// call returns the outcome of its command at once. An attempt reports its output and its end
// through the emitter that BeginSignIn receives.
type signInRunner interface {
	BeginSignIn(*linkv1.BeginSignIn, agents.SignInEmitter) linkv1.CommandOutcome
	SignInInput(*linkv1.SignInInput) linkv1.CommandOutcome
	CancelSignIn(*linkv1.CancelSignIn) linkv1.CommandOutcome
}

// The sign-in folder limit is from link revision 4 as amended on 2026-12-02.
const loginFolderLimit = 8192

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
	runnerSignIn
	runnerSignInInput
	runnerSignInCancel
	runnerPreviewRun
	runnerPreviewStop
	runnerFileLabels
	runnerActionRun
	runnerActionCancel
	runnerDeleteSignInCredentials
	runnerCloseWhenIdle
)

// runnerWork is a command of Sprint 5 that runs outside the owner. The owner alone reads and
// changes it.
type runnerWork struct {
	describeHarness string
	attempt         commandAttempt
	kind            runnerKind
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
	push    *linkv1.PushBranchResult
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
			!commandString(start.GetHarness(), harnessSlugLimit) ||
			(start.GetGlobalChat() && !agents.ValidGlobalChatStart(start)) ||
			(!start.GetGlobalChat() && !commandString(start.GetResolvedPath(), resolvedPathLimit)) ||
			!optionalCommandString(start.FirstCommit, commitLimit) || !optionalCommandString(start.ModelId, choiceIDLimit) ||
			!optionalCommandString(start.EffortId, choiceIDLimit) ||
			start.GetPermissionLevel() < linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY ||
			start.GetPermissionLevel() > linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS ||
			!(commandMessage(start.GetGoal()) || resumeWithoutTurn(start)) || !validRevisionFourStart(start) ||
			start.GitIdentity != nil && !folders.ValidIdentity(start.GetGitIdentity()) {
			return 0, ErrInvalidCommand
		}
		return runnerStart, nil
	case *linkv1.Command_Prompt:
		prompt := action.Prompt
		if action == nil || prompt == nil || !validLinkCommandID(prompt.GetAgentId()) || !validLinkCommandID(prompt.GetStartId()) ||
			prompt.GetTurn() == 0 || !attachedMessage(prompt.GetText(), prompt.GetAttachments()) {
			return 0, ErrInvalidCommand
		}
		return runnerPrompt, nil
	case *linkv1.Command_Steer:
		steer := action.Steer
		if action == nil || steer == nil || !validLinkCommandID(steer.GetAgentId()) || !validLinkCommandID(steer.GetStartId()) ||
			steer.GetTurn() == 0 || steer.GetItem() == 0 || !attachedMessage(steer.GetText(), steer.GetAttachments()) {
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
	case *linkv1.Command_CloseWhenIdle:
		closing := action.CloseWhenIdle
		if action == nil || closing == nil || !validLinkCommandID(closing.GetAgentId()) || !validLinkCommandID(closing.GetStartId()) {
			return 0, ErrInvalidCommand
		}
		return runnerCloseWhenIdle, nil
	case *linkv1.Command_DescribeHarness:
		if action == nil || action.DescribeHarness == nil || !commandString(action.DescribeHarness.GetHarness(), 128) ||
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
	case *linkv1.Command_BeginSignIn:
		if action == nil || !validBeginSignIn(action.BeginSignIn) {
			return 0, ErrInvalidCommand
		}
		return runnerSignIn, nil
	case *linkv1.Command_SignInInput:
		if action == nil || !validCommandID(action.SignInInput.GetAttemptId()) || !agents.ValidSignInInput(action.SignInInput) {
			return 0, ErrInvalidCommand
		}
		return runnerSignInInput, nil
	case *linkv1.Command_CancelSignIn:
		if action == nil || action.CancelSignIn == nil || !validCommandID(action.CancelSignIn.GetAttemptId()) {
			return 0, ErrInvalidCommand
		}
		return runnerSignInCancel, nil
	case *linkv1.Command_DeleteSignInCredentials:
		if action == nil {
			return 0, ErrInvalidCommand
		}
		cleanup := action.DeleteSignInCredentials
		if cleanup.GetHarness() != "claude" && cleanup.GetHarness() != "antigravity" || !validCommandID(cleanup.GetSignInId()) || cleanup.GetThroughRevision() == 0 {
			return 0, ErrInvalidCommand
		}
		return runnerDeleteSignInCredentials, nil
	case *linkv1.Command_RunPreview:
		run := action.RunPreview
		if action == nil || run == nil || !commandrole.ValidPreviewScope(run) || !validCommandID(run.GetPreviewId()) ||
			!commandrole.RegisteredSite(run) && (run.UseRunningSite || !commandString(run.GetCheckoutPath(), resolvedPathLimit) || !filepath.IsAbs(run.GetCheckoutPath()) ||
				filepath.Clean(run.GetCheckoutPath()) != run.GetCheckoutPath() ||
				!commandString(run.GetCommand(), previewCommandLimit)) || run.GetPort() == 0 || run.GetPort() > previewPortMost {
			return 0, ErrInvalidCommand
		}
		return runnerPreviewRun, nil
	case *linkv1.Command_StopPreview:
		if action == nil || action.StopPreview == nil || !validCommandID(action.StopPreview.GetPreviewId()) {
			return 0, ErrInvalidCommand
		}
		return runnerPreviewStop, nil
	case *linkv1.Command_FileLabels:
		labels := action.FileLabels
		checkout := labels.GetCheckoutPath()
		if action == nil || labels == nil || !commandString(labels.GetFolderId(), 64) || len(labels.GetPaths()) > fileLabelsLimit ||
			!commandString(checkout, resolvedPathLimit) || !filepath.IsAbs(checkout) || filepath.Clean(checkout) != checkout {
			return 0, ErrInvalidCommand
		}
		return runnerFileLabels, nil
	case *linkv1.Command_RunAction:
		run := action.RunAction
		if action == nil || run == nil || !validCommandID(run.GetRunId()) ||
			!commandString(run.GetCheckoutPath(), resolvedPathLimit) || !filepath.IsAbs(run.GetCheckoutPath()) ||
			filepath.Clean(run.GetCheckoutPath()) != run.GetCheckoutPath() || !actions.ValidCommit(run.GetCommit()) ||
			!actions.ValidFile(run.GetFile()) || len(run.GetBranch()) > actionBranchLimit ||
			(run.GetBranch() != "" && !commandString(run.GetBranch(), actionBranchLimit)) {
			return 0, ErrInvalidCommand
		}
		return runnerActionRun, nil
	case *linkv1.Command_CancelActionRun:
		if action == nil || action.CancelActionRun == nil || !validCommandID(action.CancelActionRun.GetRunId()) {
			return 0, ErrInvalidCommand
		}
		return runnerActionCancel, nil
	default:
		return 0, nil
	}
}

// validBeginSignIn checks the shape of BeginSignIn: its attempt and sign-in, a harness, a method,
// and a login folder only for the method of an existing folder, absolute and clean. The runner
// judges whether it offers the harness and the method.
func validBeginSignIn(begin *linkv1.BeginSignIn) bool {
	if begin == nil || !validCommandID(begin.GetAttemptId()) || !validCommandID(begin.GetSignInId()) ||
		!commandString(begin.GetHarness(), 128) {
		return false
	}
	if begin.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_REGISTRY {
		return registryhome.ValidID(begin.GetHarness()) && begin.LoginFolder == nil
	}
	if begin.GetRestoreExisting() || !commandString(begin.GetHarness(), harnessSlugLimit) {
		return false
	}
	if begin.GetHarness() == "antigravity" && begin.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE {
		return false
	}
	if begin.GetHarness() == "cursor" {
		return begin.GetMethod() == linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL && begin.LoginFolder == nil
	}
	switch begin.GetMethod() {
	case linkv1.SignInMethod_SIGN_IN_METHOD_TERMINAL, linkv1.SignInMethod_SIGN_IN_METHOD_DEVICE_CODE:
		return begin.LoginFolder == nil
	case linkv1.SignInMethod_SIGN_IN_METHOD_EXISTING_FOLDER:
		folder := begin.GetLoginFolder()
		return begin.LoginFolder == nil ||
			commandString(folder, loginFolderLimit) && filepath.IsAbs(folder) && filepath.Clean(folder) == folder
	default:
		return false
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
	if g := start.GetCheckoutRecovery(); g != nil {
		if g.AgentId != start.AgentId || g.WorktreePath != start.ResolvedPath ||
			start.GetGlobalChat() || start.WorktreeBranch != nil || start.SharedClaimAgentId != nil ||
			start.GetFolderTarget().GetKind() != linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE ||
			folders.OnlyAttached(g.RepositoryTarget) == nil || !commandString(g.RepositoryPath, resolvedPathLimit) ||
			!commandString(g.Branch, worktreeBranchMax) {
			return false
		}
	}
	hash := start.GetInstructionsSha256()
	return agents.HarnessModelAllowed(start.GetHarness(), start.GetModelId()) &&
		optionalCommandString(start.ResumeSessionId, sessionIDLimit) &&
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
	return start.GetGoal() == "" && (start.ResumeSessionId != nil || start.ImportLead && start.WorktreeStartPoint != nil && !start.KeepCheckout) && start.GetOpeningTurn() == 0
}

// attachedMessage accepts the text and the files of a Prompt or a Steer: a nonblank text, or files
// with a text that may be blank (stage 2, part 8).
func attachedMessage(text string, files []*linkv1.MessageAttachment) bool {
	if len(files) == 0 {
		return len(text) <= messageTextLimit && utf8.ValidString(text) && strings.TrimSpace(text) != ""
	}
	return len(text) <= messageTextLimit && utf8.ValidString(text) && validMessageAttachments(files)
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
		if start.GetChatId() != "" {
			keys = append(keys, start.GetChatId())
		}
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
	case *linkv1.Command_CloseWhenIdle:
		keys = []string{action.CloseWhenIdle.GetAgentId(), action.CloseWhenIdle.GetStartId()}
	case *linkv1.Command_MakeRepository:
		keys = []string{action.MakeRepository.GetOperationId()}
	case *linkv1.Command_BeginSignIn:
		keys = []string{action.BeginSignIn.GetAttemptId(), action.BeginSignIn.GetSignInId()}
	case *linkv1.Command_SignInInput:
		keys = []string{action.SignInInput.GetAttemptId()}
	case *linkv1.Command_CancelSignIn:
		keys = []string{action.CancelSignIn.GetAttemptId()}
	case *linkv1.Command_RunPreview:
		keys = []string{action.RunPreview.GetPreviewId()}
	case *linkv1.Command_StopPreview:
		keys = []string{action.StopPreview.GetPreviewId()}
	case *linkv1.Command_FileLabels:
		keys = []string{action.FileLabels.GetFolderId()}
	case *linkv1.Command_RunAction:
		keys = []string{action.RunAction.GetRunId()}
	case *linkv1.Command_CancelActionRun:
		keys = []string{action.CancelActionRun.GetRunId()}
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
	case runnerStart, runnerPrompt, runnerSteer, runnerCancel, runnerStop, runnerAnswer, runnerSetLevel, runnerSetChoices, runnerCompact,
		runnerCloseWhenIdle:
		if h.runner.admit == nil {
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
		switch kind {
		case runnerPrompt, runnerSteer:
			if h.startMessage(ctx, attempt, msg, work, clock, expiry, canStart) {
				return nil
			}
		case runnerCancel:
			// The cancellation of a turn that a message begins whose files are still fetched ends
			// the fetch, and the message never reaches the runner.
			if cancel := msg.GetCancelTurn(); h.runner.messages.abort(cancel.GetStartId(), cancel.GetTurn()) {
				return h.finishCommand(ctx, attempt, outcomeDone)
			}
		case runnerStop:
			if !msg.GetStopAgent().GetMayRefuse() {
				h.runner.messages.abort(msg.GetStopAgent().GetStartId(), 0)
			}
		}
		run, err := h.runner.admit(msg, canStart)
		if err != nil {
			// An admission error is a local fault, such as evidence that could not be saved.
			// The owner stops and the started receipt stays for the next run.
			h.warnCommandFault(attempt.id, err)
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
		case h.runner.describe == nil || (!describedHarness(request.GetHarness()) && request.GetRegistryId() == ""):
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
		h.work[attempt.id] = work
		work.describeHarness = request.GetHarness()
		h.describeQueue = append(h.describeQueue, queuedDescription{
			id: attempt.id, request: request, clock: clock, admission: admission, expiry: expiry,
		})
		h.startQueuedDescription(ctx)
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
	case runnerSignIn, runnerSignInInput, runnerSignInCancel:
		return h.finishCommand(ctx, attempt, h.signInOutcome(msg, kind))
	case runnerDeleteSignInCredentials:
		cleaner, ok := h.runner.signIns.(interface {
			DeleteSignInCredentials(*linkv1.DeleteSignInCredentials) linkv1.CommandOutcome
		})
		if !ok {
			return h.finishCommand(ctx, attempt, outcomeUnsupported)
		}
		return h.finishCommand(ctx, attempt, cleaner.DeleteSignInCredentials(msg.GetDeleteSignInCredentials()))
	case runnerPreviewRun, runnerPreviewStop:
		run, outcome := h.previewCommand(msg, kind, canStart)
		if run == nil {
			return h.finishCommand(ctx, attempt, outcome)
		}
		h.work[attempt.id] = work
		go h.runAdmitted(ctx, attempt.id, run)
	case runnerFileLabels:
		return h.finishCommand(ctx, attempt, h.fileLabelsOutcome(ctx, msg.GetFileLabels()))
	case runnerActionRun, runnerActionCancel:
		return h.finishCommand(ctx, attempt, h.actionOutcome(msg, kind))
	default:
		return ErrStoreDamaged
	}
	return nil
}

// signInOutcome hands a sign-in command to the runner, which answers at once. An attempt reports
// through the fenced emitter of required reports.
func (h *commandHandler) signInOutcome(msg *linkv1.Command, kind runnerKind) linkv1.CommandOutcome {
	signIns := h.runner.signIns
	if signIns == nil || h.required == nil {
		return outcomeUnsupported
	}
	switch kind {
	case runnerSignIn:
		return signIns.BeginSignIn(msg.GetBeginSignIn(), agents.SignInEmitter(h.required))
	case runnerSignInInput:
		return signIns.SignInInput(msg.GetSignInInput())
	default:
		return signIns.CancelSignIn(msg.GetCancelSignIn())
	}
}

// Reserve a start before returning to the link. Stop can interrupt its sandbox check.
func (h *commandHandler) previewCommand(msg *linkv1.Command, kind runnerKind, canStart func() bool) (func(context.Context) (linkv1.CommandOutcome, error), linkv1.CommandOutcome) {
	held := h.runner.previews
	if held == nil || h.required == nil {
		return nil, outcomeUnsupported
	}
	if kind == runnerPreviewRun {
		return held.Admit(msg.GetRunPreview(), previews.Emit(h.required), canStart)
	}
	return nil, held.Stop(msg.GetStopPreview(), previews.Emit(h.required))
}

// actionOutcome hands an action command to the runner of actions, which answers at once. A run
// reports its plan, steps and end through the fenced emitter of required reports.
func (h *commandHandler) actionOutcome(msg *linkv1.Command, kind runnerKind) linkv1.CommandOutcome {
	held := h.runner.actions
	if held == nil || h.required == nil {
		return outcomeUnsupported
	}
	if kind == runnerActionRun {
		return held.Run(msg.GetRunAction(), actions.Emit(h.required))
	}
	return held.Cancel(msg.GetCancelActionRun())
}

// fileLabelsOutcome keeps the labels of a repository and writes info/exclude at once (stage 2, part
// 9, sprint J). The command is done when both happened.
func (h *commandHandler) fileLabelsOutcome(ctx context.Context, labels *linkv1.FileLabels) linkv1.CommandOutcome {
	if h.runner.labels == nil {
		return outcomeUnsupported
	}
	ctx, cancel := context.WithTimeout(ctx, fileLabelsBudget)
	defer cancel()
	if err := h.runner.labels.ApplyCommand(ctx, labels); err != nil {
		h.warnLabelsRefused(err)
		return outcomeFailed
	}
	return outcomeDone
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

// A queued description keeps its original deadline while waiting for a slot.
type queuedDescription struct {
	id                string
	request           *linkv1.DescribeHarness
	clock             serverClock
	admission, expiry time.Time
}

// Keep the order for each harness. A stalled installer must not block an
// unrelated login. Bound the number of simultaneous probes on small runners.
const maxDescriptions = 4

func (h *commandHandler) startQueuedDescription(ctx context.Context) {
	if h.describing == nil {
		h.describing = make(map[string]bool)
	}
	waiting := h.describeQueue[:0]
	for _, next := range h.describeQueue {
		if h.work[next.id] == nil {
			continue
		}
		key := next.request.GetHarness()
		if h.describing[key] || len(h.describing) >= maxDescriptions {
			waiting = append(waiting, next)
			continue
		}
		h.describing[key] = true
		go h.runDescription(ctx, next.id, next.request, next.clock, next.admission, next.expiry, h.required)
	}
	clear(h.describeQueue[len(waiting):])
	h.describeQueue = waiting
}

// runDescription checks the clock in the worker immediately before the probe.
func (h *commandHandler) runDescription(ctx context.Context, id string, request *linkv1.DescribeHarness, clock serverClock, admission, expiry time.Time, emit requiredEmitter) {
	completion := runnerCompletion{id: id, outcome: outcomeExpired}
	if now, ok := clock.startingAt(admission, expiry); ok {
		describeCtx, cancel := context.WithTimeout(ctx, expiry.Sub(now))
		if request.GetInstall() {
			describeCtx = agents.WithInstallOutput(describeCtx, installOutput(describeCtx, request.GetHarness(), emit))
			if request.Harness != "opencode" && emit != nil {
				describeCtx = agents.WithInstallProgress(describeCtx, func(progress *linkv1.HarnessInstallOutput) {
					progress.Harness, progress.CommandId = request.Harness, id
					_, _ = emit(describeCtx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_HarnessInstallOutput{HarnessInstallOutput: progress}})
				})
			}
		}
		described, err := h.runner.describe(describeCtx, id, request)
		cancel()
		if request.GetInstall() && ctx.Err() == nil && h.scan != nil {
			// After an installation the machine scans again, so that the harness counts as installed
			// (stage 2, part 10, rule 52).
			_, scanErr := h.scan(ctx, false)
			if err == nil {
				err = scanErr
			}
		}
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
			// A system executable can remain visible even when the Studio bundle failed.
			// Publish the diagnostic but never settle a failed update as installed. OpenCode can keep its
			// bundle while the owner's model server is away.
			if request.GetInstall() && (described.GetFailure() == linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_ADAPTER_MISSING ||
				request.Harness != "opencode" && described.GetFailure() == linkv1.HarnessDescriptionFailure_HARNESS_DESCRIPTION_FAILURE_OTHER) {
				completion.outcome = outcomeFailed
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	h.complete(ctx, completion)
}

// installOutputLimit is the most output in one HarnessInstallOutput.
const installOutputLimit = 32 << 10

// installOutput returns the writer of an installation's output, which sends each piece of at most
// 32 kibibytes as HarnessInstallOutput. The output only shows the installation's course, so a piece that
// cannot be sent is dropped and the installation goes on.
func installOutput(ctx context.Context, harness string, emit requiredEmitter) func([]byte) {
	return func(output []byte) {
		for len(output) > 0 && emit != nil && ctx.Err() == nil {
			piece := output[:min(len(output), installOutputLimit)]
			output = output[len(piece):]
			_, _ = emit(ctx, &linkv1.Event{HappenedAt: timestamppb.Now(), Report: &linkv1.Event_HarnessInstallOutput{
				HarnessInstallOutput: &linkv1.HarnessInstallOutput{Harness: harness, Output: bytes.Clone(piece)},
			}})
		}
	}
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
	made := &linkv1.RepositoryMade{OperationId: request.GetOperationId(), CommandId: id}
	facts, refusal, err := folders.MakeRepository(ctx, h.runner.repositoryRoot, request, folders.RepositoryOptions{
		StateDir:   h.runnerStateDir(),
		Report:     made,
		AfterStage: point("after-repository-stage"),
		Credentials: func(ctx context.Context) (*linkv1.GetPushTokenResponse, error) {
			if h.creationTokens == nil {
				return nil, ErrCallRefused
			}
			return h.creationTokens(ctx, request.OperationId)
		},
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
func (r *runnerRun) appendRequiredEvent(ctx context.Context, event *linkv1.Event) (uint64, error) {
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
		h.warnCommandFault(completion.id, completion.err)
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
		delete(h.describing, work.describeHarness)
		h.startQueuedDescription(ctx)
	case runnerRepository:
		h.creating = false
	case folderPush:
		if completion.push != nil {
			return h.finishPush(ctx, work.attempt, completion.outcome, completion.push)
		}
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

// warnCommandFault names the command whose local fault stops the runner. The line that ends the
// process names only the store.
func (h *commandHandler) warnCommandFault(id string, err error) {
	if h.warnFault != nil && !errors.Is(err, context.Canceled) {
		h.warnFault(id, err)
	}
}

// tryAppendEvent numbers one runner report without waiting. It returns zero while the
// handshake fence holds numbering or the outbox is full, and a number only after commit.
func (r *runnerRun) tryAppendEvent(ctx context.Context, event *linkv1.Event) (uint64, error) {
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
func (r *runnerRun) holdNumbering() {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	r.helloHeld = true
}

// releaseNumbering ends the fence after durable reconciliation or a failed attempt and
// wakes appenders that found it closed.
func (r *runnerRun) releaseNumbering() {
	r.numbering.Lock()
	defer r.numbering.Unlock()
	if r.helloHeld {
		r.helloHeld = false
		r.store.notifySpace()
	}
}

// messageFetches orders the messages of each agent while the files of one of them are fetched
// (stage 2, part 8). The runner fetches a message's files before it hands the message to the
// agent supervisor, which can take minutes; a later Prompt or Steer of the same agent waits for that hand-over,
// so that the agent supervisor receives an agent's messages in the server's order.
type messageFetches struct {
	mu sync.Mutex
	// tails is the latest message of each agent that was not handed over yet.
	tails map[string]*messageFetch
	// active holds every message that was not handed over yet.
	active map[*messageFetch]struct{}
}

// messageFetch is one message that waits for its files or for an earlier message of its agent.
type messageFetch struct {
	agent, start string
	// own is the turn that the message begins as a prompt: a Prompt's turn or a Steer's item.
	own uint64
	// handed is closed once the message was handed to the runner, or never will be.
	handed chan struct{}
	cancel context.CancelFunc
	// aborted and admitted are guarded by messageFetches.mu.
	aborted, admitted bool
}

// abort ends the fetches of the start's messages that were not handed over yet: with a turn, only
// the message that begins that turn; with zero, every message of the start. It reports whether it
// ended one. A nil list ends nothing.
func (m *messageFetches) abort(start string, turn uint64) bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	found := false
	for f := range m.active {
		if f.start == start && (turn == 0 || f.own == turn) && !f.admitted {
			f.aborted = true
			f.cancel()
			found = true
		}
	}
	return found
}

// handOver admits the message unless it was aborted, and lets the agent's next message go on.
func (m *messageFetches) handOver(f *messageFetch, admit func() (func(context.Context) (linkv1.CommandOutcome, error), error)) (func(context.Context) (linkv1.CommandOutcome, error), error, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	defer m.releaseLocked(f)
	if f.aborted {
		return nil, nil, false
	}
	f.admitted = true
	run, err := admit()
	return run, err, true
}

// release lets the agent's next message go on without a hand-over of f.
func (m *messageFetches) release(f *messageFetch) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.releaseLocked(f)
}

func (m *messageFetches) releaseLocked(f *messageFetch) {
	delete(m.active, f)
	if m.tails[f.agent] == f {
		delete(m.tails, f.agent)
	}
	select {
	case <-f.handed:
	default:
		close(f.handed)
	}
}

// messageOf returns the agent, the start, the turn that the message begins as a prompt, and the
// files of a Prompt or a Steer.
func messageOf(msg *linkv1.Command) (agent, start string, own uint64, files []*linkv1.MessageAttachment) {
	if prompt := msg.GetPrompt(); prompt != nil {
		return prompt.GetAgentId(), prompt.GetStartId(), prompt.GetTurn(), prompt.GetAttachments()
	}
	steer := msg.GetSteer()
	return steer.GetAgentId(), steer.GetStartId(), steer.GetItem(), steer.GetAttachments()
}

// startMessage runs a Prompt or a Steer that has files, or that follows a message of its agent that
// was not handed over yet: it fetches the files, and then hands the message to the runner. It
// reports false for a message that the owner admits at once. The fetch ends at the command's expiry.
func (h *commandHandler) startMessage(ctx context.Context, attempt commandAttempt, msg *linkv1.Command, work *runnerWork, clock serverClock, expiry time.Time, canStart func() bool) bool {
	agent, start, own, files := messageOf(msg)
	if h.runner.messages == nil {
		h.runner.messages = &messageFetches{tails: make(map[string]*messageFetch), active: make(map[*messageFetch]struct{})}
	}
	messages := h.runner.messages
	messages.mu.Lock()
	previous := messages.tails[agent]
	if len(files) == 0 && previous == nil {
		messages.mu.Unlock()
		return false
	}
	budget := time.Duration(0)
	if now := clock.upperBound(); !now.IsZero() {
		budget = max(expiry.Sub(now), 0)
	}
	fetchCtx, cancel := context.WithTimeout(ctx, budget)
	f := &messageFetch{agent: agent, start: start, own: own, handed: make(chan struct{}), cancel: cancel}
	messages.tails[agent] = f
	messages.active[f] = struct{}{}
	messages.mu.Unlock()
	h.work[attempt.id] = work
	go h.runMessage(ctx, fetchCtx, attempt.id, msg, messages, f, previous, h.runner.fetch, h.runner.admit, canStart)
	return true
}

// runMessage waits for the agent's earlier message, fetches the files, and hands the message to the
// runner. A fetch that fails, also by a cancellation, fails the message, and the server gives it the
// note that it did not reach the agent.
func (h *commandHandler) runMessage(ctx, fetchCtx context.Context, id string, msg *linkv1.Command, messages *messageFetches, f, previous *messageFetch,
	fetch func(context.Context, *linkv1.Command) error,
	admit func(*linkv1.Command, func() bool) (func(context.Context) (linkv1.CommandOutcome, error), error),
	canStart func() bool,
) {
	defer f.cancel()
	failed := runnerCompletion{id: id, outcome: outcomeFailed}
	if previous != nil {
		select {
		case <-previous.handed:
		case <-ctx.Done():
			messages.release(f)
			return
		}
	}
	if _, _, _, files := messageOf(msg); len(files) > 0 {
		err := errors.New("link: no fetch of attached files")
		if fetch != nil {
			err = fetch(fetchCtx, msg)
		}
		if ctx.Err() != nil {
			messages.release(f)
			return
		}
		if err != nil {
			messages.release(f)
			if !canStart() {
				failed.outcome = outcomeExpired
			}
			h.complete(ctx, failed)
			return
		}
	}
	run, err, handed := messages.handOver(f, func() (func(context.Context) (linkv1.CommandOutcome, error), error) {
		return admit(msg, canStart)
	})
	switch {
	case !handed || err == nil && run == nil:
		h.complete(ctx, failed)
	case err != nil:
		// An admission error is a local fault; the owner stops, as for a message without files.
		h.complete(ctx, runnerCompletion{id: id, err: err})
	default:
		h.runAdmitted(ctx, id, run)
	}
}

// fetchMessageFiles is the link's fetch of a message's files: it reads each file with
// ReadAttachment into the message's folder of the runner's state folder, and checks it there.
func (r *runnerRun) fetchMessageFiles(ctx context.Context, msg *linkv1.Command) error {
	calls := r.opts.Calls
	if calls == nil {
		return ErrCallUnavailable
	}
	agent, start, item, files := messageOf(msg)
	read := func(ctx context.Context, attachment string, offset uint64) ([]byte, uint64, error) {
		response, err := calls.ReadAttachment(ctx, agent, start, attachment, offset)
		if err != nil {
			return nil, 0, err
		}
		return response.GetData(), response.GetSize(), nil
	}
	root := agents.AttachmentsRoot(r.opts.Folder.Paths().Dir)
	return agents.FetchMessageFiles(ctx, root, agent, item, files, read)
}
