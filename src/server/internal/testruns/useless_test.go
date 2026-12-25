package testruns

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// A step started a workflow, whose agent asked for tests on another machine. The run below is stopped, or it
// finished and a definition of the run above is revoked, while a job waits or while the machine has it. A
// waiting job is cancelled with the reason. A job that the machine
// has is stopped, and it counts against the run above until the machine reports its end. The proof that a
// test can fail follows the same rule as the tests.
func TestStoppedRunBelowEndsItsTests(t *testing.T) {
	t.Parallel()
	// What the end of a run below and a revocation write.
	const finished = "UPDATE workflow_runs SET state = 'finished', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL"
	for _, end := range []struct {
		name, reason string
		changes      []string
	}{
		{"run stopped", "The run of the agent that asked for it was stopped.", []string{"UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL"}},
		{"run finished and profile above revoked", "revoked version 1 of the profile Granter", []string{finished, "UPDATE definitions SET state = 'revoked', revoked_at = clock_timestamp() WHERE id = 'granter'"}},
		{"run finished and workflow above revoked", "revoked version 1 of the workflow outer", []string{finished, "UPDATE definitions SET state = 'revoked' WHERE id = 'outer'"}},
	} {
		for _, c := range []struct {
			name        string
			proof, sent bool
		}{{"tests wait", false, false}, {"tests run", false, true}, {"proof waits", true, false}, {"proof runs", true, true}} {
			onBothDatabases(t, end.name+", "+c.name, func(t *testing.T, f *fixture) { testStoppedRunBelow(t, f, c.proof, c.sent, end.changes, end.reason) })
		}
	}
}

func onBothDatabases(t *testing.T, name string, run func(t *testing.T, f *fixture)) {
	t.Run(name+" on PostgreSQL", func(t *testing.T) {
		t.Parallel()
		run(t, newFixture(t, "test_useless"))
	})
	t.Run(name+" on SQLite", func(t *testing.T) {
		t.Parallel()
		db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "useless.sqlite"))
		if err != nil {
			t.Fatal(err)
		}
		run(t, newFixtureFromStore(t, db))
	})
}

// The runner is away when the run below is stopped, and its job ends on the page after a minute. The runner
// can still run the job, so the job keeps its place. A stop that expired is sent again. The place comes back
// when the runner reports the end of the job, or when the owner removed the machine.
func TestStopOfAJobOnAMachineThatIsAway(t *testing.T) {
	t.Parallel()
	for _, removed := range []bool{false, true} {
		onBothDatabases(t, fmt.Sprintf("machine removed %t", removed), func(t *testing.T, f *fixture) {
			work := askBelow(t, f, false, false)
			first := work.pass()
			if len(first) != 1 {
				t.Fatalf("The runner got %v, want one job.", first)
			}
			job := first[0].GetRunTestPart().GetJobId()
			held := func(what string, want int) {
				t.Helper()
				if err := work.flows.Release(t.Context()); err != nil {
					t.Fatal(err)
				}
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					for _, resource := range []string{workflow.ResourceRequest, workflow.ResourceTest} {
						var n int
						if err := tx.QueryRow(ctx, "SELECT count(*) FROM workflow_reservations WHERE resource = $1 AND released_at IS NULL", resource).Scan(&n); err != nil {
							return err
						}
						if n != want {
							t.Errorf("%s: the job holds %d places of the kind %s, want %d.", what, n, resource, want)
						}
					}
					return nil
				})
			}
			stop := func(what string) *linkv1.Command {
				t.Helper()
				commands := work.pass()
				if len(commands) != 1 || commands[0].GetStopTestJob().GetJobId() != job {
					t.Fatalf("%s: the runner got %v, want the stop of its job.", what, commands)
				}
				return commands[0]
			}
			settle := func(command *linkv1.Command, outcome link.SettlementOutcome) {
				t.Helper()
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					return f.part.stopSettled(ctx, tx, link.Settlement{MachineID: work.runner, Command: command, Outcome: outcome})
				})
			}
			f.commands.mu.Lock()
			f.commands.offline = map[string]bool{work.runner: true}
			f.commands.mu.Unlock()
			workflowtest.Exec(t, f.store, "UPDATE machines SET last_seen_at = $2 WHERE id = $1", work.runner, time.Now().Add(-2*offlineGrace))
			workflowtest.Exec(t, f.store, "UPDATE test_jobs SET stop_requested = true WHERE id = $1", job)
			workflowtest.Exec(t, f.store, "UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL")
			if err := f.part.moveOfflineJobs(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := f.run(t, work.id); got.GetState() != lgtmv1.TestRunState_TEST_RUN_STATE_STOPPED {
				t.Fatalf("The test run is %v.", got.GetState())
			}
			held("The machine is away", 1)
			command := stop("The machine is away")
			held("The stop is on its way", 1)
			if removed {
				f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.part.machineRemoved(ctx, tx, work.runner) })
				held("The machine was removed", 0)
				return
			}
			settle(command, link.OutcomeExpired)
			held("The stop expired", 1)
			settle(stop("The stop expired"), link.OutcomeDone)
			held("The runner took the stop", 1)
			f.report(t, work.runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
				JobId: job, Fault: linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED,
			}}})
			held("The job ended", 0)
			if commands := work.pass(); len(commands) != 0 {
				t.Errorf("The runner got %v after it took the stop.", commands)
			}
		})
	}
}

