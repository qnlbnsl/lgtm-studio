package testrun

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A suite of the kind go lists each test and example of each package as "import path, space,
// name", lists a package that does not compile as one item that fails with the compiler's output,
// and runs each item in its own process (rule 42).
//
// It compiles three small test programs; the shared build cache keeps it within a few seconds.
func TestGoSuiteListsAndRunsEachTest(t *testing.T) {
	if lookPath("go", testEnv(t)) == "" {
		t.Skip("go is not on the search path")
	}
	source := packDir(t, filepath.Join("testdata", "go-suite"), nil)
	state := t.TempDir()
	shareBuildCache(t, state)
	rec := newRecorder()
	r := newTestRunner(t, state, source, rec, func(o *Options) {
		o.Env = append(o.Env, "GOTOOLCHAIN=local", "LGTM_TOKEN=secret")
		o.SystemEnv = append(o.SystemEnv, "GOTOOLCHAIN=local")
		o.StopMinimum = time.Minute
	})
	definition := definitionText(t, map[string]any{"key": "go", "kind": "go"})
	cmd, job := listCommand(source, definition, "go")
	if got := r.Begin(cmd, 4); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	part := runListed(t, r, rec, cmd, 4)
	ended := rec.ended(t, part, 3*time.Minute)
	if ended.GetFault() != faultNone {
		t.Fatalf("the part ended %v: %s", ended.GetFault(), ended.GetOutput())
	}
	items, _ := rec.listed(job)
	want := []string{
		"example.com/suite/a ExampleWord",
		"example.com/suite/a TestFail",
		"example.com/suite/a TestHome",
		"example.com/suite/a TestPass",
		"example.com/suite/a TestSkip",
		"example.com/suite/b [build failed]",
	}
	if !slices.Equal(items, want) {
		t.Fatalf("listed\n%s\nwant\n%s", strings.Join(items, "\n"), strings.Join(want, "\n"))
	}
	results := rec.results(part)
	for item, outcome := range map[string]outcome{
		"example.com/suite/a ExampleWord": outcomePassed,
		"example.com/suite/a TestPass":    outcomePassed,
		"example.com/suite/a TestHome":    outcomePassed,
		"example.com/suite/a TestSkip":    outcomeSkipped,
		"example.com/suite/a TestFail":    outcomeFailed,
	} {
		if got := results[item].GetOutcome(); got != outcome {
			t.Errorf("%s ended %v, want %v: %s", item, got, outcome, results[item].GetOutput())
		}
	}
	if out := results["example.com/suite/a TestFail"].GetOutput(); !strings.Contains(out, "fails on purpose") {
		t.Errorf("the failed test's output is %q", out)
	}
	if strings.Contains(results["example.com/suite/a TestFail"].GetOutput(), "--- PASS: TestPass") {
		t.Errorf("a test's process ran another test")
	}
	broken := results["example.com/suite/b [build failed]"]
	if broken.GetOutcome() != outcomeFailed || !strings.Contains(broken.GetOutput(), "undefinedName") {
		t.Errorf("the package that does not compile ended %v: %q", broken.GetOutcome(), broken.GetOutput())
	}
}

// shareBuildCache points the runner's Go build cache at the machine's, so that the standard
// library is not compiled again for the test.
func shareBuildCache(t *testing.T, state string) {
	t.Helper()
	out, err := exec.Command("go", "env", "GOCACHE").Output()
	cache := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsAbs(cache) {
		return
	}
	caches := filepath.Join(state, "tests", "caches", "default")
	if err := os.MkdirAll(caches, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cache, filepath.Join(caches, "go-build")); err != nil {
		t.Fatal(err)
	}
}
