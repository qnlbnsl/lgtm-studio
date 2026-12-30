package testruns

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/acceptance"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
	"google.golang.org/protobuf/proto"
)

func newTaskGate(t *testing.T, kind linkv1.TaskKind) (*fixture, *linkv1.TestSource, *linkv1.FinishTaskRequest, func() error) {
	t.Helper()
	return taskGateFixture(t, newFixture(t, "test_pool_gate"), kind)
}

func taskGateFixture(t *testing.T, f *fixture, kind linkv1.TaskKind) (*fixture, *linkv1.TestSource, *linkv1.FinishTaskRequest, func() error) {
	t.Helper()
	if err := f.store.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(), projects.Migrations(),
		agents.Migrations(), board.Migrations(), workflow.Migrations(), Migrations()); err != nil {
		t.Fatal(err)
	}
	sprintID, taskID, workerID := newID(t), newID(t), newID(t)
	tree := strings.Repeat("a", 40)
	source := poolSource(t, f)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		sum, err := workflow.Keep(ctx, tx, workflow.Shipped())
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
INSERT INTO agents (id, project_id, machine_id, name, harness, permission_level, state, start_id, run_id,
    active_turn, last_turn, holds_folder, last_item_number, thread_revision, state_thread_revision, role, task, started_by_agent_id)
VALUES ($1, $2, $3, 'Builder', 'claude', 3, 'idle', $4, $5, NULL, 1, true, 1, 1, 1, 'builder', 'Build it.', $6)`,
			workerID, f.project, f.agentMachine, newID(t), newID(t), f.agent); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sprints
(id, project_id, repository_id, number, name, goal, priority, phase_id, lane, rank, depends_on, plan, workflow_sha256, last_task_number)
VALUES ($1, $2, $3, 1, 'Sprint', 'Build', 1, 'build', 1, 1, $5, '', $4, 1)`, sprintID, f.project, f.repository, sum, []string{}); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO tasks
(id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity, state, holder_agent_id, added_by_owner)
VALUES ($1, $2, $3, 1, 'Build', 'Build it.', $4, $6, $6, '', 1, 'claimed', $5, false)`,
			taskID, f.project, sprintID, int32(kind), workerID, []string{})
		return err
	})
	b := board.New(f.store, nil, nil)
	req := &linkv1.FinishTaskRequest{TaskId: taskID, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
		Summary: "Built.", Commit: proto.String(strings.Repeat("b", 40)), TreeId: &tree}
	finish := func() error {
		var refused error
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := b.FinishTask(ctx, tx, workerID, req)
			var refusal *board.Refusal
			if errors.As(err, &refusal) {
				refused = err
				return nil
			}
			return err
		})
		return refused
	}
	return f, source, req, finish
}

func TestBuildFinishRequiresPassedTree(t *testing.T) {
	t.Parallel()
	f, source, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	var refusal *board.Refusal
	if err := finish(); !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED {
		t.Fatalf("Finishing without a passed run gave %v.", err)
	}
	lister := f.addMachine(t, "alpha", "linux", "amd64", true)
	source.WithChanges = true
	runID := startPoolLeg(t, f, source, lister, []string{"pkg TestA"})
	if err := f.part.pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	finishPoolPart(t, f, lister, f.commands.take(lister)[0].GetRunTestPart(), 1500)
	if err := finish(); err != nil {
		t.Fatalf("Finishing with a passed run of the same tree gave %v.", err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var brief string
		err := tx.QueryRow(ctx, `SELECT brief FROM tasks WHERE subject_task_id = $1`, req.TaskId).Scan(&brief)
		if err == nil && (!strings.Contains(brief, runID) || !strings.Contains(brief, "1.5s")) {
			t.Errorf("The review briefly reported %q.", brief)
		}
		return err
	})
}

// A reviewer that names the commit it reviewed did not write it, so the review needs no passed run
// (issue 2569). Its own commit or its own changed files still do.
func TestReviewFinishNamesTheReviewedCommit(t *testing.T) {
	t.Parallel()
	_, req, finish := newReviewGate(t)
	refuse := func(why string) {
		t.Helper()
		var refusal *board.Refusal
		if err := finish(); !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED {
			t.Fatalf("%s gave %v.", why, err)
		}
	}
	reviewed := req.Commit
	req.Commit = proto.String(strings.Repeat("c", 40))
	refuse("A review with a commit of its own")
	req.Commit, req.FilesChanged = reviewed, []string{"api/data.go"}
	refuse("A review that changed a file")
	req.FilesChanged = nil
	tree := req.TreeId
	req.TreeId = nil
	refuse("A review whose checkout is changed or at another commit")
	req.TreeId = tree
	if err := finish(); err != nil {
		t.Fatalf("A review that names the reviewed commit gave %v.", err)
	}
}

// reviewEvidence returns the summary of a passed review: one line for each check of its subject.
func reviewEvidence(t *testing.T, ctx context.Context, tx *store.Tx, review string) string {
	t.Helper()
	var id, title, doneWhen string
	if err := tx.QueryRow(ctx, "SELECT s.id, s.title, s.done_when FROM tasks r JOIN tasks s ON s.id = r.subject_task_id WHERE r.id = $1", review).Scan(&id, &title, &doneWhen); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, check := range acceptance.Checks("task/"+id, doneWhen, title) {
		lines = append(lines, check.Id+": The tests fail for the right reason.")
	}
	return strings.Join(lines, "\n")
}

// newReviewGate returns the finish of a review whose subject waits at the commit of the request.
func newReviewGate(t *testing.T) (*fixture, *linkv1.FinishTaskRequest, func() error) {
	t.Helper()
	f, _, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_REVIEW)
	subject := newID(t)
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO tasks
(id, project_id, sprint_id, number, title, brief, kind, files, depends_on, done_when, complexity, state, holder_agent_id, added_by_owner, commit)
SELECT $1, project_id, sprint_id, 2, 'Tests', 'Write the tests.', $3, '{}', '{}', '', 1, 'review', $4, false, $5 FROM tasks WHERE id = $2`,
			subject, req.TaskId, int32(linkv1.TaskKind_TASK_KIND_TESTS), f.agent, req.GetCommit())
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE tasks SET subject_task_id = $2 WHERE id = $1", req.TaskId, subject)
		return err
	})
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		req.Summary = reviewEvidence(t, ctx, tx, req.TaskId)
		return nil
	})
	req.Verdict, req.Grade = linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, proto.Uint32(10)
	return f, req, finish
}

