package chats

import (
	"context"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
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
	err := s.write(ctx, req.Header(), rpc.ChatServiceAnswerPromotionProcedure, m, res, func(ctx context.Context, tx *store.Tx) error {
		// Claim the exact pending request before invoking the promoter. A
		// concurrent denial or acceptance must never act on its replacement.
		var goal string
		err := tx.QueryRow(ctx, `
SELECT promotion_goal FROM chats WHERE id = $1 AND promotion_id = $2
AND scope = 'repository' AND promoted_project_id IS NULL FOR UPDATE`, m.ChatId, m.PromotionId).Scan(&goal)
		if err == pgx.ErrNoRows {
			return errStale
		}
		if err != nil {
			return err
		}
		if m.Accept {
			if s.promoter == nil {
				return errUnavailable
			}
			chat, err := byID(ctx, tx, m.ChatId)
			if err != nil {
				return err
			}
			if m.Goal != "" {
				goal = m.Goal
			}
			res.ProjectId, res.AgentId, err = s.promoter.PromoteChat(ctx, tx, chat, goal)
			if err != nil {
				return err
			}
			if res.ProjectId == "" || res.AgentId == "" {
				return errUnavailable
			}
		}
		tag, err := tx.Exec(ctx, `
UPDATE chats SET promotion_id = NULL, promotion_goal = NULL,
    promoted_project_id = nullif($3,''), updated_at = CURRENT_TIMESTAMP
WHERE id = $1 AND promotion_id = $2`, m.ChatId, m.PromotionId, res.ProjectId)
		if err == nil && tag.RowsAffected() != 1 {
			return errStale
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}
