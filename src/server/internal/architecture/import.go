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
		if err := s.reconcileImport(ctx, tx, job.repositoryID, id, false); err != nil {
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

// waitingImportMachines returns the machines of the imports whose map waits for a job of the repository.
func waitingImportMachines(ctx context.Context, q querier, repositoryID string) ([]string, error) {
	rows, err := q.Query(ctx, `SELECT DISTINCT p.machine_id FROM import_discovery d JOIN projects p ON p.id=d.project_id
 WHERE p.repository_id=$1 AND d.part='architecture' AND d.state='working' AND NOT p.archived AND NOT p.deleted`, repositoryID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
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

// The saved assignment survives server restarts. Only a project created by StartImport has one.
// Ordinary clones and existing projects never start jobs. Each project is read first, and a write opens
// only for a map that moves on, so an unchanged wait holds nobody up.
func (s *Service) reconcileImports(ctx context.Context) error {
	type moving struct{ Project, Repository, Machine string }
	var maps []moving
	err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
		rows, err := tx.Query(ctx, `SELECT d.project_id,p.repository_id,p.machine_id FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=p.lead_agent_id
 LEFT JOIN architecture_jobs j ON j.id=d.job_id
 WHERE d.part='architecture' AND p.import_status=1 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted AND
 ((d.state='pending' AND a.worktree_path IS NOT NULL AND a.state IN ('working','idle'))
 OR (d.state='working' AND (j.id IS NULL OR j.state<>1)))`)
		if err != nil {
			return err
		}
		maps, err = pgx.CollectRows(rows, pgx.RowToStructByPos[moving])
		return err
	})
	if err != nil {
		return err
	}
	var first error
	for _, one := range maps {
		var step importStep
		err := s.store.Read(ctx, func(ctx context.Context, tx *store.ReadTx) error {
			m, found, err := readImportMap(ctx, tx, one.Project, "")
			if err != nil || !found {
				return err
			}
			repo, err := readRepo(ctx, tx, one.Repository)
			if err != nil {
				return err
			}
			step, err = s.nextImportStep(ctx, tx, repo, m, false)
			return err
		})
		if err == nil && (step.start || step.state != "") {
			err = s.store.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				if err := lockMachine(ctx, tx, one.Machine); err != nil {
					return err
				}
				return s.reconcileImport(ctx, tx, one.Repository, one.Project, false)
			})
		}
		if err != nil && first == nil {
			first = err
		}
	}
	return first
}

// importMap is the Architecture part of an import that has not ended, with its project and its lead.
type importMap struct {
	Project, Repository, Folder, Machine, Head, Path string
	State, Detail, Job, Phase, LeadState             string
	Resumed, Extras, ScopePending                    bool
}

func readImportMap(ctx context.Context, q querier, project, lock string) (importMap, bool, error) {
	rows, err := q.Query(ctx, `SELECT p.id,p.repository_id,p.folder_id,p.machine_id,coalesce(nullif(p.import_checked_commit,''),p.import_start_commit),
 coalesce(a.worktree_path,''),d.state,d.detail,d.job_id,ps.phase_id,a.state,p.import_session IS NOT NULL,p.import_extras<>'', EXISTS(SELECT 1 FROM import_discovery i WHERE i.project_id=p.id AND i.part='products' AND i.single_product) FROM import_discovery d
 JOIN projects p ON p.id=d.project_id JOIN agents a ON a.id=p.lead_agent_id
 JOIN project_stages ps ON ps.project_id=p.id
 WHERE d.project_id=$1 AND d.part='architecture' AND d.state IN ('pending','working')
 AND p.import_start_commit IS NOT NULL AND p.import_status=$2 AND NOT p.import_end_requested AND NOT p.archived AND NOT p.deleted`+lock, project, int32(lgtmv1.ImportStatus_IMPORT_STATUS_IN_PROGRESS))
	if err != nil {
		return importMap{}, false, err
	}
	m, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[importMap])
	if errors.Is(err, pgx.ErrNoRows) {
		return importMap{}, false, nil
	}
	return m, err == nil, err
}

// importStep is what happens to a map now. An empty state leaves the part as it is.
type importStep struct {
	state, detail, job string
	// start asks for a new job, which only a write can plan.
	start bool
}

