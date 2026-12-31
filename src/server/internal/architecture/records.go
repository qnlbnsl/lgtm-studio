package architecture

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/architecture/graph"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The bounds of what the part keeps for one repository.
const (
	// keptAnswers is how many answers of the agent a repository keeps.
	keptAnswers = 8
	// keptHistory is how many earlier graphs a repository keeps beside the newest.
	keptHistory = 10
	// keptScans is how many graphs keep their scan.
	keptScans = 2
	// keptJobs is how many ended jobs a repository keeps.
	keptJobs = 20
	// maxCorrections is how many corrections a repository may hold.
	maxCorrections = 400
	// maxWarnings is how many warnings a job shows.
	maxWarnings = 12
)

// topic is the feed topic of the part. The scope and the key of a change are the repository.
const topic = "architecture"

// querier is the read surface that a read and a write share.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// changed records that the state of a repository's Architecture changed, once in a write.
func changed(tx *store.Tx, repositoryID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: topic, Scope: repositoryID, Key: repositoryID, Change: store.Saved})
}

// stamp is the time of a record, in the precision that both databases keep.
func stamp(at time.Time) time.Time { return at.UTC().Truncate(time.Microsecond) }

// blobArg binds an empty value as NULL.
func blobArg(data []byte) any {
	if len(data) == 0 {
		return nil
	}
	return data
}

// repositoryExists reports whether a repository exists and was not removed.
func repositoryExists(ctx context.Context, q querier, repositoryID string) (bool, error) {
	var exists bool
	err := q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM repositories WHERE id = $1 AND NOT removed)`, repositoryID).Scan(&exists)
	return exists, err
}

// folder is a saved folder of a repository on its runner.
type folder struct {
	id, machineID, machineName, path string
}

// readFolder finds a saved folder of the repository. A folder of another repository is not found.
func readFolder(ctx context.Context, q querier, repositoryID, folderID string) (folder, error) {
	f := folder{id: folderID}
	err := q.QueryRow(ctx, `
SELECT f.machine_id, f.resolved_path, coalesce(nullif(m.name, ''), m.host_name, '')
FROM repository_folders f LEFT JOIN machines m ON m.id = f.machine_id
WHERE f.id = $1 AND f.repository_id = $2`, folderID, repositoryID).Scan(&f.machineID, &f.path, &f.machineName)
	if errors.Is(err, pgx.ErrNoRows) {
		return folder{}, errNoCheckout
	}
	return f, err
}

// repoRow is what a repository keeps beside its graphs.
type repoRow struct {
	repositoryID       string
	chatID, agentID    string
	questionGraphID    string
	runnerID           string
	harness, signInID  string
	modelID, effortID  string
	correctionsVersion int64
	freshness          []byte
	freshnessGraphID   string
	discardPlans       bool
	// mapForAgents is the owner's consent that team agents read the newest saved map.
	mapForAgents bool
}

func (r repoRow) choice() AgentChoice {
	return AgentChoice{RunnerID: r.runnerID, Harness: r.harness, SignInID: r.signInID, ModelID: r.modelID, EffortID: r.effortID}
}

func (r repoRow) historical(ctx context.Context, q querier) (bool, error) {
	if r.questionGraphID == "" {
		return false, nil
	}
	latest, _, err := newestGraph(ctx, q, r.repositoryID)
	return latest.id != r.questionGraphID, err
}

const repoColumns = `repository_id, chat_id, agent_id, runner_id, harness, sign_in_id, model_id, effort_id,
    corrections_version, freshness, freshness_graph_id, discard_plans, question_graph_id, map_for_agents`

func scanRepo(row pgx.Row) (repoRow, error) {
	var r repoRow
	err := row.Scan(&r.repositoryID, &r.chatID, &r.agentID, &r.runnerID, &r.harness, &r.signInID, &r.modelID,
		&r.effortID, &r.correctionsVersion, &r.freshness, &r.freshnessGraphID, &r.discardPlans, &r.questionGraphID, &r.mapForAgents)
	return r, err
}

// readRepo reads the row of a repository. A repository without one gets an empty row.
func readRepo(ctx context.Context, q querier, repositoryID string) (repoRow, error) {
	r, err := scanRepo(q.QueryRow(ctx, `SELECT `+repoColumns+` FROM architecture_repositories WHERE repository_id = $1`, repositoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return repoRow{repositoryID: repositoryID}, nil
	}
	return r, err
}

// lockRepo makes the row of a repository when it is missing, and locks it. Every write that starts
// a job, saves a graph or changes the conversation takes this lock first, so that those writes of
// one repository happen one after another.
func lockRepo(ctx context.Context, tx *store.Tx, repositoryID string) (repoRow, error) {
	if _, err := tx.Exec(ctx, `
