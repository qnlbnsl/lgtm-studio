package testruns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/foldertarget"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// Compare only completed runs. A base may already have been tested by an
// import, another builder or a scheduled run. Serialize reservations and
// completion per repository so a concurrent waiter cannot miss its result.
func (p *Part) compareCompletedRun(ctx context.Context, tx *store.Tx, id, repo, outcome string) error {
	var clean, candidate bool
	err := tx.QueryRow(ctx, `SELECT scope=2 AND NOT with_changes AND commit IS NOT NULL,
 base_commit<>'' AND project_id IS NOT NULL FROM test_runs WHERE id=$1`, id).Scan(&clean, &candidate)
	if err != nil {
		return err
	}
	candidate = candidate && outcome == legFailed
	if !clean && !candidate {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-comparison:' || $1::text, 0))", repo); err != nil {
		return err
	}
	if candidate {
		if err := p.compareCandidate(ctx, tx, id, repo, true); err != nil {
			return err
		}
	}
	if !clean {
		return nil
	}
	ids, err := collectStrings(ctx, tx, `SELECT DISTINCT c.run_id FROM test_run_comparisons c JOIN test_runs r ON r.id=c.run_id
 WHERE c.base_run_id=$1 AND r.comparison_problem='' ORDER BY c.run_id`, id)
	if err != nil {
		return err
	}
	for _, waiting := range ids {
		if err := p.settleComparison(ctx, tx, waiting, repo); err != nil {
			return err
		}
	}
	return nil
}

// The builder hears about its failures at once. After that notice, it is
// still waiting until all bases finish or one rules out acceptance.
const pendingComparison = `(r.comparison_problem='' AND EXISTS (
 SELECT 1 FROM test_run_comparisons c JOIN test_runs b ON b.id=c.base_run_id
 WHERE c.run_id=r.id AND b.finished_at IS NULL))`

func (p *Part) settleComparison(ctx context.Context, tx *store.Tx, id, repo string) error {
	var bell bool
	if err := tx.QueryRow(ctx, "SELECT bell FROM test_runs WHERE id=$1", id).Scan(&bell); err != nil {
		return err
	}
	if err := p.compareCandidate(ctx, tx, id, repo, false); err != nil {
		return err
	}
	// A pending notice already contains the latest state if the base was
	// faster than delivery. Intermediate completions must not repeat it.
	tag, err := tx.Exec(ctx, `UPDATE test_runs AS r SET notice_pending=agent_id IS NOT NULL
 WHERE id=$1 AND NOT `+pendingComparison, id)
	if err != nil || tag.RowsAffected() == 0 {
		return err
	}
	if bell {
		if err := tx.QueryRow(ctx, "SELECT bell FROM test_runs WHERE id=$1", id).Scan(&bell); err != nil {
			return err
		}
		if !bell {
			if err := tx.RecordOnce(store.ChangeRef{Topic: bellTopic, Key: id, Change: store.Removed}); err != nil {
				return err
			}
		}
	}
	return recordRun(tx, repo, id)
}

// A failed attempt releases its waiters. A subsequent request can retry,
// with a rolling limit per base, suite and definition.
const baseAttemptLimit = 3

// Record the reason while the latest attempt and its outcome are still available.
func baseLimit(ctx context.Context, tx *store.Tx, id, key string) (bool, error) {
	states, err := collectStrings(ctx, tx, `SELECT b.state FROM test_runs r JOIN test_runs b
 ON b.repository_id=r.repository_id AND b.commit=r.base_commit AND b.definition_sha256=r.definition_sha256
 WHERE r.id=$1 AND b.comparison_suite=$2 AND b.created_at >= $3
 ORDER BY b.created_at DESC,b.id LIMIT $4`, id, key, time.Now().Add(-time.Hour), baseAttemptLimit)
	if err != nil || len(states) < baseAttemptLimit {
		return false, err
	}
	reason := fmt.Sprintf("Limit reached for %s after %d base runs in one hour. The latest run ended with %s and has no complete results.", key, baseAttemptLimit, strings.ReplaceAll(states[0], "_", " "))
	_, err = tx.Exec(ctx, `UPDATE test_runs SET comparison_limited=true,comparison_problem=$2 WHERE id=$1`, id, reason)
	return true, err
}

func comparisonProblem(ctx context.Context, tx *store.Tx, id, problem string) error {
	_, err := tx.Exec(ctx, `UPDATE test_runs SET comparison_problem=$2 WHERE id=$1 AND comparison_problem=''`, id, problem)
	return err
}

func unavailableBase(ctx context.Context, tx *store.Tx, id, key, reason string) error {
	if limited, err := baseLimit(ctx, tx, id, key); err != nil || limited {
		return err
	}
	return comparisonProblem(ctx, tx, id, key+": "+reason)
}

