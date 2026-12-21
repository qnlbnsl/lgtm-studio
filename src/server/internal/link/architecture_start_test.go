package link

import (
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// The dedicated Architecture agent starts as a global chat with its own tool set. It gets no
// checkout, no write access and no other tool set, and no other kind of start may carry its tools.
func TestTheArchitectureAgentStartsOnlyAsAReadOnlyGlobalChat(t *testing.T) {
	t.Parallel()
	dedicated := &linkv1.StartAgent{
		AgentId: revisionFourAgent, ChatId: revisionFourItem, GlobalChat: true,
		Harness: "claude", SignInId: proto.String(revisionFourStart), Goal: "Name the parts of the repository.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		RunMode:         linkv1.AgentRunMode_AGENT_RUN_MODE_ACP,
		ToolSet:         linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE,
	}
	if !validStartAgent(dedicated) {
		t.Fatal("The start of the dedicated Architecture agent was refused.")
	}
	cmd := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: proto.CloneOf(dedicated)}}
	if _, cleaned, err := commandAction(cmd); err != nil || !proto.Equal(cleaned, cmd) {
		t.Errorf("The outbox lost a field of the Architecture start: %v", err)
	}
	for name, change := range map[string]func(*linkv1.StartAgent){
		"no chat": func(s *linkv1.StartAgent) { s.ChatId, s.GlobalChat, s.ResolvedPath = "", false, "/fixture/project" },
		"scoped chat": func(s *linkv1.StartAgent) {
			s.GlobalChat, s.ResolvedPath, s.SharedClaimAgentId = false, "/fixture/project", proto.String(revisionFourStart)
		},
		"checkout": func(s *linkv1.StartAgent) { s.ResolvedPath = "/fixture" },
		"folder":   func(s *linkv1.StartAgent) { s.ReadOnlyFolders = []string{"/fixture"} },
		"write": func(s *linkv1.StartAgent) {
			s.PermissionLevel = linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
		},
		"unmanaged":       func(s *linkv1.StartAgent) { s.SignInId = nil },
		"other harness":   func(s *linkv1.StartAgent) { s.Harness = "cursor" },
		"interactive":     func(s *linkv1.StartAgent) { s.RunMode = linkv1.AgentRunMode_AGENT_RUN_MODE_INTERACTIVE },
		"unknown toolset": func(s *linkv1.StartAgent) { s.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE - 1 },
		"later toolset":   func(s *linkv1.StartAgent) { s.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_ARCHITECTURE + 1 },
	} {
		candidate := proto.CloneOf(dedicated)
		change(candidate)
		if validStartAgent(candidate) {
			t.Errorf("An Architecture start with %s was accepted.", name)
		}
	}
}
