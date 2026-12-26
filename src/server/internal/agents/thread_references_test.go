package agents

import (
	"context"
	"strconv"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/teams/roles"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// The thread item of the owner's message keeps the tasks and statements that the message names,
// in the message's order, and the thread item of a delivered post keeps the post's identifier. A
// thread page and a save load both return them, so the website can show them as links.
func TestThreadItemReferences(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations()), "The Board schema could not migrate.")
	lead := f.idleLead(t, f.connected)
	work := board.New(f.db, nil, workflow.NewService(f.db))
	var taskID string
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		written, err := work.WriteEndResult(ctx, tx, lead.agent, &linkv1.WriteEndResultRequest{Statements: []*linkv1.StatementSpec{
			{Text: "The owner plans a sprint on the Board."},
			{Text: "No mobile application.", Exclusion: true},
		}})
		if err != nil {
			return err
		}
		if err := work.AgreeEndResult(ctx, tx, lead.project, written.GetRevision()); err != nil {
			return err
		}
		if _, err := work.WriteEndResult(ctx, tx, lead.agent, &linkv1.WriteEndResultRequest{ScreensChange: new(bool)}); err != nil {
			return err
		}
		sprint, err := work.PlanSprint(ctx, tx, lead.agent, &linkv1.PlanSprintRequest{Name: "Parser", Goal: "Parse the files."})
		if err != nil {
			return err
		}
		added, err := work.AddTasks(ctx, tx, lead.agent, &linkv1.AddTasksRequest{SprintId: sprint.GetSprintId(), Tasks: []*linkv1.TaskSpec{
			{Title: "Lexer", Brief: "Write the lexer.", Kind: linkv1.TaskKind_TASK_KIND_BUILD, Complexity: linkv1.WorkerComplexity_WORKER_COMPLEXITY_MEDIUM},
		}})
		if err != nil {
			return err
		}
		taskID = added.GetTasks()[0].GetTaskId()
		return nil
	})

	// A statement comes before a task, so a store that groups the references by kind fails.
	references := []*webv1.MessageReference{
		{Target: &webv1.MessageReference_StatementNumber{StatementNumber: 2}},
		{Target: &webv1.MessageReference_TaskId{TaskId: taskID}},
	}
	reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: actionMessage, References: references,
	}, actionKey(t))
	requireActionReply(t, err)

	// The lead now works, so the post steers its turn and is stored as the next item.
	const postID = "0193b6f2-7c55-7d3a-9a51-6f1d5e2c4a10"
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		woken, err := f.service.enqueueWake(ctx, tx, lead.machine, lead.agent, "", postID, "A question for you.")
		if err == nil && !woken {
			t.Error("The working lead was not woken by the post.")
		}
		return err
	})

	message, post := readThreadItem(t, f, lead.agent, reply.GetItem()), readThreadItem(t, f, lead.agent, reply.GetItem()+1)
	for _, item := range []threadItemReads{message, post} {
		for source, got := range map[string]*webv1.ThreadItem{"page": item.page, "save": item.save} {
			if got.GetKind() != webv1.ThreadItemKind_THREAD_ITEM_KIND_USER {
				t.Fatalf("The %s of item %d is %v, want a user item.", source, got.GetNumber(), got.GetKind())
			}
		}
	}
	for source, got := range map[string]*webv1.ThreadItem{"page": message.page, "save": message.save} {
		if len(got.GetReferences()) != len(references) {
			t.Errorf("The %s of the owner's message holds %d references, want %d.", source, len(got.GetReferences()), len(references))
		} else {
			for i, want := range references {
				if !proto.Equal(got.GetReferences()[i], want) {
					t.Errorf("Reference %d in the %s of the owner's message is %v, want %v.", i, source, got.GetReferences()[i], want)
				}
			}
		}
		if got.PostId != nil {
			t.Errorf("The %s of the owner's message carries the post %q, want none.", source, got.GetPostId())
		}
	}
	for source, got := range map[string]*webv1.ThreadItem{"page": post.page, "save": post.save} {
		if got.GetText() != "A question for you." {
			t.Fatalf("The %s of item %d has the text %q, want the post's text.", source, got.GetNumber(), got.GetText())
		}
		if got.GetPostId() != postID {
			t.Errorf("The %s of the delivered post carries the post %q, want %q.", source, got.GetPostId(), postID)
		}
		if len(got.GetReferences()) != 0 {
			t.Errorf("The %s of the delivered post holds %d references, want none.", source, len(got.GetReferences()))
		}
	}
}

// threadItemReads is one thread item as a thread page and a save load return it.
type threadItemReads struct{ page, save *webv1.ThreadItem }

func readThreadItem(t *testing.T, f *actionsFixture, agentID string, number uint64) threadItemReads {
	t.Helper()
	var reads threadItemReads
	err := f.db.Read(t.Context(), func(ctx context.Context, tx *store.ReadTx) error {
		page, err := readThreadPage(ctx, tx, agentID, number+1)
		if err != nil {
			return err
		}
		if items := page.GetItems(); len(items) > 0 && items[len(items)-1].GetNumber() == number {
			reads.page = items[len(items)-1]
		}
		reads.save, err = loadThreadSave(ctx, tx, agentID, strconv.FormatUint(number, 10)+"/1")
		return err
	})
	if err != nil || reads.page == nil {
		t.Fatalf("Item %d of the thread could not be read: %v", number, err)
	}
	return reads
}
