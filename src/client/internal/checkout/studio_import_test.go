package checkout

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
)

func TestStudioImportRoundTrip(t *testing.T) {
	f := newFixture(t)
	run(t, f.main, "config", "user.name", "Studio")
	run(t, f.main, "config", "user.email", "studio@example.test")
	write(t, filepath.Join(f.main, "src", "api", "index.ts"), "import {read} from '../data/read.js'\n")
	write(t, filepath.Join(f.main, "src", "data", "read.ts"), "export const read = 1\n")
	write(t, filepath.Join(f.main, "screens", "home.html"), "<p>Demo</p>")
	run(t, f.main, "add", "src", "screens")
	run(t, f.main, "commit", "-m", "Add source")
	c := f.open(t, f.main)
	ctx := t.Context()
	inv, err := c.RepositoryScan(ctx)
	if err != nil || inv.Head == "" || len(inv.Mockups) == 0 || !strings.Contains(inv.String(), "dependencies:\"src/data\"") {
		t.Fatalf("scan %v %v", inv, err)
	}
	write(t, filepath.Join(f.main, "unrelated.txt"), "private")
	run(t, f.main, "add", "unrelated.txt")
	req := &link.CommitSetup{Head: inv.Head, Summary: "The API reads data.", Screens: inv.Mockups}
	saved, err := c.CommitSetup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !c.SetupCommit(ctx, saved.Commit, inv.Head) || c.SetupCommit(ctx, saved.Commit, saved.Commit) {
		t.Fatal("incorrect publication guard")
	}
	if run(t, f.main, "diff", "--cached", "--name-only") != "unrelated.txt" {
		t.Fatal("staged work changed")
	}
	if _, err := c.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted stale head")
	}
	run(t, f.workspace, "clone", "--no-local", f.main, "imported")
	other := f.open(t, filepath.Join(f.workspace, "imported"))
	entry, err := other.SetupInventory(ctx)
	if err != nil || entry.Summary != req.Summary || entry.Head != saved.Commit || entry.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID || entry.Files != 0 || len(entry.Components)+len(entry.Settings)+len(entry.Mockups) != 0 || entry.TestDefinition != nil {
		t.Fatalf("setup-only scan: %v %v", entry, err)
	}
	got, err := other.RepositoryScan(ctx)
	if err != nil || got.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_VALID || got.Invalid || got.Summary != req.Summary || got.Source != inv.Head || len(got.Screens) != len(req.Screens) {
		t.Fatalf("restore %v %v", got, err)
	}
}

func TestStudioImportMoreThan32Screens(t *testing.T) {
	d := setupDocument{Version: 1, Source: strings.Repeat("b", 40), Summary: "Sample screens"}
	for i := 0; i < 64; i++ {
		d.Screens = append(d.Screens, fmt.Sprintf("mockups/%d.html", i))
	}
	if !validSetup(d) {
		t.Fatal("valid recorded screens cannot round trip")
	}
	d.Screens = append(d.Screens, "overflow.html")
	if validSetup(d) {
		t.Fatal("accepted more screens than record_mocks supports")
	}
}

func TestSetupForImportWorktree(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	main, work := f.open(t, f.main), f.open(t, f.worktree)
	head := run(t, f.worktree, "rev-parse", "HEAD")
	req := &link.CommitSetup{Head: head, Summary: "Verified setup.", ImportBranch: "main"}
	if _, err := main.CommitSetup(ctx, req); err == nil {
		t.Fatal("automatic setup touched main")
	}
	if _, err := work.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted wrong branch")
	}
	req.ImportBranch = "lead"
	write(t, filepath.Join(f.worktree, "scratch.txt"), "draft")
	if _, err := work.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted dirty branch")
	}
	run(t, f.worktree, "add", "scratch.txt")
	run(t, f.worktree, "commit", "-m", "Work")
	if _, err := work.CommitSetup(ctx, req); err == nil {
		t.Fatal("accepted stale head")
	}
	req.Head = run(t, f.worktree, "rev-parse", "HEAD")
	saved, err := work.CommitSetup(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if !work.SetupCommit(ctx, saved.Commit, req.Head) || run(t, f.main, "rev-parse", "HEAD") != head || run(t, f.main, "status", "--porcelain") != "" {
		t.Fatal("expected only a setup commit on the import branch")
	}
}

