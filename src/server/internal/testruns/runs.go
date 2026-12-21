package testruns

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/importscope"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The topics of the part's watches.
const (
	runsTopic = "test_runs"
	bellTopic = "test_bell"
)

// The states of a run, a leg and a job, as the tables store them.
const (
	runQueued  = "queued"
	runRunning = "running"

	legWaiting       = "waiting"
	legListing       = "listing"
	legRunning       = "running"
	legPassed        = "passed"
	legFailed        = "failed"
	legOverBudget    = "over_budget"
	legNoMachineFits = "no_machine_fits"
	legNotAffected   = "not_affected"
	legStopped       = "stopped"
	legErrored       = "errored"
)

// runOutcomeOrder is the order of rule 48, worst first. A leg that was not affected counts as
// passed.
var runOutcomeOrder = []string{legErrored, legFailed, legNoMachineFits, legOverBudget, legStopped, legPassed}

// failedOutcomes are the item outcomes that fail a leg.
var failedOutcomes = []int32{
	int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED), int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_STOPPED_AT_LIMIT),
	int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MISSING), int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILS_BESIDE_OTHERS),
	int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MEMORY_CAP),
}

var (
	errSourceNotHeld = errors.New("The server does not hold the source of this run for this agent.")
	errNoSource      = errors.New("The client did not add a source to run_tests.")
)

// need is one need of a leg that no runner met.
type need struct {
	Kind  int32  `json:"kind"`
	Value string `json:"value"`
}