// With tests turned off no gate looks at the tree, so the finish itself checks that the reviewer had
// the named commit checked out. A review without a commit makes no such claim.
func TestReviewWithoutTestsStillNeedsTheReviewedCheckout(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name         string
		commit, tree *string
		files        []string
		boundary     bool
		done         bool
	}{
		{"clean checkout", proto.String(strings.Repeat("b", 40)), proto.String(strings.Repeat("a", 40)), nil, false, true},
		{"no commit", nil, nil, nil, false, true},
		{"read-only boundary", proto.String(strings.Repeat("b", 40)), nil, nil, true, true},
		{"missing tree", proto.String(strings.Repeat("b", 40)), nil, nil, false, false},
		{"malformed tree", proto.String(strings.Repeat("b", 40)), proto.String("dirty"), nil, false, false},
		{"missing tree with files", proto.String(strings.Repeat("b", 40)), nil, []string{"api/data.go"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, req, finish := newReviewGate(t)
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				w := workflow.Shipped()
				on := []byte(`"tests": true`)
				if bytes.Count(w.Body, on) != 1 {
					t.Fatal("The shipped workflow does not turn tests on once.")
				}
				w.Body = bytes.Replace(w.Body, on, []byte(`"tests": false`), 1)
				w.SHA256 = sha256.Sum256(w.Body)
				sum, err := workflow.Keep(ctx, tx, w)
				if err != nil {
					return err
				}
				if _, err = tx.Exec(ctx, "UPDATE sprints SET workflow_sha256 = $1", sum); err != nil {
					return err
				}
				_, err = tx.Exec(ctx, "UPDATE tasks SET read_only_boundary = $2 WHERE id = $1", req.TaskId, tc.boundary)
				return err
			})
			req.Commit, req.TreeId, req.FilesChanged = tc.commit, tc.tree, tc.files
			if err := finish(); (err == nil) != tc.done {
				t.Fatalf("The finish gave %v.", err)
			}
			want := "review"
			if tc.done {
				want = "done"
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var state string
				err := tx.QueryRow(ctx, "SELECT s.state FROM tasks s JOIN tasks r ON r.subject_task_id = s.id WHERE r.id = $1", req.TaskId).Scan(&state)
				if err == nil && state != want {
					t.Errorf("The reviewed task is %s, want %s.", state, want)
				}
				return err
			})
		})
	}
}

