package board

import (
	"testing"

	"github.com/qnlbnsl/lgtm-studio/src/server/internal/testdefinition"
)

func TestRunCoverageBelongsToTask(t *testing.T) {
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
		{"failure inside the task", files, runCoverage{known: true, changed: mixed, passed: web, failed: api}, true},
		{"failure outside the assigned files", nil, runCoverage{known: true, changed: mixed, passed: api, failed: web}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.run.covers(definition, files, tc.reported); got != tc.want {
				t.Errorf("The run covered the task = %t, want %t.", got, tc.want)
			}
		})
	}
}
