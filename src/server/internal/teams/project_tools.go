package teams

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// The tools of the repository agent, from stage 1, part 5. The agent of a repository is the lead
// of the repository's own project. It has the worker tools of a lead for its own workers, and the
// tools of projects and of the plan below. No other agent has them.

const (
	// maxToolTextBytes is the longest goal of start_project and message of message_project.
	maxToolTextBytes = 32_768
	// maxToolChoiceBytes is the longest harness, model or effort that start_project names.
	maxToolChoiceBytes = 128
	// leadRole is the role of a project's lead in the selection registry.
	leadRole = "lead"
)

var (
	errRepositoriesMissing = errors.New("The tools of the repository agent are not installed.")

	errNotARepositoryAgent = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_REPOSITORY_AGENT,
		Sentence: "Only the agent of a repository has this tool."}
	errRepositoryAgentNotWorking = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING,
		Sentence: "A tool works only during the agent's turn."}
	errProjectGoal = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "The goal is blank, is not valid text, or is longer than 32,768 bytes."}
	errProjectMessage = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "The message is blank, is not valid text, or is longer than 32,768 bytes."}
	errProjectChoice = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE,
		Sentence: "The harness, model or effort is not in the machine's latest description."}
	errProjectComplexity = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		Sentence: "The complexity must be low, medium or high."}
	errProjectLevelTooHigh = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_LEVEL_TOO_HIGH,
		Sentence: "A project lead's permission level cannot be above the repository agent's."}
	errProjectElsewhere = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER,
		Sentence: "The project's lead runs on another machine, so it cannot receive a message from this one."}
	errProjectLeadEnded = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_ENDED,
		Sentence: "The project's lead has ended."}
	errProjectLeadBusy = &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_WORKER_BUSY,
		Sentence: "The project's lead is starting or stopping, or eight of its messages have not reached it yet."}
)

// Repositories is what the repository agent's tools need from the Projects and Agents parts. Every
// method runs in Link's write of the call, which holds the lock of the caller's machine. A rule
// that a call broke returns an error that projects.AgentProjectRefusal maps, or an
// *agents.WorkerRefusal.
type Repositories interface {
	StartProject(ctx context.Context, tx *store.Tx, start projects.AgentProjectStart) (projects.AgentProjectStarted, error)
	ListProjects(ctx context.Context, tx *store.Tx, repositoryID string) ([]projects.AgentProject, error)
	ReadProject(ctx context.Context, tx *store.Tx, repositoryID, projectID string) (projects.AgentProject, error)
	MessageLead(ctx context.Context, tx *store.Tx, machineID, callerID, leadID, text string) (agents.DeliveredMessage, error)
	StopProject(ctx context.Context, tx *store.Tx, projectID string) error
	MergeProject(ctx context.Context, tx *store.Tx, repositoryID, projectID, message string) (linkv1.MergeProjectOutcome, error)
	ArchiveProject(ctx context.Context, tx *store.Tx, repositoryID, projectID string) error
	ListPlan(ctx context.Context, tx *store.Tx, repositoryID string) ([]*linkv1.PlanLine, error)
	SetPlanGoal(ctx context.Context, tx *store.Tx, repositoryID string, request *linkv1.SetPlanGoalRequest) (string, error)
	RemovePlanGoal(ctx context.Context, tx *store.Tx, repositoryID, goalID string) error
}

// SetRepositories installs the Projects and Agents parts for the repository agent's tools. Call it
// once, before the server serves. Without it, those tools answer that they are not installed.
func (p *Part) SetRepositories(repositories Repositories) {
	parts := p.parts()
	parts.repositories = repositories
	p.workers = parts
}

// NewRepositories adapts the Projects and Agents parts to Repositories.
func NewRepositories(projectService *projects.Service, agentService *agents.Service) Repositories {
	return serviceRepositories{projects: projectService, agents: agentService}
}

