package projects

import (
	"context"
	"encoding/json"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
)

const projectSelect = `
SELECT id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch, code,
    kind, coalesce(merge_target, ''), archived, started_by_agent_id, plan_goal_id, read_only_folders, removed_machine_name,
    CASE WHEN archived AND folder_id = '' THEN (
        SELECT r.name FROM repositories r WHERE r.id = projects.repository_id AND r.removed AND NOT r.tracked
    ) END,
    coalesce(import_source_agent_id,''),coalesce(import_request_id,''),import_deliverables,
    new_agents_machine_id, lead_may_plan, lead_may_plan_granted, lead_may_start, lead_may_start_granted,
    ` + projectSettingsColumns + `
FROM (SELECT * FROM projects WHERE NOT deleted) AS projects`

// WatchProjects streams the project snapshot and subsequent changes for a live session.
func (s *Service) WatchProjects(
	ctx context.Context,
	_ *connect.Request[webv1.WatchProjectsRequest],
	stream *connect.ServerStream[webv1.WatchProjectsResponse],
) error {
	source := watch.Source[*webv1.Project]{
		Topic:      "projects",
		RefreshKey: projectsRefreshKey,
		Snapshot:   listProjects,
		Load:       loadProject,
	}
	return serveProjectWatch(ctx, s, source, func(message watch.Message[*webv1.Project]) error {
		response := &webv1.WatchProjectsResponse{
			Position: &webv1.FeedPosition{Value: uint64(message.Position)},
		}
		switch {
		case message.Snapshot != nil:
			response.Change = &webv1.WatchProjectsResponse_All{All: &webv1.ProjectList{Projects: message.Snapshot.Records}}
		case message.Saved != nil:
			response.Change = &webv1.WatchProjectsResponse_Saved{Saved: *message.Saved}
		default:
			response.Change = &webv1.WatchProjectsResponse_RemovedId{RemovedId: message.RemovedKey}
		}
		return stream.Send(response)
	})
}

func listProjects(ctx context.Context, tx *store.ReadTx) ([]*webv1.Project, error) {
	rows, err := tx.Query(ctx, projectSelect+" ORDER BY id")
	if err != nil {
		return nil, err
	}
	projects, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.Project, error) {
		return scanProject(row)
	})
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		if err := attachDiscovery(ctx, tx, p); err != nil {
			return nil, err
		}
		if err := attachModelRevision(ctx, tx, p); err != nil {
			return nil, err
		}
	}
	// Stage 1, part 5: each project carries its merge.
	return projects, attachProjectMerges(ctx, tx, projects)
}

func loadProject(ctx context.Context, tx *store.ReadTx, id string) (*webv1.Project, bool, error) {
	project, err := scanProject(tx.QueryRow(ctx, projectSelect+" WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err == nil {
		err = attachModelRevision(ctx, tx, project)
	}
	if err == nil {
		err = attachDiscovery(ctx, tx, project)
	}
	if err == nil {
		err = withProjectMerge(ctx, tx, project)
	}
	return project, err == nil, err
}

func scanProject(row pgx.Row) (*webv1.Project, error) {
	var project webv1.Project
	var kind *string
	var deliverables string
	var lead leadSettingsRow
	var settings settingsRow
	if err := row.Scan(append([]any{&project.Id, &project.RepositoryId, &project.FolderId, &project.ClientId,
		&project.LeadAgentId, &project.Name, &project.Goal, &project.Branch, &project.Code,
		&kind, &project.MergeTarget, &project.Archived, &project.StartedByAgentId, &project.PlanGoalId,
		&project.ReadOnlyFolders, &project.RemovedMachineName, &project.RemovedRepositoryName,
		&project.ImportSourceAgentId, &project.ImportRequestId, &deliverables,
		&lead.machine, &lead.plan, &lead.planGranted, &lead.start, &lead.startGranted},
		settings.targets()...)...); err != nil {
		return nil, err
	}
	// The settings of a project of sprint B, with the machine for new agents and the grants of the
	// leads of sprint I. Stage 2, part 9. A deleted project is in no list.
	if project.ImportRequestId != "" {
		if err := json.Unmarshal([]byte(deliverables), &project.ImportDeliverables); err != nil {
			return nil, err
		}
	}
	project.Settings = projectSettings(settings, lead)
	// A project without read-only folders carries none. Stage 2, part 12.
	if len(project.ReadOnlyFolders) == 0 {
		project.ReadOnlyFolders = nil
	}
	// A project from before stage 1 has no kind.
	switch {
	case kind == nil:
	case *kind == projectKindWork:
		project.Kind = webv1.ProjectKind_PROJECT_KIND_WORK
	case *kind == projectKindRepository:
		project.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	case *kind == projectKindImport:
		project.Kind = webv1.ProjectKind_PROJECT_KIND_IMPORT
	}
	return &project, nil
}

func attachDiscovery(ctx context.Context, tx *store.ReadTx, p *webv1.Project) error {
	if p.ImportRequestId == "" || p.ImportSourceAgentId != "" {
		return nil
	}
	if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT base_branch FROM import_local_delivery WHERE project_id=$1),''),
    coalesce((SELECT repository FROM import_github_delivery WHERE project_id=$1),'')`, p.Id).Scan(&p.LocalImportBase, &p.ImportGithubRepository); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT part,state,worker_id,detail,job_id,single_product FROM import_discovery WHERE project_id=$1 ORDER BY part", p.Id)
	if err != nil {
		return err
	}
	p.ImportDiscovery, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.ImportDiscoveryPart, error) {
		part := new(webv1.ImportDiscoveryPart)
		return part, row.Scan(&part.Part, &part.State, &part.WorkerId, &part.Detail, &part.JobId, &part.SingleProduct)
	})
	return err
}
