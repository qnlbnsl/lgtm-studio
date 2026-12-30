package linktest

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/runner/runnertest"
)

// The run of an agent has a limit of one, for its test runs or for its jobs on other machines. Two machines
// for tests are free. The second test run waits all the same and names the limit, also after a restart of
// the server. It begins when the first one ends, and nothing holds a place at the end.
func TestWorkflowLimitsTestsAndJobsOnOtherMachines(t *testing.T) {
	t.Parallel()
	for resource, want := range map[string]string{
		"test":           "The run has 1 test run, which is its limit.",
		"runner_request": "The run has 1 agent or job on other machines, which is its limit.",
	} {
		t.Run(resource, func(t *testing.T) {
			t.Parallel()
			f := newTestingFixture(t)
			f.startRunner(t, "Second machine", testingRunnerOptions{})
			definition := f.commitSuites(t, f.suiteOf("unit", map[string][]testingStep{"hold": {{Wait: "release"}}}, nil))
			lead, start, project := f.lead(t, "two test runs", append(testingPropose(), testingRun("first", nil), nineWait("again"),
				nineWriteFile("change.txt", "another tree\n"), testingRun("second", nil), nineMark("called")))
			execute(t, f.db, `INSERT INTO workflow_run_limits (run_id, resource, place, amount)
SELECT run_id, $2, '', 1 FROM workflow_assignments WHERE agent_id = $1`, lead, resource)
			f.approveFirst(t, start, definition)
			first := f.runID(t, start, "first")
			f.report(t, "hold", func(testingReport) bool { return true })
			f.release(t, start, "again")
			second := f.runID(t, start, "second")
			waits := func() bool { return f.watchedRun(t, project, second).GetWaitsFor() == want }
			waitFor(t, testingWait, "the second test run to name the limit", waits)
			f.server.Restart(t)
			waitFor(t, testingWait, "the second test run to wait after the restart", waits)
			if n := scalar[int](t, f.db, "SELECT count(*) FROM test_jobs WHERE run_id = $1 AND sent_at IS NOT NULL", second); n != 0 {
				t.Fatalf("%d jobs of the second test run began.", n)
			}
			f.releaseItem(t, "release")
			for _, id := range []string{first, second} {
				requireRunState(t, f.ended(t, id), webv1.TestRunState_TEST_RUN_STATE_PASSED)
			}
			if text := f.watchedRun(t, project, second).GetWaitsFor(); text != "" {
				t.Errorf("The ended test run still waits: %s", text)
			}
			// The next pass gives back what the last work held.
			waitFor(t, testingWait, "the places of the ended work", func() bool {
				return scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations v WHERE resource <> 'agent' AND released_at IS NULL") == 0
			})
			if n := scalar[int](t, f.db, "SELECT count(DISTINCT holder) FROM workflow_reservations WHERE resource = $1", resource); n < 2 {
				t.Errorf("%d works were counted.", n)
			}
		})
	}
}

// otherMachine is a second real runner of a test.
type otherMachine struct {
	id   string
	opts runnertest.Options
	run  *runningRunner
}

// secondMachine adds a second real runner with a checkout of the fixture's repository.
func (f *workflowsFixture) secondMachine(t *testing.T) *otherMachine {
	t.Helper()
	opts := newClient(t, new(diagnostics))
	installVersionProbe(t, &opts)
	home := opts.Getenv("HOME")
	root := filepath.Join(home, "repositories")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	id := join(t, f.page, opts, f.relay.address)
	writeItemSevenSettings(t, opts.StateDir, root, 4)
	attachSprintFiveRunner(&opts, sprintSixTools(t, f.scripts, f.gate.callback))
	approve(t, f.page, id, "Second machine")
	other := &otherMachine{id, opts, startRunner(t, opts)}
	waitForClient(t, f.page, id, webv1.RunnerState_RUNNER_STATE_ONLINE)
	clone := filepath.Join(home, "clone")
	if out, err := exec.Command("cp", "-a", f.checkout, clone).CombinedOutput(); err != nil {
		t.Fatalf("The second checkout was not made: %v, %s", err, out)
	}
	if _, err := f.projects.AddRepository(t.Context(), partThreeBKeyed(&webv1.AddRepositoryRequest{RunnerId: id, Path: clone, RepositoryId: &f.repositoryID})); err != nil {
		t.Fatal(err)
	}
	return other
}

