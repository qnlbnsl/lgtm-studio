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

// The review of a single task takes a summary as reviewers write it, with findings beside it (issue
// 2714). The findings travel with the summary, and a pass still needs the evidence of every check.
func TestTaskReviewWithFindingsAndExplanation(t *testing.T) {
	t.Parallel()
	for name, fixture := range map[string]func(*testing.T) *fixture{"SQLite": personalWorkflow, "PostgreSQL": newFixture} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testTaskReviewFindings(t, fixture(t))
		})
	}
}

func testTaskReviewFindings(t *testing.T, f *fixture) {
	f.write("add the reviewer", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents (id, project_id, machine_id, name, role, started_by_agent_id, harness, model_id, effort_id, state) VALUES ('reviewer-1','p1','m1','Reviewer','reviewer','lead-1','codex','gpt','high','idle')`)
		return err
	})
	spec := build("Store and retrieve", []string{"store.go"})
	spec.DoneWhen = "- Store a record\n- Read the saved record\n- Refuse a blank record"
	task := f.add(f.plan(lead, "Verify").GetSprintId(), spec)[0].GetTaskId()
	if _, err := f.claim(builder1, &task); err != nil {
		t.Fatal(err)
	}
	submit := func() string {
		t.Helper()
		f.finish(builder1, &linkv1.FinishTaskRequest{TaskId: task, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, Summary: "Handled writes and reads."})
		ids := f.task(task).GetReviewTaskIds()
		id := ids[slices.IndexFunc(ids, func(id string) bool { return f.task(id).GetState() == webv1.TaskState_TASK_STATE_QUEUED })]
		if _, err := f.claim("reviewer-1", &id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	finish := func(id string, verdict linkv1.ReviewVerdict, summary string, findings ...*linkv1.Finding) error {
		_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
			return f.board.FinishTask(ctx, tx, "reviewer-1", &linkv1.FinishTaskRequest{TaskId: id, Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE,
				Summary: summary, Verdict: verdict, Grade: proto.Uint32(8), Findings: findings})
		})
		return err
	}
	read := func(id string) string {
		return must(f, "read_task", func(ctx context.Context, tx *store.Tx) (*linkv1.ReadTaskResult, error) {
			return f.board.ReadTask(ctx, tx, lead, &linkv1.ReadTaskRequest{TaskId: id})
		}).GetSummary()
	}
	holds := func(where, text string, parts ...string) {
		t.Helper()
		for _, part := range parts {
			if !strings.Contains(text, part) {
				t.Errorf("%s lacks %q:\n%s", where, part, text)
			}
		}
	}
	const pass, changes = linkv1.ReviewVerdict_REVIEW_VERDICT_PASS, linkv1.ReviewVerdict_REVIEW_VERDICT_CHANGES
	major := &linkv1.Finding{Severity: linkv1.FindingSeverity_FINDING_SEVERITY_MAJOR, Text: "A blank record is saved."}
	minor := &linkv1.Finding{Statement: "E3", RiskScore: proto.Uint32(40), Text: "The error text\nnames no field."}

	// The first review asks for changes. Its long summary does not push the finding out of the post.
	first := submit()
	if err := finish(first, changes, "**Verdict: changes**\n"+strings.Repeat("The blank record was saved again.\n", 400), major, minor); err != nil {
		t.Fatalf("A request for changes with findings was refused: %v", err)
	}
	holds("The saved review", read(first), "- major: A blank record is saved.", "- minor, E3: The error text names no field.", "**Verdict: changes**")
	heard := ""
	for _, post := range f.readPosts(builder1, true) {
		heard += post.GetText() + "\n"
	}
	holds("The builder's post", heard, "asks for changes", "- major: A blank record is saved.", "**Verdict: changes**", "read_task "+first)

	second := submit()
	checks := f.task(task).GetAcceptance()
	if len(checks) != 3 {
		t.Fatalf("The task has the checks %v.", checks)
	}
	evidence := func(i int) string { return checks[i].Id + ": Ran the test of check " + checks[i].Label + "." }
	holds("The brief", f.task(second).GetBrief(), "Other lines are kept as your explanation", "A pass takes only minor findings")

	// One refusal names each missing check, each other problem and the format.
	err := finish(second, pass, "Verdict: pass\n"+evidence(0)+"\n"+evidence(0)+"\n0123456789abcdef-1: A result of another task.", major)
	if err == nil {
		t.Fatal("A pass with missing evidence and a major finding was accepted.")
	}
	holds("The refusal", err.Error(), checks[1].Id, checks[2].Id, "More than one line for "+checks[0].Id, "0123456789abcdef-1",
		"<identifier>: <evidence>", "A pass takes only minor findings")
	// A finding never stands in for the evidence of a check.
	if finish(second, pass, evidence(0)+"\n"+evidence(1), &linkv1.Finding{Severity: linkv1.FindingSeverity_FINDING_SEVERITY_MINOR, Text: evidence(2)}) == nil {
		t.Fatal("A finding counted as evidence.")
	}
	all := evidence(0) + "\n" + evidence(1) + "\n" + evidence(2)
	if finish(second, pass, all, major) == nil || finish(second, pass, all, &linkv1.Finding{RiskScore: proto.Uint32(ReviewMajor), Text: "It loses data."}) == nil {
		t.Fatal("A pass with a major finding was accepted.")
	}
	if err := finish(second, pass, all, &linkv1.Finding{Text: "It has no severity."}); err == nil || !strings.Contains(err.Error(), "minor, major or blocker: 1") {
		t.Fatalf("A finding without a severity got %v.", err)
	}
	if got := f.task(task); got.GetState() != webv1.TaskState_TASK_STATE_REVIEW {
		t.Fatalf("A refused pass moved the task to %v.", got.GetState())
	}

	summary := "**Verdict: pass**\n\n## Acceptance checks\n\n" + evidence(0) + "\n- `" + checks[1].Id + "`: Read the same row back.\n  The row had every field.\n" +
		"**" + checks[2].Id + ":** The call returned an error.\n\n## Notes\n\nI ran the whole package. Coverage: 81 percent."
	if err := finish(second, pass, summary, minor); err != nil {
		t.Fatalf("A pass with a verdict line, headings and a minor finding was refused: %v", err)
	}
	got := f.task(task)
	if got.GetState() != webv1.TaskState_TASK_STATE_DONE || got.GetAcceptance()[1].GetEvidence() != "Read the same row back." ||
		got.GetAcceptance()[2].GetEvidence() != "The call returned an error." || got.GetAcceptance()[2].GetState() != "verified" {
		t.Fatalf("The passed task is %v with the checks %v.", got.GetState(), got.GetAcceptance())
	}
	holds("The saved review", read(second), "- minor, E3: The error text names no field.", "**Verdict: pass**", "Coverage: 81 percent.")
	told := ""
	for _, post := range f.readPosts(lead, true) {
		told += post.GetText() + "\n"
	}
	holds("The lead's post", told, "- minor, E3: The error text names no field.", "**Verdict: pass**")
}
