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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// levelCommandTTL is the lifetime of the command SetLevel.
const levelCommandTTL = 2 * time.Minute

var errExplorerLevel = store.NewDomainError("Explorers are always read-only.")

var errLevelAboveLead = store.NewDomainError("The level is above the lead's.")

// EffectiveLevel returns the level that judges the agent's requests: the lowest of the agent's
// level, a level that waits to be applied, and, for a worker, the level that its lead passes on. A raised
// level that waits does not count until it is applied, because the lowest one wins.
func EffectiveLevel(ctx context.Context, q machines.Querier, agentID string) (webv1.PermissionLevel, error) {
	return levelUnderLeads(ctx, q, agentID, "least(a.permission_level, a.requested_level)")
}

// HighestLevel returns the highest level that an agent's session has or gets: the applied one, one that waits
// to be applied, and one that a replaced change may have set.
func HighestLevel(ctx context.Context, q machines.Querier, agentID string) (level webv1.PermissionLevel, err error) {
	err = q.QueryRow(ctx, "SELECT greatest(permission_level, requested_level, level_ceiling) FROM agents WHERE id = $1", agentID).Scan(&level)
	return level, err
}

// passedLevel returns the most that an agent which this one starts can get. It is the level that the
// owner or a lead gave the agent, also when the agent's own profile permits it only to read, and no
// more than what each lead above it passes on now.
func passedLevel(ctx context.Context, q machines.Querier, agentID string) (webv1.PermissionLevel, error) {
	return levelUnderLeads(ctx, q, agentID, workflow.PassedLevel("a"))
}

// PassedLevel is passedLevel for the tools that start a project.
func PassedLevel(ctx context.Context, q machines.Querier, agentID string) (webv1.PermissionLevel, error) {
	return passedLevel(ctx, q, agentID)
}

// levelUnderLeads returns the lowest of an agent's own level, which own selects, and of the levels that
// the leads above it pass on.
func levelUnderLeads(ctx context.Context, q machines.Querier, agentID, own string) (webv1.PermissionLevel, error) {
	var lowest webv1.PermissionLevel
	for id := agentID; ; own = workflow.PassedLevel("a") {
		var level webv1.PermissionLevel
		var leadID *string
		err := q.QueryRow(ctx, "SELECT "+own+", CASE WHEN a.role <> 'lead' THEN a.started_by_agent_id END FROM agents a WHERE a.id = $1", id).Scan(&level, &leadID)
		if id != agentID && errors.Is(err, pgx.ErrNoRows) {
			return lowest, nil
		}
		if err != nil {
			return 0, err
		}
		if id == agentID || level < lowest {
			lowest = level
		}
		if leadID == nil {
			return lowest, nil
		}
		id = *leadID
	}
}

// levelAgent is what a change of level reads of an agent.
type levelAgent struct {
	id         string
	state      string
	startID    *string
	permission webv1.PermissionLevel
	requested  *webv1.PermissionLevel
	// ceiling is the highest mode that a replaced SetLevel may have given the session. It is nil
	// while no request replaced another one.
	ceiling *webv1.PermissionLevel
	// commandID is the newest SetLevel, and previousID the one that it replaced.
	commandID  *string
	previousID *string
	activeTurn *int64
	lastTurn   int64
	harness    string
	// machineID is the machine that runs the agent, which receives its SetLevel.
	machineID string
	// waits is a lowering that the session applied, which waits for the agent's workers.
	waits bool
	// released says that the idle agent gave its process back, or does so now.
	released bool
}

const levelAgentColumns = `id, state, start_id, permission_level, requested_level, level_ceiling, level_command_id,
    level_previous_command_id, active_turn, last_turn, harness, machine_id, level_waits, coalesce(idle_release IN ('releasing', 'released'), false)`

func scanLevelAgent(row pgx.Row) (levelAgent, error) {
	var agent levelAgent
	err := row.Scan(&agent.id, &agent.state, &agent.startID, &agent.permission, &agent.requested, &agent.ceiling,
		&agent.commandID, &agent.previousID, &agent.activeTurn, &agent.lastTurn, &agent.harness, &agent.machineID, &agent.waits, &agent.released)
	return agent, err
}

