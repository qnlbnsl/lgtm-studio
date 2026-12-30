package testrun

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/devenv/devtest"
)

// testSource is a packed source that a fake server serves.
type testSource struct {
	tree   string
	data   []byte
	digest []byte
	// fetches counts how often a runner fetched it.
	fetches atomic.Int32
}

func packSource(t *testing.T, files map[string]string) *testSource {
	t.Helper()
	var buf bytes.Buffer
	zipped := gzip.NewWriter(&buf)
	archive := tar.NewWriter(zipped)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		mode := int64(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		if err := archive.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(files[name])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	tree := sha256.Sum256([]byte(strings.Join(names, "\n") + string(buf.Bytes())))
	return &testSource{tree: hexString(tree[:20]), data: buf.Bytes(), digest: sum[:]}
}

func hexString(b []byte) string {
	const digits = "0123456789abcdef"
	out := make([]byte, 0, 2*len(b))
	for _, c := range b {
		out = append(out, digits[c>>4], digits[c&15])
	}
	return string(out)
}

// packDir packs the files of a folder of testdata.
func packDir(t *testing.T, dir string, extra map[string]string) *testSource {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range extra {
		files[name] = text
	}
	return packSource(t, files)
}

// recorder keeps the reports that a runner emits.
type recorder struct {
	mu     sync.Mutex
	events []*linkv1.Event
	added  chan struct{}
}

func newRecorder() *recorder { return &recorder{added: make(chan struct{}, 1024)} }

func (r *recorder) emit(_ context.Context, event *linkv1.Event) (uint64, error) {
	if proto.Size(event) > 48<<10 {
		return 0, errors.New("the event is larger than the link allows")
	}
	r.mu.Lock()
	r.events = append(r.events, proto.CloneOf(event))
	n := uint64(len(r.events))
	r.mu.Unlock()
	r.added <- struct{}{}
	return n, nil
}

// ended waits for the TestPartEnded of a job.
func (r *recorder) ended(t *testing.T, jobID string, within time.Duration) *linkv1.TestPartEnded {
	t.Helper()
	deadline := time.After(within)
	for {
		r.mu.Lock()
		for _, event := range r.events {
			if ended := event.GetTestPartEnded(); ended != nil && ended.GetJobId() == jobID {
				r.mu.Unlock()
				return ended
			}
		}
		r.mu.Unlock()
		select {
		case <-r.added:
		case <-deadline:
			t.Fatalf("the job %s did not end within %s", jobID, within)
		}
	}
}

func (r *recorder) listed(jobID string) ([]string, []*linkv1.TestsListed) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var items []string
	var pages []*linkv1.TestsListed
	for _, event := range r.events {
		if listed := event.GetTestsListed(); listed != nil && listed.GetJobId() == jobID {
			items = append(items, listed.GetItems()...)
			pages = append(pages, listed)
		}
	}
	return items, pages
}

func (r *recorder) results(jobID string) map[string]*linkv1.TestItemResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]*linkv1.TestItemResult{}
	for _, event := range r.events {
		if results := event.GetTestResults(); results != nil && results.GetJobId() == jobID {
			for _, result := range results.GetResults() {
				out[result.GetItem()] = result
			}
		}
	}
	return out
}

func (s *testSource) fetch(_ context.Context, _, tree string, w io.Writer) error {
	if tree != s.tree {
		return errors.New("unknown tree")
	}
	s.fetches.Add(1)
	_, err := w.Write(s.data)
	return err
}

func testEnv(t *testing.T) []string {
	t.Helper()
	return []string{"PATH=" + os.Getenv("PATH"), "LANG=C"}
}

func newTestRunner(t *testing.T, state string, source *testSource, rec *recorder, change func(*Options)) *Runner {
	t.Helper()
	program := testSandboxProgram(t)
	r := testRunner(t, state, source, rec, change)
	r.opts.SandboxProgram = func(context.Context) (string, error) { return program, nil }
	return r
}

