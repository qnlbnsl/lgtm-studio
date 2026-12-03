package linktest

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The checks T1 to T6, T15 and T17 of "How part 11 is proven done" in
// docs/specs/2026-12-02-testing-client-design.md. Each check starts the real server, the machine of
// the agents and a machine for tests, so each takes longer than 20 seconds; none waits for a limit
// of the product. The fixture is in testing_client_fixture_test.go.

// T1. The owner approves a machine with only "Tests". Its row shows the processor type, processors,
// memory, slots, and the tools of the fixture's search path. It runs no harness program at start.
// A repository on it is refused, and turning "Agents" off for the agents' machine, which holds a
// repository, is refused.
func TestTestingClientMachineForTests(t *testing.T) {
	f := newTestingFixture(t)
	r := f.runner
	row := f.row(t, r.id, "the row of the machine for tests with its tools", func(c *webv1.Client) bool {
		return c.GetRunsTests() && c.Arch != nil && len(c.GetTestTools()) > 0
	})
	if row.GetRunsAgents() {
		t.Error("The machine approved for tests only runs agents.")
	}
	if row.GetArch() != runtime.GOARCH || row.GetCores() == 0 || row.GetMemoryGigabytes() == 0 {
		t.Errorf("The row shows the processor type %q, %d processors and %d GB, want %s and both counts.",
			row.GetArch(), row.GetCores(), row.GetMemoryGigabytes(), runtime.GOARCH)
	}
	tools := make(map[string]string)
	for _, tool := range row.GetTestTools() {
		tools[tool.GetHarness()] = tool.GetVersion()
	}
	if tools["uv"] != testingUV || tools["pnpm"] != testingPNPM {
		t.Errorf("The row shows the tools %v, want uv %s and pnpm %s of the fixture's search path.", tools, testingUV, testingPNPM)
	}
	// The row lists each known harness, and a version only for an installed one.
	for _, harness := range row.GetHarnesses() {
		if harness.Version != nil {
			t.Errorf("The machine for tests shows the harness %s %s, want none installed.", harness.GetHarness(), harness.GetVersion())
		}
	}
	if _, err := os.Stat(r.harnessMarker); err == nil {
		ran, _ := os.ReadFile(r.harnessMarker)
		t.Errorf("The machine for tests ran the harness programs %q of its search path at start.", strings.Fields(string(ran)))
	}

	// The owner sets the slots, and the row shows them.
	if _, err := f.page.SetClientRoles(t.Context(), keyed(&webv1.SetClientRolesRequest{Id: r.id, RunsTests: true, TestSlots: 1})); err != nil {
		t.Fatalf("SetClientRoles of the slots failed (%s): %v", connect.CodeOf(err), err)
	}
	f.row(t, r.id, "the row to show one test slot", func(c *webv1.Client) bool { return c.GetTestSlots() == 1 && !c.GetRunsAgents() })

	// No repository on a machine without "Agents".
	checkout, _, _ := gitCheckout(t)
	if added := addFolder(t.Context(), f.projects, r.id, newPairedID(), checkout); connect.CodeOf(added.err) != connect.CodeFailedPrecondition {
		t.Errorf("AddRepository on the machine for tests answered %v, want failed_precondition.", added.err)
	}
	// "Agents" stays on for a machine that holds a repository.
	_, err := f.page.SetClientRoles(t.Context(), keyed(&webv1.SetClientRolesRequest{Id: f.id, RunsAgents: false, RunsTests: true}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("Turning Agents off for the machine with a repository answered %v, want failed_precondition.", err)
	}
	if agents := f.row(t, f.id, "the agents' machine row", func(*webv1.Client) bool { return true }); !agents.GetRunsAgents() {
		t.Error("The agents' machine lost the role Agents after a refused change.")
	}
}

// T2. The stand-in builder writes a file without a commit and calls run_tests. The project's runs
// show the run with the commit, "With changes" and the machine for tests. The idle builder with its
// open run is what the website shows as "Waiting for tests". The builder's machine starts no test
// process. The builder receives one message with the outcome and the slowest tests. The builder's
// index and HEAD are unchanged. A second run of the same tree sends no new source.
func TestTestingClientBuilderCheck(t *testing.T) {
	const goal = "testing client builder check"
	f := newTestingFixture(t)
	definition := f.commitSuites(t, f.suiteOf("unit", map[string][]testingStep{
		"hold":  {{Wait: "release"}, {Sleep: "300ms"}},
		"quick": {{Print: "quick passes"}},
	}, nil))
	first := append(testingPropose(),
		nineWriteFile("change.txt", "a change without a commit\n"),
		testingRun("check", map[string]any{"scope": "changed"}),
		nineMark("called"))
	// The notice of the first run's end begins the second turn, which runs the same tree again.
	second := []sprintNineAction{testingRun("second", map[string]any{"scope": "changed"}), nineMark("second-called")}
	lead, startID, projectID := f.lead(t, goal, first, second)

	folder := f.where(t, startID, "where").Folder
	head := sprintSevenGit(t, folder, "rev-parse", "HEAD")
	indexPath := sprintSevenGit(t, folder, "rev-parse", "--git-path", "index")
	if !filepath.IsAbs(indexPath) {
		indexPath = filepath.Join(folder, indexPath)
	}
	index, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal("Could not read the builder's index.")
	}
	f.approveFirst(t, startID, definition)
	runID := f.runID(t, startID, "check")
	f.waitMarker(t, startID, "called")

	// While the run is open and the builder idle, the website shows "Waiting for tests": the agent is
	// idle, and the project's runs hold its open run.
	f.report(t, "hold", func(testingReport) bool { return true })
	f.log.wait(t, testingWait, "the builder to be idle while its run is open", lead, func(agent *webv1.Agent) bool {
		return agent.GetState() == webv1.AgentState_AGENT_STATE_IDLE
	})
	open := f.watchedRun(t, projectID, runID)
	if open == nil || testingEnded(open) || open.GetAgentId() != lead {
		t.Fatalf("The project's runs show %v while the builder waits, want its open run.", open)
	}
	f.releaseItem(t, "release")
	ended := f.ended(t, runID)
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_PASSED)

	run := f.watchedRun(t, projectID, runID)
	if run == nil {
		t.Fatal("The project's runs do not show the builder's run.")
	}
	if run.GetCommit() != head || !run.GetWithChanges() || run.GetAgentId() != lead {
		t.Errorf("The project's run names the commit %q, with changes %v, agent %q; want %s, true and the builder.",
			run.GetCommit(), run.GetWithChanges(), run.GetAgentId(), head)
	}
	leg := testingLeg(run, "unit", "linux")
	if leg == nil || len(leg.GetParts()) == 0 || leg.GetParts()[0].GetClientId() != f.runner.id {
		t.Errorf("The run's leg %v does not name the machine for tests.", leg)
	}

	// The items ran on the machine for tests, with the part's own home, and none on the builder's.
	for _, item := range []string{"hold", "quick"} {
		report := f.report(t, item, func(r testingReport) bool { return !r.Ended.IsZero() })
		home, _ := report.variable("HOME")
		if !strings.HasPrefix(home, f.runner.opts.StateDir+string(filepath.Separator)) {
			t.Errorf("The item %s ran with the home %q, want a folder of the machine for tests.", item, home)
		}
		if strings.HasPrefix(home, f.opts.StateDir) || strings.HasPrefix(report.Folder, f.opts.StateDir) {
			t.Errorf("The item %s ran on the builder's machine.", item)
		}
	}

	// The builder's checkout is as the agent left it.
	if got := sprintSevenGit(t, folder, "rev-parse", "HEAD"); got != head {
		t.Error("The snapshot moved the builder's HEAD.")
	}
	if now, err := os.ReadFile(indexPath); err != nil || string(now) != string(index) {
		t.Error("The snapshot changed the builder's index.")
	}
	if status := sprintSevenGit(t, folder, "status", "--porcelain"); status != "?? change.txt" {
		t.Errorf("The builder's checkout shows %q, want only its new file.", status)
	}

	// One message with the outcome and the slowest tests.
	text := f.notice(t, lead, runID)
	if !strings.Contains(text, "ended: passed") {
		t.Errorf("The builder's message reads %q, want the outcome passed.", text)
	}
	if !strings.Contains(text, "hold") {
		t.Errorf("The builder's message does not name the slowest test, hold (rule 49): %q.", text)
	}

	// A second run of the same tree sends no new source.
	sources := func() string {
		return scalar[string](t, f.db, `SELECT coalesce(string_agg(tree_id || ':' || upload_id, ',' ORDER BY tree_id), '') FROM test_sources`) +
			"/" + strconv.Itoa(itemSevenCount(t, f.db, `SELECT count(DISTINCT upload_id) FROM test_source_chunks`))
	}
	before := sources()
	secondID := f.runID(t, startID, "second")
	again := f.ended(t, secondID)
	requireRunState(t, again, webv1.TestRunState_TEST_RUN_STATE_PASSED)
	if again.GetRun().GetTreeId() != ended.GetRun().GetTreeId() {
		t.Fatal("The second run tested another tree.")
	}
	if after := sources(); after != before {
		t.Errorf("The second run of the same tree changed the stored sources from %s to %s.", before, after)
	}
	if count := len(f.notices(t, lead, runID)); count != 1 {
		t.Errorf("The builder received %d messages about its first run, want one.", count)
	}
}

