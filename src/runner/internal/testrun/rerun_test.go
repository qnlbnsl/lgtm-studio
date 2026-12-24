package testrun

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

// partCommand is a part of one page that names its items, and its lister when listJob is set.
func partCommand(source *testSource, definition, suite, listJob string, items ...string) (*linkv1.Command, string) {
	job := newID()
	part := &linkv1.RunTestPart{
		RunId: newID(), JobId: job, SuiteKey: suite, Os: hostOS(), TreeId: source.tree,
		SourceBytes: uint64(len(source.data)), SourceSha256: source.digest, Definition: definition,
		Pages: 1, Items: items,
	}
	if listJob != "" {
		part.ListJobId = proto.String(listJob)
	}
	return &linkv1.Command{Id: newID(), Action: &linkv1.Command_RunTestPart{RunTestPart: part}}, job
}

const outcomeMissing = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MISSING

// A lister only lists, and keeps its prepared folder for the part that names it: the part, sent
// while the list still ends, runs without a second fetch or a second prepare, and its folder is
// gone when it ends (rules 44 and 52).
func TestListerKeepsItsFolderForItsPart(t *testing.T) {
	t.Parallel()
	source := packSource(t, map[string]string{"item.sh": "#!/bin/sh\necho ran \"$1\" >> \"$RUN_LOG\"\nexit 0\n"})
	state := t.TempDir()
	rec := newRecorder()
	r := fixtureRunner(t, state, source, rec, nil)
	logs := t.TempDir()
	definition := definitionText(t, map[string]any{"key": "unit", "kind": "command",
		"env":     map[string]string{"PREPARE_LOG": filepath.Join(logs, "prepared"), "RUN_LOG": filepath.Join(logs, "ran")},
		"prepare": []string{`echo x >> "$PREPARE_LOG"`},
		"command": map[string]string{"list": "printf 'a\\nb\\n'", "run": "./item.sh {item}"}})
	list, listJob := listCommand(source, definition, "unit")
	if got := r.Begin(list, 2); got != outcomeDone {
		t.Fatalf("the list was answered %v", got)
	}
	waitFor(t, func() bool { items, _ := rec.listed(listJob); return len(items) == 2 })
	part, partJob := partCommand(source, definition, "unit", listJob, "a", "b")
	if got := r.Begin(part, 2); got != outcomeDone {
		t.Fatalf("the lister's own part, sent while its list ends, was answered %v", got)
	}
	if ended := rec.ended(t, listJob, 20*time.Second); ended.GetFault() != faultNone || ended.GetResultCount() != 0 {
		t.Errorf("the list ended %v with %d results", ended.GetFault(), ended.GetResultCount())
	}
	ended := rec.ended(t, partJob, 20*time.Second)
	if ended.GetFault() != faultNone || ended.GetResultCount() != 2 {
		t.Fatalf("the part ended %v with %d results: %s", ended.GetFault(), ended.GetResultCount(), ended.GetOutput())
	}
	if got := rec.results(listJob); len(got) != 0 {
		t.Errorf("the lister ran items itself: %v", got)
	}
	if got := source.fetches.Load(); got != 1 {
		t.Errorf("the source was fetched %d times", got)
	}
	if got := linesOf(t, filepath.Join(logs, "prepared")); got != 1 {
		t.Errorf("the suite was prepared %d times", got)
	}
	if got := linesOf(t, filepath.Join(logs, "ran")); got != 2 {
		t.Errorf("%d items ran", got)
	}
	waitFor(t, func() bool {
		parts, _ := os.ReadDir(filepath.Join(state, "tests", "parts"))
		jobs, _ := os.ReadDir(filepath.Join(state, "tests", "jobs"))
		return len(parts) == 0 && len(jobs) == 0
	})

	// A list whose part goes to another runner leaves its folder to the next job, which removes it.
	list, listJob = listCommand(source, definition, "unit")
	waitFor(t, func() bool { return !r.Busy() })
	if got := r.Begin(list, 2); got != outcomeDone {
		t.Fatalf("the second list was answered %v", got)
	}
	rec.ended(t, listJob, 20*time.Second)
	if _, err := os.Stat(filepath.Join(state, "tests", "parts", listJob)); err != nil {
		t.Fatalf("the lister did not keep its folder: %v", err)
	}
	other, otherJob := partCommand(source, definition, "unit", "", "a")
	waitFor(t, func() bool { return !r.Busy() })
	if got := r.Begin(other, 2); got != outcomeDone {
		t.Fatalf("another part was answered %v", got)
	}
	rec.ended(t, otherJob, 20*time.Second)
	if got := linesOf(t, filepath.Join(logs, "prepared")); got != 3 {
		t.Errorf("the suite was prepared %d times, want 3", got)
	}
	waitFor(t, func() bool {
		parts, _ := os.ReadDir(filepath.Join(state, "tests", "parts"))
		jobs, _ := os.ReadDir(filepath.Join(state, "tests", "jobs"))
		return len(parts) == 0 && len(jobs) == 0
	})
}

