package agents

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/chats"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

func TestChatServiceAcrossAgentLifecycle(t *testing.T) {
	t.Parallel()
	f, account := chatFixture(t, 8)
	err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations())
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

func newRepositoryChatService(t *testing.T, machine *promotionMachine) (*workersFixture, *chats.Service, *projects.Service) {
	t.Helper()
	f, _ := chatFixture(t, 8)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations()); err != nil {
		t.Fatal(err)
	}
	parent := f.leadReport
	storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
	promoter := projects.NewService(f.db, nil, f.registry, promotionCommands{resumeCommandFixture{f.commands}}, nil, t.Context())
	promoter.SetAgentLifecycle(f.service)
	promoter.SetPromotionClient(machine)
	service := chats.New(f.db, f.service, promoter)
	return f, service, promoter
}

func startRepositoryChat(t *testing.T, f *workersFixture, service *chats.Service, text string) *webv1.Chat {
	t.Helper()
	req := connect.NewRequest(&webv1.CreateChatRequest{
		Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: f.leadReport.repository, Text: text,
	})
	req.Header().Set(store.RequestKeyHeader, recordsID(t))
	res, err := service.CreateChat(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	return res.Msg.Chat
}

func finishChatOpening(t *testing.T, f *workersFixture, source *webv1.Chat) reportLead {
	t.Helper()
	report := f.workerReport(t, StartedWorker{ID: source.AgentId, StartID: storetest.Scalar[string](t, f.observer, "SELECT start_id FROM agents WHERE id=$1", source.AgentId)})
	f.apply(t, f.connected, func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyAgentStarted(ctx, tx, f.connected, report.started(report.run))
	})
	f.turnEnd(t, report, report.run, 1, linkv1.TurnOutcome_TURN_OUTCOME_FINISHED)
	return report
}

