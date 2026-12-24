package checkout

import (
	"os"
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"google.golang.org/protobuf/proto"
)

func TestStudioTriggerFollowUp(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.worktree)
	const file = ".github/workflows/check.yml"
	const content = "on: pull_request\n"
	write(t, filepath.Join(f.worktree, file), content)
	run(t, f.worktree, "add", file)
	run(t, f.worktree, "commit", "-m", "Workflow")
	run(t, f.worktree, "branch", "-m", importBranch)
	pair := &web.StudioActionTrigger{Event: "studio:task_completed", Workflow: file}
	req := &link.CommitSetup{ImportBranch: importBranch, Head: run(t, f.worktree, "rev-parse", "HEAD"), Summary: "Example", ActionTriggers: []*web.StudioActionTrigger{pair}}
	ctx := t.Context()
	saved, err := c.CommitSetup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	req.PreviousSetupSource, req.Head, req.ActionTriggers = req.Head, saved.Commit, nil
	req.Summary = "Updated"
	if _, err := c.CommitSetup(ctx, req); err != nil {
		t.Fatal(err)
	}
	run(t, f.workspace, "clone", "--no-local", "--branch", importBranch, f.main, "restored")
	restored := f.open(t, filepath.Join(f.workspace, "restored"))
	inv, err := restored.ImportSnapshot(ctx)
	if err != nil || inv.Invalid || inv.Summary != "Updated" || len(inv.ActionTriggers) != 1 || !proto.Equal(inv.ActionTriggers[0], pair) ||
		len(inv.StudioWorkflows) != 1 || len(inv.StudioWorkflows[0].WorkflowSha256) != 64 {
		t.Fatal(inv, err)
	}
	if data, err := os.ReadFile(filepath.Join(restored.Path, file)); err != nil || string(data) != content {
		t.Fatal("workflow changed", err)
	}
	for _, bad := range [][]*web.StudioActionTrigger{{pair, pair}, {nil}, {{Event: "other", Workflow: file}}, {{Event: pair.Event, Workflow: ".github/workflows/../other.yml"}}} {
		if validSetup(setupDocument{Version: 1, Source: req.Head, Summary: "Setup", ActionTriggers: bad}) {
			t.Fatal("accepted invalid triggers", bad)
		}
	}
}

func TestStudioTriggerCommitProbe(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	run(t, f.workspace, "clone", "--no-local", f.main, "other")
	other := f.open(t, filepath.Join(f.workspace, "other"))
	write(t, filepath.Join(f.main, "task.txt"), "accepted")
	run(t, f.main, "add", "task.txt")
	run(t, f.main, "commit", "-m", "New task")
	head := run(t, f.main, "rev-parse", "HEAD")
	if inv, err := c.TriggerSnapshot(t.Context(), "", head); err != nil || inv.Head != head {
		t.Fatal(inv, err)
	}
	if inv, err := other.TriggerSnapshot(t.Context(), "", head); err != nil || inv.Head != "" {
		t.Fatal("clone claimed a missing commit", inv, err)
	}
	if err := other.studioWorkflows(t.Context(), &web.RepositoryInventory{Head: head}); err == nil {
		t.Fatal("failed listing reported no workflows")
	}
}

func TestStudioTriggerUnreadableMain(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	write(t, filepath.Join(f.main, ".git", "refs", "heads", "main"), "broken\n")
	if inv, err := c.TriggerSnapshot(t.Context(), "main", ""); err == nil || inv != nil {
		t.Fatalf("broken ref returned a setup: %v, %v", inv, err)
	}
}