// A named item that the runner cannot find fails as missing: an item that the lister's own list
// did not print, an item of a whole command other than the suite, and a Go test that its package
// does not hold (rule 52).
func TestMissingItems(t *testing.T) {
	t.Parallel()
	source := packSource(t, map[string]string{"item.sh": "#!/bin/sh\nexit 0\n"})
	rec := newRecorder()
	r := fixtureRunner(t, t.TempDir(), source, rec, nil)
	definition := definitionText(t, map[string]any{"key": "unit", "kind": "command",
		"command": map[string]string{"list": "printf 'a\\nb\\n'", "run": "./item.sh {item}"}})
	list, listJob := listCommand(source, definition, "unit")
	if got := r.Begin(list, 2); got != outcomeDone {
		t.Fatalf("the list was answered %v", got)
	}
	waitFor(t, func() bool { items, _ := rec.listed(listJob); return len(items) == 2 })
	part, job := partCommand(source, definition, "unit", listJob, "a", "ghost")
	if got := r.Begin(part, 2); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	if ended := rec.ended(t, job, 20*time.Second); ended.GetFault() != faultNone || ended.GetResultCount() != 2 {
		t.Fatalf("the part ended %v with %d results", ended.GetFault(), ended.GetResultCount())
	}
	results := rec.results(job)
	if results["a"].GetOutcome() != outcomePassed || results["ghost"].GetOutcome() != outcomeMissing {
		t.Errorf("a %v, ghost %v", results["a"].GetOutcome(), results["ghost"].GetOutcome())
	}
	whole := definitionText(t, map[string]any{"key": "whole", "kind": "command", "command": map[string]string{"whole": "true"}})
	part, job = partCommand(source, whole, "whole", "", "whole", "other")
	waitFor(t, func() bool { return !r.Busy() })
	if got := r.Begin(part, 2); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	rec.ended(t, job, 20*time.Second)
	results = rec.results(job)
	if results["whole"].GetOutcome() != outcomePassed || results["other"].GetOutcome() != outcomeMissing {
		t.Errorf("whole %v, other %v", results["whole"].GetOutcome(), results["other"].GetOutcome())
	}

	if lookPath("go", testEnv(t)) == "" {
		t.Skip("go is not on the search path")
	}
	goSource := packDir(t, filepath.Join("testdata", "go-suite"), nil)
	state := t.TempDir()
	goRec := newRecorder()
	goRunner := fixtureRunner(t, state, goSource, goRec, func(o *Options) {
		o.Env = append(o.Env, "GOTOOLCHAIN=local")
		o.SystemEnv = append(o.SystemEnv, "GOTOOLCHAIN=local")
	})
	goDefinition := definitionText(t, map[string]any{"key": "go", "kind": "go"})
	part, job = partCommand(goSource, goDefinition, "go", "",
		"example.com/suite/a TestPass", "example.com/suite/a TestNope", "example.com/suite/zz TestX")
	if got := goRunner.Begin(part, 2); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	if ended := goRec.ended(t, job, 3*time.Minute); ended.GetFault() != faultNone {
		t.Fatalf("the part ended %v: %s", ended.GetFault(), ended.GetOutput())
	}
	results = goRec.results(job)
	for item, want := range map[string]outcome{
		"example.com/suite/a TestPass": outcomePassed,
		"example.com/suite/a TestNope": outcomeMissing,
		"example.com/suite/zz TestX":   outcomeMissing,
	} {
		if got := results[item].GetOutcome(); got != want {
			t.Errorf("%s ended %v, want %v: %s", item, got, want, results[item].GetOutput())
		}
	}
}