// repositoryTool reports whether the call names a tool of the repository agent.
func repositoryTool(req *linkv1.CallToolRequest) bool {
	switch req.GetTool().(type) {
	case *linkv1.CallToolRequest_StartProject, *linkv1.CallToolRequest_ListProjects, *linkv1.CallToolRequest_ReadProject,
		*linkv1.CallToolRequest_MessageProject, *linkv1.CallToolRequest_StopProject, *linkv1.CallToolRequest_MergeProject,
		*linkv1.CallToolRequest_ArchiveProject, *linkv1.CallToolRequest_ListPlan, *linkv1.CallToolRequest_SetPlanGoal,
		*linkv1.CallToolRequest_RemovePlanGoal, *linkv1.CallToolRequest_ProposeModels:
		return true
	default:
		return false
	}
}

// repositoryAgent is the caller of a repository agent's tool, as its record holds it.
type repositoryAgent struct {
	id, repositoryID, projectID string
	permission                  webv1.PermissionLevel
}

// The canonical repository agent and its chats share the repository's tools.
// The caller must be working on the machine in the repository's own project.
func checkRepositoryAgent(ctx context.Context, tx *store.Tx, machineID, agentID string) (repositoryAgent, error) {
	var role, state, kind string
	var archived bool
	caller := repositoryAgent{id: agentID}
	err := tx.QueryRow(ctx, `
SELECT a.role, a.state, p.repository_id, coalesce(p.kind, ''), p.archived, p.id
FROM agents a JOIN projects p ON p.id = a.project_id
WHERE a.id = $1 AND a.machine_id = $2`, agentID, machineID).
		Scan(&role, &state, &caller.repositoryID, &kind, &archived, &caller.projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return repositoryAgent{}, errNotARepositoryAgent
	}
	if err != nil {
		return repositoryAgent{}, err
	}
	if (role != "lead" && role != "repository_chat") || kind != "repository" || archived {
		return repositoryAgent{}, errNotARepositoryAgent
	}
	if role == "repository_chat" {
		if _, err := agents.CheckToolAgent(ctx, tx, machineID, agentID); err != nil {
			return repositoryAgent{}, err
		}
	}
	if state != "working" {
		return repositoryAgent{}, errRepositoryAgentNotWorking
	}
	// The caller's level is its effective level, which counts a lowering that waits to be
	// applied, as for a lead that starts a worker.
	if caller.permission, err = agents.EffectiveLevel(ctx, tx, agentID); err != nil {
		return repositoryAgent{}, err
	}
	return caller, nil
}

// runRepository answers a tool of the repository agent. A refusal of the Projects part becomes the
// reply's refusal.
func (p *Part) runRepository(ctx context.Context, tx *store.Tx, machineID, callerID string, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	if tool := req.GetProposeModels(); tool != nil {
		return proposeModels(ctx, tx, machineID, callerID, tool)
	}
	caller, err := checkRepositoryAgent(ctx, tx, machineID, callerID)
	if err != nil {
		return nil, err
	}
	repositories := p.parts().repositories
	if repositories == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errRepositoriesMissing)
	}
	reply, err := p.repositoryReply(ctx, tx, repositories, machineID, caller, req)
	if kind, sentence, refused := projects.AgentProjectRefusal(err); refused {
		return nil, &agents.WorkerRefusal{Kind: kind, Sentence: sentence}
	}
	return reply, err
}

