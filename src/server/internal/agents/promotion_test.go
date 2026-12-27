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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/sessionrecovery"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

type promotionCommands struct{ resumeCommandFixture }

func (promotionCommands) AllowAgentStart(context.Context, *store.Tx, string) (bool, error) {
	return true, nil
}

func TestPromotionSeesRecoveryClaimCommittedWhileWaiting(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	machine := &promotionMachine{}
	f, service, promoter := newRepositoryChatService(t, machine)
	source := startRepositoryChat(t, f, service, "Check the search index.")
	finishChatOpening(t, f, source)
	session, backup := recordsID(t), recordsID(t)
	storetest.Exec(t, f.observer, `UPDATE agents SET state='stopped', holds_folder=false, session_id=$2 WHERE id=$1`, source.AgentId, session)
	storetest.Exec(t, f.observer, `INSERT INTO native_session_backups
(id,agent_id,session_id,harness,sign_in_id,filename,digest,ciphertext)
VALUES ($1,$2,$3,'claude',$4,'example',$5,'example')`, backup, source.AgentId, session, source.SignInId, make([]byte, 32))
	storetest.Exec(t, f.observer, "INSERT INTO native_session_heads VALUES ($1,$2)", source.AgentId, backup)
	destination := f.seedCountLead(t, f.machine(t), "starting", true)
	const goal = "Implement offline search."
	control := &projects.PromotionStage{ProjectID: recordsID(t), LeadID: recordsID(t), CallID: recordsID(t)}
	if err := f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		return promoter.PrepareChatPromotion(ctx, tx, source, goal, control)
	}); err != nil || control.Fingerprint == "" {
		t.Fatalf("The source could not be promoted before the claim: %v", err)
	}
	claimed := make(chan int32, 1)
	finish, release := storetest.Signal(t)
	claim := storetest.Start(t, func() error {
		return f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			if _, err := sessionrecovery.Claim(ctx, tx, source.AgentId, source.RepositoryId, source.SignInId, "claude", destination); err != nil {
				return err
			}
			var pid int32
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			claimed <- pid
			<-finish
			return nil
		})
	})
	defer release()
	blocker := storetest.ReceiveFrom(t, claim, "the locked recovery source", claimed)
	promoting := make(chan int32, 1)
	stage := &projects.PromotionStage{ProjectID: recordsID(t), LeadID: recordsID(t), CallID: recordsID(t)}
	promotion := storetest.Start(t, func() error {
		return f.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
			var pid int32
			if err := tx.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			promoting <- pid
			return promoter.PrepareChatPromotion(ctx, tx, source, goal, stage)
		})
	})
	waiter := storetest.ReceiveFrom(t, promotion, "the promotion transaction", promoting)
	storetest.WaitOnRow(t, f.observer, waiter, blocker)
	release()
	if err := claim.Wait(t); err != nil {
		t.Fatal(err)
	}
	if err := promotion.Wait(t); err == nil || !strings.Contains(err.Error(), "no longer available for promotion") {
		t.Fatalf("Promotion did not see the committed recovery claim: %v", err)
	}
	if stage.Fingerprint != "" || !storetest.Scalar[bool](t, f.observer, `
SELECT NOT chat_retired AND EXISTS (SELECT FROM native_session_restores WHERE agent_id=$2 AND backup_id=$3)
FROM agents WHERE id=$1`, source.AgentId, destination, backup) {
		t.Fatal("The promotion changed the source or its recovery reservation.")
	}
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
	t.Parallel()
	for _, state := range []string{"idle", "stopped"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			f := newActionsFixture(t)
			machine := f.connected
			parent := f.idleLead(t, machine)
			storetest.Exec(t, f.observer, "UPDATE projects SET kind='repository' WHERE id=$1", parent.project)
			choice := f.saveChoice(t, machine)
			source, other := f.seedCountLead(t, machine, state, state == "idle"), f.seedCountLead(t, machine, "idle", true)
			session := recordsID(t)
			chat := &webv1.Chat{Id: recordsID(t), Scope: webv1.ChatScope_CHAT_SCOPE_REPOSITORY, Title: "A renamed chat", AgentId: source,
				RunnerId: machine, SignInId: choice.GetSignInId(), RepositoryId: parent.repository, Promotion: &webv1.ChatPromotion{Goal: "Original proposal"}}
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
			if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(), Migrations(), workflow.Migrations(), chats.Migrations()); err != nil {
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
