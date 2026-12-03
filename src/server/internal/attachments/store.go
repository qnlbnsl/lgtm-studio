package attachments

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding"
	"errors"
	"hash"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// querier reads inside a write or a read.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// lockAgent serializes the uploads and the messages of one agent, so that its limits hold.
func lockAgent(ctx context.Context, tx *store.Tx, agentID string) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-attachments:' || $1, 0))", agentID)
	return err
}

// newUpload holds the checked fields of CreateAttachment.
type newUpload struct {
	agentID, name, declared string
	size                    uint64
	resizedFrom             *uint64
}

// create stores an empty attachment of an agent. The agent's unsent attachments, with the new one,
// stay within the count and the total of a message.
func create(ctx context.Context, tx *store.Tx, upload newUpload) (string, error) {
	if err := lockAgent(ctx, tx, upload.agentID); err != nil {
		return "", err
	}
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM agents WHERE id = $1)", upload.agentID).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		return "", errNoAgent
	}
	var count, total int64
	err := tx.QueryRow(ctx, `
SELECT count(*), coalesce(sum(size), 0)::bigint FROM attachments WHERE agent_id = $1 AND sent_item IS NULL`,
		upload.agentID).Scan(&count, &total)
	if err != nil {
		return "", err
	}
	if count+1 > MessageCount || uint64(total)+upload.size > MessageBytes {
		return "", errTooMany
	}
	id, err := store.NewID()
	if err != nil {
		return "", err
	}
	state, err := marshalDigest(sha256.New())
	if err != nil {
		return "", err
	}
	var resized *int64
	if upload.resizedFrom != nil {
		value := int64(*upload.resizedFrom)
		resized = &value
	}
	_, err = tx.Exec(ctx, `
INSERT INTO attachments (id, agent_id, name, declared_media_type, size, resized_from_bytes, digest_state)
VALUES ($1, $2, $3, $4, $5, $6, $7)`, id, upload.agentID, upload.name, upload.declared, int64(upload.size), resized, state)
	return id, err
}

// upload is the stored row of an attachment.
type upload struct {
	id, agentID, name   string
	size, received      int64
	resizedFrom         *int64
	digestState, digest []byte
	mediaType, kind     *string
	sentStart           *string
}

const uploadColumns = `id, agent_id, name, size, received, resized_from_bytes, digest_state, sha256, media_type, kind, sent_start_id`

func scanUpload(row pgx.Row) (upload, error) {
	var u upload
	err := row.Scan(&u.id, &u.agentID, &u.name, &u.size, &u.received, &u.resizedFrom, &u.digestState, &u.digest,
		&u.mediaType, &u.kind, &u.sentStart)
	return u, err
}

func (u upload) complete() bool { return u.digest != nil && u.mediaType != nil && u.kind != nil }

// record is the attachment as the website sees it.
func (u upload) record() *webv1.Attachment {
	attachment := &webv1.Attachment{Id: u.id, Name: u.name, Size: uint64(u.size)}
	if u.mediaType != nil {
		attachment.MediaType = *u.mediaType
	}
	if u.kind != nil {
		attachment.Kind = kindOf(*u.kind)
	}
	if u.resizedFrom != nil {
		value := uint64(*u.resizedFrom)
		attachment.ResizedFromBytes = &value
	}
	return attachment
}

// linkRecord is the attachment as a Prompt or Steer carries it to the machine.
func (u upload) linkRecord() *linkv1.MessageAttachment {
	attachment := &linkv1.MessageAttachment{
		AttachmentId: u.id, Name: u.name, Size: uint64(u.size), Sha256: bytes.Clone(u.digest),
		Kind: linkv1.AttachmentKind_ATTACHMENT_KIND_FILE,
	}
	if u.mediaType != nil {
		attachment.MediaType = *u.mediaType
	}
	if u.kind != nil && *u.kind == "image" {
		attachment.Kind = linkv1.AttachmentKind_ATTACHMENT_KIND_IMAGE
	}
	return attachment
}

