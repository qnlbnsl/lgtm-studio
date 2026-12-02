package agents

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

const (
	resumeStartTTL = 5 * time.Minute
	carryOnMessage = "LGTM Studio resumed this conversation after it ended. Continue the work where it stopped."
)

var (
	errResumeMachineRemoved = store.NewDomainError("The machine was removed.")
	errResumeAgentLive      = store.NewDomainError("The agent has not ended.")
	errResumeCleaningUp     = store.NewDomainError("The agent's earlier start is still being cleaned up.")
	errResumeFolderHeld     = store.NewDomainError("Another agent holds the folder.")
	errResumeSignedOut      = store.NewDomainError("The harness is not signed in on the machine.")
	errResumeNotReady       = store.NewDomainError("The machine is checking its running agents.")
	errResumeArchived       = store.NewDomainError("The project is archived.")
)

// accountStartBinding is the part of Link that binds an agent start to an account. Stage 1, part 4.
// A Link without the Usage part leaves the start unchanged.
type accountStartBinding interface {
	PrepareAgentStart(context.Context, *store.Tx, string, *linkv1.StartAgent) error
	AgentStartEnqueued(context.Context, *store.Tx, string, string, *linkv1.StartAgent) error
}

// ResumeAgent starts a final agent again and stores the turn that opens the new start.
func (s *Service) ResumeAgent(ctx context.Context, req *connect.Request[webv1.ResumeAgentRequest]) (*connect.Response[webv1.ResumeAgentResponse], error) {
	agentID, message := req.Msg.GetAgentId(), req.Msg.GetText()
	if err := validateActionAgent(ctx, agentID); err != nil {
		return nil, err
	}
	if len(message) > messageTextLimit || !utf8.ValidString(message) || strings.ContainsRune(message, 0) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errMessageInvalid)
	}
	if strings.TrimSpace(message) == "" {
		message = ""
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	if len(keys) != 1 || keys[0] == "" {
		return nil, agentActionWriteError(store.ErrInvalidRequestKey)
	}

	const version = 1
	receipt := store.Request{
		Key: keys[0], Caller: actionOwner, Procedure: lgtmv1connect.AgentServiceResumeAgentProcedure,
		ReceiptSafe: true, FingerprintVersion: version,
		Fingerprints: map[int16][]byte{version: []byte(agentID + "\x00" + message)},
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		turn, err := s.resumeAgent(ctx, tx, agentID, message)
		if err != nil {
			return nil, err
		}
		return proto.Marshal(&webv1.ResumeAgentResponse{Turn: uint64(turn)})
	})
	if err != nil {
		return nil, resumeWriteError(err)
	}
	response := new(webv1.ResumeAgentResponse)
	if err := proto.Unmarshal(reply, response); err != nil {
		return nil, agentActionWriteError(errActionInternal)
	}
	return connect.NewResponse(response), nil
}

// SetRoles installs the role instructions before the service starts serving. A resumed start then
// carries the hash of instructions composed again for the agent's role.
func (s *Service) SetRoles(library *roles.Library) {
	s.roles = library
}

