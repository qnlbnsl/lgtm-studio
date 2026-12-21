package projects_test

import (
	"context"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	webv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/link"
	"github.com/qnlbnsl/lgtm-studio/src/server/internal/store"
)

// stagedFolderCommand is a ScanFolder or ListChildren command that the link stored.
type stagedFolderCommand struct {
	id, operation, path string
}

// awaitFolderCommands waits until the link holds count commands of the action for open scans of the
// machine, and returns them by typed path. A command of a scan that already answered is left out.
func (f *setupFixture) awaitFolderCommands(t *testing.T, action string, count int) map[string]stagedFolderCommand {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		rows, err := f.observer.Query(t.Context(), `
SELECT c.id, c.payload FROM link_commands c JOIN folder_scans s ON s.command_id = c.id AND s.state = 'open'
WHERE c.machine_id = $1 AND c.action = $2`, f.machine, action)
		if err != nil {
			t.Fatal("The observer could not read the stored commands.")
		}
		found := map[string]stagedFolderCommand{}
		for rows.Next() {
			var id string
			var payload []byte
			if err := rows.Scan(&id, &payload); err != nil {
				t.Fatal("The observer could not read a stored command.")
			}
			var command linkv1.Command
			if proto.Unmarshal(payload, &command) != nil {
				t.Fatal("A stored folder command must be a command.")
			}
			if scan := command.GetScanFolder(); scan != nil {
				found[scan.GetPath()] = stagedFolderCommand{id, scan.GetOperationId(), scan.GetPath()}
			}
			if list := command.GetListChildren(); list != nil {
				found[list.GetPath()] = stagedFolderCommand{id, list.GetOperationId(), list.GetPath()}
			}
		}
		rows.Close()
		if len(found) == count {
			return found
		}
		if time.Now().After(deadline) {
			t.Fatalf("The link holds %d %s commands, want %d.", len(found), action, count)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (f *setupFixture) applyScanned(t *testing.T, report *linkv1.FolderScanned) {
	t.Helper()
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyFolderScanned(ctx, tx, f.machine, report)
	}); err != nil {
		t.Fatalf("A page of a scan must apply, got %v.", err)
	}
}