func kindOf(stored string) webv1.AttachmentKind {
	if stored == "image" {
		return webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE
	}
	return webv1.AttachmentKind_ATTACHMENT_KIND_FILE
}

func kindText(kind webv1.AttachmentKind) string {
	if kind == webv1.AttachmentKind_ATTACHMENT_KIND_IMAGE {
		return "image"
	}
	return "file"
}

// putPart stores one part at the offset of the bytes received so far. A part that repeats stored
// bytes at their offset gets the same reply. Any other offset, other bytes at a stored offset, or a
// part that would pass the declared size is refused. The last part sets the digest, the sniffed
// type and the kind.
func putPart(ctx context.Context, tx *store.Tx, id string, offset uint64, data []byte) (uint64, *webv1.Attachment, error) {
	u, err := scanUpload(tx.QueryRow(ctx, "SELECT "+uploadColumns+" FROM attachments WHERE id = $1 FOR UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil, errNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	reply := func(u upload) (uint64, *webv1.Attachment, error) {
		if u.complete() {
			return uint64(u.received), u.record(), nil
		}
		return uint64(u.received), nil, nil
	}
	if offset < uint64(u.received) {
		var stored []byte
		err := tx.QueryRow(ctx, "SELECT data FROM attachment_parts WHERE attachment_id = $1 AND at_byte = $2",
			id, int64(offset)).Scan(&stored)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !bytes.Equal(stored, data)) {
			return 0, nil, errMismatch
		}
		if err != nil {
			return 0, nil, err
		}
		return reply(u)
	}
	if offset != uint64(u.received) || offset+uint64(len(data)) > uint64(u.size) {
		return 0, nil, errMismatch
	}
	digest, err := unmarshalDigest(u.digestState)
	if err != nil {
		return 0, nil, err
	}
	digest.Write(data)
	if u.digestState, err = marshalDigest(digest); err != nil {
		return 0, nil, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO attachment_parts (attachment_id, at_byte, data) VALUES ($1, $2, $3)",
		id, int64(offset), data); err != nil {
		return 0, nil, err
	}
	u.received += int64(len(data))
	if u.received < u.size {
		_, err := tx.Exec(ctx, "UPDATE attachments SET received = $2, digest_state = $3 WHERE id = $1",
			id, u.received, u.digestState)
		return uint64(u.received), nil, err
	}
	head, err := readHead(ctx, tx, id)
	if err != nil {
		return 0, nil, err
	}
	mediaType, kind := Sniff(head)
	kindName := kindText(kind)
	u.digest, u.mediaType, u.kind = digest.Sum(nil), &mediaType, &kindName
	_, err = tx.Exec(ctx, `
UPDATE attachments SET received = $2, digest_state = $3, sha256 = $4, media_type = $5, kind = $6 WHERE id = $1`,
		id, u.received, u.digestState, u.digest, mediaType, kindName)
	if err != nil {
		return 0, nil, err
	}
	return reply(u)
}

