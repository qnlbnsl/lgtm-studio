package agents

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	// maxWaitingMessages is how many messages of one start may wait for MessageDelivered.
	maxWaitingMessages = 8
	// messageTextLimit is the largest message in bytes.
	messageTextLimit = 32_768
)

var (
	errActionMessagesWaiting = store.NewDomainError("Earlier messages have not reached the agent yet.")
	errMessageInvalid        = store.NewDomainError("The goal or message is invalid.")
)

// MessageOrigin names who sent a message that DeliverMessage stores.
type MessageOrigin struct {
	// Kind is the owner, LGTM Studio, another agent or a notice.
	Kind webv1.MessageOrigin
	// AgentID is the agent that wrote the message for MESSAGE_ORIGIN_AGENT, or the worker that a
	// notice is about for MESSAGE_ORIGIN_NOTICE. It is empty for every other origin.
	AgentID           string
	Binding           *webv1.ModelContinuationBinding
	answeredRequestID string
	// closingRequestID is the request for a closing report that Studio's message asks.
	closingRequestID string
}

// DeliveredMessage names the stored user item of a message and the turn it belongs to.
type DeliveredMessage struct {
	// Turn is the active turn that the message joined, or the message's own item when it began a turn.
	Turn uint64
	// Item is the number of the stored user item.
	Item       uint64
	Validation *webv1.ModelContinuationValidation
	waiting    bool
	// startID is the start that the message waits for, when the message woke the agent.
	startID string
}

// DeliverMessage stores a message to an agent and the command that sends it.
// The caller's write holds the machine's lock and has checked that the machine is connected.
// An idle agent receives the message as Prompt, which begins a turn at the message's item.
// A working agent receives it as Steer, and the message belongs to its active turn until the
// machine reports how it reached the agent.
//
// While the agent's queue of an account's reset is not empty, or its account is out of usage, the
// message joins that queue in the order of its arrival instead (issue 134).
func (s *Service) DeliverMessage(ctx context.Context, tx *store.Tx, machineID, agentID string, origin MessageOrigin, text string) (DeliveredMessage, error) {
	if origin.Kind == webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT || origin.Kind == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE {
		return DeliveredMessage{}, errMessageInvalid
	}
	return s.deliverStored(ctx, tx, machineID, agentID, origin, text, true)
}

// deliverProbe delivers a message of the stall watch, which asks the agent something now. It never
// joins the queue of an account's reset: it waits with errUsageHeld, and the watch tries again.
func (s *Service) deliverProbe(ctx context.Context, tx *store.Tx, machineID, agentID string, origin MessageOrigin, text string) (DeliveredMessage, error) {
	return s.deliverStored(ctx, tx, machineID, agentID, origin, text, false)
}

func (s *Service) deliverStored(ctx context.Context, tx *store.Tx, machineID, agentID string, origin MessageOrigin, text string, queue bool) (DeliveredMessage, error) {
	if !validDeliveredText(text) || !validMessageOrigin(origin) {
		return DeliveredMessage{}, errMessageInvalid
	}
	lead := actionLead{agentID: agentID}
	var role string
	err := tx.QueryRow(ctx, "SELECT start_id, state, active_turn, role FROM agents WHERE id = $1 AND machine_id = $2",
		agentID, machineID).Scan(&lead.startID, &lead.state, &lead.activeTurn, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeliveredMessage{}, errActionNoAgent
	}
	if err != nil {
		return DeliveredMessage{}, err
	}
	if err := checkChatChange(ctx, tx, agentID, role); err != nil {
		return DeliveredMessage{}, err
	}
	return s.deliverMessageWith(ctx, tx, machineID, lead, origin, text, nil, false, queue)
}

// validDeliveredText accepts a message of the size limit, which may begin with the server's line of
// a possible repeat on top (issue 194): the line and its message reach the agent as one input.
func validDeliveredText(text string) bool {
	for _, line := range []string{repeatLine, sentRepeatLine} {
		if body, marked := strings.CutPrefix(text, line+"\n"); marked {
			return validMessageText(body)
		}
	}
	return validMessageText(text)
}

