package link

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestChatStartsKeepTheirScope(t *testing.T) {
	t.Parallel()
	global := &linkv1.StartAgent{
		AgentId: revisionFourAgent, ChatId: revisionFourItem, GlobalChat: true,
		Harness: "claude", SignInId: proto.String(revisionFourStart), Goal: "Help with Studio.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		RunMode:         linkv1.AgentRunMode_AGENT_RUN_MODE_ACP,
	}
	project := &linkv1.StartAgent{
		AgentId: revisionFourAgent, ChatId: revisionFourItem, Harness: "codex", Goal: "Read the project.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		ToolSet:         linkv1.AgentToolSet_AGENT_TOOL_SET_PROJECT_CHAT,
		ResolvedPath:    "/fixture/project", SharedClaimAgentId: proto.String(revisionFourStart),
	}
	repository := proto.CloneOf(project)
	repository.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY
	promoted := proto.CloneOf(repository)
	promoted.ChatId, promoted.SharedClaimAgentId = "", nil
	promoted.PromotionSourceAgentId = revisionFourRun
	promoted.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	prompted := proto.CloneOf(global)
	prompted.InstructionsSha256 = make([]byte, 32)
	for _, start := range []*linkv1.StartAgent{global, prompted, project, repository, promoted} {
		for _, resume := range []bool{false, true} {
			candidate := proto.CloneOf(start)
			if resume {
				candidate.ResumeSessionId = proto.String("saved-session")
			}
			cmd := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: candidate}}
			if _, cleaned, err := commandAction(cmd); err != nil || !proto.Equal(cleaned, cmd) {
				t.Errorf("The outbox lost a start field for %v (resume %t): %v", start.ToolSet, resume, err)
			}
		}
	}

	for _, tc := range []struct {
		name   string
		start  *linkv1.StartAgent
		change func(*linkv1.StartAgent)
	}{
		{"missing chat", global, func(s *linkv1.StartAgent) { s.ChatId = "" }},
		{"unknown chat", global, func(s *linkv1.StartAgent) { s.ChatId = "../other" }},
		{"unmanaged", global, func(s *linkv1.StartAgent) { s.SignInId = nil }},
		{"unsupported harness", global, func(s *linkv1.StartAgent) { s.Harness = "cursor" }},
		{"checkout", global, func(s *linkv1.StartAgent) { s.ResolvedPath = "/fixture" }},
		{"claim", global, func(s *linkv1.StartAgent) { s.SharedClaimAgentId = proto.String(revisionFourStart) }},
		{"folder", global, func(s *linkv1.StartAgent) { s.ReadOnlyFolders = []string{"/fixture"} }},
		{"settings", global, func(s *linkv1.StartAgent) { s.FilesSha256 = make([]byte, 32) }},
		{"instructions", global, func(s *linkv1.StartAgent) { s.InstructionsSha256 = make([]byte, 31) }},
		{"tools", global, func(s *linkv1.StartAgent) { s.ToolSet = repository.ToolSet }},
		{"write", global, func(s *linkv1.StartAgent) { s.PermissionLevel = project.PermissionLevel }},
		{"interactive", global, func(s *linkv1.StartAgent) {
			s.RunMode, s.TerminalId, s.WriterFence = linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE, proto.String(revisionFourRun), 1
		}},
		{"unscoped tools", project, func(s *linkv1.StartAgent) { s.ChatId = "" }},
		{"own checkout", project, func(s *linkv1.StartAgent) { s.SharedClaimAgentId = nil }},
		{"own branch", repository, func(s *linkv1.StartAgent) { s.WorktreeBranch = proto.String("another") }},
		{"lead", project, func(s *linkv1.StartAgent) { s.ToolSet = promoted.ToolSet }},
		{"source on chat", repository, func(s *linkv1.StartAgent) { s.PromotionSourceAgentId = revisionFourRun }},
		{"unknown source", promoted, func(s *linkv1.StartAgent) { s.PromotionSourceAgentId = "../other" }},
		{"source on worker", promoted, func(s *linkv1.StartAgent) { s.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			start := proto.CloneOf(tc.start)
			tc.change(start)
			cmd := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
			if _, _, err := commandAction(cmd); !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("Expected an invalid start, got %v", err)
			}
		})
	}
}
