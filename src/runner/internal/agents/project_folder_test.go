package agents

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
	"github.com/qnlbnsl/lgtm-studio/src/runner/internal/folders"
)

// TestAProjectWithoutARepositoryGetsAPrivateFolder opens the worktree of an agent of a project
// whose folder is a name, and of a second agent that continues its work.
func TestAProjectWithoutARepositoryGetsAPrivateFolder(t *testing.T) {
	t.Parallel()
	f := newWorktreeFixture(t)
	const project = "0f8b8f0e-4c8e-4d5e-9a55-0123456789ab"
	_, commit := projectfolder.FirstCommit()
	request := func(branch string) *linkv1.StartAgent {
		return &linkv1.StartAgent{ResolvedPath: projectfolder.Name(project), FirstCommit: &commit, FolderTarget: attachedTarget(&commit),
			WorktreeBranch: &branch, WorktreeStartPoint: proto.String(projectfolder.MainBranch)}
	}
	first, reason := openWorktree(t.Context(), f.workspace, "writer-1", request("lgtm/one"))
	if first == nil {
		t.Fatalf("The first worktree was refused with %s.", reason)
	}
	path := filepath.Join(f.workspace, "worktrees", "writer-1")
	if got := f.run(t, path, "rev-parse", "HEAD"); got != commit {
		t.Fatalf("The worktree starts at %s, want the commit %s that the server knows.", got, commit)
	}
	if err := os.WriteFile(filepath.Join(path, "note.txt"), []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.run(t, path, "add", "note.txt")
	f.run(t, path, "commit", "--quiet", "-m", "Keep a note")

	// The next agent starts from the branch of the first one, in the same private folder.
	next := request("lgtm/two")
	next.WorktreeStartPoint = proto.String("lgtm/one")
	if opened, reason := openWorktree(t.Context(), f.workspace, "writer-2", next); opened == nil {
		t.Fatalf("The second worktree was refused with %s.", reason)
	}
	if text, err := os.ReadFile(filepath.Join(f.workspace, "worktrees", "writer-2", "note.txt")); err != nil || string(text) != "kept" {
		t.Fatalf("The second agent did not get the work of the first one: %q, %v", text, err)
	}

	for _, name := range []string{"studio-project:../x", "studio-project:"} {
		bad := request("lgtm/four")
		bad.ResolvedPath = name
		if opened, _ := openWorktree(t.Context(), f.workspace, "writer-4", bad); opened != nil {
			t.Fatalf("The name %q opened a folder.", strings.TrimSpace(name))
		}
	}
}

type projectFolderFixture struct {
	worktreeFixture
	commit string
}

func newProjectFolderFixture(t *testing.T) projectFolderFixture {
	_, commit := projectfolder.FirstCommit()
	return projectFolderFixture{newWorktreeFixture(t), commit}
}

const privateProject = "0f8b8f0e-4c8e-4d5e-9a55-0123456789ab"

func (f projectFolderFixture) folder() string {
	return filepath.Join(f.workspace, projectsFolder, privateProject)
}

func (f projectFolderFixture) request(branch, from string) *linkv1.StartAgent {
	return &linkv1.StartAgent{ResolvedPath: projectfolder.Name(privateProject), FirstCommit: &f.commit, FolderTarget: attachedTarget(&f.commit),
		WorktreeBranch: &branch, WorktreeStartPoint: &from}
}

func (f projectFolderFixture) opened(t *testing.T, agent, branch, from string) string {
	t.Helper()
	tree, reason, err := openAttachedWorktree(t.Context(), f.workspace, agent, f.request(branch, from))
	if tree == nil {
		t.Fatalf("The worktree of %s was refused with %s: %v", agent, reason, err)
	}
	return tree.Path
}

// snapshot reads every file of the folder's own Git folder and tree, to prove that nothing changed.
func snapshot(t *testing.T, folder string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(&out, path, info.Mode())
		if info.Mode().IsRegular() {
			text, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&out, "%x\n", text)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// The main branch of a private folder holds the project's work. A later start and a recovery of a
// checkout read it and never move it, also with a worktree attached and with files that no commit has.
func TestAPrivateFolderKeepsItsMainBranch(t *testing.T) {
	t.Parallel()
	f := newProjectFolderFixture(t)
	first := f.opened(t, "writer-1", "lgtm/one", "main")
	for name, text := range map[string]string{"note.txt": "one", "draft.txt": "not committed"} {
		if err := os.WriteFile(filepath.Join(first, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f.run(t, first, "add", "note.txt")
	f.run(t, first, "commit", "--quiet", "-m", "Keep a note")
	f.run(t, f.folder(), "merge", "--quiet", "--ff-only", "lgtm/one")
	if err := os.WriteFile(filepath.Join(f.folder(), "loose.txt"), []byte("not committed"), 0o600); err != nil {
		t.Fatal(err)
	}
	main := f.run(t, f.folder(), "rev-parse", "main")
	if main == f.commit {
		t.Fatal("The fixture did not advance main.")
	}
	second := f.opened(t, "writer-2", "lgtm/two", "main")
	if text, err := os.ReadFile(filepath.Join(second, "note.txt")); err != nil || string(text) != "one" {
		t.Fatalf("The second agent does not see the work on main: %q, %v", text, err)
	}

	// The registration of the first agent's checkout is lost. A recovery with files that no commit
	// has is refused and keeps them, and without them it succeeds.
	if err := os.RemoveAll(filepath.Join(f.folder(), ".git", "worktrees", "writer-1")); err != nil {
		t.Fatal(err)
	}
	recovery := &linkv1.CheckoutRecovery{AgentId: "writer-1", WorktreePath: first, Branch: "lgtm/one",
		RepositoryPath: projectfolder.Name(privateProject), RepositoryTarget: attachedTarget(&f.commit)}
	if _, err := recoverCheckout(t.Context(), f.workspace, recovery); !errors.Is(err, errRepairDirty) {
		t.Fatalf("The recovery beside a draft was answered with %v.", err)
	}
	draft := filepath.Join(first, "draft.txt")
	if text, err := os.ReadFile(draft); err != nil || string(text) != "not committed" {
		t.Fatalf("The draft is lost: %q, %v", text, err)
	}
	if err := os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	if changed, err := recoverCheckout(t.Context(), f.workspace, recovery); err != nil || !changed {
		t.Fatalf("The checkout was not recovered: %v", err)
	}
	if got := f.run(t, f.folder(), "rev-parse", "main"); got != main {
		t.Fatalf("Main moved from %s to %s.", main, got)
	}
	if text, err := os.ReadFile(filepath.Join(f.folder(), "loose.txt")); err != nil || string(text) != "not committed" {
		t.Fatalf("A file without a commit is lost: %q, %v", text, err)
	}
}

// A folder that is not the project's own is refused with a sentence, and nothing in it changes.
func TestAPrivateFolderThatIsNotTheProjects(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(t *testing.T, f projectFolderFixture)
		want   error
	}{
		"an unrelated main": {func(t *testing.T, f projectFolderFixture) {
			tree := f.run(t, f.folder(), "rev-parse", "main^{tree}")
			f.run(t, f.folder(), "update-ref", "refs/heads/main", f.run(t, f.folder(), "commit-tree", "-m", "Another start", tree))
		}, errProjectFolderForeign},
		"another repository": {func(t *testing.T, f projectFolderFixture) {
			if err := os.RemoveAll(filepath.Join(f.folder(), ".git")); err != nil {
				t.Fatal(err)
			}
			f.run(t, f.folder(), "init", "--quiet", "--initial-branch=main")
			f.run(t, f.folder(), "commit", "--quiet", "--allow-empty", "-m", "Another start")
		}, errProjectFolderForeign},
		"no main beside other work": {func(t *testing.T, f projectFolderFixture) {
			f.run(t, f.folder(), "branch", "work")
			f.run(t, f.folder(), "update-ref", "-d", "refs/heads/main")
		}, errProjectFolderNoMain},
		"a damaged folder": {func(t *testing.T, f projectFolderFixture) {
			if err := os.Remove(filepath.Join(f.folder(), ".git", "HEAD")); err != nil {
				t.Fatal(err)
			}
		}, errProjectFolderDamaged},
		"no Git folder inside another repository": {func(t *testing.T, f projectFolderFixture) {
			if err := os.RemoveAll(filepath.Join(f.folder(), ".git")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(f.folder(), "file.txt"), []byte("kept"), 0o600); err != nil {
				t.Fatal(err)
			}
			f.run(t, f.workspace, "init", "--quiet", "--initial-branch=main")
			f.run(t, f.workspace, "commit", "--quiet", "--allow-empty", "-m", "Around")
		}, errProjectFolderDamaged},
		"a link": {func(t *testing.T, f projectFolderFixture) {
			moved := f.folder() + "-moved"
			if err := errors.Join(os.Rename(f.folder(), moved), os.Symlink(moved, f.folder())); err != nil {
				t.Fatal(err)
			}
		}, errProjectFolderNotOwn},
		"a file": {func(t *testing.T, f projectFolderFixture) {
			if err := errors.Join(os.RemoveAll(f.folder()), os.WriteFile(f.folder(), nil, 0o600)); err != nil {
				t.Fatal(err)
			}
		}, errProjectFolderNotOwn},
		"a folder that cannot be read": {func(t *testing.T, f projectFolderFixture) {
			parent := filepath.Dir(f.folder())
			if err := os.Chmod(parent, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(parent, 0o700) })
		}, errProjectFolderNotRead},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newProjectFolderFixture(t)
			f.opened(t, "writer-1", "lgtm/one", "main")
			tc.change(t, f)
			if tc.want == errProjectFolderNotRead && os.Getuid() == 0 {
				t.Skip("The superuser reads every folder.")
			}
			readable := tc.want != errProjectFolderNotRead
			var before string
			if readable {
				before = snapshot(t, filepath.Dir(f.folder()))
			}
			tree, _, err := openAttachedWorktree(t.Context(), f.workspace, "writer-2", f.request("lgtm/two", "main"))
			if tree != nil || !errors.Is(err, tc.want) {
				t.Fatalf("The folder was answered with %v, want %v.", err, tc.want)
			}
			if readable && snapshot(t, filepath.Dir(f.folder())) != before {
				t.Fatal("The refused folder changed.")
			}
		})
	}
}

// A workspace can lie inside a repository of the owner. The private folder never uses it.
func TestAPrivateFolderInsideAnotherRepository(t *testing.T) {
	t.Parallel()
	f := newProjectFolderFixture(t)
	if err := os.MkdirAll(f.workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	f.run(t, f.workspace, "init", "--quiet", "--initial-branch=main")
	f.run(t, f.workspace, "commit", "--quiet", "--allow-empty", "-m", "Around")
	around := f.run(t, f.workspace, "rev-parse", "main")
	f.opened(t, "writer-1", "lgtm/one", "main")
	f.opened(t, "writer-2", "lgtm/two", "main")
	if f.run(t, f.workspace, "rev-parse", "main") != around || f.run(t, f.folder(), "rev-parse", "main") != f.commit {
		t.Fatal("The private folder and the repository around it share a main branch.")
	}
}

// The machine can stop after any step of the making. The next start makes the folder again.
func TestAPrivateFolderAfterAStopInTheMaking(t *testing.T) {
	t.Parallel()
	for step := range 5 {
		f := newProjectFolderFixture(t)
		body, _ := projectfolder.FirstCommit()
		draft := f.folder() + ".new"
		if err := os.MkdirAll(draft, 0o700); err != nil {
			t.Fatal(err)
		}
		if step > 0 {
			f.run(t, draft, "init", "--quiet", "--initial-branch=main")
		}
		if step > 1 {
			f.run(t, draft, "hash-object", "-w", "-t", "tree", "/dev/null")
		}
		if step > 2 {
			source := filepath.Join(t.TempDir(), "commit")
			if err := os.WriteFile(source, body, 0o600); err != nil {
				t.Fatal(err)
			}
			f.run(t, draft, "hash-object", "-w", "-t", "commit", source)
		}
		if step > 3 {
			f.run(t, draft, "update-ref", "refs/heads/main", f.commit)
		}
		f.opened(t, "writer-1", "lgtm/one", "main")
		if _, err := os.Lstat(draft); !os.IsNotExist(err) {
			t.Fatalf("The unfinished folder of step %d stayed: %v", step, err)
		}
	}
}

func TestTwoStartsMakeOnePrivateFolder(t *testing.T) {
	t.Parallel()
	f := newProjectFolderFixture(t)
	var group sync.WaitGroup
	for i := range 4 {
		group.Go(func() {
			agent := fmt.Sprintf("writer-%d", i)
			if tree, reason, err := openAttachedWorktree(t.Context(), f.workspace, agent, f.request("lgtm/"+agent, "main")); tree == nil {
				t.Errorf("%s was refused with %s: %v", agent, reason, err)
			}
		})
	}
	group.Wait()
}

// A recovery never makes a private folder that is gone, because that would hide the loss.
func TestARecoveryDoesNotMakeAPrivateFolder(t *testing.T) {
	t.Parallel()
	f := newProjectFolderFixture(t)
	if _, err := projectPath(t.Context(), f.workspace, projectfolder.Name(privateProject), false); !errors.Is(err, errProjectFolderMissing) {
		t.Fatalf("The missing folder was answered with %v.", err)
	}
	if _, err := os.Lstat(filepath.Join(f.workspace, projectsFolder)); !os.IsNotExist(err) {
		t.Fatalf("The recovery made a folder: %v", err)
	}
}

func TestConcurrentFirstLeadsShareOneEmptyCommit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newWorktreeFixture(t)
		repo := t.TempDir()
		f.run(t, repo, "init", "--quiet", "--initial-branch=main")
		unlock, err := folders.LockWorktreeRepository(t.Context(), filepath.Join(repo, ".git"))
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Go(func() {
				agent := fmt.Sprintf("writer-%d", i)
				req := &linkv1.StartAgent{ResolvedPath: repo, FolderTarget: attachedTarget(nil), WorktreeBranch: proto.String("lgtm/" + agent), WorktreeStartPoint: proto.String("main")}
				if opened, reason := openWorktree(t.Context(), f.workspace, agent, req); opened == nil {
					t.Errorf("start refused: %v", reason)
				} else {
					opened.Dir.Close()
				}
			})
		}
		// Both writers have reached the held lock. Let them compete for the unborn branch.
		synctest.Wait()
		unlock()
		wg.Wait()
		if t.Failed() {
			return
		}
		head := f.run(t, repo, "rev-parse", "HEAD")
		if f.run(t, repo, "rev-list", "--count", "--all") != "1" || f.run(t, repo, "ls-tree", "HEAD") != "" {
			t.Fatal("expected only one empty root")
		}
		if firstEmptyCommit(t.Context(), f.git, repo, "refs/heads/main", false) == nil || head != f.run(t, repo, "rev-parse", "HEAD") {
			t.Fatal("a late start replaced an existing branch")
		}
	})
}