// deliverMessageWith delivers a message with its attachments and the owner's choice to send now.
// A message that may queue joins the queue of an account's reset when usageQueue says so; one that
// may not waits with errUsageHeld.
func (s *Service) deliverMessageWith(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, origin MessageOrigin, text string, files []*linkv1.MessageAttachment, sendNow, queue bool) (DeliveredMessage, error) {
	var validation *webv1.ModelContinuationValidation
	governed := s.modelPolicy != nil && (origin.Kind != webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER || origin.Binding != nil)
	if governed && origin.Binding == nil && origin.Kind != webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT {
		selection, err := s.modelPolicy.Selection(ctx, tx, lead.agentID, "")
		if err != nil {
			return DeliveredMessage{}, err
		}
		governed = selection != nil
	}
	if governed {
		var err error
		if origin.Binding == nil && origin.Kind != webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT {
			origin.Binding, err = s.modelPolicy.Binding(ctx, tx, lead.agentID)
			if err != nil {
				return DeliveredMessage{}, err
			}
		}
		if origin.Binding == nil || origin.Binding.RecipientAgentId != lead.agentID {
			return DeliveredMessage{}, modelpolicy.ErrAssignment
		}
		validation, err = s.modelPolicy.ValidateContinuation(ctx, tx, origin.Binding)
		if err != nil {
			return DeliveredMessage{}, err
		}
	}
	delivered, err := s.deliverValidatedMessage(ctx, tx, machineID, lead, origin, text, files, sendNow, queue)
	if err != nil {
		return delivered, err
	}
	if validation != nil {
		if err = s.modelPolicy.StoreMessageBinding(ctx, tx, lead.agentID, delivered.Item, origin.Binding, validation); err != nil {
			return DeliveredMessage{}, err
		}
		delivered.Validation = validation
	}
	return delivered, nil
}

func (s *Service) deliverValidatedMessage(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, origin MessageOrigin, text string, files []*linkv1.MessageAttachment, sendNow, queue bool) (DeliveredMessage, error) {
	// An owner message waits through both the stop and the offline part
	// of a resume. Reuse the durable queue for the next available turn.
	if lead.startID != nil && queue && origin.Kind == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER {
		waits, err := matchesPause(ctx, tx, lead.agentID, pauseContinuation("a"))
		if err != nil {
			return DeliveredMessage{}, err
		}
		if waits {
			return queueUsageMessage(ctx, tx, lead, origin, text)
		}
	}
	if lead.final() {
		return DeliveredMessage{}, errActionEnded
	}
	if lead.startID != nil {
		intent, err := readStopIntent(ctx, tx, machineID, lead.agentID, *lead.startID)
		if err != nil {
			return DeliveredMessage{}, err
		}
		if intent != nil && !intent.unknownStart && intent.ownerRequestedBy != nil {
			return DeliveredMessage{}, errActionStopping
		}
	}
	// A message reaches an interactive agent as it reaches an ACP agent (rule 10). During a change
	// of run mode the earlier writer closes, and the message waits for the change's end.
	changing, err := modeChangeRuns(ctx, tx, lead.agentID)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if changing {
		return DeliveredMessage{}, errModeChanging
	}
	if step, err := idleReleaseOf(ctx, tx, lead.agentID); err != nil {
		return DeliveredMessage{}, err
	} else if step != "" {
		return s.deliverToReleased(ctx, tx, machineID, lead, origin, text, queue)
	}
	if lead.state == "starting" {
		return DeliveredMessage{}, errActionStarting
	}
	if lead.startID == nil {
		return DeliveredMessage{}, errActionInternal
	}
	// An account's reset holds the queue, including a message sent with Send now.
	if behind, err := s.usageQueue(ctx, tx, lead); err != nil {
		return DeliveredMessage{}, err
	} else if behind {
		if !queue {
			return DeliveredMessage{}, errUsageHeld
		}
		return queueUsageMessage(ctx, tx, lead, origin, text)
	}
	if lead.activeTurn == nil {
		return s.promptIdleAgent(ctx, tx, machineID, lead, origin, text, files)
	}
	return s.deliverWorkingMessage(ctx, tx, machineID, lead, origin, text, files, sendNow)
}

