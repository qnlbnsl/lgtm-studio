package chats

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	rpc "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/titles"
)

// A stop or resume from AgentService, including recovery after a restart,
// changes what the list shows without maintaining a second lifecycle record.
const chatQuery = `
SELECT c.id, c.scope, coalesce(c.repository_id,''), coalesce(c.project_id,''), c.agent_id,
       c.title, c.skills_level, c.pull_review, coalesce(c.architecture_repository_id,''),
       c.created_at, c.updated_at, c.promotion_id, c.promotion_goal,
       a.state, a.machine_id, coalesce(a.sign_in_id,''), a.started_at, a.last_output_at, i.began_at,c.starter_files
FROM chats c JOIN agents a ON a.id = c.agent_id
LEFT JOIN thread_items i ON i.agent_id = a.id AND i.number = a.last_item_number
WHERE c.promoted_project_id IS NULL`

func scanChat(row pgx.Row) (*webv1.Chat, error) {
	chat := new(webv1.Chat)
	var scope, state string
	var created, updated time.Time
	var started, output, item *time.Time
	var proposal, goal, starter *string
	err := row.Scan(&chat.Id, &scope, &chat.RepositoryId, &chat.ProjectId, &chat.AgentId,
		&chat.Title, &chat.SkillsLevel, &chat.PullReview, &chat.ArchitectureRepositoryId, &created, &updated, &proposal, &goal, &state, &chat.RunnerId, &chat.SignInId, &started, &output, &item, &starter)
	if err != nil {
		return nil, err
	}
	if starter != nil {
		if err := json.Unmarshal([]byte(*starter), &chat.StarterFiles); err != nil {
			return nil, err
		}
	}
	switch scope {
	case "global":
		chat.Scope = webv1.ChatScope_CHAT_SCOPE_GLOBAL
	case "repository":
		chat.Scope = webv1.ChatScope_CHAT_SCOPE_REPOSITORY
	case "project":
		chat.Scope = webv1.ChatScope_CHAT_SCOPE_PROJECT
	}
	chat.State = webv1.ChatState_CHAT_STATE_OPEN
	if state == "stopped" || state == "failed" {
		chat.State = webv1.ChatState_CHAT_STATE_CLOSED
	}
	if proposal != nil && goal != nil {
		chat.Promotion = &webv1.ChatPromotion{Id: *proposal, Goal: *goal}
	}
	for _, at := range []*time.Time{started, output, item} {
		if at != nil && at.After(updated) {
			updated = *at
		}
	}
	chat.CreatedAt = timestamppb.New(created)
	chat.UpdatedAt = timestamppb.New(updated)
	return chat, nil
}

func byID(ctx context.Context, tx *store.Tx, id string) (*webv1.Chat, error) {
	return scanChat(tx.QueryRow(ctx, chatQuery+" AND c.id = $1", id))
}

func (s *Service) ListChats(ctx context.Context, req *connect.Request[webv1.ListChatsRequest]) (*connect.Response[webv1.ListChatsResponse], error) {
	m := req.Msg
	scope := scopeName(m.Scope, m.RepositoryId, m.ProjectId)
	// The conversation of a dedicated Architecture agent is a global chat that belongs to the
	// Architecture page of its repository (decision of 2026-12-15). The list of the overall chats
	// leaves those out. A list that names the repository returns only that repository's, without the
	// agents that only describe a share of its map.
	if scope == "" || m.IncludeRepositoryChats && (scope != "global" || m.ArchitectureRepositoryId != "") || m.ArchitectureRepositoryId != "" && (scope != "global" || !identifier.MatchString(m.ArchitectureRepositoryId)) {
		return nil, publicError(errInvalid)
	}
	res := &webv1.ListChatsResponse{SupportsSkills: true}
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, chatQuery+`
AND ((c.scope = $1 AND coalesce(c.repository_id,'') = $2 AND coalesce(c.project_id,'') = $3)
     OR ($5 AND c.scope='repository'))
AND coalesce(c.architecture_repository_id,'') = $4 AND NOT c.architecture_describer`,
			scope, m.RepositoryId, m.ProjectId, m.ArchitectureRepositoryId, m.IncludeRepositoryChats)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			chat, err := scanChat(rows)
			if err != nil {
				return err
			}
			res.Chats = append(res.Chats, chat)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, publicError(err)
	}
	slices.SortFunc(res.Chats, func(a, b *webv1.Chat) int {
		return cmp.Or(b.UpdatedAt.AsTime().Compare(a.UpdatedAt.AsTime()), cmp.Compare(b.Id, a.Id))
	})
	return connect.NewResponse(res), nil
}

