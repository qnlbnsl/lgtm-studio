package link

import (
	"bytes"
	"context"
	"crypto/sha256"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/qnlbnsl/lgtm-studio/src/contracts/agentactions"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/registryhome"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/sessionbackup"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/runnerpath"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	agentTextLimit    = 32_768
	resolvedPathLimit = 8_192
	// messageCommandLimit bounds the text of a Prompt or a Steer: a message of agentTextLimit and
	// 128 bytes of the server's own text on top, the line of a possible repeat that a resume after a
	// restart puts before a message it sends again, as one input (issue 194).
	messageCommandLimit = agentTextLimit + 128
)

func agentCommandAction(command *linkv1.Command) (string, *linkv1.Command, error) {
	switch action := command.GetAction().(type) {
	case *linkv1.Command_StartAgent:
		if action == nil || !validStartAgent(action.StartAgent) {
			break
		}
		start := action.StartAgent
		return string(CommandStartAgent), &linkv1.Command{
			Action: &linkv1.Command_StartAgent{StartAgent: &linkv1.StartAgent{
				LaunchPolicy: proto.CloneOf(start.LaunchPolicy), OwnerAccountRevision: start.OwnerAccountRevision,
				AgentId:                start.AgentId,
				ChatId:                 start.ChatId,
				GlobalChat:             start.GlobalChat,
				PromotionSourceAgentId: start.PromotionSourceAgentId,
				ImportLead:             start.ImportLead,
				RecoverImportBranch:    start.RecoverImportBranch,
				ImportRefreshCommit:    start.ImportRefreshCommit,
				TeamLead:               start.TeamLead,
				ImportWorker:           start.ImportWorker,
				CheckoutRecovery:       proto.CloneOf(start.CheckoutRecovery),
				MapTools:               start.MapTools,
				Harness:                start.Harness,
				ResolvedPath:           start.ResolvedPath,
				FirstCommit:            copyOptionalString(start.FirstCommit),
				PermissionLevel:        start.PermissionLevel,
				ModelId:                copyOptionalString(start.ModelId),
				EffortId:               copyOptionalString(start.EffortId),
				Goal:                   start.Goal,
				ResumeSessionId:        copyOptionalString(start.ResumeSessionId),
				RestoreSessionBackup:   start.RestoreSessionBackup,
				ToolSet:                start.ToolSet,
				InstructionsSha256:     bytes.Clone(start.InstructionsSha256),
				WorktreeBranch:         copyOptionalString(start.WorktreeBranch),
				WorktreeStartPoint:     copyOptionalString(start.WorktreeStartPoint),
				TestBaseBranch:         start.TestBaseBranch,
				SharedClaimAgentId:     copyOptionalString(start.SharedClaimAgentId),
				OpeningTurn:            start.OpeningTurn,
				AccountId:              copyOptionalString(start.AccountId),
				ReadOnlyFolders:        append([]string(nil), start.ReadOnlyFolders...),
				SignInId:               copyOptionalString(start.SignInId),
				GitIdentity:            copyGitIdentity(start.GitIdentity),
				RemoveCredits:          start.RemoveCredits,
				// The hash of the agent files and the approved repository files. Stage 2, part 10.
				FilesSha256:             bytes.Clone(start.FilesSha256),
				ApprovedRepositoryFiles: cloneHashes(start.ApprovedRepositoryFiles),
				RunMode:                 start.RunMode, TerminalId: copyOptionalString(start.TerminalId), WriterFence: start.WriterFence,
				// A start of a change of run mode keeps the checkout (rule 5 of the interactive parity design).
				KeepCheckout: start.KeepCheckout,
				// The folder in which the start runs (issues 1718 and 2033).
				FolderTarget: foldertarget.Copy(start.GetFolderTarget()),
				Tools:        slices.Clone(start.Tools),
			}},
		}, nil
	case *linkv1.Command_Prompt:
		if action == nil || action.Prompt == nil {
			break
		}
		prompt := action.Prompt
		if !validAgentTarget(prompt.AgentId, prompt.StartId) || !validCommandTurn(prompt.Turn) ||
			prompt.DispatchOrder > math.MaxInt64 || len(prompt.ClosingRequestId) > 64 ||
			!validReportText(prompt.Text, messageCommandLimit) || !validMessageBody(prompt.Text, prompt.Attachments) {
			break
		}
		return string(CommandPrompt), &linkv1.Command{
			Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
				AgentId: prompt.AgentId, StartId: prompt.StartId, Turn: prompt.Turn, Text: prompt.Text,
				Attachments: copyMessageAttachments(prompt.Attachments), DispatchOrder: prompt.DispatchOrder,
				ClosingRequestId: prompt.ClosingRequestId,
			}},
		}, nil
	case *linkv1.Command_Steer:
		if action == nil || action.Steer == nil {
			break
		}
		steer := action.Steer
		if !validAgentTarget(steer.AgentId, steer.StartId) || !validCommandTurn(steer.Turn) ||
			!validCommandTurn(steer.Item) || !validReportText(steer.Text, messageCommandLimit) || !validMessageBody(steer.Text, steer.Attachments) {
			break
		}
		return string(CommandSteer), &linkv1.Command{
			Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
				AgentId: steer.AgentId, StartId: steer.StartId, Turn: steer.Turn, Item: steer.Item, Text: steer.Text,
				Attachments: copyMessageAttachments(steer.Attachments), SteerOnly: steer.SteerOnly,
			}},
		}, nil
	case *linkv1.Command_CancelTurn:
		if action == nil || action.CancelTurn == nil {
			break
		}
		cancel := action.CancelTurn
		if !validAgentTarget(cancel.AgentId, cancel.StartId) || !validCommandTurn(cancel.Turn) {
			break
		}
		return string(CommandCancelTurn), &linkv1.Command{
			Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
				AgentId: cancel.AgentId, StartId: cancel.StartId, Turn: cancel.Turn,
			}},
		}, nil
	case *linkv1.Command_StopAgent:
		if action == nil || action.StopAgent == nil {
			break
		}
		stop := action.StopAgent
		if !validAgentTarget(stop.AgentId, stop.StartId) {
			break
		}
		return string(CommandStopAgent), &linkv1.Command{
			Action: &linkv1.Command_StopAgent{StopAgent: &linkv1.StopAgent{
				AgentId: stop.AgentId, StartId: stop.StartId, KeepCheckout: stop.KeepCheckout, MayRefuse: stop.MayRefuse, HarnessUpdate: stop.HarnessUpdate,
			}},
		}, nil
	case *linkv1.Command_CloseWhenIdle:
		if action == nil || action.CloseWhenIdle == nil {
			break
		}
		closeIdle := action.CloseWhenIdle
		if !validAgentTarget(closeIdle.AgentId, closeIdle.StartId) {
			break
		}
		return string(CommandCloseWhenIdle), &linkv1.Command{
			Action: &linkv1.Command_CloseWhenIdle{CloseWhenIdle: &linkv1.CloseWhenIdle{
				AgentId: closeIdle.AgentId, StartId: closeIdle.StartId,
			}},
		}, nil
	case *linkv1.Command_DescribeHarness:
		if action == nil || !(agentHarness(action.DescribeHarness.GetHarness()) || registryhome.ValidID(action.DescribeHarness.GetHarness()) && action.DescribeHarness.GetRegistryId() != "") ||
			(action.DescribeHarness.GetRegistryId() != "" && (!registryhome.ValidID(action.DescribeHarness.GetRegistryId()) || action.DescribeHarness.GetSignInId() == "")) ||
			!validOptionalSignInID(action.DescribeHarness.SignInId) {
			break
		}
		return string(CommandDescribeHarness), &linkv1.Command{
			Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{
				Harness: action.DescribeHarness.Harness, LocalModelUrl: action.DescribeHarness.LocalModelUrl,
				SignInId: copyOptionalString(action.DescribeHarness.SignInId),
				Install:  action.DescribeHarness.Install, RegistryId: action.DescribeHarness.RegistryId, AccountRevision: action.DescribeHarness.AccountRevision,
			}},
		}, nil
	case *linkv1.Command_MakeRepository:
		if action == nil || action.MakeRepository == nil {
			break
		}
		makeRepo := action.MakeRepository
		if !runUUID.MatchString(makeRepo.OperationId) || !validRepositoryName(makeRepo.Name) ||
			!ValidCreationRoot(makeRepo.ExpectedRoot, makeRepo.Name, makeRepo.UseWorkspace) {
			break
		}
		return string(CommandMakeRepository), &linkv1.Command{
			Action: &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
				Seed: makeRepo.Seed, OperationId: makeRepo.OperationId, Name: makeRepo.Name, ExpectedRoot: makeRepo.ExpectedRoot, UseWorkspace: makeRepo.UseWorkspace,
			}},
		}, nil
	case *linkv1.Command_CloneRepository:
		if action == nil {
			break
		}
		if clone := cleanCloneRepository(action.CloneRepository); clone != nil {
			return string(CommandCloneRepository), &linkv1.Command{
				Action: &linkv1.Command_CloneRepository{CloneRepository: clone},
			}, nil
		}
	case *linkv1.Command_MergeBranch:
		if action == nil {
			break
		}
		if merge := cleanMergeBranch(action.MergeBranch); merge != nil {
			return string(CommandMergeBranch), &linkv1.Command{
				Action: &linkv1.Command_MergeBranch{MergeBranch: merge},
			}, nil
		}
	case *linkv1.Command_ReadBranchLog:
		if action == nil {
			break
		}
		if read := cleanReadBranchLog(action.ReadBranchLog); read != nil {
			return string(CommandReadBranchLog), &linkv1.Command{
				Action: &linkv1.Command_ReadBranchLog{ReadBranchLog: read},
			}, nil
		}
	case *linkv1.Command_AnswerRequest:
		if action == nil {
			break
		}
		if answer := cleanAnswerRequest(action.AnswerRequest); answer != nil {
			return string(CommandAnswerRequest), &linkv1.Command{
				Action: &linkv1.Command_AnswerRequest{AnswerRequest: answer},
			}, nil
		}
	case *linkv1.Command_SetLevel:
		if action == nil || action.SetLevel == nil {
			break
		}
		level := action.SetLevel
		if !validAgentTarget(level.AgentId, level.StartId) || !validPermissionLevel(level.Level) {
			break
		}
		return string(CommandSetLevel), &linkv1.Command{
			Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
				AgentId: level.AgentId, StartId: level.StartId, Level: level.Level,
			}},
		}, nil
	case *linkv1.Command_SetChoices:
		if action == nil || action.SetChoices == nil {
			break
		}
		choices := action.SetChoices
		if !validAgentTarget(choices.AgentId, choices.StartId) || !validRequiredReportText(choices.ModelId, 128) ||
			!validOptionalReportText(choices.EffortId, 128) {
			break
		}
		return string(CommandSetChoices), &linkv1.Command{
			Action: &linkv1.Command_SetChoices{SetChoices: &linkv1.SetChoices{
				AgentId: choices.AgentId, StartId: choices.StartId, ModelId: choices.ModelId,
				EffortId: copyOptionalString(choices.EffortId),
			}},
		}, nil
	case *linkv1.Command_Compact:
		if action == nil || action.Compact == nil {
			break
		}
		compact := action.Compact
		if !validAgentTarget(compact.AgentId, compact.StartId) || !validCommandTurn(compact.Turn) {
			break
		}
		return string(CommandCompact), &linkv1.Command{
			Action: &linkv1.Command_Compact{Compact: &linkv1.Compact{
				AgentId: compact.AgentId, StartId: compact.StartId, Turn: compact.Turn,
			}},
		}, nil
	}
	return "", nil, ErrInvalidMessage
}

