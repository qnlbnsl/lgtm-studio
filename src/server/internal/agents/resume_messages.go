package agents

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A message leaves the queue of an agent only when the runner has confirmed the start or the turn that
// carries it. A start that opens with waiting messages binds their rows to its opening item. The receipt of
// that item settles them (settleOpenedWith), and a start that never ran leaves them for the next one.

// openingMessage is a message that a start has to deliver, in the order of its item.
type openingMessage struct {
	// Item is zero for the new message of this resume.
	Item int64
	Text string
	// Alone is a message that needs a prompt of its own, such as one with an attachment.
	Alone bool
	// Unread opened the last start, which never ran. It has no row in the queue yet.
	Unread bool
}

// failedOpening is the item that opened the last start of an agent, when that start never ran.
type failedOpening struct {
	Item          int64
	StartID, Text string
	// Resumed is false for the first start of the agent.
	Resumed bool
	// Owner is true when the owner wrote the item for this start. The goal of an agent is not such a message.
	Owner bool
}

// openingPlan decides how a start opens: with Studio's text or with the owner's last message, and with how
// many of the waiting messages before it.
type openingPlan struct {
	messages []openingMessage
	failed   failedOpening
	// origin is the sender of the new message, and studio the sender of Studio's text.
	origin, studio MessageOrigin
	// keepsGoal puts the goal of a fresh conversation before the owner's message too.
	keepsGoal bool
	// carried is how many messages travel in the opening. owned says that the last one opens the turn.
	carried int
	owned   bool
}

// readOpeningPlan takes the queue from the writer that ended and lists what the next start has to deliver. The
// agent's goal is not among the messages, because every fresh conversation gets it.
func readOpeningPlan(ctx context.Context, tx *store.Tx, agentID, startID string, crashed bool, req resumeRequest) (openingPlan, error) {
	p := openingPlan{origin: ownerMessage, studio: MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO}}
	if req.reviewLead != "" {
		p.origin = MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: req.reviewLead}
	}
	var err error
	if p.messages, err = releaseWaitingRows(ctx, tx, agentID, crashed); err != nil {
		return p, err
	}
	for i := range p.messages {
		// After a crash each message needs its own receipt from the new writer.
		p.messages[i].Alone = p.messages[i].Alone || req.crash
	}
	if p.failed, err = readFailedOpening(ctx, tx, agentID, startID); err != nil {
		return p, err
	}
	if p.failed.Owner {
		p.messages = append(p.messages, openingMessage{Item: p.failed.Item, Text: p.failed.Text, Unread: true})
	}
	if req.message != "" {
		p.messages = append(p.messages, openingMessage{Text: req.message})
	}
	return p, nil
}

// readFailedOpening returns the item that opened the last start of an agent, when that start never ran. A
// late start report or delivery rules it out, even after a start timeout. Never search backwards for
// another turn that might already have run.
func readFailedOpening(ctx context.Context, tx *store.Tx, agentID, startID string) (failedOpening, error) {
	f := failedOpening{StartID: startID}
	err := tx.QueryRow(ctx, `
SELECT t.number, t.text, a.owner_opening, EXISTS (SELECT FROM thread_items n WHERE n.agent_id = a.id
    AND n.number = t.number - 1 AND n.kind = 'note' AND n.note_kind = $3)
FROM agents a
JOIN thread_items t ON t.agent_id = a.id AND t.number = a.start_turn AND t.start_id = a.start_id
WHERE a.id = $1 AND a.start_id = $2 AND a.run_id IS NULL AND a.started_at IS NULL
    AND t.kind = 'user' AND t.delivery = 'sent' AND t.turn = t.number AND t.turn_opened_at IS NULL
    AND t.answered_request_id IS NULL AND t.post_id IS NULL AND t.terminal_turn_id IS NULL
    AND NOT EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id AND w.item = t.number)`,
		agentID, startID, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_RESUMED).Scan(&f.Item, &f.Text, &f.Owner, &f.Resumed)
	if errors.Is(err, pgx.ErrNoRows) {
		return failedOpening{}, nil
	}
	return f, err
}