// messageCommandTTL is the lifetime of a Prompt or Steer. One that names attachments lives five
// times the lifetime of a turn's command, 10 minutes instead of 2 in production, so that a fetch of
// 200 mebibytes fits a slow link. Stage 2, part 8.
func (s *Service) messageCommandTTL(files []*linkv1.MessageAttachment) time.Duration {
	if len(files) > 0 {
		return 5 * s.limits.Turn
	}
	return s.limits.Turn
}

// promptIdleAgent opens the next turn at the message's item and queues Prompt.
func (s *Service) promptIdleAgent(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, origin MessageOrigin, text string, files []*linkv1.MessageAttachment) (DeliveredMessage, error) {
	var turn, revision int64
	err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, last_turn = last_item_number + 1,
    active_turn = last_item_number + 1, state = 'working', thread_revision = thread_revision + 1,
    chat_idle_since = NULL, state_thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_turn, thread_revision`, lead.agentID).Scan(&turn, &revision)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if err := insertMessageItem(ctx, tx, lead.agentID, *lead.startID, turn, turn, revision, origin, text); err != nil {
		return DeliveredMessage{}, err
	}
	if _, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
			AgentId: lead.agentID, StartId: *lead.startID, Turn: uint64(turn), Text: text, Attachments: files,
			ClosingRequestId: origin.closingRequestID,
		}},
	}, s.messageCommandTTL(files)); err != nil {
		return DeliveredMessage{}, err
	}
	if err := s.openedTurn(ctx, tx, lead.agentID, *lead.startID, turn); err != nil {
		return DeliveredMessage{}, err
	}
	return DeliveredMessage{Turn: uint64(turn), Item: uint64(turn)}, recordLeadReference(tx, false, "agents", "", lead.agentID)
}

// deliverWorkingMessage stores the waiting message and queues its Steer or the cancellation
// of the active turn. The agent stays working.
func (s *Service) deliverWorkingMessage(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, origin MessageOrigin, text string, files []*linkv1.MessageAttachment, sendNow bool) (DeliveredMessage, error) {
	var waiting int
	err := tx.QueryRow(ctx, "SELECT count(*) FROM agent_waiting_messages WHERE agent_id = $1 AND start_id = $2",
		lead.agentID, *lead.startID).Scan(&waiting)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if waiting >= maxWaitingMessages {
		return DeliveredMessage{}, errActionMessagesWaiting
	}
	turn := *lead.activeTurn
	var item, revision int64
	err = tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_item_number, thread_revision`, lead.agentID).Scan(&item, &revision)
	if err != nil {
		return DeliveredMessage{}, err
	}
	if err := insertMessageItem(ctx, tx, lead.agentID, *lead.startID, item, turn, revision, origin, text); err != nil {
		return DeliveredMessage{}, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO agent_waiting_messages (agent_id, item, start_id) VALUES ($1, $2, $3)",
		lead.agentID, item, *lead.startID); err != nil {
		return DeliveredMessage{}, err
	}
	delivered := DeliveredMessage{Turn: uint64(turn), Item: uint64(item), waiting: true}
	if sendNow {
		return delivered, s.cancelReply(ctx, tx, machineID, lead, delivered.Turn)
	}
	if _, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_Steer{Steer: &linkv1.Steer{
			AgentId: lead.agentID, StartId: *lead.startID, Turn: uint64(turn), Item: uint64(item), Text: text,
			Attachments: files, SteerOnly: true,
		}},
	}, s.messageCommandTTL(files)); err != nil {
		return DeliveredMessage{}, err
	}
	return delivered, nil
}