// The bounds of a request and its answer. Stage 1, part 2.
const (
	requestQuestionLimit = 4
	requestOptionLimit   = 8
	requestAnswerText    = 4_096
)

// cleanAnswerRequest returns a copy of a valid answer with only its declared fields, or nil.
// A decision allows or denies. A choice names any option number of the runner. Answers to a form
// hold one to four answers, each with distinct option indexes below eight and an optional text.
func cleanAnswerRequest(answer *linkv1.AnswerRequest) *linkv1.AnswerRequest {
	if answer == nil || !validAgentTarget(answer.AgentId, answer.StartId) || !validCommandTurn(answer.Request) {
		return nil
	}
	clean := &linkv1.AnswerRequest{AgentId: answer.AgentId, StartId: answer.StartId, Request: answer.Request}
	switch body := answer.Answer.(type) {
	case *linkv1.AnswerRequest_Decision:
		if body == nil || (body.Decision != linkv1.RequestDecision_REQUEST_DECISION_ALLOW &&
			body.Decision != linkv1.RequestDecision_REQUEST_DECISION_DENY) {
			return nil
		}
		clean.Answer = &linkv1.AnswerRequest_Decision{Decision: body.Decision}
	case *linkv1.AnswerRequest_Choice:
		if body == nil {
			return nil
		}
		clean.Answer = &linkv1.AnswerRequest_Choice{Choice: body.Choice}
	case *linkv1.AnswerRequest_Answers:
		if body == nil || body.Answers == nil {
			return nil
		}
		given := body.Answers.Answers
		if len(given) == 0 || len(given) > requestQuestionLimit {
			return nil
		}
		answers := make([]*linkv1.QuestionAnswer, 0, len(given))
		for _, one := range given {
			if one == nil || len(one.Options) > requestOptionLimit ||
				!validOptionalReportText(one.Text, requestAnswerText) {
				return nil
			}
			var seen [requestOptionLimit]bool
			for _, option := range one.Options {
				if option >= requestOptionLimit || seen[option] {
					return nil
				}
				seen[option] = true
			}
			answers = append(answers, &linkv1.QuestionAnswer{
				Options: append([]uint32(nil), one.Options...), Text: copyOptionalString(one.Text),
			})
		}
		clean.Answer = &linkv1.AnswerRequest_Answers{Answers: &linkv1.QuestionAnswers{Answers: answers}}
	default:
		return nil
	}
	return clean
}

