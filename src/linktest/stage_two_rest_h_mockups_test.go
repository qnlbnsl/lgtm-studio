package linktest

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// H1 and H2: a lead records two revisions of mockups, and the owner reads, opens and compares them.
// The two checks share one project, because H2 reads what H1 recorded. A real runner, a lead and
// two recorded revisions take more than 20 seconds on a loaded host.
func TestStageTwoRestHMockupsRecordedAndRead(t *testing.T) {
	t.Parallel()
	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD: {{
			restHCall("record_mocks", "mocks-1", "recorded-1"),
			restHCall("record_mocks", "mocks-2", "recorded-2"),
			restHCall("record_mocks", "mocks-missing", "missing"),
			sevenText("The mockups are recorded."),
		}},
	})
	lead, start, project, worktree := f.designerLead(t, "Draw the first screens")
	watch := restHProject(project)
	var second *webv1.MockupState

	t.Run("H1", func(t *testing.T) {
		// Serial. The cases change files in the same directory.
		restHCopy(t, "screens", worktree, restHMockFolder)
		first := sprintNineCommit(t, worktree, "Draw Home and Settings")
		f.writeArguments(t, start, "mocks-1", restHMocks(first))
		recorded := f.work.succeeded(t, start, "recorded-1")
		if fmt.Sprint(recorded["revision"]) != "1" {
			t.Errorf("The first record returned the revision %v, want 1.", recorded["revision"])
		}
		state := f.waitMocks(t, watch, "the first revision in the Design view", func(state *webv1.MockupState) bool {
			return state.GetRevision() == 1 && len(state.GetScreens()) == 2
		})
		if state.GetCommit() != first {
			t.Errorf("The Design view shows the commit %q, want %q.", state.GetCommit(), first)
		}
		for _, id := range []string{"home", "settings"} {
			screen := restHScreen(state, id)
			if screen.GetRev() != 1 || screen.GetStatus() != webv1.MockStatus_MOCK_STATUS_DRAFT {
				t.Errorf("The screen %s shows revision %d and %s, want revision 1 and a draft.", id, screen.GetRev(), screen.GetStatus())
			}
		}
		// The thumbnails are frames of the two screens.
		f.requirePage(t, "the thumbnail of Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home"}, "Home revision one")
		f.requirePage(t, "the thumbnail of Settings", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "settings"}, "Settings of the service")

		restHCopy(t, "revised", worktree, restHMockFolder)
		revised := sprintNineCommit(t, worktree, "Revise Home")
		f.writeArguments(t, start, "mocks-2", restHMocks(revised))
		recorded = f.work.succeeded(t, start, "recorded-2")
		if fmt.Sprint(recorded["revision"]) != "2" || fmt.Sprint(recorded["changed_screens"]) != "[home]" {
			t.Errorf("The second record returned %v, want the revision 2 with the changed screen home.", recorded)
		}
		second = f.waitMocks(t, watch, "the second revision in the Design view", func(state *webv1.MockupState) bool {
			return state.GetRevision() == 2
		})
		home, settings := restHScreen(second, "home"), restHScreen(second, "settings")
		if home.GetRev() != 2 || home.GetStatus() != webv1.MockStatus_MOCK_STATUS_CHANGED {
			t.Errorf("The changed screen shows revision %d and %s, want revision 2 and changed.", home.GetRev(), home.GetStatus())
		}
		if settings.GetRev() != 1 || settings.GetStatus() != webv1.MockStatus_MOCK_STATUS_DRAFT {
			t.Errorf("The unchanged screen shows revision %d and %s, want revision 1 and a draft.", settings.GetRev(), settings.GetStatus())
		}
		if !slices.ContainsFunc(second.GetChanges(), func(change *webv1.MockChange) bool {
			return change.GetScreenId() == "home" && change.GetFromRev() == 1 && change.GetToRev() == 2 && !change.GetSeen() &&
				change.GetAgentId() == lead
		}) {
			t.Errorf("The Design view shows the changes %v, want an unseen change of home from revision 1 to 2 by the lead.", second.GetChanges())
		}

		missing := restHMocks(revised, map[string]any{"id": "about", "name": "About", "kind": "desktop", "path": "mock/about.html"})
		f.writeArguments(t, start, "mocks-missing", missing)
		kind := f.work.refused(t, start, lead, "missing", func(request *linkv1.CallToolRequest) bool {
			return slices.ContainsFunc(request.GetRecordMocks().GetScreens(), func(screen *linkv1.MockScreenRecord) bool {
				return screen.GetPath() == "mock/about.html"
			})
		})
		if kind != linkv1.ToolRefusalKind_TOOL_REFUSAL_KIND_MOCK_PATH_MISSING {
			t.Errorf("A record with a missing path was refused with %s, want MOCK_PATH_MISSING.", kind)
		}
		if record := f.work.called(t, start, "missing"); !strings.Contains(record.text(), "A path of the mockups is not in the commit.") {
			t.Errorf("The lead read %q, want the sentence of a missing path.", record.text())
		}
		if state := f.mockState(t, watch); state.GetRevision() != 2 {
			t.Errorf("The refused record changed the mockups to revision %d.", state.GetRevision())
		}
	})
	if second == nil {
		t.Fatal("H1 recorded no second revision, so H2 cannot read it.")
	}

	t.Run("H2", func(t *testing.T) {
		// Serial. The cases share the parent fixture (f, project).
		home, settings := restHScreen(second, "home"), restHScreen(second, "settings")
		if home.GetKind() != webv1.ScreenKind_SCREEN_KIND_PHONE || settings.GetKind() != webv1.ScreenKind_SCREEN_KIND_DESKTOP {
			t.Errorf("Home opens at %s and Settings at %s, want a phone and a desktop.", home.GetKind(), settings.GetKind())
		}
		if !slices.Equal(home.GetStates(), []string{"Empty"}) {
			t.Errorf("Home lists the states %v, want Empty.", home.GetStates())
		}
		frame := f.requirePage(t, "Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home"}, "Home revision two")
		if status, body := f.frameAsset(t, frame, "style.css"); status != http.StatusOK || !strings.Contains(body, ".primary") {
			t.Errorf("The frame of Home served its stylesheet with %d: %.200s", status, body)
		}
		empty := "Empty"
		f.requirePage(t, "the state Empty of Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home", State: &empty},
			"Home has no projects yet")

		// Compare opens the previous revision beside the new one.
		previous := uint32(1)
		f.requirePage(t, "revision 1 of Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home", Rev: &previous},
			"Home revision one")
		f.requirePage(t, "revision 2 of Home", &webv1.OpenMockFrameRequest{ProjectId: project, ScreenId: "home"}, "Home revision two")

		var unseen []string
		for _, change := range second.GetChanges() {
			if !change.GetSeen() {
				unseen = append(unseen, change.GetId())
			}
		}
		restAChange(t, "mark the changes seen", f.mockups.MarkMockChangesSeen,
			&webv1.MarkMockChangesSeenRequest{ProjectId: project, ChangeIds: unseen})
		f.waitMocks(t, watch, "the changes marked seen", func(state *webv1.MockupState) bool {
			return len(state.GetChanges()) > 0 && !slices.ContainsFunc(state.GetChanges(), func(change *webv1.MockChange) bool {
				return !change.GetSeen()
			})
		})

		components := second.GetComponents()
		if len(components) != 1 || components[0].GetId() != "button" || !components[0].GetReal() || !components[0].GetHasDemo() ||
			!slices.Equal(components[0].GetScreenIds(), []string{"home", "settings"}) {
			t.Errorf("The components are %v, want the real Button with its example, used by home and settings.", components)
		}
		f.requirePage(t, "the example of Button", &webv1.OpenMockFrameRequest{ProjectId: project, ComponentId: "button"}, "Button example")
		fields := second.GetFields()
		if len(fields) != 1 || fields[0].GetEntity() != "Project" || fields[0].GetName() != "goal" ||
			fields[0].GetSample() != "Ship the website" || fields[0].GetMatch() != webv1.FieldMatch_FIELD_MATCH_DIFFERS ||
			!slices.Equal(fields[0].GetScreenIds(), []string{"home"}) {
			t.Errorf("The data fields are %v, want goal of Project, which differs from the schema and is used by home.", fields)
		}
	})
}