// highest is the highest mode that the session may run at: the applied level, or a level that a
// replaced SetLevel may have set.
func (a levelAgent) highest() webv1.PermissionLevel {
	if a.ceiling != nil && *a.ceiling > a.permission {
		return *a.ceiling
	}
	return a.permission
}

// living reports whether the agent has a start whose session the command SetLevel can reach.
func (a levelAgent) living() bool {
	return a.startID != nil && !a.released && (a.state == "starting" || a.state == "working" || a.state == "idle")
}

// target is the level that the agent has once every waiting change is applied.
func (a levelAgent) target() webv1.PermissionLevel {
	if a.requested != nil {
		return *a.requested
	}
	return a.permission
}

// waiting reports a lowering that the session applied, which waits until the lowerings of the
// agent's own workers are applied (review M1). It keeps its requested level and its done command.
func (a levelAgent) waiting() bool {
	return a.requested != nil && a.waits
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
	var refusal error
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		err := s.setAgentLevel(ctx, tx, agentID, level)
		if refusal = publicRefusal(err); err != nil {
			return nil, err
		}
		return proto.Marshal(response)
	})
	if refusal != nil {
		return nil, refusal
	}
	if err != nil {
		return nil, levelWriteError(err)
	}
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, agentActionWriteError(errActionInternal)
	}
	return connect.NewResponse(response), nil
}

// OfferedLevels returns the permission levels that the harness offers on the machine, from its
// latest description, or nil when no description is known (issue 272).
func (s *Service) OfferedLevels(ctx context.Context, tx *store.Tx, machineID, harness string) (selection.Levels, error) {
	return selection.OfferedLevels(ctx, tx, machineID, harness)
}

// levelWriteError maps an error of the write of SetAgentLevel to the response's code and sentence.
func levelWriteError(err error) error {
	if errors.Is(err, errExplorerLevel) {
		return connect.NewError(connect.CodeFailedPrecondition, errExplorerLevel)
	}
	if errors.Is(err, errLevelAboveLead) {
		return connect.NewError(connect.CodeFailedPrecondition, errLevelAboveLead)
	}
	if errors.Is(err, selection.ErrLevelNotOffered) {
		return connect.NewError(connect.CodeFailedPrecondition, selection.ErrLevelNotOffered)
	}
	return agentActionWriteError(err)
}

// readOnlyReason returns why an agent works only at the read-only level, or an empty text: its profile or its
// place in the workflow permits no more, or the task that it holds only reads.
func (s *Service) readOnlyReason(ctx context.Context, tx *store.Tx, agentID string) (string, error) {
	if s.Workflows != nil {
		if only, err := workflow.LevelCeiling(ctx, tx, agentID); err != nil || only != "" {
			return only, err
		}
	}
	return s.readOnlyTask(ctx, tx, agentID)
}

// readOnlyTask returns the reason of a held task that only reads, or an empty text.
func (s *Service) readOnlyTask(ctx context.Context, tx *store.Tx, agentID string) (string, error) {
	if s.WorkerBoard == nil {
		return "", nil
	}
	var title string
	err := tx.QueryRow(ctx, "SELECT title FROM tasks WHERE holder_agent_id = $1 AND read_only_boundary ORDER BY id LIMIT 1", agentID).Scan(&title)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return `The task "` + title + `" only reads, so the agent that holds it works only at the read-only level.`, err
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
	if role == "explorer" && level != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return errExplorerLevel
	}
	if role == roleGlobalChat {
		return errGlobalChatAction
	}
	machine, lockErr := s.registry.Lock(ctx, tx, machineID)
	if lockErr != nil && !errors.Is(lockErr, machines.ErrNoMachine) {
		return lockErr
	}
	if err := checkChatChange(ctx, tx, agentID, role); err != nil {
		return err
	}
	agent, err := scanLevelAgent(tx.QueryRow(ctx, `SELECT `+levelAgentColumns+` FROM agents WHERE id = $1 FOR UPDATE`, agentID))
	if err != nil {
		return err
	}
	if offered, err := selection.OfferedLevels(ctx, tx, machineID, agent.harness); err != nil {
		return err
	} else if !offered.Offers(level) {
		return selection.ErrLevelNotOffered
	}
	if level > webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		only, err := s.readOnlyReason(ctx, tx, agentID)
		if err != nil {
			return err
		}
		if only != "" {
			return refuseWorker(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH, only)
		}
	}
	if leadID != nil {
		leadLevel, err := passedLevel(ctx, tx, *leadID)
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
	if err := workflow.LimitGrant(ctx, tx, agentID, level); err != nil {
		return err
	}
	// A project lead and a team lead start workers. An agent that started none lowers nothing.
	return s.lowerWorkers(ctx, tx, machineID, agentID, level)
}

