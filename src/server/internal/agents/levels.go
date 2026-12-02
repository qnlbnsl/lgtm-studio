package agents

import (
	"context"
	"encoding/binary"
	"errors"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// levelCommandTTL is the lifetime of the command SetLevel.
const levelCommandTTL = 2 * time.Minute

var errLevelAboveLead = store.NewDomainError("The level is above the lead's.")

// EffectiveLevel returns the level that judges the agent's requests: the lowest of the agent's
// level, a level that waits to be applied, and, for a worker, the same two of its lead. A raised
// level that waits does not count until it is applied, because the lowest one wins.
func EffectiveLevel(ctx context.Context, q machines.Querier, agentID string) (webv1.PermissionLevel, error) {
	var level webv1.PermissionLevel
	err := q.QueryRow(ctx, `
SELECT least(a.permission_level, a.requested_level, l.permission_level, l.requested_level)
FROM agents AS a
LEFT JOIN agents AS l ON a.role <> 'lead' AND l.id = a.started_by_agent_id
WHERE a.id = $1`, agentID).Scan(&level)
	return level, err
}

// levelAgent is what a change of level reads of an agent.
type levelAgent struct {
	id         string
	state      string
	startID    *string
	permission webv1.PermissionLevel
	requested  *webv1.PermissionLevel
	activeTurn *int64
	lastTurn   int64
}

const levelAgentColumns = `id, state, start_id, permission_level, requested_level, active_turn, last_turn`

func scanLevelAgent(row pgx.Row) (levelAgent, error) {
	var agent levelAgent
	err := row.Scan(&agent.id, &agent.state, &agent.startID, &agent.permission, &agent.requested, &agent.activeTurn, &agent.lastTurn)
	return agent, err
}

// living reports whether the agent has a start whose session the command SetLevel can reach.
func (a levelAgent) living() bool {
	return a.startID != nil && (a.state == "starting" || a.state == "working" || a.state == "idle")
}

// target is the level that the agent has once every waiting change is applied.
func (a levelAgent) target() webv1.PermissionLevel {
	if a.requested != nil {
		return *a.requested
	}
	return a.permission
}

// noteTurn is the turn in which a note of the agent's level is placed.
func (a levelAgent) noteTurn() int64 {
	if a.activeTurn != nil {
		return *a.activeTurn
	}
	return a.lastTurn
}

// SetAgentLevel sets the permission level of an agent, as the contract describes. A living agent
// gets the command SetLevel, and its requested level waits for the command. A final agent stores
// the level for its next start. Lowering a lead lowers each of its workers above the new level in
// the same write.
func (s *Service) SetAgentLevel(ctx context.Context, req *connect.Request[webv1.SetAgentLevelRequest]) (*connect.Response[webv1.SetAgentLevelResponse], error) {
	agentID, level := req.Msg.GetAgentId(), req.Msg.GetLevel()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if !validPermissionLevel(level) {
		return nil, invalidActionID()
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	// An empty key would opt out of Store receipt validation.
	if len(keys) != 1 || keys[0] == "" {
		return nil, agentActionWriteError(store.ErrInvalidRequestKey)
	}
	fingerprint := binary.BigEndian.AppendUint64(nil, uint64(len(agentID)))
	fingerprint = append(fingerprint, agentID...)
	fingerprint = binary.BigEndian.AppendUint32(fingerprint, uint32(level))
	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: actionOwner, Procedure: lgtmv1connect.AgentServiceSetAgentLevelProcedure, ReceiptSafe: true,
		FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
	response := new(webv1.SetAgentLevelResponse)
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		if err := s.setAgentLevel(ctx, tx, agentID, level); err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	})
	if err != nil {
		return nil, levelWriteError(err)
	}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, agentActionWriteError(errActionInternal)
	}
	return connect.NewResponse(response), nil
}

// levelWriteError maps an error of the write of SetAgentLevel to the response's code and sentence.
func levelWriteError(err error) error {
	if errors.Is(err, errLevelAboveLead) {
		return connect.NewError(connect.CodeFailedPrecondition, errLevelAboveLead)
	}
	return agentActionWriteError(err)
}

// setAgentLevel applies the owner's level in one write under the lock of the agent's machine.
func (s *Service) setAgentLevel(ctx context.Context, tx *store.Tx, agentID string, level webv1.PermissionLevel) error {
	var machineID, role string
	var leadID *string
	err := tx.QueryRow(ctx, `
SELECT machine_id, role, CASE WHEN role <> 'lead' THEN started_by_agent_id END FROM agents WHERE id = $1`,
		agentID).Scan(&machineID, &role, &leadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errActionNoAgent
	}
	if err != nil {
		return err
	}
	machine, lockErr := s.registry.Lock(ctx, tx, machineID)
	if lockErr != nil && !errors.Is(lockErr, machines.ErrNoMachine) {
		return lockErr
	}
	agent, err := scanLevelAgent(tx.QueryRow(ctx, `SELECT `+levelAgentColumns+` FROM agents WHERE id = $1 FOR UPDATE`, agentID))
	if err != nil {
		return err
	}
	if leadID != nil {
		leadLevel, err := EffectiveLevel(ctx, tx, *leadID)
		if err != nil {
			return err
		}
		if level > leadLevel {
			return errLevelAboveLead
		}
	}
	// A living agent needs its machine to receive SetLevel. A final agent, which may have outlived
	// its machine, only stores the level.
	if agent.living() {
		if lockErr != nil {
			return lockErr
		}
		held, err := s.actionMachineHeld(ctx, tx, machine)
		if err != nil {
			return err
		}
		if !held {
			return errActionOffline
		}
	}
	if err := s.changeLevel(ctx, tx, machineID, agent, level); err != nil {
		return err
	}
	if role != "lead" {
		return nil
	}
	return s.lowerWorkers(ctx, tx, machineID, agentID, level)
}

