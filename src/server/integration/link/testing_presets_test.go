package linktest

import (
	"bytes"
	"encoding/json"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
)

const presetJournal = "commands.jsonl"

type presetInvocation struct {
	Tool string
	Args []string
	Item string
}

// TestTestingRunnerPresets covers T14. The server and three runners start once, and the
// Go suite compiles on both agent supervisors, so this check can take longer than 20 seconds.
func TestTestingRunnerPresets(t *testing.T) {
	t.Parallel()
	nine := newSprintNineFixture(t, lifecycleOptions{})
	f := &testingFixture{
		sprintNineFixture: nine,
		tests:             lgtmv1connect.NewTestServiceClient(copyProjectHTTPClient(nine.server.HTTPClient), nine.server.URL),
		plans:             make(map[string][][]sprintNineAction),
	}
	f.plan9 = f.scenario

	tools := buildPresetTools(t)
	bins := map[string]string{"linux": presetToolPath(t, tools), "macos": presetToolPath(t, tools)}
	runners := make(map[string]string, len(bins))
	for _, osName := range []string{"linux", "macos"} {
		runners[osName] = startPresetRunner(t, f, osName, bins[osName])
	}
	f.waitChoice(t)

	cases := []struct {
		name, suite string
		files       map[string]string
		items       []string
		systems     []string
	}{
		{
			name: "Go", suite: "go",
			files: map[string]string{
				"go.mod":              "module example.invalid/preset\n\ngo 1.26.0\n",
				"sample/os_darwin.go": "package sample\n",
				"sample/unit_test.go": "package sample\nimport \"testing\"\nfunc TestPreset(t *testing.T) {}\n",
			},
			items: []string{"example.invalid/preset/sample TestPreset"}, systems: []string{"linux", "macos"},
		},
		{
			name: "Node with Playwright", suite: "browser",
			files: map[string]string{
				"package.json":          `{"devDependencies":{"@playwright/test":"1.0.0"}}`,
				"pnpm-lock.yaml":        "lockfileVersion: '9.0'\n",
				"playwright.config.ts":  "export default {testDir: 'specs'};\n",
				"specs/alpha.2.spec.ts": "// A second test file for the Playwright stand-in.\n",
				"specs/alphaX2.spec.ts": "// A similar name for the Playwright stand-in.\n",
			},
			items: []string{"specs/alpha.2.spec.ts", "specs/alphaX2.spec.ts"}, systems: []string{"linux"},
		},
		{
			name: "Python", suite: "python",
			files: map[string]string{
				"pyproject.toml":      "[project]\nname = \"preset\"\nversion = \"0.0.0\"\n",
				"uv.lock":             "version = 1\n",
				"tests/test_alpha.py": "def test_alpha():\n    pass\n",
				"tests/test_beta.py":  "def test_beta():\n    pass\n",
			},
			items: []string{"tests/test_alpha.py", "tests/test_beta.py"}, systems: []string{"linux"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Serial. The cases share the parent fixture (bins, f).
			checkout, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			sprintSevenGit(t, checkout, "init", "--initial-branch=main")
			writePresetFiles(t, checkout, tc.files)
			commit := sprintNineCommit(t, checkout, "Preset fixture")
			added := requireAddReply(t, addFolder(t.Context(), f.projects, f.id, newPairedID(), checkout), f.id, checkout)
			repositoryID := added.GetRepository().GetId()

			before := make(map[string]int, len(bins))
			for osName, bin := range bins {
				before[osName] = len(readPresetJournal(t, bin))
			}
			f.planMu.Lock()
			f.plans[tc.name] = [][]sprintNineAction{{testingRun("preset-run", nil)}}
			f.planMu.Unlock()
			leadID := f.createLeadOn(t, repositoryID, tc.name, nil)
			startID := f.nextStart(t, leadID, 0)
			runID := f.runID(t, startID, "preset-run")
			run := requirePresetRun(t, f, repositoryID, commit, runID, tc.suite, tc.items, tc.systems, runners)

			settings, err := f.tests.GetTestSettings(t.Context(), connect.NewRequest(&webv1.GetTestSettingsRequest{RepositoryId: repositoryID}))
			if err != nil {
				t.Fatalf("Could not read the shipped settings: %v.", err)
			}
			if settings.Msg.GetSource() != webv1.TestDefinitionSource_TEST_DEFINITION_SOURCE_PRESET ||
				run.GetDefinitionSha256() == "" || settings.Msg.GetDefinitionSha256() != run.GetDefinitionSha256() ||
				len(settings.Msg.GetProposals()) != 0 {
				t.Errorf("The repository settings did not record the preset used by the run: %v.", settings.Msg)
			}

			for _, osName := range []string{"linux", "macos"} {
				journal := readPresetJournal(t, bins[osName])[before[osName]:]
				if !slices.Contains(tc.systems, osName) {
					if len(journal) != 0 {
						t.Errorf("The %s runner executed commands outside its legs: %v.", osName, journal)
					}
					continue
				}
				checkPresetJournal(t, tc.suite, osName, journal, tc.items)
			}
		})
	}
}

