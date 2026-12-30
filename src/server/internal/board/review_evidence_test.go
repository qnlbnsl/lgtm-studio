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

const evidenceReviewer = `INSERT INTO agents (id,project_id,machine_id,name,role,started_by_agent_id,harness,model_id,observed_model_id,effort_id,state)
VALUES ('reviewer-1','p1','m2','Reviewer','reviewer','lead-1','codex','chosen','actual','high','idle')`

// The runs of a repository with two projects. The run "admitted" belongs to the other project.
var evidenceRuns = `
CREATE TABLE test_definitions(repository_id text,sha256 text);
CREATE TABLE test_repository_presets(repository_id text,sha256 text);
CREATE TABLE test_runs(id text,project_id text,repository_id text,tree_id text,definition_sha256 text,class text,state text,finished_at text,definition_differs boolean,"commit" text,with_changes boolean,comparison_suite text);
CREATE TABLE test_legs(run_id text,suite_key text,state text,items int);
CREATE TABLE test_task_runs(task_id text,run_id text,accepted_failures text DEFAULT '[]');
INSERT INTO test_definitions VALUES('r1','now');
INSERT INTO test_runs VALUES
 ('own','p1','r1','tree','now','check','failed','today',false,'` + buildCommit + `',false,''),
 ('old','p1','r1','before','now','check','passed','today',false,'` + testsCommit + `',false,''),
 ('changed','p1','r1','other','now','check','passed','today',false,'` + testsCommit + `',true,''),
 ('running','p1','r1','tree','now','check','running',NULL,false,'` + buildCommit + `',false,''),
 ('stale','p1','r1','tree','before','check','passed','today',false,'` + buildCommit + `',false,''),
 ('foreign','p9','r1','tree','now','check','passed','today',false,'` + buildCommit + `',false,''),
 ('base','p1','r1','tree','now','check','passed','today',false,'` + buildCommit + `',false,'go'),
 ('admitted','p9','r1','tree','now','check','passed','today',false,'` + testsCommit + `',true,'');
INSERT INTO test_legs VALUES('own','go','passed',3),('own','web','passed',1),('own','web','failed',1),('admitted','go','passed',3);`

func onBothDatabases(t *testing.T, run func(*testing.T, *fixture)) {
	t.Parallel()
	for name, open := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := open(t)
			f.write("add the reviewer", func(ctx context.Context, tx *store.Tx) error {
				_, err := tx.Exec(ctx, evidenceReviewer)
				return err
			})
			run(t, f)
		})
	}
}

