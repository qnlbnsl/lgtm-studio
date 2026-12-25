package projects_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/projects"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

const (
	workspaceInvalid = "The name, repositories or instructions of the workspace are invalid."
	workspaceMissing = "The workspace was not found."
	workspaceStale   = "The workspace changed since it was read."
)

func (f *setupFixture) saveWorkspace(t *testing.T, key string, msg *webv1.SaveWorkspaceRequest) operationResult {
	t.Helper()
	return runProjectCall(t.Context(), f.service.SaveWorkspace, msg, key)
}

func (f *setupFixture) requireWorkspace(t *testing.T, key string, msg *webv1.SaveWorkspaceRequest) *webv1.Workspace {
	t.Helper()
	result := f.saveWorkspace(t, key, msg)
	reply, ok := result.reply.(*webv1.SaveWorkspaceResponse)
	if result.err != nil || !ok {
		t.Fatalf("The workspace must be saved, got %v.", result.err)
	}
	return reply.GetWorkspace()
}

func (f *setupFixture) workspaceMembers(t *testing.T, id string) []string {
	t.Helper()
	return observeCreateProject[[]string](t, f.createProjectFixture,
		"SELECT ARRAY(SELECT repository_id FROM workspace_repositories WHERE workspace_id = $1 ORDER BY position)", id)
}

func TestWorkspaceSaveAndDelete(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	site := f.track(t, "https://example.test/owner/site.git", "track-site").GetId()
	service := f.track(t, "https://example.test/owner/service.git", "track-service").GetId()

	create := &webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{service, site}, Instructions: "Both sides share one contract."}
	made := f.requireWorkspace(t, "make", create)
	if made.GetId() == "" || made.GetRevision() != 1 || made.GetName() != "Shop" ||
		!slices.Equal(made.GetRepositoryIds(), create.RepositoryIds) || made.GetInstructions() != create.Instructions {
		t.Fatalf("The saved workspace differs: %v", made)
	}
	if again := f.requireWorkspace(t, "make", create); !proto.Equal(again, made) {
		t.Fatal("A repeated request must return the first workspace.")
	}
	if count := observeCreateProject[int](t, f.createProjectFixture, "SELECT count(*)::integer FROM workspaces"); count != 1 {
		t.Fatalf("One workspace must exist, got %d.", count)
	}

	changed := f.requireWorkspace(t, "change", &webv1.SaveWorkspaceRequest{WorkspaceId: made.Id, BaseRevision: 1,
		Name: "Shop front", RepositoryIds: []string{site}})
	if changed.GetRevision() != 2 || changed.GetInstructions() != "" || !slices.Equal(f.workspaceMembers(t, made.Id), []string{site}) {
		t.Fatalf("The change did not replace the workspace: %v", changed)
	}
	requireOperationRefusal(t, f.saveWorkspace(t, "stale", &webv1.SaveWorkspaceRequest{WorkspaceId: made.Id, BaseRevision: 1,
		Name: "Old", RepositoryIds: []string{service}}), connect.CodeAborted, workspaceStale)
	remove := func(key string, revision uint64) operationResult {
		return runProjectCall(t.Context(), f.service.DeleteWorkspace,
			&webv1.DeleteWorkspaceRequest{WorkspaceId: made.Id, BaseRevision: revision}, key)
	}
	requireOperationRefusal(t, remove("delete-stale", 1), connect.CodeAborted, workspaceStale)
	if result := remove("delete", 2); result.err != nil {
		t.Fatalf("The workspace must be deleted, got %v.", result.err)
	}
	requireOperationRefusal(t, remove("delete-again", 2), connect.CodeNotFound, workspaceMissing)
	if f.repository(t, site) == nil || f.repository(t, service) == nil {
		t.Fatal("The repositories of a deleted workspace must stay.")
	}
	if changes := observeCreateProject[[]string](t, f.createProjectFixture,
		"SELECT ARRAY(SELECT change::text FROM feed WHERE topic = 'workspaces' AND key = $1 ORDER BY position)", made.Id); !slices.Equal(changes,
		[]string{"saved", "saved", "removed"}) {
		t.Fatalf("The watch must hear each change once, got %v.", changes)
	}
}

