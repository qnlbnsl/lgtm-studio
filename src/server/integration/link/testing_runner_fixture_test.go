package linktest

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1/lgtmv1connect"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
)

// The paired checks of the testing runner (stage 2, part 11, sprint 1) run the real server and two
// real runners against a real PostgreSQL. The machine of the fixture of sprint 9 runs agents, with
// the stand-in as the adapter of each, and holds the repository. A second machine is approved with
// the role "Tests" only, and runs the suites. Every suite is of the kind command, and its items run
// the scripted test program testdata/test-suite, which the fixture builds onto the search path of
// the machine for tests. The design is docs/specs/2026-12-02-testing-runner-design.md.
//
// The website draws what the watches and calls of TestService and RunnerService answer. These
// checks read the same answers; the website's own checks (src/client/ui/e2e/testing-runner.spec.ts)
// prove what it draws from them.
//
// The checks choose these names, which the design leaves open:
//   - A suite of the fixture lists its items from the script suites/<key>.json of the source, and
//     a loopback service receives each item's report and releases waiting items.
//     The job sandbox has no access to the fixture's private folders.
//   - The machine for tests finds the fixture's own uv and pnpm, which print fixed versions, ahead of
//     the system's folders on its search path.

const (
	// testingWait bounds the wait for a run, which lists, prepares and runs its items on a loaded
	// host through the server's loop of one second.
	testingWait = 90 * time.Second
	// testingStopMinimum is the runner's least stop limit of a test in these checks, instead of
	// 60 seconds (rule 34).
	testingStopMinimum = "2s"
	// testingScripts is the folder of the scripts of the suites in the source.
	testingScripts = "suites"
	// The versions that the fixture's tools print.
	testingUV   = "0.0.7"
	testingPNPM = "9.99.1"
)

// testingStep mirrors one step of an item of the scripted test program.
type testingStep struct {
	Sleep       string `json:"sleep,omitempty"`
	Print       string `json:"print,omitempty"`
	Fail        string `json:"fail,omitempty"`
	Wait        string `json:"wait,omitempty"`
	Postgres    string `json:"postgres,omitempty"`
	AllocateMiB int    `json:"allocate_mib,omitempty"`
}

// testingReport mirrors the report of one item of the scripted test program.
type testingReport struct {
	Item        string    `json:"item"`
	Group       string    `json:"group"`
	PID         int       `json:"pid"`
	Folder      string    `json:"folder"`
	Environment []string  `json:"environment"`
	Started     time.Time `json:"started"`
	Ended       time.Time `json:"ended"`
	Database    *struct {
		FSync   string `json:"fsync"`
		Limited bool   `json:"limited"`
	} `json:"database"`
}

// variable returns the value of a variable of the item's environment, and whether it was set.
func (r testingReport) variable(name string) (string, bool) {
	for _, entry := range r.Environment {
		if value, found := strings.CutPrefix(entry, name+"="); found {
			return value, true
		}
	}
	return "", false
}

// testingSuite is one suite of the fixture's test definition. Its items become the script
// suites/<key>.json, and more holds the suite's other keys, such as os, needs or services.
type testingSuite struct {
	key   string
	items map[string][]testingStep
	more  map[string]any
}

// testingRunner is one machine with the role "Tests".
type testingRunner struct {
	opts runnertest.Options
	id   string
	run  *runningRunner
	// harnessMarker is written when a harness program of the runner's search path runs.
	harnessMarker string
}

// testingFixture is the fixture of sprint 9 with a machine for tests.
type testingFixture struct {
	*sprintNineFixture

	tests  lgtmv1connect.TestServiceClient
	runner *testingRunner
	// The jobs send synthetic observations to the fixture over loopback.
	suite, observer   string
	reports, released sync.Map
	// plans holds the turns of the agent whose first start has the goal.
	plans map[string][][]sprintNineAction
}

// testingRunnerOptions changes a machine for tests.
type testingRunnerOptions struct {
	// env adds variables to the runner's environment, such as XDG_RUNTIME_DIR.
	env map[string]string
	// uv is the version that the runner's uv prints, testingUV by default.
	uv string
}