func TestImportUsesCommittedTestDefinition(t *testing.T) {
	f := newFixture(t)
	path := filepath.Join(f.main, ".lgtm", "tests.json")
	write(t, path, "committed")
	run(t, f.main, "add", ".lgtm/tests.json")
	run(t, f.main, "commit", "-m", "Configure tests")
	write(t, path, "uncommitted")
	c := f.open(t, f.main)
	inv, err := c.RepositoryScan(t.Context())
	if err != nil || !strings.Contains(inv.String(), ".lgtm/tests.json") {
		t.Fatal(inv, err)
	}
	if got := c.ImportTestDefinition(t.Context(), inv.Head); got == nil || *got != "committed" {
		t.Fatalf("wrong test settings %v", got)
	}
}

func TestCommittedSetupIgnoresIndex(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	file := filepath.Join(f.main, setupPath)
	write(t, filepath.Join(f.main, ".lgtm", "tests.json"), "{}")
	run(t, f.main, "add", ".lgtm")
	run(t, f.main, "commit", "-m", "Test settings alone")
	write(t, file, `{"version":2,"future":true}`)
	run(t, f.main, "add", setupPath)
	inv, err := c.RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_MISSING || inv.Invalid || !inv.Changed {
		t.Fatalf("staged addition changed the setup read: %v %v", inv, err)
	}
	run(t, f.main, "commit", "-m", "Future version")
	run(t, f.main, "rm", "--cached", setupPath)
	inv, err = c.RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNSUPPORTED || !inv.Invalid || !inv.Changed {
		t.Fatalf("staged deletion hid an unsupported version: %v %v", inv, err)
	}
}

func TestUnreadableCommittedSetup(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	write(t, filepath.Join(f.main, setupPath), `{"version":1,"summary":"Saved","source":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)
	run(t, f.main, "add", setupPath)
	run(t, f.main, "commit", "-m", "Save setup")
	oid := run(t, f.main, "rev-parse", "HEAD:"+setupPath)
	if err := os.Rename(filepath.Join(f.main, ".git", "objects", oid[:2], oid[2:]), filepath.Join(f.workspace, "unavailable")); err != nil {
		t.Fatal(err)
	}
	inv, err := c.RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE || !inv.Invalid || inv.Summary != "" {
		t.Fatalf("missing object looked like a missing setup: %v %v", inv, err)
	}
}

func TestSetupReadRejectsInvalidFiles(t *testing.T) {
	for name, contents := range map[string]string{
		"malformed": "{", "oversized": strings.Repeat(" ", 32769),
		"unknown field": `{"version":1,"summary":"Saved","source":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","command":"no"}`,
		"trailing":      `{"version":2} {}`, "link": "", "linked folder": "",
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			path := filepath.Join(f.main, setupPath)
			if contents != "" {
				write(t, path, contents)
			} else {
				if name == "linked folder" {
					path = filepath.Dir(path)
				}
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("README.md", path); err != nil {
					t.Skipf("symlinks unavailable: %v", err)
				}
			}
			run(t, f.main, "add", ".lgtm")
			run(t, f.main, "commit", "-m", "Invalid setup")
			inv, err := f.open(t, f.main).RepositoryScan(t.Context())
			if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_INVALID || !inv.Invalid || inv.Summary != "" {
				t.Fatalf("expected invalid setup: %v %v", inv, err)
			}
		})
	}
}

func TestUnbornSetup(t *testing.T) {
	f := newFixture(t)
	run(t, f.main, "switch", "--orphan", "empty")
	inv, err := f.open(t, f.main).RepositoryScan(t.Context())
	if err != nil || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_NO_COMMIT || !inv.Invalid {
		t.Fatalf("expected no commit: %v %v", inv, err)
	}
}