func requirePresetRun(t *testing.T, f *testingFixture, repositoryID, commit, runID, suite string, items, systems []string, runners map[string]string) *webv1.TestRun {
	t.Helper()
	ended := f.ended(t, runID)
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_PASSED)
	run := ended.GetRun()
	if run.GetRepositoryId() != repositoryID || run.GetCommit() != commit || run.GetWithChanges() {
		t.Fatalf("The run did not use the committed preset fixture: %v.", run)
	}
	if len(run.GetLegs()) != len(systems) {
		t.Fatalf("The %s preset has legs %v, want %v.", suite, run.GetLegs(), systems)
	}

	reply, err := f.tests.ListTestResults(t.Context(), connect.NewRequest(&webv1.ListTestResultsRequest{RunId: runID}))
	if err != nil {
		t.Fatalf("Could not read the preset's test results: %v.", err)
	}
	if len(reply.Msg.GetResults()) != len(items)*len(systems) || reply.Msg.GetNextPageToken() != "" {
		t.Fatalf("The run returned the wrong number of test results: %v.", reply.Msg)
	}
	for _, osName := range systems {
		leg := testingLeg(run, suite, osName)
		if leg.GetState() != webv1.TestLegState_TEST_LEG_STATE_PASSED || int(leg.GetItems()) != len(items) {
			t.Errorf("The %s leg on %s did not pass %d items: %v.", suite, osName, len(items), leg)
		}
		var got []string
		for _, result := range reply.Msg.GetResults() {
			if result.GetOs() != osName {
				continue
			}
			if result.GetSuiteKey() != suite || result.GetRunnerId() != runners[osName] ||
				result.GetOutcome() != webv1.TestResultOutcome_TEST_RESULT_OUTCOME_PASSED {
				t.Errorf("An item did not pass on the expected runner of the %s leg: %v.", osName, result)
			}
			got = append(got, result.GetItem())
		}
		slices.Sort(got)
		if !slices.Equal(got, items) {
			t.Errorf("The %s leg ran %v, want %v.", osName, got, items)
		}
	}
	return run
}

func checkPresetJournal(t *testing.T, suite, osName string, journal []presetInvocation, items []string) {
	t.Helper()
	var prefix [][]string
	switch suite {
	case "go":
		prefix = [][]string{{"go", "mod", "download"}}
	case "browser":
		prefix = [][]string{
			{"pnpm", "install", "--frozen-lockfile"}, {"playwright", "install", "chromium"},
			{"playwright", "test", "--list", "--reporter=json", "--pass-with-no-tests"},
		}
	case "python":
		prefix = [][]string{{"uv", "sync"}, {"pytest", "--collect-only", "-q"}}
	}
	if len(journal) < len(prefix) {
		t.Fatalf("The %s runner's journal for %s is missing commands: %v.", osName, suite, journal)
	}
	for i, want := range prefix {
		got := append([]string{journal[i].Tool}, journal[i].Args...)
		if !slices.Equal(got, want) {
			t.Errorf("The %s runner's command %d is %q, want %q.", osName, i+1, got, want)
		}
	}
	if suite == "go" {
		compiled := slices.ContainsFunc(journal[len(prefix):], func(invocation presetInvocation) bool {
			return invocation.Tool == "go" && slices.Contains(invocation.Args, "-c") && invocation.Args[0] == "test"
		})
		if !compiled {
			t.Errorf("The %s runner did not compile the Go test: %v.", osName, journal)
		}
		return
	}
	var ran []string
	for _, invocation := range journal[len(prefix):] {
		ran = append(ran, invocation.Item)
	}
	slices.Sort(ran)
	if !slices.Equal(ran, items) {
		t.Errorf("The %s runner's item commands selected %q, want %q. Journal: %v.", osName, ran, items, journal)
	}
}

