package workflow_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// treeFixture runs workflows that start workflows. It plays the part that starts the agents. Every call
// goes through a new service, as after a restart of the server: all that it needs is in the database.
type treeFixture struct {
	*suggestionsFixture
	// The work that agents asked for, by the agent.
	work map[string]workflow.Asked
}

// asked is the test run that an agent asked for when the test named it first. Everything later in the test
// reaches that work.
func (f *treeFixture) asked(agent string, sent bool) workflow.Asked {
	f.t.Helper()
	w, ok := f.work[agent]
	if !ok {
		w = workflow.Asked{Resource: workflow.ResourceTest, Holder: "asked-by-" + agent}
		f.write(func(ctx context.Context, tx *store.Tx) error {
			return workflow.NewService(f.db).Ask(ctx, tx, w.Resource, w.Holder, agent)
		})
		f.work[agent] = w
	}
	w.Sent = sent
	return w
}

func newTreeFixture(t *testing.T, db *store.Store) *treeFixture {
	f := &treeFixture{newSuggestionsFixtureOn(t, db, nil), map[string]workflow.Asked{}}
	for _, column := range []string{"project_id text", "machine_id text", "checkout_folder_id text", "start_id text", "branch text",
		"worktree_path text", "permission_level integer", "requested_level integer"} {
		workflowtest.Exec(t, db, "ALTER TABLE agents ADD COLUMN "+column)
	}
	for _, column := range []string{"lead_agent_id text", "deleted boolean NOT NULL DEFAULT false", "folder_id text", "machine_id text", "goal text",
		"lead_may_plan integer NOT NULL DEFAULT 0", "lead_may_plan_granted boolean NOT NULL DEFAULT false",
		"lead_may_start integer NOT NULL DEFAULT 0", "lead_may_start_granted boolean NOT NULL DEFAULT false"} {
		workflowtest.Exec(t, db, "ALTER TABLE projects ADD COLUMN "+column)
	}
	workflowtest.Exec(t, db, "CREATE TABLE repository_folders (id text PRIMARY KEY, repository_id text NOT NULL)")
	workflowtest.Exec(t, db, "CREATE TABLE model_policy_assignments (id text PRIMARY KEY, agent_id text NOT NULL, task_id text NOT NULL, created_at timestamptz)")
	workflowtest.Exec(t, db, "CREATE TABLE agent_stop_intents (agent_id text NOT NULL, start_id text NOT NULL, owner_requested_by text, keep_checkout boolean NOT NULL)")
	workflowtest.Exec(t, db, "UPDATE projects SET lead_agent_id = 'lead', machine_id = 'desk', goal = 'Reach the goal.', name = 'Project'")
	return f
}

// builds is a workflow with one place of an agent that builds.
func builds(id string, limit uint32, steps ...*webv1.WorkflowStep) *webv1.Workflow {
	return &webv1.Workflow{Version: 1, Id: id, Name: strings.ToUpper(id[:1]) + id[1:], AgentLimit: limit, Steps: steps,
		Agents: []*webv1.WorkflowAgent{{Id: "main", Profile: "writer", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
			WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, Limit: 9, ResultsFrom: []string{"main"}}}}
}

func works(id string, after ...string) *webv1.WorkflowStep {
	return &webv1.WorkflowStep{Id: id, Name: "Work " + id, Agent: "main", Instructions: "Do " + id + ".", After: after}
}

func starts(id, workflowID string, after ...string) *webv1.WorkflowStep {
	return &webv1.WorkflowStep{Id: id, Name: "Start " + id, Workflow: workflowID, Instructions: "Hand over " + id + ".", After: after}
}

// open starts a run of the project, with the agent "lead" in its first step.
func (f *treeFixture) open(workflowID string) (message string) {
	f.t.Helper()
	workflowtest.Exec(f.t, f.db, "INSERT INTO agents (id, name, holds_folder, project_id, machine_id, start_id, created_at) VALUES ('lead', 'Lead', true, 'project', 'desk', 'start', transaction_timestamp())")
	f.write(func(ctx context.Context, tx *store.Tx) error {
		service := workflow.NewService(f.db)
		if err := service.OpenRun(ctx, tx, "project", workflowID); err != nil {
			return err
		}
		_, opening, err := service.AssignFirst(ctx, tx, "project", "lead")
		message = opening.GetText()
		return err
	})
	return message
}

// begin starts the agent of the step that waits, on a branch of its name, and returns its first message.
// Without room it returns the reason.
func (f *treeFixture) begin(step, agent string) (start workflow.StepStart, reason string) {
	f.t.Helper()
	return f.beginOn(step, agent, "desk")
}

