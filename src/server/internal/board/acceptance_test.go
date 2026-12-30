package board

import (
	"context"
	"fmt"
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
				var brief strings.Builder
				if _, err := snapshotWithEvidence(ctx, tx, "p1", "", checks, "", &brief); err != nil {
					return err
				}
				if strings.Contains(brief.String(), "other.fig") || strings.Contains(brief.String(), "app.fig") != (file == "app.fig") {
					t.Fatalf("Wrong drawing in the review for %s: %s", goal, brief.String())
				}
			}
		}
		return nil
	})
}

func TestImportIndependentInventory(t *testing.T) {
	t.Parallel()
	checks := acceptance.Checks("sprint/37", strings.Repeat("- An agreed screen\n", 37), "")
	one := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Observed the expected state"}],"findings":[]}`, checks[0].Id)
	if pass, _, retry := reviewVerdict(checks, one); pass || !retry {
		t.Fatal("accepted one of 37 checks")
	}
	single := acceptance.Checks("sprint/1", "The guide exists.", "")
	extra := fmt.Sprintf(`{"pass":true,"checks":[{"id":"%s","evidence":"Opened the guide"},{"id":"extra","evidence":"Opened another file"}],"findings":[]}`, single[0].Id)
	if pass, _, retry := reviewVerdict(single, extra); pass || !retry {
		t.Fatal("accepted a result of no assigned check")
	}
	f := newFixture(t)
	f.write("check the actual records", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `CREATE TABLE mockup_revisions(scope text,revision int,record bytea);
    CREATE TABLE design_file_revisions(repository_id text, revision int,record bytea,design_path text);
    CREATE TABLE test_definitions(repository_id text,sha256 bytea);
    CREATE TABLE test_repository_presets(repository_id text,sha256 bytea);
    CREATE TABLE test_runs(id text,project_id text, repository_id text,tree_id text,definition_sha256 bytea,class text,state text,finished_at timestamptz,definition_differs boolean DEFAULT false);
    CREATE TABLE test_legs(run_id text,suite_key text,state text,items int);
    INSERT INTO test_definitions VALUES('r1','config');
    INSERT INTO test_runs VALUES('run1','p1','r1','tree1','config','full','failed',now()),('run2','p1','r1','tree2','config','full','passed',now());
    INSERT INTO test_legs VALUES('run1','go','failed',3),('run2','web','passed',1);`)
		if err != nil {
			return err
		}
		assert := func(text string, ok bool) {
			t.Helper()
			cs := acceptance.Checks("s", text, "")
			for i, c := range cs {
				c.Evidence = fmt.Sprintf("run%d observed status and counts", i+1)
			}
			problem, err := validateImportRecords(ctx, tx, "p1", "", cs)
			if err != nil || (problem == "") != ok {
				t.Fatalf("%s: %q %v", text, problem, err)
			}
		}
		assert("[suite:go] Report failures", true)
		named := acceptance.Checks("s", "[suite:go] Report failures", "")
		named[0].Evidence = "[test run=run1] observed status and counts"
		if problem, err := validateImportRecords(ctx, tx, "p1", "", named); err != nil || problem != "" {
			t.Fatalf("The form of the brief was refused: %q %v", problem, err)
		}
		if _, err = tx.Exec(ctx, "UPDATE test_runs SET definition_differs=true WHERE id='run1'"); err != nil {
			return err
		}
		assert("[suite:go] Report failures", false)
		if _, err = tx.Exec(ctx, "UPDATE test_runs SET definition_differs=false WHERE id='run1'"); err != nil {
			return err
		}
		assert("[suite:unknown] Missing suite", false)
		assert("- [suite:go] Report failures\n- [suite:web] Verify web", false)
		if _, err = tx.Exec(ctx, "UPDATE test_definitions SET sha256='old'"); err != nil {
			return err
		}
		assert("[suite:go] Report failures", false)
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
		var records strings.Builder
		tagged := acceptance.Checks("s", "- [design:file.fig] Import\n- [screen:home] Capture", "")
		digest, err := snapshotWithEvidence(ctx, tx, "p1", "", tagged, "", &records)
		if err != nil {
			return err
		}
		plain, err := importSnapshot(ctx, tx, "p1", "", tagged, "")
		if err != nil || plain != digest || !strings.Contains(records.String(), "design revision 1") || !strings.Contains(records.String(), "mockups revision 2") || !strings.Contains(reviewRecordInstructions(records.String()), "verify_design") {
			t.Fatal(records.String(), err)
		}
		original, _ := proto.Marshal(&linkv1.RecordDesignRequest{File: "original.pen"})
		if _, err = tx.Exec(ctx, "INSERT INTO design_file_revisions VALUES('r1',2,$1,'original.pen')", original); err != nil {
			return err
		}
		assert("- [design:file.fig] Capture\n- [design:original.pen] Import", true)
		if later, err := importSnapshot(ctx, tx, "p1", "", tagged, ""); err != nil || later != digest {
			t.Fatal("unrelated design changed the review", err)
		}
		assert("[screen:home] Capture", true)
		assert("[screen:settings] Capture", false)
		assert("[screens:37] Capture", false)
		mock.Screens = append(mock.Screens, &linkv1.MockScreenRecord{Id: "copy", Path: "home.html"})
		save(3)
		if next, err := importSnapshot(ctx, tx, "p1", "", tagged, ""); err != nil || next != plain {
			t.Fatal("unrelated page reset review", err)
		}
		mock.Screens[0].Note = "new note"
		save(4)
		if next, err := importSnapshot(ctx, tx, "p1", "", tagged, ""); err != nil || next == plain {
			t.Fatal("changed page kept review", err)
		}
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

func TestImportImpactVerdict(t *testing.T) {
	t.Parallel()
	if ok, reason, retry := reviewVerdict(acceptance.Checks("s", "- Show live video.", ""), `{"pass":false,"checks":[],"findings":[],"unavailable":"No video decoder"}`); ok || !retry || !strings.Contains(reason, "No video decoder") {
		t.Fatal(ok, retry, reason)
	}
	for _, tc := range []struct {
		name                          string
		risk                          uint32
		complete, pass, want, invalid bool
	}{
		{"minor", 149, true, true, true, false},
		{"minor without evidence", 25, false, true, false, true},
		{"contradictory failure", 25, true, false, false, true},
		{"major cannot be waived", 150, true, true, false, false},
		{"blocker", 400, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checks := acceptance.Checks("s", "- Open dialog.", "")
			id := checks[0].Id
			results := ""
			if tc.complete {
				results = fmt.Sprintf(`{"id":"%s","evidence":"Observed the dialog open."}`, id)
			}
			answer := fmt.Sprintf(`{"pass":%t,"checks":[%s],"findings":[{"id":"%s","risk_score":1,"text":"diagnostic"},{"id":"%s","risk_score":%d,"text":"Diagnostic " }]}`, tc.pass, results, id, id, tc.risk)
			var findings []*linkv1.Finding
			ok, reason, retry := parseImportVerdict(checks, answer, &findings)
			if ok != tc.want || retry != tc.invalid || len(findings) != 1 || findings[0].GetRiskScore() != tc.risk {
				t.Fatal(ok, reason, retry, findings)
			}
		})
	}
	for _, finding := range []string{`{"id":"other","risk_score":25,"text":"unknown"}`, `{"id":"other","risk_score":-1,"text":"unknown"}`, `{"text":"no risk"}`} {
		if ok, _, retry := reviewVerdict(acceptance.Checks("s", "- Open dialog.", ""), `{"pass":true,"checks":[],"findings":[`+finding+`]}`); ok || !retry {
			t.Fatal(finding)
		}
	}
}

func reviewVerdict(checks []*acceptance.Check, answer string) (bool, string, bool) {
	var findings []*linkv1.Finding
	return parseImportVerdict(checks, answer, &findings)
}