// A run belongs to a tree, not to the agent that requested it. A different task
// can have the same tree but a different worktree base and different changed files.
func TestTaskGateMatchesTheChange(t *testing.T) {
	t.Parallel()
	const definition = `{"suites":[
		{"key":"unit","kind":"go","paths":["**/*.go"],"os":["linux","macos"]},
		{"key":"store","kind":"go","paths":["store",":!store/docs"]},
		{"key":"web","kind":"playwright","paths":["web"]}
	]}`
	f, _, req, finish := newTaskGate(t, linkv1.TaskKind_TASK_KIND_BUILD)
	req.FilesChanged = []string{"store/data.go"}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE tasks SET files = '{store/data.go}' WHERE id = $1`, req.TaskId); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE test_definitions SET definition = $1, sha256 = sha256(convert_to($1, 'UTF8'))`, definition)
		return err
	})
	// Each attempt adds a separate run. A finish must never combine legs across runs.
	add := func(id string, paths []string, legs ...string) {
		t.Helper()
		f.write(t, func(ctx context.Context, tx *store.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO test_runs
(id, repository_id, class, scope, tree_id, with_changes, source_bytes, source_sha256, definition, definition_sha256,
 definition_differs, changed_paths_known, changed_paths, state, finished_at)
SELECT $1, repository_id, 'check', 1, $2, true, 1, sha256('x'), definition, sha256, false, $3, coalesce($4::text[], '{}'), 'passed', clock_timestamp()
FROM test_definitions`, id, req.GetTreeId(), paths != nil, paths)
			if err != nil {
				return err
			}
			for i, leg := range legs {
				suite, rest, _ := strings.Cut(leg, "/")
				os, _, skip := strings.Cut(rest, "/")
				state := "passed"
				if skip {
					state = "not_affected"
				}
				if _, err := tx.Exec(ctx, `INSERT INTO test_legs (run_id, suite_key, os, position, state, test_budget_ms)
VALUES ($1, $2, $3, $4, $5, 20000)`, id, suite, os, i, state); err != nil {
					return err
				}
			}
			return nil
		})
	}
	refuse := func(why string) {
		t.Helper()
		var refusal *board.Refusal
		if err := finish(); !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED {
			t.Fatalf("%s gave %v.", why, err)
		}
	}
	add("unrelated", []string{"web/main.ts"}, "web/linux")
	refuse("An unrelated change")
	req.FilesChanged = nil
	refuse("An unrelated task with the changed files omitted")
	req.FilesChanged = []string{"store/data.go"}
	add("other-file", []string{"store/other.go"}, "unit/linux", "unit/macos", "store/linux")
	refuse("Another file in the same suites")
	add("unknown", nil, "web/linux")
	refuse("One chosen suite with unknown paths")
	add("empty", []string{}, "unit/linux/skip")
	refuse("No tests ran")
	add("partial", req.FilesChanged, "unit/linux", "unit/macos")
	add("missing-os", req.FilesChanged, "unit/linux", "store/linux")
	refuse("Incomplete runs")
	add("skipped", req.FilesChanged, "unit/linux", "unit/macos/skip", "store/linux")
	refuse("A required leg did not run")
	add("extra", req.FilesChanged, "unit/linux", "unit/macos", "store/linux", "web/linux")
	refuse("An extra suite ran")
	add("old", req.FilesChanged, "unit/linux", "unit/macos", "store/linux")
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE test_definitions SET definition = definition || ' ', sha256 = sha256(convert_to(definition || ' ', 'UTF8'))`)
		return err
	})
	refuse("The definition changed")
	add("exact", req.FilesChanged, "store/linux", "web/linux/skip", "unit/macos", "unit/linux")
	add("later", req.FilesChanged, "web/linux")
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	f.write(t, func(ctx context.Context, tx *store.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, "SELECT run_id FROM test_task_runs WHERE task_id = $1", req.TaskId).Scan(&id); err != nil {
			return err
		}
		if id != "exact" {
			t.Errorf("The gate recorded %q.", id)
		}
		return nil
	})
}

