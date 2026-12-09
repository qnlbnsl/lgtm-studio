package agents

import (
	"context"
	"errors"
	"math"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const (
	threadPageItems = 200
	threadPageBytes = 1048576
)

var errThreadToolMissing = store.NewDomainError("The tool call was not found.")

// ListThreadItems returns the nearest older items in ascending order.
func (s *Service) ListThreadItems(ctx context.Context, req *connect.Request[webv1.ListThreadItemsRequest]) (*connect.Response[webv1.ListThreadItemsResponse], error) {
	agentID := req.Msg.GetAgentId()
	var page *webv1.ListThreadItemsResponse
	if err := s.readThread(ctx, agentID, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		page, err = readThreadPage(ctx, tx, agentID, req.Msg.GetBefore())
		if err == nil {
			err = s.fillModelNotes(ctx, tx, agentID, page.Items)
		}
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(page), nil
}

// GetToolOutput returns the output accepted so far for the selected tool call.
func (s *Service) GetToolOutput(ctx context.Context, req *connect.Request[webv1.GetToolOutputRequest]) (*connect.Response[webv1.GetToolOutputResponse], error) {
	agentID := req.Msg.GetAgentId()
	var output *webv1.GetToolOutputResponse
	if err := s.readThread(ctx, agentID, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		output, err = readToolOutput(ctx, tx, agentID, req.Msg.GetItem())
		return err
	}); err != nil {
		return nil, err
	}
	return connect.NewResponse(output), nil
}

func (s *Service) readThread(ctx context.Context, agentID string, read func(context.Context, *store.ReadTx) error) error {
	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return threadWatchError(watch.ErrWatchUnauthorized, false)
	}
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		if err := s.sessions.CheckInRead(ctx, tx, verifier); err != nil {
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		}
		if !threadIDPattern.MatchString(agentID) {
			return errThreadID
		}
		var revision uint64
		if err := tx.QueryRow(ctx, visibleThread, agentID).Scan(&revision); errors.Is(err, pgx.ErrNoRows) {
			return errThreadMissing
		} else if err != nil {
			return err
		}
		return read(ctx, tx)
	})
	if errors.Is(err, errThreadToolMissing) {
		return connect.NewError(connect.CodeNotFound, errThreadToolMissing)
	}
	return threadWatchError(err, false)
}

func readThreadPage(ctx context.Context, tx *store.ReadTx, agentID string, before uint64) (*webv1.ListThreadItemsResponse, error) {
	page := &webv1.ListThreadItemsResponse{}
	if before <= 1 {
		return page, nil
	}
	var err error
	page.Items, page.HasOlderItems, err = readThreadItems(ctx, tx, agentID, int64(min(before-1, math.MaxInt64)), threadPageItems, threadPageBytes)
	if err != nil {
		return nil, err
	}
	return page, nil
}

func readToolOutput(ctx context.Context, tx *store.ReadTx, agentID string, item uint64) (*webv1.GetToolOutputResponse, error) {
	if item == 0 || item > math.MaxInt64 {
		return nil, errThreadToolMissing
	}
	reply := &webv1.GetToolOutputResponse{}
	err := tx.QueryRow(ctx, `
SELECT coalesce(o.output, ''), i.tool_output_cut
FROM thread_items AS i
LEFT JOIN thread_tool_outputs AS o ON o.agent_id = i.agent_id AND o.item_number = i.number
WHERE i.agent_id = $1 AND i.number = $2 AND i.kind = 'tools'`, agentID, int64(item)).Scan(&reply.Text, &reply.Cut)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errThreadToolMissing
	}
	if err != nil {
		return nil, err
	}
	return reply, nil
}