func testRunner(t *testing.T, state string, source *testSource, rec *recorder, change func(*Options)) *Runner {
	t.Helper()
	opts := Options{
		StateDir: state, Env: testEnv(t), SystemEnv: append(testEnv(t), "HOME="+os.Getenv("HOME"), "XDG_RUNTIME_DIR="+os.Getenv("XDG_RUNTIME_DIR")),
		Processors: 4, MemoryBytes: 8 << 30, NoMemoryCap: true, StopMinimum: 2 * time.Second,
		DisableToolInstall: true,
	}
	if source != nil {
		opts.Fetch = source.fetch
	}
	if change != nil {
		change(&opts)
	}
	r, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	r.Bind(rec.emit)
	t.Cleanup(r.Shutdown)
	return r
}

// Fixture commands use host-side log files, fake tool folders and the Go build
// cache of the test itself. They exercise the scheduler independently of the
// system sandbox. The isolation and loopback tests use the production launcher.
func fixtureRunner(t *testing.T, state string, source *testSource, rec *recorder, change func(*Options)) *Runner {
	t.Helper()
	r := testRunner(t, state, source, rec, change)
	cache, _ := exec.Command("go", "env", "GOCACHE").Output()
	r.isolate = func(context.Context, Options, partFolders, *database, []string) (wrapProcess, error) {
		return func(p process) (process, error) {
			if path := strings.TrimSpace(string(cache)); filepath.IsAbs(path) {
				p.env = setVariable(slices.Clone(p.env), "GOCACHE", path)
			}
			return p, nil
		}, nil
	}
	return r
}

func definitionText(t *testing.T, suites ...map[string]any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"suites": suites})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// newID returns a version 7 UUID.
func newID() string {
	var id [16]byte
	millis := uint64(time.Now().UnixMilli())
	for i := range 6 {
		id[i] = byte(millis >> (8 * (5 - i)))
	}
	_, _ = rand.Read(id[6:])
	id[6] = 0x70 | id[6]&0x0f
	id[8] = 0x80 | id[8]&0x3f
	return fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
}

func listCommand(source *testSource, definition, suite string) (*linkv1.Command, string) {
	job := newID()
	return &linkv1.Command{Id: newID(), Action: &linkv1.Command_ListTests{ListTests: &linkv1.ListTests{
		RunId: newID(), JobId: job, SuiteKey: suite, Os: hostOS(), TreeId: source.tree,
		SourceBytes: uint64(len(source.data)), SourceSha256: source.digest, Definition: definition,
		Scope: linkv1.TestScope_TEST_SCOPE_ALL,
	}}}, job
}

const outcomeDone = linkv1.CommandOutcome_COMMAND_OUTCOME_DONE

// runListed sends the lister its own part with every listed item once the list reported them, as
// the server does from sprint 2 (rules 44 and 52), and returns the part's job. A list that
// reported a fault or no item has no part, and its own job is returned.
func runListed(t *testing.T, r *Runner, rec *recorder, list *linkv1.Command, slots uint32) string {
	t.Helper()
	l := list.GetListTests()
	waitFor(t, func() bool { _, pages := rec.listed(l.GetJobId()); return len(pages) > 0 })
	items, pages := rec.listed(l.GetJobId())
	if pages[0].Fault != nil || len(items) == 0 {
		return l.GetJobId()
	}
	part := newID()
	cmd := &linkv1.Command{Id: newID(), Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
		RunId: l.GetRunId(), JobId: part, ListJobId: proto.String(l.GetJobId()), SuiteKey: l.GetSuiteKey(), Os: l.GetOs(),
		TreeId: l.GetTreeId(), SourceBytes: l.GetSourceBytes(), SourceSha256: l.GetSourceSha256(),
		Definition: l.GetDefinition(), Pages: 1, Items: items,
	}}}
	if got := r.Begin(cmd, slots); got != outcomeDone {
		t.Fatalf("the lister's part was answered %v", got)
	}
	return part
}

// itemScript passes, fails with output, or checks the environment that rule 11 gives a test.
const itemScript = `#!/bin/sh
case "$1" in
a) exit 0 ;;
b) echo "boom from b"; exit 3 ;;
env)
  for name in LGTM_TOKEN CLAUDE_CONFIG_DIR ANTHROPIC_API_KEY; do
    if env | grep -q "^$name="; then echo "$name leaked"; exit 1; fi
  done
  [ "$SUITE_WORD" = "kept" ] || { echo "the suite's variable is missing"; exit 1; }
  case "$HOME" in */tests/parts/*/home) ;; *) echo "HOME is $HOME"; exit 1 ;; esac
  case "$TMPDIR" in */tests/parts/*/tmp) ;; *) echo "TMPDIR is $TMPDIR"; exit 1 ;; esac
  case "$GOCACHE" in */tests/parts/*/caches/*) ;; *) echo "GOCACHE is $GOCACHE"; exit 1 ;; esac
  exit 0 ;;
esac
exit 9
`