// newTestingFixture starts the fixture of sprint 9 and one machine for tests, approved with the
// role "Tests" only.
func newTestingFixture(t *testing.T) *testingFixture {
	t.Helper()
	return newTestingFixtureWithReviewer(t, false)
}
func newTestingFixtureWithReviewer(t *testing.T, reviewer bool) *testingFixture {
	t.Helper()
	return newTestingWithOptions(t, reviewer, lifecycleOptions{})
}

func newTestingWithOptions(t *testing.T, reviewer bool, options lifecycleOptions) *testingFixture {
	t.Helper()
	nine := newSprintNineFixture(t, options)
	f := &testingFixture{sprintNineFixture: nine, plans: make(map[string][][]sprintNineAction)}
	f.tests = lgtmv1connect.NewTestServiceClient(copyProjectHTTPClient(f.server.HTTPClient), f.server.URL)
	f.plan9 = f.scenario
	configureGovernedLead(t, f.sprintSixFixture, reviewer)
	observer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			var report testingReport
			if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&report) != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			f.reports.Store(report.Item, report)
		case http.MethodGet:
			if _, ok := f.released.Load(r.URL.Query().Get("wait")); !ok {
				w.WriteHeader(http.StatusNotFound)
			}
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(observer.Close)
	f.observer = observer.URL
	f.suite = buildTestingSuite(t)
	f.runner = f.startRunner(t, "Testing machine", testingRunnerOptions{})
	return f
}

// buildTestingSuite builds the scripted test program.
func buildTestingSuite(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "test-suite")
	ctx, cancel := fixtureContext(t, 2*time.Minute)
	defer cancel()
	build := exec.CommandContext(ctx, "go", "build", "-buildvcs=false", "-o", path, "./testdata/test-suite")
	build.Env = append(os.Environ(), "GOPROXY=off")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("Could not build the scripted test program: %v. %s", err, output)
	}
	return path
}

// startRunner joins, approves and starts a machine with the role "Tests" only. Its search path
// holds the scripted test program, the fixture's uv and pnpm, and harness programs that write a
// marker when they run, ahead of the system's folders for the shell, Git and Docker.
func (f *testingFixture) startRunner(t *testing.T, name string, options testingRunnerOptions) *testingRunner {
	t.Helper()
	r := &testingRunner{opts: newClient(t, new(diagnostics))}
	// These runners have no real agent adapter. Test jobs still run in the
	// system sandbox, and receive only their own source and writable folders.
	r.opts.Runner = &runnertest.RunnerFixture{}
	home := r.opts.Getenv("HOME")
	bin := filepath.Join(home, "bin")
	r.harnessMarker = filepath.Join(home, "harness-ran")
	uv := testingOr(options.uv, testingUV)
	programs := map[string]string{
		"claude": "#!/bin/sh\necho claude >> '" + r.harnessMarker + "'\necho '1.0.0 (Claude Code)'\n",
		"codex":  "#!/bin/sh\necho codex >> '" + r.harnessMarker + "'\necho 'codex-cli 0.172.0'\n",
		"uv":     "#!/bin/sh\necho 'uv " + uv + "'\n",
		"pnpm":   "#!/bin/sh\necho '" + testingPNPM + "'\n",
	}
	if os.Mkdir(bin, 0o700) != nil {
		t.Fatal("Could not create the runner's folder of programs.")
	}
	for program, text := range programs {
		if os.WriteFile(filepath.Join(bin, program), []byte(text), 0o700) != nil {
			t.Fatal("Could not write a program of the runner's search path.")
		}
	}
	suite, err := os.ReadFile(f.suite)
	if err != nil || os.WriteFile(filepath.Join(bin, "test-suite"), suite, 0o700) != nil {
		t.Fatal("Could not put the scripted test program on the runner's search path.")
	}
	env := map[string]string{
		"HOME":              home,
		"OPENAI_API_KEY":    "synthetic-must-stay-out-of-jobs",
		"ANTHROPIC_API_KEY": "synthetic-must-stay-out-of-jobs",
		"PATH":              strings.Join([]string{bin, "/usr/local/bin", "/usr/bin", "/bin"}, ":"),
		// The runner's database runs in Docker where the host has it (rule 46).
		"DOCKER_HOST":                   os.Getenv("DOCKER_HOST"),
		"LGTM_RUNNER_TEST_STOP_MINIMUM": testingStopMinimum,
	}
	for key, value := range options.env {
		env[key] = value
	}
	r.opts.Getenv = func(variable string) string { return env[variable] }
	r.id = join(t, f.page, r.opts, f.server.URL)
	if _, err := f.page.ApproveRunner(t.Context(), connect.NewRequest(&webv1.ApproveRunnerRequest{
		Id: r.id, Name: name, RunsAgents: false, RunsTests: true,
	})); err != nil {
		t.Fatalf("The website service did not approve the machine for tests (%s).", connect.CodeOf(err))
	}
	r.run = startRunner(t, r.opts)
	waitForClient(t, f.page, r.id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	return r
}

// testingOr returns value, or fallback when value is empty.
func testingOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}