// insertMessageItem stores a user item at the number, turn and revision allocated by the caller.
func insertMessageItem(ctx context.Context, tx *store.Tx, agentID, startID string, number, turn, revision int64, origin MessageOrigin, text string) error {
	_, err := tx.Exec(ctx, `
INSERT INTO thread_items (agent_id, number, turn, began_at, revision, kind, text, origin, origin_agent_id, delivery, start_id, answered_request_id)
VALUES ($1, $2, $3, transaction_timestamp(), $4, 'user', $5, $6, NULLIF($7, ''), 'sent', $8, NULLIF($9, ''))`,
		agentID, number, turn, revision, text, messageOriginText(origin.Kind), origin.AgentID, startID, origin.answeredRequestID)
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

// ApplyMessageDelivered settles one waiting message of the bound producer.
func (s *Service) ApplyMessageDelivered(ctx context.Context, tx *store.Tx, machineID string, report *linkv1.MessageDelivered) error {
	if !validLeadReportIDs(report.GetAgentId(), report.GetStartId(), report.GetRunId()) ||
		report.GetItem() == 0 || report.GetItem() > math.MaxInt64 {
		return nil
	}
	var delivery string
	switch report.GetOutcome() {
	case linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_STEERED:
		delivery = "steered"
	case linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_BEGAN_TURN:
		delivery = "began_turn"
	case linkv1.MessageDeliveryOutcome_MESSAGE_DELIVERY_OUTCOME_WITHHELD:
		delivery = "not_delivered"
	default:
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machineID, report.AgentId, report.StartId)
	if err != nil || lead == nil || lead.runID == nil || *lead.runID != report.RunId {
		return err
	}
	item := int64(report.Item)
	if delivery == "not_delivered" {
		if kept, err := s.keepWithheldPrompt(ctx, tx, lead, report.AgentId, report.StartId, item); err != nil || kept {
			return err
		}
	}
	var turn int64
	var found bool
	if delivery == "not_delivered" {
		turn, found, err = giveUpMessage(ctx, tx, report.AgentId, report.StartId, item, false, undeliveredUnconfirmed)
	} else {
		turn, found, err = settleWaitingMessage(ctx, tx, report.AgentId, report.StartId, item, delivery, delivery == "steered", 0)
	}
	if err == nil && !found && delivery == "steered" {
		// The interactive program took a prompt of the keeper into a turn that runs, beside a tool
		// result or with the prompt that opened the turn. The message belongs to that turn, which
		// keeps its answer and its end (finding 2 of the review of x8).
		turn, found, err = settleSteeredPrompt(ctx, tx, report.AgentId, report.StartId, item, lead.activeTurn)
	}
	if err == nil && !found && delivery == "began_turn" {
		// A Prompt to an idle agent has no waiting row. The machine's report of the delivery that
		// began its turn is the receipt: the ACP runner's written prompt, or the program's prompt
		// hook that names the keeper's text while the keeper holds the owner's keys (Delivery
		// receipt, rule 5).
		return settleOwnTurnMessage(ctx, tx, report.AgentId, report.StartId, item, delivery, 0)
	}
	if err != nil || !found {
		return err
	}
	if delivery == "not_delivered" {
		if err := appendLeadNote(ctx, tx, report.AgentId, turn,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED, link.UseFeedRefresh(ctx)); err != nil {
			return err
		}
	}
	if lead.final() {
		return nil
	}
	if delivery == "began_turn" {
		if lead.activeTurn != nil && *lead.activeTurn == item {
			return nil
		}
		// The machine began a turn that the server did not expect: its report decides the active turn.
		return s.beginMessageTurn(ctx, tx, report.AgentId, report.StartId, item)
	}
	if lead.activeTurn != nil && *lead.activeTurn == item {
		// The server expected this message to begin a turn, and no such turn will run.
		return s.continueAfterTurn(ctx, tx, report.AgentId, report.StartId, item, lead.holdsFolder)
	}
	return nil
}

// messageSendLimit is how many prompts the server queues for one message (issue 1999 and finding 7
// of the review of x8). Each dispatch of a waiting message counts one send, but a restart that cuts it
// off gives the send back. A prompt that the interactive keeper withholds after the last send, and a
// message that would go out once more after a crash, is not delivered.
const messageSendLimit = 3

// keepWithheldPrompt keeps a prompt that the interactive keeper withheld waiting: the program gave
// no receipt that it used the prompt, as when the owner's turn displaced it or no prompt hook named
// it before the receipt's deadline. The prompt was sent and may still be in the program, so it waits
// as a possible repeat, and the server sends it again by the rules of a waiting message while its
// budget of sends lasts. When the prompt's send opened the message's own turn, that turn ends with no
// answer, and the message goes out again after any message that Send now put first (finding M1 of
// the second review of x8). It reports false when the prompt is not such a prompt, or was sent as
// often as the budget allows; the caller then settles it as not delivered.
func (s *Service) keepWithheldPrompt(ctx context.Context, tx *store.Tx, lead *leadReportState, agentID, startID string, item int64) (bool, error) {
	if lead.final() {
		return false, nil
	}
	if lead.activeTurn != nil && *lead.activeTurn == item {
		// A prompt that opened the turn of an idle agent went out with no waiting row
		// (promptIdleAgent). Only an unresolved server prompt may acquire a row.
		// A late withholding must never retry an acknowledged or terminal prompt.
		if _, err := tx.Exec(ctx, `
INSERT INTO agent_waiting_messages (agent_id, item, start_id, dispatched, sends)
SELECT a.id, $2, a.start_id, true, 1 FROM agents a
JOIN thread_items t ON t.agent_id = a.id AND t.number = $2 AND t.start_id = a.start_id
WHERE a.id = $1 AND a.start_id = $3 AND a.start_mode = $4
    AND t.kind = 'user' AND t.turn = t.number AND t.terminal_turn_id IS NULL AND coalesce(t.delivery, 'sent') = 'sent'
ON CONFLICT (agent_id, item) DO NOTHING`, agentID, item, startID, modeInteractive); err != nil {
			return false, err
		}
	}
	tag, err := tx.Exec(ctx, `
UPDATE agent_waiting_messages w SET dispatched = false
FROM agents a
WHERE w.agent_id = $1 AND w.item = $2 AND w.start_id = $3 AND w.dispatched AND w.sends < $5
    AND a.id = w.agent_id AND a.start_id = w.start_id AND a.start_mode = $4`, agentID, item, startID, modeInteractive, messageSendLimit)
	if err != nil || tag.RowsAffected() == 0 {
		return false, err
	}
	// The messages that travelled in the withheld opening wait again too.
	if err := settleOpenedWith(ctx, tx, agentID, startID, item, false); err != nil {
		return false, err
	}
	if lead.activeTurn != nil && *lead.activeTurn == item {
		// The send opened the message's own turn, which ends with no answer. releaseWaiting passes
		// over the turn that ended, so a message that Send now put first goes before this one.
		if prompted, err := s.promptWaitingMessage(ctx, tx, agentID, startID, item); err != nil || prompted {
			return true, err
		}
		if err := s.finishLeadState(ctx, tx, agentID, "idle", "", false, lead.holdsFolder, item,
			webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED, ""); err != nil {
			return true, err
		}
		_, err = s.promptWaitingMessage(ctx, tx, agentID, startID, 0)
		return true, err
	}
	if lead.activeTurn != nil || lead.state != "idle" {
		// The running turn's end sends the next waiting message.
		return true, nil
	}
	_, err = s.promptWaitingMessage(ctx, tx, agentID, startID, 0)
	return true, err
}

// settleSteer applies the outcome of a Steer to its message while the message still waits.
func (s *Service) settleSteer(ctx context.Context, tx *store.Tx, machineID string, target settlementTarget, outcome link.SettlementOutcome, cutoff bool) error {
	note := webv1.ThreadNoteKind_THREAD_NOTE_KIND_MESSAGE_NOT_DELIVERED
	switch outcome {
	case link.OutcomeFailed, link.OutcomeExpired, link.OutcomeUnsupported:
		// Rule 13 of the interactive parity design: a steering message that the machine did not
		// deliver stays queued and goes out as a prompt once the agent is idle.
		return s.keepUndeliveredSteer(ctx, tx, machineID, target)
	case link.OutcomeTimedOut:
	case link.OutcomeHistoryRestored:
		if !cutoff {
			return nil
		}
		// The restored machine may never have received the message, so it no longer holds a turn.
		note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_HISTORY_RESTORED
	default:
		// Done leaves delivery to its report or a later Prompt. Interrupted leaves the run change in charge.
		return nil
	}
	lead, err := readLeadForReport(ctx, tx, machineID, target.agentID, target.startID)
	if err != nil || lead == nil {
		return err
	}
	item := target.turn
	turn, found, err := giveUpMessage(ctx, tx, target.agentID, target.startID, item, true, undeliveredUnconfirmed)
	if err != nil || !found {
		return err
	}
	if err := appendLeadNote(ctx, tx, target.agentID, turn, note, link.UseFeedRefresh(ctx)); err != nil {
		return err
	}
	if lead.final() || lead.activeTurn == nil || *lead.activeTurn != item {
		return nil
	}
	if outcome == link.OutcomeTimedOut {
		return s.failSettledLead(ctx, tx, machineID, target, "machine_did_not_answer", lead.holdsFolder, cutoff)
	}
	return s.continueAfterTurn(ctx, tx, target.agentID, target.startID, item, lead.holdsFolder)
}

// The reasons for which the server gives a message up. The thread shows them at the message.
const (
	undeliveredStopped     = webv1.MessageUndeliveredReason_MESSAGE_UNDELIVERED_REASON_AGENT_STOPPED
	undeliveredSendLimit   = webv1.MessageUndeliveredReason_MESSAGE_UNDELIVERED_REASON_SEND_LIMIT
	undeliveredReplaced    = webv1.MessageUndeliveredReason_MESSAGE_UNDELIVERED_REASON_REPLACED
	undeliveredRefused     = webv1.MessageUndeliveredReason_MESSAGE_UNDELIVERED_REASON_MACHINE_REFUSED
	undeliveredUnconfirmed = webv1.MessageUndeliveredReason_MESSAGE_UNDELIVERED_REASON_UNCONFIRMED
	undeliveredRemoved     = webv1.MessageUndeliveredReason_MESSAGE_UNDELIVERED_REASON_MACHINE_REMOVED
)

// giveUpMessage settles one waiting message as not delivered.
func giveUpMessage(ctx context.Context, tx *store.Tx, agentID, startID string, item int64, steerOnly bool, why webv1.MessageUndeliveredReason) (int64, bool, error) {
	return settleWaitingMessage(ctx, tx, agentID, startID, item, "not_delivered", steerOnly, why)
}

// settleWaitingMessage ends the wait of one message, saves its delivery and returns its turn.
// It reports false when the message no longer waits.
func settleWaitingMessage(ctx context.Context, tx *store.Tx, agentID, startID string, item int64, delivery string, steerOnly bool, why webv1.MessageUndeliveredReason) (int64, bool, error) {
	tag, err := tx.Exec(ctx, `
DELETE FROM agent_waiting_messages WHERE agent_id = $1 AND item = $2 AND start_id = $3
    AND (NOT $4 OR NOT dispatched)`, agentID, item, startID, steerOnly)
	if err != nil || tag.RowsAffected() == 0 {
		return 0, false, err
	}
	var turn, revision int64
	err = tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET thread_revision = thread_revision + 1 WHERE id = $1 RETURNING thread_revision
)
UPDATE thread_items SET delivery = $3, undelivered_reason = $4, revision = next.thread_revision
FROM next WHERE agent_id = $1 AND number = $2
RETURNING turn, revision`, agentID, item, delivery, why).Scan(&turn, &revision)
	if err != nil {
		return 0, false, err
	}
	if delivery == "not_delivered" {
		if err := recordUndeliveredPost(ctx, tx, agentID, item); err != nil {
			return 0, false, err
		}
	}
	if err := settleOpenedWith(ctx, tx, agentID, startID, item, delivery != "not_delivered"); err != nil {
		return 0, false, err
	}
	return turn, true, recordThreadItemChange(ctx, tx, agentID, item, revision)
}

// settleOwnTurnMessage gives a delivery to a message that the server sent as the goal or the Prompt
// of its own turn, with no waiting row: began_turn on the machine's receipt (Delivery receipt, rule
// 5), or not_delivered when its Prompt failed. Only a message of the start that reports, that the
// server supplied and not the owner typed in the terminal, and whose delivery is still unresolved
// changes, so a late or repeated report never changes a settled message or the thread's revision.
func settleOwnTurnMessage(ctx context.Context, tx *store.Tx, agentID, startID string, item int64, delivery string, why webv1.MessageUndeliveredReason) error {
	var revision int64
	err := tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET thread_revision = thread_revision + 1
    WHERE id = $1 AND EXISTS (
        SELECT FROM thread_items WHERE agent_id = $1 AND number = $2 AND start_id = $3 AND kind = 'user'
            AND turn = number AND terminal_turn_id IS NULL AND coalesce(delivery, 'sent') = 'sent')
    RETURNING thread_revision
)
UPDATE thread_items SET delivery = $4, undelivered_reason = $5, revision = next.thread_revision
FROM next WHERE agent_id = $1 AND number = $2
RETURNING revision`, agentID, item, startID, delivery, why).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if delivery == "not_delivered" {
		if err := recordUndeliveredPost(ctx, tx, agentID, item); err != nil {
			return err
		}
	}
	if err := settleOpenedWith(ctx, tx, agentID, startID, item, delivery != "not_delivered"); err != nil {
		return err
	}
	return recordThreadItemChange(ctx, tx, agentID, item, revision)
}