// lowerWorkers lowers every worker of the lead whose level, or the level that waits for it, is
// above the lead's new level. A living worker gets SetLevel, and a final worker stores the level
// for its next start.
func (s *Service) lowerWorkers(ctx context.Context, tx *store.Tx, machineID, leadID string, level webv1.PermissionLevel) error {
	rows, err := tx.Query(ctx, `SELECT `+levelAgentColumns+` FROM agents
WHERE started_by_agent_id = $1 AND role <> 'lead' AND coalesce(requested_level, permission_level) > $2
ORDER BY id FOR UPDATE`, leadID, int32(level))
	if err != nil {
		return err
	}
	workers, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (levelAgent, error) { return scanLevelAgent(row) })
	if err != nil {
		return err
	}
	for _, worker := range workers {
		if err := s.changeLevel(ctx, tx, machineID, worker, level); err != nil {
			return err
		}
	}
	return nil
}

// changeLevel sets one agent's level. A living agent stores the requested level beside the
// command SetLevel that applies it, which replaces any earlier request. A final agent stores the
// level at once with the note that its level changed.
func (s *Service) changeLevel(ctx context.Context, tx *store.Tx, machineID string, agent levelAgent, level webv1.PermissionLevel) error {
	if level == agent.target() {
		return nil
	}
	refresh := link.UseFeedRefresh(ctx)
	if !agent.living() {
		if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = $2, requested_level = NULL, level_command_id = NULL WHERE id = $1`,
			agent.id, int32(level)); err != nil {
			return err
		}
		if err := appendLeadNote(ctx, tx, agent.id, agent.noteTurn(), webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED, refresh); err != nil {
			return err
		}
		return recordLeadReference(tx, refresh, "agents", "", agent.id)
	}
	commandID, err := s.commands.EnqueueCommand(ctx, tx, machineID, &linkv1.Command{
		Action: &linkv1.Command_SetLevel{SetLevel: &linkv1.SetLevel{
			AgentId: agent.id, StartId: *agent.startID,
			Level: linkv1.PermissionLevel(linkv1.PermissionLevel_value[level.String()]),
		}},
	}, levelCommandTTL)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET requested_level = $2, level_command_id = $3 WHERE id = $1`, agent.id, int32(level), commandID); err != nil {
		return err
	}
	return recordLeadReference(tx, refresh, "agents", "", agent.id)
}

// SettleLevel applies the outcome of the command SetLevel under the lock of the machine. Only the
// newest command of an agent settles its level. Done applies the requested level. A lowering that
// did not complete keeps the lowered level and stops the agent. A raising that did not complete
// keeps the old level.
func (s *Service) SettleLevel(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	command := settlement.Command.GetSetLevel()
	if command == nil || settlement.Outcome == link.OutcomeRemoved {
		return nil
	}
	machineID := settlement.MachineID
	agent, err := scanLevelAgent(tx.QueryRow(ctx, `SELECT `+levelAgentColumns+` FROM agents
WHERE id = $1 AND machine_id = $2 AND level_command_id = $3 FOR UPDATE`,
		command.GetAgentId(), machineID, settlement.Command.GetId()))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if agent.requested == nil {
		return nil
	}
	requested := *agent.requested
	note := webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED
	applied, stop := requested, false
	if settlement.Outcome != link.OutcomeDone {
		if requested < agent.permission {
			note, stop = webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED, agent.living()
		} else {
			note, applied = webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_RAISED, agent.permission
		}
	}
	refresh := link.UseFeedRefresh(ctx)
	if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = $2, requested_level = NULL, level_command_id = NULL WHERE id = $1`,
		agent.id, int32(applied)); err != nil {
		return err
	}
	if err := appendLeadNote(ctx, tx, agent.id, agent.noteTurn(), note, refresh); err != nil {
		return err
	}
	if err := recordLeadReference(tx, refresh, "agents", "", agent.id); err != nil {
		return err
	}
	if !stop {
		return nil
	}
	// The session may still run at the higher mode, so the agent stops as the owner's stop does.
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if err != nil {
		return err
	}
	return s.stopAgent(ctx, tx, machine, actionLead{agentID: agent.id, startID: agent.startID, state: agent.state, activeTurn: agent.activeTurn})
}

// storeRequestedLevel makes a level that waits for SetLevel the stored level of an agent whose
// start ended, so that its next start uses it. The settlement of the command then changes nothing.
func storeRequestedLevel(ctx context.Context, tx *store.Tx, agentID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = requested_level, requested_level = NULL, level_command_id = NULL
WHERE id = $1 AND requested_level IS NOT NULL`, agentID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return recordLeadReference(tx, link.UseFeedRefresh(ctx), "agents", "", agentID)
}