// T3. A suite with services.postgres reads its variable, connects, and finds fsync off and its data
// folder on a memory file system. After the part, no container or folder of it remains.
func TestTestingClientDatabase(t *testing.T) {
	const goal = "testing client database"
	f := newTestingFixture(t)
	definition := f.commitSuites(t, f.suiteOf("database", map[string][]testingStep{
		"connect": {{Postgres: "DATABASE_URL"}},
	}, map[string]any{"services": map[string]any{"postgres": map[string]string{"variable": "DATABASE_URL"}}}))
	_, startID, _ := f.lead(t, goal, append(testingPropose(), testingRun("check", nil)))
	f.approveFirst(t, startID, definition)
	ended := f.ended(t, f.runID(t, startID, "check"))
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_PASSED)

	report := f.report(t, "connect", func(r testingReport) bool { return r.Database != nil })
	if address, set := report.variable("DATABASE_URL"); !set || address == "" {
		t.Error("The item did not receive the suite's database variable.")
	}
	if report.Database.FSync != "off" {
		t.Errorf("The part's database runs with fsync %q, want off.", report.Database.FSync)
	}
	if report.Database.DataMount != "tmpfs" {
		t.Errorf("The data folder %s of the part's database is on %q, want a memory file system.",
			report.Database.DataDirectory, report.Database.DataMount)
	}
	if regexp.MustCompile(`^[0-9a-f]{12}$`).MatchString(report.Database.Host) {
		waitFor(t, 20*time.Second, "the part's database container to be removed", func() bool {
			output, err := exec.CommandContext(t.Context(), "docker", "ps", "--all", "--quiet", "--filter", "id="+report.Database.Host).Output()
			return err == nil && strings.TrimSpace(string(output)) == ""
		})
	} else {
		waitFor(t, 20*time.Second, "the part's database folder to be removed", func() bool {
			_, err := os.Stat(report.Database.DataDirectory)
			return os.IsNotExist(err)
		})
	}
}

