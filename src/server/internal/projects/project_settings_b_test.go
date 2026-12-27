package projects_test

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/agents"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/auth"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/board"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/machines"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/requests"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/settings"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store/storetest"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/workflow"
)

// Stage 2, part 9, sprint B: the owner renames a project and changes its goal, which the lead hears
// of; restores an archived project; deletes an archived one, which then leaves every list; and sets
// the project's workflow and Git settings. A new project carries no settings, which a website reads
// as the automatic merge of fix sprints and the nightly full run on. The lead's start carries the
// account that pushes for the project.
func TestProjectSettingsOfSprintB(t *testing.T) {
	t.Parallel()
	base := newOperationFixture(t)
	base.approve(t)
	f := newCreateProjectFixture(t, base)
	if err := f.db.Migrate(t.Context(), auth.Migrations(), machines.Migrations(), link.Migrations(),
		projects.Migrations(), workflow.Migrations(), requests.Migrations(), agents.Migrations(), board.Migrations()); err != nil {
		t.Fatal(err)
	}
	f.applyLimit(t, f.machine, 4)
	s := f.projectService(t, f.db, f.commands)
	var notices []string
	s.SetGoalNotices(func(_ context.Context, _ *store.Tx, machineID, leadID, text string) error {
		notices = append(notices, machineID+" "+leadID+" "+text)
		return nil
	})
	identity := &linkv1.GitIdentity{Name: "Maya-Okafor", Email: "Maya-Okafor@users.noreply.github.com"}
	s.SetGitChoice(func(context.Context, settings.Querier, string) (settings.GitChoice, error) {
		return settings.GitChoice{As: webv1.GithubAs_GITHUB_AS_OWNER, Identity: identity, RemoveCredits: true}, nil
	})
	repo := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, repo, "/work/sprint-b", nil)
	work := requireCreatedProject(t, runCreateProject(t.Context(), s, createProjectRequest(f.machine, repo), "sprint-b-work"))
	id := work.GetProjectId()

	if start := f.leadStart(t, work.GetLeadAgentId()); !proto.Equal(start.GetGitIdentity(), identity) || !start.GetRemoveCredits() {
		t.Errorf("The lead's start carries %v and removal %v, want the owner's account and removal.", start.GetGitIdentity(), start.GetRemoveCredits())
	}
	if settings := f.projectRecord(t, s, id).GetSettings(); settings != nil {
		t.Errorf("A new project carries the settings %v, want none.", settings)
	}
	branch := f.projectRecord(t, s, id).GetBranch()

	t.Run("NameAndGoal", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		msg := &webv1.UpdateProjectRequest{ProjectId: id, Name: proto.String("  Billing export  "), Goal: proto.String("Export invoices as CSV.")}
		result := runProjectCall(t.Context(), s.UpdateProject, msg, "rename")
		reply, ok := result.reply.(*webv1.UpdateProjectResponse)
		if result.err != nil || !ok || reply.GetProject().GetName() != "Billing export" ||
			reply.GetProject().GetGoal() != "Export invoices as CSV." || reply.GetProject().GetBranch() != branch {
			t.Fatalf("UpdateProject answered %v and %v, want the new name and goal on the same branch.", reply, result.err)
		}
		want := f.machine + " " + work.GetLeadAgentId() + " The owner changed the goal: Export invoices as CSV."
		if len(notices) != 1 || notices[0] != want {
			t.Errorf("The lead's notices are %q, want %q.", notices, want)
		}
		// The same goal again sends no second notice.
		if again := runProjectCall(t.Context(), s.UpdateProject, &webv1.UpdateProjectRequest{ProjectId: id, Goal: proto.String("Export invoices as CSV.")}, "same-goal"); again.err != nil || len(notices) != 1 {
			t.Errorf("An unchanged goal answered %v and sent %d notices.", again.err, len(notices))
		}
		const revised = "  Include the currency for each invoice in the monthly export.\nKeep the original order.  "
		changed := runProjectCall(t.Context(), s.UpdateProject, &webv1.UpdateProjectRequest{ProjectId: id, Goal: proto.String(revised)}, "change-goal")
		updated, ok := changed.reply.(*webv1.UpdateProjectResponse)
		if changed.err != nil || !ok || updated.GetProject().GetName() != "Billing export" ||
			updated.GetProject().GetGoal() != revised || updated.GetProject().GetBranch() != branch {
			t.Fatalf("Changing only the goal must preserve the chosen name and branch, got %v and %v.", updated, changed.err)
		}
		for key, bad := range map[string]*webv1.UpdateProjectRequest{
			"blank-name": {ProjectId: id, Name: proto.String("   ")},
			"long-name":  {ProjectId: id, Name: proto.String(string(make([]byte, 81)))},
			"blank-goal": {ProjectId: id, Goal: proto.String(" ")},
		} {
			requireOperationRefusal(t, runProjectCall(t.Context(), s.UpdateProject, bad, key), connect.CodeInvalidArgument)
		}
	})

	t.Run("Settings", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		as := webv1.GithubAs_GITHUB_AS_BOT
		want := &webv1.ProjectSettings{
			AgentReview: proto.Bool(false), FullRounds: proto.Uint32(2), StuckPoints: proto.Uint32(40),
			AutoMergeFix: false, RemoveCredits: proto.Bool(true), GithubAs: &as, NightlyFullRun: true,
		}
		result := runProjectCall(t.Context(), s.SetProjectSettings, &webv1.SetProjectSettingsRequest{ProjectId: id, Settings: want}, "sprint-b-settings")
		reply, ok := result.reply.(*webv1.SetProjectSettingsResponse)
		if result.err != nil || !ok || !proto.Equal(reply.GetProject().GetSettings(), want) {
			t.Fatalf("SetProjectSettings answered %v and %v, want %v.", reply.GetProject().GetSettings(), result.err, want)
		}
		for key, bad := range map[string]*webv1.ProjectSettings{
			"rounds": {FullRounds: proto.Uint32(21)},
			"points": {StuckPoints: proto.Uint32(0)},
		} {
			requireOperationRefusal(t, runProjectCall(t.Context(), s.SetProjectSettings,
				&webv1.SetProjectSettingsRequest{ProjectId: id, Settings: bad}, "bad-"+key), connect.CodeInvalidArgument)
		}
		// The defaults of a new project bring back a project without settings.
		cleared := runProjectCall(t.Context(), s.SetProjectSettings, &webv1.SetProjectSettingsRequest{ProjectId: id,
			Settings: &webv1.ProjectSettings{AutoMergeFix: true, NightlyFullRun: true}}, "sprint-b-cleared")
		if reply, ok := cleared.reply.(*webv1.SetProjectSettingsResponse); !ok || reply.GetProject().GetSettings() != nil {
			t.Errorf("The defaults answered %v and %v, want a project without settings.", cleared.reply, cleared.err)
		}
	})

	// The owner's choice of "As you go" in the Extras step of the Import center is a setting of an import
	// project, and no other kind of project can hold it.
	t.Run("ImportAsYouGo", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		on := &webv1.ProjectSettings{AutoMergeFix: true, NightlyFullRun: true, ImportExtras: &webv1.ImportExtras{}}
		requireOperationRefusal(t, runProjectCall(t.Context(), s.SetProjectSettings,
			&webv1.SetProjectSettingsRequest{ProjectId: id, Settings: on}, "as-you-go-work"), connect.CodeInvalidArgument,
			"Only an import project can have Extras.")
		storetest.Exec(t, f.observer, "UPDATE projects SET kind = 'import' WHERE id = $1", id)
		storetest.Exec(t, f.observer, `UPDATE projects SET import_extras=$2 WHERE id=$1`, id,
			`{"cells":[{"component":"apps/web","part":"IMPORT_PART_TESTS","timing":"TIMING_AS_YOU_GO"}]}`)
		// An ordinary settings editor may still hold a snapshot taken before Finish.
		result := runProjectCall(t.Context(), s.SetProjectSettings, &webv1.SetProjectSettingsRequest{ProjectId: id,
			Settings: &webv1.ProjectSettings{AutoMergeFix: true, NightlyFullRun: true}}, "stale-settings")
		if result.err != nil {
			t.Fatal(result.err)
		}
		got := f.projectRecord(t, s, id).GetSettings()
		if len(got.GetImportExtras().GetCells()) != 1 || got.ImportExtras.Cells[0].Component != "apps/web" || got.ImportExtras.Cells[0].Timing != webv1.ImportExtraChoice_TIMING_AS_YOU_GO {
			t.Fatalf("Lost the import decision: %v", got)
		}
		storetest.Exec(t, f.observer, "UPDATE projects SET import_extras='' WHERE id=$1", id)
		storetest.Exec(t, f.observer, "UPDATE projects SET kind = 'work' WHERE id = $1", id)
	})

	t.Run("RestoreAndDelete", func(t *testing.T) {
		// Serial. The cases share the project fixture and its database.
		requireOperationRefusal(t, runProjectCall(t.Context(), s.DeleteProject, &webv1.DeleteProjectRequest{ProjectId: id}, "delete-active"),
			connect.CodeFailedPrecondition, "Only an archived project can be deleted.")
		execProjectMigrationSQL(t, f.observer, "UPDATE projects SET archived = true WHERE id = $1", id)
		restored := runProjectCall(t.Context(), s.RestoreProject, &webv1.RestoreProjectRequest{ProjectId: id}, "restore")
		if reply, ok := restored.reply.(*webv1.RestoreProjectResponse); restored.err != nil || !ok || reply.GetProject().GetArchived() {
			t.Fatalf("RestoreProject answered %v and %v, want an active project.", restored.reply, restored.err)
		}
		execProjectMigrationSQL(t, f.observer, "UPDATE projects SET archived = true WHERE id = $1", id)
		var ended []string
		s.StopPreviews = func(_ context.Context, _ *store.Tx, project string) error {
			ended = append(ended, project)
			return nil
		}
		if deleted := runProjectCall(t.Context(), s.DeleteProject, &webv1.DeleteProjectRequest{ProjectId: id}, "delete"); deleted.err != nil {
			t.Fatalf("DeleteProject was refused: %v", deleted.err)
		}
		if len(ended) != 1 || ended[0] != id {
			t.Errorf("The deletion ended the previews of %v, want those of %s.", ended, id)
		}
		if !observeCreateProject[bool](t, f, `
SELECT p.deleted AND EXISTS (SELECT FROM feed WHERE topic = 'projects' AND key = p.id AND change = 'removed')
FROM projects p WHERE p.id = $1`, id) {
			t.Error("A deletion must mark the project deleted and publish its removal.")
		}
		requireOperationRefusal(t, runProjectCall(t.Context(), s.RestoreProject, &webv1.RestoreProjectRequest{ProjectId: id}, "restore-deleted"),
			connect.CodeNotFound, settingsNoProject)
		requireOperationRefusal(t, runProjectCall(t.Context(), s.UpdateProject,
			&webv1.UpdateProjectRequest{ProjectId: id, Name: proto.String("Again")}, "rename-deleted"), connect.CodeNotFound, settingsNoProject)
	})
}

// projectRecord reads a project as the website sees it, through a name-only update that keeps the
// name.
func (f *createProjectFixture) projectRecord(t *testing.T, s *projects.Service, id string) *webv1.Project {
	t.Helper()
	name := observeCreateProject[string](t, f, "SELECT name FROM projects WHERE id = $1", id)
	result := runProjectCall(t.Context(), s.UpdateProject, &webv1.UpdateProjectRequest{ProjectId: id, Name: proto.String(name)},
		"record-"+id+"-"+name)
	reply, ok := result.reply.(*webv1.UpdateProjectResponse)
	if result.err != nil || !ok {
		t.Fatalf("Reading the project failed: %v", result.err)
	}
	return reply.GetProject()
}
