package projects

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/selection"
)

// The Projects side of the repository agent's tools, from stage 1, part 5. The Teams part calls
// these functions in Link's write of a tool call, which holds the lock of the caller's machine,
// after it checked that the caller is the working repository agent or one of its active chats.

// maxAgentProjectsListed is the most projects that AgentProjects returns.
const maxAgentProjectsListed = 256

var (
	// ErrAgentProjectUnknown refuses a project that does not exist, or that is not a work or import project
	// of the caller's repository.
	ErrAgentProjectUnknown = store.NewDomainError("The project does not exist, or it is not a project of this repository.")
	errAgentProjectBranch  = store.NewDomainError("The merge target breaks Git's rules for a branch name or is longer than 255 bytes.")
)

// AgentProjectStart is a work project that the repository agent starts with the tool start_project.
type AgentProjectStart struct {
	// MachineID is the caller's machine, where the project runs. RepositoryID is the caller's
	// repository, and StartedBy is the caller.
	MachineID, RepositoryID, StartedBy string
	Goal, Harness                      string
	WorkArea                           webv1.ModelWorkArea
	// ModelID and EffortID are absent for the adapter's default.
	ModelID, EffortID *string
	Permission        webv1.PermissionLevel
	// MergeTarget is absent for the repository's main branch. PlanGoalID is absent without a line.
	MergeTarget, PlanGoalID *string
}

// AgentProjectStarted names the project that StartAgentProject stored and its lead.
type AgentProjectStarted struct {
	ProjectID, Name, LeadID, Branch string
	Resolution                      *webv1.ModelResolution
}

// StartAgentProject stores a work project of the repository and its lead's start, as CreateProject
// does for the owner. The project records the caller for list_projects. Its lead reports to
// the repository agent even after the calling chat retires. The lead's worktree is made from
// the main checkout on the caller's machine. AgentProjectRefusal maps any rule the request breaks.
func (s *Service) StartAgentProject(ctx context.Context, tx *store.Tx, start AgentProjectStart) (AgentProjectStarted, error) {
	if start.MergeTarget != nil && !validBranchName(*start.MergeTarget) {
		return AgentProjectStarted{}, errAgentProjectBranch
	}
	if start.PlanGoalID != nil && !projectID.MatchString(*start.PlanGoalID) {
		return AgentProjectStarted{}, ErrUnknownPlanGoal
	}
	permission := start.Permission
	msg := &webv1.CreateProjectRequest{
		RunnerId: start.MachineID, RepositoryId: start.RepositoryID, Goal: start.Goal, Harness: start.Harness,
		ModelId: start.ModelID, EffortId: start.EffortID, PermissionLevel: &permission,
		Kind: webv1.ProjectKind_PROJECT_KIND_WORK, MergeTarget: start.MergeTarget, PlanGoalId: start.PlanGoalID,
	}
	msg.WorkArea = start.WorkArea
	ctx = context.WithValue(ctx, agentProjectStartKey{}, start)
	reply, err := s.startProject(ctx, tx, msg, permission)
	if errors.Is(err, errProjectStartNotReady) {
		// The start gate opens again shortly, and the runner tries the call again.
		return AgentProjectStarted{}, link.ErrAgentStartsNotReady
	}
	if err != nil {
		return AgentProjectStarted{}, err
	}
	var created webv1.CreateProjectResponse
	if err := proto.Unmarshal(reply, &created); err != nil {
		return AgentProjectStarted{}, err
	}
	started := AgentProjectStarted{ProjectID: created.GetProjectId(), LeadID: created.GetLeadAgentId(), Resolution: created.ModelResolution}
	if err := tx.QueryRow(ctx, `
UPDATE projects SET started_by_agent_id = $2 WHERE id = $1 RETURNING name, branch`,
		started.ProjectID, start.StartedBy).Scan(&started.Name, &started.Branch); err != nil {
		return AgentProjectStarted{}, err
	}
	// Resolve the parent from the caller's own repository project in the same write.
	tag, err := tx.Exec(ctx, `
UPDATE agents AS child SET started_by_agent_id = p.lead_agent_id
FROM agents AS caller JOIN projects AS p ON p.id = caller.project_id
WHERE child.id = $1 AND caller.id = $2 AND p.repository_id = $3 AND p.machine_id = $4
    AND p.kind = 'repository' AND NOT p.archived AND NOT p.deleted`,
		started.LeadID, start.StartedBy, start.RepositoryID, start.MachineID)
	if err != nil {
		return AgentProjectStarted{}, err
	}
	if tag.RowsAffected() != 1 {
		return AgentProjectStarted{}, errors.New("The project lead has no repository agent.")
	}
	return started, nil
}