// T4. A budget of a test of 1 second, with an exception of 5 seconds for one item. An item of 2
// seconds makes its suite "Over budget" and is named; the excepted item of 3 seconds is not. An
// item that runs past the stop limit ends "Stopped at the limit". The run lists the slowest tests
// with their times. No tool of an agent sets a budget, and a file with a key budget becomes a
// proposal with its error.
func TestTestingClientBudgets(t *testing.T) {
	const goal = "testing client budgets"
	f := newTestingFixture(t)
	unit := f.suiteOf("unit", map[string][]testingStep{
		"quick":    {{Print: "quick passes"}},
		"slow":     {{Sleep: "2s"}},
		"excepted": {{Sleep: "3s"}},
	}, nil)
	limit := f.suiteOf("limit", map[string][]testingStep{"stuck": {{Sleep: "60s"}}}, nil)
	definition := f.commitSuites(t, unit, limit)
	budgeted := f.definition(t, f.suiteOf("unit", unit.items, map[string]any{"budget": 5}), limit)

	first := append([]sprintNineAction{nineCall(sprintSevenCall{Tool: "tools/list", Result: "tools"})}, testingPropose()...)
	first = append(first, testingRun("check", nil))
	second := []sprintNineAction{
		nineWriteFile(".lgtm/tests.json", budgeted),
		testingRun("budgeted", map[string]any{"suites": []string{"unit"}}),
	}
	_, startID, _ := f.lead(t, goal, first, second)

	var listed struct {
		Tools []string `json:"tools"`
	}
	f.waitMarker(t, startID, "tools")
	if data, err := os.ReadFile(f.marker(startID, "tools")); err != nil || json.Unmarshal(data, &listed) != nil || len(listed.Tools) == 0 {
		t.Fatal("Could not read the agent's list of tools.")
	}
	for _, tool := range listed.Tools {
		if strings.Contains(tool, "budget") {
			t.Errorf("The agent's tools hold %s, which may change a budget.", tool)
		}
	}

	for _, budget := range []*webv1.TestBudget{
		{SuiteKey: "unit", TestBudgetSeconds: 1, Exceptions: []*webv1.TestBudgetItem{{Item: "excepted", BudgetSeconds: 5}}},
		{SuiteKey: "limit", TestBudgetSeconds: 1},
	} {
		if _, err := f.tests.SetTestBudgets(t.Context(), keyed(&webv1.SetTestBudgetsRequest{RepositoryId: f.repositoryID, Budget: budget})); err != nil {
			t.Fatalf("SetTestBudgets failed (%s): %v", connect.CodeOf(err), err)
		}
	}
	f.approveFirst(t, startID, definition)
	ended := f.ended(t, f.runID(t, startID, "check"))
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_FAILED)
	if leg := testingLeg(ended.GetRun(), "unit", "linux"); leg.GetState() != webv1.TestLegState_TEST_LEG_STATE_OVER_BUDGET {
		t.Errorf("The suite with a test over its budget ended %s, want over budget.", leg.GetState())
	}
	if testingResult(ended.GetOverBudget(), "unit", "slow") == nil {
		t.Error("The item of 2 seconds is not named over its budget of 1 second.")
	}
	if testingResult(ended.GetOverBudget(), "unit", "excepted") != nil {
		t.Error("The excepted item of 3 seconds is named over budget, although its exception is 5 seconds.")
	}
	stuck := testingResult(ended.GetFailed(), "limit", "stuck")
	if stuck == nil || stuck.GetOutcome() != webv1.TestResultOutcome_TEST_RESULT_OUTCOME_STOPPED_AT_LIMIT {
		t.Errorf("The item past its stop limit ended %v, want stopped at the limit.", stuck)
	} else if stuck.GetDurationMilliseconds() > 20_000 {
		t.Errorf("The item past its stop limit ran %d ms, want a stop at three times its budget.", stuck.GetDurationMilliseconds())
	}
	slowest := ended.GetSlowest()
	if !slices.IsSortedFunc(slowest, func(a, b *webv1.TestResult) int {
		return int(b.GetDurationMilliseconds()) - int(a.GetDurationMilliseconds())
	}) {
		t.Error("The slowest tests are not listed slowest first.")
	}
	if result := testingResult(slowest, "unit", "excepted"); result == nil || result.GetDurationMilliseconds() < 3000 {
		t.Errorf("The slowest tests list the excepted item as %v, want its 3 seconds.", result)
	}
	if result := testingResult(slowest, "unit", "slow"); result == nil || result.GetDurationMilliseconds() < 2000 {
		t.Errorf("The slowest tests list the slow item as %v, want its 2 seconds.", result)
	}

	// The notice of the run begins the second turn, in which the agent writes a key budget.
	budgetedRun := f.ended(t, f.runID(t, startID, "budgeted"))
	if !budgetedRun.GetRun().GetDefinitionDiffers() {
		t.Error("The run of a file with a key budget did not say that its definition differs.")
	}
	proposal := f.proposal(t, budgeted)
	if proposal.Error == nil || !strings.Contains(strings.ToLower(proposal.GetError()), "budget") {
		t.Errorf("The proposal with a key budget has the error %q, want one that names the budget.", proposal.GetError())
	}
	if err := f.decide(t, proposal.GetId(), true); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("Approving the proposal with an error answered %v, want failed_precondition.", err)
	}
	if f.settings(t).GetDefinition() != definition {
		t.Error("The file with a key budget replaced the approved definition.")
	}
}

