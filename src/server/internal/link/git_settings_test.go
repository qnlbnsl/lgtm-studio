package link

import (
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

const gitSettingsTestID = "019ae900-0000-7aba-8000-000000000001"

func TestQueuedGitSettingsReachStartsAndMerges(t *testing.T) {
	t.Parallel()
	identity := &linkv1.GitIdentity{Name: "Octo", Email: "Octo@users.noreply.github.com"}
	start := &linkv1.StartAgent{
		AgentId: gitSettingsTestID, Harness: "claude", ResolvedPath: "/work/sample", Goal: "Make a commit.",
		PermissionLevel: linkv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		ToolSet:         linkv1.AgentToolSet_AGENT_TOOL_SET_WORKER, GitIdentity: identity, RemoveCredits: true,
	}
	_, queued, err := commandAction(&linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}})
	if err != nil {
		t.Fatal(err)
	}
	if got := queued.GetStartAgent(); !proto.Equal(got.GetGitIdentity(), identity) || !got.GetRemoveCredits() {
		t.Error("The queued worker start lost the selected Git settings.")
	}

	merge := &linkv1.MergeBranch{
		OperationId: gitSettingsTestID, ResolvedPath: "/work/sample", Target: "main", Branch: "work",
		Message: "Merge the change.", Identity: identity, RemoveCredits: true,
	}
	_, queued, err = commandAction(&linkv1.Command{Action: &linkv1.Command_MergeBranch{MergeBranch: merge}})
	if err != nil {
		t.Fatal(err)
	}
	if got := queued.GetMergeBranch(); !proto.Equal(got.GetIdentity(), identity) || !got.GetRemoveCredits() {
		t.Error("The queued merge lost the selected Git settings.")
	}
}

func TestGetPushTokenRequiresTheCurrentLink(t *testing.T) {
	t.Parallel()
	service := NewService(nil, nil, nil)
	_, err := service.GetPushToken(t.Context(), connect.NewRequest(&linkv1.GetPushTokenRequest{
		FolderId: gitSettingsTestID,
	}))
	if got := connect.CodeOf(err); got != connect.CodeUnauthenticated {
		t.Errorf("GetPushToken without a current link returned %s, want unauthenticated.", got)
	}
}