INSERT INTO architecture_repositories (repository_id) VALUES ($1) ON CONFLICT (repository_id) DO NOTHING`, repositoryID); err != nil {
		return repoRow{}, err
	}
	return scanRepo(tx.QueryRow(ctx, `SELECT `+repoColumns+` FROM architecture_repositories WHERE repository_id = $1 FOR UPDATE`, repositoryID))
}

// repoOfAgent finds the repository whose dedicated agent is the caller. It returns false for
// every other agent.
func repoOfAgent(ctx context.Context, q querier, agentID string) (repoRow, bool, error) {
	if agentID == "" {
		return repoRow{}, false, nil
	}
	r, err := scanRepo(q.QueryRow(ctx, `SELECT `+repoColumns+` FROM architecture_repositories WHERE agent_id = $1 LIMIT 1`, agentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return repoRow{}, false, nil
	}
	return r, err == nil, err
}

// saveConversation records the dedicated conversation of a repository and the person's choice.
func saveConversation(ctx context.Context, tx *store.Tx, repositoryID string, conversation Conversation, choice AgentChoice, graphID string) error {
	_, err := tx.Exec(ctx, `
UPDATE architecture_repositories SET chat_id = $2, agent_id = $3, runner_id = $4, harness = $5, sign_in_id = $6,
    model_id = $7, effort_id = $8, discard_plans = false, question_graph_id = $9