func TestEvidenceFollowsTheTestRecords(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, f *fixture) {
		task := f.add(f.plan(lead, "Settings").SprintId, build("Show settings", nil))[0].TaskId
		f.write("compare the statements with the records", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, evidenceRuns); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO test_task_runs(task_id,run_id) VALUES($1,'admitted')", task); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE tasks SET \"commit\"=$2 WHERE id=$1", task, buildCommit); err != nil {
				return err
			}
			submitted := reviewedWork{Project: "p1", Task: task, Commit: buildCommit}
			elsewhere := submitted
			elsewhere.Head = testsCommit
			const otherRun, knownRun = "01936f1e-0000-7000-8000-00000000000a", "01936f1e-0000-7000-8000-00000000000b"
			if _, err := tx.Exec(ctx, "INSERT INTO test_runs SELECT $1,project_id,repository_id,tree_id,definition_sha256,class,state,finished_at,definition_differs,\"commit\",with_changes,comparison_suite FROM test_runs WHERE id='own'", knownRun); err != nil {
				return err
			}
			for _, tc := range []struct {
				work                  reviewedWork
				check, evidence       string
				method, run, result   string
				commit, text, refusal string
			}{
				{work: submitted, evidence: "The value is saved.", method: "reading", commit: buildCommit, text: "The value is saved."},
				{work: submitted, evidence: "[preview] The dialog fits.", method: "preview", commit: buildCommit, text: "The dialog fits."},
				{work: submitted, evidence: "[test run=own result=failed] One known failure.", method: "test", run: "own", result: "failed", commit: buildCommit, text: "One known failure."},
				{work: submitted, evidence: "[test run=own] One known failure.", method: "test", run: "own", result: "failed", commit: buildCommit, text: "One known failure."},
				{work: submitted, evidence: "[test run=own result=passed] All tests passed.", refusal: "recorded the result failed for run own, not passed"},
				{work: submitted, evidence: "[test run=old] All tests passed.", refusal: "for commit " + testsCommit},
				{work: submitted, evidence: "[test run=running result=passed] All tests passed.", refusal: "recorded the result running"},
				// Without a record there is no contradiction, so the reviewer's words stay.
				{work: submitted, evidence: "[test run=running] All tests passed.", method: "test", commit: buildCommit, text: "[test run=running] All tests passed."},
				{work: submitted, evidence: "[test run=unknown] All tests passed.", method: "test", commit: buildCommit, text: "[test run=unknown] All tests passed."},
				{work: submitted, evidence: "[test run=foreign] All tests passed.", method: "test", commit: buildCommit, text: "[test run=foreign] All tests passed."},
				{work: submitted, evidence: "[test run=stale] All tests passed.", method: "test", commit: buildCommit, text: "[test run=stale] All tests passed."},
				{work: submitted, evidence: "[test run=base] All tests passed.", method: "test", commit: buildCommit, text: "[test run=base] All tests passed."},
				{work: submitted, evidence: "[test run=changed] All tests passed.", method: "test", commit: buildCommit, text: "[test run=changed] All tests passed."},
				// The run that admitted the task counts, also from another project.
				{work: submitted, evidence: "[test result=passed] All tests passed.", method: "test", run: "admitted", result: "passed", commit: buildCommit, text: "All tests passed."},
				{work: submitted, evidence: "[test run=admitted] All tests passed.", method: "test", run: "admitted", result: "passed", commit: buildCommit, text: "All tests passed."},
				{work: reviewedWork{Project: "p1", Task: "no-run", Commit: buildCommit}, evidence: "[test] All tests passed.", method: "test", commit: buildCommit, text: "All tests passed."},
				// Nobody said that the admitted run is meant, so only the reviewer's report supports the check.
				{work: submitted, evidence: "[test] One test failed here.", method: "test", commit: buildCommit, text: "One test failed here."},
				{work: submitted, evidence: "[test result=failed] One test failed here.", method: "test", commit: buildCommit, text: "[test result=failed] One test failed here."},
				{work: submitted, evidence: "[test result=passed] " + otherRun + " passed here.", method: "test", commit: buildCommit, text: "[test result=passed] " + otherRun + " passed here."},
				{work: submitted, evidence: "[test result=failed result=passed] All tests passed.", method: "reading", commit: buildCommit, text: "[test result=failed result=passed] All tests passed."},
				{work: submitted, check: "[suite:go] ", evidence: "unknown One test failed.", method: "reading", commit: buildCommit, text: "unknown One test failed."},
				{work: submitted, check: "[suite:go] ", evidence: "One test failed.", method: "reading", commit: buildCommit, text: "One test failed."},
				{work: submitted, check: "[suite:go] ", evidence: "[test result=failed] One test failed.", method: "test", commit: buildCommit, text: "[test result=failed] One test failed."},
				// A run is a reference on its own only when Studio has its result.
				{work: submitted, evidence: "[test run=own]", method: "test", run: "own", result: "failed", commit: buildCommit, text: "[test run=own]"},
				{work: submitted, evidence: "[test run=unknown]", refusal: "Studio has no result of run unknown for this work. Add what you observed."},
				{work: submitted, evidence: "[test run=unknown] [test run=unknown]", refusal: "Studio has no result of run unknown for this work. Add what you observed."},
				{work: submitted, check: "[suite:go] ", evidence: "[test run=unknown] [test run=unknown]", refusal: "Studio has no result of run unknown for this work. Add what you observed."},
				{work: submitted, check: "[suite:go] ", evidence: otherRun, refusal: "Studio has no result of run " + otherRun},
				{work: submitted, evidence: "[preview] " + otherRun, refusal: "The evidence has no observation."},
				// An identifier is the same in capital letters.
				{work: submitted, evidence: "[test result=passed] " + strings.ToUpper(otherRun) + " passed here.", method: "test", commit: buildCommit, text: "[test result=passed] " + strings.ToUpper(otherRun) + " passed here."},
				{work: submitted, evidence: "[test run=" + strings.ToUpper(knownRun) + " result=passed] All tests passed.", refusal: "recorded the result failed for run " + knownRun},
				// The checkout of the reviewer is not the submission. A run there cannot support the task.
				{work: elsewhere, evidence: "[test run=old] All tests passed.", refusal: "for commit " + testsCommit + ", and the submission is commit " + buildCommit},
				{work: elsewhere, evidence: "The value is saved.", method: "reading", commit: testsCommit, text: "The value is saved."},
				{work: elsewhere, evidence: "[test run=own] One known failure.", method: "test", run: "own", result: "failed", commit: buildCommit, text: "One known failure."},
				// A named suite has its own result, and it accepts the bare identifier.
				{work: submitted, check: "[suite:go] ", evidence: "own 3 tests passed.", method: "test", run: "own", result: "passed", commit: buildCommit, text: "own 3 tests passed."},
				{work: submitted, check: "[suite:web] ", evidence: "[test run=own] One platform fails.", method: "test", run: "own", result: "failed", commit: buildCommit, text: "One platform fails."},
				{work: submitted, check: "[suite:docs] ", evidence: "[test run=own] All tests passed.", refusal: "did not include the suite docs"},
				{work: submitted, check: "[suite:go] ", evidence: "[test result=passed] All tests passed.", method: "test", run: "admitted", result: "passed", commit: buildCommit, text: "All tests passed."},
				{work: submitted, check: "[suite:web] ", evidence: "[test result=passed] All tests passed.", method: "test", commit: buildCommit, text: "[test result=passed] All tests passed."},
				{work: submitted, check: "[suite:web] ", evidence: "All tests passed.", method: "reading", commit: buildCommit, text: "All tests passed."},
				// A product review has no single commit, so a run outside its tasks only stays unconfirmed.
				{work: reviewedWork{Project: "p1", Sprint: "other", Head: buildCommit}, evidence: "[test run=old] All tests passed.", method: "test", commit: buildCommit, text: "[test run=old] All tests passed."},
				{work: reviewedWork{Project: "p1", Sprint: "other", Head: buildCommit}, evidence: "[test run=own] One known failure.", method: "test", run: "own", result: "failed", commit: buildCommit, text: "One known failure."},
				// An import names the commit that its run tested.
				{work: reviewedWork{Project: "p1"}, evidence: "[test run=old] All tests passed.", method: "test", run: "old", result: "passed", commit: testsCommit, text: "All tests passed."},
				{work: reviewedWork{Project: "p1"}, evidence: "[test run=changed] All tests passed.", method: "test", run: "changed", result: "passed", text: "All tests passed."},
			} {
				checks := acceptance.Checks("s", tc.check+"Show settings", "")
				checks[0].Evidence = tc.evidence
				problems, err := recordEvidence(ctx, tx, "reviewer-1", tc.work, checks, true)
				if err != nil {
					return err
				}
				if refused := strings.Join(problems, " "); (refused == "") != (tc.refusal == "") || !strings.Contains(refused, tc.refusal) {
					t.Errorf("%s%s: refused with %q, want %q", tc.check, tc.evidence, refused, tc.refusal)
				}
				if tc.refusal != "" {
					continue
				}
				want := &webv1.EvidenceContext{Method: tc.method, MachineId: "m2", Harness: "codex", ModelId: "actual", Commit: tc.commit, RunId: tc.run, RunResult: tc.result}
				if got := checks[0]; !proto.Equal(got.Observation, want) || got.Evidence != tc.text {
					t.Errorf("%s%s: recorded %v with %q", tc.check, tc.evidence, got.Observation, got.Evidence)
				}
			}
			return nil
		})
	})
}