// nextImportStep reads what happens to the map. The loop calls it without a lock to learn whether there
// is anything to write, and the write calls it again under the lock of the repository.
func (s *Service) nextImportStep(ctx context.Context, q querier, repo repoRow, m importMap, retry bool) (importStep, error) {
	end := func(state, detail string) (importStep, error) {
		return importStep{state: state, detail: detail, job: m.Job}, nil
	}
	if m.State == "working" {
		var status int
		err := q.QueryRow(ctx, "SELECT state FROM architecture_jobs WHERE id=$1 AND repository_id=$2", m.Job, m.Repository).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return end("interrupted", "The analysis is no longer available.")
		}
		if err != nil {
			return importStep{}, err
		}
		switch lgtmv1.ArchitectureJobState(status) {
		case lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING:
			return importStep{}, nil
		case lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_CANCELLED:
			return end("interrupted", "The analysis was cancelled.")
		case lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_SUCCEEDED:
			next, detail, err := importJobOutcome(ctx, q, m.Job, m.Head)
			if err != nil {
				return importStep{}, err
			}
			// A retry of the descriptions finishes the graph of an earlier job, and that graph holds
			// the scan. The import names the job of its map.
			job := m.Job
			err = q.QueryRow(ctx, `SELECT coalesce((SELECT g.job_id FROM architecture_jobs j
 JOIN architecture_graphs g ON g.id=j.graph_id AND g.repository_id=j.repository_id WHERE j.id=$1),$1)`, m.Job).Scan(&job)
			return importStep{state: next, detail: detail, job: job}, err
		default:
			j, err := readJob(ctx, q, m.Job, false)
			if err != nil {
				return importStep{}, err
			}
			return end("failed", j.failureSentence)
		}
	}
	if m.Phase != "define" && !m.Resumed && !retry {
		return end("interrupted", "Discovery ended before a map could start.")
	}
	if m.Path == "" || m.Head == "" || !retry && m.LeadState != "working" && m.LeadState != "idle" {
		return importStep{}, nil
	}
	// The owner sees why the map does not start yet.
	waits := func(reason string) (importStep, error) {
		if m.Detail == reason {
			return importStep{}, nil
		}
		return end("pending", reason)
	}
	if !s.online(m.Machine) {
		return waits("The machine is not connected.")
	}
	g, exists, err := newestGraph(ctx, q, m.Repository)
	if err != nil {
		return importStep{}, err
	}
	if exists && reusableImportGraph(g, m.Head) {
		return importStep{state: "reused", detail: "Reused the reviewed map of the starting commit.", job: g.jobID}, nil
	}
	if _, running, err := runningJob(ctx, q, m.Repository); err != nil {
		return importStep{}, err
	} else if running {
		return waits("Another analysis of the repository is running.")
	}
	if err = s.checkAvailable(ctx, q, repo); errors.Is(err, errAnswering) {
		return waits("The Architecture agent answers a question first.")
	}
	return importStep{start: true, job: m.Job}, err
}