// releaseWaitingRows takes every waiting message from the writer that ended, and returns the messages in the
// order of their items. A message that waits for its account's reset is not among them: it stays held, and
// the resume moves it to the new start (issue 134).
//
// A message whose Prompt or Steer was queued may have reached the agent, so it starts with the line that says
// it may be a repeat. A message that waited for Send now without being sent starts without it. An answer, a
// message with an attachment and a message of another agent need a prompt of their own.
//
// A restart that cut off a send does not use up a send of the message's budget. A crash of the program does,
// because the message can be its cause.
func releaseWaitingRows(ctx context.Context, tx *store.Tx, agentID string, crashed bool) ([]openingMessage, error) {
	if crashed {
		if err := settleExhaustedMessages(ctx, tx, agentID); err != nil {
			return nil, err
		}
	}
	rows, err := tx.Query(ctx, `
SELECT w.item, t.text, t.origin, t.answered_request_id, t.post_id, t.message_references, w.sends,
    w.dispatched AND w.opening IS NULL,
    w.dispatched OR w.sends > 0 OR NOT (w.usage_held OR $2 = ANY(t.message_references))
FROM agent_waiting_messages w
JOIN thread_items t ON t.agent_id = w.agent_id AND t.number = w.item
WHERE w.agent_id = $1 AND NOT (w.usage_held AND NOT w.dispatched) ORDER BY w.item`, agentID, sendNowReference)
	if err != nil {
		return nil, err
	}
	type waitingRow struct {
		Item                      int64
		Text, Origin              string
		AnsweredRequestID, PostID *string
		References                []string
		Sends                     int
		CutOff, Sent              bool
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waitingRow])
	if err != nil {
		return nil, err
	}
	messages := make([]openingMessage, 0, len(waiting))
	for _, w := range waiting {
		message := openingMessage{Item: w.Item, Text: w.Text,
			Alone: w.PostID != nil || w.Origin == "agent" || w.Origin == "notice" || w.AnsweredRequestID != nil ||
				slices.ContainsFunc(w.References, func(ref string) bool { return strings.HasPrefix(ref, attachmentReferencePrefix) })}
		sends := w.Sends
		if w.CutOff && !crashed {
			sends--
		}
		if w.Sent {
			sends = max(sends, 1)
			message.Text = markedRepeat(w.Text)
		}
		if _, err := tx.Exec(ctx, `
UPDATE agent_waiting_messages SET dispatched = false, opening = NULL, sends = $3 WHERE agent_id = $1 AND item = $2`,
			agentID, w.Item, sends); err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, nil
}

// markedRepeat puts the line of a possible repeat before a message that may have reached the agent. The line
// and the whole message are one input, which the server's own text may make larger than a message by the line
// (validDeliveredText). A message that already starts with the line keeps it once.
func markedRepeat(text string) string {
	if strings.HasPrefix(text, repeatLine+"\n") {
		return text
	}
	return repeatLine + "\n" + text
}

// compose returns the text that opens the start. It takes the most messages that fit, from the oldest one on,
// so that no message passes an earlier one. A message that does not fit stays whole in the queue and goes out
// on its own after the opening turn. finish adds what surrounds the text.
func (p *openingPlan) compose(goal string, finish func(string) (string, error)) (string, error) {
	most := slices.IndexFunc(p.messages, func(m openingMessage) bool { return m.Alone })
	if most < 0 {
		most = len(p.messages)
	}
	for p.carried = most; ; p.carried-- {
		last := len(p.messages) - 1
		p.owned = last >= 0 && p.carried > last && (p.messages[last].Item == 0 || p.messages[last].Unread)
		var parts []string
		if !p.owned || p.keepsGoal {
			parts = append(parts, goal)
		}
		for _, message := range p.messages[:p.carried] {
			parts = append(parts, message.Text)
		}
		text := strings.Join(parts, "\n\n")
		if validMessageText(text) {
			var err error
			if text, err = finish(text); err != nil {
				return "", err
			}
			if validMessageText(text) {
				return text, nil
			}
		}
		// A message of another agent has no place in the owner's queue.
		if p.carried == 0 || p.origin.Kind != webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER {
			return "", errMessageInvalid
		}
	}
}

// openingItem returns the item that opens the start: the item that opened the last start, when that start
// never ran and this one opens with the same message of the owner or the same text of Studio, or the next one.
func (p *openingPlan) openingItem(studio string, next int64) int64 {
	switch {
	case p.owned && p.messages[len(p.messages)-1].Unread:
		return p.messages[len(p.messages)-1].Item
	case !p.owned && !p.failed.Owner && p.failed.Item != 0 && p.failed.Text == studio:
		return p.failed.Item
	}
	return next
}

// store saves the opening item and binds the queue to the new start.
func (p *openingPlan) store(ctx context.Context, tx *store.Tx, agentID, startID, studio string, turn, revision int64) error {
	origin, text, waits := p.studio, studio, p.messages
	if p.owned {
		last := len(waits) - 1
		origin, text, waits = p.origin, waits[last].Text, waits[:last]
	}
	if _, err := tx.Exec(ctx, "UPDATE agents SET owner_opening = $2 WHERE id = $1", agentID,
		p.owned && origin.Kind == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER); err != nil {
		return err
	}
	if p.failed.Resumed && !p.failed.Owner && turn != p.failed.Item {
		// Nothing sends this text again.
		if err := settleOwnTurnMessage(ctx, tx, agentID, p.failed.StartID, p.failed.Item, "not_delivered", undeliveredReplaced); err != nil {
			return err
		}
	}
	if turn == p.failed.Item {
		if _, err := tx.Exec(ctx, "UPDATE thread_items SET start_id = $3, revision = $4 WHERE agent_id = $1 AND number = $2",
			agentID, turn, startID, revision); err != nil {
			return err
		}
		if err := recordThreadItemChange(ctx, tx, agentID, turn, revision); err != nil {
			return err
		}
	} else if err := insertMessageItem(ctx, tx, agentID, startID, turn, turn, revision, origin, text); err != nil {
		return err
	}
	for i, message := range waits {
		switch {
		case message.Item == 0:
			var err error
			if waits[i].Item, err = queueOwnerMessage(ctx, tx, agentID, startID, turn, message.Text); err != nil {
				return err
			}
		case message.Unread:
			if _, err := tx.Exec(ctx, "INSERT INTO agent_waiting_messages (agent_id, item, start_id) SELECT agent_id, number, start_id FROM thread_items WHERE agent_id = $1 AND number = $2",
				agentID, message.Item); err != nil {
				return err
			}
		}
	}
	// The messages move with their files, also those that wait for the account's reset. Issue 134,
	// review round 1.
	if err := rebindWaitingMessages(ctx, tx, agentID, startID); err != nil {
		return err
	}
	for _, message := range waits[:min(p.carried, len(waits))] {
		if _, err := tx.Exec(ctx, `
UPDATE agent_waiting_messages SET dispatched = true, opening = $3, sends = greatest(sends, 1) WHERE agent_id = $1 AND item = $2`,
			agentID, message.Item, turn); err != nil {
			return err
		}
	}
	return nil
}