// validPermissionLevel accepts the five levels from Read only through Full access.
func validPermissionLevel(level linkv1.PermissionLevel) bool {
	return level >= linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
		level <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS
}

var refreshCommit = regexp.MustCompile("^[0-9a-f]{40}([0-9a-f]{24})?$")

func validStartAgent(start *linkv1.StartAgent) bool {
	return start != nil && runUUID.MatchString(start.AgentId) && agentHarness(start.Harness) &&
		(start.OwnerAccountRevision == 0 || start.SignInId != nil && start.LaunchPolicy == nil && start.RunMode != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE) &&
		validStartScope(start) && validCheckoutRecovery(start) &&
		(start.ImportRefreshCommit == "" || start.ImportLead && !start.TeamLead && (start.RecoverImportBranch || start.CheckoutRecovery != nil) && refreshCommit.MatchString(start.ImportRefreshCommit)) &&
		validOptionalReportText(start.FirstCommit, 128) &&
		validOptionalReportText(start.ModelId, 128) && validOptionalReportText(start.EffortId, 128) &&
		validOptionalReportText(start.ResumeSessionId, 256) &&
		(!start.RestoreSessionBackup || (start.Harness == "claude" || start.Harness == "codex") && sessionbackup.ValidID(start.GetResumeSessionId()) && start.SignInId != nil && start.RunMode != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE) &&
		(len(start.InstructionsSha256) == 0 || len(start.InstructionsSha256) == sha256.Size) &&
		(start.WorktreeBranch == nil || validWorktreeBranch(*start.WorktreeBranch)) &&
		// A start point is a commit or a local branch, and a commit's hexadecimal name passes the
		// rules of a branch name too.
		(start.TestBaseBranch == "" || validWorktreeBranch(start.TestBaseBranch)) &&
		(start.WorktreeStartPoint == nil || validWorktreeBranch(*start.WorktreeStartPoint)) &&
		start.ToolSet >= linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED &&
		(start.ToolSet <= linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT || start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE || start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_STARTER) &&
		(start.SharedClaimAgentId == nil || runUUID.MatchString(*start.SharedClaimAgentId)) &&
		start.PermissionLevel >= linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
		start.PermissionLevel <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS &&
		validReportText(start.Goal, agentTextLimit) && validStartGoal(start) &&
		start.OpeningTurn <= math.MaxInt64 &&
		(start.AccountId == nil || usageAccountID.MatchString(*start.AccountId)) &&
		validReadOnlyFolders(start.ReadOnlyFolders) && validOptionalSignInID(start.SignInId) &&
		(len(start.FilesSha256) == 0 || len(start.FilesSha256) == sha256.Size) &&
		validApprovedRepositoryFiles(start.ApprovedRepositoryFiles) && validStartWriter(start) && validStartTools(start.Tools)
}

