package board

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

type taskTestEvidence struct {
	RunID          string
	TestMS, WallMS int64
	Failed         bool
	Proof          string
	ChangedTests   []string
	Accepted       []*webv1.AcceptedTestFailure
}

// testGateInstalled lets the Board part also run with its own isolated schema.
func testGateInstalled(ctx context.Context, q querier) (bool, error) {
	var installed bool
	err := q.QueryRow(ctx, `SELECT to_regclass('test_task_runs') IS NOT NULL`).Scan(&installed)
	return installed, err
}

// namesReviewedCommit reports whether a reviewer changed no file and named the very commit that it
// reviewed. That commit is its author's work, which passed its own gate, so the review needs no run
// of its own. The commit of a tests task fails its tests on purpose (issue 2569). The runner names
// the tree only when that commit is the clean head of the reviewer's checkout, so a missing tree
// means that the reviewer may have read something else.
func namesReviewedCommit(ctx context.Context, q querier, task taskRow, req *linkv1.FinishTaskRequest) (bool, error) {
	if task.Kind != linkv1.TaskKind_TASK_KIND_REVIEW || task.SubjectID == nil || req.GetCommit() == "" ||
		!commitForm.MatchString(req.GetTreeId()) || len(req.GetFilesChanged()) > 0 {
		return false, nil
	}
	var same bool
	err := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM tasks WHERE id=$1 AND project_id=$2 AND commit=$3)", *task.SubjectID, task.ProjectID, req.GetCommit()).Scan(&same)
	return same, err
}

func taskRun(ctx context.Context, tx *store.Tx, task taskRow, req *linkv1.FinishTaskRequest) (*taskTestEvidence, error) {
	if reviewed, err := namesReviewedCommit(ctx, tx, task, req); err != nil || reviewed {
		return nil, err
	}
	if (task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW && req.GetCommit() == "" && len(req.GetFilesChanged()) == 0) ||
		(task.Kind == linkv1.TaskKind_TASK_KIND_OTHER && req.GetCommit() == "" && len(req.GetFilesChanged()) == 0) {
		return nil, nil
	}
	settings, err := sprintSettings(ctx, tx, task.SprintID)
	if err != nil || !settings.GetTests() {
		return nil, err
	}
	installed, err := testGateInstalled(ctx, tx)
	if err != nil || !installed {
		return nil, err
	}
	const refusal = linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED
	if req.GetCommit() == "" || !commitForm.MatchString(req.GetTreeId()) {
		return nil, refuse(refusal, "The task needs a commit and its tree before the server can look up a test run.")
	}
	testsFirst := task.Kind == linkv1.TaskKind_TASK_KIND_TESTS && settings.GetTestsFirst()
	found, err := matchingTaskRun(ctx, tx, task, req, testsFirst)
	if err != nil {
		return nil, err
	}
	if found != nil {
		found.ChangedTests, err = changedFrozenTests(ctx, tx, task, found.RunID)
		return found, err
	}
	var newestID, newestState, proof, problem string
	var findings []string
	var selection testdefinition.Selection
	var hashes map[string]string
	var unknownBase, indexed bool
	err = tx.QueryRow(ctx, `
SELECT r.id, r.state, r.mutation_state, r.mutation_findings, r.selection_error,
       coalesce(r.selection,'{}'), r.logic_hashes, NOT r.changed_paths_known, r.test_files <> '{}'
FROM test_runs r JOIN projects p USING (repository_id)
WHERE p.id = $1 AND r.tree_id = $2 AND r.class <> 'mutation' AND r.comparison_suite='' ORDER BY r.created_at DESC, r.id DESC LIMIT 1`,
		task.ProjectID, req.GetTreeId()).Scan(&newestID, &newestState, &proof, &findings, &problem, &selection, &hashes, &unknownBase, &indexed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(refusal, "No test run exists for the tree of this commit in this repository.")
	}
	if err != nil {
		return nil, err
	}
	missing := missingLogic(selection, hashes)
	switch {
	case problem != "":
		return nil, refuse(refusal, problem)
	case indexed && unknownBase:
		return nil, refuse(refusal, "The indexed run has no known change list. Run the checks from a worktree with a known merge base and a bounded diff.")
	case len(selection.Uncovered) > 0:
		return nil, refuse(refusal, fmt.Sprintf("No approved test covers %q. Propose an index entry or request an exact file waiver.", selection.Uncovered[0]))
	case indexed && missing != "":
		return nil, refuse(refusal, fmt.Sprintf("The held source lacks changed logic at %q. Check export-ignore or rerun with a runner that reports Git deletions.", missing))
	case proof == "pending" || proof == "inconclusive" || proof == "failed":
		return nil, refuse(refusal, "Mutation proof is "+proof+". "+strings.Join(findings, " "))
	}
	need := "A passing run or named failures verified on the merge base are required. Check read_test_run for the comparison."
	if testsFirst {
		need = "A run with a failed test item is required before the implementation."
	}
	return nil, refuse(refusal, "The newest test run of this commit's tree is "+newestID+" and its state is "+
		strings.ReplaceAll(newestState, "_", " ")+". "+need+" One run must cover exactly the required tests, suites and operating systems for this change under the current test definition.")
}

