package linktest

import (
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestGlobalChatHistory exercises the same website calls on both storage
// profiles. Neither chat has a project or even a repository on the client.
func TestGlobalChatHistory(t *testing.T) {
	for _, local := range []bool{true, false} {
		name := "dedicated"
		if local {
			name = "local"
		}
		t.Run(name, func(t *testing.T) {
			if !local {
				requirePostgres(t)
			}
			program := isolationBubblewrap(t)
			f := startSignInFixture(t, local)
			f.bubblewrap = program
			m := f.addMachine(t, "Desktop", false)
			m.waitChoice(t, false)
			f.setAccepted(t, signInTokenA)
			m.writeDescription(t)
			id := f.addSignIn(t, "Personal", signInTokenA)
			f.waitState(t, id, m.id, works)
			m.waitChoiceWithSignIn(t, true, id)
			f.server.KeepModelDefaults(t, newPairedID())

			api := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			const scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
			open := func(message string) *webv1.Chat {
				t.Helper()
				req := keyed(&webv1.CreateChatRequest{Scope: scope, ClientId: m.id, Harness: "claude", SignInId: id, Text: message})
				res, err := api.CreateChat(t.Context(), req)
				if err != nil {
					t.Fatalf("Could not start a global chat: %v", err)
				}
				chat := res.Msg.GetChat()
				if chat.GetId() == "" || chat.GetAgentId() == "" || chat.GetTitle() == "" || chat.GetScope() != scope || chat.GetProjectId() != "" || chat.GetRepositoryId() != "" {
					t.Fatal("The global chat has no identity or title, or has a parent.")
				}
				retry := connect.NewRequest(req.Msg)
				retry.Header().Set("Lgtm-Request-Key", req.Header().Get("Lgtm-Request-Key"))
				again, err := api.CreateChat(t.Context(), retry)
				if err != nil || again.Msg.GetChat().GetId() != chat.GetId() {
					t.Fatalf("Retrying creation did not return the same chat: %v", err)
				}
				f.idle(t, chat.GetAgentId(), "the global chat to receive a response")
				return chat
			}
			const questionA = "How does Studio remember my preferences?"
			const questionB = "Which clients can run a test?"
			first, second := open(questionA), open(questionB)
			if first.AgentId == second.AgentId {
				t.Fatal("Two global chats share an agent.")
			}
			const title = "Saving preferences"
			if _, err := api.RenameChat(t.Context(), keyed(&webv1.RenameChatRequest{ChatId: first.Id, Title: title})); err != nil {
				t.Fatalf("Rename failed: %v", err)
			}
			f.stop(t, first.AgentId)
			f.stop(t, second.AgentId)
			f.server.Restart(t)
			res, err := api.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: scope}))
			if err != nil {
				t.Fatalf("Listing history after restart failed: %v", err)
			}
			names := make(map[string]string)
			for _, chat := range res.Msg.GetChats() {
				names[chat.Id] = chat.Title
			}
			if len(res.Msg.GetChats()) != 2 || names[first.Id] != title || names[second.Id] != second.Title {
				t.Fatal("Global history lost a chat, forgot its title or duplicated a retried request.")
			}
			a, b := f.thread(t, first.AgentId), f.thread(t, second.AgentId)
			if !hasText(a, questionA) || !hasText(b, questionB) || hasText(a, questionB) || hasText(b, questionA) {
				t.Fatal("The server lost or mixed messages between global chats.")
			}
		})
	}
}