// RunTests makes a run of the source that the agent's client added, in Link's write of the agent's
// machine. It answers at once with the run and its legs (rule 41). A rule that the call broke is a
// *Refusal; a source that the server does not hold for the agent is `invalid_argument`.
func (p *Part) RunTests(ctx context.Context, tx *store.Tx, machineID, agentID, startID string, req *linkv1.RunTestsRequest) (*linkv1.RunTestsResult, error) {
	source := req.GetSource()
	if source == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errNoSource)
	}
	scope := req.GetScope()
	switch scope {
	case linkv1.TestScope_TEST_SCOPE_UNSPECIFIED:
		scope = linkv1.TestScope_TEST_SCOPE_CHANGED
	case linkv1.TestScope_TEST_SCOPE_CHANGED, linkv1.TestScope_TEST_SCOPE_ALL:
	default:
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The scope must be changed or all.")
	}
	if len(req.GetSuites()) > suiteLimit {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A run names at most 16 suites.")
	}
	for _, key := range req.GetSuites() {
		if !link.TestSuiteKey.MatchString(key) {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A suite key is invalid.")
		}
	}
	if !link.ValidTestSource(source) || (req.Commit != nil && source.GetCommit() != req.GetCommit()) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errSourceNotHeld)
	}
	deleted, ok := deletedPaths(source)
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("Invalid deletion positions in the test source."))
	}
	var size int64
	var digest []byte
	err := tx.QueryRow(ctx, `
UPDATE test_sources s SET used_at = clock_timestamp()
WHERE s.tree_id = $1 AND EXISTS (SELECT FROM test_source_holders h
                                 WHERE h.tree_id = s.tree_id AND h.agent_id = $2 AND h.start_id = $3)
RETURNING s.size_bytes, s.sha256`, source.GetTreeId(), agentID, startID).Scan(&size, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errSourceNotHeld)
	}
	if err != nil {
		return nil, err
	}
	var repositoryID, projectID, projectKind string
	var importing, staged, survey, projectLead bool
	var assignments string
	err = tx.QueryRow(ctx, `
SELECT p.repository_id, p.id, coalesce(p.kind, 'work'), p.lead_agent_id=a.id, p.import_request_id IS NOT NULL, p.import_start_commit IS NOT NULL, p.import_deliverables,
    coalesce(p.kind,'work')='repository' AND EXISTS (SELECT 1 FROM repository_imports
     WHERE repository_imports.repository_id=p.repository_id AND state='importing' AND NOT `+importscope.DirectProjectSQL+`)
 FROM agents a JOIN projects p ON p.id = a.project_id
WHERE a.id = $1`, agentID).Scan(&repositoryID, &projectID, &projectKind, &projectLead, &importing, &staged, &assignments, &survey)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "The agent belongs to no repository.")
	}
	if err != nil {
		return nil, err
	}
	// Honor already commissioned diagnostics from older installations. New
	// surveys cannot run tests. Direct imports require a separate owner decision.
	direct := importing && (staged || !legacyTestAssignment(assignments))
	if survey {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, importscope.HealthCorrection)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-runs:' || $1::text, 0))", repositoryID); err != nil {
		return nil, err
	}
	runID, err := store.NewID()
	if err != nil {
		return nil, err
	}
	effective, found, err := readApproved(ctx, tx, repositoryID)
	if err != nil {
		return nil, err
	}
	if direct {
		if !projectLead {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_PROJECT_LEAD, "Only the import project lead can start the baseline.")
		}
		var previous string
		effective, previous, err = importBaseline(ctx, tx, projectID, req)
		if err != nil {
			return nil, err
		}
		if previous != "" {
			return &linkv1.RunTestsResult{RunId: previous, BaselineNotice: "This is the previously authorized baseline for the clean import starting commit. No new run was started. Do not use this as evidence for another revision or scope."}, nil
		}
		found = true
	}
	approvedDigest := effective.SHA256
	if importing && !direct && source.Definition == nil {
		// A repository without test settings may still use its preset.
		// A missing file must never bypass an approval or an open decision.
		var proposed bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM test_proposals WHERE repository_id=$1)", repositoryID).Scan(&proposed); err != nil {
			return nil, err
		}
		if found || proposed {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION, "No tests ran. The import checkout has no .lgtm/tests.json. Check the source and report the missing configuration to the import lead.")
		}
	}
	usedPreset := !found
	if !found && (!importing || source.Definition == nil) {
		effective, found, err = rememberSourcePreset(ctx, tx, repositoryID, source.GetMarkers())
		if err != nil {
			return nil, err
		}
	}
	differs := false
	if !direct && source.Definition != nil {
		proposalRunID := runID
		if !found || importing {
			proposalRunID = ""
		}
		if differs, err = proposeDefinition(ctx, tx, repositoryID, proposalRunID, source.GetDefinition(), approvedDigest); err != nil {
			return nil, err
		}
	}
	if importing && differs {
		return nil, waitForImportTests(ctx, tx, repositoryID, projectID, source.GetDefinition())
	}
	if importing && !direct && source.Definition != nil {
		// A successful retry before the delivery loop runs needs no second wake.
		var old string
		err := tx.QueryRow(ctx, "DELETE FROM test_import_waits WHERE project_id=$1 RETURNING proposal_id", projectID).Scan(&old)
		if err == nil {
			if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: old, Change: store.Saved}); err != nil {
				return nil, err
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if !importing {
		if _, err := tx.Exec(ctx, "DELETE FROM test_agent_waits WHERE agent_id=$1", agentID); err != nil {
			return nil, err
		}
		if !found && source.Definition != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO test_agent_waits(agent_id,proposal_id)
 SELECT $1,id FROM test_proposals WHERE repository_id=$2 AND definition=$3 AND decision IS NULL AND error IS NULL`, agentID, repositoryID, source.GetDefinition()); err != nil {
				return nil, err
			}
		}
	}
	if !found {
		p.kick()
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION,
			"The repository has no approved test definition. The owner approves one on the Tests view.")
	}
	definition, err := ParseDefinition(effective.Text)
	if err != nil {
		return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TEST_DEFINITION, "The approved test definition is not valid.")
	}
	suites := definition.Suites
	if len(req.GetSuites()) > 0 {
		suites = nil
		for _, suite := range definition.Suites {
			if slices.Contains(req.GetSuites(), suite.Key) {
				suites = append(suites, suite)
			}
		}
		if len(suites) != len(dedupe(req.GetSuites())) {
			return nil, refuse(linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST, "A named suite is not in the approved test definition.")
		}
	}
	var project *string
	if projectKind == "work" || projectKind == "import" {
		project = &projectID
	}
	_, err = tx.Exec(ctx, `
INSERT INTO test_runs (id, repository_id, project_id, agent_id, agent_machine_id, class, scope, commit, tree_id,
    with_changes, source_bytes, source_sha256, definition, definition_sha256, definition_differs,
    changed_paths_known, changed_paths, state, used_preset)
VALUES ($1, $2, $3, $4, $5, 'check', $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, 'queued', $17)`,
		runID, repositoryID, project, agentID, machineID, int32(scope), source.Commit, source.GetTreeId(),
		source.GetWithChanges(), size, digest, effective.Text, effective.SHA256, differs,
		source.GetChangedPathsKnown(),
		changedPathsForRun(source), usedPreset)
	if err != nil {
		return nil, err
	}
	if direct {
		if _, err = tx.Exec(ctx, "UPDATE import_options SET run_id=$2,failed_baseline_commit='' WHERE project_id=$1", projectID, runID); err != nil {
			return nil, err
		}
	}
	legs, err := p.makeLegs(ctx, tx, runID, repositoryID, suites, deleted)
	if err != nil {
		return nil, err
	}
	if err := p.finishRunIfDone(ctx, tx, runID); err != nil {
		return nil, err
	}
	if err := recordRun(tx, repositoryID, runID); err != nil {
		return nil, err
	}
	p.kick()
	return &linkv1.RunTestsResult{RunId: runID, Legs: legs}, nil
}

// Resolve positions against the original list before any selection or sorting.
// An older client makes no deletion claims.
func deletedPaths(source *linkv1.TestSource) (map[string]bool, bool) {
	indices := source.GetDeletedPathIndices()
	if len(indices) == 0 {
		return nil, true
	}
	paths := source.GetChangedPaths()
	if !source.GetChangedPathsKnown() || len(indices) > len(paths) || len(dedupe(paths)) != len(paths) {
		return nil, false
	}
	deleted := make(map[string]bool, len(indices))
	for i, index := range indices {
		if index >= uint32(len(paths)) || (i > 0 && index <= indices[i-1]) {
			return nil, false
		}
		deleted[paths[index]] = true
	}
	return deleted, true
}

func changedPathsForRun(source *linkv1.TestSource) []string {
	if !source.GetChangedPathsKnown() {
		return []string{}
	}
	return nonNil(source.GetChangedPaths())
}

func dedupe(keys []string) []string {
	out := slices.Clone(keys)
	slices.Sort(out)
	return slices.Compact(out)
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// makeLegs stores one leg for each suite and operating system. A leg that no approved runner fits
// ends at once as "No machine fits" with its unmet needs (rule 38); every other leg waits for its
// list job.
func (p *Part) makeLegs(ctx context.Context, tx *store.Tx, runID, repositoryID string, suites []Suite, deleted map[string]bool) ([]*linkv1.TestLegStatus, error) {
	selection, scoped, problem, err := selectRun(ctx, tx, runID, deleted)
	if err != nil {
		return nil, err
	}
	runners, err := p.readRunners(ctx, tx)
	if err != nil {
		return nil, err
	}
	var legs []*linkv1.TestLegStatus
	position := 0
	for _, suite := range suites {
		budget, err := readBudget(ctx, tx, repositoryID, suite)
		if err != nil {
			return nil, err
		}
		var suiteBudgetMS *int64
		if budget.SuiteSeconds != nil {
			value := int64(*budget.SuiteSeconds) * 1000
			suiteBudgetMS = &value
		}
		for _, os := range suite.OS {
			unmet := closestUnmet(suite, os, runners)
			state := legWaiting
			_, affected := selection.Suites[suite.Key]
			if problem != "" {
				state, unmet = legErrored, nil
			} else if scoped && !affected {
				state, unmet = legNotAffected, nil
			} else if len(unmet) > 0 {
				state = legNoMachineFits
			}
			encoded, err := json.Marshal(nonNilNeeds(unmet))
			if err != nil {
				return nil, err
			}
			if _, err := tx.Exec(ctx, `
INSERT INTO test_legs (run_id, suite_key, os, position, state, unmet, suite_budget_ms, test_budget_ms)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, runID, suite.Key, os, position, state, encoded, suiteBudgetMS,
				int64(budget.TestSeconds)*1000); err != nil {
				return nil, err
			}
			position++
			if state == legWaiting {
				jobID, err := store.NewID()
				if err != nil {
					return nil, err
				}
				if _, err := tx.Exec(ctx, `
INSERT INTO test_jobs (id, run_id, suite_key, os, kind, state, offline_since)
VALUES ($1, $2, $3, $4, 'list', 'queued', clock_timestamp())`,
					jobID, runID, suite.Key, os); err != nil {
					return nil, err
				}
			}
			legs = append(legs, &linkv1.TestLegStatus{SuiteKey: suite.Key, Os: os, State: legWord(state)})
		}
	}
	return legs, nil
}