type comparisonBase struct {
	ID   string
	Open bool
}

// After the first check, only the run linked to this suite can supply evidence.
func linkedBase(ctx context.Context, tx *store.Tx, id, key string) (comparisonBase, error) {
	var result comparisonBase
	err := tx.QueryRow(ctx, `SELECT b.id,b.finished_at IS NULL FROM test_run_comparisons c
 JOIN test_runs r ON c.run_id=r.id JOIN test_runs b ON b.id=c.base_run_id
 WHERE r.id=$1 AND c.suite_key=$2 AND b.repository_id=r.repository_id AND b.commit=r.base_commit
 AND b.definition_sha256=r.definition_sha256 AND b.definition=r.definition AND b.scope=2
 AND NOT b.with_changes AND (b.finished_at IS NULL OR (b.tree_id<>'' AND b.state IN ('passed','failed') AND b.selection_error=''))`, id, key).Scan(&result.ID, &result.Open)
	return result, err
}

// Reuse only an open run or one with complete results for every platform.
func existingBase(ctx context.Context, tx *store.Tx, id, base string, suite Suite) (comparisonBase, error) {
	key := suite.Key
	rows, err := tx.Query(ctx, `SELECT b.id, b.finished_at IS NULL AS open FROM test_runs r JOIN test_runs b ON b.repository_id=r.repository_id
 AND b.definition_sha256=r.definition_sha256 AND b.definition=r.definition
 WHERE r.id=$1 AND b.id<>r.id AND b.commit=$2 AND NOT b.with_changes AND b.scope=2 AND b.class<>'mutation'
 AND (b.comparison_suite=$3 OR EXISTS (SELECT 1 FROM test_legs l WHERE l.run_id=b.id AND l.suite_key=$3))
 AND (b.finished_at IS NULL OR (b.selection_error='' AND b.tree_id<>'' AND b.state IN ('passed','failed')
 AND EXISTS (SELECT 1 FROM test_results i WHERE i.run_id=b.id AND i.suite_key=$3)))
 ORDER BY b.finished_at IS NULL,b.created_at DESC,b.id`, id, base, key)
	if err != nil {
		return comparisonBase{}, err
	}
	runs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[comparisonBase])
	if err != nil {
		return comparisonBase{}, err
	}
	for _, b := range runs {
		if b.Open {
			return b, nil
		}
		complete := true
		for _, os := range suite.OS {
			leg, err := comparisonLeg(ctx, tx, b.ID, key, os)
			if err != nil {
				return comparisonBase{}, err
			}
			if _, ok := leg.failures(); !ok {
				complete = false
				break
			}
		}
		if complete {
			return b, nil
		}
	}
	return comparisonBase{}, nil
}

// Pin the commit before asking the attached checkout to pack it.
func (p *Part) startBase(ctx context.Context, tx *store.Tx, id, repo, project, base, key string) (string, error) {
	if limited, err := baseLimit(ctx, tx, id, key); err != nil || limited {
		return "", err
	}
	var machine, folder string
	var roots []string
	pack := &linkv1.PackTestSource{Commit: base}
	err := tx.QueryRow(ctx, `SELECT f.id,f.machine_id,f.resolved_path,f.first_commit,f.root_commits,r.main_branch
 FROM projects p JOIN repositories r ON p.repository_id=r.id
 JOIN repository_folders f ON f.id=p.folder_id AND f.machine_id=p.machine_id AND f.repository_id=r.id
 WHERE p.id=$1`, project).Scan(&folder, &machine, &pack.ResolvedPath, &pack.FirstCommit, &roots, &pack.Branch)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", comparisonProblem(ctx, tx, id, "Studio could not start the base run for "+key+".")
	}
	if err != nil {
		return "", err
	}
	// A report already holds the test machine. Avoid waiting on a second
	// machine in the reverse lock order.
	owner, err := p.registry.TryLock(ctx, tx, machine)
	if errors.Is(err, machines.ErrNoMachine) || (err == nil && owner.Approval != machines.ApprovalApproved) {
		return "", comparisonProblem(ctx, tx, id, "Studio could not start the base run for "+key+".")
	}
	if err != nil {
		return "", err
	}
	pack.FolderTarget = foldertarget.Attached(folder, roots)
	pack.RunId, err = store.NewID()
	if err != nil {
		return "", err
	}
	_, err = tx.Exec(ctx, `INSERT INTO test_runs(id,repository_id,class,scope,commit,tree_id,with_changes,source_bytes,
 source_sha256,definition,definition_sha256,definition_differs,state,packing_machine_id,requested_suites,comparison_suite)
 SELECT $2,repository_id,'check',2,$3,'',false,0,$7,definition,definition_sha256,false,'queued',$4,$5,$6 FROM test_runs WHERE id=$1`,
		id, pack.RunId, base, machine, []string{key}, key, []byte{})
	if err != nil {
		return "", err
	}
	if _, err := p.commands.EnqueueCommand(ctx, tx, machine, &linkv1.Command{Action: &linkv1.Command_PackTestSource{PackTestSource: pack}}, commandLifetime); err != nil {
		return "", err
	}
	return pack.RunId, recordRun(tx, repo, pack.RunId)
}

