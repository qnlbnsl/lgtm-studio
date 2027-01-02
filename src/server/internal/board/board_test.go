package board

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/previews"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow/workflowtest"
)

// The agents of the fixture. The project's lead started two builders and a test writer.
const (
	lead     = "lead-1"
	builder1 = "builder-1"
	builder2 = "builder-2"
	tester   = "tester-1"
)

type fixture struct {
	t     *testing.T
	db    *store.Store
	board *Board
	told  []string
	// steps are the messages of the first phase that the projects' leads hear, by project.
	steps map[string]string
}

// newFixture migrates the Workflow and Board parts over stand-ins of the tables of the Projects
// and Agents parts, with the columns that the Board reads. Project p1 belongs to repository r1,
// and project p2 to repository r2, which has its own workflow file.
func newFixture(t *testing.T) *fixture {
	return newFixtureAt(t, workflow.Migrations(), roles.Migrations(), Migrations())
}

// newFixtureAt is newFixture with the schema at the given migrations of the Workflow and Board parts,
// such as those of a database before an upgrade.
func newFixtureAt(t *testing.T, migrations ...store.Migrations) *fixture {
	db, err := store.Open(t.Context(), storetest.NewDatabase(t, "board"), store.ConnectionPolicy{})
	if err != nil {
		t.Fatal("The fixture store could not open.")
	}
	return fixtureOn(t, db, migrations...)
}

// Every upgrade must include the parts already recorded by the fixture.
func (f *fixture) migrate(migrations ...store.Migrations) error {
	migrations = append(migrations, previews.Migrations())
	if !slices.ContainsFunc(migrations, func(m store.Migrations) bool { return m.Part == "settings" }) {
		migrations = append(migrations, settings.Migrations())
	}
	return f.db.Migrate(f.t.Context(), migrations...)
}