func nonNilNeeds(needs []need) []need {
	if needs == nil {
		return []need{}
	}
	return needs
}

// legWord is the word of the public TestLegState of a stored leg state.
func legWord(state string) string { return state }

// recordRun records a saved run for the watch of its repository.
func recordRun(tx *store.Tx, repositoryID, runID string) error {
	return tx.RecordOnce(store.ChangeRef{Topic: runsTopic, Scope: repositoryID, Key: runID, Change: store.Saved})
}

// finishLeg decides the outcome of a leg whose part ended or whose list errored, then the run's.
// A fault of the job errors the leg, or stops it when the job was stopped. Otherwise the worst of
// its items decides: a failure, then a missing result, then a test over its budget or the suite
// over its budget (rules 33 and 48).
func (p *Part) finishLeg(ctx context.Context, tx *store.Tx, runID, suiteKey, os, fault string) error {
	var state string
	switch fault {
	case "":
		var items, results, failed, over int64
		var total int64
		var suiteBudget *int64
		err := tx.QueryRow(ctx, `
SELECT l.items, l.suite_budget_ms,
       count(r.item), count(r.item) FILTER (WHERE r.outcome = ANY($4)),
       count(r.item) FILTER (WHERE r.duration_ms > r.budget_ms), coalesce(sum(r.duration_ms), 0)::bigint
FROM test_legs l LEFT JOIN test_results r USING (run_id, suite_key, os)
WHERE l.run_id = $1 AND l.suite_key = $2 AND l.os = $3
GROUP BY l.items, l.suite_budget_ms`, runID, suiteKey, os, failedOutcomes).Scan(&items, &suiteBudget, &results, &failed, &over, &total)
		if err != nil {
			return err
		}
		switch {
		case failed > 0:
			state = legFailed
		case results < items:
			state = legErrored
		case over > 0 || (suiteBudget != nil && total > *suiteBudget):
			state = legOverBudget
		default:
			state = legPassed
		}
	case legNoMachineFits:
		state = legNoMachineFits
	case linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED.String():
		state = legStopped
	default:
		state = legErrored
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_legs SET state = $4 WHERE run_id = $1 AND suite_key = $2 AND os = $3
AND state IN ('waiting', 'listing', 'running')`, runID, suiteKey, os, state); err != nil {
		return err
	}
	return p.finishRunIfDone(ctx, tx, runID)
}

// endLeg ends a leg with a state of its own, such as not affected or no machine fits.
func (p *Part) endLeg(ctx context.Context, tx *store.Tx, runID, suiteKey, os, state string, unmet []need) error {
	encoded, err := json.Marshal(nonNilNeeds(unmet))
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_legs SET state = $4, unmet = CASE WHEN $5::jsonb = '[]'::jsonb THEN unmet ELSE $5::jsonb END
WHERE run_id = $1 AND suite_key = $2 AND os = $3 AND state IN ('waiting', 'listing', 'running')`,
		runID, suiteKey, os, state, encoded); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE test_jobs SET state = 'stopped', ended_at = clock_timestamp()
WHERE run_id = $1 AND suite_key = $2 AND os = $3 AND state = 'queued'`, runID, suiteKey, os); err != nil {
		return err
	}
	return p.finishRunIfDone(ctx, tx, runID)
}

// lockRun serializes changes from different machines within the same run.
func lockRun(ctx context.Context, tx *store.Tx, runID string) (bool, error) {
	var open bool
	err := tx.QueryRow(ctx, `SELECT finished_at IS NULL FROM test_runs WHERE id = $1 FOR UPDATE`, runID).Scan(&open)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return open, err
}

// finishRunIfDone ends a run when every leg has ended: its outcome is the worst of its legs (rule
// 48). The agent that made it hears of it through the loop, and a failed run of the owner becomes
// an entry of the bell (rule 63).
func (p *Part) finishRunIfDone(ctx context.Context, tx *store.Tx, runID string) error {
	var repositoryID, class string
	var open, packing bool
	var states []string
	err := tx.QueryRow(ctx, `
SELECT r.repository_id, r.class, r.finished_at IS NULL, r.packing_machine_id IS NOT NULL,
       coalesce(array_agg(l.state) FILTER (WHERE l.state IS NOT NULL), '{}')
FROM test_runs r LEFT JOIN test_legs l ON l.run_id = r.id
WHERE r.id = $1 GROUP BY r.id`, runID).Scan(&repositoryID, &class, &open, &packing, &states)
	if err != nil || !open || packing {
		return err
	}
	for _, state := range states {
		if state == legWaiting || state == legListing || state == legRunning {
			return recordRun(tx, repositoryID, runID)
		}
	}
	if err := summarizeResults(ctx, tx, runID); err != nil {
		return err
	}
	if class != "mutation" {
		if err := rememberItemTimes(ctx, tx, runID, repositoryID); err != nil {
			return err
		}
	}
	tag, err := tx.Exec(ctx, `
UPDATE test_legs l SET state = 'over_budget'
FROM (SELECT suite_key, sum(archived_test_ms) AS total FROM test_legs WHERE run_id = $1 GROUP BY suite_key) a
WHERE l.run_id = $1 AND l.suite_key = a.suite_key AND l.state = 'passed' AND l.suite_budget_ms < a.total`, runID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 0 {
		states = append(states, legOverBudget)
	}
	if class == "full" {
		if err := proposeSuiteBudgets(ctx, tx, runID, repositoryID); err != nil {
			return err
		}
	}
	outcome := legPassed
	for _, state := range states {
		switch state {
		case legNotAffected:
			state = legPassed
		}
		if slices.Index(runOutcomeOrder, state) < slices.Index(runOutcomeOrder, outcome) {
			outcome = state
		}
	}
	bell := class == "full" && outcome != legPassed && outcome != legStopped
	if _, err := tx.Exec(ctx, `
UPDATE test_runs SET state = $2, finished_at = clock_timestamp(), started_at = coalesce(started_at, created_at),
    notice_pending = agent_id IS NOT NULL, bell = $3
WHERE id = $1`, runID, outcome, bell); err != nil {
		return err
	}
	if err := recordImportBaseline(ctx, tx, runID); err != nil {
		return err
	}
	if err := p.finishMutations(ctx, tx, runID, class, outcome); err != nil {
		return err
	}
	if class == "full" {
		if err := recordFullOutcome(ctx, tx, runID, repositoryID, outcome); err != nil {
			return err
		}
	}
	if class == "full" && outcome == legPassed {
		if err := proposeFirstIndex(ctx, tx, runID, repositoryID); err != nil {
			return err
		}
		// Only a complete pass on the same branch clears an earlier failure.
		cleared, err := collectStrings(ctx, tx, `
UPDATE test_runs SET bell = false WHERE repository_id = $1 AND bell
  AND full_branch = (SELECT full_branch FROM test_runs WHERE id = $2 AND full_certified)
  AND (created_at, id) < (SELECT created_at, id FROM test_runs WHERE id = $2) RETURNING id`, repositoryID, runID)
		if err != nil {
			return err
		}
		for _, id := range cleared {
			if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Removed}); err != nil {
				return err
			}
		}
	}
	if bell {
		if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: runID, Change: store.Saved}); err != nil {
			return err
		}
	}
	p.kick()
	return recordRun(tx, repositoryID, runID)
}

func collectStrings(ctx context.Context, q machines.Querier, sql string, args ...any) ([]string, error) {
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// runFilter selects the runs of a projection.
type runFilter struct {
	repositoryID string
	projectID    *string
	runID        string
	limit        int
}

// runFailures maps the stored reason of an errored run to the website's, and runFailureSentences
// gives each its sentence: the client's sentence of the refused attached folder (issue 2033).
var (
	runFailures = map[string]lgtmv1.TestRunFailure{
		"folder_gone":          lgtmv1.TestRunFailure_TEST_RUN_FAILURE_FOLDER_GONE,
		"not_a_git_repository": lgtmv1.TestRunFailure_TEST_RUN_FAILURE_NOT_A_GIT_REPOSITORY,
		"other_repository":     lgtmv1.TestRunFailure_TEST_RUN_FAILURE_OTHER_REPOSITORY,
	}
	runFailureSentences = map[lgtmv1.TestRunFailure]string{
		lgtmv1.TestRunFailure_TEST_RUN_FAILURE_FOLDER_GONE:          foldertarget.FolderGoneSentence,
		lgtmv1.TestRunFailure_TEST_RUN_FAILURE_NOT_A_GIT_REPOSITORY: foldertarget.NotGitRepositorySentence,
		lgtmv1.TestRunFailure_TEST_RUN_FAILURE_OTHER_REPOSITORY:     foldertarget.OtherRepositorySentence,
	}
	// packFailures maps the fault of a pack whose folder was refused to the stored reason.
	packFailures = map[linkv1.TestJobFault]string{
		linkv1.TestJobFault_TEST_JOB_FAULT_FOLDER_GONE:          "folder_gone",
		linkv1.TestJobFault_TEST_JOB_FAULT_NOT_A_GIT_REPOSITORY: "not_a_git_repository",
		linkv1.TestJobFault_TEST_JOB_FAULT_OTHER_REPOSITORY:     "other_repository",
	}
)

// readRuns projects the runs of a filter, newest first, with their legs and parts.
func readRuns(ctx context.Context, q machines.Querier, filter runFilter) ([]*lgtmv1.TestRun, error) {
	if filter.limit <= 0 {
		filter.limit = 50
	}
	rows, err := q.Query(ctx, `
SELECT r.id, r.repository_id, r.project_id, r.agent_id, r.scope, r.commit, r.tree_id, r.with_changes, r.state,
       r.created_at, r.started_at, r.finished_at, r.definition_sha256, r.definition_differs, coalesce(r.failure, ''),
       r.mutation_state, r.mutation_findings, r.selection_error, coalesce(r.selection->'Uncovered', '[]')
FROM test_runs r
WHERE r.class <> 'mutation' AND ($1 = '' OR r.repository_id = $1) AND ($2::text IS NULL OR r.project_id = $2) AND ($3 = '' OR r.id = $3)
ORDER BY r.created_at DESC, r.id DESC LIMIT $4`, filter.repositoryID, filter.projectID, filter.runID, filter.limit)
	if err != nil {
		return nil, err
	}
	type runRow struct {
		run                         *lgtmv1.TestRun
		startedAt, finishedAt       *time.Time
		createdAt                   time.Time
		definitionSHA               []byte
		scope                       int32
		state                       string
		projectID, agentID, commitP *string
		failure                     string
	}
	var runRows []runRow
	for rows.Next() {
		row := runRow{run: &lgtmv1.TestRun{}}
		var proof, problem string
		var findings, uncovered []string
		if err := rows.Scan(&row.run.Id, &row.run.RepositoryId, &row.projectID, &row.agentID, &row.scope, &row.commitP,
			&row.run.TreeId, &row.run.WithChanges, &row.state, &row.createdAt, &row.startedAt, &row.finishedAt,
			&row.definitionSHA, &row.run.DefinitionDiffers, &row.failure, &proof, &findings, &problem, &uncovered); err != nil {
			rows.Close()
			return nil, err
		}
		row.run.ProofStatus = proofStatus(proof, findings, problem, uncovered)
		runRows = append(runRows, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	runs := make([]*lgtmv1.TestRun, 0, len(runRows))
	ids := make([]string, 0, len(runRows))
	byID := map[string]*lgtmv1.TestRun{}
	for _, row := range runRows {
		run := row.run
		run.ProjectId, run.AgentId, run.Commit = row.projectID, row.agentID, row.commitP
		run.Scope = lgtmv1.TestScope(row.scope)
		run.State = runState(row.state)
		run.CreatedAt = timestamppb.New(row.createdAt)
		run.DefinitionSha256 = hexText(row.definitionSHA)
		run.Failure = runFailures[row.failure]
		if row.finishedAt != nil {
			run.FinishedAt = timestamppb.New(*row.finishedAt)
			start := row.createdAt
			if row.startedAt != nil {
				start = *row.startedAt
			}
			run.WallMilliseconds = uint64(max(row.finishedAt.Sub(start).Milliseconds(), 0))
		}
		runs = append(runs, run)
		ids = append(ids, run.Id)
		byID[run.Id] = run
	}
	if len(ids) == 0 {
		return runs, nil
	}
	if err := readLegs(ctx, q, ids, byID); err != nil {
		return nil, err
	}
	return runs, nil
}

// readLegs adds the legs and parts of the runs with their counts.
func readLegs(ctx context.Context, q machines.Querier, ids []string, byID map[string]*lgtmv1.TestRun) error {
	rows, err := q.Query(ctx, `
SELECT l.run_id, l.suite_key, l.os, l.state, l.unmet, l.items, l.suite_budget_ms,
       greatest(a.failed, l.archived_items_failed), greatest(a.done, l.archived_items_done),
       greatest(a.total, l.archived_test_ms)
FROM test_legs l
LEFT JOIN LATERAL (
    SELECT count(*) FILTER (WHERE r.outcome = ANY($2)) AS failed, count(*) AS done, sum(r.duration_ms)::bigint AS total
    FROM test_results r WHERE r.run_id = l.run_id AND r.suite_key = l.suite_key AND r.os = l.os) a ON true
WHERE l.run_id = ANY($1)
ORDER BY l.run_id, l.position`, ids, failedOutcomes)
	if err != nil {
		return err
	}
	type legKey struct{ run, suite, os string }
	legs := map[legKey]*lgtmv1.TestLeg{}
	for rows.Next() {
		var runID, state string
		var unmet []byte
		var items int32
		var failed, done, total int64
		leg := &lgtmv1.TestLeg{}
		var suiteBudget *int64
		if err := rows.Scan(&runID, &leg.SuiteKey, &leg.Os, &state, &unmet, &items, &suiteBudget, &failed, &done, &total); err != nil {
			rows.Close()
			return err
		}
		leg.State = legState(state)
		leg.Items = uint32(items)
		leg.ItemsFailed = uint32(failed)
		leg.TestMilliseconds = uint64(total)
		if suiteBudget != nil {
			value := uint64(*suiteBudget)
			leg.SuiteBudgetMilliseconds = &value
		}
		var needs []need
		if json.Unmarshal(unmet, &needs) == nil {
			for _, n := range needs {
				leg.Unmet = append(leg.Unmet, &lgtmv1.TestNeed{Kind: lgtmv1.TestNeedKind(n.Kind), Value: n.Value})
			}
		}
		run := byID[runID]
		run.Legs = append(run.Legs, leg)
		run.Items += uint32(items)
		run.ItemsDone += uint32(done)
		run.ItemsFailed += uint32(failed)
		run.TestMilliseconds += uint64(total)
		legs[legKey{runID, leg.SuiteKey, leg.Os}] = leg
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	rows, err = q.Query(ctx, `
SELECT j.run_id, j.suite_key, j.os, j.id, coalesce(j.machine_id, ''), j.state, j.item_count, j.prepare_ms, j.wall_ms, j.planned_ms, j.kind,coalesce(j.fault,''),coalesce(j.output,''), j.memory_wait_gib,
       greatest(j.archived_items_done, (SELECT count(*) FROM test_results r WHERE r.job_id = j.id))
FROM test_jobs j WHERE j.run_id = ANY($1) AND (j.kind = 'part' OR j.state='errored' OR (j.state='queued' AND j.memory_wait_since IS NOT NULL))
ORDER BY j.created_at, j.id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var runID, suite, os, state, kind, fault, detail string
		var items int32
		var prepare *int32
		var wall, memoryGiB *int64
		var done int64
		part := &lgtmv1.TestPart{}
		if err := rows.Scan(&runID, &suite, &os, &part.Id, &part.ClientId, &state, &items, &prepare, &wall, &part.PlannedMilliseconds, &kind, &fault, &detail, &memoryGiB, &done); err != nil {
			return err
		}
		if leg := legs[legKey{runID, suite, os}]; leg != nil && state == "errored" && fault != "" {
			leg.SetupError = strings.TrimSpace(stateWord(fault, "TEST_JOB_FAULT_") + " " + outputTail(detail))
		}
		if leg := legs[legKey{runID, suite, os}]; leg != nil && state == "queued" && memoryGiB != nil && len(leg.Unmet) == 0 {
			leg.Unmet = append(leg.Unmet, &lgtmv1.TestNeed{Kind: lgtmv1.TestNeedKind_TEST_NEED_KIND_MEMORY, Value: strconv.FormatInt(*memoryGiB, 10)})
		}
		if kind != "part" {
			continue
		}
		part.Items = uint32(items)
		part.ItemsDone = uint32(done)
		part.State = partState(state, done)
		if prepare != nil {
			value := uint32(*prepare)
			part.PrepareMilliseconds = &value
		}
		if wall != nil {
			value := uint64(*wall)
			part.WallMilliseconds = &value
		}
		if leg := legs[legKey{runID, suite, os}]; leg != nil {
			leg.Parts = append(leg.Parts, part)
		}
	}
	return rows.Err()
}