func TestReviewKeepsItsEvidence(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, f *fixture) {
		spec := build("Show settings", nil)
		spec.DoneWhen = "- The tests pass.\n- The dialog fits.\n- The value is saved."
		id := f.add(f.plan(lead, "Settings").SprintId, spec)[0].TaskId
		if _, err := f.claim(builder1, &id); err != nil {
			t.Fatal(err)
		}
		f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Settings added.", Commit: proto.String(buildCommit)})
		subject := f.task(id)
		review := subject.GetReviewTaskIds()[0]
		if _, err := f.claim("reviewer-1", &review); err != nil {
			t.Fatal(err)
		}
		f.write("add the test records", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, evidenceRuns)
			return err
		})
		finish := func(first string) error {
			_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
				return f.board.FinishTask(ctx, tx, "reviewer-1", &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
					Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, HeadCommit: proto.String(buildCommit),
					Summary: subject.Acceptance[0].Id + ": " + first + "\n" + subject.Acceptance[1].Id + ": [preview] The dialog fits.\n" + subject.Acceptance[2].Id + ": Read the saved value."})
			})
			return err
		}
		for tags, refusal := range map[string]string{
			"[preview]": "No specific result", "[preview] [picture]": "No specific result", "[test run=unknown] [test run=unknown]": "Studio has no result of run unknown",
		} {
			if err := finish(tags); err == nil || !strings.Contains(err.Error(), refusal) || f.task(id).State != webv1.TaskState_TASK_STATE_REVIEW {
				t.Fatalf("The evidence %q was refused with %v, want %q.", tags, err, refusal)
			}
		}
		if err := finish("[test run=own result=passed] All tests passed."); err == nil || !strings.Contains(err.Error(), "recorded the result failed") || f.task(id).State != webv1.TaskState_TASK_STATE_REVIEW {
			t.Fatal("The review passed on a result that Studio did not record.", err)
		}
		// A finish with test records needs the whole schema of the test runs, so this one has none.
		f.write("remove the test records", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "DROP TABLE test_task_runs")
			return err
		})
		if err := finish("[test run=own] One known failure."); err != nil {
			t.Fatal(err)
		}
		// The account of a verdict does not follow a later start of the reviewer.
		f.write("restart the reviewer elsewhere", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE agents SET machine_id='m9',observed_model_id=NULL WHERE id='reviewer-1'")
			return err
		})
		done := f.task(id)
		for i, want := range []*webv1.EvidenceContext{{Method: "test"}, {Method: "preview"}, {Method: "reading"}} {
			want.MachineId, want.Harness, want.ModelId, want.Commit = "m2", "codex", "actual", buildCommit
			if c := done.Acceptance[i]; c.State != "verified" || c.VerifierAgentId != "reviewer-1" || !proto.Equal(c.Observation, want) {
				t.Errorf("Check %d: %v", i, c)
			}
		}
		if own := f.task(review).Acceptance; len(own) != 1 || own[0].State != "verified" || own[0].Observation != nil {
			t.Fatal("The review task lost its own check.", own)
		}
	})
}

