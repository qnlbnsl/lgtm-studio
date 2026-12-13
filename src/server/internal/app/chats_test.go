package app

import (
	"slices"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

func TestChatServiceRegistration(t *testing.T) {
	f := startProjectApp(t)
	server, err := f.session.GetServer(t.Context(), connect.NewRequest(&webv1.GetServerRequest{}))
	if err != nil || !slices.Contains(server.Msg.Services, rpc.ChatServiceName) {
		t.Fatalf("The server did not advertise chats: %v", err)
	}
	client := rpc.NewChatServiceClient(f.http, f.cfg.PublicURL)
	list, err := client.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: webv1.ChatScope_CHAT_SCOPE_GLOBAL}))
	if err != nil || len(list.Msg.Chats) != 0 {
		t.Fatalf("The fresh global list was not empty: %v", err)
	}
	_, _, repository := prepareAppLead(t, f, webv1.ProjectKind_PROJECT_KIND_REPOSITORY)
	const summary = "Run the catalog tests with local fixtures."
	if _, err := client.SetReadUp(t.Context(), projectRequest(&webv1.SetReadUpRequest{RepositoryId: repository.RepositoryId, Text: summary}, "catalog-summary")); err != nil {
		t.Fatal(err)
	}
	read, err := client.GetReadUp(t.Context(), connect.NewRequest(&webv1.GetReadUpRequest{RepositoryId: repository.RepositoryId}))
	if err != nil || read.Msg.Text != summary {
		t.Fatalf("Failed to retrieve the repository read-up: %v", err)
	}
}
