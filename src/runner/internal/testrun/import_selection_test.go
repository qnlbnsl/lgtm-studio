package testrun

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

const selectionDefinition = `{"suites":[
 {"key":"client","kind":"go","go":{"packages":["./apps/web/..."]}},
 {"key":"other","kind":"go","go":{"packages":["./services/api"]}},
 {"key":"all","kind":"go","go":{"packages":["./..."]}},
 {"key":"outside","kind":"go","go":{"packages":["./apps/web/../admin"]}},
 {"key":"broadcast","kind":"command","command":{"whole":"echo never"}}]}`

func selectedImport() *web.ImportExtras {
	return &web.ImportExtras{Suites: []string{"client"}, TestDefinitionSha256: fmt.Sprintf("%x", sha256.Sum256([]byte(selectionDefinition))), Cells: []*web.ImportExtraChoice{
		{Part: web.ImportPart_IMPORT_PART_TESTS, Component: "apps/web", Timing: web.ImportExtraChoice_TIMING_NOW},
		{Part: web.ImportPart_IMPORT_PART_TESTS, Component: "services/api", Timing: web.ImportExtraChoice_TIMING_AS_YOU_GO},
	}}
}

func TestImportSelectionBeforeJob(t *testing.T) {
	e := selectedImport()
	def, err := ImportTests(selectionDefinition, e)
	if err != nil || !slices.Equal(def.Suites, []string{"client"}) || !def.Approved {
		t.Fatal(def, err)
	}
	if missing := def.Missing(nil); !slices.Equal(missing, []string{"go"}) {
		t.Fatal(missing)
	}
	if missing := def.Missing([]Tool{{Name: "go", Version: "1.26"}}); len(missing) > 0 {
		t.Fatal(missing)
	}
	for _, key := range []string{"client", "other", "all", "outside", "broadcast"} {
		for _, list := range []bool{true, false} {
			accepts := func(def string) bool {
				var cmd link.Command
				if list {
					cmd.Action = &link.Command_ListTests{ListTests: &link.ListTests{SuiteKey: key, Definition: def, ImportSelection: e, Scope: link.TestScope_TEST_SCOPE_ALL}}
				} else {
					cmd.Action = &link.Command_RunTestPart{RunTestPart: &link.RunTestPart{SuiteKey: key, Definition: def, ImportSelection: e, Pages: 1}}
				}
				_, ok := jobSpecOf(&cmd)
				return ok
			}
			if accepts(selectionDefinition) != (key == "client") || accepts(selectionDefinition+" ") {
				t.Fatalf("incorrect approval for %q list=%v", key, list)
			}
			e.Cells[0].Timing = web.ImportExtraChoice_TIMING_SKIP
			if accepts(selectionDefinition) {
				t.Fatal("skipped job accepted")
			}
			e.Cells[0].Timing = web.ImportExtraChoice_TIMING_NOW
		}
	}
	e.Cells = append(e.Cells, &web.ImportExtraChoice{Component: "apps/web/admin", Part: web.ImportPart_IMPORT_PART_TESTS, Timing: web.ImportExtraChoice_TIMING_SKIP})
	if def, err := ImportTests(selectionDefinition, e); err != nil || def.Approved || len(def.Suites) > 0 {
		t.Fatal(def, err)
	}
}

func TestImportRejectsUnapprovedPartItems(t *testing.T) {
	if lookPath("go", testEnv(t)) == "" {
		t.Skip("go unavailable")
	}
	source := packDir(t, filepath.Join("testdata", "go-suite"), nil)
	rec := newRecorder()
	r := fixtureRunner(t, t.TempDir(), source, rec, func(o *Options) {
		o.Env = append(o.Env, "GOTOOLCHAIN=local", "GOPROXY=off")
		o.SystemEnv = append(o.SystemEnv, "GOTOOLCHAIN=local", "GOPROXY=off")
	})
	definition := `{"suites":[{"key":"client","kind":"go","go":{"packages":["./a"]}}]}`
	e := selectedImport()
	e.Cells[0].Component = "a"
	e.TestDefinitionSha256 = fmt.Sprintf("%x", sha256.Sum256([]byte(definition)))
	cmd, job := partCommand(source, definition, "client", "", "example.com/suite/b TestOther")
	cmd.GetRunTestPart().ImportSelection = e
	if got := r.Begin(cmd, 1); got != outcomeDone {
		t.Fatal(got)
	}
	end := rec.ended(t, job, time.Minute)
	if !strings.Contains(end.GetOutput(), "not approved for this import") || len(rec.results(job)) > 0 {
		t.Fatal(end, rec.results(job))
	}
}
