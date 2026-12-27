package linktest

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

// TestGlobalChatHistory exercises the same website calls on both storage
// profiles. Neither chat has a project or even a repository on the runner.
func TestGlobalChatHistory(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{true, false} {
		name := "dedicated"
		if local {
			name = "local"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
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
				req := keyed(&webv1.CreateChatRequest{Scope: scope, RunnerId: m.id, Harness: "claude", SignInId: id, Text: message})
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
			const questionB = "Which runners can run a test?"
			// Each chat is told the prompt of its profile, and keeps it when the owner saves another.
			flows := lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			profile := &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_AGENT, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL, Id: "global-chat"}
			shipped, err := flows.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: profile, Draft: true}))
			if err != nil {
				t.Fatal(err)
			}
			const ownPrompt = "Answer every question in one line."
			told := func(chat *webv1.Chat, after int, prompt string) {
				t.Helper()
				id, start := m.latestStart(t, chat.GetAgentId(), after)
				want, err := json.Marshal(prompt)
				if err != nil {
					t.Fatal(err)
				}
				opening := string(sprintSevenOpening(t, readSprintSixJournal(t, m.chatJournal(id, start))).Params)
				if !strings.Contains(opening, string(want)) || strings.Contains(opening, ownPrompt) != (prompt == ownPrompt) {
					t.Fatalf("The harness was not told %q: %s", prompt, opening)
				}
			}
			first := open(questionA)
			told(first, 0, shipped.Msg.GetProfile().GetPrompt())
			mine := shipped.Msg.GetProfile()
			firstPrompt := mine.GetPrompt()
			mine.Prompt = ownPrompt
			if _, err := flows.SaveDefinition(t.Context(), partThreeBKeyed(&webv1.SaveDefinitionRequest{Ref: profile, Base: shipped.Msg.GetBase(), BaseSha256: shipped.Msg.GetBaseSha256(), Definition: &webv1.SaveDefinitionRequest_Profile{Profile: mine}})); err != nil {
				t.Fatal(err)
			}
			second := open(questionB)
			told(second, 0, ownPrompt)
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
			count := m.startCount()
			f.resume(t, first.AgentId)
			f.idle(t, first.AgentId, "the chat to open its session again")
			told(first, count, firstPrompt)
			checkStarterProposal(t, f, m, id, len(names))
		})
	}
}

// TestRepositoryChatPromotion follows the website calls through a real runner.
// No source edit is needed to promote a conversation about a proposed change.
func TestRepositoryChatPromotion(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{true, false} {
		name := "dedicated"
		if local {
			name = "local"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if !local {
				requirePostgres(t)
			}

			f := startSignInFixture(t, local)
			f.bubblewrap = isolationBubblewrap(t)
			wait := func(id, what string) {
				t.Helper()
				agent := f.log.wait(t, signInWait, what, id, func(a *webv1.Agent) bool {
					return a.GetState() == webv1.AgentState_AGENT_STATE_FAILED || sprintFiveIdle(a) && a.ActiveTurn == nil
				})
				if agent.GetFailure() != nil {
					t.Fatalf("Failed while waiting for %s: %v", what, agent.GetFailure())
				}
			}
			m := f.addMachine(t, "Desktop", false)
			m.waitChoice(t, false)
			f.setAccepted(t, signInTokenA)
			m.writeDescription(t)
			account := f.addSignIn(t, "Personal", signInTokenA)
			f.waitState(t, account, m.id, works)
			m.waitChoiceWithSignIn(t, true, account)
			f.server.KeepModelDefaults(t, newPairedID())
			checkout := filepath.Join(m.root, "checkout")
			isolationGitRepository(t, checkout)
			repo := requireAddReply(t, addFolder(t.Context(), f.projects, m.id, newPairedID(), checkout), m.id, checkout).GetRepository().GetId()
			parent, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
				RunnerId: m.id, RepositoryId: repo, Goal: "Read this checkout.", Harness: "claude", SignInId: &account, Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
			}))
			if err != nil {
				t.Fatal(err)
			}
			wait(parent.Msg.GetLeadAgentId(), "the repository agent to finish")
			api := lgtmv1connect.NewChatServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
			const question = "Where should we document a new feature?"
			created, err := api.CreateChat(t.Context(), keyed(&webv1.CreateChatRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: repo, Text: question}))
			if err != nil {
				t.Fatal(err)
			}
			chat := created.Msg.Chat
			wait(chat.AgentId, "the repository chat to finish")
			proposal, err := api.ProposePromotion(t.Context(), keyed(&webv1.ProposePromotionRequest{ChatId: chat.Id, Goal: "Document a new feature."}))
			if err != nil {
				t.Fatal(err)
			}
			answer := &webv1.AnswerPromotionRequest{ChatId: chat.Id, PromotionId: proposal.Msg.Promotion.Id, Accept: true}
			// The owner's profile of the lead refuses the project in its own words, and the proposal stays open.
			flows := &workflowsFixture{flows: lgtmv1connect.NewWorkflowServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)}
			flows.saveProfile(t, 0, limited("lead", "board.read"))
			if _, err := api.AnswerPromotion(t.Context(), keyed(answer)); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "repository.read") {
				t.Fatalf("The promotion that the lead's profile does not permit was answered with %v.", err)
			}
			flows.saveProfile(t, 1, starterProfile("lead", "Lead the project."))
			request := keyed(answer)
			result, err := api.AnswerPromotion(t.Context(), request)
			if err != nil {
				t.Fatal(err)
			}
			lead := result.Msg.AgentId
			if result.Msg.ProjectId == "" || lead == "" || lead == parent.Msg.GetLeadAgentId() {
				t.Fatal("The project needs its own lead.")
			}
			retry := connect.NewRequest(request.Msg)
			retry.Header().Set("Lgtm-Request-Key", request.Header().Get("Lgtm-Request-Key"))
			again, err := api.AnswerPromotion(t.Context(), retry)
			if err != nil || again.Msg.AgentId != lead || again.Msg.ProjectId != result.Msg.ProjectId {
				t.Fatalf("Lost promotion on retry: %v", err)
			}
			wait(lead, "the promoted lead to respond")
			if !hasText(f.thread(t, lead), question) {
				t.Fatal("The project lost its originating conversation.")
			}
			f.stop(t, lead)
			f.stop(t, parent.Msg.GetLeadAgentId())
		})
	}
}
