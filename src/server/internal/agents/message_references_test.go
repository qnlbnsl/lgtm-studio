package agents

import (
	"context"
	"strings"
	"testing"

	"connectrpc.com/connect"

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

// LA6's server half: the owner's message to an agent names tasks of the agent's project, and the
// agent receives each task's label, title, state and holder after the message. A reference to a
// task of no such project, or more than 16 references, is refused before anything is written.
func TestSendMessageTaskReferences(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	requireRecordsWrite(t, f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), Migrations(), workflow.Migrations(), roles.Migrations(), board.Migrations()), "The Board schema could not migrate.")
	lead := f.idleLead(t, f.connected)
	work := board.New(f.db, nil, workflow.NewService(f.db))
	var taskID string
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		// The project enters 1 Define as the write that creates a project makes it enter (issue 1894).
		if _, err := work.EnterFirstPhase(ctx, tx, lead.project); err != nil {
			return err
		}
		// The owner agrees the end result, so that the project leaves 1 Define.
		if err := work.AgreeEndResult(ctx, tx, lead.project, 0); err != nil {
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
	task := func(id string) *webv1.MessageReference {
		return &webv1.MessageReference{Target: &webv1.MessageReference_TaskId{TaskId: id}}
	}

	before := f.observe(t, lead)
	_, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: actionMessage, References: []*webv1.MessageReference{task(recordsID(t))},
	}, actionKey(t))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("A reference to an unknown task returned %v, want invalid_argument.", err)
	}
	many := make([]*webv1.MessageReference, 17)
	for i := range many {
		many[i] = task(taskID)
	}
	_, err = callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{AgentId: lead.agent, Text: actionMessage, References: many}, actionKey(t))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("Seventeen references returned %v, want invalid_argument.", err)
	}
	f.requireNoAction(t, lead, before)

	reply, err := callAction(t, f, f.client.SendMessage, &webv1.SendMessageRequest{
		AgentId: lead.agent, Text: actionMessage, References: []*webv1.MessageReference{task(taskID)},
	}, actionKey(t))
	requireActionReply(t, err)
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if reply.GetTurn() != 2 || len(prompts) != 1 {
		t.Fatalf("SendMessage replied with turn %d and queued %d prompts, want turn 2 and one prompt.", reply.GetTurn(), len(prompts))
	}
	text := prompts[0].GetPrompt().GetText()
	if !strings.HasPrefix(text, actionMessage+"\n\n") {
		t.Errorf("The delivered text does not begin with the owner's message:\n%s", text)
	}
	if want := "- Task 1.1, Lexer: queued, held by no agent."; !strings.Contains(text, want) {
		t.Errorf("The delivered text lacks the task's line %q:\n%s", want, text)
	}
}

// The wake of a post: an agent that can receive a message now receives it, and an agent that
// cannot, or whose machine is not connected, is not woken now and nothing fails. Its wake waits,
// which TestWakeWaitsForTheAgent proves.
func TestWakeAgent(t *testing.T) {
	t.Parallel()
	f := newActionsFixture(t)
	lead := f.idleLead(t, f.connected)
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		for _, post := range []string{"", recordsID(t)} {
			if sent, err := f.service.WakeAgent(ctx, tx, lead.machine, lead.agent, recordsID(t), post, "Bypass"); sent || err != errMessageInvalid {
				t.Fatal("Agent interrupt accepted without board authorization", err)
			}
		}
		return nil
	})
	var woken bool
	f.apply(t, lead.machine, func(ctx context.Context, tx *store.Tx) error {
		var err error
		woken, err = f.service.WakeAgent(ctx, tx, lead.machine, lead.agent, "", "", "A question for you.")
		return err
	})
	if !woken {
		t.Fatal("An idle lead on a connected machine was not woken.")
	}
	prompts := f.agentCommands(t, lead, link.CommandPrompt)
	if len(prompts) != 1 || prompts[0].GetPrompt().GetText() != "A question for you." {
		t.Fatalf("The wake queued %d prompts, want one with the post's text.", len(prompts))
	}

	stopped := f.lead(t, f.connected, "stopped", false)
	offline := f.lead(t, f.machine(t), "idle", false)
	for _, target := range []reportLead{stopped, offline} {
		f.apply(t, target.machine, func(ctx context.Context, tx *store.Tx) error {
			var err error
			woken, err = f.service.WakeAgent(ctx, tx, target.machine, target.agent, "", "", "An owner request.")
			return err
		})
		if woken {
			t.Errorf("The agent %s was woken, want a stored post only.", target.agent)
		}
	}
}
