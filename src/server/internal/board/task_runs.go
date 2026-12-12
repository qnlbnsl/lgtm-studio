package board

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

type taskTestEvidence struct {
	RunID          string
	TestMS, WallMS int64
	Failed         bool
}

// testGateInstalled lets the Board part also run with its own isolated schema.
func testGateInstalled(ctx context.Context, q querier) (bool, error) {
	var installed bool
	err := q.QueryRow(ctx, `SELECT to_regclass('test_task_runs') IS NOT NULL`).Scan(&installed)
	return installed, err
}

func taskRun(ctx context.Context, tx *store.Tx, task taskRow, req *linkv1.FinishTaskRequest) (*taskTestEvidence, error) {
	if task.Kind == linkv1.TaskKind_TASK_KIND_REVIEW ||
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
	if found != nil || err != nil {
		return found, err
	}
	var newestID, newestState string
	err = tx.QueryRow(ctx, `
SELECT r.id, r.state FROM test_runs r JOIN projects p USING (repository_id)
WHERE p.id = $1 AND r.tree_id = $2 ORDER BY r.created_at DESC, r.id DESC LIMIT 1`,
		task.ProjectID, req.GetTreeId()).Scan(&newestID, &newestState)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refuse(refusal, "No test run exists for the tree of this commit in this repository.")
	}
	if err != nil {
		return nil, err
	}
	need := "A passing run is required."
	if testsFirst {
		need = "A run with a failed test item is required before the implementation."
	}
	return nil, refuse(refusal, "The newest test run of this commit's tree is "+newestID+" and its state is "+
		strings.ReplaceAll(newestState, "_", " ")+". "+need+" One run must cover exactly the suites and operating systems for this change under the current test definition.")
}

// A run of uncommitted work counts for the commit of the same tree. The client
// computes the changed paths from its worktree base. A different base can give
// a different selection even on that tree, so check the task's files as well.
func matchingTaskRun(ctx context.Context, tx *store.Tx, task taskRow, req *linkv1.FinishTaskRequest, testsFirst bool) (*taskTestEvidence, error) {
	state := "passed"
	if testsFirst {
		state = "failed"
	}
	rows, err := tx.Query(ctx, `
SELECT r.id, r.definition, r.scope = 1 AND r.changed_paths_known, r.changed_paths,
       coalesce((extract(epoch FROM (r.finished_at - r.started_at)) * 1000)::bigint, 0),
       sum(l.archived_test_ms)::bigint,
       array_agg(l.suite_key || '/' || l.os) FILTER (WHERE l.state = 'passed'),
       array_agg(l.suite_key || '/' || l.os) FILTER (WHERE l.state = 'failed' AND EXISTS (
           SELECT FROM test_results i WHERE i.run_id = l.run_id AND i.suite_key = l.suite_key
             AND i.os = l.os AND i.outcome = $6))
FROM projects p JOIN test_runs r USING (repository_id)
JOIN test_legs l ON l.run_id = r.id
LEFT JOIN test_definitions d ON d.repository_id = r.repository_id
WHERE p.id = $1 AND r.tree_id = $2 AND r.state = $3
  AND (d.sha256 IS NULL OR r.definition_sha256 = d.sha256)
  AND (NOT r.changed_paths_known OR (r.changed_paths @> $4::text[]
       AND (cardinality($5::text[]) = 0 OR r.changed_paths && $5)))
GROUP BY r.id ORDER BY r.finished_at DESC, r.id DESC`,
		task.ProjectID, req.GetTreeId(), state, nonNil(req.GetFilesChanged()), nonNil(task.Files),
		int32(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		found := taskTestEvidence{Failed: testsFirst}
		var definition string
		var run runCoverage
		if err := rows.Scan(&found.RunID, &definition, &run.known, &run.changed, &found.WallMS, &found.TestMS, &run.passed, &run.failed); err != nil {
			return nil, err
		}
		if testsFirst != (len(run.failed) > 0) {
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
	known                   bool
	changed, passed, failed []string
}

// With no client diff the scheduler runs every suite. Otherwise use its path
// matcher. Unaffected legs cannot stand in for a required suite or platform.
// For tests written first, the failed item must belong to a suite of this task.
func (run runCoverage) covers(definition testdefinition.Definition, assigned, reported []string) bool {
	files := reported
	if len(files) == 0 {
		files = assigned
	}
	paths := run.changed
	if !run.known {
		paths = files
	}
	covered := make(map[string]bool)
	var required []string
	var relevant bool
	for _, suite := range definition.Suites {
		matched := suite.MatchingPaths(paths)
		if run.known && len(matched) == 0 {
			continue
		}
		related := len(files) == 0
		for _, path := range matched {
			covered[path] = true
			if slices.Contains(files, path) {
				related = true
			}
		}
		for _, os := range suite.OS {
			leg := suite.Key + "/" + os
			required = append(required, leg)
			if related && (len(run.failed) == 0 || slices.Contains(run.failed, leg)) {
				relevant = true
			}
		}
	}
	// Assigned files are permissions. Only a reported change needs coverage
	// of every named file.
	for _, path := range reported {
		if !covered[path] {
			return false
		}
	}
	ran := append(run.passed, run.failed...)
	slices.Sort(required)
	slices.Sort(ran)
	return relevant && slices.Equal(required, ran)
}