// T5. A leg on macOS and a leg that needs the tool cargo end "No machine fits", with macOS and
// cargo. The suite on Linux runs and passes. The run ends "No machine fits".
func TestTestingClientNoMachineFits(t *testing.T) {
	const goal = "testing client no machine fits"
	f := newTestingFixture(t)
	items := map[string][]testingStep{"pass": {{Print: "passes"}}}
	definition := f.commitSuites(t,
		f.suiteOf("linux", items, nil),
		f.suiteOf("mac", items, map[string]any{"os": []string{"macos"}}),
		f.suiteOf("rust", items, map[string]any{"needs": map[string]any{"tools": []string{"cargo"}}}))
	lead, startID, _ := f.lead(t, goal, append(testingPropose(), testingRun("check", nil)))
	f.approveFirst(t, startID, definition)
	runID := f.runID(t, startID, "check")
	ended := f.ended(t, runID)
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_NO_MACHINE_FITS)
	run := ended.GetRun()
	if leg := testingLeg(run, "linux", "linux"); leg.GetState() != webv1.TestLegState_TEST_LEG_STATE_PASSED {
		t.Errorf("The suite on Linux ended %s, want passed.", leg.GetState())
	}
	for _, want := range []struct {
		suite, os string
		kind      webv1.TestNeedKind
		value     string
	}{
		{"mac", "macos", webv1.TestNeedKind_TEST_NEED_KIND_OS, "macos"},
		{"rust", "linux", webv1.TestNeedKind_TEST_NEED_KIND_TOOL, "cargo"},
	} {
		leg := testingLeg(run, want.suite, want.os)
		if leg.GetState() != webv1.TestLegState_TEST_LEG_STATE_NO_MACHINE_FITS {
			t.Errorf("The suite %s on %s ended %s, want no machine fits.", want.suite, want.os, leg.GetState())
			continue
		}
		if !slices.ContainsFunc(leg.GetUnmet(), func(need *webv1.TestNeed) bool {
			return need.GetKind() == want.kind && strings.Contains(strings.ToLower(need.GetValue()), want.value)
		}) {
			t.Errorf("The suite %s names the unmet needs %v, want %s %s.", want.suite, leg.GetUnmet(), want.kind, want.value)
		}
	}
	if text := f.notice(t, lead, runID); !strings.Contains(text, "no machine fits") || !strings.Contains(text, "cargo") {
		t.Errorf("The builder's message reads %q, want no machine fits with cargo.", text)
	}
}

