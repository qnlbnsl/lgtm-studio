package projects

import (
	"context"
	"encoding/binary"
	"errors"
	"path"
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
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
)

const (
	projectStartTTL       = 5 * time.Minute
	maxProjectNameBytes   = 128
	maxProjectGoalBytes   = 32_768
	maxProjectChoiceBytes = 128
	maxProjectAgentLimit  = 64
)

var (
	errProjectRepositoryMissing  = store.NewDomainError("The repository was not found.")
	errProjectStartNotReady      = store.NewDomainError("The machine is checking its running agents.")
	errProjectFolderUnusable     = store.NewDomainError("The repository has no usable folder on this machine.")
	errProjectFolderHeld         = store.NewDomainError("A lead already holds this folder.")
	errProjectAgentLimit         = store.NewDomainError("The machine has reached its agent limit.")
	errProjectHarnessUnsupported = store.NewDomainError("This harness cannot start a lead yet.")
)

// AgentLifecycle writes the lead and its initial thread item in the caller's transaction.
type AgentLifecycle interface {
	CountHeldLeads(ctx context.Context, tx *store.Tx, machineID string) (uint32, error)
	CreateLead(ctx context.Context, tx *store.Tx, lead *webv1.Agent, goal string) error
	BindLeadStart(ctx context.Context, tx *store.Tx, agentID, startID string) error
}

// ErrLeadChoiceUnavailable reports that the requested harness choice is unavailable.
var ErrLeadChoiceUnavailable = store.NewDomainError("The selected agent choice is not available on this machine.")

// SetAgentLifecycle installs the Agents dependency before the service starts serving.
func (s *Service) SetAgentLifecycle(lifecycle AgentLifecycle) {
	s.agents = lifecycle
}

// SetRoles installs the role instructions before the service starts serving. The lead's start
// then carries the hash of its composed instructions, and the text is stored with the start.
func (s *Service) SetRoles(library *roles.Library) {
	s.roles = library
}

type agentStartReadiness interface {
	AllowAgentStart(context.Context, *store.Tx, string) (bool, error)
}

// CreateProject reserves the chosen checkout and stores a project, lead, and start in one keyed write.
func (s *Service) CreateProject(ctx context.Context, req *connect.Request[webv1.CreateProjectRequest]) (*connect.Response[webv1.CreateProjectResponse], error) {
	msg := req.Msg
	permission := msg.GetPermissionLevel()
	if msg == nil || !projectID.MatchString(msg.ClientId) || !projectID.MatchString(msg.RepositoryId) ||
		len(msg.Harness) > 32 || !validFolderFactText(msg.Harness) ||
		!validOptionalProjectText(msg.ModelId, maxProjectChoiceBytes) ||
		!validOptionalProjectText(msg.EffortId, maxProjectChoiceBytes) ||
		(msg.PermissionLevel != nil && !validProjectPermission(permission)) {
		return nil, projectError(connect.CodeInvalidArgument, "The identifier, turn, or agent choice is invalid.")
	}
	if len(msg.Goal) > maxProjectGoalBytes || !validFolderFactText(msg.Goal) || strings.TrimSpace(msg.Goal) == "" {
		return nil, projectError(connect.CodeInvalidArgument, "The goal or message is invalid.")
	}
	keys := req.Header().Values(store.RequestKeyHeader)
	// WriteOnce validates nonempty keys. An empty key would opt out of receipts.
	if len(keys) != 1 || keys[0] == "" {
		return nil, folderOperationError(store.ErrInvalidRequestKey)
	}
	receipt := createProjectReceipt(msg, keys[0])
	if msg.PermissionLevel == nil {
		permission = webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW
	}
	reply, err := s.store.WriteOnce(ctx, receipt, func(ctx context.Context, tx *store.Tx) ([]byte, error) {
		return s.startProject(ctx, tx, msg, permission)
	})
	if err != nil {
		return nil, createProjectError(err)
	}
	var response webv1.CreateProjectResponse
	if err := proto.Unmarshal(reply, &response); err != nil {
		return nil, projectError(connect.CodeInternal, messageProjectInternal)
	}
	return connect.NewResponse(&response), nil
}

func validOptionalProjectText(value *string, maxBytes int) bool {
	return value == nil || (len(*value) <= maxBytes && validFolderFactText(*value))
}

func validProjectPermission(value webv1.PermissionLevel) bool {
	switch value {
	case webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY,
		webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE,
		webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING,
		webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW,
		webv1.PermissionLevel_PERMISSION_LEVEL_FULL_ACCESS:
		return true
	default:
		return false
	}
}

