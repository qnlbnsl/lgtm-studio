package projects_test

import (
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// Stage 2, part 9, sprint I: the owner sets a project's machine for new agents ("Runs on") and
// the two grants of its leads. A new project allows both and names no machine. The project carries
// what the owner set, a replay returns the first reply, and a machine that the server does not
// know, a setting outside the enum, and an unknown project are refused.
func TestLeadSettings(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/lead-settings", nil)
	work := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "lead-settings-work"))

	settings := &webv1.ProjectSettings{
		NewAgentsRunnerId: proto.String(f.machine),
		LeadMayPlan:       &webv1.LeadGrant{Setting: webv1.LeadGrantSetting_LEAD_GRANT_SETTING_ASK},
		LeadMayStart:      &webv1.LeadGrant{Setting: webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED},
	}
	msg := &webv1.SetProjectSettingsRequest{ProjectId: work.GetProjectId(), Settings: settings}
	requireOperationRefusal(t, runProjectCall(t.Context(), s.SetProjectSettings, msg), connect.CodeInvalidArgument)
	result := runProjectCall(t.Context(), s.SetProjectSettings, msg, "lead-settings")
	reply, ok := result.reply.(*webv1.SetProjectSettingsResponse)
	if !ok || result.err != nil {
		t.Fatalf("SetProjectSettings was refused: %v", result.err)
	}
	got := reply.GetProject().GetSettings()
	if got.GetNewAgentsRunnerId() != f.machine ||
		got.GetLeadMayPlan().GetSetting() != webv1.LeadGrantSetting_LEAD_GRANT_SETTING_ASK || got.GetLeadMayPlan().GetGranted() ||
		got.GetLeadMayStart().GetSetting() != webv1.LeadGrantSetting_LEAD_GRANT_SETTING_DENIED {
		t.Errorf("The project's settings are %v, want the machine, plan on ask and start denied.", got)
	}
	if replay := runProjectCall(t.Context(), s.SetProjectSettings, msg, "lead-settings"); !proto.Equal(replay.reply, reply) {
		t.Error("A replay of SetProjectSettings did not return the first reply.")
	}

	// A machine for new agents that the server does not know, and a setting outside the enum.
	unknown := proto.CloneOf(msg)
	unknown.Settings.NewAgentsRunnerId = proto.String(projectMigrationID(t))
	requireOperationRefusal(t, runProjectCall(t.Context(), s.SetProjectSettings, unknown, "lead-settings-machine"),
		connect.CodeInvalidArgument, "The machine for new agents was not found.")
	outside := proto.CloneOf(msg)
	outside.Settings.LeadMayStart = &webv1.LeadGrant{Setting: webv1.LeadGrantSetting(9)}
	requireOperationRefusal(t, runProjectCall(t.Context(), s.SetProjectSettings, outside, "lead-settings-enum"),
		connect.CodeInvalidArgument)
	requireOperationRefusal(t, runProjectCall(t.Context(), s.SetProjectSettings,
		&webv1.SetProjectSettingsRequest{ProjectId: projectMigrationID(t), Settings: settings}, "lead-settings-project"),
		connect.CodeNotFound, settingsNoProject)

	// Clearing the machine returns new agents to the lead's machine.
	cleared := runProjectCall(t.Context(), s.SetProjectSettings, &webv1.SetProjectSettingsRequest{
		ProjectId: work.GetProjectId(), Settings: &webv1.ProjectSettings{AutoMergeFix: true, NightlyFullRun: true},
	}, "lead-settings-cleared")
	// A project whose settings all have their defaults carries no settings. The automatic merge of
	// fix sprints and the nightly full run are on for a new project (sprint B).
	if reply, ok := cleared.reply.(*webv1.SetProjectSettingsResponse); !ok || reply.GetProject().GetSettings() != nil {
		t.Errorf("Clearing the settings returned %v and %v.", cleared.reply, cleared.err)
	}
}
