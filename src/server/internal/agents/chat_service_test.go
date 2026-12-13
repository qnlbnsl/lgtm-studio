package agents

import (
	"context"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

func TestChatServiceAcrossAgentLifecycle(t *testing.T) {
	f, account := chatFixture(t, 8)
	err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), chats.Migrations())
	if err != nil {
		t.Fatal(err)
	}
	parent := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
	s := chats.New(f.db, f.service, nil)
	const scope = webv1.ChatScope_CHAT_SCOPE_REPOSITORY
	create := connect.NewRequest(&webv1.CreateChatRequest{Scope: scope, RepositoryId: parent.repository, Text: "Check the catalog. Keep the existing index."})
	create.Header().Set(store.RequestKeyHeader, "start-catalog")
	res, err := s.CreateChat(t.Context(), create)
	if err != nil {
		t.Fatal(err)
	}
	row := res.Msg.Chat
	initial := f.lastStart(t)
	if initial.ChatId != row.Id || initial.AgentId != row.AgentId || row.SignInId != account || !strings.Contains(initial.Goal, "Repository read-up") || !strings.HasSuffix(initial.Goal, create.Msg.Text) {
		t.Fatal("The opening, account or chat identity was lost.")
	}
	rename := connect.NewRequest(&webv1.RenameChatRequest{ChatId: row.Id, Title: "Catalog index"})
	rename.Header().Set(store.RequestKeyHeader, "rename-catalog")
	if _, err = s.RenameChat(t.Context(), rename); err != nil {
		t.Fatal(err)
	}
	agent := row.AgentId
	chat := f.workerReport(t, StartedWorker{ID: agent, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", agent)})
	f.requireUserItem(t, chat, 1, 1, create.Msg.Text)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, chat.started(chat.run))
	})
	f.turnEnd(t, chat, chat.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	if err := s.Sweep(t.Context(), time.Now().Add(61*time.Minute)); err != nil {
		t.Fatal(err)
	}
	f.requireStops(t, chat, 1)
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentEnded(ctx, tx, f.connected, chat.ended(chat.run, linkv1.AgentReportReason_AGENT_REPORT_REASON_STOPPED))
	})
	check := func(state webv1.ChatState) {
		t.Helper()
		list, err := s.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: scope, RepositoryId: parent.repository}))
		if err != nil || len(list.Msg.Chats) != 1 {
			t.Fatalf("List failed: %v", err)
		}
		got := list.Msg.Chats[0]
		if got.Id != row.Id || got.Title != "Catalog index" || got.AgentId != agent || got.State != state || got.SignInId != account {
			t.Fatalf("Wrong chat after transition: %v", got)
		}
	}
	check(webv1.ChatState_CHAT_STATE_CLOSED)
	if _, err = f.resume(t, agent, "What did you find?"); err != nil {
		t.Fatal(err)
	}
	check(webv1.ChatState_CHAT_STATE_OPEN)
	resumed := f.lastStart(t)
	if resumed.GetResumeSessionId() != "scripted-session" || resumed.Goal != "What did you find?" || resumed.ChatId != row.Id {
		t.Fatal("The next message did not resume the same conversation.")
	}
}

// Use both services together. Only the machine's staging result is scripted.
// A conflict must leave a single pending chat that can still be approved.
func TestChatServicePromotesOneOfTwoConversations(t *testing.T) {
	f, _ := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), chats.Migrations()); err != nil {
		t.Fatal(err)
	}
	parent := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
	machine := &promotionMachine{conflict: true}
	promoter := projects.NewService(f.db, nil, f.registry, promotionCommands{resumeCommandFixture{f.commands}}, nil, t.Context())
	promoter.SetAgentLifecycle(f.service)
	promoter.SetPromotionClient(machine)
	service := chats.New(f.db, f.service, promoter)
	const scope = webv1.ChatScope_CHAT_SCOPE_REPOSITORY
	create := func(text string) *webv1.Chat {
		t.Helper()
		req := connect.NewRequest(&webv1.CreateChatRequest{Scope: scope, RepositoryId: parent.repository, Text: text})
		req.Header().Set(store.RequestKeyHeader, recordsID(t))
		res, err := service.CreateChat(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.Chat
	}
	const first = "Check offline search."
	source := create(first)
	other := create("Check the sort order.")
	report := f.workerReport(t, StartedWorker{ID: source.AgentId, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", source.AgentId)})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, report.started(report.run))
	})
	f.turnEnd(t, report, report.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	proposal := connect.NewRequest(&webv1.ProposePromotionRequest{ChatId: source.Id, Goal: "Implement offline search."})
	proposal.Header().Set(store.RequestKeyHeader, "offline-search")
	proposed, err := service.ProposePromotion(t.Context(), proposal)
	if err != nil {
		t.Fatal(err)
	}
	const goal = "Implement offline search.\nPreserve the current index."
	approve := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: proposed.Msg.Promotion.Id, Accept: true, Goal: goal})
	approve.Header().Set(store.RequestKeyHeader, "approve-search")
	if _, err := service.AnswerPromotion(t.Context(), approve); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "overlapping") {
		t.Fatalf("Expected an edit conflict, got %v", err)
	}
	list := func() []*webv1.Chat {
		t.Helper()
		rows, err := service.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: scope, RepositoryId: parent.repository}))
		if err != nil {
			t.Fatal(err)
		}
		return rows.Msg.Chats
	}
	if rows := list(); len(rows) != 2 || rows[0].GetPromotion().GetId() != proposed.Msg.Promotion.Id {
		t.Fatalf("The proposal did not survive the conflict: %v", rows)
	}
	machine.conflict = false
	result, err := service.AnswerPromotion(t.Context(), approve)
	if err != nil {
		t.Fatal(err)
	}
	if rows := list(); len(rows) != 1 || rows[0].AgentId != other.AgentId || rows[0].State != webv1.ChatState_CHAT_STATE_OPEN {
		t.Fatalf("Unexpected chat list after approval: %v", rows)
	}
	if !storetest.Scalar[bool](t, f.observer, `
SELECT EXISTS (SELECT 1 FROM projects p JOIN thread_items i ON i.agent_id = p.lead_agent_id
WHERE p.id = $1 AND p.lead_agent_id = $2 AND p.goal = $3 AND i.number = 1 AND i.text = $4)`, result.Msg.ProjectId, result.Msg.AgentId, goal, first) {
		t.Fatal("The project lost the original thread or the full approved goal.")
	}
}