// A list job of the kind command lists its items sorted, and its part runs every item in its own
// process and reports each outcome with the output of a failed item, under the environment of
// rule 11.
func TestListJobRunsEveryItem(t *testing.T) {
	t.Parallel()
	source := packSource(t, map[string]string{"item.sh": itemScript})
	rec := newRecorder()
	r := newTestRunner(t, t.TempDir(), source, rec, func(o *Options) {
		o.Env = append(o.Env, "LGTM_TOKEN=secret", "CLAUDE_CONFIG_DIR=/nowhere", "ANTHROPIC_API_KEY=key")
	})
	definition := definitionText(t, map[string]any{
		"key": "unit", "kind": "command", "env": map[string]string{"SUITE_WORD": "kept"},
		"command": map[string]string{"list": "printf 'env\\nb\\na\\n'", "run": "./item.sh {item}"},
	})
	cmd, job := listCommand(source, definition, "unit")
	if got := r.Begin(cmd, 2); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	part := runListed(t, r, rec, cmd, 2)
	ended := rec.ended(t, part, 20*time.Second)
	if ended.GetFault() != faultNone || ended.GetResultCount() != 3 {
		t.Fatalf("the part ended with %v and %d results: %s", ended.GetFault(), ended.GetResultCount(), ended.GetOutput())
	}
	if ended.GetPeakWorkers() == 0 || ended.GetPeakWorkers() > 2 || (ended.GetCommandPeakBytes() == 0 && ended.GetPeakMemoryBytes() == 0) {
		t.Fatalf("Missing or invalid runner memory measurement: %v", ended)
	}
	items, pages := rec.listed(job)
	if !slices.Equal(items, []string{"a", "b", "env"}) || pages[0].GetItemCount() != 3 {
		t.Fatalf("listed %v", items)
	}
	results := rec.results(part)
	if results["a"].GetOutcome() != outcomePassed || results["a"].Output != nil {
		t.Errorf("a: %v", results["a"])
	}
	if results["b"].GetOutcome() != outcomeFailed || !strings.Contains(results["b"].GetOutput(), "boom from b") {
		t.Errorf("b: %v", results["b"])
	}
	if results["env"].GetOutcome() != outcomePassed {
		t.Errorf("env: %v %s", results["env"].GetOutcome(), results["env"].GetOutput())
	}
	if entries, _ := os.ReadDir(filepath.Join(r.opts.StateDir, "tests", "parts")); len(entries) != 0 {
		t.Errorf("the part's folder stayed: %v", entries)
	}
}

// A runner holds one job at a time: another job is refused with FAILED, and StopTestJob ends the
// running one as stopped.
func TestBusyRunnerAndStop(t *testing.T) {
	// Serial. Stopping the job can kill its running process group.
	source := packSource(t, map[string]string{"x": ""})
	rec := newRecorder()
	r := fixtureRunner(t, t.TempDir(), source, rec, func(o *Options) { o.StopMinimum = time.Minute })
	definition := definitionText(t, map[string]any{"key": "slow", "kind": "command", "command": map[string]string{"whole": "sleep 60"}})
	first, job := partCommand(source, definition, "slow", "", "slow")
	if got := r.Begin(first, 1); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	second, _ := partCommand(source, definition, "slow", "", "slow")
	if got := r.Begin(second, 1); got != linkv1.CommandOutcome_COMMAND_OUTCOME_FAILED {
		t.Fatalf("a second job was answered %v", got)
	}
	started := time.Now()
	r.Stop(job)
	ended := rec.ended(t, job, 10*time.Second)
	if ended.GetFault() != faultStopped {
		t.Fatalf("the stopped part ended with %v", ended.GetFault())
	}
	if time.Since(started) > 5*time.Second {
		t.Errorf("the stop took %s", time.Since(started))
	}
	waitFor(t, func() bool { return !r.Busy() })
	third, _ := partCommand(source, definition, "slow", "", "slow")
	if got := r.Begin(third, 1); got != outcomeDone {
		t.Fatalf("after the stop, a job was answered %v", got)
	}
}

