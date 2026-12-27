package agents

import (
	"context"
	"encoding/base64"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const detailedThreadItemColumns = threadItemColumns + `,
    tool_kind, tool_preview, tool_output_bytes, tool_output_cut,
    coalesce(origin, 'owner'), coalesce(delivery, 'sent'), origin_agent_id, request_id, answered_request_id,
    message_references, post_id, steps_phase, steps, turn_opened_at, undelivered_reason`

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
	requestID         *string
	answeredRequestID *string
	// references are the pointers that a message names, as markMessageItem stores them.
	references []string
	// postID names the post that a delivered message carries.
	postID *string
	// stepsPhase and steps hold the steps of a phase that an opening item carries (issue 1967).
	stepsPhase, steps *string
	turnOpenedAt      *time.Time
	undelivered       webv1.MessageUndeliveredReason
}

func (r *detailedThreadItemRow) Scan(dest ...any) error {
	return r.row.Scan(append(dest, &r.kind, &r.preview, &r.outputBytes, &r.outputCut,
		&r.origin, &r.delivery, &r.originAgentID, &r.requestID, &r.answeredRequestID, &r.references, &r.postID,
		&r.stepsPhase, &r.steps, &r.turnOpenedAt, &r.undelivered)...)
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
		item.UndeliveredReason = details.undelivered
		item.OriginAgentId = details.originAgentID
		item.AnsweredRequestId = details.answeredRequestID
		if details.turnOpenedAt != nil {
			item.TurnOpenedAt = timestamppb.New(*details.turnOpenedAt)
		}
		item.References = threadMessageReferences(details.references)
		item.Attachments = threadMessageAttachments(details.references)
		item.PostId = details.postID
		if details.stepsPhase != nil && details.steps != nil {
			item.PhaseSteps = &webv1.PhaseSteps{PhaseName: *details.stepsPhase, Text: *details.steps}
		}
	}
	// The card of a request has no content of its own. The Requests part's watch carries it.
	if details.requestID != nil {
		item.Kind = webv1.ThreadItemKind_THREAD_ITEM_KIND_REQUEST
		item.RequestId = details.requestID
	}
	return item, nil
}

// The kinds of a stored message reference.
const (
	taskReferencePrefix      = "task:"
	statementReferencePrefix = "statement:"
	fileReferencePrefix      = "file:"
	// attachmentReferencePrefix marks the record of a file that the owner attached to the message,
	// kept beside the references in the message's order. A sent attachment's record never
	// changes, so the thread reads it without the Attachments part. Stage 2, part 8.
	attachmentReferencePrefix = "attachment:"
)

// attachmentReferences encodes the records of a message's attachments for its stored item.
func attachmentReferences(records []*webv1.Attachment) []string {
	encoded := make([]string, 0, len(records))
	for _, record := range records {
		data, err := proto.Marshal(record)
		if err != nil {
			continue
		}
		encoded = append(encoded, attachmentReferencePrefix+base64.RawURLEncoding.EncodeToString(data))
	}
	return encoded
}

// threadMessageAttachments reads the records of a message's attachments in their order. A record
// that cannot be read is left out.
func threadMessageAttachments(stored []string) []*webv1.Attachment {
	var records []*webv1.Attachment
	for _, ref := range stored {
		encoded, found := strings.CutPrefix(ref, attachmentReferencePrefix)
		if !found {
			continue
		}
		data, err := base64.RawURLEncoding.DecodeString(encoded)
		record := new(webv1.Attachment)
		if err != nil || proto.Unmarshal(data, record) != nil {
			continue
		}
		records = append(records, record)
	}
	return records
}

// threadMessageReferences reads the stored references of a message in their order. A stored
// reference of no known kind is left out.
func threadMessageReferences(stored []string) []*webv1.MessageReference {
	var references []*webv1.MessageReference
	for _, ref := range stored {
		if id, found := strings.CutPrefix(ref, taskReferencePrefix); found {
			references = append(references, &webv1.MessageReference{Target: &webv1.MessageReference_TaskId{TaskId: id}})
			continue
		}
		if encoded, found := strings.CutPrefix(ref, fileReferencePrefix); found {
			data, err := base64.RawURLEncoding.DecodeString(encoded)
			file := new(webv1.MessageFileReference)
			if err == nil && proto.Unmarshal(data, file) == nil && file.GetCheckoutAgentId() != "" && file.GetPath() != "" {
				references = append(references, &webv1.MessageReference{Target: &webv1.MessageReference_File{File: file}})
			}
			continue
		}
		number, err := strconv.ParseUint(strings.TrimPrefix(ref, statementReferencePrefix), 10, 32)
		if strings.HasPrefix(ref, statementReferencePrefix) && err == nil && number > 0 && number <= math.MaxInt32 {
			references = append(references, &webv1.MessageReference{
				Target: &webv1.MessageReference_StatementNumber{StatementNumber: uint32(number)},
			})
		}
	}
	return references
}

// markMessageItem keeps on a message's stored item the references that the message names and the
// post that it delivers, in the write that stored the item. The item's change was recorded when it
// was stored, and every reader rereads the item after the write, so no change is recorded here.
func markMessageItem(ctx context.Context, tx *store.Tx, agentID string, item uint64, references []string, postID string) error {
	if len(references) == 0 && postID == "" {
		return nil
	}
	if references == nil {
		references = []string{}
	}
	_, err := tx.Exec(ctx, `
UPDATE thread_items SET message_references = $3, post_id = NULLIF($4, '')
WHERE agent_id = $1 AND number = $2 AND kind = 'user'`, agentID, int64(item), references, postID)
	return err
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
		size := len(item.GetText()) + len(item.GetPhaseSteps().GetText()) + len(tool.GetTitle()) + len(tool.GetPreview()) +
			len(item.GetNote().GetSubject())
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

// insertUserItem opens the turn at the number and revision allocated by the caller. The steps of
// a phase that the agent heard after the text are kept apart, when there are any (issue 1967).
func insertUserItem(ctx context.Context, tx *store.Tx, agentID string, number, revision int64, text string, steps *webv1.PhaseSteps) error {
	stepsPhase, stepsText := itemSteps(steps)
	_, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, steps_phase, steps)
VALUES ($1, $2, $2, transaction_timestamp(), $3, 'user', $4, $5, $6)`, agentID, number, revision, text, stepsPhase, stepsText)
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

// itemSteps returns the columns of the steps that an opening item keeps, or none.
func itemSteps(steps *webv1.PhaseSteps) (phase, text *string) {
	if steps == nil {
		return nil, nil
	}
	return &steps.PhaseName, &steps.Text
}

// saveItemSteps keeps the steps of a phase beside a stored opening item, in the write that stored
// it (issue 1967).
func saveItemSteps(ctx context.Context, tx *store.Tx, agentID string, number int64, steps *webv1.PhaseSteps) error {
	if steps == nil {
		return nil
	}
	tag, err := tx.Exec(ctx, `
UPDATE thread_items SET steps_phase = $3, steps = $4 WHERE agent_id = $1 AND number = $2 AND kind = 'user'`,
		agentID, number, steps.GetPhaseName(), steps.GetText())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errActionInternal
	}
	return nil
}
