package link

import (
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
	"testing"
)

func TestStartCommandPreservesModelPolicy(t *testing.T) {
	t.Parallel()
	start := &linkv1.StartAgent{AgentId: "019b0000-0000-7000-8000-000000000001", Harness: "codex", ResolvedPath: "/repo", Goal: "Build the boundary.", PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, LaunchPolicy: &v1.ModelLaunchPolicy{Version: 1, ResolutionId: "resolution", AttemptId: "attempt", CanonicalModel: "gpt-6.1-sol"}}
	_, command, err := agentCommandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}})
	if err != nil {
		t.Fatal(err)
	}
	if !proto.Equal(command.GetStartAgent().LaunchPolicy, start.LaunchPolicy) {
		t.Fatal("outbox dropped the model policy")
	}
}
