package testruns

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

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
	var base, project, text string
	var clean bool
	err := tx.QueryRow(ctx, `SELECT base_commit,coalesce(project_id,''),definition,
 scope=2 AND NOT with_changes AND commit IS NOT NULL FROM test_runs WHERE id=$1`, id).Scan(&base, &project, &text, &clean)
	if err != nil {
		return err
	}
	candidate := outcome == legFailed && base != "" && project != ""
	if !clean && !candidate {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('lgtm-test-comparison:' || $1::text, 0))", repo); err != nil {
		return err
	}
	if candidate {
		def, err := ParseDefinition(text)
		if err != nil {
			return err
		}
		keys, err := collectStrings(ctx, tx, `SELECT DISTINCT suite_key FROM test_legs WHERE run_id=$1 AND state='failed' ORDER BY suite_key`, id)
		if err != nil {
			return err
		}
		for _, key := range keys {
			suite, ok := findSuite(def, key)
			if !ok || suite.WholeCommand {
				continue
			}
			baseID, err := p.baseRun(ctx, tx, id, repo, project, base, key)
			if err != nil {
				return err
			}
			if baseID == "" {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO test_run_comparisons(run_id,suite_key,base_run_id) VALUES($1,$2,$3)`, id, key, baseID); err != nil {
				return err
			}
		}
		if err := p.acceptComparison(ctx, tx, id, repo); err != nil {
			return err
		}
	}
	if !clean {
		return nil
	}
	ids, err := collectStrings(ctx, tx, `SELECT DISTINCT run_id FROM test_run_comparisons WHERE base_run_id=$1 ORDER BY run_id`, id)
	if err != nil {
		return err
	}
	for _, waiting := range ids {
		if err := p.acceptComparison(ctx, tx, waiting, repo); err != nil {
			return err
		}
	}
	return nil
}

// A comparison always runs the whole suite, including all its platforms.
// Pin the commit before asking the attached checkout to pack it.
func (p *Part) baseRun(ctx context.Context, tx *store.Tx, id, repo, project, base, key string) (string, error) {
	var existing string
	err := tx.QueryRow(ctx, `SELECT b.id FROM test_runs r JOIN test_runs b ON b.repository_id=r.repository_id
 AND b.definition_sha256=r.definition_sha256 AND b.definition=r.definition
 WHERE r.id=$1 AND b.id<>r.id AND b.commit=$2 AND NOT b.with_changes AND b.scope=2 AND b.class<>'mutation'
 AND (b.comparison_suite=$3 OR (b.selection_error='' AND b.state IN ('passed','failed','running','queued')
 AND EXISTS (SELECT 1 FROM test_legs l WHERE l.run_id=b.id AND l.suite_key=$3)))
 ORDER BY b.created_at,b.id LIMIT 1`, id, base, key).Scan(&existing)
	if !errors.Is(err, pgx.ErrNoRows) {
		return existing, err
	}
	var machine, folder string
	var roots []string
	pack := &linkv1.PackTestSource{Commit: base}
	err = tx.QueryRow(ctx, `SELECT f.id,f.machine_id,f.resolved_path,f.first_commit,f.root_commits,r.main_branch
 FROM projects p JOIN repositories r ON p.repository_id=r.id
 JOIN repository_folders f ON f.id=p.folder_id AND f.machine_id=p.machine_id AND f.repository_id=r.id
 WHERE p.id=$1`, project).Scan(&folder, &machine, &pack.ResolvedPath, &pack.FirstCommit, &roots, &pack.Branch)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	// A report already holds the test machine. Avoid waiting on a second
	// machine in the reverse lock order.
	owner, err := p.registry.TryLock(ctx, tx, machine)
	if errors.Is(err, machines.ErrNoMachine) || (err == nil && owner.Approval != machines.ApprovalApproved) {
		return "", nil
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
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED:
		case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED:
			names = append(names, name)
		default:
			return nil, false
		}
	}
	slices.Sort(names)
	return names, (l.state == legFailed) == (len(names) > 0)
}

func (p *Part) acceptComparison(ctx context.Context, tx *store.Tx, id, repo string) error {
	var base, text, class string
	var scoped bool
	err := tx.QueryRow(ctx, `SELECT base_commit,definition,class,scope=1 AND changed_paths_known FROM test_runs
 WHERE id=$1 AND state='failed' AND finished_at IS NOT NULL AND accepted_failures='[]'
 AND selection_error='' AND tree_id<>'' AND base_commit<>''
 AND (class='check' OR (class='full' AND scope=2 AND NOT with_changes AND commit<>'' AND project_id IS NOT NULL))
 AND NOT EXISTS (SELECT 1 FROM test_legs WHERE run_id=$1 AND state<>'not_affected'
     AND (state NOT IN ('passed','failed') OR items=0 OR items<>archived_items_done))
 AND NOT EXISTS (SELECT 1 FROM test_results WHERE run_id=$1 AND (outcome NOT IN (1,2) OR duration_ms>budget_ms))`, id).Scan(&base, &text, &class, &scoped)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	def, err := ParseDefinition(text)
	if err != nil {
		return err
	}
	var accepted []*webv1.AcceptedTestFailure
	for _, suite := range def.Suites {
		var failed bool
		err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM test_legs WHERE run_id=$1 AND suite_key=$2 AND state='failed')`, id, suite.Key).Scan(&failed)
		if err != nil {
			return err
		}
		if !failed && class != "full" {
			continue
		}
		var baseID string
		if failed {
			if suite.WholeCommand {
				return nil
			}
			err = tx.QueryRow(ctx, `SELECT b.id FROM test_run_comparisons c JOIN test_runs r ON c.run_id=r.id JOIN test_runs b ON b.id=c.base_run_id
 WHERE r.id=$1 AND c.suite_key=$2 AND b.repository_id=r.repository_id AND b.commit=r.base_commit
 AND b.definition_sha256=r.definition_sha256 AND b.definition=r.definition AND b.scope=2
 AND NOT b.with_changes AND b.tree_id<>'' AND b.state='failed' AND b.finished_at IS NOT NULL AND b.selection_error=''`, id, suite.Key).Scan(&baseID)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
		}
		for _, os := range suite.OS {
			names, ok, err := comparePlatform(ctx, tx, id, baseID, suite, os, scoped)
			if err != nil || !ok {
				return err
			}
			if len(names) > 0 {
				accepted = append(accepted, &webv1.AcceptedTestFailure{SuiteKey: suite.Key, Os: os, Tests: names, BaseCommit: base, BaseRunId: baseID, RunId: id})
			}
		}
	}
	if len(accepted) == 0 {
		return nil
	}
	data, err := json.Marshal(accepted)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE test_runs SET accepted_failures=$2,full_certified=(class='full'), notice_pending=agent_id IS NOT NULL WHERE id=$1`, id, string(data))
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

// A full project run also has to establish complete coverage on its passing
// platforms. Only suites with failures need a comparison run.
func comparePlatform(ctx context.Context, tx *store.Tx, id, baseID string, suite Suite, os string, scoped bool) ([]string, bool, error) {
	current, err := comparisonLeg(ctx, tx, id, suite.Key, os)
	if err != nil {
		return nil, false, err
	}
	names, ok := current.failures()
	if !ok {
		return nil, false, nil
	}
	if !scoped {
		for _, entry := range suite.Index {
			for _, item := range entry.Items {
				if current.results[item] == 0 {
					return nil, false, nil
				}
			}
		}
	}
	if baseID == "" {
		return nil, len(names) == 0, nil
	}
	previous, err := comparisonLeg(ctx, tx, baseID, suite.Key, os)
	if err != nil {
		return nil, false, err
	}
	before, ok := previous.failures()
	if !ok || !slices.Equal(names, before) {
		return nil, false, nil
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
		return names, !vanished, err
	}
	for item := range previous.results {
		if current.results[item] == 0 {
			return nil, false, nil
		}
	}
	return names, true, nil
}