// Use both services together. Only the machine's staging result is scripted.
// A conflict must leave a single pending chat that can still be approved.
func TestChatServicePromotesOneOfTwoConversations(t *testing.T) {
	t.Parallel()
	machine := &promotionMachine{conflict: true}
	f, service, promoter := newRepositoryChatService(t, machine)
	const first = "Check offline search."
	source := startRepositoryChat(t, f, service, first)
	other := startRepositoryChat(t, f, service, "Check the sort order.")
	report := finishChatOpening(t, f, source)
	proposal := connect.NewRequest(&webv1.ProposePromotionRequest{ChatId: source.Id, Goal: "Implement offline search."})
	proposal.Header().Set(store.RequestKeyHeader, "offline-search")
	proposed, err := service.ProposePromotion(t.Context(), proposal)
	if err != nil {
		t.Fatal(err)
	}
	const goal = "Implement offline search.\nPreserve the current index."
	approve := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: proposed.Msg.Promotion.Id, Accept: true, Goal: goal})
	approve.Header().Set(store.RequestKeyHeader, "offline-search")
	if _, err := service.AnswerPromotion(t.Context(), approve); connect.CodeOf(err) != connect.CodeAlreadyExists || machine.request != nil {
		t.Fatalf("A reused proposal key reached the runner: %v", err)
	}
	approve.Header().Set(store.RequestKeyHeader, "approve-search")
	if _, err := service.AnswerPromotion(t.Context(), approve); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "overlapping") {
		t.Fatalf("Expected an edit conflict, got %v", err)
	}
	list := func() []*webv1.Chat {
		t.Helper()
		rows, err := service.ListChats(t.Context(), connect.NewRequest(&webv1.ListChatsRequest{Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, RepositoryId: f.leadReport.repository}))
		if err != nil {
			t.Fatal(err)
		}
		return rows.Msg.Chats
	}
	if rows := list(); len(rows) != 2 || rows[0].GetPromotion().GetId() != proposed.Msg.Promotion.Id {
		t.Fatalf("The proposal did not survive the conflict: %v", rows)
	}
	refused := machine.request.CallId
	stageCount := func() int {
		return storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM chat_promotion_stages")
	}
	if refused == "" || stageCount() != 0 {
		t.Fatal("A refused call retained a reservation.")
	}
	// A legacy whitespace-only title exercises the fallback branch name.
	storetest.Exec(t, f.observer, "UPDATE chats SET title=' ' WHERE id=$1", source.Id)
	approve.Msg.Goal = "An earlier draft."
	machine.conflict = false
	machine.beforeReply = func(call *linkv1.MachineCall) error {
		if call.CallId == "" || call.CallId == refused {
			t.Fatal("A resolved conflict would replay the cached runner refusal.")
		}
		// The runner may already have the worktree when the reply is lost.
		return context.DeadlineExceeded
	}
	if _, err := service.AnswerPromotion(t.Context(), approve); err == nil || stageCount() != 1 {
		t.Fatalf("An uncertain timeout lost the reservation: %v", err)
	}
	approve.Msg.Goal = goal
	lost := machine.request
	if !storetest.Scalar[bool](t, f.observer, "SELECT lease_id IS NULL AND session_ready IS NULL FROM chat_promotion_stages") {
		t.Fatal("A timeout left an active lease or invented a successful copy.")
	}
	// Recover an abandoned lease after a server restart.
	storetest.Exec(t, f.observer, "UPDATE chat_promotion_stages SET lease_id='abandoned', lease_until=now()-interval '1 minute'")
	service = chats.New(f.db, f.service, promoter)
	machine.beforeReply = func(call *linkv1.MachineCall) error {
		if !proto.Equal(call, lost) {
			t.Fatal("Retry after a lost reply changed the call, worktree or source.")
		}
		// A report must be free to lock the same machine, chat and agent.
		lockCtx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		if err := f.db.Write(lockCtx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, f.connected); err != nil {
				return err
			}
			var retired bool
			err := tx.QueryRow(ctx, `SELECT a.chat_retired FROM agents a JOIN chats c ON c.agent_id=a.id
WHERE c.id=$1 AND c.promotion_id=$2 FOR UPDATE OF a,c`, source.Id, proposed.Msg.Promotion.Id).Scan(&retired)
			if retired {
				t.Error("The provisional retirement was visible during staging.")
			}
			return err
		}); err != nil {
			t.Fatalf("Staging held a database lock: %v", err)
		}
		deny := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: proposed.Msg.Promotion.Id})
		deny.Header().Set(store.RequestKeyHeader, "deny-during-stage")
		if _, err := service.AnswerPromotion(lockCtx, deny); connect.CodeOf(err) != connect.CodeFailedPrecondition {
			t.Fatalf("A concurrent denial did not respect the active reservation: %v", err)
		}
		f.commands.fail.Store(true)
		return nil
	}
	if _, err := service.AnswerPromotion(t.Context(), approve); err == nil || stageCount() != 1 {
		t.Fatalf("The failed final write did not preserve the completed copy: %v", err)
	}
	f.commands.fail.Store(false)
	f.requireStops(t, report, 0)
	if _, err := callAction(t, f.actionsFixture, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: source.AgentId, Text: "Do not change the staged session.",
	}, "after-rollback"); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "promotion") {
		t.Fatalf("The completed copy lost protection after rollback: %v", err)
	}
	machine.beforeReply = func(*linkv1.MachineCall) error {
		t.Fatal("A completed copy reached the machine again.")
		return nil
	}
	service = chats.New(f.db, f.service, promoter)
	result, err := service.AnswerPromotion(t.Context(), approve)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := service.AnswerPromotion(t.Context(), approve)
	if err != nil || !proto.Equal(result.Msg, replay.Msg) || result.Msg.AgentId != lost.GetStageChatPromotion().LeadAgentId || stageCount() != 0 {
		t.Fatalf("Commit or receipt replay lost the reserved lead or leaked a stage: %v", err)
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

func TestChatSweepWaitsForMachineBeforeLockingChat(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	f, service, _ := newRepositoryChatService(t, &promotionMachine{})
	source := startRepositoryChat(t, f, service, "Check offline search.")
	report := finishChatOpening(t, f, source)

	// Pause a Link call after it locks the machine, then let the sweep
	// select the same chat. The proposal must still be able to take its row.
	locked := make(chan int32, 1)
	resume, release := storetest.Signal(t)
	tool := storetest.Start(t, func() error {
		return f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := f.registry.Lock(ctx, tx, f.connected); err != nil {
				return err
			}
			var pid int32
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			locked <- pid
			<-resume
			_, err := service.ProposeAgentPromotion(ctx, tx, source.Id, "Add search.")
			return err
		})
	})
	defer release()
	pid := storetest.ReceiveFrom(t, tool, "Link locking the machine", locked)
	sweep := storetest.Start(t, func() error { return service.Sweep(ctx, time.Now().Add(61*time.Minute)) })
	storetest.Poll(t, "the sweep waiting for the machine", func() bool {
		return storetest.Scalar[bool](t, f.observer, `SELECT EXISTS (
SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock'
AND $1=ANY(pg_blocking_pids(pid)))`, pid)
	})
	release()
	for _, err := range []error{tool.Wait(t), sweep.Wait(t)} {
		var dbErr *store.Error
		if errors.As(err, &dbErr) {
			t.Fatalf("The concurrent transactions failed with SQLSTATE %s", dbErr.SQLState)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	f.requireStops(t, report, 0)
	if !storetest.Scalar[bool](t, f.observer, "SELECT promotion_id IS NOT NULL FROM chats WHERE id=$1", source.Id) {
		t.Fatal("The waiting sweep lost the agent's proposal.")
	}
}

func TestChatPromotionRejectsChangedSourceAndCleansReservation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	machine := &promotionMachine{}
	f, service, _ := newRepositoryChatService(t, machine)
	source := startRepositoryChat(t, f, service, "Check the index.")
	report := finishChatOpening(t, f, source)
	proposal := connect.NewRequest(&webv1.ProposePromotionRequest{ChatId: source.Id, Goal: "Implement search."})
	proposal.Header().Set(store.RequestKeyHeader, "propose")
	pending, err := service.ProposePromotion(ctx, proposal)
	if err != nil {
		t.Fatal(err)
	}
	request := &webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: pending.Msg.Promotion.Id, Accept: true}
	approve := connect.NewRequest(request)
	approve.Header().Set(store.RequestKeyHeader, "approve")
	machine.beforeReply = func(*linkv1.MachineCall) error {
		// A newer thread can be idle again by the time the copy finishes.
		storetest.Exec(t, f.observer, "UPDATE agents SET thread_revision=thread_revision+1 WHERE id=$1", source.AgentId)
		return nil
	}
	if _, err := service.AnswerPromotion(ctx, approve); connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("The approval did not reject the older snapshot: %v", err)
	}
	f.requireStops(t, report, 0)
	deny := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: request.PromotionId})
	deny.Header().Set(store.RequestKeyHeader, "deny")
	if _, err := service.AnswerPromotion(ctx, deny); err != nil {
		t.Fatal(err)
	}
	if !storetest.Scalar[bool](t, f.observer, `SELECT c.promotion_id IS NULL AND c.promoted_project_id IS NULL
AND NOT a.chat_retired AND NOT EXISTS (SELECT FROM chat_promotion_stages)
FROM chats c JOIN agents a ON a.id=c.agent_id WHERE c.id=$1`, source.Id) {
		t.Fatal("Denial left a reserved copy or an unavailable source chat.")
	}
}

