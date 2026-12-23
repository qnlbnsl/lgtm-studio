package agents

import (
	"crypto/sha256"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// ValidGlobalChatStart is shared by the link, the agent supervisor and the keeper. The
// server never chooses a local path, even when continuing an existing session.
//
// A global chat has no checkout and no project, so it gets none of the tool sets that act on one.
// The owner decided on 2026-12-15 that the dedicated Architecture agent is a global chat with the
// tool set AGENT_TOOL_SET_ARCHITECTURE. That set is the only one accepted here. Its tools are
// answered by the server, and the runner reads source lines for it outside the sandbox
// (tools_architecture.go). Every other property of a global chat stays: read-only, no folder of a
// checkout, no terminal and no agent files.
func ValidGlobalChatStart(s *linkv1.StartAgent) bool {
	return s.GetGlobalChat() && validSignInID(s.ChatId) && validSignInID(s.GetSignInId()) &&
		(s.Harness == claudeHarness || s.Harness == codexHarness) &&
		(s.RunMode == linkv1.AgentRunMode_AGENT_RUN_MODE_ACP || s.RunMode == linkv1.AgentRunMode_AGENT_RUN_MODE_UNSPECIFIED) &&
		(s.ResumeSessionId == nil || validGlobalSession(s.GetResumeSessionId())) &&
		s.TerminalId == nil && s.PermissionLevel == linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY &&
		(s.ToolSet == linkv1.AgentToolSet_AGENT_TOOL_SET_UNSPECIFIED || architectureStart(s)) &&
		s.ResolvedPath == "" && s.FirstCommit == nil && s.FolderTarget == nil && s.SharedClaimAgentId == nil &&
		s.WorktreeBranch == nil && s.WorktreeStartPoint == nil && !s.KeepCheckout && s.PromotionSourceAgentId == "" &&
		s.GitIdentity == nil && !s.RemoveCredits && !s.RestoreSessionBackup &&
		len(s.InstructionsSha256) == 0 && len(s.FilesSha256) == 0 &&
		len(s.ApprovedRepositoryFiles) == 0 && len(s.ReadOnlyFolders) == 0
}

// A session identifier may be passed to a harness as a file name.
func validGlobalSession(id string) bool {
	return acpIdentifier(id, acpResumedSessionLimit) && id != "." && id != ".." && !strings.ContainsAny(id, "/\\")
}

// architectureStart says whether a start is the dedicated Architecture agent's: a global chat with
// the Architecture tool set. No other start may carry that set.
func architectureStart(s *linkv1.StartAgent) bool {
	return s.GetGlobalChat() && s.GetToolSet() == linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE
}

// A replayed start or a handover cannot change an agent's scope. The scope of a global chat
// includes whether it has the Architecture tools.
func (record guardJournal) matchesChatScope(request *linkv1.StartAgent) bool {
	if record.GlobalChatID == "" {
		return !request.GetGlobalChat() && !record.ArchitectureTools
	}
	return ValidGlobalChatStart(request) && request.ChatId == record.GlobalChatID && request.AgentId == record.AgentID &&
		architectureStart(request) == record.ArchitectureTools
}

func validGlobalLaunch(launch adapterLaunch, s *linkv1.StartAgent, start, path string) bool {
	box, signIn := launch.Sandbox, launch.SignIn
	if !ValidGlobalChatStart(s) || box == nil || !box.GlobalChat || box.Program == "" ||
		box.StartID != start || box.AgentFolder != path || path != globalScratchPath(box.StateFolder, s.AgentId, s.ChatId) ||
		launch.Registry || launch.Native != nil || launch.Tools != nil ||
		harnessProfileOf(launch.Harness) != harnessProfileOf(s.Harness) ||
		signIn == nil || signIn.SignInID != s.GetSignInId() ||
		signIn.Home != filepath.Join(box.StateFolder, harnessHomesName, globalChatKey(s.AgentId, s.ChatId)) ||
		len(signIn.AppliedFilesSHA256) != 0 || len(signIn.Servers)+len(signIn.Skills)+len(signIn.Secrets) != 0 {
		return false
	}
	if signIn.CodexSession != "" && (s.Harness != codexHarness ||
		signIn.CodexSession != filepath.Join(box.StateFolder, codexSignInsName, codexHarness, signIn.SignInID)) {
		return false
	}
	if signIn.CloudFile != "" {
		name := credentialPrefix + strconv.FormatUint(signIn.CredentialRevision, 10) + credentialSuffix
		if s.Harness != claudeHarness || signIn.CloudFile != filepath.Join(box.StateFolder, codexSignInsName, claudeHarness, signIn.SignInID, name) {
			return false
		}
	}
	return true
}

// The harness can key a session by its working directory. Give each conversation
// a stable pathname, but keep its transcript in a separate managed harness home.
// A repository agent with the same agent ID cannot see either directory.
func globalChatKey(agent, chat string) string {
	return fmt.Sprintf("chat-%x", sha256.Sum256([]byte(agent+"\x00"+chat)))
}

func globalScratchPath(state, agent, chat string) string {
	return filepath.Join(state, "chat-scratch", globalChatKey(agent, chat))
}

func openGlobalScratch(state, agent, chat string) (*folders.Reserved, error) {
	if !nativeAgentExecution {
		return nil, errIsolationUnavailable
	}
	path := globalScratchPath(state, agent, chat)
	if _, err := privateHarnessFolder(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if _, err := privateHarnessFolder(path); err != nil {
		return nil, err
	}
	dir, err := openRunnerCheckout(path)
	if err != nil {
		return nil, err
	}
	if _, err := dir.Readdirnames(1); err != io.EOF || !acpDirectoryMatches(dir) {
		_ = dir.Close()
		return nil, errIsolationUnavailable
	}
	return &folders.Reserved{Dir: dir, Path: path}, nil
}