// beginOn is begin on a machine. The project and its lead work on the machine "desk".
func (f *treeFixture) beginOn(step, agent, machine string) (start workflow.StepStart, reason string) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error {
		service := workflow.NewService(f.db)
		list, err := workflow.Waiting(ctx, tx, "")
		if err != nil {
			return err
		}
		for _, w := range list {
			id, attempt, _ := w.StepOf()
			if id != step {
				continue
			}
			if start, err = workflow.PrepareStep(ctx, tx, w); err != nil {
				return err
			}
			full, err := service.Room(ctx, tx, w.RunID, w.Place, "", machine != "desk")
			if reason = full.Reason; err != nil || reason != "" {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO agents (id, name, holds_folder, project_id, machine_id, start_id, started_by_agent_id, branch, created_at)
VALUES ($1, $1, true, 'project', $3, 'start', 'lead', $2, transaction_timestamp())`, agent, "branch-of-"+agent, machine); err != nil {
				return err
			}
			if reason, err = service.Reserve(ctx, tx, w.RunID, w.Place, agent, machine != "desk"); err != nil || reason != "" {
				return fmt.Errorf("%s, %w", reason, err)
			}
			if _, err := service.Assign(ctx, tx, w.RunID, agent, w.Place, id, attempt); err != nil {
				return err
			}
			return service.EndWaiting(ctx, tx, w, "started", "", agent)
		}
		return fmt.Errorf("the step %s does not wait", step)
	})
	return start, reason
}

// attempt runs a write and returns the error of its own code, which the store does not pass on.
func (f *treeFixture) attempt(run func(context.Context, *store.Tx) error) error {
	var own error
	err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		own = run(ctx, tx)
		return own
	})
	if own != nil {
		return own
	}
	return err
}

func (f *treeFixture) write(run func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.attempt(run); err != nil {
		f.t.Fatal(err)
	}
}

func (f *treeFixture) result(agent, text string) error {
	return f.attempt(func(ctx context.Context, tx *store.Tx) error {
		_, err := workflow.NewService(f.db).ReturnResult(ctx, tx, agent, &linkv1.ReturnResultRequest{Result: text})
		return err
	})
}

// refusedFor checks that a call was refused for the reason that the sentence names.
func refusedFor(t *testing.T, what string, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s was answered with %v, want %q.", what, err, want)
	}
}

// returns has an agent finish its step. The agent ends, and with it its place.
func (f *treeFixture) returns(agent, text string) {
	f.t.Helper()
	if err := f.result(agent, text); err != nil {
		f.t.Fatalf("The result of %s was refused: %v", agent, err)
	}
	workflowtest.Exec(f.t, f.db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = $1", agent)
}

func (f *treeFixture) profile(id string, tools []string, permissions ...string) {
	f.t.Helper()
	f.keys++
	req := connect.NewRequest(&webv1.SaveDefinitionRequest{Ref: globalAgent(id), Definition: &webv1.SaveDefinitionRequest_Profile{
		Profile: &webv1.AgentProfile{Id: id, Name: id, Purpose: "Works", Prompt: "Work.", Tools: tools, Permissions: permissions}}})
	req.Header().Set("Lgtm-Request-Key", fmt.Sprint("key-", f.keys))
	if _, err := f.page.SaveDefinition(f.t.Context(), req); err != nil {
		f.t.Fatal(err)
	}
}

func (f *treeFixture) view() *webv1.WorkflowRun {
	f.t.Helper()
	var run *webv1.WorkflowRun
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) (err error) {
		run, _, err = workflow.RunView(workflow.NewService(f.db), ctx, tx, "project")
		return err
	}); err != nil {
		f.t.Fatal(err)
	}
	return run
}

func at(run *webv1.WorkflowRun, step string) *webv1.WorkflowRunStep {
	for _, s := range run.GetSteps() {
		if s.GetId() == step {
			return s
		}
	}
	return nil
}

func (f *treeFixture) count(query string) (n int) {
	f.t.Helper()
	f.write(func(ctx context.Context, tx *store.Tx) error { return tx.QueryRow(ctx, query).Scan(&n) })
	return n
}

func (f *treeFixture) decide(d webv1.DefinitionDecision, ref *webv1.DefinitionRef, version uint32) {
	f.t.Helper()
	f.keys++
	req := connect.NewRequest(&webv1.DecideDefinitionRequest{Ref: ref, Version: version, Decision: d})
	req.Header().Set("Lgtm-Request-Key", fmt.Sprint("key-", f.keys))
	if _, err := f.page.DecideDefinition(f.t.Context(), req); err != nil {
		f.t.Fatal(err)
	}
}

// retry begins a step of the top run again, as the owner does.
func (f *treeFixture) retry(step string, attempt uint32) {
	f.t.Helper()
	f.keys++
	req := connect.NewRequest(&webv1.RetryStepRequest{RunId: f.view().GetId(), StepId: step, Attempt: attempt})
	req.Header().Set("Lgtm-Request-Key", fmt.Sprint("key-", f.keys))
	if _, err := f.page.RetryStep(f.t.Context(), req); err != nil {
		f.t.Fatal(err)
	}
}

func globalWorkflow(id string) *webv1.DefinitionRef {
	return &webv1.DefinitionRef{Kind: webv1.DefinitionKind_DEFINITION_KIND_WORKFLOW, Scope: webv1.DefinitionScope_DEFINITION_SCOPE_GLOBAL, Id: id}
}

// A step starts a workflow and waits for it without a place, so one place does the whole tree. The started
// workflow knows what the step asks and what came before, goes on from the same branch, and gives its
// result and its branch to the step that follows. A second level works the same way.
func TestStepStartsAWorkflow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build"), starts("deep", "deepest", "build")))
		workflowtest.Save(t, db, builds("deepest", 9, works("polish")))
		workflowtest.Save(t, db, builds("outer", 1, works("draft"), starts("make", "inner", "draft"), works("end", "make")))
		f.open("outer")
		workflowtest.Exec(t, db, "UPDATE agents SET branch = 'branch-of-lead'")
		f.returns("lead", "The draft.")

		run := f.view()
		if make := at(run, "make"); make.GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_WORKING || make.GetWorkflowName() != "Inner" || make.GetAgentId() != "" ||
			at(make.GetRun(), "build").GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_QUEUED || make.GetWaitsFor() == "" {
			t.Fatalf("The step that starts a workflow is shown as %v.", make)
		}
		if end := at(run, "end"); end.GetWaitsFor() != "The step Start make." {
			t.Errorf("The last step waits for %q.", end.GetWaitsFor())
		}
		start, _ := f.begin("build", "one")
		for _, want := range []string{"Reach the goal.", "Do build.", "Hand over make.", "The draft."} {
			if !strings.Contains(start.Message, want) {
				t.Errorf("The first message of the started workflow lacks %q:\n%s", want, start.Message)
			}
		}
		if start.Branch != "branch-of-lead" {
			t.Errorf("The started workflow goes on from the branch %q.", start.Branch)
		}
		f.returns("one", "The build.")
		if start, reason := f.begin("polish", "two"); reason != "" || start.Branch != "branch-of-one" || !strings.Contains(start.Message, "The build.") {
			t.Fatalf("The second level began with %q, %q and\n%s", reason, start.Branch, start.Message)
		}
		f.returns("two", "The polish.")
		if start, reason := f.begin("end", "three"); reason != "" || start.Branch != "branch-of-two" || !strings.Contains(start.Message, "The polish.") {
			t.Fatalf("The step after the workflow began with %q, %q and\n%s", reason, start.Branch, start.Message)
		}
		f.returns("three", "The end.")
		if run := f.view(); run.GetState() != webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED || at(run, "make").GetResult() != "The polish." {
			t.Fatalf("The run ended as %v.", run)
		}
		if n := f.count("SELECT count(*) FROM workflow_runs WHERE state <> 'finished'"); n != 0 {
			t.Errorf("%d runs are not finished.", n)
		}
	})
}

// The first step can start a workflow too. The project's lead then does the first step of that one, and
// its result goes up like any other.
func TestFirstStepStartsAWorkflow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("deepest", 9, works("polish")))
		workflowtest.Save(t, db, builds("inner", 9, starts("deep", "deepest"), works("build", "deep")))
		workflowtest.Save(t, db, builds("outer", 1, starts("make", "inner"), works("end", "make")))
		opening := f.open("outer")
		for _, want := range []string{"Do polish.", "Hand over deep.", "Hand over make."} {
			if !strings.Contains(opening, want) {
				t.Errorf("The opening of the lead lacks %q:\n%s", want, opening)
			}
		}
		if deep := at(at(f.view(), "make").GetRun(), "deep"); at(deep.GetRun(), "polish").GetAgentId() != "lead" {
			t.Fatalf("The lead does not do the first step of the lowest workflow: %v", deep)
		}
		f.returns("lead", "The polish.")
		if _, reason := f.begin("build", "one"); reason != "" {
			t.Fatal(reason)
		}
		f.returns("one", "The build.")
		if start, _ := f.begin("end", "two"); !strings.Contains(start.Message, "The build.") {
			t.Fatalf("The last step began with\n%s", start.Message)
		}
	})
}

// One attempt of a step has one run. When the owner begins the step again, the earlier run ends, its agent
// has no authority and its late result changes nothing.
func TestLateResultOfAnEarlierAttempt(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		workflowtest.Save(t, db, builds("outer", 9, works("draft"), starts("make", "inner", "draft")))
		f.open("outer")
		f.returns("lead", "The draft.")
		refusedFor(t, "A repeated result", f.result("lead", "The draft."), "This attempt of the step is over.")
		const children = "SELECT count(*) FROM workflow_runs WHERE parent_step_id = 'make'"
		f.write(func(ctx context.Context, tx *store.Tx) error {
			return workflow.NewService(db).StartAgain(ctx, tx, "project", "make")
		})
		if n := f.count(children); n != 1 {
			t.Fatalf("One attempt has %d runs.", n)
		}
		if err := db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO workflow_runs (id, project_id, number, root_run_id, parent_run_id, parent_step_id, parent_attempt, parent_request, workflow_id,
workflow_scope, workflow_repository_id, workflow_version, workflow_sha256, state, started_at)
SELECT 'twin', project_id, number, root_run_id, parent_run_id, parent_step_id, parent_attempt, parent_request, workflow_id,
workflow_scope, workflow_repository_id, workflow_version, workflow_sha256, state, started_at FROM workflow_runs WHERE parent_run_id IS NOT NULL`)
			return err
		}); err == nil {
			t.Error("One request of a step made two runs.")
		}
		f.begin("build", "one")
		again := func(want bool) {
			t.Helper()
			run := f.view()
			if at(run, "make").GetCanStartAgain() != want {
				t.Fatalf("The owner can begin the step again: %t, want %t.", !want, want)
			}
			if want {
				f.retry("make", at(run, "make").GetAttempt())
			}
		}
		again(false)
		// The agent ended without a result, so nothing below goes on without the owner.
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped' WHERE id = 'one'")
		if make := at(f.view(), "make"); make.GetResolver() == "" || !strings.Contains(make.GetWaitsFor(), "The step Work build of the workflow Inner.") {
			t.Errorf("The step does not say what stands still below: %q, %q.", make.GetWaitsFor(), make.GetResolver())
		}
		again(true)
		if n := f.count(children); n != 2 {
			t.Fatalf("Two attempts have %d runs.", n)
		}
		// The machine was away: the old agent goes on and sends its result now.
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'working' WHERE id = 'one'")
		refusedFor(t, "The late result of the earlier attempt", f.result("one", "Late."), "has ended.")
		var ended []string
		f.write(func(ctx context.Context, tx *store.Tx) (err error) {
			ended, err = workflow.RevokedAgents(ctx, tx)
			return err
		})
		if strings.Join(ended, " ") != "one" {
			t.Errorf("The agents %q are stopped, want the one of the earlier attempt.", ended)
		}
		f.begin("build", "two")
		f.returns("two", "In time.")
		if run := f.view(); run.GetState() != webv1.WorkflowRunState_WORKFLOW_RUN_STATE_FINISHED || at(run, "make").GetResult() != "In time." {
			t.Fatalf("The run is %v.", run)
		}
	})
}

