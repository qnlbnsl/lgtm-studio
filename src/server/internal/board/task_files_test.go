package board

import (
	"context"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A task and its finish hold each file in one spelling, because every rule about a file compares its
// name. A name that can stand for another file is refused.
func TestTaskFilesHaveOneSpelling(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testTaskFiles(t, fixture(t))
		})
	}
}

func testTaskFiles(t *testing.T, f *fixture) {
	want := []string{"src/detail/Detail.jsx", "src/app.go", "1:1.md"}
	spelled := []string{"src/./detail//Detail.jsx", "./src/app.go", "./1:1.md"}
	wrong := []string{`src\detail\Detail.jsx`, "src/../src/app.go", "../app.go", "/src/app.go", " src/app.go", "."}
	stored := func(column, task string) (files []string) {
		t.Helper()
		f.write("read the files", func(ctx context.Context, tx *store.Tx) error {
			return tx.QueryRow(ctx, "SELECT "+column+" FROM tasks WHERE id=$1", task).Scan(&files)
		})
		return files
	}
	refused := func(what, file string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "from the root of the repository") || !strings.Contains(err.Error(), file) {
			t.Errorf("%s with the file %q gets %v.", what, file, err)
		}
	}
	sprint := f.plan(lead, "Edit the detail page").GetSprintId()
	add := func(files []string) (string, error) {
		spec := build("Detail", files)
		result, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
			return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{spec}})
		})
		// The receipt of a tool call holds the hash of its request.
		if !slices.Equal(spec.Files, files) {
			t.Errorf("The request changed to %q.", spec.Files)
		}
		if err != nil {
			return "", err
		}
		return result.Tasks[0].TaskId, nil
	}
	task, err := add(spelled)
	if err != nil {
		t.Fatal(err)
	}
	if got := stored("files", task); !slices.Equal(got, want) {
		t.Errorf("The new task holds %q.", got)
	}
	if _, err := add([]string{"src/app.go", "./src/app.go"}); err == nil {
		t.Error("A task names one file twice.")
	}
	update := func(files []string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.UpdateTaskResult, error) {
			return f.board.UpdateTask(ctx, tx, lead, &linkv1.UpdateTaskRequest{TaskId: task, Files: &linkv1.TaskPaths{Paths: files}})
		})
		return err
	}
	if err := update([]string{"src//app.go", "./1:1.md"}); err != nil || !slices.Equal(stored("files", task), want[1:]) {
		t.Errorf("The changed task holds %q (%v).", stored("files", task), err)
	}
	owner := func(files []string) (id string, err error) {
		f.write("add a task of the owner", func(ctx context.Context, tx *store.Tx) error {
			id, err = f.board.ownerAddTask(ctx, tx, sprint, &webv1.TaskSpec{Title: "Owner", Brief: "Edit it.", Kind: webv1.TaskKind_TASK_KIND_BUILD,
				Files: files, Complexity: webv1.WorkerComplexity_WORKER_COMPLEXITY_LOW})
			return nil
		})
		return id, err
	}
	if id, err := owner(spelled); err != nil || !slices.Equal(stored("files", id), want) {
		t.Errorf("The task of the owner fails: %v.", err)
	}
	if _, err := f.claim(builder1, &task); err != nil {
		t.Fatal(err)
	}
	finish := func(files []string) error {
		req := &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "Waiting.", FilesChanged: files}
		before := proto.CloneOf(req)
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
			return f.board.FinishTask(ctx, tx, builder1, req)
		})
		if !proto.Equal(req, before) {
			t.Errorf("The request changed to %v.", req)
		}
		return err
	}
	for _, file := range wrong {
		_, err := add([]string{file})
		refused("A new task", file, err)
		_, err = owner([]string{file})
		refused("A task of the owner", file, err)
		refused("A changed task", file, update([]string{file}))
		refused("A finish", file, finish([]string{file}))
	}
	if err := finish(append(spelled, "src/app.go")); err != nil || !slices.Equal(stored("files_changed", task), want) {
		t.Errorf("The finish holds %q (%v).", stored("files_changed", task), err)
	}
}