// A run allows one job on other machines, and there are two runners. The first runner goes away while it has
// the job. The owner stops the test run and the agent asks for another one, or the job moves. The second
// runner gets nothing while the first one can still run the job: not when the stop is on its way, and not when
// the runner took it. It gets the next job when the first runner reports the end, also when that runner lost
// its role meanwhile. A runner that never comes back holds the place until the owner removes it.
func TestJobOfARunnerThatIsAwayHoldsTheLimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name           string
		moved, removed bool
	}{{"stopped", false, false}, {"moved", true, false}, {"stopped, runner removed", false, true}, {"moved, runner removed", true, true}} {
		onBothDatabases(t, c.name, func(t *testing.T, f *fixture) {
			work := askBelow(t, f, false, false)
			first := work.pass()
			if len(first) != 1 {
				t.Fatalf("The first runner got %v, want one job.", first)
			}
			job := first[0].GetRunTestPart().GetJobId()
			second := f.addMachine(t, "second", "linux", "amd64", true)
			away := func(is bool) {
				f.commands.mu.Lock()
				defer f.commands.mu.Unlock()
				f.commands.offline = map[string]bool{work.runner: is}
			}
			away(true)
			workflowtest.Exec(t, f.store, "UPDATE machines SET last_seen_at = $2 WHERE id = $1", work.runner, time.Now().Add(-2*offlineGrace))
			next := work.id
			if !c.moved {
				f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.part.stopRun(ctx, tx, work.id, "") })
			}
			if err := f.part.moveOfflineJobs(t.Context()); err != nil {
				t.Fatal(err)
			}
			if !c.moved {
				run, err := f.runTests(t, work.source)
				if err != nil {
					t.Fatal(err)
				}
				next = run.GetRunId()
			}
			waits := func(what string) []*linkv1.Command {
				t.Helper()
				commands := work.pass()
				if got := f.commands.take(second); len(got) != 0 {
					t.Fatalf("%s: the second runner got %v.", what, got)
				}
				if says := f.run(t, next).GetWaitsFor(); !strings.Contains(says, "has 1 agent or job on other machines, which is its limit.") {
					t.Errorf("%s: the next job waits for %q.", what, says)
				}
				return commands
			}
			stop := waits("The first runner is away")
			if len(stop) != 1 || stop[0].GetStopTestJob().GetJobId() != job {
				t.Fatalf("The first runner got %v, want the stop of its job.", stop)
			}
			waits("The stop is on its way")
			if c.removed {
				f.write(t, func(ctx context.Context, tx *store.Tx) error { return f.part.machineRemoved(ctx, tx, work.runner) })
			} else {
				away(false)
				f.write(t, func(ctx context.Context, tx *store.Tx) error {
					return f.part.stopSettled(ctx, tx, link.Settlement{MachineID: work.runner, Command: stop[0], Outcome: link.OutcomeDone})
				})
				waits("The first runner took the stop")
				workflowtest.Exec(t, f.store, "UPDATE machines SET runs_agents = true, runs_tests = false WHERE id = $1", work.runner)
				f.report(t, work.runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
					JobId: job, Fault: linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED,
				}}})
			}
			if commands := work.pass(); len(commands) != 0 {
				t.Errorf("The first runner got %v.", commands)
			}
			if got := f.commands.take(second); len(got) != 1 {
				t.Errorf("The second runner got %v after the end of the first job, want the next job.", got)
			}
		})
	}
}

// uselessWork is a test run, or its proof, that an agent of a run below asked for. pass is one pass of the
// part, and returns what the runner got.
type uselessWork struct {
	flows      *workflow.Service
	runner, id string
	source     *linkv1.TestSource
	pass       func() []*linkv1.Command
}