WHERE repository_id = $1`, repositoryID, conversation.ChatID, conversation.AgentID, choice.RunnerID, choice.Harness,
		choice.SignInID, choice.ModelID, choice.EffortID, graphID)
	return err
}

// bindQuestion pins a conversation to one saved graph. An empty value returns it to planning.
func bindQuestion(ctx context.Context, tx *store.Tx, repositoryID, graphID string) error {
	_, err := tx.Exec(ctx, "UPDATE architecture_repositories SET question_graph_id = $2 WHERE repository_id = $1", repositoryID, graphID)
	return err
}

// jobRow is one job as the database holds it, without its scan and its plan.
type jobRow struct {
	id, repositoryID                     string
	state                                lgtmv1.ArchitectureJobState
	stage                                lgtmv1.ArchitectureJobStage
	folderID, machineID, machineName     string
	checkoutPath                         string
	useAgent, refresh                    bool
	harness, signInID, modelID, effortID string
	filesDone, filesTotal, filesReused   int64
	preview                              []byte
	activity                             string
	startedAt, updatedAt                 time.Time
	finishedAt                           *time.Time
	tokens, costMicros                   int64
	priced, costOpen                     bool
	failure                              lgtmv1.ArchitectureFailureKind
	failureSentence, graphID             string
	warnings                             []string
	revision                             string
	owner                                string
	leaseUntil                           *time.Time
	scanOwner                            string
	scanStarted                          bool
	resultBytes                          int64
	resultSHA                            []byte
	hasScan, planAccepted                bool
	planningStartedAt                    *time.Time
	turnsEnded                           int64
	nudged                               bool
	baseGraphID                          string
	analysis                             lgtmv1.ArchitectureAnalysis
	incompleteSentence                   string
	retry                                bool
	planRefusals                         int64
	lastRefusal                          string
	descriptionsDone, descriptionsNeeded int64
	// notesDone and notesNeeded count the changed cards of the job's graph that have a note and
	// those that need one.
	notesDone, notesNeeded int64
	// noteRounds counts the messages that asked for notes after the descriptions were complete.
	noteRounds                     int64
	describeRounds, describeStalls int64
	describeDoneAtRound            int64
	describingStartedAt            *time.Time
	// turnOutcome is the outcome of the agent's last turn that did not finish: refused, out of
	// usage, signed out or errored. toolsRefused counts the calls of tools that the runner refused
	// during the job, and refusedTool names the last one.
	turnOutcome  linkv1.TurnOutcome
	toolsRefused int64
	refusedTool  string
	// scanGraphID names the graph that holds the scan that a retry of the job reuses, when the job
	// keeps no copy of its own.
	scanGraphID string
	// keepScan, which is not stored, keeps the scan of a job that ends, so that a retry can run
	// the agent on it again.
	keepScan bool
	// blueprint marks a job that plans a blueprint from a specification and scans nothing. It
	// carries the specification, the path it was read from, and the change to the newest blueprint.
	blueprint                        bool
	specification, specificationPath string
	change                           string
	// review marks a blueprint job that reviews the version reviewBlueprintID of the blueprint.
	review            bool
	reviewBlueprintID string
}

func (j jobRow) running() bool {
	return j.state == lgtmv1.ArchitectureJobState_ARCHITECTURE_JOB_STATE_RUNNING
}

// planning reports whether the job waits for the plan of its agent.
func (j jobRow) planning() bool {
	return j.running() && j.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_PLANNING &&
		j.planningStartedAt != nil && !j.planAccepted
}

// storedStage is the stage as the database holds it: the describing step is stored as building
// with the flag describing.
func storedStage(stage lgtmv1.ArchitectureJobStage) int32 {
	if stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING {
		return int32(lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_BUILDING)
	}
	return int32(stage)
}

// describing reports whether the job's agent describes files and routes of its saved graph.
func (j jobRow) describing() bool {
	return j.running() && j.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING
}

// warn adds a warning to the job, once, within the bound.
func (j *jobRow) warn(sentence string) {
	sentence = cleanSentence(sentence, 400)
	if sentence == "" || len(j.warnings) >= maxWarnings {
		return
	}
	for _, have := range j.warnings {
		if have == sentence {
			return
		}
	}
	j.warnings = append(j.warnings, sentence)
}

const jobColumns = `id, repository_id, state, stage, folder_id, machine_id, machine_name, checkout_path, use_agent,
    refresh, harness, sign_in_id, model_id, effort_id, files_done, files_total, files_reused, activity, started_at,
    updated_at, finished_at, tokens, cost_micros, priced, cost_open, failure, failure_sentence, graph_id, warnings,
    revision, owner, lease_until, scan_owner, scan_started, result_bytes, result_sha256, ` + keptScanTest + `,
    plan_accepted, planning_started_at, turns_ended, nudged, base_graph_id, analysis, incomplete_sentence, retry,
    plan_refusals, last_refusal, descriptions_done, descriptions_required, describe_rounds,
    describe_stalls, describe_done_at_round, describing_started_at, describing, turn_outcome, tools_refused,
    refused_tool, scan_graph_id, blueprint, specification, specification_path, change_request, review, review_blueprint_id,
    notes_done, notes_required, note_rounds, preview`

// keptScanTest is true for a job whose scan a retry can reuse: its own copy, or that of the graph
// that holds the same scan, while that graph still keeps it.
const keptScanTest = `(scan IS NOT NULL OR EXISTS (SELECT 1 FROM architecture_graphs g
    WHERE g.id = architecture_jobs.scan_graph_id AND g.scan IS NOT NULL))`

func scanJob(row pgx.Row) (jobRow, error) {
	var j jobRow
	var state, stage, failure, analysis, outcome int32
	var warnings string
	var describing bool
	err := row.Scan(&j.id, &j.repositoryID, &state, &stage, &j.folderID, &j.machineID, &j.machineName, &j.checkoutPath,
		&j.useAgent, &j.refresh, &j.harness, &j.signInID, &j.modelID, &j.effortID, &j.filesDone, &j.filesTotal,
		&j.filesReused, &j.activity, &j.startedAt, &j.updatedAt, &j.finishedAt, &j.tokens, &j.costMicros, &j.priced,
		&j.costOpen, &failure, &j.failureSentence, &j.graphID, &warnings, &j.revision, &j.owner, &j.leaseUntil,
		&j.scanOwner, &j.scanStarted, &j.resultBytes, &j.resultSHA, &j.hasScan, &j.planAccepted, &j.planningStartedAt,
		&j.turnsEnded, &j.nudged, &j.baseGraphID, &analysis, &j.incompleteSentence, &j.retry,
		&j.planRefusals, &j.lastRefusal, &j.descriptionsDone, &j.descriptionsNeeded, &j.describeRounds,
		&j.describeStalls, &j.describeDoneAtRound, &j.describingStartedAt, &describing, &outcome, &j.toolsRefused,
		&j.refusedTool, &j.scanGraphID, &j.blueprint, &j.specification, &j.specificationPath, &j.change, &j.review, &j.reviewBlueprintID,
		&j.notesDone, &j.notesNeeded, &j.noteRounds, &j.preview)
	if err != nil {
		return jobRow{}, err
	}
	j.turnOutcome = linkv1.TurnOutcome(outcome)
	j.analysis = lgtmv1.ArchitectureAnalysis(analysis)
	j.state = lgtmv1.ArchitectureJobState(state)
	j.stage = lgtmv1.ArchitectureJobStage(stage)
	if describing {
		j.stage = lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING
	}
	j.failure = lgtmv1.ArchitectureFailureKind(failure)
	if warnings != "" {
		j.warnings = strings.Split(warnings, "\n")
	}
	return j, nil
}

// readJob reads one job. With lock, the row is locked for the rest of the write.
func readJob(ctx context.Context, q querier, id string, lock bool) (jobRow, error) {
	sql := `SELECT ` + jobColumns + ` FROM architecture_jobs WHERE id = $1`
	if lock {
		sql += ` FOR UPDATE`
	}
	j, err := scanJob(q.QueryRow(ctx, sql, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return jobRow{}, errNoJob
	}
	return j, err
}

// runningJob reads the running job of a repository. It returns false without one.
func runningJob(ctx context.Context, q querier, repositoryID string) (jobRow, bool, error) {
	j, err := scanJob(q.QueryRow(ctx, `SELECT `+jobColumns+` FROM architecture_jobs WHERE repository_id = $1 AND state = 1`, repositoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return jobRow{}, false, nil
	}
	return j, err == nil, err
}

// latestJob reads the running job of a repository, or the last one that ended.
func latestJob(ctx context.Context, q querier, repositoryID string) (jobRow, bool, error) {
	j, err := scanJob(q.QueryRow(ctx, `
SELECT `+jobColumns+` FROM architecture_jobs WHERE repository_id = $1 ORDER BY started_at DESC, id DESC LIMIT 1`, repositoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return jobRow{}, false, nil
	}
	return j, err == nil, err
}

func insertJob(ctx context.Context, tx *store.Tx, j jobRow) error {
	_, err := tx.Exec(ctx, `