func (p *Part) repositoryReply(ctx context.Context, tx *store.Tx, repositories Repositories, machineID string,
	caller repositoryAgent, req *linkv1.CallToolRequest) (*linkv1.CallToolResponse, error) {
	repositoryID := caller.repositoryID
	switch tool := req.GetTool().(type) {
	case *linkv1.CallToolRequest_StartProject:
		result, err := startProject(ctx, tx, repositories, machineID, caller, tool.StartProject)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StartProject{StartProject: result}}, nil

	case *linkv1.CallToolRequest_ListProjects:
		list, err := repositories.ListProjects(ctx, tx, repositoryID)
		if err != nil {
			return nil, err
		}
		result := &linkv1.ListProjectsResult{Projects: make([]*linkv1.ProjectSummary, 0, len(list))}
		for _, project := range list {
			result.Projects = append(result.Projects, &linkv1.ProjectSummary{
				ProjectId: project.ID, Name: project.Name, LeadState: storedWorkerState(project.LeadState),
				Branch: project.Branch, MergeState: projectMergeState(project.Merge),
				StartedByCaller: project.StartedBy != nil && *project.StartedBy == caller.id,
			})
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListProjects{ListProjects: result}}, nil

	case *linkv1.CallToolRequest_ReadProject:
		result, err := p.readProject(ctx, tx, repositories, repositoryID, tool.ReadProject.GetProjectId())
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ReadProject{ReadProject: result}}, nil

	case *linkv1.CallToolRequest_MessageProject:
		request := tool.MessageProject
		if !validToolText(request.GetText()) {
			return nil, errProjectMessage
		}
		project, err := repositories.ReadProject(ctx, tx, repositoryID, request.GetProjectId())
		if err != nil {
			return nil, err
		}
		switch {
		case project.MachineID != machineID:
			return nil, errProjectElsewhere
		case project.LeadState == "stopped" || project.LeadState == "failed":
			return nil, errProjectLeadEnded
		}
		delivered, err := repositories.MessageLead(agents.WithModelContinuation(ctx, request.Continuation), tx, machineID, caller.id, project.LeadID, request.GetText())
		if err != nil {
			return nil, err
		}
		delivery := linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_STEERED
		if delivered.Turn == delivered.Item {
			delivery = linkv1.MessageWorkerDelivery_MESSAGE_WORKER_DELIVERY_BEGAN_TURN
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_MessageProject{MessageProject: &linkv1.MessageProjectResult{
			Delivery: delivery, Turn: delivered.Turn,
		}}}, nil

	case *linkv1.CallToolRequest_StopProject:
		// The project must be a work project of the caller's repository, also one the owner started.
		project, err := repositories.ReadProject(ctx, tx, repositoryID, tool.StopProject.GetProjectId())
		if err != nil {
			return nil, err
		}
		if err := repositories.StopProject(ctx, tx, project.ID); err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_StopProject{StopProject: &linkv1.StopProjectResult{}}}, nil

	case *linkv1.CallToolRequest_MergeProject:
		outcome, err := repositories.MergeProject(ctx, tx, repositoryID, tool.MergeProject.GetProjectId(), tool.MergeProject.GetMessage())
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_MergeProject{MergeProject: &linkv1.MergeProjectResult{
			Outcome: outcome,
		}}}, nil

	case *linkv1.CallToolRequest_ArchiveProject:
		if err := repositories.ArchiveProject(ctx, tx, repositoryID, tool.ArchiveProject.GetProjectId()); err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ArchiveProject{ArchiveProject: &linkv1.ArchiveProjectResult{}}}, nil

	case *linkv1.CallToolRequest_ListPlan:
		lines, err := repositories.ListPlan(ctx, tx, repositoryID)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ListPlan{ListPlan: &linkv1.ListPlanResult{Lines: lines}}}, nil

	case *linkv1.CallToolRequest_SetPlanGoal:
		goalID, err := repositories.SetPlanGoal(ctx, tx, repositoryID, tool.SetPlanGoal)
		if err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_SetPlanGoal{SetPlanGoal: &linkv1.SetPlanGoalResult{GoalId: goalID}}}, nil

	case *linkv1.CallToolRequest_RemovePlanGoal:
		if err := repositories.RemovePlanGoal(ctx, tx, repositoryID, tool.RemovePlanGoal.GetGoalId()); err != nil {
			return nil, err
		}
		return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_RemovePlanGoal{RemovePlanGoal: &linkv1.RemovePlanGoalResult{}}}, nil

	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("The call names no tool."))
	}
}