// The server keeps the place of a stopped job until its end is reported. The runner therefore reports the end of
// a job that never reached it or that it already forgot, once for each stop, and nothing stays on its disk.
func TestStopOfAJobThatTheRunnerDoesNotHave(t *testing.T) {
	t.Parallel()
	state, rec := t.TempDir(), newRecorder()
	r := testRunner(t, state, nil, rec, nil)
	id := newID()
	if got := r.Stop(id); got != outcomeDone {
		t.Fatalf("The stop was answered %v.", got)
	}
	if ended := rec.ended(t, id, 5*time.Second); ended.GetFault() != faultStopped {
		t.Fatalf("The job ended with %v.", ended.GetFault())
	}
	waitFor(t, func() bool { return !fileExists(filepath.Join(state, "tests", "jobs", id)) })

	// The end of a job that is still on its way is not reported before the job ended.
	if err := r.mark(id); err != nil {
		t.Fatal(err)
	}
	if got := r.Stop(id); got != outcomeDone {
		t.Fatalf("The stop was answered %v.", got)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if n := len(rec.events); n != 1 {
		t.Errorf("The runner sent %d reports, want one.", n)
	}
}

func TestStopAllCancelsListAndWaitingPart(t *testing.T) {
	t.Parallel()
	rec := newRecorder()
	r := testRunner(t, t.TempDir(), nil, rec, nil)
	// Hold the list after its last report, before release can start the part.
	list := newJob(r, jobSpec{id: newID(), list: true}, 1)
	list.started = true
	list.listed.Store(true)
	list.handover = newPrepared(r, list.spec)
	r.job = list
	part, id := partCommand(&testSource{}, "{}", "unit", list.id, "item")
	if r.Begin(part, 1) != outcomeDone {
		t.Fatal("The part did not queue behind the list.")
	}
	r.StopAll()
	r.release(list)
	if !list.stopped.Load() || list.ctx.Err() == nil || r.Busy() || r.kept != nil {
		t.Fatal("The runner retained work after losing the Tests role.")
	}
	if got := rec.ended(t, id, 5*time.Second); got.GetFault() != faultStopped {
		t.Fatalf("The waiting part ended with %v.", got)
	}
}

// A runner that restarts during a part reports it as interrupted (rule 47).
func TestInterruptedJobAfterRestart(t *testing.T) {
	// Serial. Stopping the job can kill its running process group.
	state := t.TempDir()
	source := packSource(t, map[string]string{"x": ""})
	first := newRecorder()
	r := fixtureRunner(t, state, source, first, func(o *Options) { o.StopMinimum = time.Minute })
	definition := definitionText(t, map[string]any{"key": "slow", "kind": "command", "command": map[string]string{"whole": "sleep 60"}})
	cmd, job := partCommand(source, definition, "slow", "", "slow")
	if got := r.Begin(cmd, 1); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	r.Shutdown()
	first.mu.Lock()
	for _, event := range first.events {
		if event.GetTestPartEnded() != nil {
			t.Errorf("a stopping runner reported the end of its part")
		}
	}
	first.mu.Unlock()

	second := newRecorder()
	fixtureRunner(t, state, source, second, nil)
	ended := second.ended(t, job, 10*time.Second)
	if ended.GetFault() != linkv1.TestJobFault_TEST_JOB_FAULT_INTERRUPTED {
		t.Fatalf("the restarted runner reported %v", ended.GetFault())
	}
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(state, "tests", "jobs", job))
		return errors.Is(err, os.ErrNotExist)
	})
}