// AgentProject is a work or import project as the repository agent's tools read it, with its lead.
type AgentProject struct {
	ID, Name, MachineID, LeadID string
	Archived                    bool
	// Branch and MergeTarget are empty for a project from before stage 1.
	Branch, MergeTarget string
	// StartedBy identifies the repository agent or chat that called start_project.
	StartedBy *string
	// LeadState is the lead's stored state, such as "working".
	LeadState string
	// LeadActiveTurn is present while the lead's turn is active.
	LeadActiveTurn *int64
	// LeadFailure is the stored failure reason of a failed lead.
	LeadFailure *string
	// Folder is the lead's worktree, or the project's folder for a lead without one. It is empty
	// when the lead's worktree was removed.
	Folder string
	// Merge is the project's merge, or nil when no merge was asked.
	Merge *webv1.ProjectMerge
}

const agentProjectSelect = `
SELECT p.id, p.name, p.machine_id, p.lead_agent_id, coalesce(p.branch, ''), coalesce(p.merge_target, ''),
    p.started_by_agent_id, CASE WHEN a.failure_reason = 'paused' THEN 'stopped' ELSE a.state END, a.active_turn, CASE WHEN a.failure_reason <> 'paused' THEN a.failure_reason END,
    CASE WHEN a.branch IS NOT NULL THEN coalesce(a.worktree_path, '') ELSE coalesce(f.resolved_path, '') END, p.archived
FROM projects p
JOIN agents a ON a.id = p.lead_agent_id
LEFT JOIN repository_folders f ON f.id = p.folder_id AND f.machine_id = p.machine_id AND f.repository_id = p.repository_id
WHERE p.repository_id = $1 AND p.kind IS DISTINCT FROM 'repository' AND NOT p.deleted`

func scanAgentProject(row pgx.Row) (AgentProject, error) {
	var project AgentProject
	err := row.Scan(&project.ID, &project.Name, &project.MachineID, &project.LeadID, &project.Branch, &project.MergeTarget,
		&project.StartedBy, &project.LeadState, &project.LeadActiveTurn, &project.LeadFailure, &project.Folder, &project.Archived)
	return project, err
}

// AgentProjects reads up to 256 work and import projects in creation order.
// Archived projects are included only on request, even if their checkout is gone.
func AgentProjects(ctx context.Context, q machines.Querier, repositoryID string, includeArchived bool) ([]AgentProject, error) {
	rows, err := q.Query(ctx, agentProjectSelect+" AND ($2 OR NOT p.archived) ORDER BY p.id LIMIT $3", repositoryID, includeArchived, maxAgentProjectsListed)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (AgentProject, error) { return scanAgentProject(row) })
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].Merge, err = ProjectMergeOf(ctx, q, list[i].ID); err != nil {
			return nil, err
		}
	}
	return list, nil
}

