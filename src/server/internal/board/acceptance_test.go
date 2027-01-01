package board

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"google.golang.org/protobuf/proto"
)

func TestTaskNeedsAllAssignedChecks(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	sprint := f.plan(lead, "Verify")
	task := build("Store and retrieve", []string{"store.go"})
	task.DoneWhen = "- Store a record\n- Read the saved record"
	id := f.add(sprint.GetSprintId(), task)[0].GetTaskId()
	if _, err := f.claim("builder-1", &id); err != nil {
		t.Fatal(err)
	}
	f.finish("builder-1", &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Handled writes and reads.", Commit: proto.String(buildCommit)})
	subject := f.task(id)
	checks := subject.GetAcceptance()
	if len(checks) != 2 || checks[0].State != "verifying" {
		t.Fatalf("checks: %v", checks)
	}
	review := subject.GetReviewTaskIds()[0]
	if _, err := f.claim("reviewer-1", &review); err != nil {
		t.Fatal(err)
	}
	finish := func(summary string) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
			return f.board.FinishTask(ctx, tx, "reviewer-1", &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: summary, Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Grade: proto.Uint32(9)})
		})
		return err
	}
	line := checks[0].Id + ": Inserted one test row"
	if finish(line) == nil || f.task(id).State != webv1.TaskState_TASK_STATE_REVIEW {
		t.Fatal("partial review completed the task")
	}
	if err := finish(line + "\n" + checks[1].Id + ": Retrieved the same row"); err != nil {
		t.Fatal(err)
	}
	if got := f.task(id); got.State != webv1.TaskState_TASK_STATE_DONE || len(got.GetAcceptance()) != 2 || got.Acceptance[1].VerifierAgentId != "reviewer-1" || got.Acceptance[0].Candidate != buildCommit || got.Acceptance[1].State != "verified" {
		t.Fatal(got)
	}
}

func TestSQLiteImportDrawingTargets(t *testing.T) {
	t.Parallel()
	const original = "- [design:app.fig] The original opens unchanged."
	const edit = "- [design-edit:app.fig] The drawing includes the new states."
	for _, draft := range []struct{ old, next string }{
		{"- [design:*] The source is recorded.", edit},
		{original, edit}, {edit, original},
	} {
		if got := preserveRegistration(draft.old, draft.next); got != draft.next {
			t.Fatalf("Expected only the revised drawing target, got %s", got)
		}
	}
	if got := preserveRegistration(edit, "The drawing includes all states."); !strings.Contains(got, "[design-edit:app.fig]") {
		t.Fatal("A prose refinement dropped the planned edit", got)
	}
	f := personalWorkflow(t)
	f.write("verify drawing targets", func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE design_file_revisions(repository_id text, revision int, record bytea, design_path text)"); err != nil {
			return err
		}
		for i, file := range []string{"other.fig", "app.fig"} {
			raw, err := proto.Marshal(&linkv1.RecordDesignRequest{File: file})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',$1,$2,$3)", i+1, raw, file); err != nil {
				return err
			}
			for _, goal := range []string{original, edit} {
				checks := acceptance.Checks("s", goal, "")
				problem, err := validateImportRecords(ctx, tx, "p1", "", checks)
				if err != nil || (problem == "") != (file == "app.fig") {
					t.Fatalf("%s with %s: %q %v", goal, file, problem, err)
				}

			}
		}
		return nil
	})
}

func TestImportIndependentInventory(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.write("check the actual records", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE mockup_revisions(scope text,revision int,record bytea);
    CREATE TABLE design_file_revisions(repository_id text, revision int,record bytea,design_path text);`)
		if err != nil {
			return err
		}
		assert := func(text string, ok bool) {
			t.Helper()
			cs := acceptance.Checks("s", text, "")
			problem, err := validateImportRecords(ctx, tx, "p1", "", cs)
			if err != nil || (problem == "") != ok {
				t.Fatalf("%s: %q %v", text, problem, err)
			}
		}
		assert("[design:*] Import", false)
		assert("[design:file.fig] Import", false)
		design, _ := proto.Marshal(&linkv1.RecordDesignRequest{File: "file.fig"})
		if _, err = tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',1,$1,'file.fig')", design); err != nil {
			return err
		}
		assert("[design:*] Import", true)
		assert("[design:file.fig] Import", true)
		assert("[design:other.fig] Import", false)
		mock := &linkv1.RecordMocksRequest{Screens: []*linkv1.MockScreenRecord{{Id: "home", Path: "home.html"}}, Fields: []*linkv1.MockFieldRecord{{Match: linkv1.FieldMatch_FIELD_MATCH_UNCHECKED}}}
		save := func(rev int) {
			raw, _ := proto.Marshal(mock)
			if _, err := tx.Exec(ctx, "INSERT INTO mockup_revisions VALUES('project:p1',$1,$2)", rev, raw); err != nil {
				t.Fatal(err)
			}
		}
		save(1)
		assert("[screen:home] Capture", false)
		mock.Fields[0].Match = linkv1.FieldMatch_FIELD_MATCH_MATCHES
		save(2)
		original, _ := proto.Marshal(&linkv1.RecordDesignRequest{File: "original.pen"})
		if _, err = tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',2,$1,'original.pen')", original); err != nil {
			return err
		}
		assert("- [design:file.fig] Capture\n- [design:original.pen] Import", true)
		assert("[screen:home] Capture", true)
		assert("[screen:settings] Capture", false)
		assert("[screens:37] Capture", false)
		mock.Screens = append(mock.Screens, &linkv1.MockScreenRecord{Id: "copy", Path: "home.html"})
		save(3)
		assert("[screens:2] Capture", false)
		return nil
	})
}

func TestScheduledReviewWaitsForOneSubmission(t *testing.T) {
	t.Parallel()
	f := newReviewFixture(t)
	sprint := f.plan(lead, "Scheduled review").GetSprintId()
	id := f.add(sprint, build("Save", []string{"store.go"}))[0].TaskId
	spec := &linkv1.TaskSpec{Title: "Inspect", Brief: "Check a real write.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM, ReviewedSubjectId: id}
	review := f.add(sprint, spec)[0].TaskId
	if _, err := f.claim("reviewer-1", &review); err == nil {
		t.Fatal("review started before submission")
	}
	if _, err := f.claim("builder-1", &id); err != nil {
		t.Fatal(err)
	}
	f.finish("builder-1", &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Wrote a record.", Commit: proto.String(buildCommit)})
	if got := f.task(id).GetReviewTaskIds(); len(got) != 1 || got[0] != review {
		t.Fatal(got)
	}
	if _, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.AddTasksResult, error) {
		return f.board.AddTasks(ctx, tx, lead, &linkv1.AddTasksRequest{SprintId: sprint, Tasks: []*linkv1.TaskSpec{spec}})
	}); err == nil {
		t.Fatal("scheduled a second verdict for the same submission")
	}
	if _, err := f.claim("reviewer-1", &review); err != nil {
		t.Fatal(err)
	}
}