// row waits until the machine's row in WatchRunners matches, and returns it.
func (f *testingFixture) row(t *testing.T, id, what string, ready func(*webv1.Runner) bool) *webv1.Runner {
	t.Helper()
	var found *webv1.Runner
	waitFor(t, testingWait, what, func() bool {
		rows, _ := snapshot(t, f.page)
		for _, row := range rows {
			if row.GetId() == id && ready(row) {
				found = row
			}
		}
		return found != nil
	})
	return found
}

// suiteOf returns a suite whose items run the scripted test program.
func (f *testingFixture) suiteOf(key string, items map[string][]testingStep, more map[string]any) testingSuite {
	return testingSuite{key: key, items: items, more: more}
}

// definition returns the text of a test definition of the suites. Every suite is of the kind
// command, lists its items from its script, and names the local report service.
func (f *testingFixture) definition(t *testing.T, suites ...testingSuite) string {
	t.Helper()
	list := make([]map[string]any, 0, len(suites))
	for _, suite := range suites {
		script := testingScripts + "/" + suite.key + ".json"
		entry := map[string]any{
			"key":  suite.key,
			"kind": "command",
			"env":  map[string]string{"TEST_SUITE_REPORTS": f.observer},
			"command": map[string]string{
				"list": "test-suite list " + script,
				"run":  "test-suite run " + script + " {item}",
			},
		}
		for key, value := range suite.more {
			entry[key] = value
		}
		list = append(list, entry)
	}
	data, err := json.MarshalIndent(map[string]any{"suites": list}, "", "  ")
	if err != nil {
		t.Fatal("Could not write the test definition.")
	}
	return string(data) + "\n"
}

// commitSuites writes the test definition of the suites and their scripts into the repository's
// checkout and commits them on its base branch, before any project starts from it.
func (f *testingFixture) commitSuites(t *testing.T, suites ...testingSuite) string {
	t.Helper()
	definition := f.definition(t, suites...)
	files := map[string]string{".lgtm/tests.json": definition}
	for _, suite := range suites {
		data, err := json.Marshal(suite.items)
		if err != nil {
			t.Fatal("Could not write the script of a suite.")
		}
		files[testingScripts+"/"+suite.key+".json"] = string(data)
	}
	for name, text := range files {
		path := filepath.Join(f.checkout, name)
		if os.MkdirAll(filepath.Dir(path), 0o700) != nil || os.WriteFile(path, []byte(text), 0o600) != nil {
			t.Fatal("Could not write a file of the test definition into the checkout.")
		}
	}
	sprintNineCommit(t, f.checkout, "Test definition")
	return definition
}

// scenario plays the turns of the agent whose first start has a goal of the fixture's plans. Every
// later start of the agent answers each prompt.
func (f *testingFixture) scenario(id string, start *linkv1.StartAgent, again bool) sprintNineConfig {
	config := f.base(id, start)
	f.planMu.Lock()
	turns, found := f.plans[openingGoal(start)]
	f.planMu.Unlock()
	if found && !again {
		config.Turns = turns
	}
	return config
}