func runState(state string) lgtmv1.TestRunState {
	switch state {
	case runQueued:
		return lgtmv1.TestRunState_TEST_RUN_STATE_QUEUED
	case runRunning:
		return lgtmv1.TestRunState_TEST_RUN_STATE_RUNNING
	case legPassed:
		return lgtmv1.TestRunState_TEST_RUN_STATE_PASSED
	case legFailed:
		return lgtmv1.TestRunState_TEST_RUN_STATE_FAILED
	case legOverBudget:
		return lgtmv1.TestRunState_TEST_RUN_STATE_OVER_BUDGET
	case legNoMachineFits:
		return lgtmv1.TestRunState_TEST_RUN_STATE_NO_MACHINE_FITS
	case legStopped:
		return lgtmv1.TestRunState_TEST_RUN_STATE_STOPPED
	case legErrored:
		return lgtmv1.TestRunState_TEST_RUN_STATE_ERRORED
	}
	return lgtmv1.TestRunState_TEST_RUN_STATE_UNSPECIFIED
}

func legState(state string) lgtmv1.TestLegState {
	switch state {
	case legWaiting:
		return lgtmv1.TestLegState_TEST_LEG_STATE_WAITING
	case legListing:
		return lgtmv1.TestLegState_TEST_LEG_STATE_LISTING
	case legRunning:
		return lgtmv1.TestLegState_TEST_LEG_STATE_RUNNING
	case legPassed:
		return lgtmv1.TestLegState_TEST_LEG_STATE_PASSED
	case legFailed:
		return lgtmv1.TestLegState_TEST_LEG_STATE_FAILED
	case legOverBudget:
		return lgtmv1.TestLegState_TEST_LEG_STATE_OVER_BUDGET
	case legNoMachineFits:
		return lgtmv1.TestLegState_TEST_LEG_STATE_NO_MACHINE_FITS
	case legNotAffected:
		return lgtmv1.TestLegState_TEST_LEG_STATE_NOT_AFFECTED
	case legStopped:
		return lgtmv1.TestLegState_TEST_LEG_STATE_STOPPED
	case legErrored:
		return lgtmv1.TestLegState_TEST_LEG_STATE_ERRORED
	}
	return lgtmv1.TestLegState_TEST_LEG_STATE_UNSPECIFIED
}

func partState(state string, done int64) lgtmv1.TestPartState {
	switch state {
	case "queued":
		return lgtmv1.TestPartState_TEST_PART_STATE_QUEUED
	case "sent":
		if done == 0 {
			return lgtmv1.TestPartState_TEST_PART_STATE_PREPARING
		}
		return lgtmv1.TestPartState_TEST_PART_STATE_RUNNING
	case "finished", "stopped":
		return lgtmv1.TestPartState_TEST_PART_STATE_FINISHED
	case "moved":
		return lgtmv1.TestPartState_TEST_PART_STATE_MOVED
	case "errored":
		return lgtmv1.TestPartState_TEST_PART_STATE_ERRORED
	}
	return lgtmv1.TestPartState_TEST_PART_STATE_UNSPECIFIED
}

func hexText(data []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, len(data)*2)
	for _, b := range data {
		out = append(out, digits[b>>4], digits[b&0x0f])
	}
	return string(out)
}

// digestText is the hexadecimal SHA-256 of a text.
func digestText(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hexText(sum[:])
}

func legacyTestAssignment(raw string) bool {
	var titles []string
	return json.Unmarshal([]byte(raw), &titles) == nil && slices.ContainsFunc(titles, importscope.TestExecution)
}