// A source whose digest does not match is unavailable, a missing tool is named, a failed prepare
// keeps its output, and a definition with a key budget is not valid.
func TestJobFaults(t *testing.T) {
	t.Parallel()
	source := packSource(t, map[string]string{"x": ""})
	rec := newRecorder()
	r := fixtureRunner(t, t.TempDir(), source, rec, nil)
	run := func(definition, suite string, change func(*linkv1.ListTests)) *linkv1.TestPartEnded {
		t.Helper()
		cmd, job := listCommand(source, definition, suite)
		if change != nil {
			change(cmd.GetListTests())
		}
		if got := r.Begin(cmd, 1); got != outcomeDone {
			t.Fatalf("Begin answered %v", got)
		}
		ended := rec.ended(t, job, 20*time.Second)
		_, pages := rec.listed(job)
		if len(pages) != 1 || pages[0].GetFault() != ended.GetFault() {
			t.Errorf("the list reported %v, and the part ended %v", pages, ended.GetFault())
		}
		waitFor(t, func() bool { return !r.Busy() })
		return ended
	}
	whole := definitionText(t, map[string]any{"key": "w", "kind": "command", "command": map[string]string{"whole": "true"}})
	if got := run(whole, "w", func(c *linkv1.ListTests) { c.SourceSha256 = make([]byte, 32) }); got.GetFault() != faultSource {
		t.Errorf("a wrong digest ended %v", got.GetFault())
	}
	cargo := definitionText(t, map[string]any{"key": "w", "kind": "command", "needs": map[string]any{"tools": []string{"cargo>=1.70"}},
		"command": map[string]string{"whole": "true"}})
	if got := run(cargo, "w", nil); got.GetFault() != faultToolMissing || !strings.Contains(got.GetOutput(), "cargo") {
		t.Errorf("a missing tool ended %v: %q", got.GetFault(), got.GetOutput())
	}
	prepare := definitionText(t, map[string]any{"key": "w", "kind": "command", "prepare": []string{"echo preparing; exit 4"},
		"command": map[string]string{"whole": "true"}})
	if got := run(prepare, "w", nil); got.GetFault() != faultPrepare || !strings.Contains(got.GetOutput(), "preparing") {
		t.Errorf("a failed prepare ended %v: %q", got.GetFault(), got.GetOutput())
	}
	budget := `{"suites":[{"key":"w","kind":"command","budget":30,"command":{"whole":"true"}}]}`
	if got := run(budget, "w", nil); got.GetFault() != faultDefinition {
		t.Errorf("a definition with a budget ended %v", got.GetFault())
	}
	if got := source.fetches.Load(); got != 2 {
		t.Errorf("the source was fetched %d times, and the cache should hold it after the first good fetch", got)
	}
}

// A part that comes in two pages runs when its last page arrives, and runs only the named items,
// with the budget of each and the stop at three times it.
func TestPartInPages(t *testing.T) {
	t.Parallel()
	source := packSource(t, map[string]string{"item.sh": "#!/bin/sh\n[ \"$1\" = slow ] && sleep 30\necho ran \"$1\" >> \"$HOME/../ran\"\nexit 0\n"})
	rec := newRecorder()
	r := fixtureRunner(t, t.TempDir(), source, rec, func(o *Options) { o.StopMinimum = 500 * time.Millisecond })
	definition := definitionText(t, map[string]any{"key": "p", "kind": "command",
		"command": map[string]string{"list": "printf '%s\\n' fast slow third never", "run": "./item.sh {item}"}})
	job := newID()
	page := func(n uint32, items ...string) *linkv1.Command {
		return &linkv1.Command{Id: newID(), Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{
			RunId: newID(), JobId: job, SuiteKey: "p", Os: hostOS(), TreeId: source.tree,
			SourceBytes: uint64(len(source.data)), SourceSha256: source.digest, Definition: definition,
			Page: n, Pages: 2, Items: items, TestBudgetMilliseconds: 100,
			Exceptions: []*linkv1.TestBudgetException{{Item: "fast", BudgetMilliseconds: 60_000}},
		}}}
	}
	if got := r.Begin(page(0, "fast", "slow"), 2); got != outcomeDone {
		t.Fatalf("the first page was answered %v", got)
	}
	time.Sleep(200 * time.Millisecond)
	if rec.results(job)["fast"] != nil {
		t.Fatal("the part ran before its last page arrived")
	}
	if got := r.Begin(page(1, "third"), 2); got != outcomeDone {
		t.Fatalf("the second page was answered %v", got)
	}
	ended := rec.ended(t, job, 20*time.Second)
	if ended.GetFault() != faultNone || ended.GetResultCount() != 3 {
		t.Fatalf("the part ended %v with %d results", ended.GetFault(), ended.GetResultCount())
	}
	if _, pages := rec.listed(job); len(pages) != 0 {
		t.Errorf("a part listed its items")
	}
	results := rec.results(job)
	if results["fast"].GetOutcome() != outcomePassed || results["third"].GetOutcome() != outcomePassed {
		t.Errorf("fast %v, third %v", results["fast"].GetOutcome(), results["third"].GetOutcome())
	}
	slow := results["slow"]
	if slow.GetOutcome() != outcomeAtLimit || !strings.Contains(slow.GetOutput(), atLimitWords) {
		t.Errorf("slow ended %v: %q", slow.GetOutcome(), slow.GetOutput())
	}
	if slow.GetDurationMilliseconds() > 10_000 {
		t.Errorf("slow ran %d ms past a limit of 500 ms", slow.GetDurationMilliseconds())
	}
}

