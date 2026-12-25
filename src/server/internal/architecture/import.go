package architecture

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

type ImportModels interface {
	ImportArchitecture(context.Context, *store.Tx, string, string) (*lgtmv1.ModelResolution, error)
}

type ImportNotices interface {
	ArchitectureReady(context.Context, *store.Tx, string) error
	// DiscoveryDecided tells the lead that the owner wants another try of a part of the discovery, or
	// goes on without it.
	DiscoveryDecided(ctx context.Context, tx *store.Tx, project, part string, retry bool) error
}

func importHead(ctx context.Context, q querier, job string) (string, error) {
	var head string
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT coalesce(nullif(p.import_checked_commit,''),p.import_start_commit) FROM import_discovery d
 JOIN projects p ON p.id=d.project_id WHERE d.part='architecture' AND d.job_id=$1),'')`, job).Scan(&head)
	return head, err
}

// jobOfImport reports whether a job is the analysis of an import. Such a job never waits for the
// notes of changed cards.
func (s *Service) jobOfImport(ctx context.Context, jobID string) (bool, error) {
	if s.importModels == nil {
		return false, nil
	}
	var imported bool
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM import_discovery WHERE part = 'architecture' AND job_id = $1)`, jobID).Scan(&imported)
	})
	return imported, err
}

func matchesImport(head string, scan *link.ArchitectureScan) bool {
	return head == "" || (scan.GetRevision() == head && !scan.GetDirty() && len(scan.GetDirtyPaths()) == 0)
}

// reusableImportGraph says whether a graph completes the Architecture part of an import. Only a
// complete analysis of the import's starting commit counts: a folder map after a failed agent, a
// scan without an agent, a partial analysis, a graph of another revision or of a dirty checkout
// never do. A planned blueprint is never a graph that newestGraph returns.
func reusableImportGraph(g graphRow, head string) bool {
	if head == "" || g.revision != head || !g.hasPlan || !g.hasScan || !g.agentReviewed ||
		g.analysis != lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_COMPLETE {
		return false
	}
	var info lgtmv1.ArchitectureGraphInfo
	return proto.Unmarshal(g.info, &info) == nil && info.Revision == head && !info.Dirty && info.DirtyFiles == 0
}

// importJobOutcome judges a succeeded job of an import by the graph that this job saved. The
// newest graph of the repository is not the evidence: a manual analysis that ended later, complete
// or not, neither completes nor spoils the import. It returns "mapped" or "partial" and a sentence.
func importJobOutcome(ctx context.Context, q querier, jobID, head string) (string, string, error) {
	j, err := readJob(ctx, q, jobID, false)
	if err != nil {
		return "", "", err
	}
	if j.graphID == "" {
		return "partial", "The analysis saved no map.", nil
	}
	g, err := readGraph(ctx, q, j.graphID)
	if errors.Is(err, errNoGraph) {
		return "partial", "The map of the analysis is no longer available.", nil
	}
	if err != nil {
		return "", "", err
	}
	if reusableImportGraph(g, head) {
		return "mapped", "The Architecture agent submitted boundaries for the starting commit.", nil
	}
	return "partial", importShortfall(g, head), nil
}

// importShortfall says why a graph does not complete the Architecture part of an import. A partial
// analysis may have good boundaries and lack descriptions, so it reports its own sentence.
func importShortfall(g graphRow, head string) string {
	var info lgtmv1.ArchitectureGraphInfo
	_ = proto.Unmarshal(g.info, &info)
	switch {
	case g.revision != head || info.GetRevision() != head:
		return "The map is of another revision than the starting commit."
	case info.GetDirty() || info.GetDirtyFiles() > 0:
		return "The map was made from a checkout with uncommitted changes."
	case g.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_FOLDERS && strings.TrimSpace(g.incompleteSentence) != "":
		return strings.TrimSpace(g.incompleteSentence)
	case !g.agentReviewed || !g.hasPlan || !g.hasScan:
		return "No reviewed boundaries are available for this commit."
	case g.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL && strings.TrimSpace(g.incompleteSentence) != "":
		return strings.TrimSpace(g.incompleteSentence)
	}
	return "The analysis is not complete."
}