// startProject starts a work project of the caller's repository on the caller's machine. Its lead
// starts with the level of the call, which is at most the caller's, or with automatic review or the
// caller's level when that is narrower. The lead's model and effort are the first of the selection
// registry's choices for a lead that the machine's description offers, unless the call names them.
// Each choice is tried inside a savepoint, so a choice that the machine refuses leaves no trace.
func startProject(ctx context.Context, tx *store.Tx, repositories Repositories, machineID string, caller repositoryAgent,
	request *linkv1.StartProjectRequest) (*linkv1.StartProjectResult, error) {
	if !validToolText(request.GetGoal()) {
		return nil, errProjectGoal
	}
	if request.Harness != "" && !validToolChoice(&request.Harness) || !validToolChoice(request.ModelId) || !validToolChoice(request.EffortId) {
		return nil, errProjectChoice
	}
	if _, known := linkv1.WorkerComplexity_name[int32(request.GetComplexity())]; !known {
		return nil, errProjectComplexity
	}
	permission := min(webv1.PermissionLevel_PERMISSION_LEVEL_AUTOMATIC_REVIEW, caller.permission)
	if request.PermissionLevel != nil {
		permission = webv1.PermissionLevel(request.GetPermissionLevel())
		if _, known := webv1.PermissionLevel_name[int32(permission)]; !known ||
			permission == webv1.PermissionLevel_PERMISSION_LEVEL_UNSPECIFIED || permission > caller.permission {
			return nil, errProjectLevelTooHigh
		}
	}
	start := projects.AgentProjectStart{
		MachineID: machineID, RepositoryID: caller.repositoryID, StartedBy: caller.id,
		Goal: request.GetGoal(), Harness: request.GetHarness(), Permission: permission,
		MergeTarget: request.MergeTarget, PlanGoalID: request.PlanGoalId,
	}
	start.WorkArea = request.WorkArea
	start.UserModelGrantID = request.GetUserModelGrantId()
	if governed, ok := repositories.(interface{ ModelPolicyEnabled() bool }); ok && governed.ModelPolicyEnabled() {
		start.ModelID, start.EffortID = request.ModelId, request.EffortId
		started, err := repositories.StartProject(ctx, tx, start)
		if err != nil {
			return nil, err
		}
		return &linkv1.StartProjectResult{ProjectId: started.ProjectID, Name: started.Name, LeadId: started.LeadID, Branch: started.Branch, ModelId: started.Resolution.GetSelection().GetModelId(), EffortId: started.Resolution.GetSelection().GetEffortId(), ModelResolution: started.Resolution}, nil
	}
	registry, err := selection.ForProject(ctx, tx, caller.projectID)
	if err != nil {
		return nil, err
	}
	candidates := registry.StartCandidates(request.GetHarness(), leadRole, request.GetComplexity(), request.ModelId, request.EffortId)
	for _, candidate := range candidates {
		start.ModelID, start.EffortID = optionalText(candidate.Model), optionalText(candidate.Effort)
		if _, err := tx.Exec(ctx, "SAVEPOINT start_project"); err != nil {
			return nil, err
		}
		started, err := repositories.StartProject(agents.WithSelectedLeadChoice(ctx), tx, start)
		if err == nil {
			if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT start_project"); err != nil {
				return nil, err
			}
			return &linkv1.StartProjectResult{
				ProjectId: started.ProjectID, Name: started.Name, LeadId: started.LeadID, Branch: started.Branch,
				ModelId: candidate.Model, EffortId: candidate.Effort,
			}, nil
		}
		if _, _, refused := projects.AgentProjectRefusal(err); !refused {
			return nil, err
		}
		// A refusal comes before the write fails, so the write goes on without the project's rows.
		if _, rollback := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT start_project"); rollback != nil {
			return nil, rollback
		}
		if !errors.Is(err, projects.ErrLeadChoiceUnavailable) {
			return nil, err
		}
	}
	return nil, errProjectChoice
}

