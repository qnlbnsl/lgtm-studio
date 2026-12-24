package agents

import (
	"context"
	"fmt"
	"slices"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func (s *Service) CreateModelProjectIntent(ctx context.Context, r *connect.Request[v1.CreateModelProjectIntentRequest]) (*connect.Response[v1.CreateModelProjectIntentResponse], error) {
	if s.modelPolicy == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errLeadStartBinding)
	}
	return s.modelPolicy.CreateModelProjectIntent(ctx, r)
}

func (s *Service) GrantModelOverride(ctx context.Context, r *connect.Request[v1.GrantModelOverrideRequest]) (*connect.Response[v1.GrantModelOverrideResponse], error) {
	if s.modelPolicy == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errLeadStartBinding)
	}
	return s.modelPolicy.GrantModelOverride(ctx, r)
}
func (s *Service) RevokeModelOverride(ctx context.Context, r *connect.Request[v1.RevokeModelOverrideRequest]) (*connect.Response[v1.RevokeModelOverrideResponse], error) {
	if s.modelPolicy == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errLeadStartBinding)
	}
	return s.modelPolicy.RevokeModelOverride(ctx, r)
}

func (s *Service) CheckModelGrantAuthority(ctx context.Context, tx *store.Tx, id string) error {
	if s.modelPolicy == nil {
		return nil
	}
	return s.modelPolicy.CheckGrantAuthority(ctx, tx, id)
}

func (s *Service) appliedModelNote(ctx context.Context, tx *store.Tx, g *v1.ModelOverrideGrant, r *v1.ModelResolution) error {
	agent := g.ThreadAgentId
	if agent == "" {
		if err := tx.QueryRow(ctx, `SELECT p.lead_agent_id FROM projects p JOIN tasks t ON t.project_id=p.id WHERE t.id=$1`, g.Scope.TaskId).Scan(&agent); err != nil {
			return err
		}
	}
	var turn int64
	if err := tx.QueryRow(ctx, "SELECT last_turn FROM agents WHERE id=$1", agent).Scan(&turn); err != nil {
		return err
	}
	subject := fmt.Sprintf("User override applied: %s, %s, %s effort.", r.Selection.Harness, r.Selection.CanonicalModel, r.Selection.EffortId)
	if err := appendLeadNoteWithSubject(ctx, tx, agent, turn, v1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED, subject, false); err != nil {
		return err
	}
	var item uint64
	if err := tx.QueryRow(ctx, "SELECT last_item_number FROM agents WHERE id=$1", agent).Scan(&item); err != nil {
		return err
	}
	return s.modelPolicy.SaveThreadNote(ctx, tx, agent, item, &v1.ThreadNote{Kind: v1.ThreadNoteKind_THREAD_NOTE_KIND_CHOICES_CHANGED, Subject: proto.String(subject), ModelResolution: proto.CloneOf(r), ModelGrant: proto.CloneOf(g)})
}

func (s *Service) fillModelNotes(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, agent string, items []*v1.ThreadItem) error {
	// Streaming text and tool output need no model metadata lookup.
	if s.modelPolicy == nil || !slices.ContainsFunc(items, func(item *v1.ThreadItem) bool {
		return item.GetKind() == v1.ThreadItemKind_THREAD_ITEM_KIND_USER || item.GetNote() != nil
	}) {
		return nil
	}
	// Promotion moves the visible items. Their original model approvals and selections stay
	// with the chat, so no assignment or permission is granted to the new lead.
	var source string
	var through uint64
	if err := q.QueryRow(ctx, `
SELECT coalesce(promotion_source_agent_id, ''), coalesce(promotion_source_last_item, 0)
FROM agents WHERE id = $1`, agent).Scan(&source, &through); err != nil {
		return err
	}
	for _, item := range items {
		author := agent
		if source != "" && item.GetNumber() <= through {
			author = source
		}
		if err := s.modelPolicy.FillThreadAuthority(ctx, q, author, item); err != nil {
			return err
		}
		if item == nil || item.GetNote() == nil {
			continue
		}
		note, err := s.modelPolicy.ThreadNote(ctx, q, author, item.Number)
		if err != nil {
			return err
		}
		if note != nil {
			item.Content = &v1.ThreadItem_Note{Note: note}
		}
	}
	return nil
}