func TestOtherAndTestsTaskEvidence(t *testing.T) {
	t.Parallel()
	for _, kind := range []linkv1.TaskKind{linkv1.TaskKind_TASK_KIND_OTHER, linkv1.TaskKind_TASK_KIND_TESTS} {
		t.Run(kind.String(), func(t *testing.T) {
			t.Parallel()
			f, source, req, finish := newTaskGate(t, kind)
			req.FilesChanged = []string{"pkg/data_test.go"}
			source.ChangedPathsKnown, source.ChangedPaths = true, req.FilesChanged
			assertHeld := func() {
				t.Helper()
				var refusal *board.Refusal
				if err := finish(); !errors.As(err, &refusal) || refusal.Kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_TESTS_NOT_PASSED {
					t.Fatalf("Without evidence the task finished with %v.", err)
				}
			}
			assertHeld()
			runner := f.addMachine(t, "alpha", "linux", "amd64", true)
			run := func(outcome linkv1.TestItemOutcome) string {
				t.Helper()
				id := startPoolLeg(t, f, source, runner, []string{"pkg TestData"})
				if err := f.part.pass(t.Context()); err != nil {
					t.Fatal(err)
				}
				part := f.commands.take(runner)[0].GetRunTestPart()
				f.report(t, runner, f.part.testResults, &linkv1.Event{Report: &linkv1.Event_TestResults{TestResults: &linkv1.TestResults{
					JobId: part.GetJobId(), Results: []*linkv1.TestItemResult{{Item: "pkg TestData", Outcome: outcome}},
				}}})
				f.report(t, runner, f.part.testPartEnded, &linkv1.Event{Report: &linkv1.Event_TestPartEnded{TestPartEnded: &linkv1.TestPartEnded{
					JobId: part.GetJobId(), ResultCount: 1,
				}}})
				return id
			}
			id := run(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_PASSED)
			if kind == linkv1.TaskKind_TASK_KIND_TESTS {
				assertHeld()
				run(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_MISSING)
				assertHeld()
				id = run(linkv1.TestItemOutcome_TEST_ITEM_OUTCOME_FAILED)
			}
			if err := finish(); err != nil {
				t.Fatal(err)
			}
			f.write(t, func(ctx context.Context, tx *store.Tx) error {
				var brief string
				if err := tx.QueryRow(ctx, "SELECT brief FROM tasks WHERE subject_task_id = $1", req.TaskId).Scan(&brief); err != nil {
					return err
				}
				if !strings.Contains(brief, id) || (kind == linkv1.TaskKind_TASK_KIND_TESTS && strings.Contains(brief, "Test run "+id+" passed")) {
					t.Errorf("The review brief misreports the evidence: %s", brief)
				}
				return nil
			})
		})
	}
}
