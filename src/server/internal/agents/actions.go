package agents

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/attachments"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	actionOwner    = "owner"
	turnCommandTTL = 2 * time.Minute
)

type actionLead struct {
	agentID    string
	startID    *string
	state      string
	activeTurn *int64
}

// SendMessage stores the owner's message and its command in one keyed write. Send now cancels
// a working agent's turn and keeps its message for the next turn.
func (s *Service) SendMessage(ctx context.Context, req *connect.Request[webv1.SendMessageRequest]) (*connect.Response[webv1.SendMessageResponse], error) {
	agentID, body := req.Msg.GetAgentId(), req.Msg.GetText()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	// A message with attachments may have blank text. Stage 2, part 8.
	attachmentIDs := req.Msg.GetAttachmentIds()
	if len(attachmentIDs) > attachments.MessageCount {
		return nil, connect.NewError(connect.CodeResourceExhausted, attachments.ErrTooMany)
	}
	if !validMessageText(body) && (len(attachmentIDs) == 0 || (body != "" && !validLeadReportText(body, messageTextLimit))) {
		return nil, agentActionError(connect.CodeInvalidArgument, "The goal or message is invalid.")
	}
	refs, err := s.checkMessageReferences(ctx, agentID, body, req.Msg.GetReferences())
	if err != nil {
		return nil, err
	}
	sendNow := req.Msg.GetSendNow()
	fingerprint := append(append([]string{body}, refs.ordered...), attachmentFingerprint(attachmentIDs)...)
	if sendNow {
		fingerprint = append(fingerprint, sendNowReference)
	}
	response := new(webv1.SendMessageResponse)
	err = s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceSendMessageProcedure, agentID, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			text, err := referencedText(ctx, tx, agentID, body, refs)
			if err != nil {
				return err
			}
			files, err := attachments.Ready(ctx, tx, agentID, attachmentIDs)
			if err != nil {
				return err
			}
			delivered, err := s.deliverMessageWith(ctx, tx, machine.ID, lead, ownerMessage, text, files.Link, sendNow)
			if err != nil {
				return err
			}
			response.Turn, response.Item = delivered.Turn, delivered.Item
			if err := attachments.MarkSent(ctx, tx, agentID, *lead.startID, delivered.Item, files.IDs); err != nil {
				return err
			}
			stored := append(refs.ordered, attachmentReferences(files.Thread)...)
			if sendNow && lead.activeTurn != nil {
				stored = append(stored, sendNowReference)
			}
			return markMessageItem(ctx, tx, agentID, delivered.Item, stored, "")
		}, fingerprint...)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// attachmentFingerprint marks each attachment that a message names for the request's fingerprint,
// so that a message without attachments keeps its fingerprint. Stage 2, part 8.
func attachmentFingerprint(ids []string) []string {
	marked := make([]string, 0, len(ids))
	for _, id := range ids {
		marked = append(marked, attachmentReferencePrefix+id)
	}
	return marked
}

// maxMessageReferences is the most references that one message of the owner carries.
const maxMessageReferences = 16

// messageReferences are the tasks and the statements of the end result that a message names, each
// in the message's order.
type messageReferences struct {
	taskIDs    []string
	statements []uint32
	// ordered holds every reference in the message's order, marked with its kind, as the request's
	// fingerprint and the message's thread item keep it.
	ordered []string
}

// checkMessageReferences checks the references of the owner's message before the keyed write, and
// returns the tasks and statements that they name. A reference names a task of the agent's
// project, or a statement of the project's end result by its number. A message and the block of its
// references together stay within the limit of a message. A reference that breaks a rule is
// refused with invalid_argument.
func (s *Service) checkMessageReferences(ctx context.Context, agentID, body string, refs []*webv1.MessageReference) (messageReferences, error) {
	var named messageReferences
	if len(refs) == 0 {
		return named, nil
	}
	if len(refs) > maxMessageReferences {
		return named, agentActionError(connect.CodeInvalidArgument, "A message names at most 16 tasks and statements.")
	}
	for _, ref := range refs {
		switch target := ref.GetTarget().(type) {
		case *webv1.MessageReference_TaskId:
			if !validTaskReference(target.TaskId) {
				return named, agentActionError(connect.CodeInvalidArgument, "Each reference must name a task or a statement.")
			}
			named.taskIDs = append(named.taskIDs, target.TaskId)
			named.ordered = append(named.ordered, taskReferencePrefix+target.TaskId)
		case *webv1.MessageReference_StatementNumber:
			if target.StatementNumber == 0 || target.StatementNumber > math.MaxInt32 {
				return named, agentActionError(connect.CodeInvalidArgument, errReferenceUnknown.Error())
			}
			named.statements = append(named.statements, target.StatementNumber)
			named.ordered = append(named.ordered, statementReferencePrefix+strconv.FormatUint(uint64(target.StatementNumber), 10))
		default:
			return named, agentActionError(connect.CodeInvalidArgument, "Each reference must name a task or a statement.")
		}
	}
	var text string
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		text, err = referencedText(ctx, tx, agentID, body, named)
		return err
	})
	switch {
	case errors.Is(err, errReferenceUnknown):
		return named, agentActionError(connect.CodeInvalidArgument, errReferenceUnknown.Error())
	case err != nil:
		return named, agentActionWriteError(err)
	case !validMessageText(text):
		return named, agentActionError(connect.CodeInvalidArgument, "The message and the lines of its references are longer than 32,768 bytes.")
	}
	return named, nil
}

