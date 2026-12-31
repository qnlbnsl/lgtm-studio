package projects

import (
	"context"
	"encoding/json"
	"errors"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/watch"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

const projectSelect = `
SELECT id, repository_id, folder_id, machine_id, lead_agent_id, name, goal, branch, code,
    kind, coalesce(merge_target, ''), archived, started_by_agent_id, plan_goal_id, read_only_folders, removed_machine_name,
    CASE WHEN archived THEN (
        SELECT r.name FROM repositories r WHERE r.id = projects.repository_id AND r.removed
            AND (NOT r.tracked OR projects.kind IS DISTINCT FROM 'repository')
    ) END,
    coalesce(import_request_id,''),import_deliverables,
    new_agents_machine_id, lead_may_plan, lead_may_plan_granted, lead_may_start, lead_may_start_granted,
    coalesce((SELECT r.scratch FROM repositories r WHERE r.id = projects.repository_id), false),
    coalesce((SELECT w.workflow_id FROM workflow_runs w WHERE w.project_id = projects.id AND w.parent_run_id IS NULL ORDER BY w.number DESC LIMIT 1), ''),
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
		if err := attachPauseAndStall(ctx, tx, p); err != nil {
			return nil, err
		}
		if p.Run, err = workflow.ProjectRun(ctx, tx, p.Id); err != nil {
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
		err = attachPauseAndStall(ctx, tx, project)
	}
	if err == nil {
		project.Run, err = workflow.ProjectRun(ctx, tx, id)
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
	if err := row.Scan(append([]any{&project.Id, &project.RepositoryId, &project.FolderId, &project.RunnerId,
		&project.LeadAgentId, &project.Name, &project.Goal, &project.Branch, &project.Code,
		&kind, &project.MergeTarget, &project.Archived, &project.StartedByAgentId, &project.PlanGoalId,
		&project.ReadOnlyFolders, &project.RemovedMachineName, &project.RemovedRepositoryName,
		&project.ImportRequestId, &deliverables,
		&lead.machine, &lead.plan, &lead.planGranted, &lead.start, &lead.startGranted, &project.WithoutRepository, &project.WorkflowId},
		settings.targets()...)...); err != nil {
		return nil, err
	}
	// The row and the folder of a project without a repository stay inside the server.
	if project.WithoutRepository {
		project.RepositoryId, project.FolderId = "", ""
	}
	// The settings of a project of sprint B, with the machine for new agents and the grants of the
	// leads of sprint I. Stage 2, part 9. A deleted project is in no list.
	if kind != nil && *kind == projectKindImport {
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
	if p.Kind != webv1.ProjectKind_PROJECT_KIND_IMPORT {
		return nil
	}
	var status int32
	if err := tx.QueryRow(ctx, `SELECT import_status, import_end_requested, import_finalized, coalesce((SELECT base_branch FROM import_local_delivery WHERE project_id=$1),''),
    coalesce((SELECT repository FROM import_github_delivery WHERE project_id=$1),'') FROM projects WHERE id=$1`, p.Id).Scan(&status, &p.ImportEndRequested, &p.ImportFinalized, &p.LocalImportBase, &p.ImportGithubRepository); err != nil {
		return err
	}
	p.ImportStatus = webv1.ImportStatus(status)
	scope, err := importscope.Scope(ctx, tx, p.Id)
	if err != nil {
		return err
	}
	p.ImportScopeReady = scope.Ready()
	discovery, err := importscope.ReadDiscovery(ctx, tx, p.Id)
	if err != nil {
		return err
	}
	p.ImportDiscoverySettled = discovery.Settled
	rows, err := tx.Query(ctx, "SELECT part,state,worker_id,detail,job_id,single_product,waived FROM import_discovery WHERE project_id=$1 ORDER BY part", p.Id)
	if err != nil {
		return err
	}
	p.ImportDiscovery, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.ImportDiscoveryPart, error) {
		part := new(webv1.ImportDiscoveryPart)
		return part, row.Scan(&part.Part, &part.State, &part.WorkerId, &part.Detail, &part.JobId, &part.SingleProduct, &part.Waived)
	})
	if err != nil {
		return err
	}
	// import_choices points to the replacement request after a cancellation. The
	// general request snapshot can lose even the newest answer of an old project.
	rows, err = tx.Query(ctx, `SELECT c.kind, r.outcome, CASE WHEN c.kind='products' THEN r.body END
 FROM import_choices c JOIN requests r ON r.project_id=c.project_id AND r.id=c.request_id
 WHERE c.project_id=$1 ORDER BY c.kind`, p.Id)
	if err != nil {
		return err
	}
	p.ImportChoices, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*webv1.ImportScopeChoice, error) {
		var kind string
		var outcome int16
		var body []byte
		if err := row.Scan(&kind, &outcome, &body); err != nil {
			return nil, err
		}
		return importScopeChoice(kind, webv1.RequestOutcome(outcome), body)
	})
	return err
}

func importScopeChoice(kind string, outcome webv1.RequestOutcome, body []byte) (*webv1.ImportScopeChoice, error) {
	choice := &webv1.ImportScopeChoice{Kind: kind, Answered: outcome == webv1.RequestOutcome_REQUEST_OUTCOME_ANSWERED}
	if kind == "products" {
		var form webv1.QuestionAsked
		if err := proto.Unmarshal(body, &form); err != nil {
			return nil, err
		}
		for _, question := range form.Questions {
			for _, option := range question.Options {
				choice.ProductLabels = append(choice.ProductLabels, option.Label)
			}
		}
	}
	return choice, nil
}
