package testdefinition

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func mustParse(t *testing.T, text string) Definition {
	t.Helper()
	d, err := Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestApprovedFields(t *testing.T) {
	t.Parallel()
	const text = `{"full_run":"scheduled","interval_hours":24,"waivers":["legacy/one.go"],"non_logic":["docs"],
		"suites":[{"key":"unit","kind":"go","go":{"tags":["offline"]},"index":[
		    {"paths":["src"],"items":["sample/pkg TestUnit"],"tests":["src/unit_test.go"]}]},
			{"key":"web","kind":"command","plugin":"typescript","command":{"list":"list","run":"run {item}"}}]}`
	d := mustParse(t, text)
	if d.FullRun != "scheduled" || d.IntervalHours != 24 || d.Suites[0].Plugin != "go" || d.Suites[1].Plugin != "typescript" {
		t.Fatalf("Bad settings: %+v", d)
	}
	sent, err := RunnerText(text)
	if err != nil {
		t.Fatal(err)
	}
	if sent != `{"suites":[{"go":{"tags":["offline"]},"key":"unit","kind":"go"},{"command":{"list":"list","run":"run {item}"},"key":"web","kind":"command"}]}` {
		t.Fatalf("Runner received %s", sent)
	}
	if got := mustParse(t, sent).FullRun; got != "request" {
		t.Fatalf("Default policy = %q", got)
	}
}

func TestRejectUnsafeDefinitions(t *testing.T) {
	t.Parallel()
	const suite = `"suites":[{"key":"go","kind":"go"}]`
	for _, bad := range []string{
		`"full_run":"always"`, `"full_run":""`, `"full_run":null`, `"full_run":"scheduled"`,
		`"full_run":"scheduled","interval_hours":0`, `"full_run":"scheduled","interval_hours":8761`,
		`"full_run":"request","full_run":"before_merge"`, `"interval_hours":1`,
		`"non_logic":[":(unknown)foo"]`, `"non_logic":[":!bar"]`, `"non_logic":["["]`,
		`"waivers":["a/"]`, `"waivers":["."]`, `"waivers":["../a"]`, `"waivers":["/a"]`,
		`"waivers":["a/**"]`, `"waivers":["a","a"]`, `"waivers":[":(exclude)a"]`,
	} {
		if _, err := Parse("{" + suite + "," + bad + "}"); err == nil {
			t.Errorf("Accepted %s", bad)
		}
	}
	for _, bad := range []string{
		`"plugin":"typescript"`, `"plugin":"other"`, `"plugin":null`, `"index":[]`,
		`"index":[{}]`, `"index":[{"paths":["a"],"items":[]}]`, `"index":[{"paths":["a"],"items":["TestMissingPackage"]}]`,
		`"index":[{"paths":["a"],"items":["pkg TestUnit"],"tests":["*.go"]}]`,
		`"index":[{"paths":["a"],"items":["pkg TestUnit"],"tests":["/abs"]}]`,
		`"index":[{"paths":["a"],"items":["pkg TestUnit","pkg TestUnit"]}]`,
		`"index":[{"paths":["a"],"items":["pkg TestUnit"],"other":true}]`,
		`"index":[{"Paths":["a"],"items":["pkg TestUnit"]}]`,
		`"index":[{"paths":["a"],"items":["pkg TestUnit"],"items":["pkg TestOther"]}]`,
	} {
		if _, err := Parse(`{"suites":[{"key":"go","kind":"go",` + bad + `}]}`); err == nil {
			t.Errorf("Accepted %s", bad)
		}
	}
	for _, bad := range []string{`"plugin":"typescript"`, `"index":[{"paths":["a"],"items":["file"]}]`} {
		if _, err := Parse(`{"suites":[{"key":"web","kind":"command","command":{"whole":"all"},` + bad + `}]}`); err == nil {
			t.Errorf("Accepted whole command with %s", bad)
		}
	}
}

func TestDirectCoverageAndExemptions(t *testing.T) {
	t.Parallel()
	d := mustParse(t, `{"waivers":["src/old.go"],"non_logic":["assets",":!assets/run.sh"],"suites":[
		{"key":"api","kind":"go","paths":["api"]},
		{"key":"ui","kind":"command","paths":["src"],"command":{"list":"list","run":"run {item}"},
		 "index":[{"paths":["src/main.ts"],"items":["first","second"],"tests":["specs/ui"]},
		          {"paths":["src/also.ts"],"items":["first"]}]}]}`)
	got, err := d.Select([]string{"api/main.go", "src/main.ts", "src/also.ts", "src/old.go", "src/old.go/child",
		"src/new.ts", "assets/file", "assets/run.sh", "README.md", "src/main.ts"}, nil)
	want := Selection{Suites: map[string][]string{"api": nil, "ui": {"first", "second"}},
		Tests: []string{"specs/ui"}, Logic: []string{"api/main.go", "assets/run.sh", "src/also.ts", "src/main.ts", "src/new.ts", "src/old.go/child"},
		Uncovered: []string{"assets/run.sh", "src/new.ts", "src/old.go/child"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Selection = %+v, %v, want %+v", got, err, want)
	}
	got, err = d.Select([]string{"specs/ui"}, nil)
	if err != nil || len(got.Logic)+len(got.Uncovered) != 0 || !slices.Equal(got.Suites["ui"], []string{"first", "second"}) {
		t.Fatalf("Changed test did not activate its own entry: %+v, %v", got, err)
	}
	if _, err := d.Select([]string{"../src/main.ts"}, nil); err == nil {
		t.Fatal("Accepted a path outside the repository")
	}
	if _, err := d.Select([]string{"src/old.go/child"}, map[string][]byte{"src/old.go/child": {}}); err == nil {
		t.Fatal("Accepted a waiver naming a folder in the held tree")
	}
}

func TestConservativeGraph(t *testing.T) {
	t.Parallel()
	const goIndex = `{"suites":[{"key":"go","kind":"go","index":[
		{"paths":["a.go"],"items":["sample TestA"]},
		{"paths":["b.go"],"items":["sample TestB"]}]}]}`
	d := mustParse(t, goIndex)
	for _, files := range []map[string][]byte{
		nil, {"go.mod": []byte("module sample")}, {"a.go": []byte("package sample")},
		{"a.go": []byte("bad syntax"), "go.mod": []byte("module sample")},
	} {
		got, err := d.Select([]string{"a.go"}, files)
		if err != nil || !slices.Equal(got.Suites["go"], []string{"sample TestA", "sample TestB"}) {
			t.Fatalf("Missing dependency information lost required names: %+v %v", got, err)
		}
	}
	const tsIndex = `{"suites":[{"key":"web","kind":"command","plugin":"typescript","command":{"list":"list","run":"run {item}"},
		"index":[{"paths":["one.ts"],"items":["one.test.ts"]},{"paths":["two.ts"],"items":["two.test.ts"]}]}]}`
	for _, source := range []string{`import "./missing"`, `import(which)`, `require(variable)`, `import "@/alias"`, `import("./one" + suffix)`} {
		got, err := mustParse(t, tsIndex).Select([]string{"one.ts"}, map[string][]byte{"one.ts": []byte(source)})
		if err != nil || len(got.Suites["web"]) != 2 {
			t.Fatalf("Lost required names for %q: %+v %v", source, got, err)
		}
	}
}

func TestTransitiveImportsAndCycles(t *testing.T) {
	t.Parallel()
	files := map[string][]byte{
		"lib/value.ts":  []byte("export const answer = 42"),
		"lib/index.ts":  []byte(`export { answer } from './value.js'`),
		"tsconfig.json": []byte(`{"compilerOptions":{"baseUrl":".","paths":{"@root/*":["*"]}}}`),
		"api.ts":        []byte(`import { answer } from '@root/lib'; import './cycle';`),
		"cycle.ts":      []byte(`const api = require("./api")`),
		"app.ts":        []byte(`const lazy = import("./cycle.js")`),
		"side.ts":       []byte("// import './cycle'\nconst msg = \"import './api'\""),
	}
	d := mustParse(t, `{"suites":[{"key":"web","kind":"command","plugin":"typescript","command":{"list":"list","run":"run {item}"},
		"index":[{"paths":["app.ts"],"items":["app.test.ts"]},{"paths":["side.ts"],"items":["other.test.ts"]}]}]}`)
	got, err := d.Select([]string{"lib/value.ts"}, files)
	if err != nil || !slices.Equal(got.Suites["web"], []string{"app.test.ts"}) || !slices.Equal(got.Uncovered, []string{"lib/value.ts"}) {
		t.Fatalf("Transitive import coverage = %+v, %v", got, err)
	}
}

func TestDraftDoesNotAmendApprovedIndex(t *testing.T) {
	t.Parallel()
	d := mustParse(t, `{"suites":[{"key":"api","kind":"go","paths":["nested"]}]}`)
	files := map[string][]byte{"nested/go.mod": []byte("module nested.example"),
		"nested/api/a.go": []byte("package api"),
		"nested/api/a_test.go": []byte(`package api
import "testing"
func TestA(t *testing.T){}
func TestMain(m *testing.M){}
func Testhelper(t *testing.T){}
func ExampleA() {
 // Output: ok
}
func ExampleB() {}
`)}
	draft, err := d.Draft(files)
	data, _ := json.Marshal(draft["api"])
	if err != nil || len(d.Suites[0].Index) != 0 || strings.TrimSpace(string(data)) != `[{"paths":["nested/api/a.go"],"items":["nested.example/api ExampleA","nested.example/api TestA"],"tests":["nested/api/a_test.go"]}]` {
		t.Fatalf("Draft = %s, %v, approved = %+v", data, err, d)
	}
}

func TestDraftTextPreservesPolicyAndExistingEntries(t *testing.T) {
	t.Parallel()
	text := `{"full_run":"before_merge","waivers":["obsolete"],"suites":[
		{"key":"web","kind":"command","command":{"list":"list","run":"go {item}"},
		 "index":[{"paths":["app"],"items":["already approved"]}]},
		{"key":"go","kind":"go","go":{"packages":["./api/..."]}}]}`
	files := map[string][]byte{
		"go.mod":                 []byte("module sample"),
		"api/a.go":               []byte("package api"),
		"api/a_test.go":          []byte("package api; import \"testing\"; func TestAPI(t *testing.T){}"),
		"api/testdata/a_test.go": []byte("package api; import \"testing\"; func TestFixture(t *testing.T){}"),
		"other/a_test.go":        []byte("package other; import \"testing\"; func TestOther(t *testing.T){}"),
	}
	proposal, err := DraftText(text, files)
	if err != nil || proposal == "" {
		t.Fatalf("No proposal: %v", err)
	}
	got := mustParse(t, proposal)
	if got.FullRun != "before_merge" || !slices.Equal(got.Waivers, []string{"obsolete"}) ||
		!reflect.DeepEqual(got.Suites[0], mustParse(t, text).Suites[0]) || len(got.Suites[1].Index) != 1 ||
		!slices.Equal(got.Suites[1].Index[0].Items, []string{"sample/api TestAPI"}) {
		t.Fatalf("Unexpected proposal %s", proposal)
	}
	if again, err := DraftText(proposal, files); again != "" || err != nil {
		t.Fatalf("Replacing existing indexes with %s, %v", again, err)
	}
}
