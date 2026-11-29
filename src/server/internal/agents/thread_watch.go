package agents

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/transport"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const (
	threadWindowItems = 500
	threadWindowBytes = 2097152
	threadItemColumns = `number, turn, began_at, revision, kind, text, tool_title, tool_status, note_kind, note_subject`
)

var (
	threadIDPattern        = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	errThreadID            = store.NewDomainError("The identifier, turn, or agent choice is invalid.")
	errThreadMissing       = store.NewDomainError("The agent was not found.")
	errThreadWatchStopping = store.NewDomainError("The server is stopping.")
)

// WatchThread streams a replacement window and the ordered changes of one thread.
func (s *Service) WatchThread(ctx context.Context, req *connect.Request[webv1.WatchThreadRequest], stream *connect.ServerStream[webv1.WatchThreadResponse]) error {
	defer transport.BoundLinkEnd(ctx, transport.SendTimeout)

	verifier, ok := api.SessionVerifier(ctx)
	if !ok {
		return threadWatchError(watch.ErrWatchUnauthorized, false)
	}
	if s.watchShutdown != nil {
		if s.watchShutdown.Err() != nil {
			return threadWatchError(errThreadWatchStopping, false)
		}
		var cancel context.CancelCauseFunc
		ctx, cancel = context.WithCancelCause(ctx)
		defer cancel(nil)
		stop := context.AfterFunc(s.watchShutdown, func() { cancel(errThreadWatchStopping) })
		defer stop()
	}
	if s.follower == nil {
		return threadWatchError(store.ErrFeedUnavailable, false)
	}

	agentID := req.Msg.GetAgentId()
	var revision uint64
	var hasOlder bool
	source := watch.Source[*webv1.ThreadItem]{
		Topic: threadTopic, Scope: agentID, RefreshKey: threadRefreshKey,
		Authorize: func(ctx context.Context, tx *store.ReadTx) error {
			err := s.sessions.CheckInRead(ctx, tx, verifier)
			if errors.Is(err, auth.ErrNoSession) {
				return watch.ErrWatchUnauthorized
			}
			return err
		},
		Snapshot: func(ctx context.Context, tx *store.ReadTx) ([]*webv1.ThreadItem, error) {
			if !threadIDPattern.MatchString(agentID) {
				return nil, errThreadID
			}
			err := tx.QueryRow(ctx, "SELECT thread_revision FROM agents WHERE id = $1", agentID).Scan(&revision)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, errThreadMissing
			}
			if err != nil {
				return nil, err
			}
			var items []*webv1.ThreadItem
			items, hasOlder, err = readThreadWindow(ctx, tx, agentID)
			return items, err
		},
		Load: func(ctx context.Context, tx *store.ReadTx, key string) (*webv1.ThreadItem, bool, error) {
			item, err := loadThreadSave(ctx, tx, agentID, key)
			return item, err == nil, err
		},
	}
	sentSnapshot := false
	err := watch.Serve(ctx, s.store, s.follower, source, func(ctx context.Context, message watch.Message[*webv1.ThreadItem]) error {
		if message.Snapshot != nil {
			response := threadSnapshotResponse(message.Position, message.Snapshot.Records, revision, hasOlder)
			err := transport.Send(ctx, func() error { return stream.Send(response) })
			sentSnapshot = err == nil
			return err
		}
		if message.Saved == nil {
			return store.ErrWatchLagged
		}
		response := &webv1.WatchThreadResponse{
			Position: &webv1.FeedPosition{Value: uint64(message.Position)},
			Change:   &webv1.WatchThreadResponse_Saved{Saved: *message.Saved},
		}
		return transport.Send(ctx, func() error { return stream.Send(response) })
	})
	return threadWatchError(err, sentSnapshot)
}

func threadSnapshotResponse(position int64, items []*webv1.ThreadItem, revision uint64, hasOlder bool) *webv1.WatchThreadResponse {
	return &webv1.WatchThreadResponse{
		Position: &webv1.FeedPosition{Value: uint64(position)},
		Change: &webv1.WatchThreadResponse_All{All: &webv1.ThreadItemList{
			Items: items, ThreadRevision: revision, HasOlderItems: hasOlder,
		}},
	}
}