// Two started workflows need the last place of the run above them. One gets it, and the other one waits
// until it is free. Tests, actions and jobs on other machines count in the same way, once each, and a place
// comes back when the work is over, whatever happened to the messages about it.
func TestLimitsHoldOverTheTree(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		workflowtest.Save(t, db, builds("other", 9, works("check")))
		outer := builds("outer", 2, works("draft"), starts("left", "inner", "draft"), starts("right", "other", "draft"))
		outer.TestLimit, outer.ActionLimit, outer.RunnerRequestLimit = 1, 1, 1
		workflowtest.Save(t, db, outer)
		f.open("outer")
		f.returns("lead", "The draft.")
		workflowtest.Exec(t, db, "UPDATE workflow_run_limits SET amount = 1 WHERE resource = 'agent' AND place = '' AND run_id = (SELECT id FROM workflow_runs WHERE parent_run_id IS NULL)")
		f.begin("build", "one")
		if _, reason := f.begin("check", "two"); reason != "The run above this run has 1 agent, which is its limit." {
			t.Fatalf("The last place was given twice: %q", reason)
		}
		workflowtest.Exec(t, db, "UPDATE workflow_run_limits SET amount = 2 WHERE resource = 'agent' AND place = ''")
		if _, reason := f.begin("check", "two"); reason != "" {
			t.Fatal(reason)
		}

		room := func(resource, holder, agent string) (reason string) {
			t.Helper()
			asked := f.asked(agent, false)
			f.write(func(ctx context.Context, tx *store.Tx) (err error) {
				service, work := workflow.NewService(db), workflow.Work{Resource: resource, Holder: holder, Asked: asked}
				if reason, err = service.RoomForWork(ctx, tx, work); err != nil || reason != "" {
					return err
				}
				return service.HoldWork(ctx, tx, work)
			})
			return reason
		}
		for _, c := range []struct{ resource, begin, end, many string }{
			{workflow.ResourceTest, "INSERT INTO test_runs (id) VALUES ('work-1'), ('work-2')", "UPDATE test_runs SET finished_at = transaction_timestamp() WHERE id = 'work-1'", "1 test run"},
			{workflow.ResourceAction, "INSERT INTO action_runs (id, state) VALUES ('work-1', 1), ('work-2', 1)", "UPDATE action_runs SET state = 3 WHERE id = 'work-1'", "1 action run"},
			{workflow.ResourceRequest, "INSERT INTO test_jobs (id, state) VALUES ('work-1', 'sent'), ('work-2', 'sent')", "UPDATE test_jobs SET state = 'stopped' WHERE id = 'work-1'", "1 agent or job on other machines"},
		} {
			workflowtest.Exec(t, db, c.begin)
			for range 2 {
				if reason := room(c.resource, "work-1", "one"); reason != "" {
					t.Fatalf("The first %s got no place: %s", c.resource, reason)
				}
			}
			if n := f.count("SELECT count(*) FROM workflow_reservations WHERE holder = 'work-1' AND released_at IS NULL"); n != 1 {
				t.Errorf("One %s holds %d places.", c.resource, n)
			}
			if reason := room(c.resource, "work-2", "two"); reason != "The run above this run has "+c.many+", which is its limit." {
				t.Errorf("The second %s heard %q.", c.resource, reason)
			}
			if limits := f.view().GetLimits(); len(limits) != 3 {
				t.Errorf("The run shows the limits %v.", limits)
			}
			workflowtest.Exec(t, db, c.end)
			if reason := room(c.resource, "work-2", "two"); reason != "" {
				t.Errorf("The place of the ended %s did not come back: %s", c.resource, reason)
			}
		}
		// An agent on another machine takes a place of that kind too, also when it starts again.
		workflowtest.Exec(t, db, "UPDATE test_jobs SET state = 'stopped'")
		workflowtest.Exec(t, db, "UPDATE agents SET machine_id = 'laptop'")
		again := func(agent string) error {
			return f.attempt(func(ctx context.Context, tx *store.Tx) error {
				return workflow.NewService(db).KeepPlace(ctx, tx, agent)
			})
		}
		for range 2 {
			if err := again("one"); err != nil {
				t.Fatal(err)
			}
		}
		const remote = "The run above this run has 1 agent or job on other machines, which is its limit."
		refusedFor(t, "The second agent on another machine", again("two"), remote)
		if reason := room(workflow.ResourceRequest, "work-2", "two"); reason != remote {
			t.Errorf("A job beside the agent on another machine heard %q.", reason)
		}
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'one'")
		if err := again("two"); err != nil {
			t.Errorf("The place of the ended agent did not come back: %v", err)
		}
	})
}