func createProjectReceipt(msg *webv1.CreateProjectRequest, key string) store.Request {
	// An empty field encodes absence. Validation excludes empty supplied choices and permission zero.
	permission := ""
	if msg.PermissionLevel != nil {
		permission = strconv.FormatInt(int64(msg.GetPermissionLevel()), 10)
	}
	fields := []string{msg.ClientId, msg.RepositoryId, msg.Goal, msg.Harness, msg.GetModelId(), msg.GetEffortId(), permission}
	var fingerprint []byte
	for _, field := range fields {
		fingerprint = binary.BigEndian.AppendUint64(fingerprint, uint64(len(field)))
		fingerprint = append(fingerprint, field...)
	}
	const version = 1
	return store.Request{
		Key: key, Caller: "owner", Procedure: lgtmv1connect.ProjectServiceCreateProjectProcedure,
		ReceiptSafe: true, FingerprintVersion: version, Fingerprints: map[int16][]byte{version: fingerprint},
	}
}

func (s *Service) startProject(ctx context.Context, tx *store.Tx, msg *webv1.CreateProjectRequest, permission webv1.PermissionLevel) ([]byte, error) {
	machine, err := s.registry.Lock(ctx, tx, msg.ClientId)
	if err != nil {
		return nil, err
	}
	var repositoryExists bool
	err = tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM repositories WHERE id = $1)", msg.RepositoryId).Scan(&repositoryExists)
	if err != nil {
		return nil, err
	}
	if !repositoryExists {
		return nil, errProjectRepositoryMissing
	}
	if machine.Approval != machines.ApprovalApproved || s.commands == nil {
		return nil, errFolderMachineUnavailable
	}
	presence, err := s.commands.Presence(ctx, tx, []string{machine.ID})
	if err != nil {
		return nil, err
	}
	if !presence[machine.ID].Held {
		return nil, errFolderMachineUnavailable
	}
	readiness, ok := s.commands.(agentStartReadiness)
	if !ok {
		return nil, errProjectStartNotReady
	}
	ready, err := readiness.AllowAgentStart(ctx, tx, machine.ID)
	if err != nil {
		return nil, err
	}
	if !ready {
		return nil, errProjectStartNotReady
	}
	folder, err := selectProjectFolder(ctx, tx, machine.ID, msg.RepositoryId)
	if err != nil {
		return nil, err
	}
	var facts linkv1.Facts
	if err := proto.Unmarshal(machine.Facts, &facts); err != nil {
		return nil, err
	}
	if s.agents == nil {
		return nil, errProjectStartNotReady
	}
	held, err := s.agents.CountHeldLeads(ctx, tx, machine.ID)
	if err != nil {
		return nil, err
	}
	if held >= min(facts.GetAgentLimit(), maxProjectAgentLimit) {
		return nil, errProjectAgentLimit
	}
	if msg.Harness != "claude" && msg.Harness != "codex" {
		return nil, errProjectHarnessUnsupported
	}
	return s.saveProjectAndStart(ctx, tx, msg, folder, permission)
}

type projectFolder struct {
	id, resolvedPath string
	firstCommit      *string
}

func selectProjectFolder(ctx context.Context, tx *store.Tx, machineID, repositoryID string) (projectFolder, error) {
	var folder projectFolder
	var held bool
	err := tx.QueryRow(ctx, `
SELECT f.id, f.resolved_path, f.first_commit, f.held_by_agent_id IS NOT NULL
    OR EXISTS (SELECT FROM folder_holds WHERE folder_id = f.id)
FROM repository_folders f
WHERE f.machine_id = $1 AND f.repository_id = $2
ORDER BY f.id COLLATE "C"
LIMIT 1`, machineID, repositoryID).Scan(&folder.id, &folder.resolvedPath, &folder.firstCommit, &held)
	if err == pgx.ErrNoRows {
		return projectFolder{}, errProjectFolderUnusable
	}
	if err != nil {
		return projectFolder{}, err
	}
	resolved := folder.resolvedPath
	if len(resolved) > maxResolvedPathBytes || !validFolderFactText(resolved) ||
		!path.IsAbs(resolved) || path.Clean(resolved) != resolved ||
		!validOptionalProjectText(folder.firstCommit, 128) {
		return projectFolder{}, errProjectFolderUnusable
	}
	if held {
		return projectFolder{}, errProjectFolderHeld
	}
	return folder, nil
}