func TestWorkspaceRefusals(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	site := f.track(t, "https://example.test/owner/site.git", "track-site").GetId()
	private := f.track(t, "https://example.test/owner/private.git", "track-private").GetId()
	execProjectMigrationSQL(t, f.observer, "UPDATE repositories SET scratch = true WHERE id = $1", private)
	nine := make([]string, 9)
	for i := range nine {
		nine[i] = projectMigrationID(t)
	}
	for name, test := range map[string]struct {
		change   func(*webv1.SaveWorkspaceRequest)
		code     connect.Code
		sentence string
	}{
		"no name":            {func(m *webv1.SaveWorkspaceRequest) { m.Name = "  " }, connect.CodeInvalidArgument, workspaceInvalid},
		"long name":          {func(m *webv1.SaveWorkspaceRequest) { m.Name = strings.Repeat("n", 129) }, connect.CodeInvalidArgument, workspaceInvalid},
		"no repository":      {func(m *webv1.SaveWorkspaceRequest) { m.RepositoryIds = nil }, connect.CodeInvalidArgument, workspaceInvalid},
		"nine repositories":  {func(m *webv1.SaveWorkspaceRequest) { m.RepositoryIds = nine }, connect.CodeInvalidArgument, workspaceInvalid},
		"repeated":           {func(m *webv1.SaveWorkspaceRequest) { m.RepositoryIds = []string{site, site} }, connect.CodeInvalidArgument, workspaceInvalid},
		"long text":          {func(m *webv1.SaveWorkspaceRequest) { m.Instructions = strings.Repeat("t", 12289) }, connect.CodeInvalidArgument, workspaceInvalid},
		"zero byte":          {func(m *webv1.SaveWorkspaceRequest) { m.Instructions = "a\x00" }, connect.CodeInvalidArgument, workspaceInvalid},
		"revision of a new":  {func(m *webv1.SaveWorkspaceRequest) { m.BaseRevision = 1 }, connect.CodeInvalidArgument, workspaceInvalid},
		"unknown repository": {func(m *webv1.SaveWorkspaceRequest) { m.RepositoryIds = []string{site, nine[0]} }, connect.CodeNotFound, createNoRepository},
		"private folder":     {func(m *webv1.SaveWorkspaceRequest) { m.RepositoryIds = []string{private} }, connect.CodeNotFound, createNoRepository},
		"unknown workspace": {func(m *webv1.SaveWorkspaceRequest) { m.WorkspaceId, m.BaseRevision = nine[0], 1 },
			connect.CodeNotFound, workspaceMissing},
	} {
		msg := &webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{site}}
		test.change(msg)
		t.Log(name)
		requireOperationRefusal(t, f.saveWorkspace(t, name, msg), test.code, test.sentence)
	}
	if count := observeCreateProject[int](t, f.createProjectFixture, "SELECT count(*)::integer FROM workspaces"); count != 0 {
		t.Fatal("A refused save must store nothing.")
	}
}

// A repository that leaves the server leaves its workspaces, whether its row stays or goes.
func TestWorkspaceLosesRemovedRepositories(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	kept := f.track(t, "https://example.test/owner/kept.git", "track-kept").GetId()
	named := f.track(t, "https://example.test/owner/named.git", "track-named").GetId()
	gone := f.track(t, "https://example.test/owner/gone.git", "track-gone").GetId()
	f.seedRemovalProject(t, named, true, false)
	made := f.requireWorkspace(t, "make", &webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{named, gone, kept}})
	for i, id := range []string{named, gone} {
		if result := f.untrack(t, id, "untrack-"+id); result.err != nil {
			t.Fatal(result.err)
		}
		if saved := observeCreateProject[int](t, f.createProjectFixture,
			"SELECT count(*)::integer FROM feed WHERE topic = 'workspaces' AND key = '!refresh'"); saved != i+1 {
			t.Fatalf("The watch must hear the removal of a member, got %d changes.", saved)
		}
	}
	if members := f.workspaceMembers(t, made.Id); !slices.Equal(members, []string{kept}) {
		t.Fatalf("Only the kept repository must stay, got %v.", members)
	}
	requireOperationRefusal(t, f.saveWorkspace(t, "old", &webv1.SaveWorkspaceRequest{WorkspaceId: made.Id, BaseRevision: 1,
		Name: "Shop", RepositoryIds: []string{kept}}), connect.CodeAborted, workspaceStale)
}