// retryForImport gives a retry to the unfinished import of its repository whose map did not
// complete. The import then waits for this job, and the job's own graph decides about its map. While
// the import is in Define, the scan of the retry is checked against the import's own worktree, which
// still holds the starting commit.
func (s *Service) retryForImport(ctx context.Context, tx *store.Tx, job *jobRow) (string, error) {
	if s.importModels == nil {
		return "", nil
	}
	// The import can still wait for the job that this retry repeats. No job of the repository runs
	// here, so the import first takes the end of that job.
	var waiting []string
	rows, err := tx.Query(ctx, `SELECT p.id FROM import_discovery d JOIN projects p ON p.id=d.project_id
 WHERE p.repository_id=$1 AND d.part='architecture' AND d.state='working' AND NOT p.archived AND NOT p.deleted ORDER BY p.id`, job.repositoryID)
	if err != nil {
		return "", err
	}
	if waiting, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
		return "", err
	}
	for _, id := range waiting {
		if err := s.reconcileImport(ctx, tx, id, false); err != nil {
			return "", err
		}
	}
	var project, path string
	err = tx.QueryRow(ctx, `SELECT p.id,CASE WHEN ps.phase_id='define' THEN coalesce(a.worktree_path,'') ELSE '' END FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN project_stages ps ON ps.project_id=p.id LEFT JOIN agents a ON a.id=p.lead_agent_id
 WHERE p.repository_id=$1 AND p.folder_id=$2 AND p.machine_id=$3 AND p.kind='import' AND p.import_status=$4 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted
 AND d.part='architecture' AND d.state NOT IN ('pending','working','mapped','reused') ORDER BY p.id DESC LIMIT 1`,
		job.repositoryID, job.folderID, job.machineID, int32(lgtmv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&project, &path)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if path != "" {
		job.checkoutPath = path
	}
	if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state='working',detail='',job_id=$2 WHERE project_id=$1 AND part='architecture'`, project, job.id); err != nil {
		return "", err
	}
	return project, tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// importMapNotice says whether the lead hears about a new state of the map. Before the owner
// confirmed Extras, an import waits for its map or for the owner's decision to go on without it, so
// a map that did not complete gives the lead nothing to do.
func importMapNotice(phase, next string, resumed, extras bool) bool {
	ready := next == "mapped" || next == "reused"
	if phase == "define" {
		return ready || extras && next != "working"
	}
	return resumed && (ready || next == "partial")
}

// The saved assignment survives server restarts. Only a project created by
// StartImport has one. Ordinary clones and existing projects never start jobs.
func (s *Service) reconcileImports(ctx context.Context) error {
	var projects []string
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT d.project_id FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=p.lead_agent_id
 LEFT JOIN architecture_jobs j ON j.id=d.job_id
 WHERE d.part='architecture' AND p.import_status=1 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted AND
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
		err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error { return s.reconcileImport(ctx, tx, project, false) })
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// reconcileImport moves the Architecture part of one import on: it takes the end of its job, or
// starts the job of a waiting part. The owner's retry also starts one after Define, and without the
// lead, which has no share in the analysis.
func (s *Service) reconcileImport(ctx context.Context, tx *store.Tx, project string, retry bool) error {
	var resumed, extras bool
	var repoID, folderID, machine, lead, head, path, state, id, phase, leadState string
	err := tx.QueryRow(ctx, `SELECT p.repository_id,p.folder_id,p.machine_id,p.lead_agent_id,coalesce(nullif(p.import_checked_commit,''),p.import_start_commit),
 coalesce(a.worktree_path,''),d.state,d.job_id,ps.phase_id,a.state,p.import_session IS NOT NULL AND p.import_status=$2,p.import_extras<>'' FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=p.lead_agent_id
 JOIN project_stages ps ON ps.project_id=p.id
 WHERE d.project_id=$1 AND d.part='architecture' AND d.state IN ('pending','working')
 AND p.import_start_commit IS NOT NULL AND p.import_status=$2 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted FOR UPDATE`, project, int32(lgtmv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS)).Scan(&repoID, &folderID, &machine, &lead, &head, &path, &state, &id, &phase, &leadState, &resumed, &extras)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	save := func(next, detail string) error {
		if next == "mapped" || next == "reused" || next == "partial" {
			kept, err := s.keepScreenPaths(ctx, tx, project, repoID, id, head)
			if err != nil {
				return err
			}
			if !kept && next != "partial" {
				// The screens of the scan guard the original pages, and a refresh compares its files. A
				// map without them would pass both checks unseen.
				next, detail = "partial", "The map holds no scan of the starting commit."
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state=$2,detail=$3,job_id=$4 WHERE project_id=$1 AND part='architecture'`, project, next, detail, id); err != nil {
			return err
		}
		if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved}); err != nil {
			return err
		}
		if importMapNotice(phase, next, resumed, extras) && s.importNotices != nil && (leadState == "working" || leadState == "idle") {
			return s.importNotices.ArchitectureReady(ctx, tx, project)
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
			next, detail, err := importJobOutcome(ctx, tx, id, head)
			if err != nil {
				return err
			}
			// A retry of the descriptions finishes the graph of an earlier job, and that graph holds
			// the scan. The import names the job of its map.
			if err := tx.QueryRow(ctx, `SELECT coalesce((SELECT g.job_id FROM architecture_jobs j
 JOIN architecture_graphs g ON g.id=j.graph_id AND g.repository_id=j.repository_id WHERE j.id=$1),$1)`, id).Scan(&id); err != nil {
				return err
			}
			return save(next, detail)
		default:
			j, err := readJob(ctx, tx, id, false)
			if err != nil {
				return err
			}
			return save("failed", j.failureSentence)
		}
	}
	if phase != "define" && !resumed && !retry {
		return save("interrupted", "Discovery ended before a map could start.")
	}
	if path == "" || head == "" || !retry && leadState != "working" && leadState != "idle" {
		return nil
	}
	// The owner sees why the map does not start yet.
	waits := func(reason string) error {
		tag, err := tx.Exec(ctx, "UPDATE import_discovery SET detail=$2 WHERE project_id=$1 AND part='architecture' AND detail<>$2", project, reason)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
	}
	if !s.online(machine) {
		return waits("The machine is not connected.")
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
	if _, running, err := runningJob(ctx, tx, repoID); err != nil {
		return err
	} else if running {
		return waits("Another analysis of the repository is running.")
	}
	if err = s.checkAvailable(ctx, tx, repo); errors.Is(err, errAnswering) {
		return waits("The Architecture agent answers a question first.")
	} else if err != nil {
		return err
	}
	// A reason that the owner can read ends the wait. The Discover step shows it with a retry.
	blocked := func(err error) error {
		if sentence := refusalSentence(err); sentence != "" {
			return save("blocked", sentence)
		}
		return err
	}
	place, err := readFolder(ctx, tx, repoID, folderID)
	if err != nil {
		return blocked(err)
	}
	if place.machineID != machine || path == place.path {
		return save("blocked", "The isolated import checkout is unavailable.")
	}
	// After an outside commit the original worktree still holds the
	// imported branch. The watched base is the source of the new map. After
	// Define the worktree holds the import's own commits.
	if resumed || phase != "define" {
		path = place.path
	}
	choice, err := s.importModels.ImportArchitecture(ctx, tx, project, machine)
	if err != nil {
		return blocked(err)
	}
	selection, placement := choice.GetSelection(), choice.GetPlacement()
	if selection == nil || placement.GetMachineId() != machine || placement.GetSignInId() == "" {
		return save("blocked", "No signed-in planning model is available on the import machine.")
	}
	previous := id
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
	var source retrySource
	if retry {
		source, err = findRetry(ctx, tx, repoID, folderID, g, exists)
		if err != nil && !errors.Is(err, errNoRetry) {
			return err
		}
		// Only what this import's own analysis kept is of its starting commit.
		if own := source.scanJob.id == previous || source.graph.id != "" && source.graph.jobID == previous; own && previous != "" && err == nil {
			source.apply(&job)
		} else {
			source = retrySource{}
		}
	}
	if err = s.queueJob(ctx, tx, job, source); err != nil {
		return err
	}
	if err = ownJob(ctx, tx, id, project); err != nil {
		return err
	}
	return save("working", "")
}