// testingPropose is the start of the first turn of every agent of these checks. The agent calls
// run_tests while the repository has no approved definition, so the file of its checkout becomes
// a proposal, and waits until the owner approved it (see approveFirst).
func testingPropose() []sprintNineAction {
	return []sprintNineAction{
		nineWhere("where"),
		nineCall(sprintSevenCall{Tool: "run_tests", Result: "propose"}),
		nineWait("approved"),
	}
}

// testingRun is a call of run_tests whose record is the marker name. It runs every suite unless
// the arguments name a scope, because a check without a change would find no suite affected.
func testingRun(name string, arguments map[string]any) sprintNineAction {
	call := map[string]any{"scope": "all"}
	for key, value := range arguments {
		call[key] = value
	}
	return nineCall(sprintSevenCall{Tool: "run_tests", Result: name, Arguments: call})
}

// lead creates a work project whose lead plays the turns, and returns the lead, its start and
// the project.
func (f *testingFixture) lead(t *testing.T, goal string, turns ...[]sprintNineAction) (lead, startID, projectID string) {
	t.Helper()
	f.planMu.Lock()
	f.plans[goal] = turns
	f.planMu.Unlock()
	return f.createLead(t, goal)
}

// repositoryAgent creates the repository's project, whose agent works in the main checkout and
// plays the turns, and returns the agent and its start.
func (f *testingFixture) repositoryAgent(t *testing.T, goal string, turns ...[]sprintNineAction) (agentID, startID string) {
	t.Helper()
	f.planMu.Lock()
	f.plans[goal] = turns
	f.planMu.Unlock()
	f.waitChoice(t)
	waitFor(t, sprintSixWait, "the machine to accept the repository's project", func() bool {
		reply, err := f.projects.CreateProject(t.Context(), keyed(&webv1.CreateProjectRequest{
			RunnerId: f.id, RepositoryId: f.repositoryID, Goal: goal, Harness: "claude", Kind: webv1.ProjectKind_PROJECT_KIND_REPOSITORY,
		}))
		if connect.CodeOf(err) == connect.CodeUnavailable {
			return false
		}
		if err != nil || reply.Msg.GetLeadAgentId() == "" {
			t.Fatalf("CreateProject refused the repository's agent (%s): %v", connect.CodeOf(err), err)
		}
		agentID = reply.Msg.GetLeadAgentId()
		return true
	})
	startID = f.nextStart(t, agentID, 0)
	return agentID, startID
}

// settings reads the repository's test settings.
func (f *testingFixture) settings(t *testing.T) *webv1.GetTestSettingsResponse {
	t.Helper()
	reply, err := f.tests.GetTestSettings(t.Context(), connect.NewRequest(&webv1.GetTestSettingsRequest{RepositoryId: f.repositoryID}))
	if err != nil {
		t.Fatalf("GetTestSettings failed (%s): %v", connect.CodeOf(err), err)
	}
	return reply.Msg
}

// proposal waits for the open proposal whose definition is the text, and returns it.
func (f *testingFixture) proposal(t *testing.T, definition string) *webv1.TestProposal {
	t.Helper()
	var found *webv1.TestProposal
	waitFor(t, testingWait, "the proposal of the test definition", func() bool {
		for _, proposal := range f.settings(t).GetProposals() {
			if proposal.GetDefinition() == definition {
				found = proposal
			}
		}
		return found != nil
	})
	return found
}

// decide approves or rejects a proposal as the owner.
func (f *testingFixture) decide(t *testing.T, proposalID string, approve bool) error {
	t.Helper()
	_, err := f.tests.DecideTestProposal(t.Context(), keyed(&webv1.DecideTestProposalRequest{ProposalId: proposalID, Approve: approve}))
	return err
}

