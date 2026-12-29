package linktest

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// The gate runs through the lead's tools and the owner's existing design approval.
// The paired runner, its checkout and three mockup records can take more than 20 seconds.
func TestSprintPlanningWaitsForDesignApproval(t *testing.T) {
	t.Parallel()
	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD: {{
			restHCall("record_mocks", "old-mocks", "old-recorded"),
			restHCall("write_end_result", "screens", "screens-recorded"),
			restHCall("record_mocks", "new-mocks", "new-recorded"),
			restHCall("plan_sprint", "before-approval", "refused-plan"),
			restHCall("record_mocks", "styled-mocks", "styled-recorded"),
			restHCall("plan_sprint", "after-approval", "planned"),
			sevenText("The sprint is planned."),
		}},
	})
	lead, start, project, worktree := f.designerLead(t, "Plan a change to Home")
	watch := restHProject(project)
	restHCopy(t, "screens", worktree, restHMockFolder)
	mocks := restHMocks(sprintNineCommit(t, worktree, "Draw Home and Settings"))
	f.writeArguments(t, start, "old-mocks", mocks)
	f.work.succeeded(t, start, "old-recorded")
	restAChange(t, "approve an earlier design", f.mockups.ApproveDesign, &webv1.ApproveDesignRequest{ProjectId: project, Revision: 1})

	restAChange(t, "agree the end result", f.work.work.AgreeEndResult, &webv1.AgreeEndResultRequest{ProjectId: project})
	f.writeArguments(t, start, "screens", map[string]any{"screens_change": true})
	f.work.succeeded(t, start, "screens-recorded")
	f.work.noticeWith(t, lead, lead, "the screen decision in the thread", "Screens change: mockups follow.")
	f.writeArguments(t, start, "new-mocks", mocks)
	f.work.succeeded(t, start, "new-recorded")
	state := f.waitMocks(t, watch, "the second mockup revision", func(state *webv1.MockupState) bool {
		return state.GetRevision() == 2
	})
	if state.ApprovedAt != nil {
		t.Fatal("The current design inherited approval from the earlier change.")
	}

	restAChange(t, "approve just Home", f.mockups.ApproveScreen, &webv1.ApproveScreenRequest{ProjectId: project, ScreenId: "home", Rev: 1})
	f.writeArguments(t, start, "before-approval", map[string]any{"name": "Home before approval", "goal": "Build the Home screen."})
	kind := f.work.refused(t, start, lead, "refused-plan", func(req *linkv1.CallToolRequest) bool {
		return req.GetPlanSprint().GetName() == "Home before approval"
	})
	const waiting = "Sprint planning waits for the owner's approval of the mockups."
	if record := f.work.called(t, start, "refused-plan"); kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_GATE_NOT_MET || !strings.Contains(record.text(), waiting) {
		t.Fatalf("Planning before approval returned %s and %q.", kind, record.text())
	}

	restAChange(t, "approve the current design", f.mockups.ApproveDesign, &webv1.ApproveDesignRequest{ProjectId: project, Revision: 2})

	const style = ".primary { padding: 12px 20px; }\n"
	if err := os.WriteFile(filepath.Join(worktree, restHMockFolder, "style.css"), []byte(style), 0o600); err != nil {
		t.Fatal(err)
	}
	f.writeArguments(t, start, "styled-mocks", restHMocks(sprintNineCommit(t, worktree, "Adjust the shared stylesheet")))
	f.work.succeeded(t, start, "styled-recorded")
	state = f.waitMocks(t, watch, "the stylesheet-only mockup revision", func(state *webv1.MockupState) bool {
		return state.GetRevision() == 3
	})
	home := restHScreen(state, "home")
	// A page changes with the stylesheet that it uses.
	if state.GetApprovedAt() != nil || home.GetRev() != 2 {
		t.Fatalf("The stylesheet-only revision has approval %v and screen revision %d.", state.GetApprovedAt(), home.GetRev())
	}
	frame := f.requirePage(t, "the current Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home"}, "Home revision one")
	if status, body := f.frameAsset(t, frame, "style.css"); status != http.StatusOK || body != style {
		t.Errorf("The current Home served its stylesheet with %d and %q, want %q.", status, body, style)
	}
	first := uint32(1)
	historical := f.requirePage(t, "the historical Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home", Rev: &first}, "Home revision one")
	if status, body := f.frameAsset(t, historical, "style.css"); status != http.StatusOK || !strings.Contains(body, "8px 16px") {
		t.Errorf("The historical Home served its stylesheet with %d and %q.", status, body)
	}
	restAChange(t, "approve the changed stylesheet", f.mockups.ApproveDesign, &webv1.ApproveDesignRequest{ProjectId: project, Revision: 3})

	f.writeArguments(t, start, "after-approval", map[string]any{"name": "Home", "goal": "Build the Home screen."})
	if plan := f.work.succeeded(t, start, "planned"); plan["phase_id"] != "plan" || plan["label"] != "1" {
		t.Fatalf("Planning after approval returned %v, want the first sprint in Plan.", plan)
	}
}