// T6. The builder replaces the run command with true, as "true {item}", because a run without
// {item} is not valid (rule 25, the object of the kind). The run uses the approved definition, fails
// on the failing item, and the owner sees the new file as a proposal. After "Approve", the next run
// uses the new file. After "Reject", the proposal is gone.
func TestTestingClientDefinitionWaitsForOwner(t *testing.T) {
	const goal = "testing client definition waits"
	f := newTestingFixture(t)
	items := map[string][]testingStep{"good": {{Print: "passes"}}, "bad": {{Fail: "the bad item fails"}}}
	script := testingScripts + "/unit.json"
	withRun := func(run string, more map[string]any) testingSuite {
		extra := map[string]any{"command": map[string]string{"list": "test-suite list " + script, "run": run}}
		for key, value := range more {
			extra[key] = value
		}
		return f.suiteOf("unit", items, extra)
	}
	definition := f.commitSuites(t, f.suiteOf("unit", items, nil))
	replaced := f.definition(t, withRun("true {item}", nil))
	third := f.definition(t, withRun(": {item}", nil))

	lead, startID, _ := f.lead(t, goal,
		append(testingPropose(), nineWriteFile(".lgtm/tests.json", replaced), testingRun("check", nil)),
		[]sprintNineAction{nineWait("decided"), testingRun("second", nil)},
		[]sprintNineAction{nineWriteFile(".lgtm/tests.json", third), testingRun("third", nil)})
	f.approveFirst(t, startID, definition)
	firstID := f.runID(t, startID, "check")
	first := f.ended(t, firstID)
	requireRunState(t, first, webv1.TestRunState_TEST_RUN_STATE_FAILED)
	if testingResult(first.GetFailed(), "unit", "bad") == nil || !first.GetRun().GetDefinitionDiffers() {
		t.Error("The run with a changed file did not use the approved definition and say that the file differs.")
	}
	proposal := f.proposal(t, replaced)
	if proposal.Error != nil || proposal.GetRunId() != firstID {
		t.Errorf("The changed file is the proposal %v, want one without an error from the first run.", proposal)
	}
	if err := f.decide(t, proposal.GetId(), true); err != nil {
		t.Fatalf("The owner could not approve the changed file (%s): %v", connect.CodeOf(err), err)
	}
	f.notice(t, lead, firstID)
	f.release(t, startID, "decided")
	second := f.ended(t, f.runID(t, startID, "second"))
	requireRunState(t, second, webv1.TestRunState_TEST_RUN_STATE_PASSED)
	if second.GetRun().GetDefinitionSha256() != proposal.GetSha256() || second.GetRun().GetDefinitionDiffers() {
		t.Error("The run after the approval did not use the approved file.")
	}

	thirdID := f.runID(t, startID, "third")
	requireRunState(t, f.ended(t, thirdID), webv1.TestRunState_TEST_RUN_STATE_PASSED)
	rejected := f.proposal(t, third)
	if err := f.decide(t, rejected.GetId(), false); err != nil {
		t.Fatalf("The owner could not reject the proposal (%s): %v", connect.CodeOf(err), err)
	}
	settings := f.settings(t)
	if slices.ContainsFunc(settings.GetProposals(), func(p *webv1.TestProposal) bool { return p.GetId() == rejected.GetId() }) {
		t.Error("The rejected proposal is still listed.")
	}
	if settings.GetDefinition() != replaced {
		t.Error("The rejection changed the approved definition.")
	}
}

