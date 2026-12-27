package board

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A task that edits files goes to no worker that may only read, whether the lead assigns it or the
// worker claims it. The refusal names the task and the file. A task that edits nothing is free.
func TestReadOnlyWorkerTakesNoEdit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	level := webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY
	read := func(context.Context, machines.Querier, string) (webv1.PermissionLevel, error) { return level, nil }
	f.board.SetLevels(read, read)
	inspect := build("Inspect", nil)
	inspect.Kind = linkv1.TaskKind_TASK_KIND_OTHER
	tasks := f.add(f.plan(lead, "Reports").GetSprintId(), build("Index", []string{"index.go", "search.go"}), inspect)
	edit := tasks[0].GetTaskId()
	assign := func() error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (Assigned, error) {
			return f.board.AssignTask(ctx, tx, lead, &linkv1.AssignTaskRequest{TaskId: edit, WorkerId: builder1})
		})
		return err
	}
	_, claimed := f.claim(builder1, &edit)
	for what, err := range map[string]error{"assignment": assign(), "claim": claimed} {
		if !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) || !strings.Contains(err.Error(), "Task 1.1 edits index.go and 1 more") {
			t.Errorf("The %s of an edit to a read-only worker returned %v.", what, err)
		}
	}
	// The next ready task is the one that the worker can do.
	next, err := f.claim(builder1, nil)
	if err != nil || next.GetTask().GetTask().GetTaskId() != tasks[1].GetTaskId() {
		t.Fatalf("The read-only worker claimed %v: %v", next, err)
	}
	f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: tasks[1].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Read the index."})
	level = webv1.PermissionLevel_PERMISSION_LEVEL_ASK_BEFORE_EVERY_CHANGE
	if err := assign(); err != nil {
		t.Fatal(err)
	}
}