// A run of uncommitted work counts for the commit of the same tree. The runner
// computes the changed paths from the merge base. A different base can give
// a different selection even on that tree, so check the task's files as well.
func matchingTaskRun(ctx context.Context, tx querier, task taskRow, req *linkv1.FinishTaskRequest, testsFirst bool) (*taskTestEvidence, error) {
	base := req.GetBaseCommit()
	if !commitForm.MatchString(base) {
		base = ""
	}
	state := "passed"
	if testsFirst {
		state = "failed"
		base = ""
	}
	rows, err := tx.Query(ctx, `
SELECT r.id, r.definition, r.accepted_failures, r.scope = 1 AND r.changed_paths_known, r.changed_paths,
       coalesce(r.selection,'{}'), r.test_files, r.logic_hashes, r.mutation_state, r.changed_paths_known,
       jsonb_object_agg(l.suite_key || '/' || l.os,
           CASE WHEN r.test_files ? l.suite_key THEN
              (SELECT jsonb_object_agg(i.item, i.outcome) FROM test_results i
               WHERE i.run_id = r.id AND i.suite_key = l.suite_key AND i.os = l.os)
           END),
       coalesce((extract(epoch FROM (r.finished_at - r.started_at)) * 1000)::bigint, 0),
       sum(l.archived_test_ms)::bigint,
       array_agg(l.suite_key || '/' || l.os) FILTER (WHERE l.state = 'passed'),
       array_agg(l.suite_key || '/' || l.os) FILTER (WHERE l.state = 'failed' AND EXISTS (
           SELECT FROM test_results i WHERE i.run_id = l.run_id AND i.suite_key = l.suite_key
             AND i.os = l.os AND i.outcome = $6))
FROM projects p JOIN test_runs r USING (repository_id)
JOIN test_legs l ON l.run_id = r.id
LEFT JOIN test_definitions d ON d.repository_id = r.repository_id
LEFT JOIN test_repository_presets preset ON preset.repository_id = r.repository_id
WHERE p.id = $1 AND r.tree_id = $2 AND (r.state = $3 OR
 (r.state='failed' AND $7<>'' AND r.base_commit=$7 AND r.accepted_failures<>'[]' AND r.project_id=p.id))
  AND r.comparison_suite=''
  AND r.class <> 'mutation' AND r.selection_error = ''
  AND r.definition_sha256 = coalesce(d.sha256, preset.sha256)
  AND r.definition = coalesce(d.definition, preset.definition)
  AND r.mutation_state IN ('passed','unavailable')
  AND (NOT r.changed_paths_known OR (r.changed_paths @> $4::text[]
       AND (cardinality($5::text[]) = 0 OR r.changed_paths && $5)))
GROUP BY r.id ORDER BY r.finished_at DESC, r.id DESC`,
		task.ProjectID, req.GetTreeId(), state, nonNil(req.GetFilesChanged()), nonNil(task.Files),
		int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED), base)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		found := taskTestEvidence{Failed: testsFirst}
		var definition, accepted string
		var run runCoverage
		if err := rows.Scan(&found.RunID, &definition, &accepted, &run.known, &run.changed, &run.selected, &run.testFiles, &run.hashes, &found.Proof, &run.diff, &run.items, &found.WallMS, &found.TestMS, &run.passed, &run.failed); err != nil {
			return nil, err
		}
		if !testsFirst && accepted != "[]" {
			if err := json.Unmarshal([]byte(accepted), &found.Accepted); err != nil {
				return nil, err
			}
			run.accepted = len(found.Accepted) > 0
		}
		if (testsFirst || run.accepted) != (len(run.failed) > 0) {
			continue
		}
		parsed, err := testdefinition.Parse(definition)
		if err != nil {
			continue
		}
		if run.covers(parsed, task.Files, req.GetFilesChanged()) {
			return &found, nil
		}
	}
	return nil, rows.Err()
}