func TestBasicImportLeavesCheckoutAlone(t *testing.T) {
	f := newFixture(t)
	c := f.open(t, f.main)
	write(t, filepath.Join(f.main, ".lgtm", "tests.json"), "{}")
	run(t, f.main, "add", ".lgtm")
	run(t, f.main, "commit", "-m", "Existing settings")
	head := run(t, f.main, "rev-parse", "HEAD")
	write(t, filepath.Join(f.main, "README.md"), "staged")
	run(t, f.main, "add", "README.md")
	write(t, filepath.Join(f.main, "README.md"), "unstaged")
	write(t, filepath.Join(f.main, setupPath), "private edits")
	before := run(t, f.main, "status", "--porcelain")
	req := &link.CommitSetup{Head: head, ImportBranch: importBranch, BasicBaseBranch: "main"}
	saved, err := c.CommitSetup(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !c.SetupCommit(t.Context(), saved.Commit, head) || run(t, f.main, "rev-parse", importBranch) != saved.Commit {
		t.Fatal("unexpected diff")
	}
	retry, err := c.CommitSetup(t.Context(), req)
	if err != nil || retry.Commit != saved.Commit {
		t.Fatalf("retry %v %v", retry, err)
	}
	if run(t, f.main, "status", "--porcelain") != before || run(t, f.main, "show", ":README.md") != "staged" || run(t, f.main, "rev-parse", "HEAD") != head {
		t.Fatal("owner checkout changed")
	}
	if text, err := os.ReadFile(filepath.Join(f.main, setupPath)); err != nil || string(text) != "private edits" {
		t.Fatal("private setup changed")
	}
	if strings.Contains(run(t, f.main, "worktree", "list"), "lgtm-basic-") {
		t.Fatal("worktree leaked")
	}
}
func TestBasicImportRefusesOtherBranch(t *testing.T) {
	f := newFixture(t)
	run(t, f.main, "branch", importBranch, "HEAD")
	head := run(t, f.main, "rev-parse", "HEAD")
	_, err := f.open(t, f.main).CommitSetup(t.Context(), &link.CommitSetup{Head: head, ImportBranch: importBranch, BasicBaseBranch: "main"})
	if err == nil || run(t, f.main, "rev-parse", importBranch) != head {
		t.Fatal("unrelated branch adopted")
	}
}

func TestBasicImportUpgradesOnlyItsWorktree(t *testing.T) {
	f := newFixture(t)
	main := f.open(t, f.main)
	head := run(t, f.main, "rev-parse", "HEAD")
	saved, err := main.CommitSetup(t.Context(), &link.CommitSetup{Head: head, ImportBranch: importBranch, BasicBaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	run(t, f.worktree, "switch", importBranch)
	work := f.open(t, f.worktree)
	inv, err := work.SetupInventory(t.Context())
	if err != nil || !inv.BasicSetup || inv.Source != head {
		t.Fatalf("basic setup %v %v", inv, err)
	}
	upgrade := &link.CommitSetup{Head: saved.Commit, ImportBranch: importBranch, Summary: "Imported guide."}
	run(t, f.worktree, "update-index", "--assume-unchanged", setupPath)
	file := filepath.Join(f.worktree, setupPath)
	write(t, file, "local change")
	if _, err := work.CommitSetup(t.Context(), upgrade); err == nil {
		t.Fatal("overwrote hidden changes")
	}
	if contents, err := os.ReadFile(file); err != nil || string(contents) != "local change" {
		t.Fatal("hidden change lost")
	}
	run(t, f.worktree, "update-index", "--no-assume-unchanged", setupPath)
	run(t, f.worktree, "restore", setupPath)
	full, err := work.CommitSetup(t.Context(), upgrade)
	if err != nil {
		t.Fatal(err)
	}
	inv, err = work.SetupInventory(t.Context())
	if err != nil || inv.BasicSetup || inv.Head != full.Commit || inv.Source != saved.Commit || inv.Summary != "Imported guide." {
		t.Fatalf("full setup %v %v", inv, err)
	}
	if run(t, f.main, "rev-parse", "HEAD") != head || run(t, f.main, "status", "--porcelain") != "" {
		t.Fatal("original checkout changed")
	}
}

func TestPortableImportGuideAndMutation(t *testing.T) {
	f := newFixture(t)
	ctx := t.Context()
	work := f.open(t, f.worktree)
	write(t, filepath.Join(f.worktree, guideFile), "# Small web application\nRun the fixture offline.")
	write(t, filepath.Join(f.worktree, "design/demo.html"), "<button>Save</button>")
	run(t, f.worktree, "add", guideFile, "design")
	run(t, f.worktree, "commit", "-m", "Record a guide and an interactive page")
	head := run(t, f.worktree, "rev-parse", "HEAD")
	req := &link.CommitSetup{Head: head, Summary: "Fixture", ImportBranch: "lead", RequireGuide: true, Screens: []string{"design/demo.html"}, AssetPaths: []string{"design/demo.html"}, AssetIndex: []byte(`{"version":1}`)}
	if _, err := work.CommitSetup(ctx, req); err != nil {
		t.Fatal(err)
	}
	inv, err := work.SetupInventory(ctx)
	if err != nil || !strings.Contains(inv.RepositoryGuide, "fixture") || len(inv.AssetIndex) == 0 || len(inv.OutstandingParts) != 0 {
		t.Fatal(inv, err)
	}
	write(t, filepath.Join(f.worktree, "design/demo.html"), "<button>Broken</button>")
	run(t, f.worktree, "commit", "-am", "Change the demo")
	inv, err = work.SetupInventory(ctx)
	if err != nil || len(inv.Screens) != 0 || len(inv.AssetIndex) != 0 || inv.RepositoryGuide == "" || len(inv.OutstandingParts) != 1 || inv.OutstandingParts[0] != "interface" {
		t.Fatal(inv, err)
	}
}
