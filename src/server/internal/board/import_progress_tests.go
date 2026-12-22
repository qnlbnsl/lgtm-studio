package board

import (
	"context"
	"errors"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

func testingStage(stage string) webv1.ImportProgressPart_TestingStage {
	switch stage {
	case "configure":
		return webv1.ImportProgressPart_TESTING_STAGE_CONFIGURE
	case "baseline":
		return webv1.ImportProgressPart_TESTING_STAGE_BASELINE
	case "deferred":
		return webv1.ImportProgressPart_TESTING_STAGE_DEFERRED
	case "documentation":
		return webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTATION
	case "documented":
		return webv1.ImportProgressPart_TESTING_STAGE_DOCUMENTED
	}
	return webv1.ImportProgressPart_TESTING_STAGE_UNSPECIFIED
}

type importResult struct {
	suite, platform, item string
	outcome               linkv1.TestItemOutcome
}

// Only the owner's baseline may supply results or a resolved file map. A
// configured definition can supply mappings without authorizing a run.
func importTests(ctx context.Context, q querier, project string, extras *webv1.ImportExtras, out *webv1.GetImportProgressResponse) error {
	if extras != nil && len(extras.Suites) == 0 {
		return testDocumentation(ctx, q, project, extras, nil, out)
	}
	var text, run, stage, state string
	var files map[string]map[string][]string
	err := q.QueryRow(ctx, `SELECT o.test_definition,CASE WHEN o.testing='baseline' AND o.baseline_deferred THEN 'deferred' ELSE o.testing END,
 coalesce(r.state,''),
 coalesce(r.id,''), CASE WHEN r.selection_error='' THEN r.test_files END
 FROM import_options o JOIN projects p ON p.id=o.project_id
 LEFT JOIN test_runs r ON r.id=o.run_id AND r.project_id=p.id AND r.repository_id=p.repository_id
 AND r.definition=o.test_definition AND r.commit=coalesce(nullif(o.baseline_commit,''),p.import_start_commit) AND NOT r.with_changes
 AND r.scope=$2 AND r.class='check' AND o.testing='baseline' AND NOT o.baseline_deferred
 WHERE p.id=$1 AND o.testing IN ('configure','baseline')`, project, int32(linkv1.TestScope_TEST_SCOPE_ALL)).Scan(&text, &stage, &state, &run, &files)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	def, err := testdefinition.Parse(text)
	if err != nil {
		return nil
	}
	// The run stores the full definition. Only Finish's saved suite keys
	// authorize a baseline, even when several suites share a directory.
	if extras != nil {
		def.Suites = authorizedSuites(def.Suites, extras)
		if len(def.Suites) == 0 {
			return nil
		}
	}
	var results []importResult
	if run != "" {
		rows, err := q.Query(ctx, `SELECT r.suite_key,r.os,r.item,r.outcome FROM test_results r
 JOIN test_legs l USING(run_id,suite_key,os) WHERE r.run_id=$1`, run)
		if err != nil {
			return err
		}
		results, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (importResult, error) {
			var r importResult
			return r, row.Scan(&r.suite, &r.platform, &r.item, &r.outcome)
		})
		if err != nil {
			return err
		}
	}
	rows, err := q.Query(ctx, "SELECT id,goal FROM sprints WHERE project_id=$1 ORDER BY number", project)
	if err != nil {
		return err
	}
	defer rows.Close()
	assignments := map[string]string{}
	for rows.Next() {
		var id, goal string
		if err := rows.Scan(&id, &goal); err != nil {
			return err
		}
		for _, check := range acceptance.Checks("sprint/"+id, goal, "") {
			if key := acceptance.Tag(check, "suite"); key != "" {
				assignments[key] = id
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	testMeasures(out, def, stage == "baseline", files, results, assignments)
	const kind = webv1.ImportPart_IMPORT_PART_TESTS
	// Go packages determine what runs. Paths are change triggers and can
	// point to a different component, even one with no runnable suite.
	runnable := map[string]bool{}
	owners := map[string][]string{}
	for _, suite := range def.Suites {
		for _, pattern := range suite.GoPackages {
			dir := strings.TrimSuffix(strings.TrimPrefix(pattern, "./"), "/...")
			if owner := progressComponent(extras, kind, dir); owner != "" && !slices.Contains(owners[suite.Key], owner) {
				owners[suite.Key] = append(owners[suite.Key], owner)
				runnable[owner] = true
			}
		}
	}
	for _, part := range out.Parts {
		if part.TestsMapped == nil {
			continue
		}
		part.Capability = kind
		part.TestingStage = testingStage(stage)
		part.RunState = webv1.TestRunState(webv1.TestRunState_value["TEST_RUN_STATE_"+strings.ToUpper(state)])
		part.Component = progressComponent(extras, kind, part.Directory)
		if paths := owners[part.Suite]; len(paths) > 0 {
			part.SuiteComponents = paths
			if len(paths) == 1 {
				part.Component = paths[0]
			} else if !slices.Contains(paths, part.Component) {
				// The baseline applies to each package, but an unmapped
				// execution has no individual package count.
				part.Component = ""
				part.SharedComponents = paths
			}
		} else if part.Component != "" {
			runnable[part.Component] = true
		}
	}
	return testDocumentation(ctx, q, project, extras, runnable, out)
}

// The guide is statement one of a direct import. Finish only establishes
// scope. Its commands are documented once the guide passes independent review.
func testDocumentation(ctx context.Context, q querier, project string, extras *webv1.ImportExtras, runnable map[string]bool, out *webv1.GetImportProgressResponse) error {
	if extras == nil {
		return nil
	}
	stage := ""
	for _, cell := range extras.Cells {
		if cell.Timing != webv1.ImportExtraChoice_TIMING_NOW || cell.Part != webv1.ImportPart_IMPORT_PART_TESTS || runnable[cell.Component] {
			continue
		}
		if stage == "" {
			var verified bool
			if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM sprints WHERE project_id=$1
 AND number=1 AND phase_id='done' AND accepted_sha256 IS NOT NULL)`, project).Scan(&verified); err != nil {
				return err
			}
			stage = "documentation"
			if verified {
				stage = "documented"
			}
		}
		out.Parts = append(out.Parts, &webv1.ImportProgressPart{Capability: cell.Part, Component: cell.Component, TestingStage: testingStage(stage)})
	}
	return nil
}

func authorizedSuites(suites []testdefinition.Suite, extras *webv1.ImportExtras) []testdefinition.Suite {
	if len(extras.Suites) == 0 {
		return nil
	}
	return slices.DeleteFunc(suites, func(s testdefinition.Suite) bool { return !slices.Contains(extras.Suites, s.Key) })
}

// One test means a suite and item, attempted on at least one of the suite's
// platforms. A second platform cannot inflate the count. An interrupted test
// consumed its budget, but a missing or skipped item never started.
func attempted(outcome linkv1.TestItemOutcome) bool {
	switch outcome {
	case linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED, linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED,
		linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILS_BESIDE_OTHERS, linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_STOPPED_AT_LIMIT,
		linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MEMORY_CAP:
		return true
	}
	return false
}

func testMeasures(out *webv1.GetImportProgressResponse, def testdefinition.Definition, baseline bool, files map[string]map[string][]string, results []importResult, assignments map[string]string) {
	mapped, run, known := 0, 0, len(def.Suites) > 0
	for _, suite := range def.Suites {
		// Keep a single home for each identity, even when several index entries
		// refer to it. Prefer the runner's actual file over a declared pattern.
		dirs := map[string]string{}
		for _, entry := range suite.Index {
			dir := ""
			if len(entry.Tests) > 0 {
				dir = path.Dir(entry.Tests[0])
			} else if len(entry.Paths) > 0 {
				dir = path.Dir(entry.Paths[0])
			}
			for _, item := range entry.Items {
				dirs[item] = dir
			}
		}
		for _, file := range slices.Sorted(maps.Keys(files[suite.Key])) {
			for _, item := range files[suite.Key][file] {
				dirs[item] = path.Dir(file)
			}
		}
		// A suite without an index still reports its real executions. A listed
		// item outside the map makes the index an incomplete denominator.
		complete := len(dirs) > 0
		counts := map[string]*webv1.ImportProgressPart{}
		group := func(dir string) *webv1.ImportProgressPart {
			if counts[dir] == nil {
				counts[dir] = &webv1.ImportProgressPart{SprintId: assignments[suite.Key], Suite: suite.Key, Directory: dir, TestsMapped: &webv1.ImportMeasure{}}
			}
			return counts[dir]
		}
		for _, dir := range dirs {
			group(dir).TestsMapped.Count++
		}
		mapped += len(dirs)
		fallback := ""
		if len(suite.GoPackages) == 0 && len(suite.Paths) == 1 {
			fallback = path.Dir(suite.Paths[0])
		}
		if len(dirs) == 0 {
			group(fallback)
		}
		seen := map[string]bool{}
		for _, result := range results {
			if !baseline || result.suite != suite.Key || !slices.Contains(suite.OS, result.platform) {
				continue
			}
			dir, ok := dirs[result.item]
			if !ok {
				complete = false
				dir = fallback
			}
			if seen[result.item] || !attempted(result.outcome) {
				continue
			}
			seen[result.item] = true
			g := group(dir)
			if g.TestsRun == nil {
				g.TestsRun = &webv1.ImportMeasure{}
			}
			g.TestsRun.Count++
			run++
		}
		known = known && complete
		for _, dir := range slices.Sorted(maps.Keys(counts)) {
			g := counts[dir]
			if baseline {
				g.TestsRun = measure(int(g.TestsRun.GetCount()), int(g.TestsMapped.Count), complete)
			}
			out.Parts = append(out.Parts, g)
		}
	}
	out.TestsMapped = measure(mapped, 0, false)
	if baseline {
		out.TestsRun = measure(run, mapped, known)
	}
}
