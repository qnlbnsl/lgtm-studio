package testruns

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// The accepted property comes from the task's run, not the newest check
// that an arbitrary agent happens to have submitted in the repository.
func TestStatementPropertyAdmissionAndStaleness(t *testing.T) {
	t.Parallel()
	f, _, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	m := mutationFixtures()[0]
	runner := f.addMachine(t, "runner", "linux", "amd64", true)
	reviewer, subject := newID(t), req.TaskId
	var sprint string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if err := tx.QueryRow(ctx, `UPDATE sprints SET statements='{1,2,3,5}' RETURNING id`).Scan(&sprint); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO project_stages (project_id,repository_id,phase_id,workflow_sha256,end_result_agreed,
                            end_result_revision,agreed_revision,agreed_at)
SELECT project_id,repository_id,'build',workflow_sha256,true,2,1,clock_timestamp() FROM sprints`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO end_result_statements (project_id,number,text,revision,exclusion,removed) VALUES
($1,1,'The greater number wins.',1,false,false),
($1,2,'Excluded.',1,true,false),
($1,3,'Removed.',1,false,true),
($1,4,'A different sprint.',1,false,false),
($1,5,'A newer draft.',2,false,false)`, f.project); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id,project_id,machine_id,name,harness,permission_level,state,start_id,run_id,
 active_turn,last_turn,holds_folder,last_item_number,thread_revision,state_thread_revision,role,task,started_by_agent_id)
VALUES ($1,$2,$3,'Reviewer','codex',3,'idle',$4,$5,NULL,1,true,1,1,1,'reviewer','Verify.',$6)`, reviewer, f.project, f.agentMachine, newID(t), newID(t), f.agent); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE test_definitions SET definition=$1,sha256=sha256(convert_to($1,'UTF8'))`, m.definition)
		return err
	})
	tree := strings.Repeat("c", 40)
	archive := m.archive(t)
	if _, err := f.upload(t, f.header(tree, archive), archive); err != nil {
		t.Fatal(err)
	}
	source := &linkv1.TestSource{TreeId: tree, ChangedPathsKnown: true, ChangedPaths: []string{m.path}}
	req.TreeId, req.FilesChanged = &tree, source.ChangedPaths
	runID := startPoolLeg(t, f, source, runner, []string{m.item})
	next := func() *linkv1.Command {
		t.Helper()
		if err := f.part.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		commands := f.commands.take(runner)
		if len(commands) != 1 {
			t.Fatal(commands)
		}
		return commands[0]
	}
	finishPoolPart(t, f, runner, next().GetRunTestPart(), 1)
	child := next().GetListTests()
	f.report(t, runner, f.part.testsListed, &linkv1.Event{Report: &linkv1.Event_TestsListed{TestsListed: &linkv1.TestsListed{
		JobId: child.GetJobId(), Pages: 1, ItemCount: 1, Items: []string{m.item},
	}}})
	part := next().GetRunTestPart()
	output := "--- FAIL: TestHigher (0.01s)"
	f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
		JobId: part.GetJobId(), Results: []*linkv1.TestItemResult{{Item: m.item, Outcome: linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED, Output: &output}},
	}}})
	f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
		JobId: part.GetJobId(), ResultCount: 1,
	}}})
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	b := board.New(f.store, nil, nil)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var accepted int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM test_statement_properties").Scan(&accepted); err != nil {
			return err
		}
		if accepted != 0 {
			t.Fatal("A pending review already established the property")
		}
		var review string
		if err := tx.QueryRow(ctx, `UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE subject_task_id=$2 RETURNING id`, reviewer, subject).Scan(&review); err != nil {
			return err
		}
		_, err := b.FinishTask(ctx, tx, reviewer, &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: reviewEvidence(t, ctx, tx, review), Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS})
		return err
	})
	checkSnapshot := func() {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			var total, matching int
			digest := func(name string) string {
				sum := sha256.Sum256([]byte(m.files[name]))
				return hex.EncodeToString(sum[:])
			}
			err := tx.QueryRow(ctx, `
SELECT count(*), count(*) FILTER (WHERE statement_number=1 AND statement_revision=1
    AND statement_text='The greater number wins.' AND source_path='logic.go'
    AND task_id=$1 AND run_id=$2 AND mutation_run_id=$3 AND source_sha256=$4
    AND line_number=2 AND original='>' AND replacement='<='
    AND test_hashes->>'logic_test.go'=$5 AND cardinality(caught_by)=1)
FROM test_statement_properties`, subject, runID, child.GetRunId(), digest("logic.go"), digest("logic_test.go")).Scan(&total, &matching)
			if err == nil && (total != 1 || matching != 1) {
				t.Fatalf("Got %d snapshots and %d matched", total, matching)
			}
			return err
		})
	}
	checkSnapshot()

	// A later tree deletes the covered file. Its tests still pass on the
	// fixture runner, but no new mutation can be planted in the absent file.
	req.TaskId = newID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sprints SET last_task_number=3 WHERE id=$1", sprint); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