// validStartTools accepts the names of Studio's tools, each one once.
func validStartTools(tools []string) bool {
	seen := map[string]bool{}
	for _, tool := range tools {
		if _, known := agentactions.Of(tool); !known || seen[tool] {
			return false
		}
		seen[tool] = true
	}
	return true
}

// Recovery always refers to the starting agent's own saved worktree.
func validCheckoutRecovery(start *linkv1.StartAgent) bool {
	g := start.CheckoutRecovery
	if g == nil {
		return true
	}
	return start.ChatId == "" && start.WorktreeBranch == nil && start.SharedClaimAgentId == nil &&
		g.AgentId == start.AgentId && g.WorktreePath == start.ResolvedPath &&
		validWorktreeBranch(g.Branch) && validStartFolder(g.RepositoryPath) &&
		start.FolderTarget.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_WORKTREE &&
		g.RepositoryTarget.GetKind() == linkv1.FolderTargetKind_FOLDER_TARGET_KIND_ATTACHED &&
		g.RepositoryTarget.FolderId != "" && foldertarget.ValidRoots(g.RepositoryTarget.RootCommits) &&
		slices.Equal(start.FolderTarget.RootCommits, g.RepositoryTarget.RootCommits)
}

// A global chat has no checkout and can only use a managed sign-in in read-only
// mode. Scoped chats share the existing checkout of the canonical agent.
//
// The owner decided on 2026-12-15 that Architecture has a dedicated agent. Its start is a global
// chat that carries the Architecture tool set and nothing else: no checkout, read-only, a managed
// sign-in. No other start may carry that tool set.
func validStartScope(start *linkv1.StartAgent) bool {
	starter := start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_STARTER
	if starter && (!start.GlobalChat || len(start.Tools) != 1 || start.Tools[0] != "propose_starter") {
		return false
	}
	architecture := start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE
	if start.ChatId == "" {
		return !start.GlobalChat && !architecture && start.ToolSet != linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT &&
			validStartFolder(start.ResolvedPath) &&
			(start.PromotionSourceAgentId == "" || start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD &&
				runUUID.MatchString(start.PromotionSourceAgentId) && start.PromotionSourceAgentId != start.AgentId)
	}
	if !runUUID.MatchString(start.ChatId) || start.PromotionSourceAgentId != "" ||
		start.WorktreeBranch != nil || start.WorktreeStartPoint != nil {
		return false
	}
	if !start.GlobalChat {
		return validResolvedPath(start.ResolvedPath) && start.SharedClaimAgentId != nil &&
			start.GetSharedClaimAgentId() != start.AgentId &&
			(start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY ||
				start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT)
	}
	return (start.Harness == "claude" || start.Harness == "codex") && start.SignInId != nil &&
		start.PermissionLevel == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
		start.RunMode != linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE &&
		(start.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED || architecture || starter) &&
		start.ResolvedPath == "" && start.FirstCommit == nil && start.FolderTarget == nil &&
		start.SharedClaimAgentId == nil && !start.KeepCheckout && !start.RestoreSessionBackup &&
		start.GitIdentity == nil && !start.RemoveCredits && len(start.ReadOnlyFolders) == 0 &&
		len(start.FilesSha256) == 0 && len(start.ApprovedRepositoryFiles) == 0
}