// TestScanFolders checks that a scan sends one command for each folder, joins the pages of each
// report in the order of the request, marks a repository that Studio already has, and maps a
// refusal.
func TestScanFolders(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	saved := seedSprintFiveRepository(t, f.observer)
	f.addFolder(t, f.machine, saved, "/work/tool", nil)

	scan := func(folders ...string) operationResult {
		return runProjectCall(t.Context(), f.service.ScanFolders, &webv1.ScanFoldersRequest{ClientId: f.machine, Folders: folders})
	}
	for _, folders := range [][]string{nil, {"relative/path"}, {"~/a", ""}, make([]string, 17)} {
		requireOperationRefusal(t, scan(folders...), connect.CodeInvalidArgument, operationInvalidInput)
	}
	requireOperationRefusal(t, runProjectCall(t.Context(), f.service.ScanFolders,
		&webv1.ScanFoldersRequest{ClientId: projectMigrationID(t), Folders: []string{"~"}}), connect.CodeNotFound, operationUnknown)

	done := make(chan operationResult, 1)
	go func() { done <- scan("~/projects", "/missing") }()
	commands := f.awaitFolderCommands(t, "scan_folder", 2)
	projectsScan, missing := commands["~/projects"], commands["/missing"]
	remote := "https://github.com/octo/alpha.git"
	first := &linkv1.FolderScanned{
		OperationId: projectsScan.operation, CommandId: projectsScan.id, Page: 0, Pages: 2, ResolvedPath: "/home/u/projects",
		WorktreesLeftOut: 4,
		Repositories: []*linkv1.ScannedRepository{
			{Path: "/home/u/projects/alpha", Name: "alpha", Branch: new("main"), Clean: true, Remote: &remote},
			{Path: "/work/tool", Name: "tool", DetailsUnavailable: true},
		},
	}
	f.applyScanned(t, first)
	// A page that arrives again changes nothing.
	f.applyScanned(t, first)
	f.applyScanned(t, &linkv1.FolderScanned{
		OperationId: missing.operation, CommandId: missing.id, Pages: 1,
		Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_A_FOLDER,
	})
	f.applyScanned(t, &linkv1.FolderScanned{
		OperationId: projectsScan.operation, CommandId: projectsScan.id, Page: 1, Pages: 2, ResolvedPath: "/home/u/projects",
		WorktreesLeftOut: 4,
		Repositories:     []*linkv1.ScannedRepository{{Path: "/home/u/projects/beta", Name: "beta", Branch: new("dev")}},
	})

	result := <-done
	reply, ok := result.reply.(*webv1.ScanFoldersResponse)
	if result.err != nil || !ok || len(reply.GetFolders()) != 2 {
		t.Fatalf("ScanFolders must answer one result for each folder, got %v.", result.err)
	}
	scanned, refused := reply.GetFolders()[0], reply.GetFolders()[1]
	if scanned.GetPath() != "~/projects" || scanned.GetResolvedPath() != "/home/u/projects" || scanned.GetCut() ||
		scanned.GetRefusal() != webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_UNSPECIFIED || len(scanned.GetRepositories()) != 3 {
		t.Fatalf("The scanned folder must hold the three repositories of both pages, got %v.", scanned)
	}
	if scanned.GetWorktreesLeftOut() != 4 || refused.GetWorktreesLeftOut() != 0 {
		t.Errorf("The scanned folder must count the four worktrees that the machine left out, got %d and %d.",
			scanned.GetWorktreesLeftOut(), refused.GetWorktreesLeftOut())
	}
	alpha, tool, beta := scanned.GetRepositories()[0], scanned.GetRepositories()[1], scanned.GetRepositories()[2]
	if alpha.GetName() != "alpha" || alpha.GetBranch() != "main" || !alpha.GetClean() || alpha.GetRemote() != remote || alpha.RepositoryId != nil {
		t.Error("A new repository must carry its branch, state and remote, and no repository identifier.")
	}
	if tool.GetRepositoryId() != saved || !tool.GetDetailsUnavailable() {
		t.Error("A repository whose folder Studio has must name the saved repository.")
	}
	if beta.GetPath() != "/home/u/projects/beta" || beta.GetBranch() != "dev" {
		t.Error("The second page must follow the first.")
	}
	if refused.GetPath() != "/missing" || refused.GetRefusal() != webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_NOT_A_FOLDER ||
		refused.GetResolvedPath() != "" || len(refused.GetRepositories()) != 0 {
		t.Error("A refused folder must carry its refusal and no repositories.")
	}
	if observeCreateProject[int](t, f.createProjectFixture, "SELECT count(*) FROM folder_scans") != 0 {
		t.Error("A scan that answered must keep no rows.")
	}

	// A scan whose command the machine did not take fails with a fixed sentence.
	go func() { done <- scan("~/other") }()
	other := f.awaitFolderCommands(t, "scan_folder", 1)["~/other"]
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.SettleFolderScan(ctx, tx, link.Settlement{MachineID: f.machine, Outcome: link.OutcomeExpired,
			Command: &linkv1.Command{Id: other.id}})
	}); err != nil {
		t.Fatal("The settlement of a scan must apply.")
	}
	requireOperationRefusal(t, <-done, connect.CodeDeadlineExceeded, "The machine did not take the folder command.")
}