// readHead returns the first bytes of a stored upload that decide its type.
func readHead(ctx context.Context, q querier, id string) ([]byte, error) {
	rows, err := q.Query(ctx, `
SELECT substring(data FROM 1 FOR $2) FROM attachment_parts WHERE attachment_id = $1 AND at_byte < $2 ORDER BY at_byte`,
		id, sniffBytes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var head []byte
	for rows.Next() {
		var piece []byte
		if err := rows.Scan(&piece); err != nil {
			return nil, err
		}
		head = append(head, piece...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return head[:min(len(head), sniffBytes)], nil
}

// readRange returns at most one part of a finished upload from the offset. An offset at the size
// returns no bytes, and an offset past it is out of range.
func readRange(ctx context.Context, q querier, u upload, offset uint64) ([]byte, error) {
	if offset > uint64(u.size) {
		return nil, errOutOfRange
	}
	end := min(offset+PartSize, uint64(u.size))
	if offset == end {
		return []byte{}, nil
	}
	rows, err := q.Query(ctx, `
SELECT at_byte, data FROM attachment_parts
WHERE attachment_id = $1 AND at_byte < $3 AND at_byte + octet_length(data) > $2
ORDER BY at_byte`, u.id, int64(offset), int64(end))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]byte, 0, end-offset)
	for rows.Next() {
		var at int64
		var data []byte
		if err := rows.Scan(&at, &data); err != nil {
			return nil, err
		}
		from := max(int64(offset), at) - at
		to := min(int64(end), at+int64(len(data))) - at
		if uint64(at+from) != offset+uint64(len(out)) {
			return nil, errors.New("The stored parts of an attachment have a gap.")
		}
		out = append(out, data[from:to]...)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if uint64(len(out)) != end-offset {
		return nil, errors.New("The stored parts of an attachment are shorter than its size.")
	}
	return out, nil
}

// Message holds the records of the attachments that one message names, in the message's order.
type Message struct {
	// IDs are the attachments in the message's order.
	IDs []string
	// Link are the records that Prompt and Steer carry to the machine.
	Link []*linkv1.MessageAttachment
	// Thread are the records that the message's thread item carries.
	Thread []*webv1.Attachment
}

// Ready checks, in the caller's write, the attachments that a message of the agent names, and
// returns their records in the message's order. Each must be a finished upload of the agent that
// no message named yet, and one message names it once. The rows stay locked until the write ends,
// so MarkSent in the same write sees them unchanged.
func Ready(ctx context.Context, tx *store.Tx, agentID string, ids []string) (Message, error) {
	var message Message
	if len(ids) == 0 {
		return message, nil
	}
	if len(ids) > MessageCount {
		return message, errTooMany
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if seen[id] || !attachmentID.MatchString(id) {
			return message, ErrNotReady
		}
		seen[id] = true
	}
	if err := lockAgent(ctx, tx, agentID); err != nil {
		return message, err
	}
	rows, err := tx.Query(ctx, "SELECT "+uploadColumns+" FROM attachments WHERE id = ANY($1) ORDER BY id FOR UPDATE", ids)
	if err != nil {
		return message, err
	}
	found := make(map[string]upload, len(ids))
	for rows.Next() {
		u, err := scanUpload(rows)
		if err != nil {
			rows.Close()
			return message, err
		}
		found[u.id] = u
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return message, err
	}
	var total uint64
	for _, id := range ids {
		u, ok := found[id]
		if !ok || u.agentID != agentID || !u.complete() || u.sentStart != nil {
			return Message{}, ErrNotReady
		}
		total += uint64(u.size)
		message.IDs = append(message.IDs, id)
		message.Link = append(message.Link, u.linkRecord())
		message.Thread = append(message.Thread, u.record())
	}
	if total > MessageBytes {
		return Message{}, errTooMany
	}
	return message, nil
}

// MarkSent records, in the write of Ready, that the message at the item, sent to the start, names
// the attachments. The machine may then read them for that start.
func MarkSent(ctx context.Context, tx *store.Tx, agentID, startID string, item uint64, ids []string) error {
	for i, id := range ids {
		tag, err := tx.Exec(ctx, `
UPDATE attachments SET sent_start_id = $3, sent_item = $4, sent_position = $5
WHERE id = $1 AND agent_id = $2 AND sent_item IS NULL AND sha256 IS NOT NULL`,
			id, agentID, startID, int64(item), int16(i+1))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return ErrNotReady
		}
	}
	return nil
}

func marshalDigest(digest hash.Hash) ([]byte, error) {
	return digest.(encoding.BinaryMarshaler).MarshalBinary()
}

func unmarshalDigest(state []byte) (hash.Hash, error) {
	digest := sha256.New()
	if err := digest.(encoding.BinaryUnmarshaler).UnmarshalBinary(state); err != nil {
		return nil, err
	}
	return digest, nil
}