func startPresetRunner(t *testing.T, f *testingFixture, osName, bin string) string {
	t.Helper()
	opts := newClient(t, new(diagnostics))
	opts.Runner = &runnertest.RunnerFixture{}
	environment := opts.Getenv
	home := filepath.Dir(bin)
	goDir := filepath.Join(home, "toolchain")
	// The agent supervisor exposes tool folders under its own home read-only. A Go
	// installation in the developer's home isn't visible to a test runner.
	if !strings.HasPrefix(runtime.GOROOT(), "/usr/") && !strings.HasPrefix(runtime.GOROOT(), "/opt/") {
		if err := os.CopyFS(goDir, os.DirFS(runtime.GOROOT())); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(bin, "go-real")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(goDir, "bin", "go"), filepath.Join(bin, "go-real")); err != nil {
			t.Fatal(err)
		}
	}
	// Keep the journal on the host side of the read-only tools mount.
	listener, err := net.Listen("unix", filepath.Join(bin, "log.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			journal, err := os.OpenFile(filepath.Join(bin, presetJournal), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
			if err == nil {
				_, err = io.Copy(journal, io.LimitReader(conn, 8192))
				journal.Close()
				if err == nil {
					conn.Write([]byte{1})
				}
			}
			conn.Close()
		}
	}()

	opts.Getenv = func(name string) string {
		switch name {
		case "HOME":
			return home
		case "PATH":
			return strings.Join([]string{bin, filepath.Join(goDir, "bin"), "/usr/local/bin", "/usr/bin", "/bin"}, string(os.PathListSeparator))
		case "LGTM_RUNNER_TEST_OS":
			return osName
		default:
			return environment(name)
		}
	}
	id := join(t, f.page, opts, f.server.URL)
	_, err = f.page.ApproveRunner(t.Context(), connect.NewRequest(&webv1.ApproveRunnerRequest{
		Id: id, Name: "Preset runner " + osName, RunsTests: true,
	}))
	if err != nil {
		t.Fatalf("Could not approve the %s testing runner: %v.", osName, err)
	}
	startRunner(t, opts)
	waitForClient(t, f.page, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	return id
}

func buildPresetTools(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test-tools")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", path, "./testdata/test-tools")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the preset stand-ins: %v. %s", err, output)
	}
	return path
}

func presetToolPath(t *testing.T, tools string) string {
	t.Helper()
	home, err := os.MkdirTemp("", "p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	bin, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(bin, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go", "node", "pnpm", "playwright", "uv", "pytest"} {
		if err := os.Link(tools, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(goTool, filepath.Join(bin, "go-real")); err != nil {
		t.Fatal(err)
	}
	return bin
}

func writePresetFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func readPresetJournal(t *testing.T, bin string) []presetInvocation {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(bin, presetJournal))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var journal []presetInvocation
	for line := range bytes.Lines(data) {
		var invocation presetInvocation
		if err := json.Unmarshal(line, &invocation); err != nil {
			t.Fatalf("Could not read a stand-in's command: %v.", err)
		}
		journal = append(journal, invocation)
	}
	return journal
}

// TestTestingPresetTools checks the stand-ins without a server or runner.
func TestTestingPresetTools(t *testing.T) {
	t.Parallel()
	bin := presetToolPath(t, buildPresetTools(t))
	source, report := t.TempDir(), filepath.Join(t.TempDir(), "report.json")
	writePresetFiles(t, source, map[string]string{"specs/alpha.spec.ts": "", "tests/test_alpha.py": ""})
	invoke := func(tool string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), filepath.Join(bin, tool), args...)
		cmd.Args[0] = tool
		cmd.Dir = source
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "PLAYWRIGHT_JSON_OUTPUT_FILE="+report)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v failed: %v. %s", tool, args, err, out)
		}
		return string(out)
	}
	invoke("pnpm", "install", "--frozen-lockfile")
	invoke("playwright", "install", "chromium")
	invoke("playwright", "test", "--list", "--reporter=json", "--pass-with-no-tests")
	data, err := os.ReadFile(report)
	if err != nil || !bytes.Contains(data, []byte("alpha.spec.ts")) {
		t.Fatalf("The Playwright stand-in did not write the discovery report: %q (%v).", data, err)
	}
	invoke("playwright", "test", "alpha\\.spec\\.ts$", "--reporter=line", "--workers=1", "--output", t.TempDir())
	invoke("uv", "sync")
	if got := invoke("pytest", "--collect-only", "-q"); !strings.Contains(got, "tests/test_alpha.py::") {
		t.Errorf("The pytest stand-in did not list the test file: %q.", got)
	}
	invoke("pytest", "-q", "--", filepath.Join(source, "tests", "test_alpha.py"))
	if got := invoke("go", "version"); !strings.HasPrefix(got, "go version go") {
		t.Errorf("The Go wrapper did not invoke the installed Go toolchain: %q.", got)
	}
	journal := readPresetJournal(t, bin)
	if len(journal) != 7 || journal[3].Item != "specs/alpha.spec.ts" || journal[6].Item != "tests/test_alpha.py" {
		t.Fatalf("The stand-ins did not record the commands and selected test files: %v.", journal)
	}
}