// Every rule of rule 24 and 25 that a careless parser would let through refuses the file.
func TestParseDefinition(t *testing.T) {
	t.Parallel()
	good := `{"suites":[{"key":"go","kind":"go","os":["linux","macos"],"services":{"postgres":{"variable":"LGTM_TEST_POSTGRES"}},
		"needs":{"tools":["go>=1.24"],"arch":["amd64"]},"go":{"race":true}},
		{"key":"browser","kind":"command","network":"loopback","command":{"list":"ls e2e","run":"pnpm exec playwright test {item}"}}]}`
	definition, err := ParseDefinition(good)
	if err != nil {
		t.Fatalf("a good definition was refused: %v", err)
	}
	if suite, _ := definition.suite("go"); !slices.Equal(suite.legs(), []string{"linux", "macos"}) {
		t.Errorf("the legs are %v", suite.legs())
	}
	for name, text := range map[string]string{
		"budget":          `{"suites":[{"key":"a","kind":"command","budget":3,"command":{"whole":"true"}}]}`,
		"unknown kind":    `{"suites":[{"key":"a","kind":"cargo"}]}`,
		"no suites":       `{"suites":[]}`,
		"twice":           `{"suites":[{"key":"a","kind":"go"},{"key":"a","kind":"go"}]}`,
		"bad key":         `{"suites":[{"key":"A","kind":"go"}]}`,
		"run without":     `{"suites":[{"key":"a","kind":"command","command":{"list":"ls","run":"echo"}}]}`,
		"refused env":     `{"suites":[{"key":"a","kind":"go","env":{"LGTM_X":"1"}}]}`,
		"bad network":     `{"suites":[{"key":"a","kind":"go","network":"none"}]}`,
		"bad os":          `{"suites":[{"key":"a","kind":"go","os":["windows"]}]}`,
		"top-level extra": `{"suites":[{"key":"a","kind":"go"}],"x":1}`,
		"two objects":     `{"suites":[{"key":"a","kind":"go"}]}{}`,
	} {
		if _, err := ParseDefinition(text); err == nil {
			t.Errorf("%s: the definition was accepted", name)
		}
	}
}

// Unpacking refuses an entry that leaves the part's folder, also through a link of the source.
func TestUnpackStaysInside(t *testing.T) {
	t.Parallel()
	write := func(entries ...*tar.Header) string {
		var buf bytes.Buffer
		zipped := gzip.NewWriter(&buf)
		archive := tar.NewWriter(zipped)
		for _, header := range entries {
			_ = archive.WriteHeader(header)
			if header.Size > 0 {
				_, _ = archive.Write(bytes.Repeat([]byte("x"), int(header.Size)))
			}
		}
		_ = archive.Close()
		_ = zipped.Close()
		path := filepath.Join(t.TempDir(), "source.tar.gz")
		if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	outside := t.TempDir()
	for name, archive := range map[string]string{
		"step up":  write(&tar.Header{Name: "../escape", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}),
		"absolute": write(&tar.Header{Name: "/tmp/escape", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}),
		"through a link": write(&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: outside},
			&tar.Header{Name: "link/escape", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}),
	} {
		if err := unpack(archive, t.TempDir()); err == nil {
			t.Errorf("%s: unpack accepted the entry", name)
		}
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Errorf("a file was written outside: %v", entries)
	}
}