// saveImportStep stores the new state of a map and tells the lead what it needs to know.
func (s *Service) saveImportStep(ctx context.Context, tx *store.Tx, m importMap, step importStep) error {
	if step.state == "mapped" || step.state == "reused" || step.state == "partial" {
		kept, err := s.keepScreenPaths(ctx, tx, m.Project, m.Repository, step.job, m.Head)
		if err != nil {
			return err
		}
		if !kept && step.state != "partial" {
			// The screens of the scan guard the original pages, and a refresh compares its files. A
			// map without them would pass both checks unseen.
			step.state, step.detail = "partial", "The map holds no scan of the starting commit."
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE import_discovery SET state=$2,detail=$3,job_id=$4 WHERE project_id=$1 AND part='architecture'`,
		m.Project, step.state, step.detail, step.job); err != nil {
		return err
	}
	if err := tx.RecordOnce(store.ChangeRef{Topic: "projects", Key: m.Project, Change: store.Saved}); err != nil {
		return err
	}
	if (m.Extras || m.Resumed || !m.ScopePending) && step.state != "pending" && importMapNotice(m.Phase, step.state, m.Resumed, m.Extras) && s.importNotices != nil && (m.LeadState == "working" || m.LeadState == "idle") {
		return s.importNotices.ArchitectureReady(ctx, tx, m.Project)
	}
	return nil
}

// reconcileImport moves the Architecture part of one import on: it takes the end of its job, or
// starts the job of a waiting part. The owner's retry also starts one after Define, and without the
// lead, which has no share in the analysis. Every write about the map takes the repository first and the
// project after it.
func (s *Service) reconcileImport(ctx context.Context, tx *store.Tx, repository, project string, retry bool) error {
	repo, err := lockRepo(ctx, tx, repository)
	if err != nil {
		return err
	}
	m, found, err := readImportMap(ctx, tx, project, " FOR UPDATE")
	if err != nil || !found || m.Repository != repository {
		return err
	}
	step, err := s.nextImportStep(ctx, tx, repo, m, retry)
	if err != nil {
		return err
	}
	if step.start {
		return s.startImportMap(ctx, tx, m, retry)
	}
	if step.state == "" {
		return nil
	}
	return s.saveImportStep(ctx, tx, m, step)
}

func (s *Service) startImportMap(ctx context.Context, tx *store.Tx, m importMap, retry bool) error {
	save := func(state, detail string) error {
		return s.saveImportStep(ctx, tx, m, importStep{state: state, detail: detail, job: m.Job})
	}
	// A reason that the owner can read ends the wait. The Discover step shows it with a retry.
	blocked := func(err error) error {
		if sentence := refusalSentence(err); sentence != "" {
			return save("blocked", sentence)
		}
		return err
	}
	place, err := readFolder(ctx, tx, m.Repository, m.Folder)
	if err != nil {
		return blocked(err)
	}
	if place.machineID != m.Machine || m.Path == place.path {
		return save("blocked", "The isolated import checkout is unavailable.")
	}
	// After an outside commit the original worktree still holds the
	// imported branch. The watched base is the source of the new map. After
	// Define the worktree holds the import's own commits.
	path := m.Path
	if m.Resumed || m.Phase != "define" {
		path = place.path
	}
	choice, err := s.importModels.ImportArchitecture(ctx, tx, m.Project, m.Machine)
	if err != nil {
		return blocked(err)
	}
	selection, placement := choice.GetSelection(), choice.GetPlacement()
	if selection == nil || placement.GetMachineId() != m.Machine || placement.GetSignInId() == "" {
		return save("blocked", "No signed-in planning model is available on the import machine.")
	}
	previous := m.Job
	id, err := store.NewID()
	if err != nil {
		return err
	}
	now := s.now()
	lease := now.Add(s.limits.Lease)
	job := jobRow{id: id, repositoryID: m.Repository, folderID: m.Folder, machineID: m.Machine, machineName: place.machineName, checkoutPath: path,
		state: lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING, stage: lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_SCANNING,
		useAgent: true, harness: selection.GetHarness(), signInID: placement.GetSignInId(), modelID: selection.GetModelId(), effortID: selection.GetEffortId(),
		activity: activityAsking, startedAt: now, updatedAt: now, owner: s.instance, leaseUntil: &lease}
	var source retrySource
	if retry {
		g, exists, err := newestGraph(ctx, tx, m.Repository)
		if err != nil {
			return err
		}
		source, err = findRetry(ctx, tx, m.Repository, m.Folder, g, exists)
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
	if err = ownJob(ctx, tx, id, m.Project); err != nil {
		return err
	}
	m.Job = id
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
//
// Every write about a map takes the machine, the repository and the project in this order, because the
// cancel can reach the Architecture agent. A caller that locks the project therefore calls this first.
// An import without an open map takes no lock.
func (s *Service) CancelImport(ctx context.Context, tx *store.Tx, project string) error {
	var repository, machine string
	err := tx.QueryRow(ctx, `SELECT p.repository_id,p.machine_id FROM import_discovery d JOIN projects p ON p.id=d.project_id
 WHERE d.project_id=$1 AND d.part='architecture' AND d.state IN ('pending','working')`, project).Scan(&repository, &machine)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := s.lockForAgent(ctx, tx, repository, machine); err != nil {
		return err
	}
	var id, state string
	err = tx.QueryRow(ctx, `SELECT job_id,state FROM import_discovery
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
