package testruns

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestPoolMovesOnlyUnfinishedItems(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_pool_moves")
	lister := f.addMachine(t, "alpha", "linux", "amd64", true)
	backup := f.addMachine(t, "beta", "linux", "amd64", true)
	runID := startPoolLeg(t, f, poolSource(t, f), lister, []string{"pkg TestA", "pkg TestB"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	original := f.commands.take(lister)[0].GetRunTestPart()
	report := func(item string, outcome linkv1.TestItemOutcome) {
		f.report(t, lister, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
			JobId: original.GetJobId(), Results: []*linkv1.TestItemResult{{Item: item, Outcome: outcome, DurationMilliseconds: 10}},
		}}})
	}
	report("pkg TestA", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED)
	f.commands.offline[lister] = true
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE machines SET last_seen_at = clock_timestamp() - interval '2 minutes' WHERE id = $1`, lister)
		return err
	})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := f.commands.take(backup)
	if len(next) != 1 || next[0].GetRunTestPart() == nil {
		t.Fatalf("The backup runner received %v.", next)
	}
	part := next[0].GetRunTestPart()
	if part.GetJobId() == original.GetJobId() || !slices.Equal(part.GetItems(), []string{"pkg TestB"}) {
		t.Fatalf("The replacement received %v.", part)
	}
	report("pkg TestB", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED)
	finishPoolPart(t, f, backup, part, 10)
	run := f.run(t, runID)
	if run.GetState() != webv1.TestRunState_TEST_RUN_STATE_PASSED || run.GetItemsDone() != 2 ||
		run.GetLegs()[0].GetParts()[0].GetState() != webv1.TestPartState_TEST_PART_STATE_MOVED {
		t.Fatalf("The moved run was %v.", run)
	}
}

func checkAssignment(t *testing.T, f *fixture, machine string, command *linkv1.Command, want bool) {
	t.Helper()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		allowed, err := CheckCommandJob(ctx, tx, machine, command)
		if err == nil && allowed != want {
			t.Errorf("Transport allowed %v for %s, want %v.", command, machine, want)
		}
		return err
	})
}

func interruptJob(t *testing.T, f *fixture, machine, job string) {
	t.Helper()
	f.report(t, machine, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: job, Fault: linkv1.TestJobFault_TEST_JOB_FAULT_INTERRUPTED,
	}}})
}

func TestInterruptedListingRejectsEarlierPagesOnTheSameRunner(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "interrupted_listing")
	machine := f.addMachine(t, "alpha", "linux", "amd64", true)
	run, err := f.runTests(t, poolSource(t, f))
	if err != nil {
		t.Fatal(err)
	}
	takeList := func() *linkv1.Command {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		got := f.commands.take(machine)
		if len(got) != 1 || got[0].GetListTests() == nil {
			t.Fatalf("The lister received %v.", got)
		}
		checkAssignment(t, f, machine, got[0], true)
		return got[0]
	}
	list := func(command *linkv1.Command, page, pages uint32, item string) {
		t.Helper()
		f.report(t, machine, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
			JobId: command.GetListTests().GetJobId(), Page: page, Pages: pages, ItemCount: pages, Items: []string{item},
		}}})
	}
	old := takeList()
	list(old, 0, 2, "pkg OldA")
	interruptJob(t, f, machine, old.GetListTests().GetJobId())
	retry := takeList()
	checkAssignment(t, f, machine, old, false)
	list(old, 1, 2, "pkg OldB")
	interruptJob(t, f, machine, old.GetListTests().GetJobId())
	list(retry, 0, 1, "pkg New")
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := f.commands.take(machine)
	if len(got) != 1 || !slices.Equal(got[0].GetRunTestPart().GetItems(), []string{"pkg New"}) {
		t.Fatalf("The retry should include only the new list. Got %v.", got)
	}
	finishPoolPart(t, f, machine, got[0].GetRunTestPart(), 11)
	if state := f.run(t, run.GetRunId()).GetState(); state != webv1.TestRunState_TEST_RUN_STATE_PASSED {
		t.Fatalf("The replacement list produced %v.", state)
	}
}

func TestPartReassignmentFencesAllEarlierReports(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"interrupted", "failed delivery", "role withdrawn", "offline without backup", "removed"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "part_reassignment")
			original := f.addMachine(t, "alpha", "linux", "amd64", true)
			replacement := original
			if reason != "failed delivery" && reason != "offline without backup" {
				replacement = f.addMachine(t, "beta", "linux", "amd64", true)
			}
			run := startPoolLeg(t, f, poolSource(t, f), original, []string{"pkg TestA", "pkg TestB"})
			pass := func() {
				t.Helper()
				if err := f.part.pass(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			pass()
			old := f.commands.take(original)[0]
			checkAssignment(t, f, original, old, true)
			job := old.GetRunTestPart()
			result := func(id, item string, outcome linkv1.TestItemOutcome) {
				t.Helper()
				f.report(t, original, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
					JobId: id, Results: []*linkv1.TestItemResult{{Item: item, Outcome: outcome, DurationMilliseconds: 10}},
				}}})
			}
			failDelivery := func() {
				t.Helper()
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					return f.part.jobSettled(ctx, tx, link.Settlement{Command: old, MachineID: original, Outcome: link.OutcomeFailed})
				})
			}
			result(job.GetJobId(), "pkg TestA", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED)
			switch reason {
			case "interrupted":
				interruptJob(t, f, original, job.GetJobId())
			case "failed delivery":
				failDelivery()
				if err := f.part.dispatch(t.Context()); err != nil {
					t.Fatal(err)
				}
				if commands := f.commands.take(original); len(commands) != 0 {
					t.Fatalf("The retry overtook a pending stop. Got %v.", commands)
				}
			case "role withdrawn":
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := f.part.registry.SetRoles(ctx, tx, original, true, false, false, 0)
					return err
				})
				result(job.GetJobId(), "pkg TestB", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED)
			case "offline without backup":
				f.commands.offline[original] = true
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := tx.Exec(ctx, `UPDATE machines SET last_seen_at = clock_timestamp() - interval '2 minutes' WHERE id = $1`, original)
					return err
				})
				pass()
				checkAssignment(t, f, original, old, false)
				delete(f.commands.offline, original)
			case "removed":
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					if err := f.part.registry.Delete(ctx, tx, original); err != nil {
						return err
					}
					return f.part.machineRemoved(ctx, tx, original)
				})
			}
			pass()
			if reason == "role withdrawn" {
				stops := f.commands.take(original)
				if len(stops) != 1 || stops[0].GetStopTestJob().GetJobId() != job.GetJobId() {
					t.Fatalf("The old runner lost Tests without receiving its stop. Got %v.", stops)
				}
			}
			commands := f.commands.take(replacement)
			if original == replacement {
				if len(commands) != 2 || commands[0].GetStopTestJob().GetJobId() != job.GetJobId() {
					t.Fatalf("The old attempt must stop before the new one starts. Got %v.", commands)
				}
				commands = commands[1:]
			}
			if len(commands) != 1 {
				t.Fatalf("Expected one replacement. Got %v.", commands)
			}
			next := commands[0].GetRunTestPart()
			if next.GetJobId() == job.GetJobId() || next.GetListJobId() != "" ||
				!slices.Equal(next.GetItems(), []string{"pkg TestB"}) || next.GetRunId() != run ||
				next.GetTreeId() != job.GetTreeId() || next.GetDefinition() != job.GetDefinition() {
				t.Fatalf("The replacement was %v.", next)
			}
			checkAssignment(t, f, original, old, false)
			err := f.part.SendTestSource(t.Context(), original, job.GetJobId(), job.GetTreeId(), func(*linkv1.GetTestSourceResponse) error {
				t.Fatal("The retired job could still fetch its source.")
				return nil
			})
			if connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("Source access for the retired job returned %v.", err)
			}
			failDelivery()
			interruptJob(t, f, original, job.GetJobId())
			result(job.GetJobId(), "pkg TestB", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED)
			if original != replacement {
				result(next.GetJobId(), "pkg TestB", linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED)
			}
			checkAssignment(t, f, replacement, commands[0], true)
			finishPoolPart(t, f, replacement, next, 11)
			got := f.run(t, run)
			if got.GetState() != webv1.TestRunState_TEST_RUN_STATE_PASSED || got.GetItemsDone() != 2 ||
				got.GetTestMilliseconds() != 21 || len(got.GetLegs()[0].GetParts()) != 2 {
				t.Fatalf("The run after the retry was %v.", got)
			}
		})
	}
}

func TestMovedJobStopWaitsForApproval(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "move_without_approval")
	machine := f.addMachine(t, "alpha", "linux", "amd64", true)
	backup := f.addMachine(t, "beta", "linux", "amd64", true)
	startPoolLeg(t, f, poolSource(t, f), machine, []string{"pkg Test"})
	pass := func() {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	setApproval := func(approval string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE machines SET approval=$1 WHERE id=$2", approval, machine)
			return err
		})
	}
	pass()
	old := f.commands.take(machine)[0]
	setApproval("waiting")
	pass()
	checkAssignment(t, f, machine, old, false)
	if commands := f.commands.take(machine); len(commands) != 0 {
		t.Fatalf("An unapproved machine received %v.", commands)
	}
	if commands := f.commands.take(backup); len(commands) != 1 || commands[0].GetRunTestPart() == nil {
		t.Fatalf("The backup received %v.", commands)
	}
	setApproval("approved")
	pass()
	pass()
	commands := f.commands.take(machine)
	if len(commands) != 1 || commands[0].GetStopTestJob().GetJobId() != old.GetRunTestPart().GetJobId() {
		t.Fatalf("Expected exactly one deferred stop for the original job. Got %v.", commands)
	}
}

func TestStopWhileFetchingThenRemovingTheRunner(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "stop_while_fetching")
	machine := f.addMachine(t, "alpha", "linux", "amd64", true)
	backup := f.addMachine(t, "beta", "linux", "amd64", true)
	run := startPoolLeg(t, f, poolSource(t, f), machine, []string{"pkg Test"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	command := f.commands.take(machine)[0]
	part := command.GetRunTestPart()
	err := f.part.SendTestSource(t.Context(), machine, part.GetJobId(), part.GetTreeId(), func(chunk *linkv1.GetTestSourceResponse) error {
		if chunk.GetHeader() == nil {
			t.Fatal("The cancelled job received source data.")
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return f.part.stopRun(ctx, tx, run, "")
		})
		return nil
	})
	if connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("Source access after cancellation returned %v.", err)
	}
	checkAssignment(t, f, machine, command, false)
	f.report(t, machine, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: part.GetJobId(), Results: []*linkv1.TestItemResult{{Item: "pkg Test", Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED}},
	}}})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := f.part.registry.Delete(ctx, tx, machine); err != nil {
			return err
		}
		return f.part.machineRemoved(ctx, tx, machine)
	})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.commands.take(backup); len(got) != 0 {
		t.Fatalf("The backup received work for a stopped run. Got %v.", got)
	}
	if got := f.run(t, run); got.GetState() != webv1.TestRunState_TEST_RUN_STATE_STOPPED || got.GetItemsDone() != 0 {
		t.Fatalf("The cancelled run was %v.", got)
	}
}

func TestReconnectedRunnerDoesNotShortenTheNextOnlineWait(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"role withdrawn before the next sweep", "lost fit after reconnect"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "reconnected_runner_wait")
			runner := f.addMachine(t, "alpha", "linux", "amd64", true)
			backup := f.addMachine(t, "beta", "linux", "amd64", true)
			f.commands.offline[backup] = true
			run := startPoolLeg(t, f, poolSource(t, f), runner, []string{"pkg Test"})
			f.commands.offline[runner] = true
			if err := f.part.moveOfflineJobs(t.Context()); err != nil {
				t.Fatal(err)
			}
			delete(f.commands.offline, runner)

			// The part stays queued on the returned runner for longer than the online wait.
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				old := time.Now().Add(-2 * f.part.limits.OnlineWait)
				tag, err := tx.Exec(ctx, `