// maxApprovedRepositoryFiles bounds the approved contents of a repository file that a start
// carries. Stage 2, part 10, rule 34a.
const maxApprovedRepositoryFiles = 64

// validApprovedRepositoryFiles accepts at most 64 SHA-256 values of 32 bytes each.
func validApprovedRepositoryFiles(hashes [][]byte) bool {
	if len(hashes) > maxApprovedRepositoryFiles {
		return false
	}
	for _, hash := range hashes {
		if len(hash) != sha256.Size {
			return false
		}
	}
	return true
}

// cloneHashes copies a list of hashes, and keeps an empty list absent.
func cloneHashes(hashes [][]byte) [][]byte {
	var out [][]byte
	for _, hash := range hashes {
		out = append(out, bytes.Clone(hash))
	}
	return out
}

// RecordStartFiles records the hash of the agent files of an agent's current start, which
// GetStartFiles checks its reply against. The part that stores a start's files calls it in the
// write that stores the start, after the command. Stage 2, part 10.
func RecordStartFiles(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, hash []byte) error {
	if len(hash) != sha256.Size {
		_, err := tx.Exec(ctx, "DELETE FROM link_start_files WHERE machine_id = $1 AND agent_id = $2", machineID, agentID)
		return err
	}
	_, err := tx.Exec(ctx, `
INSERT INTO link_start_files (machine_id, agent_id, start_id, files_sha256)
VALUES ($1, $2, $3, $4)
ON CONFLICT (machine_id, agent_id) DO UPDATE
SET start_id = EXCLUDED.start_id, files_sha256 = EXCLUDED.files_sha256`, machineID, agentID, startID, hash)
	return err
}

