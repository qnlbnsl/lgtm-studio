package linktest

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// G9 uses the guarded stand-in and both Go programs. Building their fixture executables can take
// longer than 20 seconds on a loaded host.
func TestFinalGapsMessageFileReferences(t *testing.T) {
	t.Parallel()
	const goal = "Continue the repository notes."
	const statement = "The lead keeps the shared notes."
	const file = "subfolder/tracked"
	const message = "Use the task, statement and file."
	f := newRestAFixture(t, true)
	f.setPlan(func(_ int, id string, start *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if openingGoal(start) == goal {
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "written", Arguments: map[string]any{
					"statements": []any{map[string]any{"text": statement}},
				}}),
				sevenWait("references-agreed"),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "planned", Arguments: map[string]any{
					"name": "Notes", "goal": "Maintain the notes.", "statements": []any{1},
				}}),
				sevenCall(sprintSevenCall{Tool: "add_tasks", Result: "added", ArgumentsFile: "tasks"}),
				sevenText("The notes task is ready."),
			}, {sevenText("The references reached me.")}}
		}
		return config
	})

	lead, start, project := f.createLead(t, goal)
	f.work.succeeded(t, start, "written")
	restAChange(t, "agree the end result", f.work.work.AgreeEndResult,
		&webv1.AgreeEndResultRequest{ProjectId: project, Revision: 1})
	f.release(t, start, "references-agreed")
	sprint := partThreeAText(f.work.succeeded(t, start, "planned"), "sprint_id")
	f.writeArguments(t, start, "tasks", map[string]any{"sprint_id": sprint, "tasks": []any{
		partThreeATask("Update the notes", "build", []string{file}),
	}})
	task := partThreeATaskIDs(t, f.work.succeeded(t, start, "added"))["1.1"]
	f.idle(t, lead)
	other, _, _ := f.lead(t, "Open another project's checkout.")
	if string(f.read(t, restAAgent(lead), file, 0).GetData()) != "fixture\n" {
		t.Fatal("The chosen file does not exist in the lead's checkout.")
	}
	fileRef := func(checkout, path string) *webv1.MessageReference {
		return &webv1.MessageReference{Target: &webv1.MessageReference_File{File: &webv1.MessageFileReference{
			CheckoutAgentId: checkout, Path: path,
		}}}
	}
	for _, invalid := range []*webv1.MessageReference{fileRef(other, file), fileRef(lead, "../tracked")} {
		_, err := f.agents.SendMessage(t.Context(), s1RepoKeyed(&webv1.SendMessageRequest{
			AgentId: lead, Text: message, References: []*webv1.MessageReference{invalid},
		}))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Fatalf("The invalid file reference returned %v.", err)
		}
	}

	refs := []*webv1.MessageReference{
		{Target: &webv1.MessageReference_TaskId{TaskId: task}},
		{Target: &webv1.MessageReference_StatementNumber{StatementNumber: 1}},
		fileRef(lead, file),
	}
	sent := restAChange(t, "send the owner's message", f.agents.SendMessage,
		&webv1.SendMessageRequest{AgentId: lead, Text: message, References: refs})
	f.work.waitPrompt(t, start, "the ordered references in the lead's prompt", message, "Task 1.1", statement, `- File "subfolder/tracked"`)
	var prompt string
	for _, text := range f.work.prompts(t, start) {
		if strings.HasPrefix(text, message) {
			prompt = text
			break
		}
	}
	taskAt, statementAt, fileAt := strings.Index(prompt, "Task 1.1"), strings.Index(prompt, "Statement 1"), strings.Index(prompt, file)
	if taskAt < 0 || statementAt <= taskAt || fileAt <= statementAt {
		t.Fatalf("The prompt lost the selected reference order: %q.", prompt)
	}
	items := f.thread(t, lead)
	index := slices.IndexFunc(items, func(item *webv1.ThreadItem) bool { return item.GetNumber() == sent.GetItem() })
	if index < 0 || index >= len(items) || !slices.EqualFunc(items[index].GetReferences(), refs, func(a, b *webv1.MessageReference) bool {
		return proto.Equal(a, b)
	}) {
		t.Fatal("A fresh thread snapshot did not keep all three references in order.")
	}
}
