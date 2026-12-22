package board

import (
	"context"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestSQLiteTaskExtras(t *testing.T) {
	t.Parallel()
	f := personalWorkflow(t)
	sprint := f.plan(lead, "Edit the inbox")
	file := "apps/web/Inbox.tsx"
	task := f.add(sprint.SprintId, build("Inbox", []string{file}))[0].TaskId
	captured := false
	registered := 0
	f.board.SetTaskExtras(func(_ context.Context, _ *store.Tx, project string, files []string) error {
		if !captured || project != "p1" || len(files) != 1 || files[0] != file {
			t.Fatal("registered before capture or for wrong task", project, files)
		}
		registered++
		return nil
	}, func(_ context.Context, _ machines.Querier, project string, files []string) (string, error) {
		if project != "p1" || len(files) != 1 || files[0] != file {
			t.Fatal("wrong capture scope", project, files)
		}
		if !captured {
			return "Missing original.", nil
		}
		return "", nil
	})
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (bool, error) {
		return false, f.board.CheckStartTask(ctx, tx, lead, task, "builder")
	}); err == nil || err.Error() != "Missing original." {
		t.Fatalf("start: %v", err)
	}
	for _, id := range []*string{&task, nil} {
		if _, err := f.claim(builder1, id); err == nil || err.Error() != "Missing original." {
			t.Fatalf("claim: %v", err)
		}
	}
	captured = true
	if _, err := f.claim(builder1, &task); err != nil || registered != 1 {
		t.Fatalf("claim after capture: %v, registrations: %d", err, registered)
	}
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (*link.FinishTaskResult, error) {
		return f.board.FinishTask(ctx, tx, builder1, &link.FinishTaskRequest{TaskId: task, Outcome: link.TaskOutcome_TASK_OUTCOME_BLOCKED, Summary: "Waiting."})
	}); err != nil {
		t.Fatal(err)
	}
}