// signInID is a lowercase UUID of 36 bytes, the form of a sign-in's identifier. Stage 2, part 6.
var signInID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// validOptionalSignInID accepts an absent sign-in or a sign-in's identifier.
func validOptionalSignInID(id *string) bool {
	return id == nil || signInID.MatchString(*id)
}

// validReadOnlyFolders accepts at most 16 folders, each absolute or beginning with "~/", of at most
// 1,024 bytes. The Projects part checks the other rules when the owner saves them. Stage 2, part 12.
func validReadOnlyFolders(folders []string) bool {
	if len(folders) > 16 {
		return false
	}
	for _, folder := range folders {
		if !validRequiredReportText(folder, 1024) || (!strings.HasPrefix(folder, "/") && !strings.HasPrefix(folder, "~/")) {
			return false
		}
	}
	return true
}

// validStartGoal requires a nonblank goal, except on a resume that writes no message: such a start
// names the session to resume, has an empty goal, and has the opening turn 0. Stage 1, part 1.
func validStartGoal(start *linkv1.StartAgent) bool {
	if start.Goal == "" && start.ResumeSessionId != nil && start.OpeningTurn == 0 {
		return true
	}
	return strings.TrimSpace(start.Goal) != ""
}

// validWorktreeBranch checks Git's branch name rules without running a command.
func validWorktreeBranch(branch string) bool {
	if !validRequiredReportText(branch, 255) || branch == "HEAD" ||
		strings.HasPrefix(branch, "-") || strings.HasSuffix(branch, ".") ||
		strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return false
	}
	for _, char := range branch {
		if char <= ' ' || char == 0x7f || strings.ContainsRune("~^:?*[\\", char) {
			return false
		}
	}
	for component := range strings.SplitSeq(branch, "/") {
		if component == "" || strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".lock") {
			return false
		}
	}
	return true
}