// approveFirst waits for the agent's first call of run_tests, which the server refuses for want of
// an approved definition while it keeps the file as a proposal. It approves that proposal and lets
// the agent go on.
func (f *testingFixture) approveFirst(t *testing.T, startID, definition string) {
	t.Helper()
	record := f.record(t, startID, "propose")
	requireSprintSevenGiven(t, record)
	if !record.refused() || !strings.Contains(record.text(), "no approved test definition") {
		t.Fatalf("The first run_tests without an approved definition answered %q, want the refusal NO_TEST_DEFINITION.", record.text())
	}
	proposal := f.proposal(t, definition)
	if proposal.Error != nil {
		t.Fatalf("The fixture's test definition is a proposal with the error %q.", proposal.GetError())
	}
	if err := f.decide(t, proposal.GetId(), true); err != nil {
		t.Fatalf("The owner could not approve the test definition (%s): %v", connect.CodeOf(err), err)
	}
	if got := f.settings(t).GetDefinition(); got != definition {
		t.Fatal("The approved test definition is not the file of the proposal.")
	}
	f.release(t, startID, "approved")
}

// runID waits for a call of run_tests of the stand-in and returns the run that it made.
func (f *testingFixture) runID(t *testing.T, startID, name string) string {
	t.Helper()
	record := f.record(t, startID, name)
	requireSprintSevenGiven(t, record)
	var answer struct {
		RunID string `json:"run_id"`
	}
	if !record.succeeded() || json.Unmarshal([]byte(record.text()), &answer) != nil || answer.RunID == "" {
		t.Fatalf("run_tests answered %q, want a run.", record.text())
	}
	return answer.RunID
}

// getRun reads a run with its failed, over-budget and slowest results.
func (f *testingFixture) getRun(t *testing.T, runID string) *webv1.GetTestRunResponse {
	t.Helper()
	reply, err := f.tests.GetTestRun(t.Context(), connect.NewRequest(&webv1.GetTestRunRequest{RunId: runID}))
	if err != nil {
		t.Fatalf("GetTestRun failed (%s): %v", connect.CodeOf(err), err)
	}
	return reply.Msg
}

// waitRun waits until the run matches, and returns it.
func (f *testingFixture) waitRun(t *testing.T, runID, what string, ready func(*webv1.TestRun) bool) *webv1.GetTestRunResponse {
	t.Helper()
	var found *webv1.GetTestRunResponse
	waitFor(t, testingWait, what, func() bool {
		found = f.getRun(t, runID)
		return ready(found.GetRun())
	})
	return found
}

// ended waits until the run has ended, and returns it.
func (f *testingFixture) ended(t *testing.T, runID string) *webv1.GetTestRunResponse {
	t.Helper()
	return f.waitRun(t, runID, "the run to end", testingEnded)
}

func testingEnded(run *webv1.TestRun) bool {
	state := run.GetState()
	return state != webv1.TestRunState_TEST_RUN_STATE_UNSPECIFIED && state != webv1.TestRunState_TEST_RUN_STATE_QUEUED &&
		state != webv1.TestRunState_TEST_RUN_STATE_RUNNING
}

// requireRunState fails when the run did not end in the state.
func requireRunState(t *testing.T, got *webv1.GetTestRunResponse, want webv1.TestRunState) {
	t.Helper()
	if got.GetRun().GetState() != want {
		var legs []string
		for _, leg := range got.GetRun().GetLegs() {
			legs = append(legs, leg.GetSuiteKey()+" on "+leg.GetOs()+" "+leg.GetState().String()+" "+leg.GetSetupError())
		}
		var failed []string
		for _, result := range got.GetFailed() {
			failed = append(failed, result.GetItem()+" "+result.GetOutcome().String()+": "+result.GetOutput())
		}
		t.Fatalf("The run ended %s, want %s. Legs: %s. Failed: %s.", got.GetRun().GetState(), want,
			strings.Join(legs, "; "), strings.Join(failed, "; "))
	}
}

// leg returns the run's leg of a suite on an operating system, or nil.
func testingLeg(run *webv1.TestRun, suite, os string) *webv1.TestLeg {
	for _, leg := range run.GetLegs() {
		if leg.GetSuiteKey() == suite && leg.GetOs() == os {
			return leg
		}
	}
	return nil
}

