package agents

import (
	"context"
	"slices"
	"strconv"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const detailedThreadItemColumns = threadItemColumns + `,
    tool_kind, tool_preview, tool_output_bytes, tool_output_cut,
    coalesce(origin, 'owner'), coalesce(delivery, 'sent'), origin_agent_id, request_id`

// detailedThreadItemRow extends the common thread scan with tool and message details.
type detailedThreadItemRow struct {
	row           pgx.Row
	kind          webv1.ToolKind
	preview       string
	outputBytes   int32
	outputCut     bool
	origin        string
	delivery      string
	originAgentID *string
	// requestID names the request of a request's card.
	requestID *string
}

func (r *detailedThreadItemRow) Scan(dest ...any) error {
	return r.row.Scan(append(dest, &r.kind, &r.preview, &r.outputBytes, &r.outputCut,
		&r.origin, &r.delivery, &r.originAgentID, &r.requestID)...)
}

func scanDetailedThreadItem(row pgx.Row) (*webv1.ThreadItem, error) {
	details := detailedThreadItemRow{row: row}
	item, err := scanThreadItem(&details)
	if err != nil {
		return nil, err
	}
	if tool := item.GetTool(); tool != nil {
		tool.Kind = details.kind
		tool.Preview = details.preview
		tool.OutputBytes = uint64(details.outputBytes)
		tool.OutputCut = details.outputCut
	}
	if item.GetKind() == webv1.ThreadItemKind_THREAD_ITEM_KIND_USER {
		item.Origin = threadMessageOrigins[details.origin]
		item.Delivery = threadMessageDeliveries[details.delivery]
		item.OriginAgentId = details.originAgentID
	}
	// The card of a request has no content of its own. The Requests part's watch carries it.
	if details.requestID != nil {
		item.Kind = webv1.ThreadItemKind_THREAD_ITEM_KIND_REQUEST
		item.RequestId = details.requestID
	}
	return item, nil
}

var threadMessageOrigins = map[string]webv1.MessageOrigin{
	"owner":       webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER,
	"lgtm_studio": webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO,
	"agent":       webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT,
	"notice":      webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE,
}

var threadMessageDeliveries = map[string]webv1.MessageDelivery{
	"sent":          webv1.MessageDelivery_MESSAGE_DELIVERY_SENT,
	"steered":       webv1.MessageDelivery_MESSAGE_DELIVERY_STEERED,
	"began_turn":    webv1.MessageDelivery_MESSAGE_DELIVERY_BEGAN_TURN,
	"not_delivered": webv1.MessageDelivery_MESSAGE_DELIVERY_NOT_DELIVERED,
}

func readThreadItems(ctx context.Context, tx *store.ReadTx, agentID string, through int64, itemLimit, byteLimit int) ([]*webv1.ThreadItem, bool, error) {
	rows, err := tx.Query(ctx, `SELECT `+detailedThreadItemColumns+`
FROM thread_items WHERE agent_id = $1 AND number <= $2 ORDER BY number DESC LIMIT $3`, agentID, through, itemLimit+1)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	var items []*webv1.ThreadItem
	var hasOlder bool
	for rows.Next() {
		item, err := scanDetailedThreadItem(rows)
		if err != nil {
			return nil, false, err
		}
		tool := item.GetTool()
		size := len(item.GetText()) + len(tool.GetTitle()) + len(tool.GetPreview()) + len(item.GetNote().GetSubject())
		if len(items) == itemLimit || size > byteLimit {
			hasOlder = true
			break
		}
		byteLimit -= size
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	slices.Reverse(items)
	return items, hasOlder, nil
}

// insertUserItem opens the turn at the number and revision allocated by the caller.
func insertUserItem(ctx context.Context, tx *store.Tx, agentID string, number, revision int64, text string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text)
VALUES ($1, $2, $2, transaction_timestamp(), $3, 'user', $4)`, agentID, number, revision, text)
	if err != nil {
		return err
	}
	return tx.Record(store.ChangeRef{
		Topic:  "agent_thread",
		Scope:  agentID,
		Key:    strconv.FormatInt(number, 10) + "/" + strconv.FormatInt(revision, 10),
		Change: store.Saved,
	})
}