// Delivery failures remain visible on the thread and in the post's wake
// outcome. A delivery receipt is never another message to the sender.
func recordUndeliveredPost(ctx context.Context, tx *store.Tx, agent string, item int64) error {
	var post *string
	if err := tx.QueryRow(ctx, "SELECT post_id FROM thread_items WHERE agent_id=$1 AND number=$2", agent, item).Scan(&post); err != nil || post == nil {
		return err
	}
	if err := board.Undelivered(ctx, tx, *post); err != nil {
		return err
	}
	// An Answer can retire a pending question before transport. This
	// is expected cancellation, not a model availability failure.
	if active, err := board.PendingDelivery(ctx, tx, *post, agent); err != nil || !active {
		return err
	}
	return modelpolicy.RefuseWake(ctx, tx, *post, agent)
}

// settleSteeredPrompt settles a message whose prompt the server sent to an interactive agent and
// that the program took into a turn that runs: the row ends and the message is steered. The running
// turn stays active and keeps the answer and the end. The message moves into that turn when the turn
// is not later than the message's item, as a thread item's turn never is; a message that the owner's
// later turn took keeps its place in the order of items. It reports false when no such row waits.
func settleSteeredPrompt(ctx context.Context, tx *store.Tx, agentID, startID string, item int64, running *int64) (int64, bool, error) {
	tag, err := tx.Exec(ctx, `
DELETE FROM agent_waiting_messages w USING agents a
WHERE w.agent_id = $1 AND w.item = $2 AND w.start_id = $3 AND w.dispatched
    AND a.id = w.agent_id AND a.start_id = w.start_id AND a.start_mode = $4`, agentID, item, startID, modeInteractive)
	if err != nil || tag.RowsAffected() == 0 {
		return 0, false, err
	}
	var turn, revision int64
	err = tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET thread_revision = thread_revision + 1 WHERE id = $1 RETURNING thread_revision
)
UPDATE thread_items SET delivery = 'steered', turn = CASE WHEN $3::bigint <= number THEN $3::bigint ELSE turn END,
    revision = next.thread_revision
