package chats

import (
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machinecalls"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// ProposeAgentPromotion takes the chat ID from the authenticated start, never
// from tool arguments. It creates the same pending request as the owner's menu.
func (s *Service) ProposeAgentPromotion(ctx context.Context, tx *store.Tx, chatID, goal string) (string, error) {
	if !identifier.MatchString(chatID) || !validMessage(goal) {
		return "", publicError(errInvalid)
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	tag, err := tx.Exec(ctx, `
UPDATE chats SET promotion_id = $2, promotion_goal = $3, updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND scope = 'repository' AND promotion_id IS NULL AND promoted_project_id IS NULL`, chatID, id, goal)
	if err != nil {
		return "", err
	}
	if tag.RowsAffected() == 0 {
		chat, err := byID(ctx, tx, chatID)
		if err != nil {
			return "", publicError(err)
		}
		if chat.Scope != webv1.ChatScope_CHAT_SCOPE_REPOSITORY {
			return "", publicError(errNotRepository)
		}
		return "", publicError(errPending)
	}
	return id, nil
}

func (s *Service) ProposePromotion(ctx context.Context, req *connect.Request[webv1.ProposePromotionRequest]) (*connect.Response[webv1.ProposePromotionResponse], error) {
	m := req.Msg
	if !identifier.MatchString(m.ChatId) || !validMessage(m.Goal) {
		return nil, publicError(errInvalid)
	}
	res := new(webv1.ProposePromotionResponse)
	err := s.write(ctx, req.Header(), rpc.ChatServiceProposePromotionProcedure, m, res, func(ctx context.Context, tx *store.Tx) error {
		id, err := s.ProposeAgentPromotion(ctx, tx, m.ChatId, m.Goal)
		if err != nil {
			return err
		}
		res.Promotion = &webv1.ChatPromotion{Id: id, Goal: m.Goal}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

func (s *Service) AnswerPromotion(ctx context.Context, req *connect.Request[webv1.AnswerPromotionRequest]) (*connect.Response[webv1.AnswerPromotionResponse], error) {
	m := req.Msg
	if !identifier.MatchString(m.ChatId) || !identifier.MatchString(m.PromotionId) || (m.Goal != "" && !validMessage(m.Goal)) {
		return nil, publicError(errInvalid)
	}
	res := new(webv1.AnswerPromotionResponse)
	// First honor an existing receipt (including a conflicting key). A new
	// acceptance needs a completed stage before it can save a receipt.
	answer := func(ctx context.Context, tx *store.Tx) error {
		chat, stage, err := s.lockProposal(ctx, tx, m)
		if err != nil {
			return err
		}
		if m.Accept {
			if stage.SessionReady == nil {
				return errNeedsStage
			}
			res.ProjectId, res.AgentId, err = s.promoter.PromoteChat(ctx, tx, chat, approvedGoal(chat, m), stage)
			if err != nil {
				return err
			}
			if res.ProjectId != stage.ProjectID || res.AgentId != stage.LeadID {
				return errUnavailable
			}
		}
		if _, err := tx.Exec(ctx, "DELETE FROM chat_promotion_stages WHERE promotion_id=$1", m.PromotionId); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
UPDATE chats SET promotion_id = NULL, promotion_goal = NULL,
    promoted_project_id = nullif($3,''), updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND promotion_id = $2`, m.ChatId, m.PromotionId, res.ProjectId)
		if err == nil && tag.RowsAffected() != 1 {
			return errStale
		}
		return err
	}
	write := func() error {
		return s.write(ctx, req.Header(), rpc.ChatServiceAnswerPromotionProcedure, m, res, answer)
	}
	err := write()
	if errors.Is(err, errNeedsStage) {
		if err := s.stagePromotion(ctx, m); err != nil {
			return nil, publicError(err)
		}
		err = write()
	}
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

var (
	ErrPromotionReserved = store.NewDomainError("This chat is reserved for promotion. Retry or decline the promotion before changing the chat.")
	errNeedsStage        = store.NewDomainError("The project worktree has not been prepared.")
	errStaging           = store.NewDomainError("This promotion is already being prepared. Try again shortly.")
)

// CheckPromotionReservation runs under the source machine lock for agent
// actions, or under the chat lock for renames. Either lock serializes with
// reservation. A lost reply or failed commit must keep protecting the copy,
// even when no runner call holds the lease.
func CheckPromotionReservation(ctx context.Context, tx *store.Tx, agentID string) error {
	var reserved bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
    SELECT 1 FROM chats c JOIN chat_promotion_stages s ON s.promotion_id=c.promotion_id
    WHERE c.agent_id=$1)`, agentID).Scan(&reserved)
	if err != nil {
		return err
	}
	if reserved {
		return ErrPromotionReserved
	}
	return nil
}

func approvedGoal(chat *webv1.Chat, m *webv1.AnswerPromotionRequest) string {
	if m.Goal != "" {
		return m.Goal
	}
	return chat.Promotion.Goal
}

// Link takes the machine before updating the chat. A denial needs only
// the chat lock, so it still works after a machine has been removed.
func (s *Service) lockProposal(ctx context.Context, tx *store.Tx, m *webv1.AnswerPromotionRequest) (*webv1.Chat, *projects.PromotionStage, error) {
	var machine string
	if m.Accept {
		if s.promoter == nil || s.runtime == nil {
			return nil, nil, errUnavailable
		}
		err := tx.QueryRow(ctx, `SELECT a.machine_id FROM chats c JOIN agents a ON a.id=c.agent_id
WHERE c.id=$1 AND c.promotion_id=$2`, m.ChatId, m.PromotionId).Scan(&machine)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, errStale
		}
		if err != nil {
			return nil, nil, err
		}
		if err := s.runtime.LockChatMachine(ctx, tx, machine); err != nil {
			return nil, nil, err
		}
	}
	var id string
	err := tx.QueryRow(ctx, `SELECT id FROM chats WHERE id=$1 AND promotion_id=$2
AND scope='repository' AND promoted_project_id IS NULL FOR UPDATE`, m.ChatId, m.PromotionId).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, errStale
	}
	if err != nil {
		return nil, nil, err
	}
	stage := new(projects.PromotionStage)
	var busy bool
	err = tx.QueryRow(ctx, `SELECT project_id, lead_id, call_id, fingerprint, session_ready,
coalesce(lease_until > clock_timestamp(), false)
FROM chat_promotion_stages WHERE promotion_id=$1 FOR UPDATE`, m.PromotionId).Scan(
		&stage.ProjectID, &stage.LeadID, &stage.CallID, &stage.Fingerprint, &stage.SessionReady, &busy)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	if busy {
		return nil, nil, errStaging
	}
	if !m.Accept {
		return nil, nil, nil
	}
	chat, err := byID(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	if chat.RunnerId != machine {
		return nil, nil, errStale
	}
	return chat, stage, nil
}

func (s *Service) stagePromotion(ctx context.Context, m *webv1.AnswerPromotionRequest) error {
	lease, err := store.NewID()
	if err != nil {
		return errUnavailable
	}
	var stage *projects.PromotionStage
	var machine string
	var refusal *connect.Error
	err = s.db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
		refusal = nil
		chat, plan, err := s.lockProposal(ctx, tx, m)
		if err != nil || plan.SessionReady != nil {
			return err
		}
		if plan.CallID == "" {
			for _, id := range []*string{&plan.ProjectID, &plan.LeadID, &plan.CallID} {
				if *id, err = store.NewID(); err != nil {
					return err
				}
			}
		}
		if err := s.promoter.PrepareChatPromotion(ctx, tx, chat, approvedGoal(chat, m), plan); err != nil {
			refusal = workflow.Public(err)
			return err
		}
		stage, machine = plan, chat.RunnerId
		_, err = tx.Exec(ctx, `INSERT INTO chat_promotion_stages
(promotion_id, project_id, lead_id, call_id, fingerprint, lease_id, lease_until)
VALUES ($1,$2,$3,$4,$5,$6,clock_timestamp() + $7::bigint * interval '1 microsecond')
ON CONFLICT (promotion_id) DO UPDATE SET lease_id=excluded.lease_id, lease_until=excluded.lease_until`,
			m.PromotionId, plan.ProjectID, plan.LeadID, plan.CallID, plan.Fingerprint, lease,
			(machinecalls.PromotionReplyLimit + 30*time.Second).Microseconds())
		return err
	})
	if refusal != nil {
		return refusal
	}
	if err != nil || stage == nil {
		return err
	}

	callCtx, cancel := context.WithTimeout(ctx, machinecalls.PromotionReplyLimit)
	callErr := s.promoter.StageChatPromotion(callCtx, machine, stage)
	cancel()
	// Save success before the final keyed write. A failed recheck or a page
	// disconnect must not strand the lease or repeat a successful copy.
	cleanup, release := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer release()
	err = s.db.Write(cleanup, func(ctx context.Context, tx *store.Tx) error {
		query := `UPDATE chat_promotion_stages SET lease_id=NULL, lease_until=NULL, session_ready=$3
WHERE promotion_id=$1 AND lease_id=$2`
		args := []any{m.PromotionId, lease, stage.SessionReady}
		if stage.Refused {
			query = "DELETE FROM chat_promotion_stages WHERE promotion_id=$1 AND lease_id=$2"
			args = args[:2]
		}
		tag, err := tx.Exec(ctx, query, args...)
		if err == nil && tag.RowsAffected() != 1 {
			return errStale
		}
		return err
	})
	if err != nil {
		return err
	}
	return callErr
}