UPDATE test_jobs SET created_at = $3, offline_since = $3
WHERE run_id = $1 AND machine_id = $2 AND state = 'queued' AND offline_since IS NOT NULL`, run, runner, old)
				if err == nil && tag.RowsAffected() != 1 {
					t.Error("The queued part did not record the initial disconnect.")
				}
				return err
			})
			switch reason {
			case "role withdrawn before the next sweep":
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					_, err := f.part.registry.SetRoles(ctx, tx, runner, true, false, false, 0)
					return err
				})
			case "lost fit after reconnect":
				if err := f.part.moveOfflineJobs(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					var cleared bool
					if err := tx.QueryRow(ctx, `SELECT offline_since IS NULL FROM test_jobs
WHERE run_id = $1 AND machine_id = $2 AND state = 'queued'`, run, runner).Scan(&cleared); err != nil {
						return err
					}
					if !cleared {
						t.Error("The runner returned but the part kept its previous disconnect time.")
					}
					return f.part.registry.ApplyFacts(ctx, tx, runner, &linkv1.Facts{Os: "darwin"})
				})
			}
			// Dispatch releases a part that lost its fit, then checks the wait on its next pass.
			for range 2 {
				if err := f.part.pass(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			var waiting string
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				return tx.QueryRow(ctx, `SELECT id FROM test_jobs
WHERE run_id = $1 AND state = 'queued' AND machine_id IS NULL AND kind = 'part'`, run).Scan(&waiting)
			})
			setBudget := func(seconds uint32) {
				t.Helper()
				if _, err := f.part.SetTestBudgets(t.Context(), request(f, &webv1.SetTestBudgetsRequest{
					RepositoryId: f.repository, Budget: &webv1.TestBudget{SuiteKey: "unit", TestBudgetSeconds: seconds},
				})); err != nil {
					t.Fatal(err)
				}
			}
			setBudget(30)
			delete(f.commands.offline, backup)
			if err := f.part.pass(t.Context()); err != nil {
				t.Fatal(err)
			}
			commands := f.commands.take(backup)
			if len(commands) != 1 || commands[0].GetRunTestPart().GetJobId() != waiting ||
				commands[0].GetRunTestPart().GetTestBudgetMilliseconds() != 30000 {
				t.Fatalf("The backup received %v, want the waiting part with a 30-second budget.", commands)
			}

			// Only the dispatch budget allows 25 seconds, between two owner edits.
			setBudget(1)
			finishPoolPart(t, f, backup, commands[0].GetRunTestPart(), 25000)
			if got := f.run(t, run).GetState(); got != webv1.TestRunState_TEST_RUN_STATE_PASSED {
				t.Fatalf("The backup should pass under its dispatch budget. Got %v.", got)
			}
		})
	}
}

func TestUnassignedRetryGetsFreshWaitAfterBusyReconnect(t *testing.T) {
	t.Parallel()
	s, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "studio.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	f := newFixtureFromStore(t, s)
	machine := f.addMachine(t, "runner", "linux", "amd64", true)
	run := startPoolLeg(t, f, poolSource(t, f), machine, []string{"pkg Test"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := f.commands.take(machine)[0]
	f.commands.offline[machine] = true
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE machines SET last_seen_at = $2 WHERE id = $1", machine, time.Now().Add(-2*offlineGrace))
		return err
	})
	if err := f.part.moveOfflineJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkAssignment(t, f, machine, old, false)
	ageWait := func() {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			tag, err := tx.Exec(ctx, `