type comparedLeg struct {
	state   string
	items   int
	results map[string]int32
}

// Read actual item outcomes, never the truncated notice or an agent's summary.
func comparisonLeg(ctx context.Context, tx *store.Tx, id, key, os string) (comparedLeg, error) {
	var l comparedLeg
	err := tx.QueryRow(ctx, `SELECT state,items FROM test_legs l
WHERE run_id=$1 AND suite_key=$2 AND os=$3 AND state IN ('passed','failed')
  AND items>0 AND items=archived_items_done
  AND (suite_budget_ms IS NULL OR suite_budget_ms >=
       (SELECT sum(archived_test_ms) FROM test_legs WHERE run_id=$1 AND suite_key=$2))`, id, key, os).Scan(&l.state, &l.items)
	if errors.Is(err, pgx.ErrNoRows) {
		return l, nil
	}
	if err != nil {
		return l, err
	}
	rows, err := tx.Query(ctx, `SELECT item,outcome FROM test_results
WHERE run_id=$1 AND suite_key=$2 AND os=$3 AND duration_ms<=budget_ms`, id, key, os)
	if err != nil {
		return l, err
	}
	defer rows.Close()
	l.results = map[string]int32{}
	for rows.Next() {
		var name string
		var outcome int32
		if err := rows.Scan(&name, &outcome); err != nil {
			return l, err
		}
		l.results[name] = outcome
	}
	return l, rows.Err()
}

func (l comparedLeg) failures() ([]string, bool) {
	if l.items == 0 || len(l.results) != l.items {
		return nil, false
	}
	var names []string
	for name, outcome := range l.results {
		if strings.TrimSpace(name) == "" || strings.HasSuffix(name, " [build failed]") {
			return nil, false
		}
		switch linkv1.TestItemOutcome(outcome) {
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED, linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_SKIPPED:
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED:
			names = append(names, name)
		default:
			return nil, false
		}
	}
	slices.Sort(names)
	return names, (l.state == legFailed) == (len(names) > 0)
}