// proposeModels only uses the caller's own project, and only its working project lead can propose.
func proposeModels(ctx context.Context, tx *store.Tx, machineID, agentID string, req *linkv1.ProposeModelsRequest) (*linkv1.CallToolResponse, error) {
	var project, state string
	err := tx.QueryRow(ctx, `
SELECT a.project_id, a.state FROM agents a JOIN projects p ON p.id = a.project_id
WHERE a.id = $1 AND a.machine_id = $2 AND a.role = 'lead'
  AND p.lead_agent_id = a.id AND p.kind IS DISTINCT FROM 'repository' AND NOT p.archived`, agentID, machineID).
		Scan(&project, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_LEAD,
			Sentence: "Only the project's lead can propose its models."}
	}
	if err != nil {
		return nil, err
	}
	if state != "working" {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_WORKING,
			Sentence: "A tool works only during the agent's turn."}
	}
	row := &webv1.ModelRow{Harness: req.GetHarness(), Role: req.GetRole(), Complexity: req.GetComplexity(),
		Choices: []*webv1.ModelChoice{{ModelId: req.GetModelId(), EffortId: req.GetEffortId()}}}
	err = selection.ProposeModelRow(ctx, tx, project, agentID, row)
	if errors.Is(err, selection.ErrModelRow) || errors.Is(err, selection.ErrModelProposalPending) {
		return nil, &agents.WorkerRefusal{Kind: linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, Sentence: err.Error()}
	}
	if err != nil {
		return nil, err
	}
	return &linkv1.CallToolResponse{Result: &linkv1.CallToolResponse_ProposeModels{ProposeModels: &linkv1.ProposeModelsResult{}}}, nil
}

// readProject reads a work project of the caller's repository with its lead and its workers.
func (p *Part) readProject(ctx context.Context, tx *store.Tx, repositories Repositories, repositoryID, projectID string) (*linkv1.ReadProjectResult, error) {
	project, err := repositories.ReadProject(ctx, tx, repositoryID, projectID)
	if err != nil {
		return nil, err
	}
	answer, cut, err := p.workers.LastAnswer(ctx, tx, project.LeadID, lastAnswerLimit)
	if err != nil {
		return nil, err
	}
	workers, err := p.workers.ListWorkers(ctx, tx, project.LeadID)
	if err != nil {
		return nil, err
	}
	result := &linkv1.ReadProjectResult{
		Name: project.Name, LeadState: storedWorkerState(project.LeadState), Branch: project.Branch,
		Folder: project.Folder, MergeTarget: project.MergeTarget, MergeState: projectMergeState(project.Merge),
		LastAnswer: answer, LastAnswerCut: cut, Workers: make([]*linkv1.WorkerSummary, 0, len(workers)),
	}
	if project.LeadActiveTurn != nil && *project.LeadActiveTurn > 0 {
		result.ActiveTurn = proto.Uint64(uint64(*project.LeadActiveTurn))
	}
	if project.LeadState == "failed" {
		reason := ""
		if project.LeadFailure != nil {
			reason = *project.LeadFailure
		}
		result.Failure = proto.String(FailureSentence(reason))
	}
	if merge := project.Merge; merge != nil {
		result.MergeCommit = merge.MergeCommit
		result.ConflictedPaths = merge.GetConflictedPaths()
	}
	for _, worker := range workers {
		result.Workers = append(result.Workers, workerSummary(worker))
	}
	fitWorkerRequests(proto.Size(result), result.Workers, workers)
	return result, nil
}

// storedWorkerState maps an agent's stored state, such as "working", to the state of the tools.
func storedWorkerState(state string) linkv1.WorkerState {
	return workerState(webv1.AgentState(webv1.AgentState_value["AGENT_STATE_"+strings.ToUpper(state)]))
}

// projectMergeState maps a project's merge to the state of the tools, whose values are those of
// the public enum. A project without a merge has none.
func projectMergeState(merge *webv1.ProjectMerge) linkv1.ProjectMergeState {
	state := linkv1.ProjectMergeState(merge.GetState())
	if _, known := linkv1.ProjectMergeState_name[int32(state)]; !known {
		return linkv1.ProjectMergeState_PROJECT_MERGE_STATE_UNSPECIFIED
	}
	return state
}