// newAgentsOn chooses the machine for the new agents of a project.
func (f *workflowsFixture) newAgentsOn(t *testing.T, projectID, machineID string) {
	t.Helper()
	if _, err := f.projects.SetProjectSettings(t.Context(), partThreeBKeyed(&webv1.SetProjectSettingsRequest{ProjectId: projectID,
		Settings: &webv1.ProjectSettings{NewAgentsRunnerId: &machineID}})); err != nil {
		t.Fatal(err)
	}
}

// The owner chose a second machine for new agents, and the run allows one agent or job on other machines.
// The second helper there waits with that reason, over a restart of the server, and begins when the first
// one ended.
func TestWorkflowLimitsAgentsOnOtherMachines(t *testing.T) {
	t.Parallel()
	f := newWorkflowsFixture(t)
	second := f.secondMachine(t).id
	f.saveProfile(t, 0, starterProfile("starter", "Start your helpers."))
	f.saveWorkflow(t, 0, &webv1.Workflow{Id: "away", Name: "Away", AgentLimit: 4, RunnerRequestLimit: 1, Steps: oneStep("main"), Agents: []*webv1.WorkflowAgent{
		ownPlace("main", "starter", func(a *webv1.WorkflowAgent) { a.Starts = []string{"helper"} }), ownPlace("helper", "starter", nil),
	}})
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		config.Turns = [][]sprintSevenAction{{sevenWait("end")}}
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{sevenWait("go"), helperStart("one", "Task one"), helperStart("two", "Task two"), sevenWait("end")}}
		}
		return config
	}
	project := f.create(t, "away", "Work on two machines", true)
	f.newAgentsOn(t, project.GetProjectId(), second)
	lead, _ := f.startAgentOf(t, project.GetLeadAgentId())
	f.release(t, lead, "go")
	first := partThreeAText(f.succeeded(t, lead, "one"), "worker_id")
	const reason = "The run has 1 agent or job on other machines, which is its limit."
	if waiting := f.succeeded(t, lead, "two"); partThreeAText(waiting, "worker_id") != "" || partThreeAText(waiting, "waits_because") != reason {
		t.Fatalf("The second start on the other machine was answered with %v.", waiting)
	}
	f.waitAgent(t, first, webv1.AgentState_AGENT_STATE_WORKING)
	f.server.Restart(t)
	run := f.waitRun(t, project.GetProjectId(), "the waiting start to name the limit after the restart", func(run *webv1.WorkflowRun) bool {
		return len(run.GetQueue()) == 1 && run.GetQueue()[0].GetReason() == reason
	})
	if limits := run.GetLimits(); run.GetAgentsNow() != 2 || len(limits) != 1 || limits[0].GetNow() != 1 {
		t.Fatalf("The run shows %d agents and the limits %v.", run.GetAgentsNow(), limits)
	}
	f.stopAgent(t, first)
	f.waitRun(t, project.GetProjectId(), "the second start", func(run *webv1.WorkflowRun) bool { return len(run.GetQueue()) == 0 && run.GetAgentsNow() == 2 })
	helpers := f.helpers(t, project.GetProjectId())
	if len(helpers) != 2 {
		t.Fatalf("The lead has the helpers %q.", helpers)
	}
	for _, id := range helpers {
		if machine := scalar[string](t, f.db, "SELECT machine_id FROM agents WHERE id = $1", id); machine != second {
			t.Errorf("A helper works on the machine %s.", machine)
		}
	}
	f.stopAgent(t, helpers[1])
	waitFor(t, sprintSixWait, "the place on the other machine", func() bool {
		return scalar[int](t, f.db, "SELECT count(*) FROM workflow_reservations WHERE resource = 'runner_request' AND released_at IS NULL") == 0
	})
}