// AgentProjectOf reads one work or import project of the repository with its merge, archived or not. A
// project that does not exist, or that is not a work or import project of the repository, returns
// ErrAgentProjectUnknown.
func AgentProjectOf(ctx context.Context, q machines.Querier, repositoryID, id string) (AgentProject, error) {
	if !projectID.MatchString(id) {
		return AgentProject{}, ErrAgentProjectUnknown
	}
	project, err := scanAgentProject(q.QueryRow(ctx, agentProjectSelect+" AND p.id = $2", repositoryID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentProject{}, ErrAgentProjectUnknown
	}
	if err != nil {
		return AgentProject{}, err
	}
	project.Merge, err = ProjectMergeOf(ctx, q, id)
	return project, err
}

// Check the project itself. A stopped lead may no longer have a working checkout.
func checkAgentProject(ctx context.Context, tx *store.Tx, repositoryID, id string) error {
	if !projectID.MatchString(id) {
		return ErrAgentProjectUnknown
	}
	var found bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects WHERE id=$1 AND repository_id=$2
 AND kind IS DISTINCT FROM 'repository' AND NOT deleted)`, id, repositoryID).Scan(&found); err != nil {
		return err
	}
	if !found {
		return ErrAgentProjectUnknown
	}
	return nil
}

// ArchiveAgentProject archives a work or import project of the repository whose agents are all final, as
// ArchiveProject does for the owner. A project of another repository, or the repository's own
// project, returns ErrAgentProjectUnknown.
func (s *Service) ArchiveAgentProject(ctx context.Context, tx *store.Tx, repositoryID, id string) error {
	if err := checkAgentProject(ctx, tx, repositoryID, id); err != nil {
		return err
	}
	_, err := s.archiveProject(ctx, tx, id)
	return err
}

// RestoreAgentProject applies the owner's restore rules within the caller's repository.
func (s *Service) RestoreAgentProject(ctx context.Context, tx *store.Tx, repositoryID, id string) error {
	if err := checkAgentProject(ctx, tx, repositoryID, id); err != nil {
		return err
	}
	_, err := s.restoreProject(ctx, tx, id)
	return err
}

// DeleteAgentProject applies the owner's delete rules within the caller's repository.
func (s *Service) DeleteAgentProject(ctx context.Context, tx *store.Tx, repositoryID, id string) error {
	if err := checkAgentProject(ctx, tx, repositoryID, id); err != nil {
		return err
	}
	_, err := s.deleteProject(ctx, tx, id)
	return err
}

// AgentProjectRefusal maps a refusal of the Projects part to the fixed refusal of a tool, with its
// sentence. It returns false for an error that is no refusal.
func AgentProjectRefusal(err error) (linkv1.ToolRefusalKind, string, bool) {
	refusals := []struct {
		err  error
		kind linkv1.ToolRefusalKind
	}{
		{ErrAgentProjectUnknown, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT},
		{errProjectMissing, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT},
		{errProjectRepositoryKind, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT},
		{ErrMergeUnknownProject, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PROJECT},
		{errProjectAgentsNotStopped, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PROJECT_LIVING},
		{errProjectNotArchived, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errImportFolderRemoved, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errProjectRepositoryRemoved, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errImportProjectLive, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errProjectMergeOpen, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{ErrMergeUnavailable, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MERGE_UNAVAILABLE},
		{ErrMergeMessageInvalid, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{ErrPlanFull, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PLAN_FULL},
		{ErrUnknownPlanGoal, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNKNOWN_PLAN_GOAL},
		{ErrPlanGoalInvalid, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{ErrProjectPromptTooLong, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST},
		{errAgentProjectBranch, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_BRANCH_INVALID},
		{errProjectAgentLimit, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MACHINE_FULL},
		{errProjectHarnessUnsupported, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE},
		{ErrLeadChoiceUnavailable, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE},
		{selection.ErrLevelNotOffered, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_CHOICE_UNAVAILABLE},
		{errProjectFolderUnusable, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errProjectFolderHeld, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errProjectRepositoryMissing, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
		{errFolderMachineUnavailable, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER},
	}
	// A machine without working isolation runs no agent. Stage 2, part 12.
	if isIsolationUnavailable(err) {
		return linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_OTHER, err.Error(), true
	}
	for _, refusal := range refusals {
		if errors.Is(err, refusal.err) {
			return refusal.kind, refusal.err.Error(), true
		}
	}
	return linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_UNSPECIFIED, "", false
}

type agentProjectStartKey struct{}

// AgentStart identifies an internal repository-agent start, which carries no user identity.
func AgentStart(ctx context.Context) (AgentProjectStart, bool) {
	r, ok := ctx.Value(agentProjectStartKey{}).(AgentProjectStart)
	return r, ok
}
