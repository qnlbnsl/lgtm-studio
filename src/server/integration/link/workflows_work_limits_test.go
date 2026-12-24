package linktest

import (
	"testing"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The run of an agent has a limit of one, for its test runs or for its jobs on other machines. Two machines
// for tests are free. The second test run waits all the same and names the limit, also after a restart of
// the server. It begins when the first one ends, and nothing holds a place at the end.
func TestWorkflowLimitsTestsAndJobsOnOtherMachines(t *testing.T) {
	t.Parallel()
	for resource, want := range map[string]string{
		"test":           "The run has 1 test run, which is its limit.",
		"runner_request": "The run has 1 job on other machines, which is its limit.",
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