// T15. One runner holds a long part. The owner starts a full run, and then an agent calls run_tests.
// When the long part ends, the runner's next job belongs to the agent's check. The long part was
// not stopped.
func TestTestingClientChecksBeforeFullRuns(t *testing.T) {
	const goal = "testing client checks first"
	f := newTestingFixture(t)
	definition := f.commitSuites(t, f.suiteOf("unit", map[string][]testingStep{
		"long":  {{Wait: "release-long"}},
		"quick": {{Print: "passes"}},
	}, nil))
	agentID, startID := f.repositoryAgent(t, goal, append(testingPropose(),
		testingRun("first", nil), nineWait("go-check"), testingRun("check", nil)))
	f.approveFirst(t, startID, definition)
	long := f.runID(t, startID, "first")
	f.report(t, "long", func(testingReport) bool { return true })

	// The owner's full run waits behind the long part with its list job.
	reply, err := f.tests.StartTestRun(t.Context(), keyed(&webv1.StartTestRunRequest{RepositoryId: f.repositoryID}))
	if err != nil {
		t.Fatalf("StartTestRun failed (%s): %v", connect.CodeOf(err), err)
	}
	full := reply.Msg.GetRun().GetId()
	queued := func(runID string) func() bool {
		return func() bool {
			return itemSevenCount(t, f.db, `SELECT count(*) FROM test_jobs WHERE run_id = $1 AND kind = 'list' AND sent_at IS NULL`, runID) == 1
		}
	}
	waitFor(t, testingWait, "the full run's list job in the runner's queue", queued(full))
	f.release(t, startID, "go-check")
	check := f.runID(t, startID, "check")
	waitFor(t, testingWait, "the check's list job in the runner's queue", queued(check))
	if f.getRun(t, long).GetRun().GetState() != webv1.TestRunState_TEST_RUN_STATE_RUNNING {
		t.Fatal("The long run did not hold the runner while the other runs queued.")
	}

	f.releaseItem(t, "release-long")
	for _, runID := range []string{long, check, full} {
		requireRunState(t, f.ended(t, runID), webv1.TestRunState_TEST_RUN_STATE_PASSED)
	}
	checkSent := scalar[time.Time](t, f.db, `SELECT sent_at FROM test_jobs WHERE run_id = $1 AND kind = 'list'`, check)
	fullSent := scalar[time.Time](t, f.db, `SELECT sent_at FROM test_jobs WHERE run_id = $1 AND kind = 'list'`, full)
	if !checkSent.Before(fullSent) {
		t.Errorf("The runner took the full run's list at %s before the agent's check at %s.", fullSent, checkSent)
	}
	if stopped := itemSevenCount(t, f.db, `SELECT count(*) FROM test_jobs WHERE run_id = $1 AND state = 'stopped'`, long); stopped != 0 {
		t.Error("A job of the long run was stopped for the check.")
	}
	if agent := f.log.latest(agentID); agent == nil {
		t.Error("The repository's agent left the watch of agents.")
	}
}