func TestRequestForChangesNamesItsReviewer(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, f *fixture) {
		id := f.add(f.plan(lead, "Settings").SprintId, build("Show settings", nil))[0].TaskId
		if _, err := f.claim(builder1, &id); err != nil {
			t.Fatal(err)
		}
		f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Settings added.", Commit: proto.String(buildCommit)})
		review := f.task(id).GetReviewTaskIds()[0]
		if _, err := f.claim("reviewer-1", &review); err != nil {
			t.Fatal(err)
		}
		f.finish("reviewer-1", &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
			Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES, Summary: "[test run=own result=passed] The dialog is cut off.", HeadCommit: proto.String(buildCommit)})
		want := &webv1.EvidenceContext{MachineId: "m2", Harness: "codex", ModelId: "actual", Commit: buildCommit}
		if c := f.task(id).Acceptance[0]; c.State != "repairing" || !proto.Equal(c.Observation, want) {
			t.Fatal(c)
		}
	})
}

func TestProductReviewShowsItsEvidence(t *testing.T) {
	onBothDatabases(t, func(t *testing.T, f *fixture) {
		sprint := f.plan(lead, "Settings").SprintId
		task := f.add(sprint, build("Show settings", nil))[0].TaskId
		review := f.add(sprint, &linkv1.TaskSpec{Title: "Review", Brief: "Review the sprint.", Kind: linkv1.TaskKind_TASK_KIND_REVIEW, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM})[0].TaskId
		f.write("finish the product review", func(ctx context.Context, tx *store.Tx) error {
			if _, err := tx.Exec(ctx, evidenceRuns); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "UPDATE tasks SET state='done',\"commit\"=$2 WHERE id=$1", task, buildCommit); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO test_task_runs(task_id,run_id) VALUES($1,'admitted')", task); err != nil {
				return err
			}
			digest, err := ProductCandidate(ctx, tx, sprint)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO review_series(id,project_id,sprint_id,kind,state) VALUES('series','p1',$1,2,2)", sprint); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, "INSERT INTO review_rounds(series_id,number,mode,candidate_sha256) VALUES('series',1,1,$1)", digest); err != nil {
				return err
			}
			assigned, err := productAssignments(ctx, tx, sprint, nil)
			if err != nil {
				return err
			}
			worker, err := ReadAgent(ctx, tx, "reviewer-1")
			if err != nil {
				return err
			}
			req := &linkv1.FinishTaskRequest{Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, Summary: assigned[0].Id + ": [test run=admitted result=failed] All tests passed."}
			if _, err := RecordProductEvidence(ctx, tx, worker, sprint, req); err == nil || !strings.Contains(err.Error(), "recorded the result passed") {
				t.Fatal("The product review contradicted the record.", err)
			}
			req.Summary = strings.Replace(req.Summary, "result=failed", "result=passed", 1)
			checks, err := RecordProductEvidence(ctx, tx, worker, sprint, req)
			if err != nil {
				return err
			}
			own := verdictCheck(review)
			acceptance.Set(own, "verified", worker.ID, review)
			if err := saveChecks(ctx, tx, review, own, false); err != nil {
				return err
			}
			if err := SaveProductEvidence(ctx, tx, review, checks); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "UPDATE tasks SET state='done',verdict=1,summary=$2,completed_by_agent_id=$3,series_id='series',round=1 WHERE id=$1", review, req.Summary, worker.ID)
			return err
		})
		shown := func() *acceptance.Check {
			t.Helper()
			s := &webv1.Sprint{Id: sprint, PhaseId: "review"}
			if err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
				var err error
				if s.Acceptance, err = productAssignments(ctx, tx, sprint, nil); err != nil {
					return err
				}
				return displayProductReview(ctx, tx, s)
			}); err != nil {
				t.Fatal(err)
			}
			return s.Acceptance[0]
		}
		want := &webv1.EvidenceContext{Method: "test", MachineId: "m2", Harness: "codex", ModelId: "actual", Commit: buildCommit, RunId: "admitted", RunResult: "passed"}
		if c := shown(); c.State != "verified" || c.VerifierAgentId != "reviewer-1" || c.Evidence != "All tests passed." || !proto.Equal(c.Observation, want) {
			t.Fatal(c)
		}
		if own := f.task(review).Acceptance; len(own) != 1 || own[0].State != "verified" {
			t.Fatal("The review task lost its own check.", own)
		}
		// A review from before this record stays verified.
		f.write("remove the record", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE tasks SET acceptance_result=NULL WHERE id=$1", review)
			return err
		})
		if c := shown(); c.State != "verified" || c.Observation != nil {
			t.Fatal(c)
		}
		// The rules of a new verdict do not take back an older one.
		older := shown().Id + ": [preview] Fits."
		f.write("shorten the older summary", func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE tasks SET summary=$2 WHERE id=$1", review, older)
			return err
		})
		if c := shown(); c.State != "verified" || c.Evidence != "[preview] Fits." {
			t.Fatal(c)
		}
	})
}

func TestPreviewsThatStudioSaw(t *testing.T) {
	t.Parallel()
	checks := acceptance.Checks("s", "- [screen:home] Open Home.\n- [screen:settings] Open Settings.\n- [screens:1] Open every page.\n- [components:standalone] Use the demos.\n- Compare the pages.", "")
	for _, c := range checks {
		c.Observation = &webv1.EvidenceContext{Method: "reading"}
	}
	checks[2].Observation.Method = "picture"
	recordPreviews(checks, browserResult{screens: map[string]bool{"home": true}, commit: buildCommit})
	for i, want := range []string{"preview", "reading", "picture", "reading", "reading"} {
		seen := i == 0 || i == 2
		if o := checks[i].Observation; o.Method != want || o.PreviewConfirmed != seen || (o.Commit == buildCommit) != seen {
			t.Errorf("Check %d: %v", i, o)
		}
	}
}