// Check every available result before starting or waiting for more work.
// A definitive failure in any suite settles the entire comparison.
func (p *Part) compareCandidate(ctx context.Context, tx *store.Tx, id, repo string, initial bool) error {
	var base, text, class, project string
	var scoped bool
	err := tx.QueryRow(ctx, `SELECT base_commit,definition,class,project_id,scope=1 AND changed_paths_known FROM test_runs
 WHERE id=$1 AND state='failed' AND finished_at IS NOT NULL AND accepted_failures='[]' AND project_id IS NOT NULL
 AND selection_error='' AND tree_id<>'' AND base_commit<>''
 AND (class='check' OR (class='full' AND scope=2 AND NOT with_changes AND commit<>''))
 AND NOT EXISTS (SELECT 1 FROM test_legs WHERE run_id=$1 AND state<>'not_affected'
     AND (state NOT IN ('passed','failed') OR items=0 OR items<>archived_items_done))
 AND NOT EXISTS (SELECT 1 FROM test_results WHERE run_id=$1 AND (outcome NOT IN (1,2,3) OR duration_ms>budget_ms))`, id).Scan(&base, &text, &class, &project, &scoped)
	if errors.Is(err, pgx.ErrNoRows) {
		return comparisonProblem(ctx, tx, id, "A base comparison cannot excuse incomplete, unsupported or over-budget results.")
	}
	if err != nil {
		return err
	}
	def, err := ParseDefinition(text)
	if err != nil {
		return err
	}
	var accepted []*webv1.AcceptedTestFailure
	var needed []string
	var pending bool
	linkBase := func(key, baseID string) error {
		_, err := tx.Exec(ctx, `INSERT INTO test_run_comparisons(run_id,suite_key,base_run_id) VALUES($1,$2,$3)`, id, key, baseID)
		return err
	}
	for _, suite := range def.Suites {
		var compare bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM test_legs WHERE run_id=$1 AND suite_key=$2 AND state='failed')
 OR EXISTS (SELECT 1 FROM test_results WHERE run_id=$1 AND suite_key=$2 AND outcome=3)`, id, suite.Key).Scan(&compare)
		if err != nil {
			return err
		}
		if !compare && class != "full" {
			continue
		}
		var baseID string
		if compare {
			if suite.WholeCommand {
				return comparisonProblem(ctx, tx, id, "The command for "+suite.Key+" does not identify individual test failures.")
			}
			var run comparisonBase
			if initial {
				run, err = existingBase(ctx, tx, id, base, suite)
				if err == nil && run.ID != "" {
					err = linkBase(suite.Key, run.ID)
				}
			} else {
				run, err = linkedBase(ctx, tx, id, suite.Key)
				if errors.Is(err, pgx.ErrNoRows) {
					return unavailableBase(ctx, tx, id, suite.Key, "The base did not finish with usable results.")
				}
			}
			if err != nil {
				return err
			}
			switch {
			case run.ID == "":
				needed = append(needed, suite.Key)
			case run.Open:
				pending = true
			default:
				baseID = run.ID
			}
		}
		for _, os := range suite.OS {
			names, reason, err := comparePlatform(ctx, tx, id, baseID, suite, os, scoped)
			if err != nil {
				return err
			}
			if reason != "" {
				if reason == incompleteBase {
					return unavailableBase(ctx, tx, id, suite.Key, reason)
				}
				return comparisonProblem(ctx, tx, id, suite.Key+" on "+os+": "+reason)
			}
			if len(names) > 0 {
				accepted = append(accepted, &webv1.AcceptedTestFailure{SuiteKey: suite.Key, Os: os, Tests: names, BaseCommit: base, BaseRunId: baseID, RunId: id})
			}
		}
	}
	for _, key := range needed {
		baseID, err := p.startBase(ctx, tx, id, repo, project, base, key)
		if err != nil || baseID == "" {
			return err
		}
		if err := linkBase(key, baseID); err != nil {
			return err
		}
	}
	if pending || len(needed) > 0 || len(accepted) == 0 {
		return nil
	}
	data, err := json.Marshal(accepted)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE test_runs SET accepted_failures=$2,full_certified=(class='full'), bell=false WHERE id=$1`, id, string(data))
	if err != nil {
		return err
	}
	if class == "check" {
		// Require the usual proof for indexed logic. An already failing item
		// cannot be credited with catching a mutation.
		if err := p.startMutationProof(ctx, tx, id); err != nil {
			return err
		}
	}
	return recordRun(tx, repo, id)
}

const incompleteBase = "The base results are incomplete."

// A full project run also has to establish complete coverage on its passing
// platforms. Compare every suite with failures or skips.
func comparePlatform(ctx context.Context, tx *store.Tx, id, baseID string, suite Suite, os string, scoped bool) ([]string, string, error) {
	current, err := comparisonLeg(ctx, tx, id, suite.Key, os)
	if err != nil {
		return nil, "", err
	}
	names, ok := current.failures()
	if !ok {
		return nil, "The current results are incomplete or lack individual test names.", nil
	}
	if !scoped {
		for _, entry := range suite.Index {
			for _, item := range entry.Items {
				if current.results[item] == 0 {
					return nil, "The current results are incomplete.", nil
				}
			}
		}
	}
	if baseID == "" {
		return nil, "", nil
	}
	previous, err := comparisonLeg(ctx, tx, baseID, suite.Key, os)
	if err != nil {
		return nil, "", err
	}
	if _, ok := previous.failures(); !ok {
		return nil, incompleteBase, nil
	}
	for item, outcome := range current.results {
		if previous.results[item] == outcome {
			continue
		}
		switch linkv1.TestItemOutcome(outcome) {
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED:
			return nil, "A test failed that did not fail on the base: " + item, nil
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_SKIPPED:
			if _, present := previous.results[item]; !present {
				return nil, "The new test " + item + " was skipped. The result cannot show whether its own code skipped it from the start, so it blocks completion.", nil
			}
			return nil, "A test was skipped that was not skipped on the base: " + item, nil
		}
	}
	// Indexed checks list the entire suite before applying the selection.
	// An unselected passing test must still appear in that catalog.
	if scoped && len(suite.Index) > 0 {
		var vanished bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM test_results b
 WHERE b.run_id=$1 AND b.suite_key=$2 AND b.os=$3 AND NOT EXISTS (
   SELECT 1 FROM test_jobs j JOIN test_listed_items i ON i.job_id=j.id
   WHERE j.run_id=$4 AND j.suite_key=b.suite_key AND j.os=b.os
     AND j.kind='list' AND j.state='finished' AND i.item=b.item))`, baseID, suite.Key, os, id).Scan(&vanished)
		if vanished {
			return nil, "A test from the base vanished from the catalog.", nil
		}
		return names, "", err
	}
	for item := range previous.results {
		if current.results[item] == 0 {
			return nil, "A test from the base vanished: " + item, nil
		}
	}
	return names, "", nil
}
