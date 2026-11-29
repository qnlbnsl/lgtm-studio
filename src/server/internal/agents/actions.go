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

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/api"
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

// SendMessage opens the next turn and stores its prompt in one keyed write.
func (s *Service) SendMessage(ctx context.Context, req *connect.Request[webv1.SendMessageRequest]) (*connect.Response[webv1.SendMessageResponse], error) {
	agentID, body := req.Msg.GetAgentId(), req.Msg.GetText()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if !validLeadReportText(body, 32_768) || strings.TrimSpace(body) == "" {
		return nil, agentActionError(connect.CodeInvalidArgument, "The goal or message is invalid.")
	}
	response := new(webv1.SendMessageResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceSendMessageProcedure, agentID, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			turn, err := s.sendMessage(ctx, tx, machine.ID, lead, body)
			response.Turn = turn
			return err
		}, body)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

func (s *Service) sendMessage(ctx context.Context, tx *store.Tx, machineID string, lead actionLead, body string) (uint64, error) {
	if lead.final() {
		return 0, errActionEnded
	}
	if lead.startID != nil {
		intent, err := readStopIntent(ctx, tx, machineID, lead.agentID, *lead.startID)
		if err != nil {
			return 0, err
		}
		if intent != nil && !intent.unknownStart && intent.ownerRequestedBy != nil {
			return 0, errActionStopping
		}
	}
	if lead.state == "starting" {
		return 0, errActionStarting
	}
	if lead.activeTurn != nil {
		return 0, errActionAnswering
	}
	if lead.startID == nil {
		return 0, errActionInternal
	}
	var turn, revision int64
	err := tx.QueryRow(ctx, `
UPDATE agents SET last_item_number = last_item_number + 1, last_turn = last_item_number + 1,
    active_turn = last_item_number + 1, state = 'working', thread_revision = thread_revision + 1,
    state_thread_revision = thread_revision + 1
WHERE id = $1 RETURNING last_turn, thread_revision`, lead.agentID).Scan(&turn, &revision)
	if err != nil {
		return 0, err
	}
	if err := insertUserItem(ctx, tx, lead.agentID, turn, revision, body); err != nil {
		return 0, err
	}
	if _, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_Prompt{Prompt: &linkv1.Prompt{
			AgentId: lead.agentID, StartId: *lead.startID, Turn: uint64(turn), Text: body,
		}},
	}, turnCommandTTL); err != nil {
		return 0, err
	}
	return uint64(turn), recordLeadReference(tx, false, "agents", "", lead.agentID)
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
	}, turnCommandTTL)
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
	var requestedAt time.Time
	if err := tx.QueryRow(ctx, "SELECT clock_timestamp()").Scan(&requestedAt); err != nil {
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
	if err != nil {
		return agentActionWriteError(err)
	}
	if err := proto.Unmarshal(reply, response); err != nil {
		return agentActionWriteError(errActionInternal)
	}
	return nil
}