type runCoverage struct {
	known, diff, accepted   bool
	selected                testdefinition.Selection
	hashes                  map[string]string
	testFiles               map[string]map[string][]string
	items                   map[string]map[string]int32
	changed, passed, failed []string
}

// Earlier runs inferred "deleted" from archive absence. They cannot prove
// that export-ignore did not hide a logic change, even on the same tree.
func missingLogic(selection testdefinition.Selection, hashes map[string]string) string {
	for _, path := range selection.Logic {
		if hash := hashes[path]; hash != "git-deleted" && len(strings.TrimPrefix(hash, "symlink:")) != 64 {
			return path
		}
	}
	return ""
}

// With no runner diff the scheduler runs every suite. Otherwise use its path
// matcher. Unaffected legs cannot stand in for a required suite or platform.
// For tests written first, the failed item must belong to a suite of this task.
func (run runCoverage) covers(definition testdefinition.Definition, assigned, reported []string) bool {
	files := reported
	if len(files) == 0 {
		files = assigned
	}
	selection := run.selected
	indexed := slices.ContainsFunc(definition.Suites, func(s testdefinition.Suite) bool { return len(s.Index) > 0 })
	if indexed && (selection.Suites == nil || !run.diff) {
		// An unknown base can run the full suite, but it cannot establish
		// which changed logic the server needed to mutate.
		return false
	}
	if selection.Suites == nil || (!run.diff && !run.known) {
		paths := run.changed
		if !run.known && !run.diff {
			paths = files
		}
		var err error
		selection, err = definition.Select(paths, nil)
		if err != nil {
			return false
		}
	}
	// The runner diff is authoritative. A task report can establish relevance
	// but cannot exclude an uncovered file, even for a suite-only definition.
	if len(selection.Uncovered) > 0 || indexed && missingLogic(selection, run.hashes) != "" {
		return false
	}
	// A nonempty, known change consisting solely of exempt paths still
	// needs a held snapshot. An empty diff cannot stand in for a task.
	if run.known && len(selection.Suites) == 0 {
		return len(run.changed) > 0 && len(run.passed) == 0 && len(run.failed) == 0
	}
	var required []string
	var relevant bool
	for _, suite := range definition.Suites {
		items, affected := selection.Suites[suite.Key]
		if run.known && !affected {
			continue
		}
		if !run.known {
			for _, entry := range suite.Index {
				items = append(items, entry.Items...)
			}
			slices.Sort(items)
			items = slices.Compact(items)
		}
		for _, os := range suite.OS {
			leg := suite.Key + "/" + os
			required = append(required, leg)
			if len(suite.Index) > 0 {
				actual := run.items[leg]
				if len(items) == 0 || (run.known && len(actual) != len(items)) {
					return false
				}
				for _, item := range items {
					outcome := linkv1.TestItemOutcome(actual[item])
					failed := outcome == linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED
					verifiedSkip := run.accepted && outcome == linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_SKIPPED
					if outcome != linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED && !verifiedSkip && !(failed && slices.Contains(run.failed, leg)) {
						return false
					}
					if (run.accepted || len(run.failed) == 0 || failed) && run.related(suite, item, files) {
						relevant = true
					}
				}
				continue
			}
			if run.accepted || len(run.failed) == 0 || slices.Contains(run.failed, leg) {
				relevant = relevant || len(files) == 0 || len(suite.MatchingPaths(files)) != 0
			}
		}
	}
	ran := append(slices.Clone(run.passed), run.failed...)
	slices.Sort(required)
	slices.Sort(ran)
	return relevant && slices.Equal(required, ran)
}

// A failed item in the right suite can still belong to another task.
func (run runCoverage) related(suite testdefinition.Suite, item string, files []string) bool {
	if len(files) == 0 {
		return true
	}
	for _, file := range files {
		if slices.Contains(run.testFiles[suite.Key][file], item) {
			return true
		}
	}
	for _, entry := range suite.Index {
		if slices.Contains(entry.Items, item) && len((testdefinition.Suite{Paths: entry.Paths}).MatchingPaths(files)) != 0 {
			return true
		}
	}
	return false
}