const outcomeBeside = linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILS_BESIDE_OTHERS

// After its pool, a runner runs each failed item once more alone, at most 10 in a part. An item
// that passes alone ends as failing beside other tests, and keeps the output of its failure. A
// part that the server marks as a solo rerun runs its items one at a time (rule 56).
func TestSoloRerun(t *testing.T) {
	t.Parallel()
	script := `#!/bin/sh
echo "$1" >> "$RUN_LOG"
case "$1" in
holder) touch "$TMPDIR/lock"; sleep 1; rm -f "$TMPDIR/lock"; exit 0 ;;
lonely) sleep 0.3; [ -e "$TMPDIR/lock" ] && { echo "the lock is held"; exit 1; }; exit 0 ;;
f*) echo "always fails"; exit 1 ;;
esac
exit 9
`
	source := packSource(t, map[string]string{"item.sh": script})
	rec := newRecorder()
	r := fixtureRunner(t, t.TempDir(), source, rec, nil)
	logs := t.TempDir()
	items := []string{"holder", "lonely"}
	for i := 1; i <= 11; i++ {
		items = append(items, fmt.Sprintf("f%02d", i))
	}
	definition := definitionText(t, map[string]any{"key": "unit", "kind": "command",
		"env":     map[string]string{"RUN_LOG": filepath.Join(logs, "runs")},
		"command": map[string]string{"list": "printf '%s\\n' " + strings.Join(items, " "), "run": "./item.sh {item}"}})
	part, job := partCommand(source, definition, "unit", "", items...)
	if got := r.Begin(part, 13); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	ended := rec.ended(t, job, 30*time.Second)
	if ended.GetFault() != faultNone || ended.GetResultCount() != uint32(len(items)) {
		t.Fatalf("the part ended %v with %d results", ended.GetFault(), ended.GetResultCount())
	}
	results := rec.results(job)
	lonely := results["lonely"]
	if lonely.GetOutcome() != outcomeBeside || !strings.Contains(lonely.GetOutput(), "the lock is held") {
		t.Errorf("lonely ended %v: %q", lonely.GetOutcome(), lonely.GetOutput())
	}
	if results["holder"].GetOutcome() != outcomePassed {
		t.Errorf("holder ended %v", results["holder"].GetOutcome())
	}
	for _, item := range items[2:] {
		if results[item].GetOutcome() != outcomeFailed || !strings.Contains(results[item].GetOutput(), "always fails") {
			t.Errorf("%s ended %v: %q", item, results[item].GetOutcome(), results[item].GetOutput())
		}
	}
	data, _ := os.ReadFile(filepath.Join(logs, "runs"))
	runs := strings.Fields(string(data))
	reruns := 0
	for _, item := range items[1:] {
		reruns += max(0, countOf(runs, item)-1)
	}
	if reruns != 10 {
		t.Errorf("%d failed items ran again, want 10: %v", reruns, runs)
	}
	if countOf(runs, "holder") != 1 {
		t.Errorf("a passed item ran again")
	}

	// A part that is a solo rerun runs alone: lonely passes there, and that is failing beside
	// others.
	solo, soloJob := partCommand(source, definition, "unit", "", "lonely")
	solo.GetRunTestPart().SoloRerun = true
	waitFor(t, func() bool { return !r.Busy() })
	if got := r.Begin(solo, 4); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	rec.ended(t, soloJob, 20*time.Second)
	if got := rec.results(soloJob)["lonely"].GetOutcome(); got != outcomeBeside {
		t.Errorf("the solo rerun of lonely ended %v", got)
	}
	if got := rec.results(soloJob); len(got) != 1 {
		t.Errorf("the solo rerun reported %v", got)
	}
}

func countOf(words []string, word string) int {
	n := 0
	for _, w := range words {
		if w == word {
			n++
		}
	}
	return n
}