// validToolText accepts a nonblank goal or message of valid text, without a zero byte, of at most
// 32,768 bytes.
func validToolText(text string) bool {
	return len(text) <= maxToolTextBytes && strings.TrimSpace(text) != "" && utf8.ValidString(text) &&
		!strings.ContainsRune(text, 0)
}

// validToolChoice accepts an absent choice, or a nonempty harness, model or effort of valid text of
// at most 128 bytes.
func validToolChoice(choice *string) bool {
	return choice == nil || (*choice != "" && len(*choice) <= maxToolChoiceBytes && utf8.ValidString(*choice) &&
		!strings.ContainsRune(*choice, 0))
}

// optionalText is nil for an empty identifier, which is the adapter's default.
func optionalText(id string) *string {
	if id == "" {
		return nil
	}
	return proto.String(id)
}

// serviceRepositories adapts the Projects and Agents parts to Repositories.
type serviceRepositories struct {
	projects *projects.Service
	agents   *agents.Service
}

func (r serviceRepositories) StartProject(ctx context.Context, tx *store.Tx, start projects.AgentProjectStart) (projects.AgentProjectStarted, error) {
	return r.projects.StartAgentProject(ctx, tx, start)
}

func (r serviceRepositories) ListProjects(ctx context.Context, tx *store.Tx, repositoryID string) ([]projects.AgentProject, error) {
	return projects.AgentProjects(ctx, tx, repositoryID)
}

func (r serviceRepositories) ReadProject(ctx context.Context, tx *store.Tx, repositoryID, projectID string) (projects.AgentProject, error) {
	return projects.AgentProjectOf(ctx, tx, repositoryID, projectID)
}

// MessageLead delivers the repository agent's message to a project's lead on the caller's machine,
// as DeliverMessage does, with the origin that names the repository agent. The call arrived on the
// machine's current link, so the machine is connected, and Link's write holds its lock.
func (r serviceRepositories) MessageLead(ctx context.Context, tx *store.Tx, machineID, callerID, leadID, text string) (agents.DeliveredMessage, error) {
	origin := agents.MessageOrigin{Kind: webv1.MessageOrigin_MESSAGE_ORIGIN_AGENT, AgentID: callerID, Binding: agents.ModelContinuation(ctx)}
	delivered, err := r.agents.DeliverMessage(ctx, tx, machineID, leadID, origin, text)
	if agents.CannotReceive(err) {
		return agents.DeliveredMessage{}, errProjectLeadBusy
	}
	return delivered, err
}

func (r serviceRepositories) StopProject(ctx context.Context, tx *store.Tx, projectID string) error {
	return r.agents.StopProject(ctx, tx, projectID)
}

func (r serviceRepositories) MergeProject(ctx context.Context, tx *store.Tx, repositoryID, projectID, message string) (linkv1.MergeProjectOutcome, error) {
	return r.projects.RequestMerge(ctx, tx, repositoryID, projectID, message)
}

func (r serviceRepositories) ArchiveProject(ctx context.Context, tx *store.Tx, repositoryID, projectID string) error {
	return r.projects.ArchiveAgentProject(ctx, tx, repositoryID, projectID)
}

func (r serviceRepositories) ListPlan(ctx context.Context, tx *store.Tx, repositoryID string) ([]*linkv1.PlanLine, error) {
	return r.projects.ListPlan(ctx, tx, repositoryID)
}

func (r serviceRepositories) SetPlanGoal(ctx context.Context, tx *store.Tx, repositoryID string, request *linkv1.SetPlanGoalRequest) (string, error) {
	return r.projects.SetPlanGoal(ctx, tx, repositoryID, request)
}

func (r serviceRepositories) RemovePlanGoal(ctx context.Context, tx *store.Tx, repositoryID, goalID string) error {
	return r.projects.RemovePlanGoal(ctx, tx, repositoryID, goalID)
}

func (r serviceRepositories) ModelPolicyEnabled() bool { return r.agents.ModelPolicyEnabled() }