func (s *Service) CreateChat(ctx context.Context, req *connect.Request[webv1.CreateChatRequest]) (*connect.Response[webv1.CreateChatResponse], error) {
	m := req.Msg
	scope := scopeName(m.Scope, m.RepositoryId, m.ProjectId)
	if m.Starter && (scope != "global" || m.SkillsLevel != "" || m.PullReview != "") || scope == "" || !validMessage(m.Text) || !validChoices(m) || (m.Title != "" && !validTitle(m.Title)) {
		return nil, publicError(errInvalid)
	}
	title := strings.TrimSpace(m.Title)
	if title == "" {
		title = titles.FromText(m.Text)
		if !validTitle(title) {
			title = "New chat"
		}
	}
	res := new(webv1.CreateChatResponse)
	err := s.write(ctx, req.Header(), rpc.ChatServiceCreateChatProcedure, m, res, func(ctx context.Context, tx *store.Tx) error {
		if s.runtime == nil {
			return errUnavailable
		}
		opening, err := openingContext(ctx, tx, m)
		if err != nil {
			return err
		}
		id, err := store.NewID()
		if err != nil {
			return err
		}
		agentID, err := s.runtime.StartChat(ctx, tx, id, m, opening)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
INSERT INTO chats (id,scope,repository_id,project_id,agent_id,title,skills_level,pull_review,starter_files)
VALUES ($1,$2,nullif($3,''),nullif($4,''),$5,$6,$7,$8,CASE WHEN $9 THEN '{}' ELSE NULL END)`, id, scope, m.RepositoryId, m.ProjectId, agentID, title, m.SkillsLevel, m.PullReview, m.Starter)
		if err != nil {
			return err
		}
		res.Chat, err = byID(ctx, tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

func (s *Service) RenameChat(ctx context.Context, req *connect.Request[webv1.RenameChatRequest]) (*connect.Response[webv1.RenameChatResponse], error) {
	m := req.Msg
	if !identifier.MatchString(m.ChatId) || !validTitle(m.Title) {
		return nil, publicError(errInvalid)
	}
	res := new(webv1.RenameChatResponse)
	err := s.write(ctx, req.Header(), rpc.ChatServiceRenameChatProcedure, m, res, func(ctx context.Context, tx *store.Tx) error {
		// Take the row before checking for a stage. A concurrent reservation
		// may have committed while the rename waited for this lock.
		var agentID string
		if err := tx.QueryRow(ctx, "SELECT agent_id FROM chats WHERE id=$1 AND promoted_project_id IS NULL FOR UPDATE", m.ChatId).Scan(&agentID); err != nil {
			return err
		}
		if err := CheckPromotionReservation(ctx, tx, agentID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "UPDATE chats SET title = $2 WHERE id = $1 AND promoted_project_id IS NULL", m.ChatId, strings.TrimSpace(m.Title))
		if err != nil {
			return err
		}
		res.Chat, err = byID(ctx, tx, m.ChatId)
		return err
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}

func (s *Service) GetReadUp(ctx context.Context, req *connect.Request[webv1.GetReadUpRequest]) (*connect.Response[webv1.GetReadUpResponse], error) {
	if !identifier.MatchString(req.Msg.RepositoryId) {
		return nil, publicError(errInvalid)
	}
	res := new(webv1.GetReadUpResponse)
	err := s.db.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		res.Text, err = readUp(ctx, tx, req.Msg.RepositoryId)
		return err
	})
	if err != nil {
		return nil, publicError(err)
	}
	return connect.NewResponse(res), nil
}

func saveReadUp(ctx context.Context, tx *store.Tx, repositoryID, text string) error {
	if !identifier.MatchString(repositoryID) || !validText(text, readUpLimit) {
		return errInvalid
	}
	tag, err := tx.Exec(ctx, `
INSERT INTO chat_read_ups (repository_id, body)
SELECT id, $2 FROM repositories WHERE id = $1 AND NOT removed
ON CONFLICT (repository_id) DO UPDATE SET body = excluded.body`, repositoryID, text)
	if err == nil && tag.RowsAffected() == 0 {
		return errMissing
	}
	return err
}

// SetAgentReadUp runs under the tool receipt of the repository agent or a repository chat.
func (s *Service) SetAgentReadUp(ctx context.Context, tx *store.Tx, repositoryID, text string) error {
	return publicError(saveReadUp(ctx, tx, repositoryID, text))
}

func (s *Service) SetReadUp(ctx context.Context, req *connect.Request[webv1.SetReadUpRequest]) (*connect.Response[webv1.SetReadUpResponse], error) {
	m := req.Msg
	if !identifier.MatchString(m.RepositoryId) || !validText(m.Text, readUpLimit) {
		return nil, publicError(errInvalid)
	}
	res := new(webv1.SetReadUpResponse)
	err := s.write(ctx, req.Header(), rpc.ChatServiceSetReadUpProcedure, m, res, func(ctx context.Context, tx *store.Tx) error {
		return saveReadUp(ctx, tx, m.RepositoryId, m.Text)
	})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(res), nil
}
