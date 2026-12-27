package board

import (
	"context"
	"fmt"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// levelReader reads a permission level of an agent.
type levelReader func(ctx context.Context, q machines.Querier, agentID string) (webv1.PermissionLevel, error)

// SetLevels installs the readers of the level that judges an agent's requests now, and of the highest
// level that its session can have. Call it once, before the server serves. Without them, the harness
// alone refuses an edit.
func (b *Board) SetLevels(effective, highest levelReader) {
	b.effectiveLevel, b.highestLevel = effective, highest
}

// CheckTaskAccess refuses a task for a worker of a level that cannot do what the task requires. It
// starts from the work and not from the role, so a builder without the permission is found before
// it starts.
func CheckTaskAccess(ctx context.Context, tx *store.Tx, taskID string, level webv1.PermissionLevel) error {
	task, found, err := readTask(ctx, tx, "", taskID)
	if err != nil || !found {
		return err
	}
	return task.access(level)
}

func (t taskRow) access(level webv1.PermissionLevel) error {
	if t.ReadOnlyBoundary {
		if level == webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
			return nil
		}
		return invalid("Task " + t.label() + " only reads, and the worker's permission level lets it change files. " +
			"The lead starts a worker for the task with start_worker.")
	}
	edits := t.Kind == linkv1.TaskKind_TASK_KIND_BUILD || t.Kind == linkv1.TaskKind_TASK_KIND_TESTS ||
		t.Kind != linkv1.TaskKind_TASK_KIND_REVIEW && len(t.Files) > 0
	if !edits || level != webv1.PermissionLevel_PERMISSION_LEVEL_READ_ONLY {
		return nil
	}
	target := "files of the project"
	if len(t.Files) > 0 {
		target = t.Files[0]
		if more := len(t.Files) - 1; more > 0 {
			target += fmt.Sprintf(" and %d more", more)
		}
	}
	return invalid("Task " + t.label() + " edits " + target + ", and the worker's permission level is read only. " +
		"Give it to a worker that may edit. The owner sets the level of workers in the permission settings.")
}

// checkAccess applies access to a worker that exists.
func (b *Board) checkAccess(ctx context.Context, tx *store.Tx, task taskRow, workerID string) error {
	if b.effectiveLevel == nil {
		return nil
	}
	read := b.effectiveLevel
	if task.ReadOnlyBoundary {
		// A raise that waits, or a lowering that the session does not have yet, still lets it write.
		read = b.highestLevel
	}
	level, err := read(ctx, tx, workerID)
	if err != nil {
		return err
	}
	return task.access(level)
}