INSERT INTO tasks (id,project_id,sprint_id,number,title,brief,kind,files,depends_on,done_when,
                   complexity,state,holder_agent_id,added_by_owner)
SELECT $1,project_id,sprint_id,3,title,brief,kind,files,depends_on,done_when,
       complexity,'claimed',completed_by_agent_id,false FROM tasks WHERE id=$2`, req.TaskId, subject)
		return err
	})
	deleted := mutationFixtures()[0]
	delete(deleted.files, m.path)
	tree = strings.Repeat("e", 40)
	archive = deleted.archive(t)
	if _, err := f.upload(t, f.header(tree, archive), archive); err != nil {
		t.Fatal(err)
	}
	source.TreeId = tree
	// Legacy runners cannot distinguish an export-ignored change from a deletion.
	startPoolLeg(t, f, source, runner, []string{m.item, "fixture TestOther"})
	finishPoolPart(t, f, runner, next().GetRunTestPart(), 1)
	requireTestHold(t, finish(), "logic.go")
	source.DeletedPathIndices = []uint32{0}
	later := startPoolLeg(t, f, source, runner, []string{m.item, "fixture TestOther"})
	finishPoolPart(t, f, runner, next().GetRunTestPart(), 1)
	// A missing fingerprint is different from a confirmed deletion. A
	// changed file cannot borrow proof from a different file in the run.
	changeHashes := func(hashes map[string]string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE test_runs SET logic_hashes=$1 WHERE id=$2", hashes, later)
			return err
		})
	}
	var deletedHashes map[string]string
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		return tx.QueryRow(ctx, "SELECT logic_hashes FROM test_runs WHERE id=$1", later).Scan(&deletedHashes)
	})
	for _, hashes := range []map[string]string{{}, {m.path: "deleted"}} {
		changeHashes(hashes)
		requireTestHold(t, finish(), "export-ignore")
	}
	changeHashes(map[string]string{m.path: strings.Repeat("1", 64)})
	requireTestHold(t, finish(), "property for statement 1 is stale")
	changeHashes(deletedHashes)
	if err := finish(); err != nil {
		t.Fatalf("A deletion still needed a mutation on the absent file: %v", err)
	}
	checkSnapshot()
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var review string
		if err := tx.QueryRow(ctx, "UPDATE tasks SET state='claimed',holder_agent_id=$1 WHERE subject_task_id=$2 RETURNING id", reviewer, req.TaskId).Scan(&review); err != nil {
			return err
		}
		_, err := b.FinishTask(ctx, tx, reviewer, &linkv1.FinishTaskRequest{TaskId: review, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: reviewEvidence(t, ctx, tx, review), Verdict: linkv1.ReviewVerdict_REVIEW_VERDICT_PASS})
		return err
	})
	move := func(held bool) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := b.MoveSprint(ctx, tx, f.agent, &linkv1.MoveSprintRequest{SprintId: sprint, ToPhaseId: "verify"})
			if !held {
				return err
			}
			var refused *board.Refusal
			if !errors.As(err, &refused) || !strings.Contains(refused.Sentence, "property for statement 1 is stale") {
				t.Fatalf("Stale admission allowed forward move or returned %v", err)
			}
			return nil
		})
	}
	changeHashes(map[string]string{})
	move(true)
	changeHashes(map[string]string{m.path: "deleted"})
	move(true)
	changeHashes(map[string]string{m.path: strings.Repeat("1", 64)})
	move(true)
	changeHashes(deletedHashes)
	move(false)
	checkSnapshot()
	// The accepted evidence survives the usual expiry of its run details.
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM test_runs WHERE id=ANY($1)", []string{runID, child.GetRunId()})
		return err
	})
	checkSnapshot()
}