// ValidGitBranch checks the short branch name accepted by a machine command.
func ValidGitBranch(branch string) bool { return validWorktreeBranch(branch) }

// ValidGitUpstream checks a configured remote name and its full branch ref.
func ValidGitUpstream(remote, ref string) bool {
	branch, full := strings.CutPrefix(ref, "refs/heads/")
	return full && validWorktreeBranch(remote) && validWorktreeBranch(branch)
}

func validAgentTarget(agentID, startID string) bool {
	return runUUID.MatchString(agentID) && runUUID.MatchString(startID)
}

func validCommandTurn(turn uint64) bool {
	return turn > 0 && turn <= math.MaxInt64
}

func validResolvedPath(value string) bool {
	return validReportText(value, resolvedPathLimit) && runnerpath.CleanAbsolute(value)
}

// validStartFolder accepts a path, or the name of a private folder that the machine makes itself.
func validStartFolder(value string) bool {
	_, private := projectfolder.Project(value)
	return private || validResolvedPath(value)
}

func validRepositoryName(name string) bool {
	if len(name) == 0 || len(name) > 128 || name == "." || name == ".." {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '.' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func copyOptionalString(value *string) *string {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

// agentHarness names the harnesses that a runner can describe and start.
func agentHarness(name string) bool {
	switch name {
	case "claude", "codex", "antigravity", "cursor", "opencode":
		return true
	}
	return false
}

// The bounds of the attachments of a message. Stage 2, part 8.
const (
	messageAttachmentLimit     = 10
	messageAttachmentFileLimit = 100 << 20
)

// validMessageBody requires a nonblank text, except with attachments, and at most 10 attachments
// within the bounds of the contract: an identifier, a display name of 1 to 255 bytes, a type of 1
// to 128 bytes, a kind, a size of at most 100 mebibytes and a digest of 32 bytes.
func validMessageBody(text string, attachments []*linkv1.MessageAttachment) bool {
	if len(attachments) == 0 {
		return strings.TrimSpace(text) != ""
	}
	if len(attachments) > messageAttachmentLimit {
		return false
	}
	for _, attachment := range attachments {
		if attachment == nil || !runUUID.MatchString(attachment.AttachmentId) ||
			!validRequiredReportText(attachment.Name, 255) || !validRequiredReportText(attachment.MediaType, 128) ||
			(attachment.Kind != linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE && attachment.Kind != linkv1.AttachmentKind_ATTACHMENT_KIND_FILE) ||
			attachment.Size == 0 || attachment.Size > messageAttachmentFileLimit || len(attachment.Sha256) != sha256.Size {
			return false
		}
	}
	return true
}

func copyMessageAttachments(attachments []*linkv1.MessageAttachment) []*linkv1.MessageAttachment {
	var copied []*linkv1.MessageAttachment
	for _, attachment := range attachments {
		copied = append(copied, &linkv1.MessageAttachment{
			AttachmentId: attachment.AttachmentId, Name: attachment.Name, MediaType: attachment.MediaType,
			Kind: attachment.Kind, Size: attachment.Size, Sha256: bytes.Clone(attachment.Sha256),
		})
	}
	return copied
}

func validStartWriter(start *linkv1.StartAgent) bool {
	if start.GetWriterFence() > math.MaxInt64 {
		return false
	}
	switch start.GetRunMode() {
	case linkv1.AgentRunMode_AGENT_RUN_MODE_UNSPECIFIED, linkv1.AgentRunMode_AGENT_RUN_MODE_ACP:
		return start.TerminalId == nil
	case linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE:
		return runUUID.MatchString(start.GetTerminalId()) && start.GetWriterFence() > 0
	default:
		return false
	}
}