var errReferenceUnknown = store.NewDomainError("A reference names no task or statement of the agent's project.")

// validTaskReference reports whether a reference's identifier can name a task.
func validTaskReference(id string) bool {
	return id != "" && len(id) <= 128 && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r == 0x7f })
}

// referencedText adds the fixed blocks of the references to the owner's message, as they are in
// the caller's transaction: each task's label, title, state and holder, then each statement's
// number and text. The Board part owns the tables of sprints, tasks and the end result. A message
// whose blocks would pass the limit of a message is cut to it.
func referencedText(ctx context.Context, q machines.Querier, agentID, body string, refs messageReferences) (string, error) {
	if len(refs.taskIDs) == 0 && len(refs.statements) == 0 {
		return body, nil
	}
	var b strings.Builder
	b.WriteString(body)
	if len(refs.taskIDs) > 0 {
		b.WriteString("\n\nThe message names these tasks of the project:")
	}
	for _, id := range refs.taskIDs {
		var sprint, number int
		var title, state string
		var holder *string
		err := q.QueryRow(ctx, `
SELECT s.number, t.number, t.title, t.state, h.name
FROM tasks t
JOIN sprints s ON s.id = t.sprint_id
JOIN agents a ON a.id = $2 AND a.project_id = t.project_id
LEFT JOIN agents h ON h.id = t.holder_agent_id
WHERE t.id = $1`, id, agentID).Scan(&sprint, &number, &title, &state, &holder)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errReferenceUnknown
		}
		if err != nil {
			return "", err
		}
		held := "held by no agent"
		if holder != nil {
			held = "held by " + *holder
		}
		b.WriteString("\n- Task " + strconv.Itoa(sprint) + "." + strconv.Itoa(number) + ", " + title + ": " + state + ", " + held + ".")
	}
	if len(refs.statements) > 0 {
		b.WriteString("\n\nThe message names these statements of the project's end result:")
	}
	for _, number := range refs.statements {
		var text string
		var exclusion, removed bool
		err := q.QueryRow(ctx, `
SELECT st.text, st.exclusion, st.removed
FROM end_result_statements st
JOIN agents a ON a.id = $2 AND a.project_id = st.project_id
WHERE st.number = $1`, int32(number), agentID).Scan(&text, &exclusion, &removed)
		if errors.Is(err, pgx.ErrNoRows) {
			return "", errReferenceUnknown
		}
		if err != nil {
			return "", err
		}
		line := "\n- Statement " + strconv.FormatUint(uint64(number), 10)
		switch {
		case removed:
			line += ", removed"
		case exclusion:
			line += ", an exclusion"
		}
		b.WriteString(line + ": " + text)
	}
	text := b.String()
	if len(text) > messageTextLimit {
		end := messageTextLimit
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	return text, nil
}