// Keep only paths from the import's own clean scan. This also handles a
// reused map, and keeps later assignments independent of graph retention. It
// reports whether the import has such a scan.
func (s *Service) keepScreenPaths(ctx context.Context, tx *store.Tx, project, repository, job, head string) (bool, error) {
	var data []byte
	err := tx.QueryRow(ctx, `SELECT scan FROM architecture_graphs WHERE repository_id=$1 AND job_id=$2
 AND revision=$3 AND scan IS NOT NULL ORDER BY seq DESC LIMIT 1`, repository, job, head).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	scan, err := decodeScan(data, s.limits.MaxScanBytes)
	if err != nil {
		return false, err
	}
	if !matchesImport(head, scan) {
		return false, nil
	}
	paths := make([]string, 0, len(scan.Screens))
	for _, screen := range scan.Screens {
		paths = append(paths, screen.Path)
	}
	encoded, err := json.Marshal(paths)
	if err != nil {
		return false, err
	}
	_, err = tx.Exec(ctx, "UPDATE import_discovery SET screen_paths=$2 WHERE project_id=$1 AND part='architecture'", project, string(encoded))
	return err == nil, err
}

// ownJob names the import that waits for a job.
func ownJob(ctx context.Context, tx *store.Tx, id, project string) error {
	if project == "" {
		return nil
	}
	_, err := tx.Exec(ctx, "UPDATE architecture_jobs SET import_project=$2 WHERE id=$1", id, project)
	return err
}

