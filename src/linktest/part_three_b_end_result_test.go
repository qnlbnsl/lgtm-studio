package linktest

import (
	"slices"
	"testing"

	"connectrpc.com/connect"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The check LB3 of sprint B without the browser: the lead writes the end result in 1 Define, where
// it cannot plan, and the owner agrees it, which moves the project to 2 Design and teams. The
// browser's End result view belongs to the website item s1-loop-B-W1.
//
// The case starts a server, a client and a lead; it waits for no limit of the product.
func TestPartThreeBEndResult(t *testing.T) {
	t.Parallel()
	const (
		firstWording = "The parser reads every statement."
		newWording   = "The parser reads every statement and expression."
		reopenedText = "The printer keeps comments."
	)
	f := newPartThreeBFixture(t)
	f.plan7 = func(n int, id string, _ *linkv1.StartAgent) sprintSevenConfig {
		config := f.config(id)
		if n == 0 {
			config.Turns = [][]sprintSevenAction{{
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "define-plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language."}}),
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "written", Arguments: map[string]any{
					"statements": []any{
						map[string]any{"text": "The lexer reads every token."},
						map[string]any{"text": firstWording},
						map[string]any{"text": "No mobile application.", "exclusion": true},
					},
					"next_steps": "Plan the parser's sprint."}}),
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "changed", Arguments: map[string]any{
					"statements": []any{map[string]any{"number": 2, "text": newWording}}}}),
				sevenWait(partThreeAAgreed),
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "after-agree", Arguments: map[string]any{
					"statements": []any{map[string]any{"text": "The parser reports errors."}}}}),
				partThreeANoScreenChanges(),
				sevenCall(sprintSevenCall{Tool: "plan_sprint", Result: "plan", Arguments: map[string]any{
					"name": "Parser", "goal": "Parse the language.", "statements": []any{1, 2}}}),
				sevenWait("reopened"),
				sevenCall(sprintSevenCall{Tool: "write_end_result", Result: "reopened-write", Arguments: map[string]any{
					"statements": []any{map[string]any{"text": reopenedText}}}}),
				sevenText("the lead wrote the end result"),
			}}
		}
		return config
	}
	lead, leadStart, project := f.createLead(t, "part three b end result goal")
	isWrite := func(request *linkv1.CallToolRequest) bool {
		write := request.GetWriteEndResult()
		return write != nil && write.ScreensChange == nil
	}

	// LB3. plan_sprint is refused while the project is in 1 Define.
	f.refusedWith(t, leadStart, lead, "define-plan", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_PROJECT_IN_DEFINE,
		func(request *linkv1.CallToolRequest) bool { return request.GetPlanSprint() != nil })

	// LB3. The lead writes three statements, and then changes the second. The draft keeps the
	// earlier wording of statement 2 with its revision.
	written := f.succeeded(t, leadStart, "written")
	if partThreeBNumber(written, "revision") != 1 || !slices.Equal(partThreeBNumbers(written, "numbers"), []uint32{1, 2, 3}) {
		t.Fatalf("write_end_result returned %v, want revision 1 and the statements 1 to 3.", written)
	}
	if changed := f.succeeded(t, leadStart, "changed"); partThreeBNumber(changed, "revision") != 2 {
		t.Fatalf("The change of statement 2 returned %v, want revision 2.", changed)
	}
	stage := f.stage(t, project)
	draft := stage.GetEndResult()
	second := partThreeBStatement(draft, 2)
	if stage.GetPhaseId() != "define" || draft.GetAgreed() || draft.GetRevision() != 2 || len(draft.GetStatements()) != 3 ||
		second.GetText() != newWording || len(second.GetEarlier()) != 1 || second.GetEarlier()[0].GetText() != firstWording ||
		second.GetEarlier()[0].GetRevision() != 1 || !partThreeBStatement(draft, 3).GetExclusion() ||
		draft.GetNextSteps() != "Plan the parser's sprint." {
		t.Fatalf("WatchProjectStages did not show the draft of revision 2 in 1 Define with the earlier wording of statement 2: %v", stage)
	}

	// A message of the owner that names statement 2 gives the lead its number and text.
	message := &webv1.SendMessageRequest{AgentId: lead, Text: "Look at this statement.",
		References: []*webv1.MessageReference{{Target: &webv1.MessageReference_StatementNumber{StatementNumber: 2}}}}
	if _, err := f.agents.SendMessage(t.Context(), partThreeBKeyed(message)); err != nil {
		t.Fatalf("The owner's message that names a statement was refused (%s).", connect.CodeOf(err))
	}
	f.waitPrompt(t, leadStart, "the lead's message with statement 2", "Look at this statement.", "Statement 2", newWording)

	// LB3. AgreeEndResult refuses a revision that is not the newest. The owner agrees revision 2,
	// the project enters 2 Design and teams, and the lead receives the steps of that phase.
	_, err := f.work.AgreeEndResult(t.Context(), partThreeBKeyed(&webv1.AgreeEndResultRequest{ProjectId: project, Revision: 1}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("AgreeEndResult of an older revision returned %s, want failed_precondition.", connect.CodeOf(err))
	}
	if _, err := f.work.AgreeEndResult(t.Context(), partThreeBKeyed(&webv1.AgreeEndResultRequest{ProjectId: project, Revision: 2})); err != nil {
		t.Fatalf("The owner could not agree revision 2 (%s).", connect.CodeOf(err))
	}
	stage = f.stage(t, project)
	if stage.GetPhaseId() != "design" || !stage.GetEndResult().GetAgreed() || stage.GetEndResult().GetAgreedRevision() != 2 {
		t.Fatalf("WatchProjectStages did not show the end result agreed at revision 2 and the project in 2 Design and teams: %v", stage)
	}
	f.noticeWith(t, lead, lead, "the lead's message about the agreement", "agreed revision 2 of the end result",
		"2 Design and teams")

	// LB3. After the agreement the lead's write_end_result is refused, and its plan_sprint names
	// the statements that the sprint delivers.
	f.release(t, leadStart, partThreeAAgreed)
	f.refusedWith(t, leadStart, lead, "after-agree", linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_END_RESULT_AGREED, isWrite)
	sprintID := partThreeAText(f.succeeded(t, leadStart, "plan"), "sprint_id")
	if sprint := f.sprint(t, project, sprintID); !slices.Equal(sprint.GetStatements(), []uint32{1, 2}) {
		t.Fatalf("WatchSprints showed the sprint's statements %v, want 1 and 2.", sprint.GetStatements())
	}

	// LB3. Reopen makes the end result a draft again, and the lead writes it again.
	if _, err := f.work.ReopenEndResult(t.Context(), partThreeBKeyed(&webv1.ReopenEndResultRequest{ProjectId: project})); err != nil {
		t.Fatalf("The owner could not reopen the end result (%s).", connect.CodeOf(err))
	}
	if stage := f.stage(t, project); stage.GetEndResult().GetAgreed() || stage.GetEndResult().AgreedRevision != nil {
		t.Fatalf("WatchProjectStages did not show the reopened end result as a draft: %v", stage)
	}
	f.release(t, leadStart, "reopened")
	if again := f.succeeded(t, leadStart, "reopened-write"); partThreeBNumber(again, "revision") != 3 {
		t.Fatalf("The write after the reopening returned %v, want revision 3.", again)
	}
	if fourth := partThreeBStatement(f.stage(t, project).GetEndResult(), 4); fourth.GetText() != reopenedText {
		t.Fatal("WatchProjectStages did not show the statement written after the reopening as statement 4.")
	}
}