INSERT INTO architecture_jobs (id, repository_id, state, stage, folder_id, machine_id, machine_name, checkout_path,
    use_agent, refresh, harness, sign_in_id, model_id, effort_id, activity, started_at, updated_at, owner, lease_until,
    base_graph_id, cost_open, retry, revision, files_done, files_total, files_reused, graph_id, scan_started, describing,
    plan_accepted, blueprint, specification, specification_path, change_request, review, review_blueprint_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23,
    $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, $34, $35, $36)`,
		j.id, j.repositoryID, int32(j.state), storedStage(j.stage), j.folderID, j.machineID, j.machineName, j.checkoutPath,
		j.useAgent, j.refresh, j.harness, j.signInID, j.modelID, j.effortID, j.activity, j.startedAt, j.updatedAt,
		j.owner, j.leaseUntil, j.baseGraphID, j.costOpen, j.retry, j.revision, j.filesDone, j.filesTotal, j.filesReused,
		j.graphID, j.scanStarted, j.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING, j.planAccepted,
		j.blueprint, j.specification, j.specificationPath, j.change, j.review, j.reviewBlueprintID)
	return err
}

// saveJob stores every field of a job that changes after its start, except its scan and its plan.
func saveJob(ctx context.Context, tx *store.Tx, j jobRow) error {
	if !j.running() || j.graphID != "" {
		j.preview = nil
	}
	_, err := tx.Exec(ctx, `
UPDATE architecture_jobs SET state = $2, stage = $3, files_done = $4, files_total = $5, files_reused = $6, activity = $7,
    updated_at = $8, finished_at = $9, tokens = $10, cost_micros = $11, priced = $12, cost_open = $13, failure = $14,
    failure_sentence = $15, graph_id = $16, warnings = $17, revision = $18, owner = $19, lease_until = $20,
    scan_owner = $21, scan_started = $22, result_bytes = $23, result_sha256 = $24, plan_accepted = $25,
    planning_started_at = $26, turns_ended = $27, nudged = $28, analysis = $29, incomplete_sentence = $30,
    plan_refusals = $31, last_refusal = $32, descriptions_done = $33, descriptions_required = $34,
    describe_rounds = $35, describe_stalls = $36, describe_done_at_round = $37, describing_started_at = $38,
    describing = $39, retry = $40, turn_outcome = $41, tools_refused = $42, refused_tool = $43,
    scan_graph_id = $44, notes_done = $45, notes_required = $46,
    note_rounds = $47, preview = $48
WHERE id = $1`,
		j.id, int32(j.state), storedStage(j.stage), j.filesDone, j.filesTotal, j.filesReused, j.activity, j.updatedAt,
		j.finishedAt, j.tokens, j.costMicros, j.priced, j.costOpen, int32(j.failure), j.failureSentence, j.graphID,
		strings.Join(j.warnings, "\n"), j.revision, j.owner, j.leaseUntil, j.scanOwner, j.scanStarted, j.resultBytes,
		blobArg(j.resultSHA), j.planAccepted, j.planningStartedAt, j.turnsEnded, j.nudged, int32(j.analysis),
		j.incompleteSentence, j.planRefusals, j.lastRefusal, j.descriptionsDone, j.descriptionsNeeded,
		j.describeRounds, j.describeStalls, j.describeDoneAtRound, j.describingStartedAt,
		j.stage == lgtmv1.ArchitectureJobStage_ARCHITECTURE_JOB_STAGE_DESCRIBING, j.retry, int32(j.turnOutcome),
		j.toolsRefused, j.refusedTool, j.scanGraphID, j.notesDone, j.notesNeeded, j.noteRounds, blobArg(j.preview))
	return err
}

// pruneJobs removes the ended jobs of a repository beyond the newest keptJobs.
func pruneJobs(ctx context.Context, tx *store.Tx, repositoryID string) error {
	_, err := tx.Exec(ctx, `