// Work that no machine has yet ends with the attempt that asked for it, also when the refusal came in a run
// above. Work of an accepted step goes on, and so does work that a machine already has. A run that was
// stopped keeps neither.
func TestWorkOfARefusedAttemptIsUseless(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		workflowtest.Save(t, db, builds("outer", 9, works("draft"), starts("make", "inner", "draft"), &webv1.WorkflowStep{Id: "accept", Name: "Accept", Decision: true, After: []string{"make"}}))
		f.open("outer")
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO agents (id, name, holds_folder, project_id, machine_id, started_by_agent_id) VALUES ('helper', 'Helper', true, 'project', 'desk', 'lead')"); err != nil {
				return err
			}
			a, err := workflow.ReadAssignment(ctx, tx, "lead")
			if err == nil {
				_, err = workflow.NewService(db).Assign(ctx, tx, a.RunID, "helper", "main", "", 0)
			}
			return err
		})
		check := func(what, agent, waiting, sent string) {
			t.Helper()
			asked := f.asked(agent, false)
			f.write(func(ctx context.Context, tx *store.Tx) error {
				for begun, want := range map[bool]string{false: waiting, true: sent} {
					asked.Sent = begun
					last, err := workflow.NewService(db).StillUseless(ctx, tx, asked)
					if err != nil {
						return err
					}
					if first, err := workflow.Useless(ctx, tx, asked); err != nil || first != last || (want == "") != (last == "") || !strings.Contains(last, want) {
						t.Errorf("%s: the work of %s, sent %t, was answered with %q and %q, %v.", what, agent, begun, first, last, err)
					}
				}
				return nil
			})
		}
		const refused, stopped = "was refused or began again", "was stopped"
		check("The step works", "lead", "", "")
		f.returns("lead", "The draft.")
		check("The step is accepted", "lead", "", "")
		check("The step of its lead is accepted", "helper", "", "")
		f.begin("build", "one")
		f.returns("one", "The work.")
		check("The run below finished", "one", "", "")
		f.keys++
		req := connect.NewRequest(&webv1.DecideStepRequest{RunId: f.view().GetId(), StepId: "accept", Attempt: 1, Reason: "Again."})
		req.Header().Set("Lgtm-Request-Key", fmt.Sprint("key-", f.keys))
		if _, err := f.page.DecideStep(t.Context(), req); err != nil {
			t.Fatal(err)
		}
		check("The step above was refused", "one", refused, "")
		check("The step before it still counts", "helper", "", "")
		workflowtest.Exec(t, db, "UPDATE workflow_run_steps SET state = 'failed' WHERE step_id = 'draft'")
		check("The step of its lead was refused", "helper", refused, "")
		workflowtest.Exec(t, db, "UPDATE workflow_runs SET state = 'stopped'")
		check("The run was stopped", "lead", stopped, stopped)
	})
}

// An agent holds its places until it stopped on its machine. The end of its step does not give them back, and
// neither does the end of the step of the agent that started it. An agent of a step that is over needs
// a place again when the owner starts it again, and a full run refuses that. An agent that has its place
// already is never refused.
func TestPlacesStayUntilTheAgentStopped(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		outer := builds("outer", 3, works("draft"), starts("make", "inner", "draft"))
		outer.RunnerRequestLimit = 1
		workflowtest.Save(t, db, outer)
		f.open("outer")
		service := workflow.NewService(db)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			a, err := workflow.ReadAssignment(ctx, tx, "lead")
			if err != nil {
				return err
			}
			if _, err := service.Reserve(ctx, tx, a.RunID, "main", "helper", true); err != nil {
				return err
			}
			if _, err := service.Assign(ctx, tx, a.RunID, "helper", "main", "", 0); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "INSERT INTO agents (id, name, holds_folder, project_id, machine_id, start_id, started_by_agent_id) VALUES ('helper', 'Helper', true, 'project', 'laptop', 'start', 'lead')")
			return err
		})
		if err := f.result("lead", "The draft."); err != nil {
			t.Fatal(err)
		}
		held := func(what string, want int) {
			t.Helper()
			if err := service.Release(t.Context()); err != nil {
				t.Fatal(err)
			}
			if n := f.count("SELECT count(*) FROM workflow_reservations WHERE released_at IS NULL"); n != want {
				t.Errorf("%s: %d places are held, want %d.", what, n, want)
			}
		}
		held("The step is over", 3)
		const remote = "The run above this run has 1 agent or job on other machines, which is its limit."
		if _, reason := f.beginOn("build", "one", "laptop"); reason != remote {
			t.Fatalf("The next agent on another machine heard %q.", reason)
		}
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'helper'")
		held("The helper stopped", 1)
		if _, reason := f.beginOn("build", "one", "laptop"); reason != "" {
			t.Fatal(reason)
		}
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'lead'")
		held("The lead stopped", 2)
		// The machine restarts under the agent, and Studio starts it again by itself.
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'failed', holds_folder = false, resume_mark = 'with_turn' WHERE id = 'one'")
		held("The agent waits for its automatic resume", 2)
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'working', holds_folder = true, resume_mark = NULL WHERE id = 'one'")
		workflowtest.Exec(t, db, "UPDATE workflow_run_limits SET amount = 1 WHERE resource = 'agent'")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'starting', holds_folder = true WHERE id = 'lead'")
		again := func(agent string) error {
			return f.attempt(func(ctx context.Context, tx *store.Tx) error { return service.KeepPlace(ctx, tx, agent) })
		}
		refusedFor(t, "The lead of the finished step", again("lead"), "The run has 1 agent, which is its limit.")
		held("The lead was refused", 2)
		if err := again("one"); err != nil {
			t.Errorf("The agent that holds its place was refused: %v", err)
		}
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'one'")
		if err := again("lead"); err != nil {
			t.Fatalf("The lead was refused with a free place: %v", err)
		}
		held("The owner started the lead again", 1)
	})
}