func TestCreateProjectFromWorkspace(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	texts := map[string]string{}
	f.service.SetProjectText(func(_ context.Context, _ *store.Tx, project, text string) error {
		texts[project] = text
		return nil
	})
	site := f.track(t, "https://example.test/owner/site.git", "track-site").GetId()
	other := f.track(t, "https://example.test/owner/other.git", "track-other").GetId()
	f.addFolder(t, f.machine, site, "/work/site", nil)
	f.addFolder(t, f.machine, other, "/work/other", nil)
	execProjectMigrationSQL(t, f.observer, "UPDATE repositories SET main_branch = 'main'")
	shared := f.requireWorkspace(t, "shared", &webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{site}, Instructions: "One contract."})
	silent := f.requireWorkspace(t, "silent", &webv1.SaveWorkspaceRequest{Name: "Quiet", RepositoryIds: []string{site}})
	create := func(key, repository, workspace string, change func(*webv1.CreateProjectRequest)) operationResult {
		msg := createProjectRequest(f.machine, repository)
		msg.WorkspaceId = workspace
		if change != nil {
			change(msg)
		}
		return runCreateProject(t.Context(), f.service, msg, key)
	}

	project := requireCreatedProject(t, create("from-shared", site, shared.Id, nil))
	if texts[project.ProjectId] != "One contract." {
		t.Fatal("The project must get the text of its workspace.")
	}
	if replay := requireCreatedProject(t, create("from-shared", site, shared.Id, nil)); replay.ProjectId != project.ProjectId {
		t.Fatal("A repeated request must return the first project.")
	}
	requireOperationRefusal(t, create("from-shared", site, silent.Id, nil), connect.CodeAlreadyExists)
	requireCreatedProject(t, create("from-silent", site, silent.Id, nil))
	requireCreatedProject(t, create("from-none", site, "", nil))
	if len(texts) != 1 {
		t.Fatalf("A workspace without a text and no workspace must store no text, got %v.", texts)
	}
	requireOperationRefusal(t, create("other", other, shared.Id, nil), connect.CodeFailedPrecondition, "The repository is not in this workspace.")
	requireOperationRefusal(t, create("unknown", site, projectMigrationID(t), nil), connect.CodeNotFound, workspaceMissing)
	requireOperationRefusal(t, create("repository", site, shared.Id, func(m *webv1.CreateProjectRequest) {
		m.Kind = webv1.ProjectKind_PROJECT_KIND_REPOSITORY
	}), connect.CodeInvalidArgument, createInvalidChoice)

	f.service.SetProjectText(func(context.Context, *store.Tx, string, string) error { return projects.ErrProjectFilesTooLarge })
	before := observeCreateProject[int](t, f.createProjectFixture, "SELECT count(*)::integer FROM projects")
	requireOperationRefusal(t, create("large", site, shared.Id, nil), connect.CodeFailedPrecondition, projects.ErrProjectFilesTooLarge.Error())
	if observeCreateProject[int](t, f.createProjectFixture, "SELECT count(*)::integer FROM projects") != before {
		t.Fatal("A refused text must leave no project.")
	}
}

// Removing a machine deletes the repositories that only it had, so they leave their workspaces too.
func TestWorkspaceLosesRepositoriesOfRemovedMachine(t *testing.T) {
	t.Parallel()
	f := newRemovalFixture(t, false)
	other := f.registerPeer(t, "Surviving machine")
	gone, _ := seedRepository(t, f.reportFixture, f.machine, repositoryOrigin{})
	kept, _ := seedRepository(t, f.reportFixture, other.ID, repositoryOrigin{})
	result := runProjectCall(t.Context(), f.service.SaveWorkspace,
		&webv1.SaveWorkspaceRequest{Name: "Shop", RepositoryIds: []string{gone.Id, kept.Id}}, "make")
	if result.err != nil {
		t.Fatal(result.err)
	}
	requireRemovalSuccess(t, f.remove(t.Context(), f.machine, ""))
	members := repositoryObserve[[]string](t, f.reportFixture, "SELECT ARRAY(SELECT repository_id FROM workspace_repositories)")
	if !slices.Equal(members, []string{kept.Id}) {
		t.Fatalf("Only the repository of the other machine must stay, got %v.", members)
	}
	if revision := repositoryObserve[int](t, f.reportFixture, "SELECT revision::integer FROM workspaces"); revision != 2 {
		t.Fatalf("The removal must be a new revision, got %d.", revision)
	}
}