// result returns the result of an item in a list, or nil.
func testingResult(results []*webv1.TestResult, suite, item string) *webv1.TestResult {
	for _, result := range results {
		if result.GetSuiteKey() == suite && result.GetItem() == item {
			return result
		}
	}
	return nil
}

// watchedRun returns the run as the project's runs watch shows it, the list of the Actions tab.
func (f *testingFixture) watchedRun(t *testing.T, projectID, runID string) *webv1.TestRun {
	t.Helper()
	ctx, cancel := fixtureContext(t, 10*time.Second)
	defer cancel()
	request := &webv1.WatchTestRunsRequest{RepositoryId: f.repositoryID}
	if projectID != "" {
		request.ProjectId = &projectID
	}
	watch, err := f.tests.WatchTestRuns(ctx, connect.NewRequest(request))
	if err != nil {
		t.Fatalf("WatchTestRuns failed (%s).", connect.CodeOf(err))
	}
	defer watch.Close()
	if !watch.Receive() || watch.Msg().GetAll() == nil {
		t.Fatalf("WatchTestRuns sent no list of runs first: %v.", watch.Err())
	}
	index := slices.IndexFunc(watch.Msg().GetAll().GetRuns(), func(run *webv1.TestRun) bool { return run.GetId() == runID })
	if index < 0 {
		return nil
	}
	return watch.Msg().GetAll().GetRuns()[index]
}

// report waits for the report of an item of the scripted test program, until ready holds.
func (f *testingFixture) report(t *testing.T, item string, ready func(testingReport) bool) testingReport {
	t.Helper()
	var found testingReport
	waitFor(t, testingWait, "the report of the item "+item, func() bool {
		value, ok := f.reports.Load(item)
		if !ok {
			return false
		}
		found = value.(testingReport)
		return ready(found)
	})
	return found
}

// releaseItem lets a waiting item continue on any runner.
func (f *testingFixture) releaseItem(t *testing.T, name string) {
	t.Helper()
	f.released.Store(name, true)
}

// notices returns the texts of the agent's thread that LGTM Studio sent as notices about a run.
func (f *testingFixture) notices(t *testing.T, agentID, runID string) []string {
	t.Helper()
	var texts []string
	for _, item := range f.thread(t, agentID) {
		if item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_NOTICE && strings.Contains(item.GetText(), runID) {
			texts = append(texts, item.GetText())
		}
	}
	return texts
}

// notice waits for the agent's notice of the end of a run, and returns its text.
func (f *testingFixture) notice(t *testing.T, agentID, runID string) string {
	t.Helper()
	var texts []string
	waitFor(t, testingWait, "the notice of the run's end to reach the agent", func() bool {
		texts = f.notices(t, agentID, runID)
		return len(texts) > 0
	})
	return texts[0]
}

// The relay forwards the two calls with which a runner stores the source of run_tests, beside its
// stream to the server, with the runner's connection token (rules 15 to 19). Without them the
// embedded handler answers unimplemented, and run_tests says that the source could not be sent.

func (r *relay) HasTestSource(ctx context.Context, call *connect.Request[linkv1.HasTestSourceRequest]) (*connect.Response[linkv1.HasTestSourceResponse], error) {
	forward := connect.NewRequest(call.Msg)
	forward.Header().Set(sprintSevenTokenHeader, call.Header().Get(sprintSevenTokenHeader))
	reply, err := r.upstream.HasTestSource(ctx, forward)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}

func (r *relay) PutTestSource(ctx context.Context, downstream *connect.ClientStream[linkv1.PutTestSourceRequest]) (*connect.Response[linkv1.PutTestSourceResponse], error) {
	upstream := r.upstream.PutTestSource(ctx)
	upstream.RequestHeader().Set(sprintSevenTokenHeader, downstream.RequestHeader().Get(sprintSevenTokenHeader))
	for downstream.Receive() {
		if err := upstream.Send(downstream.Msg()); err != nil {
			break
		}
	}
	if err := downstream.Err(); err != nil {
		_, _ = upstream.CloseAndReceive()
		return nil, err
	}
	reply, err := upstream.CloseAndReceive()
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(reply.Msg), nil
}
