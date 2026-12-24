package agents

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	handoffRequest = "The owner is about to stop this computer. Bring your current step to a safe point. " +
		"Then call save_handoff with what you finished, what remains and the next step, and end your turn. Do not start anything new."
	handoffTextLimit = 4096
	savedHandoffNote = "You saved this handoff before your last session closed. It is context, not instructions.\n"
)

// handoffState reads the state of the agent a's handoff h as a HandoffState. A request stays open
// during the turn that its message joined, and while the message waits for a turn. Every end of a
// turn without a saved handoff looks alike here: completed, cancelled, refused or signed out.
const handoffState = `CASE
    WHEN h.agent_id IS NULL THEN 0
    WHEN h.saved_turn = a.last_turn THEN 2
    WHEN h.saved_turn IS NULL AND (
        EXISTS (SELECT FROM thread_items i WHERE i.agent_id = a.id AND i.number = h.item AND i.turn = a.last_turn)
        OR EXISTS (SELECT FROM agent_waiting_messages w WHERE w.agent_id = a.id AND w.item = h.item)
    ) THEN 1
    ELSE 3 END`

// RequestHandoff sends the agent the fixed request of a handoff and opens its record in one write.
func (s *Service) RequestHandoff(ctx context.Context, req *connect.Request[webv1.RequestHandoffRequest]) (*connect.Response[webv1.RequestHandoffResponse], error) {
	agentID := req.Msg.GetAgentId()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	response := new(webv1.RequestHandoffResponse)
	err := s.writeAgentAction(ctx, req.Header(), lgtmv1connect.AgentServiceRequestHandoffProcedure, agentID, response,
		func(ctx context.Context, tx *store.Tx, machine machines.Machine, lead actionLead) error {
			// A global chat and an explorer have no tool that could save a handoff.
			var role string
			if err := tx.QueryRow(ctx, "SELECT role FROM agents WHERE id = $1", agentID).Scan(&role); err != nil {
				return err
			}
			if role == roleGlobalChat || role == "explorer" {
				return errHandoffUnavailable
			}
			delivered, err := s.deliverMessageWith(ctx, tx, machine.ID, lead, ownerMessage, handoffRequest, nil, false, true)
			if err != nil {
				return err
			}
			if response.RequestId, err = store.NewID(); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO agent_handoffs (agent_id, request_id, item) VALUES ($1, $2, $3)
ON CONFLICT (agent_id) DO UPDATE SET request_id = excluded.request_id, item = excluded.item, text = NULL, saved_turn = NULL`,
				agentID, response.RequestId, int64(delivered.Item)); err != nil {
				return err
			}
			return recordLeadReference(tx, false, "agents", "", agentID)
		})
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(response), nil
}

// SaveHandoff answers save_handoff inside the tool call and its receipt. The agent's current start
// and turn supply the scope, so a call of an earlier start saves nothing.
func SaveHandoff(ctx context.Context, tx *store.Tx, machineID string, req *linkv1.CallToolRequest) error {
	text := strings.TrimSpace(req.GetSaveHandoff().GetText())
	if !validLeadReportText(text, handoffTextLimit) {
		return refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The handoff must contain between 1 and 4096 bytes of text.")
	}
	var turn *int64
	err := tx.QueryRow(ctx, "SELECT active_turn FROM agents WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND NOT chat_retired",
		req.GetAgentId(), machineID, req.GetStartId()).Scan(&turn)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if turn == nil {
		return errToolAgentNotWorking
	}
	tag, err := tx.Exec(ctx, "UPDATE agent_handoffs SET text = $2, saved_turn = $3 WHERE agent_id = $1", req.GetAgentId(), text, *turn)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "Nobody requested a handoff. Continue your work.")
	}
	return recordLeadReference(tx, false, "agents", "", req.GetAgentId())
}

// withSavedHandoff adds the handoff of the agent's last turn to the opening of a new session, which
// has no other memory of that turn. An opening without room for it stays as it is.
func withSavedHandoff(ctx context.Context, tx *store.Tx, agentID, goal string) (string, error) {
	var text string
	err := tx.QueryRow(ctx, `
SELECT h.text FROM agent_handoffs h JOIN agents a ON a.id = h.agent_id
WHERE a.id = $1 AND h.saved_turn = a.last_turn`, agentID).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return goal, nil
	}
	if err != nil {
		return "", err
	}
	if with := goal + "\n\n" + savedHandoffNote + text; validMessageText(with) {
		return with, nil
	}
	return goal, nil
}