// queueOwnerMessage stores a message of the owner in the turn that opens a start, and leaves it in the queue.
func queueOwnerMessage(ctx context.Context, tx *store.Tx, agentID, startID string, turn int64, text string) (int64, error) {
	var item, revision int64
	if err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_item_number, thread_revision`, agentID).Scan(&item, &revision); err != nil {
		return 0, err
	}
	if err := insertMessageItem(ctx, tx, agentID, startID, item, turn, revision, ownerMessage, text); err != nil {
		return 0, err
	}
	_, err := tx.Exec(ctx, "INSERT INTO agent_waiting_messages (agent_id, item, start_id) VALUES ($1, $2, $3)", agentID, item, startID)
	return item, err
}

// settleOpenedWith follows the delivery of an opening item to the messages that its start carried. They
// reached the agent with it, or they wait again and go out on their own.
func settleOpenedWith(ctx context.Context, tx *store.Tx, agentID, startID string, opening int64, delivered bool) error {
	if !delivered {
		_, err := tx.Exec(ctx, `
UPDATE agent_waiting_messages SET dispatched = false, opening = NULL WHERE agent_id = $1 AND start_id = $2 AND opening = $3`,
			agentID, startID, opening)
		return err
	}
	rows, err := tx.Query(ctx, `
SELECT item FROM agent_waiting_messages WHERE agent_id = $1 AND start_id = $2 AND opening = $3 ORDER BY item`, agentID, startID, opening)
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, item := range items {
		if _, _, err := settleWaitingMessage(ctx, tx, agentID, startID, item, "steered", false, 0); err != nil {
			return err
		}
	}
	return nil
}

// keepUnreadPrompt gives the owner's message of the active turn a row in the queue while its receipt is still
// missing. A Prompt to an idle agent has no row. The start of an ACP agent confirms its opening message, and an
// interactive program confirms it only with the receipt.
func keepUnreadPrompt(ctx context.Context, tx *store.Tx, agentID string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_messages (agent_id, item, start_id, dispatched, sends)
SELECT a.id, t.number, a.start_id, true, 1 FROM agents a
JOIN thread_items t ON t.agent_id = a.id AND t.number = a.active_turn AND t.start_id = a.start_id
WHERE a.id = $1 AND (t.number <> a.start_turn OR a.start_mode = $2) AND t.turn = t.number AND t.terminal_turn_id IS NULL
    AND t.kind = 'user' AND t.origin = 'owner' AND t.post_id IS NULL AND t.delivery = 'sent'
ON CONFLICT (agent_id, item) DO NOTHING`, agentID, modeInteractive)
	return err
}

// settleExhaustedMessages settles every waiting message of an agent that the server sent as often as
// messageSendLimit allows as not delivered, with the note that says so. A message that a program could not
// take three times is not sent into another one after a crash.
func settleExhaustedMessages(ctx context.Context, tx *store.Tx, agentID string) error {
	return withholdWaiting(ctx, tx, agentID, undeliveredSendLimit, "sends >= $2", messageSendLimit)
}

// withholdWaiting settles the waiting messages of an agent that the condition selects as not delivered, and
// adds a note for each.
func withholdWaiting(ctx context.Context, tx *store.Tx, agentID string, why webv1.MessageUndeliveredReason, condition string, args ...any) error {
	rows, err := tx.Query(ctx, "SELECT item, start_id FROM agent_waiting_messages w WHERE agent_id = $1 AND "+condition+" ORDER BY item",
		append([]any{agentID}, args...)...)
	if err != nil {
		return err
	}
	type waitingMessage struct {
		Item    int64
		StartID string
	}
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[waitingMessage])
	if err != nil {
		return err
	}
	for _, message := range waiting {
		turn, found, err := giveUpMessage(ctx, tx, agentID, message.StartID, message.Item, false, why)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if err := appendLeadNote(ctx, tx, agentID, turn,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED, link.UseFeedRefresh(ctx)); err != nil {
			return err
		}
	}
	return nil
}