func fixtureOn(t *testing.T, db *store.Store, migrations ...store.Migrations) *fixture {
	t.Cleanup(db.Close)
	f := &fixture{t: t, db: db}
	f.write("The stand-in tables could not be made", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
CREATE TABLE projects (id text PRIMARY KEY, repository_id text NOT NULL, machine_id text NOT NULL, lead_agent_id text NOT NULL,
    goal text NOT NULL DEFAULT 'The goal of the project.', deleted boolean NOT NULL DEFAULT false, code text NOT NULL, import_request_id text, kind text);
CREATE TABLE import_candidate_reviews(project_id text,manifest text,pending bytea,verdict text DEFAULT '',problem text DEFAULT '',last_wait text DEFAULT '',blocked_assignment text DEFAULT '');
CREATE TABLE import_finding_overrides(project_id text,manifest text,assignment_id text,finding_id text,finding text,reason text,recorded_at timestamptz,applied boolean DEFAULT false);
CREATE TABLE import_repair_workers(project_id text,manifest text,assignment_id text,area text,worker_id text NOT NULL DEFAULT '',branch text NOT NULL DEFAULT '',answer text,problem text NOT NULL DEFAULT '',stopped boolean NOT NULL DEFAULT false,handed_off boolean NOT NULL DEFAULT false,PRIMARY KEY(project_id,manifest,assignment_id));
CREATE TABLE import_review_workers(project_id text,manifest text,assignment_id text,area text,worker_id text,answer text,stopped boolean NOT NULL DEFAULT false,retry_requested boolean NOT NULL DEFAULT false);
CREATE TABLE import_discovery (project_id text,part text,state text DEFAULT 'pending',worker_id text DEFAULT '',detail text DEFAULT '',single_product boolean DEFAULT false,waived boolean DEFAULT false,waived_commit text NOT NULL DEFAULT '');
CREATE TABLE studio_history(repository_id text,commit_id text,delivery_base text,PRIMARY KEY(repository_id,commit_id));
CREATE TABLE import_options (project_id text,refresh_base text DEFAULT '',parts text DEFAULT '',testing text DEFAULT '',test_definition text DEFAULT '',setup_policy text DEFAULT '',run_id text DEFAULT '',baseline_commit text DEFAULT '',failed_baseline_commit text DEFAULT '',baseline_deferred boolean DEFAULT false);
ALTER TABLE projects ADD COLUMN import_start_commit text;
ALTER TABLE projects ADD COLUMN import_checked_commit text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN import_extras text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN import_extras_inventory text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN import_status integer DEFAULT 1;
ALTER TABLE projects ADD COLUMN import_session_number bigint DEFAULT 1;
ALTER TABLE projects ADD COLUMN import_end_requested boolean DEFAULT false;
ALTER TABLE projects ADD COLUMN import_scope_ready boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD COLUMN import_finalized boolean NOT NULL DEFAULT false;
CREATE TABLE repositories (id text PRIMARY KEY, letters text NOT NULL);
CREATE TABLE agents (id text PRIMARY KEY, project_id text NOT NULL, machine_id text NOT NULL, name text NOT NULL,
    role text NOT NULL, started_by_agent_id text, harness text NOT NULL, model_id text, effort_id text, state text NOT NULL);
CREATE TABLE thread_items (agent_id text, text text, number bigint, turn bigint, kind text);
CREATE TABLE machines (id text, approval text, facts bytea);
INSERT INTO repositories VALUES ('r1', 'HT'), ('r2', 'LS');
INSERT INTO projects (id, repository_id, machine_id, lead_agent_id, code)
VALUES ('p1', 'r1', 'm1', 'lead-1', 'B03'), ('p2', 'r2', 'm1', 'lead-2', 'A01');
INSERT INTO agents VALUES
    ('lead-1', 'p1', 'm1', 'Project lead', 'lead', NULL, 'claude-code', 'opus', 'high', 'idle'),
    ('lead-2', 'p2', 'm1', 'Project lead', 'lead', NULL, 'claude-code', 'opus', 'high', 'idle'),
    ('builder-1', 'p1', 'm1', 'Builder 1', 'builder', 'lead-1', 'claude-code', 'sonnet', 'medium', 'idle'),
    ('builder-2', 'p1', 'm1', 'Builder 2', 'builder', 'lead-1', 'codex', 'gpt', 'high', 'idle'),
    ('tester-1', 'p1', 'm1', 'Test writer 1', 'test_writer', 'lead-1', 'codex', 'gpt', 'low', 'idle');
ALTER TABLE agents ADD COLUMN active_turn bigint;
ALTER TABLE agents ADD COLUMN observed_model_id text;
ALTER TABLE agents ADD COLUMN resume_mark text;
ALTER TABLE agents ADD COLUMN idle_release text;
ALTER TABLE agents ADD COLUMN idle_previous_start text;
ALTER TABLE agents ADD COLUMN start_id text;
ALTER TABLE agents ADD COLUMN owner_stopped_start text;
ALTER TABLE agents ADD COLUMN cancel_requested_turn bigint;
ALTER TABLE agents ADD COLUMN last_turn bigint;
ALTER TABLE agents ADD COLUMN finished_start text;
CREATE TABLE project_pauses (project_id text, team_id text, paused_at timestamptz, by_agent_id text);
CREATE TABLE work_waits (project_id text, sprint_id text, task_id text, reason text, for_sprint_id text, for_task_id text,
    by_agent_id text, since timestamptz, PRIMARY KEY (sprint_id, task_id))`)
		return err
	})
	if err := f.migrate(migrations...); err != nil {
		t.Fatalf("The schema could not migrate: %v", err)
	}

	// The workflow of the second project starts a sprint in Build instead of Plan.
	override := proto.CloneOf(workflow.Shipped().Workflow)
	override.Id, override.Name = "repository-loop", "Repository loop"
	for _, phase := range override.GetPhases() {
		if phase.GetScope() == webv1.PhaseScope_PHASE_SCOPE_SPRINT {
			phase.First = phase.GetId() == "build"
		}
	}
	workflowtest.Run(t, db, "p2", override)

	f.board = New(db, nil, workflow.NewService(db))
	f.board.SetLeadMessages(func(_ context.Context, _ *store.Tx, machineID, leadID, text string) error {
		f.told = append(f.told, leadID+": "+text)
		return nil
	})
	f.board.SetWake(func(_ context.Context, _ *store.Tx, _, agent, _, _, text string) (bool, error) {
		f.told = append(f.told, agent+": "+text)
		return true, nil
	})
	// Each project enters the first project phase of its workflow in the write that creates it.
	f.steps = map[string]string{}
	for _, project := range []string{"p1", "p2"} {
		f.write("The project could not enter its first phase", func(ctx context.Context, tx *store.Tx) error {
			steps, err := f.board.EnterFirstPhase(ctx, tx, project)
			f.steps[project] = steps.GetText()
			return err
		})
	}
	return f
}

func (f *fixture) write(what string, run func(context.Context, *store.Tx) error) {
	f.t.Helper()
	if err := f.db.Write(f.t.Context(), run); err != nil {
		f.t.Fatalf("%s: %v", what, err)
	}
}

// call runs one call of a tool in its own write. A refusal commits, as a tool's refusal does.
func call[T any](f *fixture, run func(context.Context, *store.Tx) (T, error)) (T, error) {
	f.t.Helper()
	var result T
	var callErr error
	err := f.db.Write(f.t.Context(), func(ctx context.Context, tx *store.Tx) error {
		result, callErr = run(ctx, tx)
		var refusal *Refusal
		if errors.As(callErr, &refusal) {
			return nil
		}
		return callErr
	})
	if callErr == nil && err != nil {
		f.t.Fatalf("The write failed: %v", err)
	}
	return result, callErr
}

// must runs a call that must succeed.
func must[T any](f *fixture, what string, run func(context.Context, *store.Tx) (T, error)) T {
	f.t.Helper()
	result, err := call(f, run)
	if err != nil {
		f.t.Fatalf("%s: %v", what, err)
	}
	return result
}

// refused runs a call that must be refused with the kind.
func refused[T any](f *fixture, what string, kind linkv1.ToolRefusalKind, run func(context.Context, *store.Tx) (T, error)) {
	f.t.Helper()
	_, err := call(f, run)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Kind != kind {
		f.t.Errorf("%s: got %v, want the refusal %s.", what, err, kind)
	}
}

func (f *fixture) plan(callerID, name string) *linkv1.PlanSprintResult {
	f.t.Helper()
	f.leaveDefine(callerID)
	return must(f, "plan_sprint", func(ctx context.Context, tx *store.Tx) (*linkv1.PlanSprintResult, error) {
		return f.board.PlanSprint(ctx, tx, callerID, &linkv1.PlanSprintRequest{Name: name, Goal: "The goal of " + name + "."})
	})
}

func (f *fixture) add(sprintID string, specs ...*linkv1.TaskSpec) []*linkv1.TaskRef {
	f.t.Helper()
	return must(f, "add_tasks", func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprintID, Tasks: specs})
	}).GetTasks()
}

func (f *fixture) claim(workerID string, taskID *string) (*linkv1.ClaimTaskResult, error) {
	f.t.Helper()
	return call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.ClaimTaskResult, error) {
		return f.board.ClaimTask(ctx, tx, workerID, &linkv1.ClaimTaskRequest{TaskId: taskID})
	})
}

func (f *fixture) finish(workerID string, req *linkv1.FinishTaskRequest) *linkv1.FinishTaskResult {
	f.t.Helper()
	// Build and tests tasks leave a commit. A test of the commit calls FinishTask itself.
	kind := f.task(req.GetTaskId()).GetKind()
	if req.Commit == nil && req.GetOutcome() == linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE &&
		(kind == webv1.TaskKind_TASK_KIND_BUILD || kind == webv1.TaskKind_TASK_KIND_TESTS) {
		req.Commit = proto.String(strings.Repeat("a", 40))
	}
	// The runner names the tree of a commit that it found.
	if req.Commit != nil && req.TreeId == nil {
		req.TreeId = proto.String(strings.Repeat("c", 40))
	}
	// A pass of a single task needs the evidence line of each check.
	if subject := f.task(req.GetTaskId()).GetSubjectTaskId(); subject != "" && req.GetVerdict() == linkv1.ReviewVerdict_REVIEW_VERDICT_PASS {
		req.Summary += f.evidence(subject)
	}
	// It also names the head of a clean checkout.
	if req.HeadCommit == nil {
		req.HeadCommit = proto.String(strings.Repeat("a", 40))
		if req.Commit != nil {
			req.HeadCommit = req.Commit
		}
	}
	return must(f, "finish_task", func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
		return f.board.FinishTask(ctx, tx, workerID, req)
	})
}

// evidence returns an evidence line for each check of a task, to append to the summary of its review.
func (f *fixture) evidence(taskID string) string {
	f.t.Helper()
	text := ""
	for _, check := range f.task(taskID).GetAcceptance() {
		text += "\n" + check.GetId() + ": Observed the expected result."
	}
	return text
}

func (f *fixture) task(id string) *webv1.Task {
	f.t.Helper()
	var task *webv1.Task
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		task, _, err = loadTask(ctx, tx, id)
		return err
	}); err != nil || task == nil {
		f.t.Fatalf("The task could not be read: %v", err)
	}
	return task
}

func (f *fixture) sprints(projectID string) []*webv1.Sprint {
	f.t.Helper()
	var sprints []*webv1.Sprint
	if err := f.db.Read(f.t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		var err error
		sprints, err = listSprints(ctx, tx, "s.project_id = $1", projectID)
		return err
	}); err != nil {
		f.t.Fatalf("The sprints could not be read: %v", err)
	}
	return sprints
}

func build(title string, files []string, dependsOn ...string) *linkv1.TaskSpec {
	return &linkv1.TaskSpec{
		Title: title, Brief: "Build " + title + ".", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Files: files,
		DependsOn: dependsOn, DoneWhen: "The tests pass.",
		Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM,
	}
}

func lastEvent(task *webv1.Task) *webv1.TaskEvent {
	if len(task.GetHistory()) == 0 {
		return nil
	}
	return task.GetHistory()[len(task.GetHistory())-1]
}

func TestWorkRecordsCarryProjectIdentifiers(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan(lead, "Work")
	refs := f.add(sprint.GetSprintId(), build("the first task", []string{"first.go"}))
	list := f.sprints("p1")
	if len(list) != 1 || list[0].GetProjectCode() != "B03" || list[0].GetRepositoryLetters() != "HT" {
		t.Fatalf("The sprint list does not identify project HT-B03. %v", list)
	}
	task := f.task(refs[0].GetTaskId())
	if task.GetProjectCode() != "B03" || task.GetRepositoryLetters() != "HT" {
		t.Fatalf("The saved task does not identify project HT-B03. %v", task)
	}
}

// LA1 and LA2: a lead plans a sprint with three tasks, one depending on another. The sprint starts
// in 3 Plan in the lane "planned", and the tasks are labelled 1.1 to 1.3. A sprint of a repository
// with its own workflow file starts in that file's first phase. A worker takes the oldest ready
// task of its role. A task whose dependency is open, or that names a file of a claimed task, is
// not ready. A lead's claim is refused as "not a worker".
func TestPausePreventsClaim(t *testing.T) {
	t.Parallel()
	for name, makeFixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := makeFixture(t)
			sprint := f.plan(lead, "Pause")
			task := f.add(sprint.SprintId, build("The store", nil))[0].TaskId
			f.write("Pause the project", func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "INSERT INTO project_pauses (project_id,team_id) VALUES ('p1','')")
				return err
			})
			var wait *Refusal
			if _, err := f.claim(builder1, nil); !errors.As(err, &wait) || !wait.Passes || f.task(task).GetHolderAgentId() != "" {
				t.Fatalf("The paused claim did not wait: %v", err)
			}
			f.write("Resume the project", func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "DELETE FROM project_pauses")
				return err
			})
			if _, err := f.claim(builder1, nil); err != nil || f.task(task).GetHolderAgentId() != builder1 {
				t.Fatalf("The claim did not succeed after the pause: %v", err)
			}
		})
	}
}

func TestPlanAndClaim(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan(lead, "Board")
	if sprint.GetLabel() != "1" || sprint.GetPhaseId() != "plan" {
		t.Fatalf("The new sprint is %q in %q, want 1 in plan.", sprint.GetLabel(), sprint.GetPhaseId())
	}
	if other := f.plan("lead-2", "Other repository"); other.GetPhaseId() != "build" {
		t.Errorf("The sprint of repository r2 starts in %q, want the file's first phase build.", other.GetPhaseId())
	}
	refs := f.add(sprint.GetSprintId(),
		build("the store", []string{"a.go"}),
		build("the service", []string{"b.go"}, "#1"),
		build("the other store", []string{"a.go"}))
	var labels []string
	for _, ref := range refs {
		labels = append(labels, ref.GetLabel())
	}
	if !slices.Equal(labels, []string{"1.1", "1.2", "1.3"}) {
		t.Fatalf("The tasks are labelled %v, want 1.1 to 1.3.", labels)
	}
	if got := f.sprints("p1")[0]; got.GetLane() != webv1.SprintLane_SPRINT_LANE_PLANNED || got.GetTaskCounts().GetQueued() != 3 {
		t.Errorf("The sprint shows lane %s and %d queued, want planned and 3.", got.GetLane(), got.GetTaskCounts().GetQueued())
	}
	if got := f.task(refs[0].GetTaskId()).GetComplexity(); got != webv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM {
		t.Errorf("The task's size reads %v, want medium.", got)
	}
	// A task's complexity is its size, and it is required (the owner's decision of 2026-12-06, issue 1635).
	unsized := build("unsized", nil)
	unsized.Complexity = linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED
	refused(f, "A task without a size", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
			return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(),
				Tasks: []*linkv1.TaskSpec{unsized}})
		})
	refused(f, "A change of a task to no size", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
			return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: refs[0].GetTaskId(),
				Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_UNSPECIFIED.Enum()})
		})
	refused(f, "A task that depends on a later task of the call", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST,
		func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
			return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(),
				Tasks: []*linkv1.TaskSpec{build("first", nil, "#2"), build("second", nil)}})
		})

	refused(f, "The lead's claim", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NOT_A_WORKER,
		func(ctx context.Context, tx *store.Tx) (*linkv1.ClaimTaskResult, error) {
			return f.board.ClaimTask(ctx, tx, lead, &linkv1.ClaimTaskRequest{})
		})
	claimed, err := f.claim(builder1, nil)
	if err != nil || claimed.GetTask().GetTask().GetLabel() != "1.1" {
		t.Fatalf("The first builder's claim took %q (%v), want 1.1.", claimed.GetTask().GetTask().GetLabel(), err)
	}
	event := lastEvent(f.task(refs[0].GetTaskId()))
	if event.GetKind() != webv1.TaskEventKind_TASK_EVENT_KIND_CLAIMED || event.GetAgentId() != builder1 ||
		event.GetHarness() != "claude-code" || event.GetModelId() != "sonnet" || event.GetEffortId() != "medium" {
		t.Errorf("The history records the claim as %v, want the builder's harness, model and effort.", event)
	}
	if _, err := f.claim(builder1, nil); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ALREADY_HELD_BY_CALLER) {
		t.Errorf("A second claim of the same builder returned %v, want a refusal.", err)
	}
	if _, err := f.claim(builder2, nil); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TASK_READY) {
		t.Errorf("The second builder's claim returned %v, want \"no task ready\".", err)
	}
	if _, err := f.claim(builder2, &refs[1].TaskId); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_NOT_READY) {
		t.Errorf("The claim of the task with an open dependency returned %v, want \"not ready\".", err)
	}
	if _, err := f.claim(builder2, &refs[2].TaskId); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_FILES_HELD) {
		t.Errorf("The claim of the task that names a claimed file returned %v, want \"files held\".", err)
	}
	if _, err := f.claim(tester, &refs[0].TaskId); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_ROLE_MISMATCH) {
		t.Errorf("A test writer's claim of a build task returned %v, want \"role mismatch\".", err)
	}
	var feed []string
	f.write("The feed could not be read", func(ctx context.Context, tx *store.Tx) error {
		rows, err := tx.Query(ctx, "SELECT DISTINCT topic || '/' || scope FROM feed ORDER BY 1")
		if err != nil {
			return err
		}
		for rows.Next() {
			var row string
			if err := rows.Scan(&row); err != nil {
				return err
			}
			feed = append(feed, row)
		}
		return rows.Err()
	})
	// The test starts the run of the second project itself. Planning reads the project's phase, so each project has a stage from then on.
	if want := []string{"every_project_stage/", "project_stages/p1", "project_stages/p2", "projects/",
		"repository_sprints/r1", "repository_sprints/r2", "sprints/p1", "sprints/p2", "tasks/p1", "workflow_runs/p2"}; !slices.Equal(feed, want) {
		t.Errorf("The feed holds %v, want %v.", feed, want)
	}
}

func isRefusal(err error, kind linkv1.ToolRefusalKind) bool {
	var refusal *Refusal
	return errors.As(err, &refusal) && refusal.Kind == kind
}

// LA3: a worker finishes its task with a commit, and a reviewer passes it. A handoff
// returns a task to queued with its note, and the next holder reads it. A holder that ended keeps
// its claim: a claim without a named task passes it over, and the lead gives it to another worker.
// A blocked task keeps its holder, and the lead drops it.
func TestFinishHandoffAndEndedHolder(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	sprint := f.plan(lead, "Finishing")
	storeTask := build("the store", []string{"a.go"})
	storeTask.Kind = linkv1.TaskKind_TASK_KIND_OTHER
	refs := f.add(sprint.GetSprintId(), storeTask, build("the service", []string{"b.go"}, "#1"))
	first, second := refs[0].GetTaskId(), refs[1].GetTaskId()

	if _, err := f.claim(builder1, nil); err != nil {
		t.Fatal(err)
	}
	commit := strings.Repeat("ab", 20)
	if state := f.finish(builder1, &linkv1.FinishTaskRequest{
		TaskId: first, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "The store is built.", Commit: &commit,
	}).GetState(); state != linkv1.TaskState_TASK_STATE_REVIEW {
		t.Fatalf("A complete finish left the other task %s, want review.", state)
	}
	f.passReview(first)
	if task := f.task(first); task.GetCommit() != commit || task.GetSummary() != "The store is built." || task.HolderAgentId != nil {
		t.Errorf("The finished task shows commit %q, summary %q and holder %v.", task.GetCommit(), task.GetSummary(), task.HolderAgentId)
	}

	if _, err := f.claim(builder1, nil); err != nil {
		t.Fatalf("The task whose dependency is done is not ready: %v", err)
	}
	if state := f.finish(builder1, &linkv1.FinishTaskRequest{
		TaskId: second, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "Half of the service is built.",
	}).GetState(); state != linkv1.TaskState_TASK_STATE_QUEUED {
		t.Fatalf("A handoff left the task %s, want queued.", state)
	}
	next, err := f.claim(builder2, nil)
	if err != nil || next.GetTask().GetHandoffNote() != "Half of the service is built." {
		t.Fatalf("The next holder reads the note %q (%v).", next.GetTask().GetHandoffNote(), err)
	}

	// The holder stops. Its claim stays, and the task shows that its holder ended.
	f.write("The builder could not stop", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET state = 'stopped' WHERE id = $1", builder2); err != nil {
			return err
		}
		return WorkerChanged(ctx, tx, builder2, true)
	})
	task := f.task(second)
	if !task.GetHolderEnded() || task.GetHolderAgentId() != builder2 ||
		lastEvent(task).GetKind() != webv1.TaskEventKind_TASK_EVENT_KIND_HOLDER_ENDED {
		t.Errorf("The task of the stopped holder shows holder %q, ended %t and last event %v.",
			task.GetHolderAgentId(), task.GetHolderEnded(), lastEvent(task))
	}
	if _, err := f.claim(builder1, nil); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_NO_TASK_READY) {
		t.Errorf("A claim without a named task returned %v, want \"no task ready\".", err)
	}
	assigned := must(f, "assign_task", func(ctx context.Context, tx *store.Tx) (Assigned, error) {
		return f.board.AssignTask(ctx, tx, lead, &linkv1.AssignTaskRequest{TaskId: second, WorkerId: builder1})
	})
	if !strings.Contains(assigned.Brief, "1.2: the service") || !strings.Contains(assigned.Brief, "Half of the service is built.") {
		t.Errorf("The brief of the assigned task is %q.", assigned.Brief)
	}
	if task := f.task(second); task.GetHolderAgentId() != builder1 || task.GetHolderEnded() ||
		lastEvent(task).GetKind() != webv1.TaskEventKind_TASK_EVENT_KIND_ASSIGNED {
		t.Errorf("The assigned task shows holder %q and last event %v.", task.GetHolderAgentId(), lastEvent(task))
	}

	if state := f.finish(builder1, &linkv1.FinishTaskRequest{
		TaskId: second, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "The schema is unclear.",
	}).GetState(); state != linkv1.TaskState_TASK_STATE_BLOCKED || f.task(second).GetHolderAgentId() != builder1 {
		t.Errorf("A blocked finish left the task %s with holder %q.", state, f.task(second).GetHolderAgentId())
	}
	refused(f, "The drop of a done task", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_STATE,
		func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
			return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: first, Drop: true})
		})
	dropped := must(f, "The drop of a blocked task", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: second, Drop: true})
	})
	if dropped.GetTask().GetState() != linkv1.TaskState_TASK_STATE_DROPPED || dropped.GetTask().HolderAgentId != nil {
		t.Errorf("The dropped task is %s with holder %v.", dropped.GetTask().GetState(), dropped.GetTask().HolderAgentId)
	}
}

// LA5's server half: the owner moves a sprint by any move of its workflow and orders the cards of
// a lane, and adds a task to an open sprint. The lead hears of the move and the task. The lead
// makes only the moves that the workflow gives the lead.
func TestOwnerAndLeadMoves(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	one := f.plan(lead, "One").GetSprintId()
	two := f.plan(lead, "Two").GetSprintId()
	three := f.plan(lead, "Three").GetSprintId()
	// From sprint B each planned sprint sends the lead the steps of 3 Plan, which TestGatedMoves checks.
	f.told = nil

	moveByOwner := func(sprintID, to string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
			return f.board.ownerMoveSprint(ctx, tx, sprintID, to, false)
		})
		return err
	}
	if err := moveByOwner(one, "build"); err != nil {
		t.Fatalf("The owner's move to Build failed: %v", err)
	}
	if err := moveByOwner(one, "done"); !errors.As(err, new(ownerError)) || err.(ownerError).code != connect.CodeFailedPrecondition {
		t.Errorf("A move that the workflow lacks returned %v, want failed_precondition.", err)
	}
	if len(f.told) != 1 || !strings.Contains(f.told[0], "lead-1: The owner moved sprint 1, One, from 3 Plan to 4 Build.") {
		t.Errorf("The lead was told %q.", f.told)
	}

	// The owner puts the third card before the second in the lane "planned".
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
		return f.board.ownerRankSprint(ctx, tx, three, &two)
	}); err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, s := range f.sprints("p1") {
		if s.GetLane() == webv1.SprintLane_SPRINT_LANE_PLANNED {
			order = append(order, s.GetName())
		}
	}
	if !slices.Equal(order, []string{"Three", "Two"}) {
		t.Errorf("The lane \"planned\" holds %v, want Three before Two.", order)
	}

	_, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
		return f.board.ownerAddTask(ctx, tx, one, &webv1.TaskSpec{
			Title: "Fix the label", Brief: "The label is wrong.", Kind: webv1.TaskKind_TASK_KIND_OTHER,
		})
	})
	var unsized ownerError
	if !errors.As(err, &unsized) || unsized.sentence != "A task's complexity must be low, medium or high." {
		t.Errorf("The owner's task without a size returned %v, want the refusal of its complexity.", err)
	}
	id, err := call(f, func(ctx context.Context, tx *store.Tx) (string, error) {
		return f.board.ownerAddTask(ctx, tx, one, &webv1.TaskSpec{
			Title: "Fix the label", Brief: "The label is wrong.", Kind: webv1.TaskKind_TASK_KIND_OTHER,
			Complexity: webv1.WorkerComplexity_WORKER_COMPLEXITY_LOW,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if task := f.task(id); !task.GetAddedByOwner() || task.GetLabel() != "1.1" ||
		lastEvent(task).GetKind() != webv1.TaskEventKind_TASK_EVENT_KIND_ADDED || !lastEvent(task).GetByOwner() {
		t.Errorf("The owner's task shows label %q, added by owner %t and history %v.", task.GetLabel(), task.GetAddedByOwner(), task.GetHistory())
	}
	if len(f.told) != 2 || !strings.Contains(f.told[1], "The owner added task 1.1, Fix the label, to sprint 1, One.") {
		t.Errorf("The lead was told %q.", f.told)
	}

	leadMove := func(sprintID, to string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.MoveSprintResult, error) {
			return f.board.MoveSprint(ctx, tx, lead, &linkv1.MoveSprintRequest{SprintId: sprintID, ToPhaseId: to, Output: "Verified."})
		})
		return err
	}
	// From sprint B the move out of 4 Build waits until every task is done or dropped.
	must(f, "The drop of the owner's task", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: id, Drop: true})
	})
	for _, to := range []string{"verify", "review", "handover"} {
		if err := leadMove(one, to); err != nil {
			t.Fatalf("The lead's move to %s failed: %v", to, err)
		}
	}
	if err := leadMove(one, "build"); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_BY_OWNER) {
		t.Errorf("The lead's move that only the owner makes returned %v.", err)
	}
	if err := leadMove(two, "done"); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOVE_UNKNOWN) {
		t.Errorf("A move that the workflow lacks returned %v.", err)
	}
	for _, s := range f.sprints("p1") {
		if s.GetId() == one && (s.GetLane() != webv1.SprintLane_SPRINT_LANE_REVIEW || len(s.GetOutputs()) != 3 ||
			s.GetOutputs()[0].GetPhaseId() != "build" || len(s.GetNextMoves()) == 0) {
			t.Errorf("The moved sprint shows lane %s, outputs %v and next moves %v.", s.GetLane(), s.GetOutputs(), s.GetNextMoves())
		}
	}
}