FROM next WHERE agent_id = $1 AND number = $2
RETURNING turn, revision`, agentID, item, running).Scan(&turn, &revision)
	if err != nil {
		return 0, false, err
	}
	if err := settleOpenedWith(ctx, tx, agentID, startID, item, true); err != nil {
		return 0, false, err
	}
	return turn, true, recordThreadItemChange(ctx, tx, agentID, item, revision)
}

// withholdWaitingMessages marks the messages of an agent that still wait as not delivered and adds
// their notes. An agent that is marked to resume by itself keeps every message, because its automatic
// resume sends them again: settleLeadState leaves them, and only a refused automatic resume comes here.
//
// The owner's messages stay while a Resume can deliver them: when the agent failed, and when its start never
// ran, whatever ended it. A stop of an agent that ran gives them up.
func withholdWaitingMessages(ctx context.Context, tx *store.Tx, agentID string, stopped bool) error {
	return withholdWaiting(ctx, tx, agentID, undeliveredStopped, `NOT EXISTS (
    SELECT FROM agents a JOIN thread_items t ON t.agent_id = a.id AND t.number = w.item
    WHERE a.id = w.agent_id AND `+ownersOwnMessage+`
        AND (NOT $2 OR a.start_id IS NOT NULL AND a.run_id IS NULL AND a.started_at IS NULL))`, stopped)
}

// ownersOwnMessage selects the items t that the owner wrote in the agent's own thread.
const ownersOwnMessage = `t.origin = 'owner' AND t.post_id IS NULL`

// continueAfterTurn selects a waiting message for the next turn, giving Send now priority.
func (s *Service) continueAfterTurn(ctx context.Context, tx *store.Tx, agentID, startID string, ended int64, held bool) error {
	if prompted, err := s.promptWaitingMessage(ctx, tx, agentID, startID, ended); err != nil || prompted {
		return err
	}
	return s.finishLeadState(ctx, tx, agentID, "idle", "", false, held, ended, webv1.ThreadNoteKind_THREAD_NOTE_KIND_UNSPECIFIED, "")
}

// beginMessageTurn moves a message into a turn of its own and makes that turn active.
func (s *Service) beginMessageTurn(ctx context.Context, tx *store.Tx, agentID, startID string, item int64) error {
	var revision int64
	err := tx.QueryRow(ctx, `
