package testruns

import (
	"context"
	"crypto/sha256"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protojson"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	lgtmv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// A step started a workflow, whose agent asked for tests on another machine. The run below is stopped while
// a job waits or while the machine has it. A waiting job is cancelled with the reason. A job that the machine
// has is stopped, and it counts against the run above until the machine reports its end. The proof that a
// test can fail follows the same rule as the tests.
func TestStoppedRunBelowEndsItsTests(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		proof, sent bool
	}{{"tests wait", false, false}, {"tests run", false, true}, {"proof waits", true, false}, {"proof runs", true, true}} {
		t.Run(c.name+" on PostgreSQL", func(t *testing.T) {
			t.Parallel()
			testStoppedRunBelow(t, newFixture(t, "test_useless"), c.proof, c.sent)
		})
		t.Run(c.name+" on SQLite", func(t *testing.T) {
			t.Parallel()
			db, err := store.OpenSQLite(t.Context(), filepath.Join(t.TempDir(), "useless.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			testStoppedRunBelow(t, newFixtureFromStore(t, db), c.proof, c.sent)
		})
	}
}

func testStoppedRunBelow(t *testing.T, f *fixture, proof, sent bool) {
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
	flow := func(id string, step *lgtmv1.WorkflowStep) *lgtmv1.Workflow {
		return &lgtmv1.Workflow{Version: 1, Id: id, Name: id, RunnerRequestLimit: 1, Steps: []*lgtmv1.WorkflowStep{step},
			Agents: []*lgtmv1.WorkflowAgent{{Id: "main", Profile: "writer", Folder: lgtmv1.AgentFolder_AGENT_FOLDER_OWN,
				Work: lgtmv1.AgentWork_AGENT_WORK_BUILD, WorkArea: lgtmv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND}}}
	}
	workflowtest.Save(t, f.store, flow("inner", &lgtmv1.WorkflowStep{Id: "build", Name: "Build", Agent: "main", Instructions: "Build."}))
	workflowtest.Save(t, f.store, flow("outer", &lgtmv1.WorkflowStep{Id: "make", Name: "Make", Workflow: "inner", Instructions: "Make."}))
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
	id := startPoolLeg(t, f, &linkv1.TestSource{TreeId: tree, ChangedPathsKnown: true, ChangedPaths: []string{m.path}}, runner, []string{m.item})
	if proof {
		commands := pass()
		if len(commands) != 1 {
			t.Fatalf("The runner got %v, want the tests.", commands)
		}
		finishPoolPart(t, f, runner, commands[0].GetRunTestPart(), 1)
	}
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

	// What the end of a run below writes.
	workflowtest.Exec(t, f.store, "UPDATE workflow_runs SET state = 'stopped', ended_at = transaction_timestamp() WHERE parent_run_id IS NOT NULL")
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
	if run.GetState() != state || !strings.Contains(run.GetProofStatus(), "The run of the agent that asked for it was stopped.") {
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
