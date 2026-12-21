package checkout

import (
	"path/filepath"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
)

func TestLocalImportDelivery(t *testing.T) {
	for _, scenario := range []string{"basic", "full", "replacement", "changed", "dirty", "remote", "other base", "wrong type", "ignored file"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t)
			c := f.open(t, f.main)
			ctx := t.Context()
			head := run(t, f.main, "rev-parse", "HEAD")
			saved, err := c.CommitSetup(ctx, &link.CommitSetup{Head: head, ImportBranch: importBranch, BasicBaseBranch: "main"})
			if err != nil {
				t.Fatal(err)
			}
			req := &link.CommitSetup{Head: head, ImportBranch: importBranch, LocalTargetBranch: "main", LocalImportCommit: saved.Commit, BasicOnly: true}
			switch scenario {
			case "full", "replacement":
				if scenario == "replacement" {
					req.ImportBranch = "lgtm-studio-import-0190a000-0000-7000-8000-000000000001"
					run(t, f.worktree, "switch", "-c", req.ImportBranch, saved.Commit)
				} else {
					run(t, f.worktree, "switch", importBranch)
				}
				work := f.open(t, f.worktree)
				full, err := work.CommitSetup(ctx, &link.CommitSetup{Head: saved.Commit, ImportBranch: req.ImportBranch, Summary: "Imported guide."})
				if err != nil {
					t.Fatal(err)
				}
				req.LocalImportCommit = full.Commit
				req.BasicOnly = false
			case "changed":
				run(t, f.main, "update-ref", "refs/heads/"+importBranch, head)
			case "dirty":
				write(t, filepath.Join(f.main, "README.md"), "local work")
			case "remote":
				run(t, f.main, "remote", "add", "origin", f.worktree)
			case "other base":
				req.LocalTargetBranch = "other"
			case "wrong type":
				req.BasicOnly = false
			case "ignored file":
				run(t, f.main, "config", "core.excludesFile", filepath.Join(t.TempDir(), "missing"))
				write(t, filepath.Join(f.main, ".git", "info", "exclude"), setupPath+"\n")
				write(t, filepath.Join(f.main, setupPath), "untouched")
			}
			result, err := c.CommitSetup(ctx, req)
			if scenario == "replacement" && run(t, f.main, "rev-parse", importBranch) != saved.Commit {
				t.Fatal("The archived branch moved")
			}
			if scenario != "basic" && scenario != "full" && scenario != "replacement" {
				if err == nil || run(t, f.main, "rev-parse", "HEAD") != head {
					t.Fatal("advanced an unverified base")
				}
				return
			}
			if err != nil || result.Commit != req.LocalImportCommit || run(t, f.main, "rev-parse", "HEAD") != req.LocalImportCommit {
				t.Fatalf("fast-forward failed: %v", err)
			}
			again, err := c.CommitSetup(ctx, req)
			if err != nil || again.Commit != result.Commit {
				t.Fatalf("replay failed: %v", err)
			}
		})
	}
}

func TestImportDestination(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	run(t, f.main, "remote", "add", "origin", "git@github.com:Owner/Project.git")
	for _, tt := range []struct{ address, want string }{
		{"https://github.com/owner/project.git", "owner/project"},
		{"https://github.com/upstream/project.git", ""},
		{"https://login@github.com/owner/project.git", ""},
		{"https://github.com.example.org/owner/project", ""},
	} {
		run(t, f.main, "remote", "set-url", "--push", "origin", tt.address)
		inv, err := c.SetupInventory(t.Context())
		if err != nil || inv.GetImportGithubRepository() != tt.want || inv.LocalImportDelivery {
			t.Fatalf("destination %v: %v %q", tt, err, inv.GetImportGithubRepository())
		}
	}
}

func TestLocalImportChecksTheEntireHistory(t *testing.T) {
	for _, scenario := range []string{"allowed assets", "product edit", "reverted product edit"} {
		t.Run(scenario, func(t *testing.T) {
			f := newFixture(t)
			ctx := t.Context()
			base := run(t, f.main, "rev-parse", "HEAD")
			run(t, f.worktree, "switch", "-c", importBranch, base)
			work := f.open(t, f.worktree)
			if scenario != "allowed assets" {
				write(t, filepath.Join(f.worktree, "src", "unrelated.go"), "package example")
				run(t, f.worktree, "add", "src/unrelated.go")
				run(t, f.worktree, "commit", "-m", "Product change")
				if scenario == "reverted product edit" {
					run(t, f.worktree, "revert", "--no-edit", "HEAD")
				}
			}
			write(t, filepath.Join(f.worktree, guideFile), "Repository guide")
			write(t, filepath.Join(f.worktree, "design", "demo.html"), "<button>Open</button>")
			run(t, f.worktree, "add", guideFile, "design")
			run(t, f.worktree, "commit", "-m", "Import assets")
			head := run(t, f.worktree, "rev-parse", "HEAD")
			full, err := work.CommitSetup(ctx, &link.CommitSetup{Head: head, ImportBranch: importBranch, Summary: "Imported", RequireGuide: true, Screens: []string{"design/demo.html"}, AssetPaths: []string{"design/demo.html"}})
			if err != nil {
				t.Fatal(err)
			}
			main := f.open(t, f.main)
			_, err = main.CommitSetup(ctx, &link.CommitSetup{Head: base, ImportBranch: importBranch, LocalTargetBranch: "main", LocalImportCommit: full.Commit})
			after := run(t, f.main, "rev-parse", "HEAD")
			if scenario == "allowed assets" {
				if err != nil || after != full.Commit {
					t.Fatalf("allowed history: %v %s", err, after)
				}
			} else if err == nil || after != base {
				t.Fatalf("unrelated history accepted: %v %s", err, after)
			}
		})
	}
}