DELETE FROM architecture_jobs WHERE repository_id = $1 AND state <> 1 AND id NOT IN (
    SELECT id FROM architecture_jobs WHERE repository_id = $1 ORDER BY started_at DESC, id DESC LIMIT $2)`,
		repositoryID, int64(keptJobs))
	return err
}

// jobView is a job as the website receives it.
func jobView(j jobRow) *lgtmv1.ArchitectureJob {
	view := &lgtmv1.ArchitectureJob{
		Id: j.id, RepositoryId: j.repositoryID, State: j.state,
		Checkout: &lgtmv1.CheckoutRef{Place: &lgtmv1.CheckoutRef_FolderId{FolderId: j.folderID}},
		RunnerId: j.machineID, RunnerName: j.machineName, UseAgent: j.useAgent, Refresh: j.refresh,
		Harness: j.harness, SignInId: j.signInID, ModelId: j.modelID, EffortId: j.effortID,
		FilesDone: clamp32(j.filesDone), FilesTotal: clamp32(j.filesTotal), FilesReused: clamp32(j.filesReused),
		Activity: j.activity, StartedAt: timestamppb.New(j.startedAt), UpdatedAt: timestamppb.New(j.updatedAt),
		Tokens: uint64(max(j.tokens, 0)), EstimatedUsdMicros: uint64(max(j.costMicros, 0)), Priced: j.priced,
		Failure: j.failure, FailureSentence: j.failureSentence, GraphId: j.graphID, Warnings: j.warnings,
		Revision: j.revision, Analysis: j.analysis, IncompleteSentence: j.incompleteSentence,
		DescriptionsDone: clamp32(j.descriptionsDone), DescriptionsRequired: clamp32(j.descriptionsNeeded), Retry: j.retry,
		Blueprint: j.blueprint, Review: j.review,
		// An ended job that kept its scan, or whose graph lacks descriptions, can run its agent again.
		RetryAvailable: !j.running() && j.useAgent && !j.blueprint && (j.hasScan ||
			j.analysis == lgtmv1.ArchitectureAnalysis_ARCHITECTURE_ANALYSIS_PARTIAL && j.graphID != ""),
	}
	if j.running() {
		view.Stage = j.stage
		if j.graphID == "" && len(j.preview) > 0 {
			preview := new(lgtmv1.ArchitecturePreview)
			if proto.Unmarshal(j.preview, preview) == nil {
				view.Preview = preview
			}
		}
	}
	if j.finishedAt != nil {
		view.FinishedAt = timestamppb.New(*j.finishedAt)
	}
	return view
}

func clamp32(n int64) uint32 {
	if n < 0 {
		return 0
	}
	if n > 1<<32-1 {
		return 1<<32 - 1
	}
	return uint32(n)
}

// graphRow is one saved graph as the database holds it, without its scan and its plan.
type graphRow struct {
	id, repositoryID      string
	seq                   int64
	jobID                 string
	revision, fingerprint string
	createdAt             time.Time
	agentReviewed         bool
	folderID, machineID   string
	machineName           string
	checkoutPath          string
	info                  []byte
	hasPlan, hasScan      bool
	analysis              lgtmv1.ArchitectureAnalysis
	incompleteSentence    string
	// cause says what stopped the analysis, without counts. See judge.
	cause string
	// blueprint marks a version of the blueprint, which is read like a graph and stored apart.
	blueprint bool
}

const graphColumns = `id, repository_id, seq, job_id, revision, fingerprint, created_at, agent_reviewed, folder_id,
    machine_id, machine_name, checkout_path, info, plan IS NOT NULL, scan IS NOT NULL, analysis, incomplete_sentence, incomplete_cause`

func scanGraph(row pgx.Row) (graphRow, error) {
	var g graphRow
	var analysis int32
	err := row.Scan(&g.id, &g.repositoryID, &g.seq, &g.jobID, &g.revision, &g.fingerprint, &g.createdAt, &g.agentReviewed,
		&g.folderID, &g.machineID, &g.machineName, &g.checkoutPath, &g.info, &g.hasPlan, &g.hasScan, &analysis, &g.incompleteSentence, &g.cause)
	g.analysis = lgtmv1.ArchitectureAnalysis(analysis)
	return g, err
}

// readGraph reads one graph.
func readGraph(ctx context.Context, q querier, id string) (graphRow, error) {
	g, err := scanGraph(q.QueryRow(ctx, `SELECT `+graphColumns+` FROM architecture_graphs WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return graphRow{}, errNoGraph
	}
	return g, err
}

// listGraphs reads the graphs of a repository, newest first.
func listGraphs(ctx context.Context, q querier, repositoryID string, limit int) ([]graphRow, error) {
	rows, err := q.Query(ctx, `
SELECT `+graphColumns+` FROM architecture_graphs WHERE repository_id = $1 ORDER BY seq DESC LIMIT $2`, repositoryID, int64(limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []graphRow
	for rows.Next() {
		g, err := scanGraph(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, g)
	}
	return list, rows.Err()
}

// newestGraph reads the newest graph of a repository. It returns false without one.
func newestGraph(ctx context.Context, q querier, repositoryID string) (graphRow, bool, error) {
	list, err := listGraphs(ctx, q, repositoryID, 1)
	if err != nil || len(list) == 0 {
		return graphRow{}, false, err
	}
	return list[0], true, nil
}

// readGraphScan reads the compressed scan of a graph. It is empty for a graph that lost its scan.
func readGraphScan(ctx context.Context, q querier, id string) ([]byte, error) {
	var scan []byte
	err := q.QueryRow(ctx, `SELECT scan FROM architecture_graphs WHERE id = $1`, id).Scan(&scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoGraph
	}
	return scan, err
}

// readGraphPlan reads the plan of a graph. It is nil for boundaries that follow the folders.
func readGraphPlan(ctx context.Context, q querier, id string) (*lgtmv1.ArchitecturePlan, error) {
	var encoded []byte
	err := q.QueryRow(ctx, `SELECT plan FROM architecture_graphs WHERE id = $1`, id).Scan(&encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoGraph
	}
	if err != nil || len(encoded) == 0 {
		return nil, err
	}
	plan := &lgtmv1.ArchitecturePlan{}
	if err := proto.Unmarshal(encoded, plan); err != nil {
		return nil, errRead
	}
	return plan, nil
}

// previousScanOf reads the compressed scan of the newest graph before a place that still has one.
// It is empty when no earlier graph keeps its scan.
func previousScanOf(ctx context.Context, q querier, repositoryID string, seq int64) (string, []byte, error) {
	var id string
	var scan []byte
	err := q.QueryRow(ctx, `
SELECT id, scan FROM architecture_graphs WHERE repository_id = $1 AND seq < $2 AND scan IS NOT NULL
ORDER BY seq DESC LIMIT 1`, repositoryID, seq).Scan(&id, &scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil
	}
	return id, scan, err
}

// nextGraphSeq returns the place of the next graph of a repository. The caller holds the
// repository's lock.
func nextGraphSeq(ctx context.Context, tx *store.Tx, repositoryID string) (int64, error) {
	var seq int64
	err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM architecture_graphs WHERE repository_id = $1`, repositoryID).Scan(&seq)
	return seq + 1, err
}

// insertGraph stores a new graph with its plan and its scan.
func insertGraph(ctx context.Context, tx *store.Tx, g graphRow, plan, scan []byte) error {
	_, err := tx.Exec(ctx, `
INSERT INTO architecture_graphs (id, repository_id, seq, job_id, revision, fingerprint, created_at, agent_reviewed,
    folder_id, machine_id, machine_name, checkout_path, info, plan, scan, analysis, incomplete_sentence, incomplete_cause, rules)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)`,
		g.id, g.repositoryID, g.seq, g.jobID, g.revision, g.fingerprint, g.createdAt, g.agentReviewed, g.folderID,
		g.machineID, g.machineName, g.checkoutPath, g.info, blobArg(plan), blobArg(scan), int32(g.analysis), g.incompleteSentence, g.cause, judgeRules)
	return err
}

// updateGraphAnalysis stores how far the agent got with a graph, and its new description.
func updateGraphAnalysis(ctx context.Context, tx *store.Tx, g graphRow) error {
	_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET analysis = $2, incomplete_sentence = $3, info = $4, incomplete_cause = $5, rules = $6 WHERE id = $1`,
		g.id, int32(g.analysis), g.incompleteSentence, g.info, g.cause, judgeRules)
	return err
}

