package agents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	linkv1 "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/projectfolder"
)

// TestAProjectWithoutARepositoryGetsAPrivateFolder opens the worktree of an agent of a project
// whose folder is a name, repeats it, and repeats it after a stop in the middle of the making.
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

	// A machine that stopped after git init has a folder without a commit.
	const half = "0f8b8f0e-4c8e-4d5e-9a55-0123456789ac"
	folder := filepath.Join(f.workspace, projectsFolder, half)
	if out, err := exec.CommandContext(t.Context(), f.git, "init", "--quiet", "--initial-branch=main", folder).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s", out)
	}
	again := request("lgtm/three")
	again.ResolvedPath = projectfolder.Name(half)
	if opened, reason := openWorktree(t.Context(), f.workspace, "writer-3", again); opened == nil {
		t.Fatalf("The folder that was half made was refused with %s.", reason)
	}
	for _, name := range []string{"studio-project:../x", "studio-project:"} {
		bad := request("lgtm/four")
		bad.ResolvedPath = name
		if opened, _ := openWorktree(t.Context(), f.workspace, "writer-4", bad); opened != nil {
			t.Fatalf("The name %q opened a folder.", strings.TrimSpace(name))
		}
	}
}
