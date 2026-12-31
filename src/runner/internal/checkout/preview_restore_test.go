package checkout

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	link "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/link/v1"
	web "github.com/qnlbnsl/lgtm-studio/src/contracts/gen/go/lgtm/v1"
	"github.com/qnlbnsl/lgtm-studio/src/contracts/importpaths"
)

func TestTemplateModuleReferences(t *testing.T) {
	t.Parallel()
	source := "import(`./app.js`); import(`./${file}.js`); import(tag`./not-a-path.js`); new URL(`./icon.png`, import.meta.url)"
	got, err := previewReferences(importpaths.FrameFor("page.html"), "start.js", []byte(source))
	if err != nil || !slices.EqualFunc(got, []string{"app.js", "icon.png"}, func(ref previewRef, want string) bool { return ref.name == want }) {
		t.Errorf("references %v, %v", got, err)
	}
}

func TestSetupWithoutLoadEdges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	ctx := t.Context()
	for p, data := range map[string]string{
		"page.html":   `<script type="module" src="./entry.js"></script>`,
		"entry.js":    `import "./app.js"`,
		"app.js":      "export const name='App'",
		"other.html":  "Other",
		"drawing.fig": "Drawing",
	} {
		write(t, filepath.Join(f.worktree, p), data)
	}
	source := commitAll(t, f.worktree, "Save two previews")
	screens := []string{"page.html", "other.html"}
	objects, ok := c.importObjects(ctx, source, []string{"page.html", "other.html", "drawing.fig"})
	if !ok {
		t.Fatal("object lookup")
	}
	save := func(source string) string {
		doc, err := json.Marshal(setupDocument{Version: 1, Summary: "Site", Source: source, Screens: screens, Design: "drawing.fig", Objects: objects})
		if err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(f.worktree, setupPath), string(doc))
		return commitAll(t, f.worktree, "Record previews without load edges")
	}
	check := func(head string, want []string, stale bool) {
		t.Helper()
		inv, err := c.SetupAt(ctx, head)
		if err != nil || inv.Invalid || !slices.Equal(inv.Screens, want) || (inv.StaleAssets != "") != stale || slices.Contains(inv.OutstandingParts, "interface") != stale || inv.Design != "drawing.fig" {
			t.Errorf("screens=%v design=%q outstanding=%v err=%v", inv.GetScreens(), inv.GetDesign(), inv.GetOutstandingParts(), err)
		}
	}
	check(save(source), screens, false)
	run(t, f.worktree, "rm", "app.js")
	run(t, f.worktree, "commit", "-qm", "Remove a script")
	write(t, filepath.Join(f.worktree, "app.js"), "export const name='App'")
	check(run(t, f.worktree, "rev-parse", "HEAD"), screens[1:], true)
	write(t, filepath.Join(f.worktree, "app.js"), "export const name='Changed'")
	check(commitAll(t, f.worktree, "Change a script"), screens[1:], true)
	run(t, f.worktree, "restore", "--source", source, "--", "app.js")
	check(commitAll(t, f.worktree, "Restore the script"), screens, false)
	check(save("0000000000000000000000000000000000000000"), nil, true)
}

func TestInlineSetupAfterSquash(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	write(t, filepath.Join(f.worktree, "page.html"), "<p>Inline</p>")
	source := commitAll(t, f.worktree, "One page")
	screens := []string{"page.html"}
	if _, err := f.open(t, f.worktree).CommitSetup(t.Context(), &link.CommitSetup{Head: source, Summary: "Page", ImportBranch: "lead", Screens: screens}); err != nil {
		t.Fatal(err)
	}
	run(t, f.main, "merge", "--squash", "lead")
	commitAll(t, f.main, "Deliver the page")
	clone := filepath.Join(f.workspace, "restored")
	run(t, f.workspace, "clone", "--no-local", "--single-branch", f.main, clone)
	c := f.open(t, clone)
	if _, err := c.SetupAt(t.Context(), source); kindOf(err) != link.CallErrorKind_CALL_ERROR_KIND_NOT_FOUND {
		t.Fatal("clone retained source", err)
	}
	inv, err := c.SetupInventory(t.Context())
	if err != nil || inv.Invalid || !slices.Equal(inv.Screens, screens) || inv.StaleAssets != "" {
		t.Fatal("squashed page", inv, err)
	}
}

