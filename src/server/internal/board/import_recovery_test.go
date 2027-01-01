package board

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

func TestImportClaimTakeover(t *testing.T) {
	t.Parallel()
	t.Run("stopped before submission", func(t *testing.T) {
		t.Parallel()
		testImportTakeover(t, true)
	})
	t.Run("stopped after submission", func(t *testing.T) {
		t.Parallel()
		testImportTakeover(t, false)
	})
}

func testImportTakeover(t *testing.T, endedBeforeSubmission bool) {
	f := newFixture(t)
	b := f.board
	var sprint, task string
	const next = "next-lead"
	const builder = "next-builder"
	const replacement = "replacement"
	const done = "Opening the entry point shows the Icon demo."
	f.write("start an import builder", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `
ALTER TABLE projects ADD COLUMN import_deliverables text, ADD COLUMN archived boolean DEFAULT false;
UPDATE projects SET import_request_id='import',import_deliverables='["Record the entry point"]' WHERE id='p1';
DELETE FROM project_stages WHERE project_id='p1';
ALTER TABLE agents ADD COLUMN branch text, ADD COLUMN holds_folder boolean DEFAULT false;
UPDATE agents SET role='team_lead' WHERE id='builder-1';
UPDATE agents SET started_by_agent_id='builder-1', branch='previous-work',state='working' WHERE id='builder-2';
INSERT INTO agents VALUES
 ('next-lead','p1','m1','Next lead','builder','lead-1','claude','sonnet','medium','working'),
 ('next-builder','p1','m1','Next builder','builder','next-lead','claude','sonnet','medium','idle'),
 ('replacement','p1','m1','Replacement','builder','next-lead','claude','sonnet','medium','idle'),
 ('reviewer-1','p1','m1','Reviewer','reviewer','next-lead','codex','gpt','high','idle');`+progressItems)
		if err != nil {
			return err
		}
		if _, err = b.EnterFirstPhase(ctx, tx, "p1"); err != nil {
			return err
		}
		if err = b.AgreeEndResult(ctx, tx, "p1", 1); err != nil {
			return err
		}
		if err = tx.QueryRow(ctx, "SELECT id FROM sprints WHERE project_id='p1'").Scan(&sprint); err != nil {
			return err
		}
		if err = b.StartTeam(ctx, tx, lead, builder1, sprint, ""); err != nil {
			return err
		}
		advanceImport(t, b, ctx, tx, sprint, "decompose", "One component entry point.")
		spec := build("Entry point", []string{"index.html"})
		spec.DoneWhen = done
		added, err := b.AddTasks(ctx, tx, builder1, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{spec}})
		if err != nil {
			return err
		}
		task = added.Tasks[0].TaskId
		advanceImport(t, b, ctx, tx, sprint, "execute", "Build the entry point.")
		_, err = b.ClaimTask(ctx, tx, builder2, &linkv1.ClaimTaskRequest{TaskId: &task})
		return err
	})
	expect := func(message string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(message, part) {
				t.Fatalf("Missing %q in %q", part, message)
			}
		}
	}
	f.write("replace the team", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped' WHERE id='builder-1'; UPDATE agents SET role='team_lead' WHERE id='next-lead'"); err != nil {
			return err
		}
		if err := b.CheckTeamStart(ctx, tx, lead, sprint); err != nil {
			return err
		}
		brief, err := TeamBrief(ctx, tx, sprint, "")
		if err != nil {
			return err
		}
		expect(brief, task, builder2, "previous-work", "wait for release", "start_worker", "assign_task")
		return b.StartTeam(ctx, tx, lead, next, sprint, "")
	})
	assign := func(id string) (Assigned, error) {
		return call(f, func(ctx context.Context, tx *store.Tx) (Assigned, error) {
			return b.AssignTask(ctx, tx, next, &linkv1.AssignTaskRequest{TaskId: task, WorkerId: id})
		})
	}
	for _, state := range []string{"state='working'", "state='stopped',holds_folder=true", "state='failed',holds_folder=false,resume_mark='with_turn'"} {
		f.write("set old worker state", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET "+state+" WHERE id='builder-2'")
			return err
		})
		if _, err := assign(builder); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD) {
			t.Fatalf("Allowed transfer during %s: %v", state, err)
		}
		if _, err := f.claim(builder, &task); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD) {
			t.Fatalf("Allowed claim during %s: %v", state, err)
		}
	}
	stop := func(id string) {
		t.Helper()
		f.write("confirm worker exit", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped',resume_mark=NULL,holds_folder=false WHERE id=$1", id); err != nil {
				return err
			}
			current, notice, err := ImportWorkerRecovery(ctx, tx, id)
			if err != nil {
				return err
			}
			if current != next {
				t.Fatalf("Recovery sent to %s", current)
			}
			expect(notice, task, id, "released")
			return WorkerChanged(ctx, tx, id, true)
		})
	}
	stop(builder2)
	first, err := assign(builder)
	if err != nil {
		t.Fatal(err)
	}
	expect(first.Brief, "previous-work")
	if _, err := assign(replacement); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TASK_HELD) {
		t.Fatal("Second writer", err)
	}
	author := builder
	if endedBeforeSubmission {
		stop(builder)
		f.write("keep the lead informed while a task needs reassignment", func(ctx context.Context, tx *store.Tx) error {
			_, err := b.MoveSprint(ctx, tx, next, &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "collect", Output: "Integrate."})
			if err == nil || len(err.Error()) > 1024 {
				t.Fatalf("Expected bounded recovery refusal: %v", err)
			}
			expect(err.Error(), task, "assign_task", "released")
			return b.CheckStartTask(ctx, tx, next, task, "builder")
		})
		assigned, err := assign(replacement)
		if err != nil {
			t.Fatal(err)
		}
		expect(assigned.Brief, done)
		author = replacement
	}
	f.finish(author, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Opened Icon in the browser.", Commit: &buildCommit})
	if !endedBeforeSubmission {
		f.write("stop the builder after submitting its evidence", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, "UPDATE agents SET state='stopped' WHERE id=$1", builder); err != nil {
				return err
			}
			return WorkerChanged(ctx, tx, builder, true)
		})
	}
	after := f.task(task)
	if after.State != webv1.TaskState_TASK_STATE_DONE || after.GetCommit() != buildCommit || after.DoneWhen != done || len(after.GetReviewTaskIds()) != 0 {
		t.Fatal("lost submission or started an individual task review", after)
	}
	f.write("integrate the recovered builder evidence", func(ctx context.Context, tx *store.Tx) error {
		_, err := b.MoveSprint(ctx, tx, next, &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "collect", Output: "Integrated the submitted commit."})
		return err
	})
}