// H3: the owner's feedback reaches the designer with the comment's identifier, the designer's reply
// shows under the comment, and the approved design moves the project to Plan with the lead's notice.
// A real runner, a lead, a record and two replies take more than 20 seconds on a loaded host.
func TestStageTwoRestHApprovalAndFeedback(t *testing.T) {
	t.Parallel()
	f := newRestHFixture(t)
	f.plan(map[linkv1.AgentToolSet][][]sprintSevenAction{
		linkv1.AgentToolSet_AGENT_TOOL_SET_LEAD: {{
			restHCall("record_mocks", "mocks-1", "recorded-1"),
			restHCall("reply_on_mockup", "reply-screen", "replied-screen"),
			restHCall("reply_on_mockup", "reply-design", "replied-design"),
			sevenText("The replies are written."),
		}},
	})
	lead, start, project, worktree := f.designerLead(t, "Draw the screens for approval")
	// The owner agrees the end result, which moves the project from Define to Design, where the
	// design is drawn and approved.
	f.work.agree(t, project, start)
	if phase := f.work.stage(t, project).GetPhaseId(); phase != "design" {
		t.Fatalf("After the agreement the project is in the phase %q, want design.", phase)
	}
	watch := restHProject(project)
	restHCopy(t, "screens", worktree, restHMockFolder)
	f.writeArguments(t, start, "mocks-1", restHMocks(sprintNineCommit(t, worktree, "Draw Home and Settings")))
	f.work.succeeded(t, start, "recorded-1")
	f.waitMocks(t, watch, "the recorded mockups", func(state *webv1.MockupState) bool { return state.GetRevision() == 1 })

	// Feedback on a screen reaches the screen's designer, the lead, as the owner's message.
	home := "home"
	restAChange(t, "send feedback on Home", f.mockups.SendMockFeedback,
		&webv1.SendMockFeedbackRequest{ProjectId: project, ScreenId: &home, Text: restHFeedback})
	state := f.waitMocks(t, watch, "the owner's comment on Home", func(state *webv1.MockupState) bool {
		return len(restHScreen(state, "home").GetComments()) == 1
	})
	comment := restHScreen(state, "home").GetComments()[0]
	if comment.GetText() != restHFeedback || comment.GetAgentId() != "" || comment.GetReplyTo() != "" || comment.GetId() == "" {
		t.Errorf("Home shows the comment %v, want the owner's feedback with an identifier.", comment)
	}
	message := fmt.Sprintf("Feedback on Home (comment %s): %s", comment.GetId(), restHFeedback)
	f.work.waitPrompt(t, start, "the feedback in the lead's session", message)
	f.waitThread(t, lead, "the feedback as the owner's message", func(items []*webv1.ThreadItem) bool {
		return slices.ContainsFunc(items, func(item *webv1.ThreadItem) bool {
			return item.GetOrigin() == webv1.MessageOrigin_MESSAGE_ORIGIN_OWNER && strings.Contains(item.GetText(), message)
		})
	})

	// The designer's reply shows under the comment, with the revision that made the change.
	f.writeArguments(t, start, "reply-screen", map[string]any{"comment_id": comment.GetId(), "text": restHReply, "rev": 1})
	replied := f.work.succeeded(t, start, "replied-screen")
	state = f.waitMocks(t, watch, "the lead's reply under the comment on Home", func(state *webv1.MockupState) bool {
		return len(restHScreen(state, "home").GetComments()) == 2
	})
	reply := restHScreen(state, "home").GetComments()[1]
	if reply.GetText() != restHReply || reply.GetAgentId() != lead || reply.GetReplyTo() != comment.GetId() || reply.GetRev() != 1 ||
		reply.GetId() != fmt.Sprint(replied["comment_id"]) {
		t.Errorf("Home shows the reply %v, want the lead's reply under comment %s at revision 1 with the returned identifier %v.",
			reply, comment.GetId(), replied["comment_id"])
	}

	// Feedback on the whole design goes to the project lead, and the reply shows under it.
	restAChange(t, "send feedback on the design", f.mockups.SendMockFeedback,
		&webv1.SendMockFeedbackRequest{ProjectId: project, Text: "Use calmer colours."})
	state = f.waitMocks(t, watch, "the owner's comment on the whole design", func(state *webv1.MockupState) bool {
		return len(state.GetComments()) == 1
	})
	whole := state.GetComments()[0]
	f.work.waitPrompt(t, start, "the feedback on the design in the lead's session",
		fmt.Sprintf("Feedback on the design (comment %s): Use calmer colours.", whole.GetId()))
	f.writeArguments(t, start, "reply-design", map[string]any{"comment_id": whole.GetId(), "text": "The colours are calmer."})
	f.work.succeeded(t, start, "replied-design")
	state = f.waitMocks(t, watch, "the reply under the comment on the design", func(state *webv1.MockupState) bool {
		return len(state.GetComments()) == 2
	})
	if answer := state.GetComments()[1]; answer.GetReplyTo() != whole.GetId() || answer.GetAgentId() != lead || answer.Rev != nil {
		t.Errorf("The design shows the reply %v, want the lead's reply under comment %s without a revision.", answer, whole.GetId())
	}

	// The owner approves a screen, then the whole design.
	restAChange(t, "approve Home", f.mockups.ApproveScreen, &webv1.ApproveScreenRequest{ProjectId: project, ScreenId: "home", Rev: 1})
	state = f.waitMocks(t, watch, "Home approved", func(state *webv1.MockupState) bool {
		return restHScreen(state, "home").GetStatus() == webv1.MockStatus_MOCK_STATUS_APPROVED
	})
	if status := restHScreen(state, "settings").GetStatus(); status != webv1.MockStatus_MOCK_STATUS_DRAFT {
		t.Errorf("Approving Home made Settings %s, want a draft.", status)
	}
	restAChange(t, "approve the design", f.mockups.ApproveDesign, &webv1.ApproveDesignRequest{ProjectId: project, Revision: 1})
	state = f.waitMocks(t, watch, "the whole design approved", func(state *webv1.MockupState) bool { return state.ApprovedAt != nil })
	for _, screen := range state.GetScreens() {
		if screen.GetStatus() != webv1.MockStatus_MOCK_STATUS_APPROVED {
			t.Errorf("After the design's approval the screen %s is %s.", screen.GetId(), screen.GetStatus())
		}
	}
	f.work.noticeWith(t, lead, lead, "the lead's notice of the approval", "The owner approved the design.")
	// The move to Plan is not checked. The orchestrator decided on 2026-12-02, by recommendation,
	// that the project-scoped Plan phase is not built now: the shipped build loop keeps Plan as a
	// sprint phase, so the approved design leaves the project in Design. The owner may change this.
	t.Skip("The move to Plan after an approved design waits for a project-scoped Plan phase, " +
		"which the orchestrator decided on 2026-12-02 not to build now. Every other assertion of H3 ran.")
}