func TestBrokenScriptWithoutLoadEdges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	ctx := t.Context()
	write(t, filepath.Join(f.worktree, "page.html"), `<script src="./entry.js"></script>`)
	write(t, filepath.Join(f.worktree, "entry.js"), `import "./missing.js"`)
	write(t, filepath.Join(f.worktree, "other.html"), "Other")
	source := commitAll(t, f.worktree, "One broken entry")
	screens := []string{"page.html", "other.html"}
	objects, ok := c.importObjects(ctx, source, screens)
	if !ok {
		t.Fatal("lookup")
	}
	doc, err := json.Marshal(setupDocument{Version: 1, Source: source, Summary: "Site", Screens: screens, Objects: objects})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, setupPath), string(doc))
	saved := commitAll(t, f.worktree, "Save without load edges")
	inv, err := c.SetupAt(ctx, saved)
	if err != nil || inv.Invalid || !slices.Equal(inv.Screens, screens[1:]) || inv.StaleAssets == "" {
		t.Errorf("unrelated page lost %v %v", inv, err)
	}
	oid := run(t, f.worktree, "rev-parse", source+":entry.js")
	if err := os.Rename(filepath.Join(f.main, ".git", "objects", oid[:2], oid[2:]), filepath.Join(f.workspace, "unavailable")); err != nil {
		t.Fatal(err)
	}
	inv, err = c.SetupAt(ctx, saved)
	if err != nil || !inv.Invalid || inv.SetupRead != web.RepositorySetupRead_REPOSITORY_SETUP_READ_UNREADABLE {
		t.Fatal("missing Git blob should be unreadable", inv, err)
	}
}

func TestRequiredScriptReferences(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	for _, page := range []string{`<script type="module">import "./missing"</script>`, `<script src="./missing"></script>`, `<script>import("./missing")</script>`} {
		write(t, filepath.Join(f.worktree, "page.html"), page)
		head := commitAll(t, f.worktree, "Missing extensionless module")
		screens := []string{"page.html"}
		_, err := c.ResolveObjects(t.Context(), &link.ResolveObjects{Commit: head, Paths: screens, PreviewDependencies: true})
		if err == nil || AsCallError(err).GetPreviewPath() != "missing" {
			t.Errorf("unbound module %s: %v", page, err)
		}
		_, err = c.CommitSetup(t.Context(), &link.CommitSetup{Head: head, Summary: "Page", ImportBranch: "lead", Screens: screens})
		if err == nil || AsCallError(err).GetPreviewPath() != "missing" || run(t, f.worktree, "rev-parse", "HEAD") != head {
			t.Fatalf("recorded missing module %s: %v", page, err)
		}
	}
}

func TestOutsideScriptWithoutLoadEdges(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	c := f.open(t, f.worktree)
	ctx := t.Context()
	screens := []string{"design/mockups/a/index.html", "design/mockups/b/index.html"}
	write(t, filepath.Join(f.worktree, screens[0]), `<script src="../b/app.js"></script>`)
	write(t, filepath.Join(f.worktree, screens[1]), `<script src="./app.js"></script>`)
	write(t, filepath.Join(f.worktree, "design/mockups/b/app.js"), "export const name='App'")
	source := commitAll(t, f.worktree, "Two frames reference the same script")
	objects, ok := c.importObjects(ctx, source, screens)
	if !ok {
		t.Fatal("lookup")
	}
	doc, err := json.Marshal(setupDocument{Version: 1, Source: source, Summary: "Site", Screens: screens, Objects: objects})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.worktree, setupPath), string(doc))
	saved := commitAll(t, f.worktree, "Save without load edges")
	inv, err := c.SetupAt(ctx, saved)
	if err != nil || inv.Invalid || !slices.Equal(inv.Screens, screens[1:]) || inv.StaleAssets == "" {
		t.Fatal("only the local reference should survive", inv, err)
	}
}
