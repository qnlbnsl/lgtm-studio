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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
)

type promotionCommands struct{ resumeCommandFixture }

func (promotionCommands) AllowAgentStart(context.Context, *store.Tx, string) (bool, error) {
	return true, nil
}

type promotionMachine struct {
	beforeReply func(*linkv1.MachineCall) error
	conflict    bool
	request     *linkv1.MachineCall
}

func (m *promotionMachine) Call(_ context.Context, _ string, req machinecalls.Request) (machinecalls.Result, error) {
	m.request = req.Call
	if m.beforeReply != nil {
		if err := m.beforeReply(req.Call); err != nil {
			return machinecalls.Result{}, err
		}
	}
	reply := &linkv1.CallReply{}
	if m.conflict {
		reply.Result = &linkv1.CallReply_Error{Error: &linkv1.CallError{Kind: linkv1.CallErrorKind_CALL_ERROR_KIND_DIRTY}}
	} else {
		reply.Result = &linkv1.CallReply_StageChatPromotion{StageChatPromotion: &linkv1.StageChatPromotionReply{SessionReady: true}}
	}
	return machinecalls.Result{Reply: reply}, nil
}

func TestPromoteRepositoryChat(t *testing.T) {
	for _, state := range []string{"idle", "stopped"} {
		t.Run(state, func(t *testing.T) {
			f := newActionsFixture(t)
			machine := f.connected
			parent := f.idleLead(t, machine)
			storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
			choice := f.saveChoice(t, machine)
			source, other := f.seedCountLead(t, machine, state, state == "idle"), f.seedCountLead(t, machine, "idle", true)
			session := recordsID(t)
			chat := &webv1.Chat{Id: recordsID(t), Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, Title: "A renamed chat", AgentId: source,
				ClientId: machine, SignInId: choice.GetSignInId(), RepositoryId: parent.repository, Promotion: &webv1.ChatPromotion{Goal: "Original proposal"}}
			for _, id := range []string{source, other} {
				chatID := chat.Id
				if id == other {
					chatID = recordsID(t)
				}
				storetest.Exec(t, f.observer, `UPDATE agents SET chat_id=$2, role='repository_chat', name='Chat '||id, project_id=$3,
started_by_agent_id=$4, sign_in_id=$5, sign_in_revision=1, session_id=$6, chat_idle_since=now() WHERE id=$1`, id, chatID, parent.project, parent.agent, chat.SignInId, session)
			}
			f.apply(t, machine, func(ctx context.Context, tx *store.Tx) error {
				if err := f.registry.ApplyFacts(ctx, tx, machine, &linkv1.Facts{Os: "Linux", AgentLimit: 3}); err != nil {
					return err
				}
				return f.registry.ApplyIsolation(ctx, tx, machine, &linkv1.Isolation{Kind: linkv1.IsolationKind_ISOLATION_KIND_BUBBLEWRAP, State: linkv1.IsolationState_ISOLATION_STATE_WORKS}, time.Now())
			})
			client := &promotionMachine{conflict: true}
			s := projects.NewService(f.db, nil, f.registry, promotionCommands{resumeCommandFixture{f.commands}}, nil, t.Context())
			s.SetAgentLifecycle(f.service)
			s.SetPromotionClient(client)
			const goal = "  Edited goal.\nKeep every detail, including spaces.  "
			if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), chats.Migrations()); err != nil {
				t.Fatal(err)
			}
			chat.Promotion.Id = recordsID(t)
			storetest.Exec(t, f.observer, `INSERT INTO chats(id,scope,repository_id,agent_id,title,promotion_id,promotion_goal)
VALUES ($1,'repository',$2,$3,$4,$5,$6)`, chat.Id, chat.RepositoryId, chat.AgentId, chat.Title, chat.Promotion.Id, chat.Promotion.Goal)
			service := chats.New(f.db, f.service, s)
			var project, lead string
			promote := func() error {
				req := connect.NewRequest(&webv1.AnswerPromotionRequest{ChatId: chat.Id, PromotionId: chat.Promotion.Id, Accept: true, Goal: goal})
				req.Header().Set(store.RequestKeyHeader, recordsID(t))
				result, err := service.AnswerPromotion(t.Context(), req)
				if err == nil {
					project, lead = result.Msg.ProjectId, result.Msg.AgentId
				}
				return err
			}
			if err := promote(); err == nil || !strings.Contains(err.Error(), "overlapping") {
				t.Fatalf("expected a recoverable conflict, got %v", err)
			}
			if storetest.Scalar[bool](t, f.observer, "SELECT chat_retired FROM agents WHERE id=$1", source) ||
				storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM projects") != 1 ||
				storetest.Scalar[int](t, f.observer, "SELECT count(*) FROM agent_stop_intents") != 0 ||
				len(f.resumeStarts(t, machine)) != 0 {
				t.Fatal("refusal left a project, stop, start, or retired chat")
			}
			client.conflict = false
			if state == "stopped" {
				client.beforeReply = func(*linkv1.MachineCall) error {
					err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
						_, err := f.service.resumeAgent(ctx, tx, source, "Reopen this conversation.")
						return err
					})
					if err != errChatPromoting {
						t.Fatalf("A staged chat did not refuse a resume: %v", err)
					}
					return nil
				}
			}
			if err := promote(); err != nil {
				t.Fatal(err)
			}
			starts := f.resumeStarts(t, machine)
			if len(starts) != 1 {
				t.Fatalf("queued %d lead starts", len(starts))
			}
			start := starts[0].GetStartAgent()
			stage := client.request.GetStageChatPromotion()
			if !client.request.Changes || stage.SourceAgentId != source || stage.LeadAgentId != lead || stage.Branch != start.GetWorktreeBranch() ||
				stage.StartPoint != "main" || stage.SessionId != session || start.GetResumeSessionId() != session ||
				start.GetSignInId() != chat.SignInId || start.PromotionSourceAgentId != source || !start.KeepCheckout || start.OpeningTurn != 2 ||
				!strings.HasSuffix(start.Goal, goal) || !strings.Contains(start.Goal, chat.Promotion.Goal) {
				t.Fatalf("incorrect handoff: %v %v", stage, start)
			}
			if !storetest.Scalar[bool](t, f.observer, "SELECT goal=$2 AND name=$3 AND lead_agent_id=$4 FROM projects WHERE id=$1", project, goal, chat.Title, lead) ||
				!storetest.Scalar[bool](t, f.observer, "SELECT chat_retired FROM agents WHERE id=$1", source) ||
				!storetest.Scalar[bool](t, f.observer, "SELECT NOT chat_retired AND state='idle' FROM agents WHERE id=$1", other) ||
				!storetest.Scalar[bool](t, f.observer, "SELECT text=$2 FROM thread_items WHERE agent_id=$1 AND number=1", lead, initialRecordsGoal) ||
				!storetest.Scalar[bool](t, f.observer, "SELECT text=$2 AND start_id IS NOT NULL FROM thread_items WHERE agent_id=$1 AND number=2", lead, goal) {
				t.Fatal("promotion lost the title, goal, history or other chat")
			}
			if err := promote(); err == nil {
				t.Fatal("promoted a retired chat twice")
			}
		})
	}
}