func readThreadWindow(ctx context.Context, tx *store.ReadTx, agentID string) ([]*webv1.ThreadItem, bool, error) {
	rows, err := tx.Query(ctx, `SELECT `+threadItemColumns+`
FROM thread_items WHERE agent_id = $1 ORDER BY number DESC LIMIT $2`, agentID, threadWindowItems+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var items []*webv1.ThreadItem
	var bytes int
	var hasOlder bool
	for rows.Next() {
		item, err := scanThreadItem(rows)
		if err != nil {
			return nil, false, err
		}
		itemBytes := len(item.GetText()) + len(item.GetTool().GetTitle()) + len(item.GetNote().GetSubject())
		if len(items) == threadWindowItems || itemBytes > threadWindowBytes-bytes {
			hasOlder = true
			rows.Close()
			break
		}
		bytes += itemBytes
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	slices.Reverse(items)
	return items, hasOlder, nil
}

func loadThreadSave(ctx context.Context, tx *store.ReadTx, agentID, key string) (*webv1.ThreadItem, error) {
	numberText, revisionText, separated := strings.Cut(key, "/")
	number, numberErr := strconv.ParseInt(numberText, 10, 64)
	revision, revisionErr := strconv.ParseUint(revisionText, 10, 63)
	if !separated || numberErr != nil || number <= 0 || revisionErr != nil || revision == 0 {
		return nil, store.ErrWatchLagged
	}
	item, err := scanThreadItem(tx.QueryRow(ctx, `SELECT `+threadItemColumns+`
FROM thread_items WHERE agent_id = $1 AND number = $2`, agentID, number))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, store.ErrWatchLagged
	}
	if err != nil {
		return nil, err
	}
	item.ThreadRevision = revision
	return item, nil
}

func scanThreadItem(row pgx.Row) (*webv1.ThreadItem, error) {
	item := &webv1.ThreadItem{}
	var beganAt time.Time
	var kind string
	var text, title, subject *string
	var toolStatus, noteKind *int32
	err := row.Scan(&item.Number, &item.Turn, &beganAt, &item.ThreadRevision, &kind,
		&text, &title, &toolStatus, &noteKind, &subject)
	if err != nil {
		return nil, err
	}
	item.BeganAt = timestamppb.New(beganAt)
	switch kind {
	case "user", "agent":
		item.Kind = webv1.ThreadItemKind_THREAD_ITEM_KIND_AGENT
		if kind == "user" {
			item.Kind = webv1.ThreadItemKind_THREAD_ITEM_KIND_USER
		}
		item.Content = &webv1.ThreadItem_Text{Text: *text}
	case "tools":
		item.Kind = webv1.ThreadItemKind_THREAD_ITEM_KIND_TOOLS
		item.Content = &webv1.ThreadItem_Tool{Tool: &webv1.ThreadTool{
			Title: *title, Status: webv1.ToolStatus(*toolStatus),
		}}
	case "note":
		item.Kind = webv1.ThreadItemKind_THREAD_ITEM_KIND_NOTE
		item.Content = &webv1.ThreadItem_Note{Note: &webv1.ThreadNote{
			Kind: webv1.ThreadNoteKind(*noteKind), Subject: subject,
		}}
	}
	return item, nil
}

func threadWatchError(err error, sentSnapshot bool) error {
	var dbErr *store.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, errThreadID):
		return connect.NewError(connect.CodeInvalidArgument, errThreadID)
	case errors.Is(err, errThreadMissing):
		return connect.NewError(connect.CodeNotFound, errThreadMissing)
	case errors.Is(err, watch.ErrWatchUnauthorized):
		if !sentSnapshot {
			return connect.NewError(connect.CodeUnauthenticated, errors.New("Sign in to continue."))
		}
		return connect.NewError(connect.CodeUnauthenticated, watch.ErrWatchUnauthorized)
	case errors.Is(err, watch.ErrAuthorizationUnavailable):
		return connect.NewError(connect.CodeUnavailable, watch.ErrAuthorizationUnavailable)
	case errors.Is(err, store.ErrFeedUnavailable):
		return connect.NewError(connect.CodeUnavailable, store.ErrFeedUnavailable)
	case errors.Is(err, errThreadWatchStopping):
		return connect.NewError(connect.CodeUnavailable, errThreadWatchStopping)
	case errors.Is(err, store.ErrWatchLagged):
		return connect.NewError(connect.CodeAborted, store.ErrWatchLagged)
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, errors.New("The request was canceled."))
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, errors.New("The request timed out."))
	case errors.As(err, &dbErr) && dbErr.Retryable():
		return connect.NewError(connect.CodeAborted, errors.New("The database was busy, retry the request."))
	default:
		return connect.NewError(connect.CodeUnavailable, errors.New("The server cannot reach its database, try again."))
	}
}
