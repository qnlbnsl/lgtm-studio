package link

import (
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"google.golang.org/protobuf/proto"
)

func TestGlobalChatCommandScope(t *testing.T) {
	t.Parallel()
	for _, resume := range []bool{false, true} {
		start := &linkv1.StartAgent{AgentId: sprint5ID(20), ChatId: sprint5ID(21), GlobalChat: true, Harness: "codex", SignInId: proto.String(sprint5ID(24)),
			PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, Goal: "Hello"}
		if resume {
			start.ResumeSessionId, start.Goal = proto.String("fixture-session"), ""
		}
		cmd := &linkv1.Command{Id: sprint5ID(22), Action: &linkv1.Command_StartAgent{StartAgent: start}}
		if kind, err := runnerCommandKind(cmd); err != nil || kind != runnerStart {
			t.Fatalf("valid global chat rejected: %v", err)
		}
		prompted := proto.CloneOf(cmd)
		prompted.GetStartAgent().InstructionsSha256 = make([]byte, 32)
		if kind, err := runnerCommandKind(prompted); err != nil || kind != runnerStart {
			t.Fatalf("A global chat with its prompt was rejected: %v", err)
		}
		for name, change := range map[string]func(*linkv1.StartAgent){
			"session path":    func(s *linkv1.StartAgent) { s.ResumeSessionId = proto.String("../session") },
			"missing scope":   func(s *linkv1.StartAgent) { s.GlobalChat = false },
			"missing chat":    func(s *linkv1.StartAgent) { s.ChatId = "" },
			"sign-in":         func(s *linkv1.StartAgent) { s.SignInId = nil },
			"other harness":   func(s *linkv1.StartAgent) { s.Harness = "cursor" },
			"path":            func(s *linkv1.StartAgent) { s.ResolvedPath = "/fixture" },
			"target":          func(s *linkv1.StartAgent) { s.FolderTarget = &linkv1.FolderTarget{} },
			"worktree":        func(s *linkv1.StartAgent) { s.WorktreeBranch = proto.String("fixture") },
			"commit":          func(s *linkv1.StartAgent) { s.FirstCommit = proto.String("fixture") },
			"claim":           func(s *linkv1.StartAgent) { s.SharedClaimAgentId = proto.String(sprint5ID(23)) },
			"permission":      func(s *linkv1.StartAgent) { s.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS },
			"tool":            func(s *linkv1.StartAgent) { s.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY },
			"interactive":     func(s *linkv1.StartAgent) { s.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE },
			"terminal":        func(s *linkv1.StartAgent) { s.TerminalId = proto.String(sprint5ID(30)) },
			"repository file": func(s *linkv1.StartAgent) { s.ApprovedRepositoryFiles = [][]byte{make([]byte, 32)} },
			"other folder":    func(s *linkv1.StartAgent) { s.ReadOnlyFolders = []string{"/fixture"} },
			"instructions":    func(s *linkv1.StartAgent) { s.InstructionsSha256 = make([]byte, 31) },
			"agent files":     func(s *linkv1.StartAgent) { s.FilesSha256 = make([]byte, 32) },
			"identity":        func(s *linkv1.StartAgent) { s.GitIdentity = &linkv1.GitIdentity{} },
			"restore":         func(s *linkv1.StartAgent) { s.RestoreSessionBackup = true },
			"promotion":       func(s *linkv1.StartAgent) { s.PromotionSourceAgentId = sprint5ID(20) },
		} {
			bad := proto.CloneOf(cmd)
			change(bad.GetStartAgent())
			if _, err := runnerCommandKind(bad); err != ErrInvalidCommand {
				t.Errorf("accepted %s, resume=%v", name, resume)
			}
		}
	}
}