func (s *Service) saveProjectAndStart(ctx context.Context, tx *store.Tx, msg *webv1.CreateProjectRequest, folder projectFolder, permission webv1.PermissionLevel) ([]byte, error) {
	id, err := store.NewID()
	if err != nil {
		return nil, err
	}
	leadID, err := store.NewID()
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO projects (id, repository_id, folder_id, machine_id, lead_agent_id, name, goal)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		id, msg.RepositoryId, folder.id, msg.ClientId, leadID, nameFromProjectGoal(msg.Goal), msg.Goal)
	if err != nil {
		return nil, err
	}
	lead := &webv1.Agent{
		Id: leadID, ProjectId: id, ClientId: msg.ClientId, Name: "Project lead",
		Role: webv1.AgentRole_AGENT_ROLE_PROJECT_LEAD, State: webv1.AgentState_AGENT_STATE_STARTING,
		HoldsFolder: true, Harness: msg.Harness, ModelId: msg.ModelId, EffortId: msg.EffortId,
		PermissionLevel: permission,
	}
	if err := s.agents.CreateLead(ctx, tx, lead, msg.Goal); err != nil {
		if errors.Is(err, ErrLeadChoiceUnavailable) {
			return nil, ErrLeadChoiceUnavailable
		}
		return nil, err
	}
	start := &linkv1.StartAgent{
		AgentId: leadID, Harness: msg.Harness, ResolvedPath: folder.resolvedPath, FirstCommit: folder.firstCommit,
		Goal: msg.Goal, ModelId: msg.ModelId, EffortId: msg.EffortId,
		PermissionLevel: linkv1.PermissionLevel(linkv1.PermissionLevel_value[permission.String()]),
		// A new agent's goal is its first thread item, so it opens turn 1.
		OpeningTurn: 1,
		// A lead has LGTM Studio's tools, so the runner gives its session the tool server.
		ToolSet: linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD,
	}
	var instructions roles.Instructions
	if s.roles != nil {
		if instructions, err = s.roles.Compose(lead.Role, lead.Name); err != nil {
			return nil, err
		}
		start.InstructionsSha256 = instructions.Hash()
	}
	command := &linkv1.Command{Action: &linkv1.Command_StartAgent{StartAgent: start}}
	startID, err := s.commands.EnqueueCommand(ctx, tx, msg.ClientId, command, s.limits.ProjectStart)
	if errors.Is(err, link.ErrAgentStartsNotReady) {
		return nil, errProjectStartNotReady
	}
	if err != nil {
		return nil, err
	}
	if s.roles != nil {
		if err := instructions.Save(ctx, tx, msg.ClientId, leadID, startID); err != nil {
			return nil, err
		}
	}
	if err := ReserveLeadFolder(ctx, tx, folder.id, leadID, startID); err != nil {
		return nil, err
	}
	if err := refreshEarlierLeads(ctx, tx, folder.id, id); err != nil {
		return nil, err
	}
	if err := s.agents.BindLeadStart(ctx, tx, leadID, startID); err != nil {
		return nil, err
	}
	if err := tx.Record(store.ChangeRef{Topic: "projects", Key: id, Change: store.Saved}); err != nil {
		return nil, err
	}
	return proto.Marshal(&webv1.CreateProjectResponse{ProjectId: id, LeadAgentId: leadID})
}

func nameFromProjectGoal(goal string) string {
	words := strings.Fields(goal)
	name := strings.Join(words[:min(6, len(words))], " ")
	if len(name) <= maxProjectNameBytes {
		return name
	}
	end := maxProjectNameBytes
	for !utf8.RuneStart(name[end]) {
		end--
	}
	return name[:end]
}

func createProjectError(err error) error {
	switch err {
	case errProjectRepositoryMissing:
		return connect.NewError(connect.CodeNotFound, err)
	case errProjectStartNotReady:
		return connect.NewError(connect.CodeUnavailable, err)
	case errProjectFolderUnusable, errProjectHarnessUnsupported, ErrLeadChoiceUnavailable:
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errProjectFolderHeld:
		return connect.NewError(connect.CodeAlreadyExists, err)
	case errProjectAgentLimit:
		return connect.NewError(connect.CodeResourceExhausted, err)
	default:
		return folderOperationError(err)
	}
}

// refreshEarlierLeads asks every agents watch for a new snapshot when the folder of a new project
// had earlier projects. The new lead's hold keeps each earlier lead of the folder from resuming,
// and the watch publishes that as the lead's can_resume.
func refreshEarlierLeads(ctx context.Context, tx *store.Tx, folderID, projectID string) error {
	var earlier bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM projects WHERE folder_id = $1 AND id <> $2)",
		folderID, projectID).Scan(&earlier); err != nil || !earlier {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "agents", Key: agentsRefreshKey, Change: store.Saved})
}

// agentsRefreshKey is the key of the agents watch that asks for a new snapshot.
const agentsRefreshKey = "!refresh"