// Only a worker whose session can have no higher level than read only holds a task that only reads. An
// assignment, a claim and a change of a held task are refused with the way on, and the next ready task of a
// worker that may edit is one that edits.
func TestOnlyAReadOnlyWorkerHoldsAReadOnlyTask(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const only, edit = webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY, webv1.PermissionLevel_PERMISSION_LEVEL_EDIT_WITHOUT_ASKING
			f := fixture(t)
			// The raise of the worker waits: its requests are judged at read only, and it is about to edit.
			highest := edit
			f.board.SetLevels(func(context.Context, machines.Querier, string) (webv1.PermissionLevel, error) { return only, nil },
				func(context.Context, machines.Querier, string) (webv1.PermissionLevel, error) { return highest, nil })
			inspect := build("Inspect", nil)
			inspect.ReadOnlyBoundary = true
			inspect.RequiredCapabilities = []webv1.ModelCapability{webv1.ModelCapability_MODEL_CAPABILITY_READ_ONLY_SCOUTING}
			other := build("Think", nil)
			other.Kind = linkv1.TaskKind_TASK_KIND_OTHER
			tasks := f.add(f.plan(lead, "Reports").GetSprintId(), inspect, other)
			reads := tasks[0].GetTaskId()
			assign := func() error {
				_, err := call(f, func(ctx context.Context, tx *store.Tx) (Assigned, error) {
					return f.board.AssignTask(ctx, tx, lead, &linkv1.AssignTaskRequest{TaskId: reads, WorkerId: builder1})
				})
				return err
			}
			refused := func(what string, err error) {
				t.Helper()
				if !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) || !strings.Contains(err.Error(), "Task 1.1 only reads") || !strings.Contains(err.Error(), "start_worker") {
					t.Errorf("The %s returned %v.", what, err)
				}
			}
			_, claimed := f.claim(builder1, &reads)
			refused("claim", claimed)
			refused("assignment", assign())
			next, err := f.claim(builder1, nil)
			if err != nil || next.GetTask().GetTask().GetTaskId() != tasks[1].GetTaskId() {
				t.Fatalf("The worker that may edit claimed %v: %v", next, err)
			}
			f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: tasks[1].GetTaskId(), Outcome: linkv1.TaskOutcome_TASK_OUTCOME_HANDOFF, Summary: "Thought."})
			highest = only
			if err := assign(); err != nil {
				t.Fatal(err)
			}
			// The lead cannot make a task read-only under a worker that may edit.
			f.write("open the task for changes", func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, "UPDATE tasks SET read_only_boundary = false WHERE id = $1", reads)
				return err
			})
			update := func() error {
				_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
					return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: reads, ReadOnlyBoundary: proto.Bool(true)})
				})
				return err
			}
			highest = edit
			refused("change of the held task", update())
			highest = only
			if err := update(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Five builders work on one board. They claim at the same moment, and no two get the same task. Their
// notes, claims and completions wake nobody until the last one, which wakes the lead once.
func TestFiveBuildersShareABoard(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.board.SetProjectValues(func(context.Context, *store.Tx, string) (*webv1.ProjectSettings, error) {
		return &webv1.ProjectSettings{AgentReview: proto.Bool(false)}, nil
	})
	var wakes wakeRecorder
	wakes.install(f)
	builders := []string{builder1, builder2}
	f.write("Add three builders", func(ctx context.Context, tx *store.Tx) error {
		for i := 5; i <= 7; i++ {
			id := fmt.Sprintf("builder-%d", i)
			if _, err := tx.Exec(ctx, "INSERT INTO agents SELECT $1, project_id, machine_id, $1, role, started_by_agent_id, harness, model_id, effort_id, state FROM agents WHERE id = $2",
				id, builder1); err != nil {
				return err
			}
			builders = append(builders, id)
		}
		return nil
	})
	var specs []*linkv1.TaskSpec
	for i := range builders {
		specs = append(specs, build(fmt.Sprintf("part%d", i), []string{fmt.Sprintf("part%d.go", i)}))
	}
	f.add(f.plan(lead, "Parts").GetSprintId(), specs...)
	wakes.take()
	tasks, errs := make([]string, len(builders)), make([]error, len(builders))
	var group sync.WaitGroup
	for i, id := range builders {
		group.Go(func() {
			claim, err := f.claim(id, nil)
			for isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD) {
				claim, err = f.claim(id, nil)
			}
			tasks[i], errs[i] = claim.GetTask().GetTask().GetTaskId(), err
		})
	}
	group.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("%s could not claim: %v", builders[i], err)
		}
	}
	if distinct := slices.Compact(slices.Sorted(slices.Values(tasks))); len(distinct) != len(builders) {
		t.Fatalf("Five builders hold %d tasks: %v", len(distinct), tasks)
	}
	for i, id := range builders {
		if woken := wakes.take(); len(woken) != 0 {
			t.Fatalf("The routine work of %d builders woke %q.", i, woken)
		}
		if _, err := f.post(id, &linkv1.PostRequest{ToTeam: true, Kind: linkv1.PostKind_POST_KIND_NOTE, Text: "Part " + id + " is under way."}); err != nil {
			t.Fatal(err)
		}
		f.finish(id, &linkv1.FinishTaskRequest{TaskId: tasks[i], Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built it."})
	}
	// Only the last completion asks for something: the lead moves the sprint.
	if woken := wakes.take(); !slices.Equal(woken, []string{lead}) {
		t.Fatalf("The last completion woke %q, want the lead once.", woken)
	}
}

// A failed review that is reported twice makes one repair, also when the server restarts between
// the verdict and the repair.
func TestRepeatedVerdictMakesOneRepair(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	task := f.add(f.plan(lead, "Reports").GetSprintId(), build("Index", []string{"index.go"}))[0].GetTaskId()
	if _, err := f.claim(builder1, &task); err != nil {
		t.Fatal(err)
	}
	built := func(commit string) {
		t.Helper()
		f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Built the index.", Commit: &commit})
	}
	built(strings.Repeat("a", 40))
	review := f.task(task).GetReviewTaskIds()[0]
	if _, err := f.claim("reviewer-1", &review); err != nil {
		t.Fatal(err)
	}
	verdict := func() error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
			return f.board.FinishTask(ctx, tx, "reviewer-1", &linkv1.FinishTaskRequest{TaskId: review, Summary: "Page two is missing.",
				Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES})
		})
		return err
	}
	if err := verdict(); err != nil {
		t.Fatal(err)
	}
	f.board = New(f.db, f.board.registry, nil)
	if err := verdict(); err == nil {
		t.Fatal("The second report of the verdict was accepted.")
	}
	if got := f.task(task); got.GetState() != webv1.TaskState_TASK_STATE_CLAIMED || got.GetHolderAgentId() != builder1 || len(got.GetReviewTaskIds()) != 1 {
		t.Fatalf("After the repeated verdict the task is %s with the reviews %v, held by %q.", got.GetState(), got.GetReviewTaskIds(), got.GetHolderAgentId())
	}
	built(strings.Repeat("b", 40))
	if reviews := f.task(task).GetReviewTaskIds(); len(reviews) != 2 {
		t.Fatalf("The repair has the reviews %v, want the failed one and one new one.", reviews)
	}
}