// lowerWorkers lowers the agents below the lead so that none is above its own lead, on every
// level of a team. Each agent's ceiling is the level of its immediate lead after the lowering,
// adjusted down to a level that the agent's own harness offers: a Codex team lead lowered to
// "Ask before every change" goes to Read only, and so do its workers, whatever their harness
// (issue 272, review M2). An agent at a level that its harness does not offer is lowered to one
// that it offers. A living worker gets SetLevel, and a final worker stores the level for its next
// start. A worker may run on another machine than its lead, when the project places new agents
// there: its levels are read for its own machine and harness, and its SetLevel is queued on its
// own machine under that machine's lock (review B1). A second machine is locked without waiting,
// so that two writes that lock each other's machines retry.
func (s *Service) lowerWorkers(ctx context.Context, tx *store.Tx, machineID, leadID string, level webv1.PermissionLevel) error {
	type parent struct {
		id      string
		ceiling webv1.PermissionLevel
	}
	type harnessOn struct{ machine, harness string }
	offered := map[harnessOn]selection.Levels{}
	locked := map[string]bool{machineID: true}
	for queue := []parent{{leadID, level}}; len(queue) > 0; queue = queue[1:] {
		rows, err := tx.Query(ctx, `
SELECT `+levelAgentColumns+` FROM agents WHERE started_by_agent_id = $1 AND role <> 'lead' ORDER BY id FOR UPDATE`,
			queue[0].id)
		if err != nil {
			return err
		}
		workers, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (levelAgent, error) { return scanLevelAgent(row) })
		if err != nil {
			return err
		}
		for _, worker := range workers {
			if !locked[worker.machineID] {
				if _, err := s.registry.TryLock(ctx, tx, worker.machineID); err != nil && !errors.Is(err, machines.ErrNoMachine) {
					return err
				}
				locked[worker.machineID] = true
			}
			key := harnessOn{worker.machineID, worker.harness}
			levels, known := offered[key]
			if !known {
				if levels, err = selection.OfferedLevels(ctx, tx, worker.machineID, worker.harness); err != nil {
					return err
				}
				offered[key] = levels
			}
			lowered := levels.AtMost(min(worker.target(), queue[0].ceiling))
			if err := s.changeLevel(ctx, tx, worker.machineID, worker, lowered); err != nil {
				return err
			}
			// A worker that only reads keeps the level that it was given, and passes it on again when
			// this lead is raised (passedLevel).
			passed, err := workflow.GivenLevel(ctx, tx, worker.id, lowered)
			if err != nil {
				return err
			}
			queue = append(queue, parent{worker.id, min(passed, queue[0].ceiling)})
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
	if agent.waiting() {
		// The session already runs at the lowering that waits for the workers, so a new request
		// starts from it. The workers' outstanding lowerings stay (review M1).
		if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = requested_level, requested_level = NULL, level_command_id = NULL,
    level_ceiling = NULL, level_previous_command_id = NULL, level_waits = false WHERE id = $1`, agent.id); err != nil {
			return err
		}
		agent.permission, agent.requested, agent.ceiling, agent.previousID = *agent.requested, nil, nil, nil
		agent.commandID, agent.waits = nil, false
	}
	if !agent.living() {
		if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = $2, requested_level = NULL, level_command_id = NULL,
    level_ceiling = NULL, level_previous_command_id = NULL, level_waits = false WHERE id = $1`,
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
	// A request that replaces a waiting one keeps the highest mode that the replaced command may
	// have set, because the runner may apply it before the newer one.
	var ceiling *int32
	if agent.ceiling != nil {
		ceiling = new(int32(*agent.ceiling))
	}
	previousID := agent.previousID
	if agent.requested != nil {
		ceiling, previousID = new(int32(max(agent.highest(), *agent.requested))), agent.commandID
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET requested_level = $2, level_command_id = $3, level_ceiling = $4, level_previous_command_id = $5,
    level_waits = false WHERE id = $1`, agent.id, int32(level), commandID, ceiling, previousID); err != nil {
		return err
	}
	return recordLeadReference(tx, refresh, "agents", "", agent.id)
}

// SettleLevel applies the outcome of the command SetLevel under the lock of the machine. The newest
// command of an agent settles its level. Done applies the requested level. A command that did not
// complete keeps the lower of the requested and the applied level. It stops the agent with the note
// "not lowered" when the session may run above that level, also through a replaced command that
// the runner may have applied; otherwise the note says that the raise did not complete. A replaced
// command that is done only applies its level, while the newest request still waits.
func (s *Service) SettleLevel(ctx context.Context, tx *store.Tx, settlement link.Settlement) error {
	command := settlement.Command.GetSetLevel()
	if command == nil || settlement.Outcome == link.OutcomeRemoved {
		return nil
	}
	machineID := settlement.MachineID
	agent, err := scanLevelAgent(tx.QueryRow(ctx, `SELECT `+levelAgentColumns+` FROM agents
WHERE id = $1 AND machine_id = $2 AND start_id = $3 AND level_command_id IS NOT NULL FOR UPDATE`,
		command.GetAgentId(), machineID, command.GetStartId()))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if agent.requested == nil || agent.commandID == nil {
		return nil
	}
	refresh := link.UseFeedRefresh(ctx)
	if *agent.commandID != settlement.Command.GetId() {
		return settleReplacedLevel(ctx, tx, agent, settlement, refresh)
	}
	if agent.waits {
		return nil
	}
	requested := *agent.requested
	if settlement.Outcome == link.OutcomeDone && requested < agent.permission {
		// A lead's lowering is settled only after the lower levels of its own workers are
		// applied, so that no worker is stored or runs above it (review M1).
		pending, err := lowerWorkersPending(ctx, tx, agent.id)
		if err != nil {
			return err
		}
		if pending {
			if _, err := tx.Exec(ctx, `
UPDATE agents SET level_waits = true, level_ceiling = NULL, level_previous_command_id = NULL WHERE id = $1`,
				agent.id); err != nil {
				return err
			}
			return recordLeadReference(tx, refresh, "agents", "", agent.id)
		}
	}
	note := webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED
	applied, stop := requested, false
	if settlement.Outcome != link.OutcomeDone {
		applied = min(requested, agent.permission)
		if agent.highest() > applied {
			// The session may still run at a higher mode than the level that stays.
			note, stop = webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_LOWERED, agent.living()
		} else {
			note = webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_NOT_RAISED
		}
	}
	if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = $2, requested_level = NULL, level_command_id = NULL,
    level_ceiling = NULL, level_previous_command_id = NULL, level_waits = false WHERE id = $1`,
		agent.id, int32(applied)); err != nil {
		return err
	}
	if err := appendLeadNote(ctx, tx, agent.id, agent.noteTurn(), note, refresh); err != nil {
		return err
	}
	if err := recordLeadReference(tx, refresh, "agents", "", agent.id); err != nil {
		return err
	}
	// The worker's level is settled, so a lead whose lowering waited for it may settle now.
	if err := releaseWaitingLeads(ctx, tx, agent.id, refresh); err != nil {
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

// settleReplacedLevel applies a done SetLevel that a newer request replaced. The runner applies an
// agent's commands in the order the server sends them, so the session now runs at the replaced
// command's level, and the newest request still waits. When the done command is the one that the
// newest request replaced, every older command has settled, and the session's mode is known again.
// Any other outcome of a replaced command changes nothing: the ceiling already counts its level.
func settleReplacedLevel(ctx context.Context, tx *store.Tx, agent levelAgent, settlement link.Settlement, refresh bool) error {
	level := webv1.PermissionLevel(webv1.PermissionLevel_value[settlement.Command.GetSetLevel().GetLevel().String()])
	if settlement.Outcome != link.OutcomeDone || !validPermissionLevel(level) {
		return nil
	}
	previous := agent.previousID != nil && *agent.previousID == settlement.Command.GetId()
	if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = $2,
    level_ceiling = CASE WHEN $3 THEN NULL ELSE level_ceiling END,
    level_previous_command_id = CASE WHEN $3 THEN NULL ELSE level_previous_command_id END
WHERE id = $1`, agent.id, int32(level), previous); err != nil {
		return err
	}
	if level != agent.permission {
		if err := appendLeadNote(ctx, tx, agent.id, agent.noteTurn(), webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED, refresh); err != nil {
			return err
		}
	}
	return recordLeadReference(tx, refresh, "agents", "", agent.id)
}

// storeRequestedLevel makes a level that waits for SetLevel the stored level of an agent whose
// start ended, so that its next start uses it. The settlement of the command then changes nothing.
func storeRequestedLevel(ctx context.Context, tx *store.Tx, agentID string) error {
	tag, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = requested_level, requested_level = NULL, level_command_id = NULL,
    level_ceiling = NULL, level_previous_command_id = NULL, level_waits = false
WHERE id = $1 AND requested_level IS NOT NULL`, agentID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	refresh := link.UseFeedRefresh(ctx)
	if err := recordLeadReference(tx, refresh, "agents", "", agentID); err != nil {
		return err
	}
	return releaseWaitingLeads(ctx, tx, agentID, refresh)
}

// lowerWorkersPending reports whether a worker of the lead still waits for a lowering.
func lowerWorkersPending(ctx context.Context, tx *store.Tx, leadID string) (bool, error) {
	var pending bool
	err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT FROM agents WHERE started_by_agent_id = $1 AND role <> 'lead'
    AND requested_level IS NOT NULL AND requested_level < permission_level)`, leadID).Scan(&pending)
	return pending, err
}

// releaseWaitingLeads settles the waiting lowering of each lead above the worker whose level was
// just settled, from the immediate lead upwards, once none of that lead's own workers waits for a
// lowering any more (review M1).
func releaseWaitingLeads(ctx context.Context, tx *store.Tx, workerID string, refresh bool) error {
	for id := workerID; ; {
		var leadID *string
		if err := tx.QueryRow(ctx, `SELECT CASE WHEN role <> 'lead' THEN started_by_agent_id END FROM agents WHERE id = $1`,
			id).Scan(&leadID); err != nil || leadID == nil {
			return err
		}
		lead, err := scanLevelAgent(tx.QueryRow(ctx, `SELECT `+levelAgentColumns+` FROM agents WHERE id = $1 FOR UPDATE`, *leadID))
		if err != nil || !lead.waiting() {
			return err
		}
		if pending, err := lowerWorkersPending(ctx, tx, lead.id); err != nil || pending {
			return err
		}
		if _, err := tx.Exec(ctx, `
UPDATE agents SET permission_level = requested_level, requested_level = NULL, level_command_id = NULL,
    level_ceiling = NULL, level_previous_command_id = NULL, level_waits = false WHERE id = $1`, lead.id); err != nil {
			return err
		}
		if err := appendLeadNote(ctx, tx, lead.id, lead.noteTurn(), webv1.ThreadNoteKind_THREAD_NOTE_KIND_LEVEL_CHANGED, refresh); err != nil {
			return err
		}
		if err := recordLeadReference(tx, refresh, "agents", "", lead.id); err != nil {
			return err
		}
		id = lead.id
	}
}