UPDATE test_jobs SET created_at = $2, offline_since = $2
WHERE run_id = $1 AND state = 'queued' AND machine_id IS NULL AND offline_since IS NOT NULL`,
				run, time.Now().Add(-2*f.part.limits.OnlineWait))
			if err == nil && tag.RowsAffected() != 1 {
				t.Error("Expected one unassigned retry with a recorded outage.")
			}
			return err
		})
	}
	ageWait()
	// The pending stop keeps the returning runner busy until the next stop sweep.
	delete(f.commands.offline, machine)
	if err := f.part.dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.commands.take(machine); len(got) != 0 {
		t.Fatalf("The retry overtook the pending stop. Got %v.", got)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var cleared bool
		err := tx.QueryRow(ctx, `SELECT offline_since IS NULL FROM test_jobs
WHERE run_id = $1 AND state = 'queued' AND machine_id IS NULL`, run).Scan(&cleared)
		if err == nil && !cleared {
			t.Error("Time behind a busy runner still counts as an outage.")
		}
		return err
	})
	f.commands.offline[machine] = true
	for range 2 {
		if err := f.part.dispatch(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.run(t, run).GetState(); got != webv1.TestRunState_TEST_RUN_STATE_RUNNING {
		t.Fatalf("The retry inherited the earlier outage. Got %v.", got)
	}
	ageWait()
	if err := f.part.dispatch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := f.run(t, run).GetState(); got != webv1.TestRunState_TEST_RUN_STATE_NO_MACHINE_FITS {
		t.Fatalf("The second continuous outage should have expired. Got %v.", got)
	}
}

func TestDisconnectedRunnerDoesNotRestartTheOnlineWait(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "offline_wait_deadline")
	machine := f.addMachine(t, "alpha", "linux", "amd64", true)
	run := startPoolLeg(t, f, poolSource(t, f), machine, []string{"pkg Test"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	old := f.commands.take(machine)[0]
	f.commands.offline[machine] = true
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE machines SET last_seen_at = clock_timestamp() - interval '2 hours' WHERE id = $1`, machine)
		return err
	})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	checkAssignment(t, f, machine, old, false)
	got := f.run(t, run)
	if got.GetState() != webv1.TestRunState_TEST_RUN_STATE_NO_MACHINE_FITS || len(got.GetLegs()) != 1 ||
		len(got.GetLegs()[0].GetUnmet()) != 1 || got.GetLegs()[0].GetUnmet()[0].GetValue() != "online" {
		t.Fatalf("The wait for a replacement should have expired. Got %v.", got)
	}
}