// TestScanFoldersDisagreeingPages checks that a page whose count of pages differs from the first
// fails the scan.
func TestScanFoldersDisagreeingPages(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	done := make(chan operationResult, 1)
	go func() {
		done <- runProjectCall(t.Context(), f.service.ScanFolders, &webv1.ScanFoldersRequest{ClientId: f.machine, Folders: []string{"/srv"}})
	}()
	command := f.awaitFolderCommands(t, "scan_folder", 1)["/srv"]
	f.applyScanned(t, &linkv1.FolderScanned{OperationId: command.operation, CommandId: command.id, Pages: 3, ResolvedPath: "/srv",
		Repositories: []*linkv1.ScannedRepository{{Path: "/srv/a", Name: "a"}}})
	f.applyScanned(t, &linkv1.FolderScanned{OperationId: command.operation, CommandId: command.id, Page: 1, Pages: 2, ResolvedPath: "/srv",
		Repositories: []*linkv1.ScannedRepository{{Path: "/srv/b", Name: "b"}}})
	requireOperationRefusal(t, <-done, connect.CodeInternal)
}

// TestListFolders checks the folder tree's list of child folders and its refusal.
func TestListFolders(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	list := func(path string) operationResult {
		return runProjectCall(t.Context(), f.service.ListFolders, &webv1.ListFoldersRequest{ClientId: f.machine, Path: path})
	}
	requireOperationRefusal(t, list("projects"), connect.CodeInvalidArgument, operationInvalidInput)

	done := make(chan operationResult, 1)
	go func() { done <- list("~/projects") }()
	command := f.awaitFolderCommands(t, "list_children", 1)["~/projects"]
	apply := func(report *linkv1.ChildrenListed) {
		if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
			return f.service.ApplyChildrenListed(ctx, tx, f.machine, report)
		}); err != nil {
			t.Fatalf("A page of a list must apply, got %v.", err)
		}
	}
	// A page for another machine's command changes nothing.
	if err := f.db.Write(t.Context(), func(ctx context.Context, tx *store.Tx) error {
		return f.service.ApplyChildrenListed(ctx, tx, projectMigrationID(t), &linkv1.ChildrenListed{
			OperationId: command.operation, CommandId: command.id, Pages: 1, ResolvedPath: "/elsewhere"})
	}); err != nil {
		t.Fatal("A page of another machine must be ignored.")
	}
	apply(&linkv1.ChildrenListed{OperationId: command.operation, CommandId: command.id, Pages: 1, ResolvedPath: "/home/u/projects", Cut: true,
		Folders: []*linkv1.ChildFolder{{Name: ".config"}, {Name: "alpha", IsRepository: true}, {Name: "notes"}}})
	result := <-done
	reply, ok := result.reply.(*webv1.ListFoldersResponse)
	if result.err != nil || !ok || reply.GetResolvedPath() != "/home/u/projects" || !reply.GetCut() || len(reply.GetFolders()) != 3 ||
		reply.GetFolders()[0].GetName() != ".config" || !reply.GetFolders()[1].GetIsRepository() || reply.GetFolders()[2].GetIsRepository() {
		t.Fatalf("ListFolders must answer the child folders in order, got %v and %v.", reply, result.err)
	}

	go func() { done <- list("/etc/secret") }()
	command = f.awaitFolderCommands(t, "list_children", 1)["/etc/secret"]
	apply(&linkv1.ChildrenListed{OperationId: command.operation, CommandId: command.id, Pages: 1,
		Refusal: linkv1.FolderRefusal_FOLDER_REFUSAL_NOT_READABLE})
	result = <-done
	if reply, ok := result.reply.(*webv1.ListFoldersResponse); result.err != nil || !ok ||
		reply.GetRefusal() != webv1.FolderScanRefusal_FOLDER_SCAN_REFUSAL_NOT_READABLE || len(reply.GetFolders()) != 0 {
		t.Fatalf("A refused list must answer the refusal, got %v.", result.err)
	}
}