// The run below finished, and a later step of the run above has its only place. The owner starts the agent of
// the finished run again. The run above is open, so the start needs a place of it like every other one. The
// server does not end the agent when it is idle, because the owner can be typing in its terminal, and the next
// step waits with the reason. After the end of the top run nothing limits the agent.
func TestAgentOfAFinishedRunNeedsAPlaceAbove(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		workflowtest.Save(t, db, builds("outer", 1, starts("make", "inner"), works("more", "make"), works("last", "more")))
		f.open("outer")
		f.returns("lead", "The work.")
		service := workflow.NewService(db)
		again := func() error {
			return f.attempt(func(ctx context.Context, tx *store.Tx) error { return service.KeepPlace(ctx, tx, "lead") })
		}
		held := func(what string, want int) {
			t.Helper()
			if n := f.count("SELECT count(*) FROM workflow_reservations WHERE released_at IS NULL"); n != want {
				t.Errorf("%s: %d places are held, want %d.", what, n, want)
			}
		}
		ended := func(what string, want bool) {
			t.Helper()
			f.write(func(ctx context.Context, tx *store.Tx) error {
				list, err := workflow.Finished(ctx, tx, "", "", "")
				if err == nil && slices.Contains(list, "lead") != want {
					t.Errorf("%s: the server ends the agents %q.", what, list)
				}
				return err
			})
		}
		workflowtest.Exec(t, db, "UPDATE projects SET lead_agent_id = 'two'")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'lead'")
		if _, reason := f.begin("more", "two"); reason != "" {
			t.Fatal(reason)
		}
		if n := f.count("SELECT count(*) FROM workflow_runs WHERE state = 'finished'"); n != 1 {
			t.Fatalf("%d runs finished, want the one below.", n)
		}
		refusedFor(t, "The agent of the finished run", again(), "The run above this run has 1 agent, which is its limit.")
		held("The agent was refused", 1)

		f.returns("two", "More work.")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'two'")
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'idle', holds_folder = true, created_at = $1 WHERE id = 'lead'", time.Now().Add(time.Minute))
		if err := again(); err != nil {
			t.Fatalf("The agent was refused with a free place: %v", err)
		}
		held("The owner started the agent again", 1)
		if n := f.count("SELECT count(*) FROM workflow_run_steps WHERE step_id = 'build' AND state = 'done'"); n != 1 {
			t.Error("The step of the finished run changed.")
		}
		ended("The run above goes on", false)
		f.write(func(ctx context.Context, tx *store.Tx) error {
			var top string
			if err := tx.QueryRow(ctx, "SELECT id FROM workflow_runs WHERE parent_run_id IS NULL").Scan(&top); err != nil {
				return err
			}
			list, err := workflow.Finished(ctx, tx, top, "desk", "")
			if err == nil && slices.Contains(list, "lead") {
				t.Errorf("A start that needs a place ends the agents %q.", list)
			}
			return err
		})
		if _, reason := f.begin("last", "three"); reason != "The run has 1 agent, which is its limit." {
			t.Errorf("The next step waits for %q.", reason)
		}

		workflowtest.Exec(t, db, "UPDATE workflow_runs SET state = 'stopped', ended_at = started_at WHERE parent_run_id IS NULL")
		workflowtest.Exec(t, db, "UPDATE agents SET holds_folder = id = 'two'")
		if err := again(); err != nil {
			t.Errorf("The agent was refused after the end of the top run: %v", err)
		}
		ended("The top run ended before the start", false)
	})
}

// A check of one tree of runs reads and writes only that tree. It does not wait for a write that holds the
// ended work of another tree, and it leaves that work to the sweep.
func TestCheckOfOneTreeLeavesOtherTrees(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("one", 9, works("a")))
		f.open("one")
		service := workflow.NewService(db)
		var own, other string
		f.write(func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "INSERT INTO projects (id, repository_id, machine_id, name) VALUES ('second', 'repository', 'desk', 'Second')"); err != nil {
				return err
			}
			if err := service.OpenRun(ctx, tx, "second", "one"); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "SELECT id FROM workflow_runs WHERE project_id = 'project'").Scan(&own); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "SELECT id FROM workflow_runs WHERE project_id = 'second'").Scan(&other); err != nil {
				return err
			}
			for holder, run := range map[string]string{"ended-here": own, "ended-there": other} {
				if _, err := tx.Exec(ctx, "INSERT INTO agents (id, name, holds_folder) VALUES ($1, $1, true)", holder); err != nil {
					return err
				}
				if _, err := service.Reserve(ctx, tx, run, "main", holder, true); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, "UPDATE agents SET holds_folder = false WHERE id <> 'lead'")
			return err
		})
		check := func(ctx context.Context) error {
			return db.Write(ctx, func(ctx context.Context, tx *store.Tx) error {
				_, err := service.Room(ctx, tx, own, "main", "", false)
				return err
			})
		}
		if strings.HasSuffix(t.Name(), "/PostgreSQL") {
			f.write(func(ctx context.Context, tx *store.Tx) error {
				var id string
				if err := tx.QueryRow(ctx, "SELECT holder FROM workflow_reservations WHERE holder = 'ended-there' AND resource = 'agent' FOR UPDATE").Scan(&id); err != nil {
					return err
				}
				limit, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				if err := check(limit); err != nil {
					t.Errorf("The check of one tree waited for another tree: %v", err)
				}
				return nil
			})
		} else if err := check(t.Context()); err != nil {
			t.Fatal(err)
		}
		const open = "SELECT count(*) FROM workflow_reservations WHERE released_at IS NULL AND holder = "
		if here, there := f.count(open+"'ended-here'"), f.count(open+"'ended-there'"); here != 0 || there != 2 {
			t.Errorf("After the check %d ended places are held here and %d in the other tree.", here, there)
		}
		if err := service.Release(t.Context()); err != nil {
			t.Fatal(err)
		}
		if there := f.count(open + "'ended-there'"); there != 0 {
			t.Errorf("The sweep left %d ended places.", there)
		}
	})
}

// The owner revokes the workflow above. The agent below has another workflow and the same profile, and it
// loses its work all the same: the page counts it before, its calls are refused, it is stopped with its
// files, and what waits is cancelled.
func TestRevocationReachesTheRunsBelow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("deepest", 9, works("polish")))
		workflowtest.Save(t, db, builds("inner", 9, starts("deep", "deepest"), works("build", "deep")))
		workflowtest.Save(t, db, builds("outer", 9, works("draft"), starts("make", "inner", "draft")))
		f.open("outer")
		f.returns("lead", "The draft.")
		f.begin("polish", "one")
		reply, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: globalWorkflow("outer")}))
		if err != nil || reply.Msg.GetVersions()[0].GetRunningAgents() != 1 {
			t.Fatalf("The page counts %d agents that would stop, %v.", reply.Msg.GetVersions()[0].GetRunningAgents(), err)
		}
		f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, globalWorkflow("outer"), 1)
		refusedFor(t, "The agent below", f.result("one", "Too late."), "revoked version 1 of the workflow Outer")
		if n := f.count("SELECT count(*) FROM workflow_queued_starts WHERE state = 'waiting'"); n != 0 {
			t.Errorf("%d starts still wait.", n)
		}
		if n := f.count("SELECT count(*) FROM workflow_runs WHERE state = 'open' AND parent_run_id IS NOT NULL"); n != 0 {
			t.Errorf("%d runs below are open.", n)
		}
		f.write(func(ctx context.Context, tx *store.Tx) error {
			list, err := workflow.RevokedAgents(ctx, tx)
			if err == nil && strings.Join(list, " ") != "one" {
				t.Errorf("The agents %q are stopped.", list)
			}
			return err
		})
		// The step of the agent was over, so a stop that its runner may refuse is on its way. The revocation
		// still selects the agent. A stop that nobody can refuse is enough.
		workflowtest.Exec(t, db, "INSERT INTO agent_stop_intents (agent_id, start_id, owner_requested_by, keep_checkout) SELECT id, start_id, 'finished', true FROM agents WHERE id = 'one'")
		for _, c := range []struct{ by, want string }{{"finished", "one"}, {"owner", ""}} {
			workflowtest.Exec(t, db, "UPDATE agent_stop_intents SET owner_requested_by = '"+c.by+"'")
			f.write(func(ctx context.Context, tx *store.Tx) error {
				list, err := workflow.RevokedAgents(ctx, tx)
				if err == nil && strings.Join(list, " ") != c.want {
					t.Errorf("With a stop by %q the revocation stops the agents %q, want %q.", c.by, list, c.want)
				}
				return err
			})
		}
		if make := at(f.view(), "make"); make.GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED || !strings.Contains(make.GetWaitsFor(), "revoked version 1 of the workflow Outer") ||
			make.GetResolver() == "" {
			t.Errorf("The step above says %q to %q.", make.GetWaitsFor(), make.GetResolver())
		}
	})
}

