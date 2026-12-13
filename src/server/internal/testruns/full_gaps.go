package testruns

import (
	"context"
	"encoding/json"
	"io/fs"
	"slices"
	"strings"

	"google.golang.org/protobuf/proto"

	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

// Read the index snapshots of scoped runs for these projects, independent of
// which runner completed a job or whether the detailed results still exist.
// A null item list in the snapshot means the entire suite was required.
const fullWindow = `
WITH window_run AS (
    SELECT t.repository_id, t.project_id, t.created_at, r.main_branch, p.through_at
    FROM test_runs t JOIN repositories r ON r.id = t.repository_id
    LEFT JOIN test_full_progress p ON p.repository_id = r.id AND p.branch = r.main_branch
    WHERE t.id = $1
), merges AS (
    SELECT m.* FROM test_base_merges m JOIN window_run w ON w.repository_id = m.repository_id
    WHERE m.branch = w.main_branch AND m.merged_at <= w.created_at
      AND (w.through_at IS NULL OR m.merged_at > w.through_at)
), scoped AS (
    SELECT t.* FROM test_runs t JOIN window_run w ON t.repository_id = w.repository_id
    WHERE t.class = 'check' AND t.scope = 1 AND t.changed_paths_known AND t.selection_error = ''
      AND t.created_at <= w.created_at AND (w.through_at IS NULL OR t.created_at > w.through_at)
      AND (t.project_id = w.project_id OR EXISTS (
          SELECT FROM merges m WHERE m.project_id = t.project_id AND t.created_at <= m.merged_at))
)
`

func recordIndexGaps(ctx context.Context, tx *store.Tx, runID, repositoryID, text string, definition Definition) error {
	rows, err := tx.Query(ctx, fullWindow+`
SELECT f.suite_key, f.os, f.item FROM test_results f
WHERE f.run_id = $1 AND f.outcome = ANY($2) AND NOT EXISTS (
    SELECT FROM scoped s JOIN test_legs l ON l.run_id = s.id AND l.suite_key = f.suite_key AND l.os = f.os
    WHERE s.selection->'Suites'->f.suite_key = 'null'::jsonb
       OR s.selection->'Suites'->f.suite_key ? f.item
       OR EXISTS (SELECT FROM test_results i WHERE i.run_id = s.id AND i.suite_key = f.suite_key
                  AND i.os = f.os AND i.item = f.item))
ORDER BY f.suite_key, f.os, f.item LIMIT $3`, runID, failedOutcomes, notableLimit+1)
	if err != nil {
		return err
	}
	gaps := &lgtmv1.TestIndexGaps{}
	for rows.Next() {
		item := &lgtmv1.TestIndexGap{}
		if err := rows.Scan(&item.SuiteKey, &item.Os, &item.Item); err != nil {
			rows.Close()
			return err
		}
		gaps.Items = append(gaps.Items, item)
	}
	if rows.Err() != nil || len(gaps.Items) == 0 {
		return rows.Err()
	}
	if len(gaps.Items) > notableLimit {
		gaps.Items, gaps.Incomplete = gaps.Items[:notableLimit], true
	}
	// The first-parent difference is authoritative. On a legacy report or
	// a failed local sync, retain any known paths from the project's checks.
	var pathsMissing bool
	if err := tx.QueryRow(ctx, fullWindow+`
SELECT ARRAY(SELECT merge_commit FROM merges ORDER BY merged_at, merge_commit LIMIT 201),
    ARRAY(SELECT unnest(paths) AS name FROM merges
          UNION SELECT unnest(changed_paths) FROM scoped s
             WHERE project_id = (SELECT project_id FROM window_run)
                OR EXISTS (SELECT FROM merges m WHERE m.project_id = s.project_id AND NOT m.paths_known)
          ORDER BY name LIMIT 513),
    EXISTS (SELECT FROM merges WHERE NOT paths_known)`, runID).Scan(&gaps.Merges, &gaps.Paths, &pathsMissing); err != nil {
		return err
	}
	if pathsMissing || len(gaps.Merges) > 200 || len(gaps.Paths) > 512 || len(gaps.Paths) == 0 {
		gaps.Merges = gaps.Merges[:min(200, len(gaps.Merges))]
		gaps.Paths = gaps.Paths[:min(512, len(gaps.Paths))]
		gaps.Incomplete = true
	}
	if proposed := gapProposal(text, definition, gaps); proposed != "" {
		if _, err := proposeDefinition(ctx, tx, repositoryID, runID, proposed, nil); err != nil {
			return err
		}
	}
	data, err := proto.Marshal(gaps)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "UPDATE test_runs SET index_gaps = $2 WHERE id = $1", runID, data)
	return err
}

// Preserve the owner's original command and plugin settings. Adding a first
// index would replace a legacy suite's paths, so widen its existing patterns
// instead. A proposal never modifies an approved definition.
func gapProposal(text string, d Definition, gaps *lgtmv1.TestIndexGaps) string {
	var paths []string
	for _, name := range gaps.Paths {
		if name == "." || !fs.ValidPath(name) || len(name) > 1000 || strings.ContainsAny(name, "\r\n") {
			continue
		}
		if strings.ContainsAny(name, ":*?[]\\") {
			name = ":(literal)" + name
		}
		paths = append(paths, name)
	}
	if len(paths) == 0 {
		return ""
	}
	var raw map[string]json.RawMessage
	var suites []map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &raw) != nil || json.Unmarshal(raw["suites"], &suites) != nil {
		return ""
	}
	changed := false
	for i, suite := range d.Suites {
		var items []string
		for _, gap := range gaps.Items {
			if gap.SuiteKey == suite.Key && !slices.Contains(items, gap.Item) {
				items = append(items, gap.Item)
			}
		}
		if len(items) == 0 {
			continue
		}
		if len(suite.Index) == 0 {
			patterns := slices.Clone(suite.Paths)
			if len(patterns) == 0 {
				continue
			}
			for _, name := range paths {
				if !slices.Contains(patterns, name) {
					patterns = append(patterns, name)
				}
			}
			if len(patterns) == len(suite.Paths) {
				continue
			}
			suites[i]["paths"], _ = json.Marshal(patterns)
		} else {
			index := slices.Clone(suite.Index)
			for group := range slices.Chunk(paths, 64) {
				for tests := range slices.Chunk(items, 64) {
					index = append(index, testdefinition.Entry{Paths: group, Items: tests})
				}
			}
			suites[i]["index"], _ = json.Marshal(index)
		}
		changed = true
	}
	if !changed {
		return ""
	}
	raw["suites"], _ = json.Marshal(suites)
	proposal, err := json.Marshal(raw)
	if err != nil {
		return ""
	}
	if _, err = ParseDefinition(string(proposal)); err != nil {
		return ""
	}
	return string(proposal)
}