func (s *Service) resumeAgent(ctx context.Context, tx *store.Tx, agentID, message string) (int64, error) {
	var machineID string
	err := tx.QueryRow(ctx, "SELECT machine_id FROM agents WHERE id = $1", agentID).Scan(&machineID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, errActionNoAgent
	}
	if err != nil {
		return 0, err
	}
	machine, err := s.registry.Lock(ctx, tx, machineID)
	if errors.Is(err, machines.ErrNoMachine) {
		return 0, errResumeMachineRemoved
	}
	if err != nil {
		return 0, err
	}
	held, err := s.actionMachineHeld(ctx, tx, machine)
	if err != nil {
		return 0, err
	}
	if !held {
		return 0, errActionOffline
	}

	var lead resumeLead
	if err := tx.QueryRow(ctx, `
SELECT state, holds_folder, session_id, coalesce(failure_reason, ''), failure_before_start,
       harness, model_id, effort_id, permission_level, last_turn, project_id,
       coalesce((SELECT p.archived FROM projects p WHERE p.id = agents.project_id AND p.machine_id = agents.machine_id), false)
FROM agents WHERE id = $1 AND machine_id = $2`, agentID, machineID).Scan(
		&lead.state, &lead.holdsFolder, &lead.sessionID, &lead.failureReason, &lead.beforeStart,
		&lead.harness, &lead.modelID, &lead.effortID, &lead.permission, &lead.lastTurn, &lead.projectID,
		&lead.archived); err != nil {
		return 0, err
	}
	if lead.state != "stopped" && lead.state != "failed" {
		return 0, errResumeAgentLive
	}
	// The agents of an archived project are never resumed.
	if lead.archived {
		return 0, errResumeArchived
	}
	if lead.holdsFolder {
		return 0, errResumeCleaningUp
	}

	var folderID, originalGoal string
	start := &linkv1.StartAgent{
		AgentId: agentID, Harness: lead.harness, ModelId: lead.modelID, EffortId: lead.effortID,
		PermissionLevel: linkv1.PermissionLevel(linkv1.PermissionLevel_value[lead.permission.String()]),
	}
	// The folder of a worker and the holds that a lead shares with its workers are in workers.go.
	folder, err := s.resumeFolder(ctx, tx, agentID, machineID, start)
	if err != nil {
		return 0, err
	}
	folderID, originalGoal = folder.id, folder.goal
	// Only a lead has LGTM Studio's tools in sprint 7, also after a resume. The repository agent
	// has the tools of a lead and the tools for projects and the plan.
	switch {
	case folder.repository:
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_REPOSITORY
	case !folder.worker:
		start.ToolSet = linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD
	}
	description, err := readLeadHarnessDescription(ctx, tx, machineID, lead.harness)
	if err != nil {
		return 0, err
	}
	if !description.GetSignedIn() {
		return 0, errResumeSignedOut
	}

	origin := ownerMessage
	if message == "" {
		origin.Kind = webv1.MessageOrigin_MESSAGE_ORIGIN_LGTM_STUDIO
	}
	start.Goal = message
	if lead.resumeOpensNewSession() {
		start.Goal = originalGoal
		if message != "" {
			start.Goal += "\n\n" + message
		}
	} else {
		start.ResumeSessionId = lead.sessionID
		if message == "" {
			start.Goal = carryOnMessage
		}
	}
	if !validMessageText(start.Goal) {
		return 0, errMessageInvalid
	}
	if message == "" {
		message = carryOnMessage
	}

	// The resumed note comes first, so the opening message's item follows it and the command
	// can name that item as the turn that opens the new start.
	if err := appendLeadNote(ctx, tx, agentID, lead.lastTurn, webv1.ThreadNoteKind_THREAD_NOTE_KIND_AGENT_RESUMED, false); err != nil {
		return 0, err
	}
	var lastItem int64
	if err := tx.QueryRow(ctx, "SELECT last_item_number FROM agents WHERE id = $1", agentID).Scan(&lastItem); err != nil {
		return 0, err
	}
	start.OpeningTurn = uint64(lastItem + 1)

	instructions, err := s.composeResumeInstructions(ctx, tx, agentID)
	if err != nil {
		return 0, err
	}
	if s.roles != nil {
		start.InstructionsSha256 = instructions.Hash()
	}
	// A resume expects the account of the agent's latest start when it is known.
	binding, binds := s.commands.(accountStartBinding)
	if binds {
		if err := binding.PrepareAgentStart(ctx, tx, machineID, start); err != nil {
			return 0, err
		}
	}
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	startID, err := s.commands.EnqueueCommand(ctx, tx, machineID, command, resumeStartTTL)
	if errors.Is(err, link.ErrAgentStartsNotReady) {
		return 0, errResumeNotReady
	}
	if err != nil {
		return 0, err
	}
	if binds {
		if err := binding.AgentStartEnqueued(ctx, tx, machineID, startID, start); err != nil {
			return 0, err
		}
	}
	if s.roles != nil {
		if err := instructions.Save(ctx, tx, machineID, agentID, startID); err != nil {
			return 0, err
		}
	}
	if err := folder.reserve(ctx, tx, agentID, startID); err != nil {
		return 0, err
	}
	if err := recordFolderNeighbours(ctx, tx, folderID, agentID); err != nil {
		return 0, err
	}

	// The saved session stays until AgentStarted names the session of the new start. A stop that
	// reaches the start before then leaves it for the next Resume. A start that opens a new
	// session forgets the old one.
	var turn, revision int64
	err = tx.QueryRow(ctx, `
UPDATE agents SET state = 'starting', start_id = $2, run_id = NULL,
    session_id = CASE WHEN $3 THEN NULL ELSE session_id END, mode_id = NULL,
    failure_reason = NULL, failure_before_start = false, holds_folder = true, lost_at = NULL,
    created_at = clock_timestamp(), started_at = NULL, last_output_at = NULL,
    start_turn = last_item_number + 1, last_turn = last_item_number + 1,
    last_item_number = last_item_number + 1, thread_revision = thread_revision + 1,
    state_thread_revision = thread_revision + 1
WHERE id = $1 RETURNING start_turn, thread_revision`, agentID, startID, start.ResumeSessionId == nil).Scan(&turn, &revision)
	if err != nil {
		return 0, err
	}
	if uint64(turn) != start.OpeningTurn {
		return 0, errActionInternal
	}
	if err := insertMessageItem(ctx, tx, agentID, startID, turn, turn, revision, origin, message); err != nil {
		return 0, err
	}
	return turn, recordLeadReference(tx, false, "agents", "", agentID)
}

// composeResumeInstructions composes the instructions of the agent's role again, from the files
// as they are now. The role is that of the agent's latest stored instructions; an agent without
// stored instructions is a lead, the only role that a start without instructions had.
func (s *Service) composeResumeInstructions(ctx context.Context, tx *store.Tx, agentID string) (roles.Instructions, error) {
	if s.roles == nil {
		return roles.Instructions{}, nil
	}
	role, found, err := roles.RoleOf(ctx, tx, agentID)
	if err != nil {
		return roles.Instructions{}, err
	}
	if !found {
		role = webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD
	}
	var name string
	if err := tx.QueryRow(ctx, "SELECT name FROM agents WHERE id = $1", agentID).Scan(&name); err != nil {
		return roles.Instructions{}, err
	}
	return s.roles.Compose(role, name)
}

func resumeWriteError(err error) error {
	switch {
	case errors.Is(err, errResumeMachineRemoved), errors.Is(err, errResumeAgentLive),
		errors.Is(err, errResumeCleaningUp), errors.Is(err, errResumeFolderHeld), errors.Is(err, errResumeSignedOut),
		errors.Is(err, errResumeBranchHeld), errors.Is(err, errResumeLeadWorktree), errors.Is(err, errResumeArchived):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, errResumeNotReady):
		return connect.NewError(connect.CodeUnavailable, err)
	case errors.Is(err, errMessageInvalid):
		return connect.NewError(connect.CodeInvalidArgument, err)
	default:
		return agentActionWriteError(err)
	}
}