// askBelow asks for the work, with its first job in the queue. own is true when the runner is the machine of
// the agent, so that the job is no job on another machine.
func askBelow(t *testing.T, f *fixture, proof, own bool) uselessWork {
	t.Helper()
	flows := workflow.NewService(f.store)
	f.part.workflows = flows
	workflowtest.RoleTexts(t, f.store)
	workflowtest.Exec(t, f.store, "CREATE TABLE action_runs (id text PRIMARY KEY, state smallint NOT NULL)")
	workflowtest.Exec(t, f.store, "CREATE TABLE action_listings (scope text NOT NULL)")
	workflowtest.Exec(t, f.store, "CREATE TABLE action_files (scope text NOT NULL, path text NOT NULL, name text NOT NULL)")
	profile, err := protojson.Marshal(&lgtmv1.AgentProfile{Id: "writer", Name: "Writer", Purpose: "Writes", Label: "Builder", Prompt: "Write.",
		Tools: []string{"return_result", "run_tests"}, Permissions: []string{"repository.read", "repository.write", "result.return", "tests.run"}})
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(profile)
	workflowtest.Exec(t, f.store, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'writer', 1, 'Writer', $1, $2, 'approved', now())`, profile, sum[:])
	above := []byte(strings.NewReplacer("writer", "granter", "Writer", "Granter").Replace(string(profile)))
	sum = sha256.Sum256(above)
	workflowtest.Exec(t, f.store, `INSERT INTO definitions (kind, scope, repository_id, id, version, name, body, sha256, state, saved_at)
VALUES ('agent', 'global', '', 'granter', 1, 'Granter', $1, $2, 'approved', now())`, above, sum[:])
	flow := func(id, profile string, step *lgtmv1.WorkflowStep) *lgtmv1.Workflow {
		return &lgtmv1.Workflow{Version: 1, Id: id, Name: id, RunnerRequestLimit: 1, Steps: []*lgtmv1.WorkflowStep{step},
			Agents: []*lgtmv1.WorkflowAgent{{Id: "main", Profile: profile, Folder: lgtmv1.AgentFolder_AGENT_FOLDER_OWN,
				Work: lgtmv1.AgentWork_AGENT_WORK_BUILD, WorkArea: lgtmv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}}}
	}
	workflowtest.Save(t, f.store, flow("inner", "writer", &lgtmv1.WorkflowStep{Id: "build", Name: "Build", Agent: "main", Instructions: "Build."}))
	workflowtest.Save(t, f.store, flow("outer", "granter", &lgtmv1.WorkflowStep{Id: "make", Name: "Make", Workflow: "inner", Instructions: "Make."}))
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := flows.OpenRun(ctx, tx, f.project, "outer"); err != nil {
			return err
		}
		_, _, err := flows.AssignFirst(ctx, tx, f.project, f.agent)
		if err != nil {
			t.Errorf("The first agent has no place: %v", err)
		}
		return err
	})

	m := mutationFixtures()[0]
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	archive, tree := m.archive(t), strings.Repeat("c", 40)
	if _, err := f.upload(t, f.header(tree, archive), archive); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(m.definition))
	workflowtest.Exec(t, f.store, "INSERT INTO test_definitions (repository_id, definition, sha256) VALUES ($1, $2, $3)", f.repository, m.definition, digest[:])
	pass := func() []*linkv1.Command {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		return f.commands.take(runner)
	}
	source := &linkv1.TestSource{TreeId: tree, ChangedPathsKnown: true, ChangedPaths: []string{m.path}}
	id := startPoolLeg(t, f, source, runner, []string{m.item})
	if own {
		workflowtest.Exec(t, f.store, "UPDATE test_runs SET agent_machine_id = $2 WHERE id = $1", id, runner)
	}
	if proof {
		commands := pass()
		if len(commands) != 1 {
			t.Fatalf("The runner got %v, want the tests.", commands)
		}
		finishPoolPart(t, f, runner, commands[0].GetRunTestPart(), 1)
	}
	return uselessWork{flows, runner, id, source, pass}
}

func testStoppedRunBelow(t *testing.T, f *fixture, proof, sent bool, changes []string, reason string) {
	work := askBelow(t, f, proof, false)
	flows, runner, id, pass := work.flows, work.runner, work.id, work.pass
	job := ""
	if sent {
		commands := pass()
		if len(commands) != 1 {
			t.Fatalf("The runner got %v, want one job.", commands)
		}
		if job = commands[0].GetRunTestPart().GetJobId(); proof {
			job = commands[0].GetListTests().GetJobId()
		}
	}

	for _, change := range changes {
		workflowtest.Exec(t, f.store, change)
	}
	held := func() (n int) {
		t.Helper()
		if err := flows.Release(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM workflow_reservations WHERE resource = 'runner_request' AND released_at IS NULL").Scan(&n)
		})
		return n
	}
	commands := pass()
	if sent {
		if len(commands) != 1 || job == "" || commands[0].GetStopTestJob().GetJobId() != job {
			t.Fatalf("The runner got %v, want the stop of its job.", commands)
		}
		if n := held(); n != 1 {
			t.Fatalf("The job that the runner still has holds %d places.", n)
		}
		if again := pass(); len(again) != 0 {
			t.Fatalf("The runner got %v after the stop.", again)
		}
		f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
			JobId: job, Fault: linkv1.TestJobFault_TEST_JOB_FAULT_STOPPED,
		}}})
		commands = pass()
	}
	if len(commands) != 0 {
		t.Fatalf("The runner got %v for a run that was stopped.", commands)
	}
	if n := held(); n != 0 {
		t.Errorf("The ended work holds %d places.", n)
	}
	run, state := f.run(t, id), lgtmv1.TestRunState_TEST_RUN_STATE_STOPPED
	if proof {
		state = lgtmv1.TestRunState_TEST_RUN_STATE_PASSED
	}
	if run.GetState() != state || !strings.Contains(run.GetProofStatus(), reason) {
		t.Errorf("The test run is %v and says %q.", run.GetState(), run.GetProofStatus())
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var open int
		err := tx.QueryRow(ctx, "SELECT count(*) FROM test_runs WHERE finished_at IS NULL").Scan(&open)
		if open != 0 {
			t.Errorf("%d test runs are open.", open)
		}
		return err
	})
}

// The run ends, or its step is refused, after one pass looked for useless work and before the same pass sends.
// The write that sends a job asks again, so the runner gets nothing: no test and no proof, on another machine
// and on the agent's own, which no limit counts.
func TestLastCheckBeforeAJobIsSent(t *testing.T) {
	t.Parallel()
	const stop, refuse = "UPDATE workflow_runs SET state = 'stopped' WHERE parent_run_id IS NOT NULL", "UPDATE workflow_run_steps SET state = 'failed' WHERE step_id = 'build'"
	for _, c := range []struct {
		name, change, reason string
		proof, own           bool
	}{
		{"tests of a stopped run", stop, "was stopped", false, false},
		{"tests of a stopped run on the own machine", stop, "was stopped", false, true},
		{"proof of a stopped run", stop, "was stopped", true, false},
		{"proof of a stopped run on the own machine", stop, "was stopped", true, true},
		{"tests of a refused step on the own machine", refuse, "was refused or began again", false, true},
		{"proof of a refused step on the own machine", refuse, "was refused or began again", true, true},
	} {
		run := func(t *testing.T, f *fixture) {
			work := askBelow(t, f, c.proof, c.own)
			if err := f.part.stopUseless(t.Context()); err != nil {
				t.Fatal(err)
			}
			// The fixture listed the tests already. Here no machine has any part of the test run.
			workflowtest.Exec(t, f.store, "UPDATE test_runs SET started_at = NULL WHERE id = $1 AND finished_at IS NULL", work.id)
			workflowtest.Exec(t, f.store, c.change)
			if err := f.part.dispatch(t.Context()); err != nil {
				t.Fatal(err)
			}
			if commands := f.commands.take(work.runner); len(commands) != 0 {
				t.Fatalf("The runner got %v.", commands)
			}
			if got := f.run(t, work.id); !strings.Contains(got.GetProofStatus(), c.reason) {
				t.Errorf("The test run is %v and says %q.", got.GetState(), got.GetProofStatus())
			}
			if commands := work.pass(); len(commands) != 0 {
				t.Errorf("The runner got %v in the next pass.", commands)
			}
		}
		onBothDatabases(t, c.name, run)
	}
}

// The step was refused while a machine works on its tests. The test run began, so it goes on.
func TestRefusedStepKeepsTestsThatBegan(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "test_began")
	work := askBelow(t, f, false, false)
	if commands := work.pass(); len(commands) != 1 {
		t.Fatalf("The runner got %v, want one job.", commands)
	}
	workflowtest.Exec(t, f.store, "UPDATE workflow_run_steps SET state = 'failed' WHERE step_id = 'build'")
	if commands := work.pass(); len(commands) != 0 {
		t.Fatalf("The runner got %v after the refusal.", commands)
	}
	if got := f.run(t, work.id); got.GetState() != lgtmv1.TestRunState_TEST_RUN_STATE_RUNNING {
		t.Errorf("The test run is %v.", got.GetState())
	}
}