// The runs below rest on every profile that a run above keeps. The owner revokes one that no agent below
// uses itself: all runs below end in the same write, and the step says why. It begins again with what is
// left. A profile that no run above keeps changes nothing.
func TestRevokedProfileAboveEndsTheRunsBelow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		grants := []string{"repository.read", "repository.write", "result.return", "tests.run"}
		f.profile("tester", []string{"return_result", "run_tests"}, grants...)
		f.profile("granter", []string{"return_result", "run_tests"}, grants...)
		f.profile("stranger", []string{"return_result", "run_tests"}, grants...)
		deepest := builds("deepest", 9, works("polish"), works("wait", "polish"))
		deepest.Agents[0].Profile = "tester"
		workflowtest.Save(t, db, deepest)
		inner := builds("inner", 9, starts("deep", "deepest"))
		inner.Agents[0].Profile = "tester"
		workflowtest.Save(t, db, inner)
		outer := builds("outer", 9, works("draft"), starts("make", "inner", "draft"), works("beside", "draft"))
		// No step above uses this place. Its profile alone lets the runs below run tests.
		outer.Agents = append(outer.Agents, &webv1.WorkflowAgent{Id: "tests", Profile: "granter", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_TESTS,
			WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND})
		workflowtest.Save(t, db, outer)
		f.open("outer")
		f.returns("lead", "The draft.")
		f.begin("polish", "one")
		tests := func(agent string) error {
			return f.attempt(func(ctx context.Context, tx *store.Tx) error {
				return workflow.Authorize(ctx, tx, &linkv1.CallToolRequest{AgentId: agent, Tool: &linkv1.CallToolRequest_RunTests{RunTests: &linkv1.RunTestsRequest{}}})
			})
		}
		stopped := func() (list []string) {
			f.write(func(ctx context.Context, tx *store.Tx) (err error) {
				list, err = workflow.RevokedAgents(ctx, tx)
				return err
			})
			return list
		}
		counts := func(profile string, want uint32) {
			t.Helper()
			reply, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: globalAgent(profile)}))
			if err != nil {
				t.Fatal(err)
			}
			if n := reply.Msg.GetVersions()[0].GetRunningAgents(); n != want {
				t.Fatalf("The page of the profile %s counts %d agents that would stop, want %d.", profile, n, want)
			}
		}
		counts("stranger", 0)
		f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, globalAgent("stranger"), 1)
		if err := tests("one"); err != nil || len(stopped()) != 0 {
			t.Fatalf("A profile of no run above stopped the agent below: %v.", err)
		}
		counts("granter", 1)
		f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, globalAgent("granter"), 1)
		if tests("one") == nil || f.result("one", "Too late.") == nil {
			t.Fatal("The agent below still acts.")
		}
		if list := stopped(); strings.Join(list, " ") != "one" {
			t.Errorf("The agents %q are stopped.", list)
		}
		if n := f.count("SELECT count(*) FROM workflow_runs WHERE state = 'open'"); n != 1 {
			t.Errorf("%d runs are open, want the top one.", n)
		}
		// The start beside belongs to the run above, whose own profile stays.
		if n := f.count("SELECT count(*) FROM workflow_queued_starts WHERE state = 'waiting'"); n != 1 {
			t.Errorf("%d starts wait, want the one of the run above.", n)
		}
		make := at(f.view(), "make")
		if make.GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED || !strings.Contains(make.GetWaitsFor(), "revoked version 1 of the profile granter") ||
			make.GetResolver() != "the owner" || !make.GetCanStartAgain() {
			t.Fatalf("The step above is %v.", make)
		}
		workflowtest.Exec(t, db, "UPDATE agents SET state = 'stopped', holds_folder = false WHERE id = 'one'")
		f.retry("make", 1)
		if _, reason := f.begin("polish", "two"); reason != "" {
			t.Fatalf("The step did not begin again: %s", reason)
		}
		if err := tests("two"); err == nil || !strings.Contains(err.Error(), "no agent of the workflow above has") {
			t.Errorf("The new run kept the permission of the revoked profile: %v", err)
		}
		if list := stopped(); len(list) != 0 {
			t.Errorf("The agents %q of the new run are stopped.", list)
		}
	})
}

// Two runs below finished while their agents still have work on the way. The owner revokes a definition of a
// run above, of any state: the work of both ends with the reason, also what a machine has, and an agent that
// still works is stopped. A run that began after the revocation has nothing from that version, so its work
// goes on. A definition that no run above keeps changes nothing.
func TestRevocationAboveAFinishedRun(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		ref  *webv1.DefinitionRef
		says string
	}{
		"a profile of the top run":       {globalAgent("granter"), "revoked version 1 of the profile granter"},
		"the workflow of the top run":    {globalWorkflow("outer"), "revoked version 1 of the workflow Outer"},
		"a profile of a finished run":    {globalAgent("middle"), "revoked version 1 of the profile middle"},
		"the workflow of a finished run": {globalWorkflow("inner"), "revoked version 1 of the workflow Inner"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			onBothDatabases(t, func(t *testing.T, db *store.Store) {
				f := newTreeFixture(t, db)
				for _, profile := range []string{"granter", "middle", "stranger"} {
					f.profile(profile, []string{"return_result"}, "repository.read", "repository.write", "result.return")
				}
				place := func(w *webv1.Workflow, profile string) *webv1.Workflow {
					w.Agents = append(w.Agents, &webv1.WorkflowAgent{Id: "idle", Profile: profile, Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_BUILD,
						WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND})
					return w
				}
				workflowtest.Save(t, db, builds("deepest", 9, works("polish")))
				workflowtest.Save(t, db, place(builds("inner", 9, starts("deep", "deepest")), "middle"))
				workflowtest.Save(t, db, place(builds("outer", 9, works("draft"), starts("make", "inner", "draft"), works("after", "make")), "granter"))
				f.open("outer")
				f.returns("lead", "The draft.")
				f.begin("polish", "one")
				if err := f.result("one", "The work."); err != nil {
					t.Fatal(err)
				}
				if n := f.count("SELECT count(*) FROM workflow_runs WHERE state = 'finished'"); n != 2 {
					t.Fatalf("%d runs finished, want the two below.", n)
				}
				check := func(what, want string) {
					t.Helper()
					asked := f.asked("one", false)
					f.write(func(ctx context.Context, tx *store.Tx) error {
						for _, sent := range []bool{false, true} {
							asked.Sent = sent
							last, err := workflow.NewService(db).StillUseless(ctx, tx, asked)
							if err != nil {
								return err
							}
							if first, err := workflow.Useless(ctx, tx, asked); err != nil || first != last || (want == "") != (last == "") || !strings.Contains(last, want) {
								t.Errorf("%s: the work, sent %t, was answered with %q and %q, %v.", what, sent, first, last, err)
							}
						}
						list, err := workflow.RevokedAgents(ctx, tx)
						if stopped := slices.Contains(list, "one"); err == nil && stopped != (want != "") {
							t.Errorf("%s: the agents %q are stopped.", what, list)
						}
						return err
					})
				}
				f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, globalAgent("stranger"), 1)
				check("Another profile was revoked", "")
				f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, c.ref, 1)
				check("A definition above was revoked", c.says)
				if c.ref.GetKind() == webv1.DefinitionKind_DEFINITION_KIND_AGENT {
					workflowtest.Exec(t, db, "UPDATE definitions SET revoked_at = (SELECT min(started_at) FROM workflow_runs) WHERE id = $1", c.ref.GetId())
					workflowtest.Exec(t, db, "UPDATE workflow_runs SET started_at = $1 WHERE parent_run_id IS NOT NULL", time.Now())
					check("The run below began after the revocation", "")
				}
			})
		})
	}
}