// T17. A runner with a systemd user session runs a part whose item allocates past the slice's
// MemoryMax, set small by a client option. The item fails with "Ended at the memory cap", and the
// other item passes. A runner without a session reports no cap.
func TestTestingClientMemoryCap(t *testing.T) {
	const goal = "testing client memory cap"
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtime.GOOS != "linux" || runtimeDir == "" || exec.Command("systemctl", "--user", "show-environment").Run() != nil {
		t.Skip("The cap of memory needs a systemd user session on Linux.")
	}
	f := newTestingFixture(t)
	// The fixture's runner has no session. The capped runner alone has uv 0.0.17, which the suite
	// needs, so the part goes to it.
	capped := f.startRunner(t, "Capped machine", testingRunnerOptions{uv: "0.0.17", env: map[string]string{
		"XDG_RUNTIME_DIR":                   runtimeDir,
		"LGTM_CLIENT_TEST_MEMORY_CAP_BYTES": strconv.Itoa(64 << 20),
	}})
	plain := f.row(t, f.runner.id, "the row of the runner without a session", func(c *webv1.Client) bool { return len(c.GetTestTools()) > 0 })
	if plain.GetTestMemoryCap() {
		t.Error("The runner without a systemd user session reports a cap of memory.")
	}
	f.row(t, capped.id, "the capped runner's row to report its cap", func(c *webv1.Client) bool { return c.GetTestMemoryCap() })

	definition := f.commitSuites(t, f.suiteOf("memory", map[string][]testingStep{
		"hog":  {{AllocateMiB: 400}},
		"fine": {{Print: "passes"}},
	}, map[string]any{"needs": map[string]any{"tools": []string{"uv>=0.0.17"}}}))
	_, startID, _ := f.lead(t, goal, append(testingPropose(), testingRun("check", nil)))
	f.approveFirst(t, startID, definition)
	ended := f.ended(t, f.runID(t, startID, "check"))
	requireRunState(t, ended, webv1.TestRunState_TEST_RUN_STATE_FAILED)
	leg := testingLeg(ended.GetRun(), "memory", "linux")
	for _, part := range leg.GetParts() {
		if part.GetClientId() != capped.id {
			t.Errorf("A part of the suite ran on %s, want the capped runner.", part.GetClientId())
		}
	}
	hog := testingResult(ended.GetFailed(), "memory", "hog")
	if hog == nil || hog.GetOutcome() != webv1.TestResultOutcome_TEST_RESULT_OUTCOME_MEMORY_CAP ||
		!strings.Contains(hog.GetOutput(), "Ended at the memory cap") {
		t.Errorf("The item past the cap ended %v, want ended at the memory cap.", hog)
	}
	if testingResult(ended.GetFailed(), "memory", "fine") != nil {
		t.Error("The other item of the capped part failed.")
	}
}
