package architecture

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type ImportModels interface {
	ImportArchitecture(context.Context, *store.Tx, string, string) (*lgtmv1.ModelResolution, error)
}

type ImportNotices interface {
	SendNotice(context.Context, *store.Tx, string, string, string, string) error
}

func importHead(ctx context.Context, q querier, job string) (string, error) {
	var head string
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT p.import_start_commit FROM import_discovery d
 JOIN projects p ON p.id=d.project_id WHERE d.part='architecture' AND d.job_id=$1),'')`, job).Scan(&head)
	return head, err
}

func matchesImport(head string, scan *link.ArchitectureScan) bool {
	return head == "" || (scan.GetRevision() == head && !scan.GetDirty() && len(scan.GetDirtyPaths()) == 0)
}

func reusableImportGraph(g graphRow, head string) bool {
	if head == "" || g.revision != head || !g.hasPlan || !g.hasScan || !g.agentReviewed {
		return false
	}
	var info lgtmv1.ArchitectureGraphInfo
	return proto.Unmarshal(g.info, &info) == nil && info.Revision == head && !info.Dirty && info.DirtyFiles == 0
}

// The saved assignment survives server restarts. Only a project created by
// StartImport has one. Ordinary clones and existing projects never start jobs.
func (s *Service) reconcileImports(ctx context.Context) error {
	var projects []string
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT d.project_id FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=p.lead_agent_id
 LEFT JOIN architecture_jobs j ON j.id=d.job_id
 WHERE d.part='architecture' AND NOT p.archived AND NOT p.deleted AND
 ((d.state='pending' AND a.worktree_path IS NOT NULL AND a.state IN ('working','idle'))
 OR (d.state='working' AND (j.id IS NULL OR j.state<>1)))`)
		if err != nil {
			return err
		}
		projects, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	if err != nil {
		return err
	}
	var first error
	for _, project := range projects {
		err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return s.reconcileImport(ctx, tx, project) })
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

func (s *Service) reconcileImport(ctx context.Context, tx *store.Tx, project string) error {
	var repoID, folderID, machine, lead, head, path, state, id, phase, leadState string
	err := tx.QueryRow(ctx, `SELECT p.repository_id,p.folder_id,p.machine_id,p.lead_agent_id,p.import_start_commit,
 coalesce(a.worktree_path,''),d.state,d.job_id,ps.phase_id,a.state FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=p.lead_agent_id
 JOIN project_stages ps ON ps.project_id=p.id
 WHERE d.project_id=$1 AND d.part='architecture' AND d.state IN ('pending','working')
 AND p.import_start_commit IS NOT NULL AND NOT p.archived AND NOT p.deleted FOR UPDATE`, project).Scan(&repoID, &folderID, &machine, &lead, &head, &path, &state, &id, &phase, &leadState)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	save := func(next, detail string) error {
		if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state=$2,detail=$3,job_id=$4 WHERE project_id=$1 AND part='architecture'`, project, next, detail, id); err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil {
			return err
		}
		if next != "working" && phase == "define" && s.importNotices != nil && (leadState == "working" || leadState == "idle") {
			return s.importNotices.SendNotice(ctx, tx, machine, lead, lead, "Architecture discovery: "+detail+" Continue the other assignments. Do not repeat this analysis.")
		}
		return nil
	}
	if state == "working" {
		var status int
		err := tx.QueryRow(ctx, "SELECT state FROM architecture_jobs WHERE id=$1 AND repository_id=$2", id, repoID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return save("interrupted", "The analysis is no longer available.")
		}
		if err != nil {
			return err
		}
		switch lgtmv1.ArchitectureJobState(status) {
		case lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING:
			return nil
		case lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED:
			return save("interrupted", "The analysis was cancelled.")
		case lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED:
			g, ok, err := newestGraph(ctx, tx, repoID)
			if err != nil {
				return err
			}
			if ok && reusableImportGraph(g, head) {
				return save("mapped", "The Architecture agent submitted boundaries for the starting commit.")
			}
			return save("partial", "No reviewed boundaries are available for this commit.")
		default:
			j, err := readJob(ctx, tx, id, false)
			if err != nil {
				return err
			}
			return save("failed", j.failureSentence)
		}
	}
	if phase != "define" {
		return save("interrupted", "Discovery ended before a map could start.")
	}
	if path == "" || head == "" || (leadState != "working" && leadState != "idle") || !s.online(machine) {
		return nil
	}
	repo, err := lockRepo(ctx, tx, repoID)
	if err != nil {
		return err
	}
	g, exists, err := newestGraph(ctx, tx, repoID)
	if err != nil {
		return err
	}
	if exists && reusableImportGraph(g, head) {
		id = g.jobID
		return save("reused", "Reused the reviewed map of the starting commit.")
	}
	if _, running, err := runningJob(ctx, tx, repoID); err != nil || running {
		return err
	}
	if err = s.checkAvailable(ctx, tx, repo); errors.Is(err, errAnswering) {
		return nil
	} else if err != nil {
		return err
	}
	place, err := readFolder(ctx, tx, repoID, folderID)
	if err != nil {
		return err
	}
	if place.machineID != machine || path == place.path {
		return save("blocked", "The isolated import checkout is unavailable.")
	}
	choice, err := s.importModels.ImportArchitecture(ctx, tx, project, machine)
	if err != nil {
		return err
	}
	selection, placement := choice.GetSelection(), choice.GetPlacement()
	if selection == nil || placement.GetMachineId() != machine || placement.GetSignInId() == "" {
		return save("blocked", "No signed-in planning model is available on the import machine.")
	}
	id, err = store.NewID()
	if err != nil {
		return err
	}
	now := s.now()
	lease := now.Add(s.limits.Lease)
	job := jobRow{id: id, repositoryID: repoID, folderID: folderID, machineID: machine, machineName: place.machineName, checkoutPath: path,
		state: lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING, stage: lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING,
		useAgent: true, harness: selection.GetHarness(), signInID: placement.GetSignInId(), modelID: selection.GetModelId(), effortID: selection.GetEffortId(),
		activity: activityAsking, startedAt: now, updatedAt: now, owner: s.instance, leaseUntil: &lease}
	if err = s.queueJob(ctx, tx, job); err != nil {
		return err
	}
	return save("working", "")
}