// The owner revokes the workflow below. Its run ends, and the step above names the workflow and the owner.
func TestRevocationOfAStartedWorkflow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		workflowtest.Save(t, db, builds("outer", 9, works("draft"), starts("make", "inner", "draft")))
		f.open("outer")
		f.returns("lead", "The draft.")
		f.begin("build", "one")
		f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, globalWorkflow("inner"), 1)
		make := at(f.view(), "make")
		if make.GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED || !strings.Contains(make.GetWaitsFor(), "revoked version 1 of the workflow Inner") || make.GetCanStartAgain() {
			t.Fatalf("The step above is %v.", make)
		}
		workflowtest.Save(t, db, builds("inner", 9, works("build")))
		if !at(f.view(), "make").GetCanStartAgain() {
			t.Fatal("The owner cannot begin the step again with the new version.")
		}
	})
}

// A started workflow has at most the permissions of the profiles of the workflow above. A step that needs
// another one says so before it begins, with the name of the step and of the permission.
func TestStartedWorkflowNarrowsPermissions(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		f.profile("tester", []string{"return_result", "run_tests"}, "repository.read", "result.return", "tests.run")
		inner := builds("inner", 9, works("build"))
		inner.Agents[0].Profile = "tester"
		inner.Steps[0].Requires = []*webv1.WorkflowRequirement{{Action: "run_tests"}}
		workflowtest.Save(t, db, inner)
		workflowtest.Save(t, db, builds("outer", 9, works("draft"), starts("make", "inner", "draft")))
		f.open("outer")
		var sentence string
		for _, d := range f.view().GetDiagnostics() {
			if d.GetStepId() == "make" {
				sentence = d.GetSentence()
			}
		}
		for _, want := range []string{"Start make", "Work build", "tests.run", "no agent of the workflow above has"} {
			if !strings.Contains(sentence, want) {
				t.Errorf("The diagnostic lacks %q: %s", want, sentence)
			}
		}
		f.returns("lead", "The draft.")
		f.begin("build", "one")
		err := f.attempt(func(ctx context.Context, tx *store.Tx) error {
			return workflow.Authorize(ctx, tx, &linkv1.CallToolRequest{AgentId: "one", Tool: &linkv1.CallToolRequest_RunTests{RunTests: &linkv1.RunTestsRequest{}}})
		})
		if err == nil || !strings.Contains(err.Error(), "tests.run") || !strings.Contains(err.Error(), "no agent of the workflow above has") {
			t.Fatalf("The agent below used a permission that the workflow above lacks: %v", err)
		}
		f.returns("one", "Done.")
	})
}

// No workflow starts itself, over any number of others, and the levels have an end. A save says so, and so
// does the start, because a workflow below can change after the save.
func TestCircleOfWorkflows(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		save := func(w *webv1.Workflow, version uint32) error {
			t.Helper()
			ref, sum := f.base(globalWorkflow(w.GetId()), version)
			f.keys++
			req := connect.NewRequest(&webv1.SaveDefinitionRequest{Ref: globalWorkflow(w.GetId()), Definition: &webv1.SaveDefinitionRequest_Workflow{Workflow: w}, Base: ref, BaseSha256: sum})
			req.Header().Set("Lgtm-Request-Key", fmt.Sprint("key-", f.keys))
			_, err := f.page.SaveDefinition(t.Context(), req)
			return err
		}
		must := func(err error) {
			t.Helper()
			if err != nil {
				t.Fatal(err)
			}
		}
		must(save(builds("one", 9, works("a")), 0))
		must(save(builds("two", 9, works("b"), starts("c", "one", "b")), 0))
		if err := save(builds("one", 9, works("a"), starts("d", "two", "a")), 1); err == nil || !strings.Contains(err.Error(), "would start itself: one, two, one") {
			t.Fatalf("The circle was answered with %v.", err)
		}
		if err := save(builds("one", 9, works("a"), starts("d", "one", "a")), 1); err == nil {
			t.Fatal("A workflow that starts itself was saved.")
		}
		must(save(builds("three", 9, works("c"), starts("d", "two", "c")), 0))
		must(save(builds("four", 9, works("d"), starts("e", "three", "d")), 0))
		if err := save(builds("five", 9, works("e"), starts("f", "four", "e")), 0); err == nil || !strings.Contains(err.Error(), "at most 4 levels") {
			t.Fatalf("Five levels were answered with %v.", err)
		}
		reply, err := f.page.GetDefinition(t.Context(), connect.NewRequest(&webv1.GetDefinitionRequest{Ref: globalWorkflow("three")}))
		must(err)
		var names []string
		for _, s := range reply.Msg.GetVersion().GetStarts() {
			names = append(names, fmt.Sprint(s.GetRef().GetId(), " ", s.GetVersion()))
		}
		if strings.Join(names, ", ") != "two 1, one 1" {
			t.Errorf("The workflow shows that it starts %q.", names)
		}

		// A version that reached the server past the check starts nothing.
		workflowtest.Save(t, db, builds("one", 9, works("a"), starts("d", "two", "a")))
		f.open("two")
		f.returns("lead", "Done.")
		f.begin("a", "agent")
		f.returns("agent", "Done.")
		below := at(at(f.view(), "c").GetRun(), "d")
		if below.GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED || !strings.Contains(below.GetWaitsFor(), "would start itself") {
			t.Fatalf("The circle at the start is %v.", below)
		}
	})
}

