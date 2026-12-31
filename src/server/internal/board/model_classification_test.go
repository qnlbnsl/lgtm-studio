package board

import (
	"context"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	v1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/modelpolicy"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

func TestTaskModelClassificationPersistsAndAdvances(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan(lead, "Classification")
	spec := &linkv1.TaskSpec{Title: "Build the boundary", Brief: "Keep the boundary explicit.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, DoneWhen: "The boundary works.", Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_HIGH, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "The authentication boundary changes.", RequiredCapabilities: []v1.ModelCapability{v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}}
	id := f.add(sprint.SprintId, spec)[0].TaskId
	read := func() *linkv1.ReadTaskResult {
		return must(f, "read classification", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
			return f.board.ReadTask(ctx, tx, lead, &linkv1.ReadTaskRequest{TaskId: id})
		})
	}
	before := read().Task
	short := must(f, "status only", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
		return f.board.ReadTask(ctx, tx, lead, &linkv1.ReadTaskRequest{TaskId: id, StatusOnly: true})
	})
	if short.Brief != "" || short.DoneWhen != "" || !proto.Equal(short.Task, before) || before.LastEvent == 0 {
		t.Fatalf("status lost the event or repeated the brief: %v", short)
	}
	website := f.task(id)
	if website.WorkArea != spec.WorkArea || website.ComplexityReason != spec.ComplexityReason || len(website.RequiredCapabilities) != 1 || website.ClassificationRevision != 1 {
		t.Fatalf("The website lost the saved task classification: %v", website)
	}
	if before.WorkArea != spec.WorkArea || before.ComplexityReason != spec.ComplexityReason || len(before.RequiredCapabilities) != 1 || before.ClassificationRevision != 1 {
		t.Fatalf("saved classification: %v", before)
	}
	must(f, "edit title", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: id, Title: proto.String("Updated title")})
	})
	if read().Task.LastEvent <= before.LastEvent {
		t.Fatal("edit did not advance status")
	}
	if read().Task.ClassificationRevision != 1 {
		t.Fatal("title edit invalidated model classification")
	}
	must(f, "edit area", func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
		return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: id, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_MOBILE_UI, ComplexityReason: "The visible mobile interaction changes."})
	})
	after := read().Task
	if after.ClassificationRevision != 2 || after.WorkArea != v1.ModelWorkArea_MODEL_WORK_AREA_MOBILE_UI {
		t.Fatalf("classification edit: %v", after)
	}
}

func TestReviewSubjectClassificationPersists(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan(lead, "Review boundary")
	subject := f.add(sprint.SprintId, &linkv1.TaskSpec{Title: "Build it", Brief: "Build the boundary.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM})[0].TaskId
	review := f.add(sprint.SprintId, &linkv1.TaskSpec{Title: "Review it", Brief: "Review this exact subject.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "Review the saved boundary.", ReviewedSubjectId: subject})[0].TaskId
	got := must(f, "read reviewed subject", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
		return f.board.ReadTask(ctx, tx, lead, &linkv1.ReadTaskRequest{TaskId: review})
	})
	if f.task(review).ReviewedSubjectId != subject {
		t.Fatal("The website lost the exact classified review subject.")
	}
	if got.Task.ReviewedSubjectId != subject {
		t.Fatal("The saved review lost the exact classified subject.")
	}
}

func TestWebsiteTaskKeepsBlockedAssignmentResolution(t *testing.T) {
	t.Parallel()
	f := newFixtureAt(t, workflow.Migrations(), roles.Migrations(), Migrations(), modelpolicy.Migrations())
	sprint := f.plan(lead, "Model projection")
	id := f.add(sprint.SprintId, &linkv1.TaskSpec{Title: "Build it", Brief: "Keep the original request.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM})[0].TaskId
	requested := &v1.ModelResolution{Id: "resolution", AssignmentId: "assignment", TaskId: id, Selection: &v1.ModelSelection{ModelId: "approved-model"}}
	data, err := proto.Marshal(requested)
	if err != nil {
		t.Fatal(err)
	}
	f.write("Save a blocked assignment", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `WITH saved AS (INSERT INTO model_policy_resolutions(id,launch_id,attempt_id,request,resolution) VALUES('resolution','launch','attempt','', $1))
 INSERT INTO model_policy_assignments(id,agent_id,task_id,start_id,resolution_id,resolution,request,state) VALUES('assignment','builder-1',$2,'start','resolution',$1,'','blocked')`, data, id)
		return err
	})
	f.board.SetModelPolicy(modelpolicy.New(modelpolicy.Options{Store: f.db}))
	if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		tasks, err := f.board.websiteTasks(ctx, tx, "t.id=$1", id)
		if err == nil && (len(tasks) != 1 || !proto.Equal(tasks[0].ModelResolution, requested)) {
			t.Fatal("The website lost the blocked assignment's original resolution.")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerTaskPreservesModelClassification(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	sprint := f.plan(lead, "Owner classification")
	spec := &v1.TaskSpec{Title: "Build the boundary", Brief: "Save the owner's classification.", Kind: v1.TaskKind_TASK_KIND_BUILD, Complexity: v1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, WorkArea: v1.ModelWorkArea_MODEL_WORK_AREA_BACKEND, ComplexityReason: "A bounded parser change.", RequiredCapabilities: []v1.ModelCapability{v1.ModelCapability_MODEL_CAPABILITY_WRITES_CODE}}
	id := must(f, "Add the owner's classified task", func(ctx context.Context, tx *store.Tx) (string, error) {
		return f.board.ownerAddTask(ctx, tx, sprint.SprintId, spec)
	})
	got := f.task(id)
	if got.WorkArea != spec.WorkArea || got.ComplexityReason != spec.ComplexityReason || len(got.RequiredCapabilities) != 1 {
		t.Fatalf("The owner's classification was discarded: %v", got)
	}
}