WITH next AS (
    UPDATE agents SET thread_revision = thread_revision + 1
    WHERE id = $1
    RETURNING thread_revision
)
UPDATE thread_items SET turn = number, revision = next.thread_revision, turn_opened_at = clock_timestamp()
FROM next WHERE agent_id = $1 AND number = $2 AND kind = 'user'
RETURNING revision`, agentID, item).Scan(&revision)
	if err != nil {
		return err
	}
	if err := recordThreadItemChange(ctx, tx, agentID, item, revision); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
UPDATE agents SET state = 'working', active_turn = $2, last_turn = $2, chat_idle_since = NULL, state_thread_revision = thread_revision
WHERE id = $1`, agentID, item)
	if err != nil {
		return err
	}
	if err := s.openedTurn(ctx, tx, agentID, startID, item); err != nil {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agentID)
}

func recordThreadItemChange(ctx context.Context, tx *store.Tx, agentID string, number, revision int64) error {
	key := strconv.FormatInt(number, 10) + "/" + strconv.FormatInt(revision, 10)
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agent_thread", agentID, key)
}

func validMessageText(text string) bool {
	return validLeadReportText(text, messageTextLimit) && strings.TrimSpace(text) != ""
}

func validMessageOrigin(origin MessageOrigin) bool {
	switch origin.Kind {
	case webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER, webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO:
		return origin.AgentID == ""
	case webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE:
		return leadReportID.MatchString(origin.AgentID)
	default:
		return false
	}
}

func messageOriginText(origin webv1.MessageOrigin) string {
	switch origin {
	case webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO:
		return "lgtm_studio"
	case webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT:
		return "agent"
	case webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE:
		return "notice"
	default:
		return "owner"
	}
}

// ownerMessage is the origin of a message that the owner wrote on the website.
var ownerMessage = MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER}
