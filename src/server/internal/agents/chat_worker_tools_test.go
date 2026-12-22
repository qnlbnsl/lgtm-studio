package agents

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestScopedChatsAreNotWorkers(t *testing.T) {
	t.Parallel()
	for _, scope := range []webv1.ChatScope{webv1.ChatScope_CHAT_SCOPE_REPOSITORY, webv1.ChatScope_CHAT_SCOPE_PROJECT} {
		t.Run(scope.String(), func(t *testing.T) {
			t.Parallel()
			f, _ := chatFixture(t, 4)
			lead := f.leadReport
			req := &webv1.CreateChatRequest{Scope: scope, Text: "Show the current tasks."}
			if scope == webv1.ChatScope_CHAT_SCOPE_REPOSITORY {
				storetest.Exec(t, f.observer, "UPDATE projects SET kind = 'repository' WHERE id = $1", lead.project)
				req.RepositoryId = lead.repository
			} else {
				req.ProjectId = lead.project
			}
			id, err := f.chatStart(t, req, recordsID(t), "Opening brief")
			if err != nil {
				t.Fatal(err)
			}
			chat := f.workerReport(t, StartedWorker{ID: id, StartID: storetest.Scalar[string](t, f.observer,
				"SELECT start_id FROM agents WHERE id = $1", id)})
			f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
				return f.service.ApplyAgentStarted(ctx, tx, f.connected, chat.started(chat.run))
			})
			if workers, err := ListWorkers(t.Context(), f.observer, lead.agent); err != nil || len(workers) != 0 {
				t.Fatalf("The lead's worker list should be empty, got %v, %v", workers, err)
			}
			_, err = WorkerOf(t.Context(), f.observer, lead.agent, id)
			requireWorkerRefusal(t, err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_WORKER)
			agent, found, err := ReadRequestAgent(t.Context(), f.observer, f.connected, id, chat.start, chat.run)
			if err != nil || !found || agent.LeadID != "" || agent.Folder == "" {
				t.Fatalf("Chat requests should retain checkout context and have no answering lead, got %+v, %v", agent, err)
			}
			_, err = CheckBoardAgent(t.Context(), f.observer, f.connected, &linkv1.CallToolRequest{
				AgentId: id, Tool: &linkv1.CallToolRequest_ListTasks{ListTasks: &linkv1.ListTasksRequest{}},
			})
			if err != nil {
				t.Fatalf("The chat could not read its own board: %v", err)
			}
			for _, target := range []string{"", recordsID(t)} {
				post := &linkv1.PostRequest{ToProjectId: &target}
				_, err = CheckBoardAgent(t.Context(), f.observer, f.connected, &linkv1.CallToolRequest{AgentId: id, Tool: &linkv1.CallToolRequest_Post{Post: post}})
				allowed := scope == webv1.ChatScope_CHAT_SCOPE_REPOSITORY && target != ""
				if (err == nil) != allowed {
					t.Fatalf("Chat project address %q, allowed %t: %v", target, allowed, err)
				}
			}
		})
	}
}
