package agents

import (
	"cmp"
	"context"
	"encoding/base64"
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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/checkouts"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/terminals"
)

const (
	actionOwner    = "owner"
	turnCommandTTL = 2 * time.Minute
)

type actionLead struct {
	globalChat bool
	agentID    string
	startID    *string
	state      string
	activeTurn *int64
	// keepCheckout asks a stop to leave the checkout as it is.
	keepCheckout bool
	// finished marks a stop that nobody asked for. The runner may refuse it, so the owner can still type.
	finished bool
	// paused marks the stop of a pause. Any other request takes its place.
	paused bool
}

// SendMessage stores the owner's message and its command in one keyed write. Send now gives a
// waiting message priority and cancels the active turn when the message does not wait for usage.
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
	refs, err := encodeMessageReferences(agentID, req.Msg.GetReferences())
	if err != nil {
		return nil, err
	}
	sendNow := req.Msg.GetSendNow()
	fingerprint := append(append([]string{body}, refs...), attachmentFingerprint(attachmentIDs)...)
	if sendNow {
		fingerprint = append(fingerprint, sendNowReference)
	}
	response := new(webv1.SendMessageResponse)
	err = s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceSendMessageProcedure, agentID, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			if lead.globalChat && (len(attachmentIDs) > 0 || len(refs) > 0) {
				return errGlobalChatAction
			}
			text, err := referencedText(ctx, tx, agentID, body, refs)
			if err != nil {
				return err
			}
			files, err := attachments.Ready(ctx, tx, agentID, attachmentIDs)
			if err != nil {
				return err
			}
			delivered, err := s.deliverMessageWith(ctx, tx, machine.ID, lead, ownerMessage, text, files.Link, sendNow, true)
			if err != nil {
				return err
			}
			response.Turn, response.Item = delivered.Turn, delivered.Item
			if err := attachments.MarkSent(ctx, tx, agentID, cmp.Or(delivered.startID, *lead.startID), delivered.Item, files.IDs); err != nil {
				return err
			}
			stored := append(refs, attachmentReferences(files.Thread)...)
			if sendNow && delivered.waiting {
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

// encodeMessageReferences checks the request shape and encodes references in their selected order.
// The transaction checks mutable records after looking for a matching receipt.
func encodeMessageReferences(agentID string, refs []*webv1.MessageReference) ([]string, error) {
	if len(refs) > maxMessageReferences {
		return nil, agentActionError(connect.CodeInvalidArgument, "A message names at most 16 references.")
	}
	var ordered []string
	for _, ref := range refs {
		switch target := ref.GetTarget().(type) {
		case *webv1.MessageReference_TaskId:
			if !validTaskReference(target.TaskId) {
				return nil, agentActionError(connect.CodeInvalidArgument, "The task reference is invalid.")
			}
			ordered = append(ordered, taskReferencePrefix+target.TaskId)
		case *webv1.MessageReference_StatementNumber:
			if target.StatementNumber == 0 || target.StatementNumber > math.MaxInt32 {
				return nil, agentActionError(connect.CodeInvalidArgument, errReferenceUnknown.Error())
			}
			ordered = append(ordered, statementReferencePrefix+strconv.FormatUint(uint64(target.StatementNumber), 10))
		case *webv1.MessageReference_File:
			file := target.File
			if file.GetCheckoutAgentId() != agentID || !checkouts.ValidReferencePath(file.GetPath()) {
				return nil, agentActionError(connect.CodeInvalidArgument, errFileReference.Error())
			}
			data, err := proto.Marshal(&webv1.MessageFileReference{CheckoutAgentId: agentID, Path: file.GetPath()})
			if err != nil {
				return nil, agentActionError(connect.CodeInvalidArgument, errFileReference.Error())
			}
			ordered = append(ordered, fileReferencePrefix+base64.RawURLEncoding.EncodeToString(data))
		default:
			return nil, agentActionError(connect.CodeInvalidArgument, "Each reference must name a task, a statement or a file.")
		}
	}
	return ordered, nil
}

var errReferenceUnknown = store.NewDomainError("A reference names no task or statement of the agent's project.")

// validTaskReference reports whether a reference's identifier can name a task.
func validTaskReference(id string) bool {
	return id != "" && len(id) <= 128 && utf8.ValidString(id) &&
		!strings.ContainsFunc(id, func(r rune) bool { return r < 0x21 || r == 0x7f })
}

// referencedText renders references in their selected order in the same write that stores the
// message. The checkout resolver checks the file's worktree, and the Files service opens the pointer.
func referencedText(ctx context.Context, q machines.Querier, agentID, body string, stored []string) (string, error) {
	if len(stored) == 0 {
		return body, nil
	}
	var b strings.Builder
	b.WriteString(body)
	b.WriteString("\n\nThe message names these references:")
	var hasFile bool
	for _, ref := range threadMessageReferences(stored) {
		switch target := ref.GetTarget().(type) {
		case *webv1.MessageReference_TaskId:
			line, err := taskReferenceLine(ctx, q, agentID, target.TaskId)
			if err != nil {
				return "", err
			}
			b.WriteString(line)
		case *webv1.MessageReference_StatementNumber:
			line, err := statementReferenceLine(ctx, q, agentID, target.StatementNumber)
			if err != nil {
				return "", err
			}
			b.WriteString(line)
		case *webv1.MessageReference_File:
			if !hasFile {
				found, err := checkouts.HasAgentCheckout(ctx, q, agentID)
				if err != nil {
					return "", err
				}
				if !found {
					return "", errFileReference
				}
				hasFile = true
			}
			b.WriteString("\n- File " + strconv.Quote(target.File.GetPath()))
		}
	}
	text := b.String()
	if len(text) > messageTextLimit {
		if hasFile {
			return "", errReferenceLimit
		}
		end := messageTextLimit
		for end > 0 && !utf8.RuneStart(text[end]) {
			end--
		}
		text = text[:end]
	}
	return text, nil
}

func taskReferenceLine(ctx context.Context, q machines.Querier, agentID, id string) (string, error) {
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
	return "\n- Task " + strconv.Itoa(sprint) + "." + strconv.Itoa(number) + ", " + title + ": " + state + ", " + held + ".", nil
}

func statementReferenceLine(ctx context.Context, q machines.Querier, agentID string, number uint32) (string, error) {
	var text string
	var exclusion, removed, pending, dropped bool
	var project string
	err := q.QueryRow(ctx, `
SELECT st.text, st.exclusion, st.removed, st.pending, st.dropped_by_owner,st.project_id
FROM end_result_statements st
JOIN agents a ON a.id = $2 AND a.project_id = st.project_id
WHERE st.number = $1`, int32(number), agentID).Scan(&text, &exclusion, &removed, &pending, &dropped, &project)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errReferenceUnknown
	}
	if err != nil {
		return "", err
	}
	line := "\n- Statement " + strconv.FormatUint(uint64(number), 10)
	items, err := board.ImportDeliverables(ctx, q, project)
	if err != nil {
		return "", err
	}
	if d := items[number]; d != nil {
		line += ", deliverable " + strconv.Itoa(int(d.Number)) + ". " + d.Title
	}
	switch {
	case removed:
		line += ", removed"
	case dropped:
		line += ", excluded by the owner"
	case pending:
		line += ", a proposal awaiting owner approval"
	case exclusion:
		line += ", an exclusion"
	}
	return line + ": " + text, nil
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
	if _, err := tx.Exec(ctx, "UPDATE agents SET cancel_requested_turn = $2 WHERE id = $1 AND started_by_agent_id IS NOT NULL", lead.agentID, int64(turn)); err != nil {
		return err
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
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceStopAgentProcedure, agentID, response, s.ownerStopAgent)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// Internal stops can replace the lead without stopping the import.
func (s *Service) ownerStopAgent(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
	if s.CancelImportMap != nil {
		var project string
		if err := tx.QueryRow(ctx, "SELECT coalesce((SELECT id FROM projects WHERE lead_agent_id=$1 AND kind='import'),'')", lead.agentID).Scan(&project); err != nil {
			return err
		}
		if project != "" {
			if err := s.CancelImportMap(ctx, tx, project); err != nil {
				return err
			}
		}
	}
	if s.Workflows != nil && !lead.final() {
		if err := s.Workflows.CancelAsked(ctx, tx, lead.agentID); err != nil {
			return err
		}
	}
	return s.stopByOwner(ctx, tx, machine, lead)
}

func (s *Service) stopByOwner(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
	if _, err := tx.Exec(ctx, "UPDATE agents SET owner_stopped_start=start_id WHERE id=$1", lead.agentID); err != nil {
		return err
	}
	return s.stopAgent(ctx, tx, machine, lead)
}

func (s *Service) stopAgent(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
	if lead.final() {
		if waited, err := s.cancelWaitingRenewal(ctx, tx, lead.agentID, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED); err != nil || waited {
			return err
		}
		if paused, err := s.stopPausedAgent(ctx, tx, lead.agentID); err != nil || paused {
			return err
		}
		return errActionEnded
	}
	c, err := readModeState(ctx, tx, lead.agentID)
	if err != nil {
		return err
	}
	if c.closed {
		var turn int64
		if err := tx.QueryRow(ctx, "SELECT last_turn FROM agents WHERE id = $1", lead.agentID).Scan(&turn); err != nil {
			return err
		}
		return s.finishLeadState(ctx, tx, lead.agentID, "stopped", "", false, false, turn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_STOPPED, "")
	}
	if c.terminalID != nil && !lead.finished {
		if err := terminals.RevokeAgentInput(ctx, tx, *c.terminalID, lead.agentID); err != nil {
			return err
		}
	}
	if lead.startID == nil {
		return s.stopFirstStart(ctx, tx, lead.agentID)
	}
	return s.requestStop(ctx, tx, machine, lead)
}

// stopFirstStart ends a project's lead whose first start still waits for a place.
func (s *Service) stopFirstStart(ctx context.Context, tx *store.Tx, agentID string) error {
	if s.Workflows == nil {
		return errActionInternal
	}
	return s.Workflows.CancelFirst(ctx, tx, agentID)
}

// requestStop stores the stop of a start and sends it when the machine is connected.
func (s *Service) requestStop(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
	intent, err := readStopIntent(ctx, tx, machine.ID, lead.agentID, *lead.startID)
	if err != nil {
		return err
	}
	// A pending retirement must still stop, even if the runner would refuse
	// it. Keep that stop permanent when the pause takes over.
	owner := actionOwner
	if lead.finished {
		owner = stopOwnerFinished
	} else if lead.paused && !intent.mayRefuse() {
		owner = stopOwnerPaused
	}
	takesOver := intent != nil && intent.ownerRequestedBy != nil && stopRank(&owner) > stopRank(intent.ownerRequestedBy)
	if intent != nil && intent.ownerRequestedBy != nil && intent.keepCheckout && !takesOver {
		return nil
	}
	requestedAt, err := stopRequestTime(ctx, tx)
	if err != nil {
		return err
	}
	if err := s.putStopIntent(ctx, tx, machine.ID, lead.agentID, *lead.startID, false, &owner, requestedAt); err != nil {
		return err
	}
	keep, err := s.keepStoppedCheckout(ctx, tx, machine.ID, lead.agentID, *lead.startID, lead.keepCheckout)
	if err != nil {
		return err
	}
	// A stop that is on its way may remove the checkout. Another one that keeps it takes its place.
	// When the machine already has the first one, the second still counts until the removal begins.
	upgrade := intent != nil && keep && !intent.keepCheckout
	if intent != nil && intent.ownerRequestedBy != nil && !upgrade && !takesOver {
		return nil
	}
	if upgrade && intent.commandID != nil {
		if err := s.commands.ReplaceCommand(ctx, tx, machine.ID, *intent.commandID, false); err != nil {
			return err
		}
	}
	// A stop whose result already waits for its reports is not replaced.
	if intent, err = readStopIntent(ctx, tx, machine.ID, lead.agentID, *lead.startID); err != nil {
		return err
	}
	if intent.commandID == nil {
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
	isModeChange := procedure == lgtmv1connect.AgentServiceChangeAgentRunModeProcedure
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
		if isModeChange && errors.Is(lockErr, machines.ErrNoMachine) {
			return nil, errActionOffline
		}
		if lockErr != nil && !(isStop && errors.Is(lockErr, machines.ErrNoMachine)) {
			return nil, lockErr
		}

		lead := actionLead{agentID: agentID}
		var role string
		err = tx.QueryRow(ctx, "SELECT start_id, state, active_turn, role FROM agents WHERE id = $1 AND machine_id = $2 AND NOT chat_retired",
			agentID, machineID).Scan(&lead.startID, &lead.state, &lead.activeTurn, &role)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errActionNoAgent
		}
		if err != nil {
			return nil, err
		}
		if err := checkChatChange(ctx, tx, agentID, role); err != nil {
			return nil, err
		}
		lead.globalChat = role == roleGlobalChat
		if isModeChange && lead.globalChat {
			return nil, errGlobalChatAction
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
				if procedure != lgtmv1connect.AgentServiceSendMessageProcedure {
					return nil, errActionOffline
				}
				if waits, err := matchesPause(ctx, tx, agentID, pauseContinuation("a")); err != nil {
					return nil, err
				} else if !waits {
					return nil, errActionOffline
				}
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