func TestChatPromotionReservesSourceUntilDeclined(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	machine := &promotionMachine{beforeReply: func(*linkv1.MachineCall) error { return context.DeadlineExceeded }}
	f, service, _ := newRepositoryChatService(t, machine)
	source := startRepositoryChat(t, f, service, "Check the catalog.")
	report := finishChatOpening(t, f, source)
	proposal := connect.NewRequest(&webv1.ProposePromotionRequest{ChatId: source.Id, Goal: "Add search."})
	proposal.Header().Set(store.RequestKeyHeader, "propose")
	pending, err := service.ProposePromotion(ctx, proposal)
	if err != nil {
		t.Fatal(err)
	}
	rename := connect.NewRequest(&webv1.RenameChatRequest{ChatId: source.Id, Title: "Catalog search"})
	rename.Header().Set(store.RequestKeyHeader, "rename-proposal")
	if _, err := service.RenameChat(ctx, rename); err != nil {
		t.Fatalf("A proposal alone blocked changes: %v", err)
	}
	approve := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: pending.Msg.Promotion.Id, Accept: true})
	approve.Header().Set(store.RequestKeyHeader, "approve")
	if _, err := service.AnswerPromotion(ctx, approve); err == nil || machine.request == nil {
		t.Fatalf("Expected a lost staging reply: %v", err)
	}
	revision := func() int64 {
		return storetest.Scalar[int64](t, f.observer, "SELECT thread_revision FROM agents WHERE id=$1", source.AgentId)
	}
	before := revision()
	check := func(err error) {
		t.Helper()
		if connect.CodeOf(err) != connect.CodeFailedPrecondition || !strings.Contains(err.Error(), "promotion") {
			t.Fatalf("Expected a recoverable promotion refusal, got %v", err)
		}
	}
	origins, err := auth.NewOriginPolicy("http://127.0.0.1", nil)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(api.NewHandler(api.Options{Origins: origins, Sessions: f.service.sessions, Agents: f.service}))
	t.Cleanup(server.Close)
	client := lgtmv1connect.NewAgentServiceClient(server.Client(), server.URL)
	send := &webv1.SendMessageRequest{AgentId: source.AgentId, Text: "Check the index.", SendNow: true}
	_, err = callAction(t, f.actionsFixture, client.SendMessage, send, "send-now")
	check(err)
	_, err = callAction(t, f.actionsFixture, client.CompactAgent, &webv1.CompactAgentRequest{AgentId: source.AgentId}, "compact")
	check(err)
	_, err = callAction(t, f.actionsFixture, client.StopAgent, &webv1.StopAgentRequest{AgentId: source.AgentId}, "stop")
	check(err)
	_, err = callAction(t, f.actionsFixture, client.ChangeAgentRunMode, &webv1.ChangeAgentRunModeRequest{AgentId: source.AgentId, RunMode: modeInteractive}, "change-mode")
	check(err)
	_, err = callAction(t, f.actionsFixture, client.SetAgentLevel, &webv1.SetAgentLevelRequest{AgentId: source.AgentId, Level: webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY}, "change-level")
	check(err)
	err = f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		if _, err := f.registry.Lock(ctx, tx, f.connected); err != nil {
			return err
		}
		_, err := f.service.DeliverMessage(ctx, tx, f.connected, source.AgentId, ownerMessage, "A stored message.")
		return err
	})
	if !CannotReceive(err) || !strings.Contains(err.Error(), "promotion") {
		t.Fatalf("Stored message bypassed the reservation: %v", err)
	}
	if revision() != before {
		t.Fatal("A refused action advanced the reserved thread.")
	}
	f.requireStops(t, report, 0)
	deny := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: source.Id, PromotionId: pending.Msg.Promotion.Id})
	deny.Header().Set(store.RequestKeyHeader, "decline")
	if _, err := service.AnswerPromotion(ctx, deny); err != nil {
		t.Fatal(err)
	}
	if _, err := callAction(t, f.actionsFixture, client.SendMessage, send, "send-now"); err != nil || revision() == before {
		t.Fatalf("Decline did not reopen the chat for the refused message: %v", err)
	}
}
