package link

import (
	"bytes"
	"crypto/sha256"
	"math"
	"path"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const (
	agentTextLimit    = 32_768
	resolvedPathLimit = 8_192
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
				AgentId:            start.AgentId,
				Harness:            start.Harness,
				ResolvedPath:       start.ResolvedPath,
				FirstCommit:        copyOptionalString(start.FirstCommit),
				PermissionLevel:    start.PermissionLevel,
				ModelId:            copyOptionalString(start.ModelId),
				EffortId:           copyOptionalString(start.EffortId),
				Goal:               start.Goal,
				ResumeSessionId:    copyOptionalString(start.ResumeSessionId),
				ToolSet:            start.ToolSet,
				InstructionsSha256: bytes.Clone(start.InstructionsSha256),
				WorktreeBranch:     copyOptionalString(start.WorktreeBranch),
				SharedClaimAgentId: copyOptionalString(start.SharedClaimAgentId),
				OpeningTurn:        start.OpeningTurn,
				AccountId:          copyOptionalString(start.AccountId),
			}},
		}, nil
	case *linkv1.Command_Prompt:
		if action == nil || action.Prompt == nil {
			break
		}
		prompt := action.Prompt
		if !validAgentTarget(prompt.AgentId, prompt.StartId) || !validCommandTurn(prompt.Turn) ||
			!validReportText(prompt.Text, agentTextLimit) || strings.TrimSpace(prompt.Text) == "" {
			break
		}
		return string(CommandPrompt), &linkv1.Command{
			Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
				AgentId: prompt.AgentId, StartId: prompt.StartId, Turn: prompt.Turn, Text: prompt.Text,
			}},
		}, nil
	case *linkv1.Command_Steer:
		if action == nil || action.Steer == nil {
			break
		}
		steer := action.Steer
		if !validAgentTarget(steer.AgentId, steer.StartId) || !validCommandTurn(steer.Turn) ||
			!validCommandTurn(steer.Item) || !validReportText(steer.Text, agentTextLimit) || strings.TrimSpace(steer.Text) == "" {
			break
		}
		return string(CommandSteer), &linkv1.Command{
			Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
				AgentId: steer.AgentId, StartId: steer.StartId, Turn: steer.Turn, Item: steer.Item, Text: steer.Text,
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
				AgentId: stop.AgentId, StartId: stop.StartId,
			}},
		}, nil
	case *linkv1.Command_DescribeHarness:
		if action == nil || !agentHarness(action.DescribeHarness.GetHarness()) {
			break
		}
		return string(CommandDescribeHarness), &linkv1.Command{
			Action: &linkv1.Command_DescribeHarness{DescribeHarness: &linkv1.DescribeHarness{
				Harness: action.DescribeHarness.Harness,
			}},
		}, nil
	case *linkv1.Command_MakeRepository:
		if action == nil || action.MakeRepository == nil {
			break
		}
		makeRepo := action.MakeRepository
		if !runUUID.MatchString(makeRepo.OperationId) || !validRepositoryName(makeRepo.Name) ||
			!validResolvedPath(makeRepo.ExpectedRoot) || len(path.Join(makeRepo.ExpectedRoot, makeRepo.Name)) > resolvedPathLimit {
			break
		}
		return string(CommandMakeRepository), &linkv1.Command{
			Action: &linkv1.Command_MakeRepository{MakeRepository: &linkv1.MakeRepository{
				OperationId: makeRepo.OperationId, Name: makeRepo.Name, ExpectedRoot: makeRepo.ExpectedRoot,
			}},
		}, nil
	}
	return "", nil, ErrInvalidMessage
}

func validStartAgent(start *linkv1.StartAgent) bool {
	return start != nil && runUUID.MatchString(start.AgentId) && agentHarness(start.Harness) &&
		validResolvedPath(start.ResolvedPath) && validOptionalReportText(start.FirstCommit, 128) &&
		validOptionalReportText(start.ModelId, 128) && validOptionalReportText(start.EffortId, 128) &&
		validOptionalReportText(start.ResumeSessionId, 256) &&
		(len(start.InstructionsSha256) == 0 || len(start.InstructionsSha256) == sha256.Size) &&
		(start.WorktreeBranch == nil || validWorktreeBranch(*start.WorktreeBranch)) &&
		(start.SharedClaimAgentId == nil || runUUID.MatchString(*start.SharedClaimAgentId)) &&
		start.PermissionLevel >= linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
		start.PermissionLevel <= linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS &&
		validReportText(start.Goal, agentTextLimit) && strings.TrimSpace(start.Goal) != "" &&
		start.OpeningTurn <= math.MaxInt64 &&
		(start.AccountId == nil || usageAccountID.MatchString(*start.AccountId))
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

func validAgentTarget(agentID, startID string) bool {
	return runUUID.MatchString(agentID) && runUUID.MatchString(startID)
}

func validCommandTurn(turn uint64) bool {
	return turn > 0 && turn <= math.MaxInt64
}

func validResolvedPath(value string) bool {
	return validReportText(value, resolvedPathLimit) && path.IsAbs(value) && path.Clean(value) == value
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

// agentHarness names the harnesses that a client can describe and start.
func agentHarness(name string) bool {
	return name == "claude" || name == "codex"
}