// TestSetUpRepositoryNameAndParent checks a set-up with a chosen folder name and parent folder,
// the clone's report into that parent, and the two new refusals of a parent.
func TestSetUpRepositoryNameAndParent(t *testing.T) {
	t.Parallel()
	f := newSetupFixture(t)
	repository := f.track(t, setupLink, "track-chosen").GetId()
	setUp := func(key string, name, parent *string) operationResult {
		return runProjectCall(t.Context(), f.service.SetUpRepository, &webv1.SetUpRepositoryRequest{
			RepositoryId: repository, ClientId: f.machine, Harness: new("claude"), ModelId: new("model"), Name: name, ParentFolder: parent,
		}, key)
	}
	for _, refused := range []struct{ name, parent *string }{
		{new("a/b"), nil}, {new(".."), nil}, {new(""), nil},
		{nil, new("relative")}, {nil, new("~/../outside")}, {nil, new("")},
	} {
		requireOperationRefusal(t, setUp("setup-invalid", refused.name, refused.parent), connect.CodeInvalidArgument)
	}

	if result := setUp("setup-chosen", new("renamed"), new("~/code/")); result.err != nil {
		t.Fatalf("A set-up with a name and a parent folder must start, got %v.", result.err)
	}
	operation, command, clone := f.clone(t, repository)
	if clone.GetName() != "renamed" || clone.GetParentFolder() != "~/code" || clone.GetExpectedRoot() != "" || clone.GetUseWorkspace() {
		t.Fatalf("The clone must carry the chosen name and the clean parent folder, and no root, got %v.", clone)
	}
	f.apply(t, clonedRefusal(operation, command, linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_MISSING))
	if f.repository(t, repository).GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_PARENT_MISSING {
		t.Error("A missing parent folder must fail the set-up with its reason.")
	}

	setUp("setup-not-writable", new("renamed"), new("/srv/shared"))
	operation, command, clone = f.clone(t, repository)
	if clone.GetParentFolder() != "/srv/shared" {
		t.Fatal("An absolute parent folder must reach the clone.")
	}
	f.apply(t, clonedRefusal(operation, command, linkv1.CloneRefusal_CLONE_REFUSAL_PARENT_NOT_WRITABLE))
	if f.repository(t, repository).GetSetup().GetFailure() != webv1.CloneFailureReason_CLONE_FAILURE_REASON_PARENT_NOT_WRITABLE {
		t.Error("A parent folder that cannot be written must fail the set-up with its reason.")
	}

	setUp("setup-home", new("renamed"), new("~/code"))
	operation, command, _ = f.clone(t, repository)
	f.apply(t, &linkv1.RepositoryCloned{OperationId: operation, CommandId: command,
		Result: &linkv1.RepositoryCloned_Facts{Facts: &linkv1.FolderFacts{
			ResolvedPath: "/home/u/code/renamed", Name: "renamed", MainBranch: "trunk",
			FirstCommit: new(rootOf("first-commit")), RootCommits: []string{rootOf("first-commit")}, Clean: true, RemoteOmitted: true,
		}}})
	done := f.repository(t, repository)
	if done.Setup != nil || len(done.GetFolders()) != 1 || done.GetFolders()[0].GetResolvedPath() != "/home/u/code/renamed" {
		t.Fatalf("A clone into the chosen parent must store its folder, got %v.", done)
	}

	// Without a name or a parent folder the clone keeps the repository's name and the root.
	other := f.track(t, "https://example.test/owner/plain.git", "track-plain").GetId()
	if result := runProjectCall(t.Context(), f.service.SetUpRepository, &webv1.SetUpRepositoryRequest{
		RepositoryId: other, ClientId: f.machine, Harness: new("claude"), ModelId: new("model"),
	}, "setup-plain"); result.err != nil {
		t.Fatalf("A plain set-up must start, got %v.", result.err)
	}
	if _, _, plain := f.clone(t, other); plain.GetName() != "plain" || plain.ParentFolder != nil || plain.GetExpectedRoot() != setupRoot {
		t.Errorf("A plain set-up must keep the name of the link and the root, got %v.", plain)
	}
}