// The tools scan reports what it finds on the search path, with a version read by a bounded probe.
func TestScanToolsReadsVersions(t *testing.T) {
	t.Parallel()
	bin := devtest.ToolDir(t)
	write := func(name, script string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("node", `test "$PWD" = / && test "$COREPACK_ENABLE_NETWORK" = 0 && echo v22.11.0`)
	write("git", "echo git version 2.47.1\n")
	write("pnpm", "sleep 10\n")
	write("initdb", "echo 'initdb (PostgreSQL) 16.4'\n")
	write("pg_ctl", "echo 'pg_ctl (PostgreSQL) 16.4'\n")
	shell := filepath.Dir(lookPath("sh", testEnv(t)))
	env := []string{"PATH=" + bin + ":" + shell}
	started := time.Now()
	tools := ScanTools(context.Background(), env)
	if time.Since(started) > 5*time.Second {
		t.Errorf("the scan took %s with a probe that hangs", time.Since(started))
	}
	got := map[string]string{}
	for _, tool := range tools {
		got[tool.Name] = tool.Version
	}
	want := map[string]string{"node": "22.11.0", "git": "2.47.1", "pnpm": "", "postgres": "16.4"}
	for name, version := range want {
		if have, ok := got[name]; !ok || have != version {
			t.Errorf("%s: found %v with version %q, want %q", name, ok, have, version)
		}
	}
	if _, ok := got["go"]; ok && lookPath("go", env) == "" {
		t.Errorf("go was reported without being on the search path")
	}
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("the condition did not hold within 15 seconds")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A suite with network loopback runs each process in a network namespace that holds only
// loopback, and loopback is up (rule 12).
func TestLoopbackSuite(t *testing.T) {
	t.Parallel()
	if hostOS() != osLinux {
		t.Skip("the namespace exists on Linux only")
	}
	if exec.Command(testSandboxProgram(t), "--unshare-net", "--ro-bind", "/", "/", "--", "true").Run() != nil {
		t.Skip("this machine does not allow a user namespace")
	}
	source := packSource(t, map[string]string{"x": ""})
	rec := newRecorder()
	r := newTestRunner(t, t.TempDir(), source, rec, nil)
	check := `links=$(ip -o link | grep -vc ': lo:'); [ "$links" = 0 ] || { ip -o link; exit 1; }; ip -o link show lo | grep -q UP`
	definition := definitionText(t, map[string]any{"key": "browser", "kind": "command", "network": "loopback",
		"command": map[string]string{"whole": check}})
	cmd, _ := listCommand(source, definition, "browser")
	if got := r.Begin(cmd, 1); got != outcomeDone {
		t.Fatalf("Begin answered %v", got)
	}
	part := runListed(t, r, rec, cmd, 1)
	ended := rec.ended(t, part, 20*time.Second)
	if ended.GetFault() != faultNone {
		t.Fatalf("the part ended %v: %s", ended.GetFault(), ended.GetOutput())
	}
	if result := rec.results(part)["browser"]; result.GetOutcome() != outcomePassed {
		t.Errorf("the item ended %v: %s", result.GetOutcome(), result.GetOutput())
	}
}

func TestMemoryCeilingCanOnlyReduceRunnerSlots(t *testing.T) {
	t.Parallel()
	r := &Runner{ctx: t.Context()}
	for _, tc := range []struct {
		limit uint32
		want  int
	}{{0, 6}, {2, 2}, {12, 6}} {
		cmd := &linkv1.Command{Action: &linkv1.Command_RunTestPart{RunTestPart: &linkv1.RunTestPart{Pages: 2, MaxParallel: tc.limit}}}
		spec, ok := jobSpecOf(cmd)
		if !ok {
			t.Fatal("Invalid job")
		}
		j := newJob(r, spec, 6)
		j.cancel()
		if j.slots != tc.want {
			t.Fatalf("Limit %d got %d slots", tc.limit, j.slots)
		}
		spec.maxParallel++
		if j.addPage(spec) {
			t.Fatal("Changed slot limit between pages")
		}
	}
}
