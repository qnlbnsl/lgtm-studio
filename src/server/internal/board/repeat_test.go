package board

import (
	"context"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// A repeated request wakes nobody, whatever its label. It may be sent again after the answer, and
// an action also after a quarter of an hour.
func TestRepeatedPostWakesNobody(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var wakes wakeRecorder
	wakes.install(f)
	send := func(kind linkv1.PostKind, reply bool, text string) (*linkv1.PostResult, error) {
		return f.post(builder1, &linkv1.PostRequest{ToLead: true, Kind: kind, Text: text, NeedsReply: reply, ActionRequired: !reply})
	}
	sent := func(what string, result *linkv1.PostResult, err error) *linkv1.PostResult {
		t.Helper()
		if err != nil || len(wakes.take()) != 1 {
			t.Fatalf("%s did not wake the lead once: %v", what, err)
		}
		return result
	}
	repeated := func(what string, _ *linkv1.PostResult, err error) {
		t.Helper()
		if !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) || len(wakes.take()) != 0 {
			t.Fatalf("%s was not refused, or it woke the lead: %v", what, err)
		}
	}
	const question, request, blocked, handoff = linkv1.PostKind_POST_KIND_QUESTION, linkv1.PostKind_POST_KIND_REQUEST,
		linkv1.PostKind_POST_KIND_BLOCKED, linkv1.PostKind_POST_KIND_HANDOFF
	try := func(check func(string, *linkv1.PostResult, error), what string, kind linkv1.PostKind, reply bool, text string) {
		t.Helper()
		result, err := send(kind, reply, text)
		check(what, result, err)
	}
	result, err := send(question, true, "Which table holds the claims?")
	first := sent("The question", result, err)
	try(repeated, "The same question", question, true, "Which table holds the claims?")
	try(repeated, "The question as an urgent blocker", blocked, false, "WHICH table holds  the claims?!")
	try(repeated, "The question as a request", request, true, "Which table holds the claims")
	try(func(what string, r *linkv1.PostResult, err error) { sent(what, r, err) }, "Another question", question, true, "Which table holds the posts?")
	result, err = f.post(lead, &linkv1.PostRequest{Kind: linkv1.PostKind_POST_KIND_ANSWER, Text: "The table tasks.", ReplyToPostId: &first.PostId})
	sent("The answer", result, err)
	result, err = send(question, true, "Which table holds the claims?")
	sent("The question after its answer", result, err)

	result, err = send(handoff, false, "Merge the parser.")
	action := sent("The action", result, err)
	try(repeated, "The same action", handoff, false, "Merge the parser.")
	f.write("Age the action", func(ctx context.Context, tx *store.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE posts SET sent_at = sent_at - interval '16 minutes' WHERE id = $1", action.GetPostId())
		return err
	})
	result, err = send(handoff, false, "Merge the parser.")
	sent("The action after a quarter of an hour", result, err)
}

// A build or tests task leaves the commit that holds its work, also with the tests of the project
// off. Work that names changed files does too. A task that changes nothing by its kind does not, and its review reads the head of the checkout.
func TestCompletionNamesItsCommit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		kind    linkv1.TaskKind
		files   []string
		worker  string
		refused bool
	}{
		{"build", linkv1.TaskKind_TASK_KIND_BUILD, nil, builder1, true},
		{"tests", linkv1.TaskKind_TASK_KIND_TESTS, nil, tester, true},
		{"other with changes", linkv1.TaskKind_TASK_KIND_OTHER, []string{"notes.go"}, builder1, true},
		{"other without changes", linkv1.TaskKind_TASK_KIND_OTHER, nil, builder1, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			spec := build("notes", []string{"notes.go"})
			spec.Kind = c.kind
			task := f.add(f.plan(lead, "Notes").GetSprintId(), spec)[0].GetTaskId()
			if _, err := f.claim(c.worker, nil); err != nil {
				t.Fatal(err)
			}
			finish := func(commit, tree *string) error {
				_, err := call(f, func(ctx context.Context, tx *store.Tx) (*linkv1.FinishTaskResult, error) {
					return f.board.FinishTask(ctx, tx, c.worker, &linkv1.FinishTaskRequest{TaskId: task, Summary: "Wrote the notes.",
						Outcome: linkv1.TaskOutcome_TASK_OUTCOME_COMPLETE, FilesChanged: c.files, Commit: commit, TreeId: tree, HeadCommit: new(strings.Repeat("d", 40))})
				})
				return err
			}
			err := finish(nil, nil)
			if !c.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) {
				t.Fatalf("A completion without a commit returned %v, want a refusal.", err)
			}
			commit := "0123456789012345678901234567890123456789"
			// The runner sends no tree for a commit that is missing, stale or beside uncommitted work.
			if err := finish(&commit, nil); !isRefusal(err, linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_INVALID_REQUEST) {
				t.Fatalf("A commit that the runner did not find returned %v, want a refusal.", err)
			}
			if err := finish(&commit, new(strings.Repeat("c", 40))); err != nil {
				t.Fatal(err)
			}
		})
	}
}