// A repository has its own version of a workflow, and only that version closes a circle. No repository
// refuses a save of the owner for all repositories. The step that would close the circle starts nothing, and
// says why, also at the step above it.
func TestCircleThroughARepositorysWorkflow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		workflowtest.Save(t, db, builds("inner", 9, works("a")))
		workflowtest.Save(t, db, builds("outer", 9, works("b"), starts("make", "inner", "b")))
		workflowtest.Exec(t, db, "UPDATE definitions SET scope = 'repository', repository_id = (SELECT repository_id FROM projects WHERE id = 'project') WHERE id = 'outer'")
		workflowtest.Save(t, db, builds("outer", 9, works("b")))
		ref, sum := f.base(globalWorkflow("inner"), 1)
		req := connect.NewRequest(&webv1.SaveDefinitionRequest{Ref: globalWorkflow("inner"), Base: ref, BaseSha256: sum,
			Definition: &webv1.SaveDefinitionRequest_Workflow{Workflow: builds("inner", 9, works("a"), starts("back", "outer", "a"))}})
		req.Header().Set("Lgtm-Request-Key", "global-save")
		if _, err := f.page.SaveDefinition(t.Context(), req); err != nil {
			t.Fatalf("A repository refused the global save: %v", err)
		}
		f.open("outer")
		f.returns("lead", "Done.")
		f.begin("a", "agent")
		f.returns("agent", "Done.")
		run := f.view()
		back, above := at(at(run, "make").GetRun(), "back"), at(run, "make")
		if back.GetState() != webv1.WorkflowStepState_WORKFLOW_STEP_STATE_BLOCKED {
			t.Fatalf("The circle at the start is %v.", back)
		}
		for _, step := range []*webv1.WorkflowRunStep{back, above} {
			if !strings.Contains(step.GetWaitsFor(), "would start itself") || step.GetResolver() != "the owner" {
				t.Errorf("The step %s says %q to %q.", step.GetName(), step.GetWaitsFor(), step.GetResolver())
			}
		}
	})
}

// Only the server starts a workflow, for a step that is ready. An agent with every permission has no call
// for it, and its start of an agent never reaches a place of another workflow.
func TestNoCallOfAnAgentStartsAWorkflow(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		inner := builds("inner", 9, works("build"))
		inner.Agents[0].Id, inner.Agents[0].ResultsFrom, inner.Steps[0].Agent = "below", nil, "below"
		workflowtest.Save(t, db, inner)
		outer := builds("outer", 9, works("draft"), starts("make", "inner", "draft"))
		f.profile("chief", []string{"return_result", "start_worker"}, "repository.read", "result.return", "agents.start")
		outer.Agents[0].Profile, outer.Agents[0].Starts = "chief", []string{"helper"}
		outer.Agents = append(outer.Agents, builds("other", 9, works("a")).Agents...)
		outer.Agents[1].Id, outer.Agents[1].ResultsFrom = "helper", nil
		workflowtest.Save(t, db, outer)
		f.open("outer")
		f.write(func(ctx context.Context, tx *store.Tx) error {
			a, err := workflow.ReadAssignment(ctx, tx, "lead")
			if err != nil {
				return err
			}
			if _, err := a.StartPlace(ctx, tx, "helper", webv1.AgentRole_AGENT_ROLE_UNSPECIFIED, false); err != nil {
				t.Errorf("The agent cannot start the agent that its workflow gives it: %v", err)
			}
			for _, place := range []string{"below", "inner", "make"} {
				if started, err := a.StartPlace(ctx, tx, place, webv1.AgentRole_AGENT_ROLE_UNSPECIFIED, false); err == nil {
					t.Errorf("The agent can start %q: %v", place, started)
				}
			}
			return nil
		})
		tools := (&linkv1.CallToolRequest{}).ProtoReflect().Descriptor().Oneofs().ByName("tool").Fields()
		for i := range tools.Len() {
			if name := string(tools.Get(i).Name()); strings.Contains(name, "workflow") {
				t.Errorf("The tool %s can start a workflow.", name)
			}
		}
		if n := f.count("SELECT count(*) FROM workflow_runs"); n != 1 {
			t.Errorf("There are %d runs before the step is ready.", n)
		}
	})
}

// The owner stops an agent that asked for a helper. The start of the helper ends with that reason, which the
// step keeps. A step that waits, and what another agent asked for, still wait.
func TestStopOfAnAgentCancelsWhatItAskedFor(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f, service := newTreeFixture(t, db), workflow.NewService(db)
		workflowtest.Save(t, db, builds("outer", 9, works("draft"), works("after", "draft")))
		f.open("outer")
		f.write(func(ctx context.Context, tx *store.Tx) error {
			run, err := workflowtest.RunOf(ctx, tx, "project")
			for _, w := range [][2]string{{"lead", "text:mine"}, {"other", "text:theirs"}, {"lead", "step:after:1"}} {
				if err == nil {
					_, _, err = service.Enqueue(ctx, tx, workflow.QueuedStart{RunID: run, MachineID: "desk", LeadID: w[0], Place: "main", Work: w[1], Reason: "The machine is full."})
				}
			}
			if err != nil {
				return err
			}
			return service.CancelAsked(ctx, tx, "lead")
		})
		if n := f.count("SELECT count(*) FROM workflow_queued_starts WHERE state = 'waiting' AND work <> 'text:mine'"); n != 2 {
			t.Errorf("%d other starts wait, want 2.", n)
		}
		const kept = "The owner stopped the agent that asked for it."
		if n := f.count("SELECT count(*) FROM workflow_queued_starts WHERE state = 'cancelled' AND work = 'text:mine' AND reason = '" + kept + "'"); n != 1 {
			t.Error("The start of the helper does not end with the reason.")
		}
		if n := f.count("SELECT count(*) FROM workflow_run_steps WHERE step_id = 'draft' AND result = 'The start of the agent main was cancelled. " + kept + "'"); n != 1 {
			t.Error("The step does not keep the reason.")
		}
	})
}

func TestRevokingWorkerProfileTellsWaitingLead(t *testing.T) {
	t.Parallel()
	onBothDatabases(t, func(t *testing.T, db *store.Store) {
		f := newTreeFixture(t, db)
		f.profile("granter", []string{"return_result", "run_tests"}, "repository.read", "repository.write", "result.return", "tests.run")
		flow := builds("outer", 9, works("draft"))
		flow.Agents = append(flow.Agents, &webv1.WorkflowAgent{Id: "tests", Profile: "granter", Folder: webv1.AgentFolder_AGENT_FOLDER_OWN, Work: webv1.AgentWork_AGENT_WORK_TESTS, WorkArea: webv1.ModelWorkArea_MODEL_WORK_AREA_BACKEND})
		workflowtest.Save(t, db, flow)
		f.open("outer")
		var queued string
		f.write(func(ctx context.Context, tx *store.Tx) error {
			run, err := workflowtest.RunOf(ctx, tx, "project")
			if err != nil {
				return err
			}
			queued, _, err = f.service.Enqueue(ctx, tx, workflow.QueuedStart{RunID: run, MachineID: "desk", LeadID: "lead", Place: "tests", Work: "text:waiting", Reason: "Busy."})
			return err
		})
		var notices []string
		f.service.SendNotice = func(_ context.Context, _ *store.Tx, machine, lead, worker, text string) error {
			if machine != "" || lead != "lead" || worker != lead {
				t.Errorf("Wrong revocation recipient: %s %s %s", machine, lead, worker)
			}
			notices = append(notices, text)
			return nil
		}
		f.decide(webv1.DefinitionDecision_DEFINITION_DECISION_REVOKE, globalAgent("granter"), 1)
		if len(notices) != 1 || !strings.Contains(notices[0], queued) || !strings.Contains(notices[0], "revoked") {
			t.Fatalf("Missing cancellation reason: %v", notices)
		}
	})
}