// CancelReply queues cancellation only for the exact active turn named in the request.
func (s *Service) CancelReply(ctx context.Context, req *connect.Request[webv1.CancelReplyRequest]) (*connect.Response[webv1.CancelReplyResponse], error) {
	agentID, turn := req.Msg.GetAgentId(), req.Msg.GetTurn()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if turn == 0 {
		return nil, invalidActionID()
	}
	response := new(webv1.CancelReplyResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceCancelReplyProcedure, agentID, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			return s.cancelReply(ctx, tx, machine.ID, lead, turn)
		}, strconv.FormatUint(turn, 10))
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) cancelReply(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, turn uint64) error {
	if turn > math.MaxInt64 {
		return errActionNoTurn
	}
	var opened bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
SELECT 1 FROM thread_items WHERE agent_id = $1 AND user_turn = $2
)`, lead.agentID, int64(turn)).Scan(&opened)
	if err != nil {
		return err
	}
	if !opened {
		return errActionNoTurn
	}
	if lead.activeTurn == nil || *lead.activeTurn != int64(turn) {
		return nil
	}
	if lead.startID == nil {
		return errActionInternal
	}
	_, err = s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_CancelTurn{CancelTurn: &linkv1.CancelTurn{
			AgentId: lead.agentID, StartId: *lead.startID, Turn: turn,
		}},
	}, s.limits.Turn)
	return err
}

// StopAgent records the owner's stop even when the machine cannot receive it yet.
func (s *Service) StopAgent(ctx context.Context, req *connect.Request[webv1.StopAgentRequest]) (*connect.Response[webv1.StopAgentResponse], error) {
	agentID := req.Msg.GetAgentId()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	response := new(webv1.StopAgentResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceStopAgentProcedure, agentID, response, s.stopAgent)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) stopAgent(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
	if lead.final() {
		return errActionEnded
	}
	if lead.startID == nil {
		return errActionInternal
	}
	intent, err := readStopIntent(ctx, tx, machine.ID, lead.agentID, *lead.startID)
	if err != nil {
		return err
	}
	if intent != nil && intent.ownerRequestedBy != nil {
		return nil
	}
	requestedAt, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	owner := actionOwner
	if err := s.putStopIntent(ctx, tx, machine.ID, lead.agentID, *lead.startID, false, &owner, requestedAt); err != nil {
		return err
	}
	if intent == nil || intent.commandID == nil {
		held, err := s.actionMachineHeld(ctx, tx, machine)
		if err != nil {
			return err
		}
		if held {
			if err := s.queueStopAttempt(ctx, tx, machine.ID, stopTarget{AgentID: lead.agentID, StartID: *lead.startID}); err != nil {
				return err
			}
		}
	}
	return recordLeadReference(tx, false, "agents", "", lead.agentID)
}

func validateActionAgent(ctx context.Context, agentID string) error {
	if _, ok := api.SessionVerifier(ctx); !ok {
		return agentActionError(connect.CodeUnauthenticated, "Sign in to continue.")
	}
	if !leadReportID.MatchString(agentID) {
		return invalidActionID()
	}
	return nil
}

func (lead actionLead) final() bool {
	return lead.state == "stopped" || lead.state == "failed"
}

func (s *Service) actionMachineHeld(ctx context.Context, tx *store.Tx, machine machines.Machine) (bool, error) {
	if s.commands == nil || machine.Approval != machines.ApprovalApproved {
		return false, nil
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	return presence[machine.ID].Held, err
}

func (s *Service) writeAgentAction(ctx context.Context, header http.Header, procedure, agentID string, response proto.Message,
	apply func(context.Context, *store.Tx, machines.Machine, actionLead) error, fields ...string,
) error {
	keys := header.Values(store.RequestKeyHeader)
	// An empty key would opt out of Store receipt validation.
	if len(keys) != 1 || keys[0] == "" {
		return agentActionWriteError(store.ErrInvalidRequestKey)
	}
	var fingerprint []byte
	for _, field := range append([]string{agentID}, fields...) {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: actionOwner, Procedure: procedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	isStop := procedure == lgtmv1connect.AgentServiceStopAgentProcedure
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		var machineID string
		err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errActionNoAgent
		}
		if err != nil {
			return nil, err
		}
		machine, lockErr := s.registry.Lock(ctx, tx, machineID)
		if lockErr != nil && !(isStop && errors.Is(lockErr, machines.ErrNoMachine)) {
			return nil, lockErr
		}

		lead := actionLead{agentID: agentID}
		err = tx.QueryRow(ctx, "SELECT start_id, state, active_turn FROM agents WHERE id = $1 AND machine_id = $2",
			agentID, machineID).Scan(&lead.startID, &lead.state, &lead.activeTurn)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errActionNoAgent
		}
		if err != nil {
			return nil, err
		}
		// A historical lead can outlive its machine. Its final state still answers StopAgent.
		if lockErr != nil && !lead.final() {
			return nil, lockErr
		}
		if !isStop {
			held, err := s.actionMachineHeld(ctx, tx, machine)
			if err != nil {
				return nil, err
			}
			if !held {
				return nil, errActionOffline
			}
		}
		if err := apply(ctx, tx, machine, lead); err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	})
	if errors.Is(err, errActionMessagesWaiting) {
		return connect.NewError(connect.CodeFailedPrecondition, errActionMessagesWaiting)
	}
	if refusal := attachments.Refusal(err); refusal != nil {
		return refusal
	}
	if err != nil {
		return agentActionWriteError(err)
	}
	if err := proto.Unmarshal(reply, response); err != nil {
		return agentActionWriteError(errActionInternal)
	}
	return nil
}
