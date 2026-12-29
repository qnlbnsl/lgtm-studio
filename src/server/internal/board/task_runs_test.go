package board

import (
	"strings"
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

func TestRunCoverageBelongsToTask(t *testing.T) {
	t.Parallel()
	definition, err := testdefinition.Parse(`{"suites":[
		{"key":"api","kind":"go","paths":["api",":!api/ignored"]},
		{"key":"web","kind":"playwright","paths":["web"]}
	]}`)
	if err != nil {
		t.Fatal(err)
	}
	api := []string{"api/linux"}
	web := []string{"web/linux"}
	both := []string{"api/linux", "web/linux"}
	files := []string{"api/data.go"}
	mixed := []string{"api/data.go", "web/main.ts"}
	for _, tc := range []struct {
		name     string
		reported []string
		run      runCoverage
		want     bool
	}{
		{"affected suite", files, runCoverage{known: true, changed: files, passed: api}, true},
		{"all unaffected", nil, runCoverage{known: true}, false},
		{"unknown diff needs all suites", files, runCoverage{passed: api}, false},
		{"all suites without a diff", files, runCoverage{passed: both}, true},
		{"only unrelated files covered", []string{"api/ignored/x.go"}, runCoverage{known: true, changed: []string{"api/ignored/x.go", "web/main.ts"}, passed: web}, false},
		{"failure outside the task", files, runCoverage{known: true, changed: mixed, passed: api, failed: web}, false},
		{"verified old failure outside the task", files, runCoverage{known: true, changed: mixed, passed: api, failed: web, accepted: true}, true},
		{"verified old failure missing a required suite", files, runCoverage{known: true, changed: mixed, failed: web, accepted: true}, false},
		{"failure inside the task", files, runCoverage{known: true, changed: mixed, passed: web, failed: api}, true},
		{"failure outside the assigned files", nil, runCoverage{known: true, changed: mixed, passed: api, failed: web}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.run.covers(definition, files, tc.reported); got != tc.want {
				t.Errorf("The run covered the task = %t, want %t.", got, tc.want)
			}
		})
	}
}

func TestTestsFirstRequiresTheRelatedItem(t *testing.T) {
	t.Parallel()
	d, err := testdefinition.Parse(`{"suites":[{"key":"unit","kind":"go","index":[
		{"paths":["a.go"],"items":["pkg TestA"]},
		{"paths":["b.go"],"items":["pkg TestB"]}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"a.go", "b.go"}
	selected, err := d.Select(paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := runCoverage{known: true, diff: true, selected: selected, changed: paths, failed: []string{"unit/linux"},
		hashes: map[string]string{"a.go": strings.Repeat("a", 64), "b.go": strings.Repeat("b", 64)},
		items:  map[string]map[string]int32{"unit/linux": {"pkg TestA": 1, "pkg TestB": 2}}}
	if run.covers(d, paths[:1], paths[:1]) || !run.covers(d, paths[1:], paths[1:]) {
		t.Fatal("The gate credited the wrong failure in the same suite.")
	}
	run.accepted = true
	if !run.covers(d, paths[:1], paths[:1]) {
		t.Fatal("A verified old failure hid the passing test for this task.")
	}
	run.items["unit/linux"]["pkg TestA"] = 3
	if !run.covers(d, paths, paths) {
		t.Fatal("A verified unchanged skip blocked an accepted run.")
	}
	run.accepted = false
	if run.covers(d, paths, paths) {
		t.Fatal("An unverified skip counted toward coverage.")
	}
}

func TestLegacyTaskCoverage(t *testing.T) {
	t.Parallel()
	d, err := testdefinition.Parse(`{"suites":[{"key":"api","kind":"command","paths":["api"],"command":{"whole":"check"}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"api/entry", "prior/Makefile"}
	selected, err := d.Select(paths, nil)
	if err != nil {
		t.Fatal(err)
	}
	run := runCoverage{known: true, diff: true, changed: paths, selected: selected, passed: []string{"api/linux"}}
	if run.covers(d, paths[:1], paths[:1]) {
		t.Error("A report hid an uncovered change.")
	}
	if run.covers(d, nil, paths) || run.covers(d, paths, paths[:1]) || run.covers(d, nil, nil) {
		t.Error("The task evaded required coverage.")
	}
	// A full run predating saved selections still carries its runner diff.
	run.known = false
	run.selected = testdefinition.Selection{}
	if run.covers(d, paths[:1], paths[:1]) {
		t.Error("A report hid an uncovered change from a full run.")
	}
	run.known = true
	run.changed = paths[:1]
	if !run.covers(d, paths[:1], paths[:1]) {
		t.Error("A covered legacy change was refused.")
	}
	run.passed = nil
	if run.covers(d, paths[:1], paths[:1]) {
		t.Error("A required suite did not run.")
	}
	run.changed = paths[1:]
	run.selected, _ = d.Select(run.changed, nil)
	if run.covers(d, nil, paths[1:]) {
		t.Error("An uncovered change counted as exempt.")
	}
}