// CancelImport stops only the job created by this project's current
// discovery assignment. A manual job or a reused graph has no such owner.
func (s *Service) CancelImport(ctx context.Context, tx *store.Tx, project string) error {
	var id, state string
	err := tx.QueryRow(ctx, `SELECT job_id,state FROM import_discovery
 WHERE project_id=$1 AND part='architecture' AND state IN ('pending','working') FOR UPDATE`, project).Scan(&id, &state)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if state == "working" {
		var owned bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM architecture_jobs WHERE id=$1 AND import_project=$2 AND state=1)`, id, project).Scan(&owned); err != nil || !owned {
			return err
		}
		if err := s.cancelJob(ctx, tx, id); err != nil {
			return err
		}
	}
	// The job can finish while cancelJob waits for the repository lock.
	// Leave a finished result attached for reconciliation.
	changed, err := tx.Exec(ctx, `UPDATE import_discovery SET state='interrupted',detail=$2
 WHERE project_id=$1 AND part='architecture' AND (state='pending' OR EXISTS(
 SELECT 1 FROM architecture_jobs j WHERE j.id=import_discovery.job_id AND j.state=$3))`,
		project, importscope.MapStopped, int32(lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED))
	if err != nil || changed.RowsAffected() == 0 {
		return err
	}
	return tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: project, Change: store.Saved})
}

// A job can outlive the process that launched it. Recheck the saved
// assignment immediately before dispatch, including retries and nudges.
// A stopped import has given its assignment back (CancelImport). The state of the lead does not
// count, because the owner can retry the map while the lead does not run.
func importJobActive(ctx context.Context, q querier, id string) (bool, error) {
	var project string
	if err := q.QueryRow(ctx, "SELECT import_project FROM architecture_jobs WHERE id=$1 AND state=1", id).Scan(&project); errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	if project == "" {
		return true, nil
	}
	var active bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM projects p JOIN import_discovery d ON d.project_id=p.id
 WHERE p.id=$1 AND NOT p.archived AND NOT p.deleted AND p.import_status=1 AND NOT p.import_end_requested
 AND d.part='architecture' AND d.state='working' AND d.job_id=$2)`, project, id).Scan(&active)
	return active, err
}