// listDescriptions reads the saved descriptions of a repository's files and routes, the newest of
// each item first.
func listDescriptions(ctx context.Context, q querier, repositoryID string) ([]graph.Description, error) {
	rows, err := q.Query(ctx, `
SELECT item, fingerprint, signature, label, summary, technical, review, refused FROM architecture_descriptions WHERE repository_id = $1
ORDER BY item, seq DESC`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []graph.Description
	for rows.Next() {
		var d graph.Description
		if err := rows.Scan(&d.Item, &d.Fingerprint, &d.Signature, &d.Label, &d.Summary, &d.Technical, &d.Review, &d.Refused); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// keptDescriptions is how many descriptions of one item the server keeps, each of another content.
const keptDescriptions = 4

// saveDescription saves one description of an item's content as the newest of the item, in place
// of an earlier one of the same content, and keeps the newest keptDescriptions of the item. A new
// description of the agent clears the mark of one that followed a renamed item.
func saveDescription(ctx context.Context, tx *store.Tx, repositoryID, jobID string, d graph.Description, at time.Time) error {
	_, err := tx.Exec(ctx, `
INSERT INTO architecture_descriptions (repository_id, item, fingerprint, signature, label, summary, technical, review, job_id, updated_at, refused, seq)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11,
    (SELECT COALESCE(max(seq), 0) + 1 FROM architecture_descriptions WHERE repository_id = $1))
ON CONFLICT (repository_id, item, fingerprint) DO UPDATE SET signature = EXCLUDED.signature,
    label = EXCLUDED.label, summary = EXCLUDED.summary, technical = EXCLUDED.technical, review = EXCLUDED.review, job_id = EXCLUDED.job_id, refused = EXCLUDED.refused,
    updated_at = EXCLUDED.updated_at, seq = EXCLUDED.seq`,
		repositoryID, d.Item, d.Fingerprint, d.Signature, d.Label, d.Summary, d.Technical, d.Review, jobID, at, d.Refused)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
DELETE FROM architecture_descriptions WHERE repository_id = $1 AND item = $2 AND fingerprint NOT IN (
    SELECT fingerprint FROM architecture_descriptions WHERE repository_id = $1 AND item = $2 ORDER BY seq DESC LIMIT $3)`,
		repositoryID, d.Item, keptDescriptions)
	return err
}

// lastDescription returns when an agent last sent a description for a job, or nil.
func lastDescription(ctx context.Context, q querier, job jobRow) (*time.Time, error) {
	var last time.Time
	err := q.QueryRow(ctx, `SELECT updated_at FROM architecture_descriptions WHERE repository_id = $1 AND job_id = $2
ORDER BY updated_at DESC LIMIT 1`, job.repositoryID, job.id).Scan(&last)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &last, err
}

// dropLeftOut forgets which items the agents left without a description, and lets the graphs be
// drawn again.
func dropLeftOut(ctx context.Context, tx *store.Tx, repositoryID string) error {
	tag, err := tx.Exec(ctx, `DELETE FROM architecture_descriptions WHERE repository_id = $1 AND label = '' AND summary = ''`, repositoryID)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	return bumpCorrections(ctx, tx, repositoryID)
}

// savePlanDescriptions saves the plan's descriptions that a graph counted, with the fingerprints
// of their items, so that a later refresh asks again for a file whose interface changed.
func savePlanDescriptions(ctx context.Context, tx *store.Tx, repositoryID, jobID string, reader graph.Reader, at time.Time) error {
	for _, d := range reader.PlanDescriptions() {
		if err := saveDescription(ctx, tx, repositoryID, jobID, d, at); err != nil {
			return err
		}
	}
	return nil
}

// saveRefusals saves why the texts that a graph refused for the first time do not count. A refused
// text of the plan is saved with its reason, because the plan itself keeps no mark.
func saveRefusals(ctx context.Context, tx *store.Tx, repositoryID, jobID string, reader graph.Reader, at time.Time) error {
	for _, d := range reader.Refused() {
		tag, err := tx.Exec(ctx, `
UPDATE architecture_descriptions SET refused = $4 WHERE repository_id = $1 AND item = $2 AND fingerprint = $3`,
			repositoryID, d.Item, d.Fingerprint, d.Refused)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			if err := saveDescription(ctx, tx, repositoryID, jobID, d, at); err != nil {
				return err
			}
		}
	}
	return nil
}

// pruneDescriptions deletes the descriptions of the items that none of the given scans holds. The
// caller passes the scans of the graphs that keep one, which are the graphs that can be rebuilt.
func pruneDescriptions(ctx context.Context, tx *store.Tx, repositoryID string, scans ...*linkv1.ArchitectureScan) error {
	held := map[string]bool{}
	for _, scan := range scans {
		for _, f := range scan.GetFiles() {
			held["f:"+f.GetPath()] = true
		}
		for _, ep := range scan.GetEndpoints() {
			held["e:"+ep.GetId()] = true
		}
		// The marks of packages as outside services, for the packages that a scan still records.
		for _, x := range scan.GetExternals() {
			if x.GetKind() == "package" {
				held["x:"+x.GetId()] = true
			}
		}
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT item FROM architecture_descriptions WHERE repository_id = $1`, repositoryID)
	if err != nil {
		return err
	}
	var gone []string
	for rows.Next() {
		var item string
		if err := rows.Scan(&item); err != nil {
			rows.Close()
			return err
		}
		if !held[item] {
			gone = append(gone, item)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range gone {
		if _, err := tx.Exec(ctx, `DELETE FROM architecture_descriptions WHERE repository_id = $1 AND item = $2`, repositoryID, item); err != nil {
			return err
		}
	}
	return nil
}

// moveScan gives the scan of one graph to another graph of the same scan, so that one scan is
// stored once.
func moveScan(ctx context.Context, tx *store.Tx, fromID, toID string) error {
	if _, err := tx.Exec(ctx, `
UPDATE architecture_graphs SET scan = (SELECT scan FROM architecture_graphs WHERE id = $2) WHERE id = $1`, toID, fromID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET scan = NULL WHERE id = $1`, fromID)
	return err
}

// A graph that an import refers to stays with its scan, because a refresh compares with that scan.
// A redraw moves the scan to the newer graph with the same job identifier. A job that only describes
// the parts of an earlier graph names that graph instead.
func (s *Service) pruneGraphs(ctx context.Context, tx *store.Tx, repositoryID string) error {
	keepImports := ""
	if s.importModels != nil {
		keepImports = ` AND NOT (scan IS NOT NULL AND (EXISTS (SELECT 1 FROM import_discovery d
           WHERE d.part='architecture' AND d.job_id<>'' AND d.job_id=architecture_graphs.job_id)
        OR EXISTS (SELECT 1 FROM import_discovery d JOIN architecture_jobs j ON j.id=d.job_id
           WHERE d.part='architecture' AND architecture_graphs.id IN (j.graph_id, j.scan_graph_id))))`
	}
	if _, err := tx.Exec(ctx, `
UPDATE architecture_graphs SET scan = NULL WHERE repository_id = $1 AND scan IS NOT NULL AND seq NOT IN (
    SELECT seq FROM architecture_graphs WHERE repository_id = $1 AND scan IS NOT NULL ORDER BY seq DESC LIMIT $2)`+keepImports,
		repositoryID, int64(keptScans)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
DELETE FROM architecture_graphs WHERE repository_id = $1 AND seq NOT IN (
    SELECT seq FROM architecture_graphs WHERE repository_id = $1 ORDER BY seq DESC LIMIT $2)`+keepImports,
		repositoryID, int64(keptHistory+1)); err != nil {
		return err
	}
	// The notes of a removed graph go with it.
	_, err := tx.Exec(ctx, `
DELETE FROM architecture_change_notes WHERE repository_id = $1 AND graph_id NOT IN (
    SELECT id FROM architecture_graphs WHERE repository_id = $1)`, repositoryID)
	return err
}

// listChangeNotes reads the accepted notes of the changed cards of one graph.
func listChangeNotes(ctx context.Context, q querier, graphID string) ([]graph.ChangeNote, error) {
	rows, err := q.Query(ctx, `
SELECT item, task_id, note FROM architecture_change_notes WHERE graph_id = $1 ORDER BY item`, graphID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var notes []graph.ChangeNote
	for rows.Next() {
		var n graph.ChangeNote
		if err := rows.Scan(&n.Item, &n.TaskID, &n.Note); err != nil {
			return nil, err
		}
		notes = append(notes, n)
	}
	return notes, rows.Err()
}

// saveChangeNote stores the accepted note of one changed card of a graph, in place of an earlier one.
func saveChangeNote(ctx context.Context, tx *store.Tx, repositoryID, graphID, jobID string, note graph.ChangeNote, now time.Time) error {
	_, err := tx.Exec(ctx, `
INSERT INTO architecture_change_notes (repository_id, graph_id, item, task_id, note, job_id, saved_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (graph_id, item) DO UPDATE SET task_id = EXCLUDED.task_id, note = EXCLUDED.note,
    job_id = EXCLUDED.job_id, saved_at = EXCLUDED.saved_at`,
		repositoryID, graphID, note.Item, note.TaskID, note.Note, jobID, now)
	return err
}

// updateGraphInfo replaces the description of a graph.
func updateGraphInfo(ctx context.Context, tx *store.Tx, id string, info []byte) error {
	_, err := tx.Exec(ctx, `UPDATE architecture_graphs SET info = $2 WHERE id = $1`, id, info)
	return err
}

// listCorrections reads the corrections of a repository, oldest first.
func listCorrections(ctx context.Context, q querier, repositoryID string) ([]*lgtmv1.ArchitectureCorrection, error) {
	rows, err := q.Query(ctx, `
SELECT body FROM architecture_corrections WHERE repository_id = $1 ORDER BY created_at, id`, repositoryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*lgtmv1.ArchitectureCorrection
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		correction := &lgtmv1.ArchitectureCorrection{}
		if err := proto.Unmarshal(body, correction); err != nil {
			return nil, errRead
		}
		list = append(list, correction)
	}
	return list, rows.Err()
}

// readCorrection reads one correction of a repository. A correction of another repository is not
// found.
func readCorrection(ctx context.Context, q querier, repositoryID, id string) (*lgtmv1.ArchitectureCorrection, error) {
	var body []byte
	err := q.QueryRow(ctx, `SELECT body FROM architecture_corrections WHERE id = $1 AND repository_id = $2`, id, repositoryID).Scan(&body)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, errNoCorrection
	}
	if err != nil {
		return nil, err
	}
	correction := &lgtmv1.ArchitectureCorrection{}
	if err := proto.Unmarshal(body, correction); err != nil {
		return nil, errRead
	}
	return correction, nil
}

// bumpCorrections says that the corrections of a repository changed.
func bumpCorrections(ctx context.Context, tx *store.Tx, repositoryID string) error {
	_, err := tx.Exec(ctx, `
UPDATE architecture_repositories SET corrections_version = corrections_version + 1 WHERE repository_id = $1`, repositoryID)
	return err
}

// insertAnswer stores an answer of the agent and drops the answers beyond the newest keptAnswers.
// The caller holds the repository's lock.
func insertAnswer(ctx context.Context, tx *store.Tx, repositoryID string, answer *lgtmv1.ArchitectureAnswer) error {
	body, err := proto.Marshal(answer)
	if err != nil {
		return errInvalid
	}
	var seq int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(max(seq), 0) FROM architecture_answers WHERE repository_id = $1`, repositoryID).Scan(&seq); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO architecture_answers (id, repository_id, seq, created_at, body) VALUES ($1, $2, $3, $4, $5)`,
		answer.GetId(), repositoryID, seq+1, answer.GetCreatedAt().AsTime(), body); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
DELETE FROM architecture_answers WHERE repository_id = $1 AND seq NOT IN (
    SELECT seq FROM architecture_answers WHERE repository_id = $1 ORDER BY seq DESC LIMIT $2)`,
		repositoryID, int64(keptAnswers))
	return err
}

// listAnswers reads the answers of a repository, newest first.
func listAnswers(ctx context.Context, q querier, repositoryID string) ([]*lgtmv1.ArchitectureAnswer, error) {
	rows, err := q.Query(ctx, `
SELECT body FROM architecture_answers WHERE repository_id = $1 ORDER BY seq DESC LIMIT $2`, repositoryID, int64(keptAnswers))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*lgtmv1.ArchitectureAnswer
	for rows.Next() {
		var body []byte
		if err := rows.Scan(&body); err != nil {
			return nil, err
		}
		answer := &lgtmv1.ArchitectureAnswer{}
		if err := proto.Unmarshal(body, answer); err != nil {
			return nil, errRead
		}
		list = append(list, answer)
	}
	return list, rows.Err()
}

// usageSince sums the tokens and the estimated price of an agent's turns since a time. The price
// is in millionths of a United States dollar. Priced is true when every token has a known price.
func usageSince(ctx context.Context, q querier, agentID string, since time.Time) (tokens, micros int64, priced bool, err error) {
	var total, pricedTokens string
	var cost *string
	err = q.QueryRow(ctx, `
SELECT coalesce(sum(tokens), 0)::text, coalesce(sum(priced_tokens), 0)::text, round(sum(cost_pico_usd) / 1000000)::text
FROM usage_turns WHERE agent_id = $1 AND recorded_at >= $2`, agentID, since).Scan(&total, &pricedTokens, &cost)
	if err != nil {
		return 0, 0, false, err
	}
	tokens = saturate(total)
	pricedCount := saturate(pricedTokens)
	if cost != nil && pricedCount > 0 {
		micros = saturate(*cost)
	}
	return tokens, micros, tokens > 0 && pricedCount >= tokens, nil
}

// saturate reads a whole number that may be larger than the contract's numbers.
func saturate(text string) int64 {
	if dot := strings.IndexByte(text, '.'); dot >= 0 {
		text = text[:dot]
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		if strings.HasPrefix(text, "-") || text == "" {
			return 0
		}
		return 1<<63 - 1
	}
	return max(n, 0)
}
