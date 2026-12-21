package linktest

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

// E5. The fresh server supplies the state that opens setup after sign-in. Its real client
// inspects the entered repository, and the lead of the first project actually starts.
// A server restart preserves the model, the completed mark and the first project.
func TestStageTwoRestEFirstRun(t *testing.T) {
	t.Parallel()
	const (
		remote = "https://example.invalid/fixture/first-project.git"
		goal   = "Document the first project's entry point."
	)
	f := newRestEFixture(t)
	t.Run("Opening", func(t *testing.T) {
		// Serial. Each step depends on the previous setup step.
		if len(f.repositories(t)) != 0 || f.serviceSettings(t).GetFirstRunDone() {
			t.Error("A fresh signed-in server did not report an empty repository list and an unfinished first run.")
		}
	})
	t.Run("Setup", func(t *testing.T) {
		// Serial. Each step depends on the previous setup step.
		machine := f.machine(t, nil)
		// The checkout belongs to Setup, because the temporary folder of a subtest is removed when
		// that subtest ends, and the project's lead starts in the next one.
		checkout, entered, _ := gitCheckout(t)
		if !t.Run("Repository", func(t *testing.T) {
			// Serial. Each step depends on the previous setup step.
			f.addRepositoryAt(t, machine, remote, checkout, entered)
		}) || machine.repositoryID == "" {
			return
		}
		t.Run("Project", func(t *testing.T) {
			// Serial. Each step depends on the previous setup step.
			f.finishFirstRun(t, machine, goal)
		})
	})
}

func (f *restEFixture) finishFirstRun(t *testing.T, machine *sprintSevenFixture, goal string) {
	t.Helper()
	model := &webv1.GitMessagesModel{Harness: "claude", ModelId: "fixture-model"}
	lead, _, project := machine.createLead(t, goal)
	settings := f.serviceSettings(t)
	settings.GitMessages, settings.FirstRunDone = model, true
	f.saveService(t, settings)
	if launch := machine.log.wait(t, sprintSixWait, "the first project's lead to start", lead, sprintFiveIdle); launch.GetProjectId() != project {
		t.Errorf("The started lead belongs to project %q, want %q.", launch.GetProjectId(), project)
	}

	f.server.Restart(t)
	settings = f.serviceSettings(t)
	if !settings.GetFirstRunDone() || !proto.Equal(settings.GetGitMessages(), model) {
		t.Errorf("After restart, service settings report first run done %t and Git model %v.",
			settings.GetFirstRunDone(), settings.GetGitMessages())
	}
	repositories := f.repositories(t)
	if len(repositories) != 1 || repositories[0].GetId() != machine.repositoryID {
		t.Error("The first repository did not survive restart as the only saved repository.")
	}
	projects := partThreeASnapshot(t, "the projects after first run", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchProjectsResponse], error) {
		return f.projects.WatchProjects(ctx, connect.NewRequest(&webv1.WatchProjectsRequest{}))
	}).GetAll().GetProjects()
	for _, p := range projects {
		if p.GetId() == project {
			if p.GetGoal() != goal || p.GetRepositoryId() != machine.repositoryID || p.GetLeadAgentId() != lead {
				t.Errorf("The first project did not retain its goal, repository and lead after restart: %v.", p)
			}
			return
		}
	}
	t.Error("The first project was missing from the watch after restart.")
}

func (f *restEFixture) repositories(t *testing.T) []*webv1.Repository {
	t.Helper()
	return partThreeASnapshot(t, "the repositories", func(ctx context.Context) (*connect.ServerStreamForClient[webv1.WatchRepositoriesResponse], error) {
		return f.projects.WatchRepositories(ctx, connect.NewRequest(&webv1.WatchRepositoriesRequest{}))
	}).GetAll().GetRepositories()
}

func (f *restEFixture) addFirstRepository(t *testing.T, machine *sprintSevenFixture, remote string) {
	t.Helper()
	checkout, entered, _ := gitCheckout(t)
	f.addRepositoryAt(t, machine, remote, checkout, entered)
}

// addRepositoryAt adds the checkout, entered at a folder inside it, as the machine's repository.
func (f *restEFixture) addRepositoryAt(t *testing.T, machine *sprintSevenFixture, remote, checkout, entered string) {
	t.Helper()
	if remote != "" {
		sprintSevenGit(t, checkout, "remote", "add", "origin", remote)
		sprintSevenGit(t, checkout, "update-ref", "refs/remotes/origin/main", "HEAD")
		sprintSevenGit(t, checkout, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")
		result, err := f.projects.InspectFolder(t.Context(), partThreeBKeyed(&webv1.InspectFolderRequest{
			ClientId: machine.id, Path: entered,
		}))
		if err != nil {
			t.Errorf("InspectFolder could not inspect the first repository: %v.", err)
		} else if facts := result.Msg.GetFacts(); facts.GetCheckedOutBranch() != "main" || facts.GetRemote() != remote ||
			facts.GetResolvedPath() != checkout {
			t.Errorf("InspectFolder reported branch %q, remote %q and the expected repository root %t.",
				facts.GetCheckedOutBranch(), facts.GetRemote(), facts.GetResolvedPath() == checkout)
		}
	}

	added, err := f.projects.AddRepository(t.Context(), partThreeBKeyed(&webv1.AddRepositoryRequest{
		ClientId: machine.id, Path: entered,
	}))
	if err != nil {
		t.Fatalf("Adding the first repository failed: %v.", err)
	}
	folder := added.Msg.GetFolder()
	machine.repositoryID = added.Msg.GetRepository().GetId()
	if machine.repositoryID == "" || folder.GetClientId() != machine.id || folder.GetResolvedPath() != checkout {
		t.Fatal("AddRepository did not save the first repository and its checkout on the fixture machine.")
	}
}