func TestDispatchRechecksTheSelectedRunner(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "stale_runner_snapshot")
	runner := f.addMachine(t, "alpha", "linux", "amd64", true)
	wrongOS := f.addMachine(t, "beta", "darwin", "amd64", true)
	run, err := f.runTests(t, poolSource(t, f))
	if err != nil {
		t.Fatal(err)
	}
	job := queuedJob{RunID: run.GetRunId(), OS: "linux", SuiteKey: "unit", Kind: "list"}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT id FROM test_jobs WHERE run_id = $1", job.RunID).Scan(&job.ID)
	})
	definition, err := ParseDefinition(poolDefinition)
	if err != nil {
		t.Fatal(err)
	}
	f.commands.offline[runner] = true
	for _, machine := range []string{runner, wrongOS, f.agentMachine} {
		sent, _, err := f.part.sendJob(t.Context(), job, definition.Suites[0], machine)
		if err != nil || sent || len(f.commands.take(machine)) != 0 {
			t.Fatalf("Dispatch to an ineligible machine got sent=%t, err=%v.", sent, err)
		}
	}
	delete(f.commands.offline, runner)
	if sent, _, err := f.part.sendJob(t.Context(), job, definition.Suites[0], runner); err != nil || !sent {
		t.Fatalf("Dispatch after reconnect got sent=%t, err=%v.", sent, err)
	}
}
